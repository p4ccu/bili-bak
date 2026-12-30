package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/service"
	"github.com/p4ccu/bili-bak/internal/storage"
)

func TestSystemInfoUsesCachedCountsSnapshot(t *testing.T) {
	env := newSysTestEnv(t, nil)
	repo := storage.NewSystemRepo(env.db)
	ctx := context.Background()
	cached := map[string]int64{
		"stat_favorite_lists": 11,
		"stat_videos":         2222,
		"stat_video_parts":    3333,
		"stat_danmaku":        4444,
		"stat_comments":       5555,
		"stat_emotes":         666,
		"stat_db_size":        7 * 1024 * 1024,
	}
	for k, v := range cached {
		if err := repo.WriteCacheInt64(ctx, k, v); err != nil {
			t.Fatalf("WriteCacheInt64(%s): %v", k, err)
		}
	}
	rec := env.request(http.MethodGet, "/api/system/info", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("system/info = %d %s", rec.Code, rec.Body)
	}
	dbUsage, _ := rec.JSON(t)["database_usage"].(map[string]any)
	checks := map[string]float64{
		"favorite_lists": 11, "videos": 2222, "video_parts": 3333,
		"danmaku": 4444, "comments": 5555, "emotes": 666,
	}
	for k, want := range checks {
		if got, _ := dbUsage[k].(float64); got != want {
			t.Errorf("database_usage.%s = %v, want %v（应直接读缓存）", k, got, want)
		}
	}
	if got, _ := dbUsage["db_size"].(string); got != "7 MB" {
		t.Errorf("database_usage.db_size = %q, want 7 MB", got)
	}
}

func TestSystemInfoCountsAndMediaUsage(t *testing.T) {
	env := newSysTestEnv(t, nil)
	rec := env.request(http.MethodGet, "/api/system/info", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("system/info = %d %s", rec.Code, rec.Body)
	}
	body := rec.JSON(t)
	if body["app_version"] != "1.2.3" {
		t.Errorf("app_version = %v", body["app_version"])
	}
	if body["timezone"] != "Asia/Shanghai" {
		t.Errorf("timezone = %v", body["timezone"])
	}
	dbUsage, _ := body["database_usage"].(map[string]any)
	checks := map[string]float64{
		"favorite_lists": 43, "videos": 200, "video_parts": 255,
		"danmaku": 21849, "comments": 11808, "emotes": 3000,
	}
	for k, want := range checks {
		got, _ := dbUsage[k].(float64)
		if got != want {
			t.Errorf("database_usage.%s = %v, want %v", k, dbUsage[k], want)
		}
	}
	if s, _ := dbUsage["db_size"].(string); !strings.HasSuffix(s, " B") && s == "" {
		t.Errorf("db_size = %v", dbUsage["db_size"])
	}
	mediaUsage, _ := body["media_usage"].(map[string]any)
	// 冷启动只读缓存：首次请求不阻塞扫盘，返回 0 B
	if mediaUsage["videos_size"] != "0 B" || mediaUsage["images_size"] != "0 B" {
		t.Errorf("冷启动 media_usage = %v, want 0 B/0 B", mediaUsage)
	}
	ok := waitForCondition(t, 5*time.Second, func() bool {
		r := env.request(http.MethodGet, "/api/system/info", "", "")
		if r.Code != http.StatusOK {
			return false
		}
		m, _ := r.JSON(t)["media_usage"].(map[string]any)
		return m["videos_size"] == "1 KB" && m["images_size"] == "2 KB"
	})
	if !ok {
		t.Fatalf("后台异步扫盘未在超时内写入缓存")
	}
	var expiresAt int64
	if err := env.db.MainRead().QueryRow(`SELECT expires_at FROM go_cache WHERE key='stat_videos_size'`).Scan(&expiresAt); err != nil {
		t.Fatalf("读取媒体缓存 TTL 失败: %v", err)
	}
	if expiresAt <= time.Now().Unix()+3500 {
		t.Errorf("stat_videos_size expires_at = %d, want ~1h TTL", expiresAt)
	}
}

func TestScheduledTasksEndpoint(t *testing.T) {
	env := newSysTestEnv(t, nil)
	rec := env.request(http.MethodGet, "/api/system/scheduled-tasks", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("scheduled-tasks = %d %s", rec.Code, rec.Body)
	}
	body := rec.JSON(t)
	freqs, _ := body["frequencies"].([]any)
	tasks, _ := body["tasks"].([]any)
	if len(freqs) != 7 || len(tasks) != 18 {
		t.Fatalf("frequencies=%d tasks=%d, want 7/18", len(freqs), len(tasks))
	}
	found := false
	for _, raw := range tasks {
		m, _ := raw.(map[string]any)
		if m["key"] == "comments_download" {
			found = true
			def, _ := m["default"].(map[string]any)
			if def["frequency"] != "daily" || def["time"] != "03:00" {
				t.Errorf("comments_download default = %v", def)
			}
			cur, _ := m["current"].(map[string]any)
			if cur["cron"] != "0 3 * * *" || cur["frequency"] != "daily" {
				t.Errorf("comments_download current cron=%v want 0 3 * * *", cur["cron"])
			}
			if cur["enabled"] != true || cur["frequency"] != "daily" {
				t.Errorf("comments_download current = %v", cur)
			}
		}
	}
	if !found {
		t.Error("缺少 comments_download 任务")
	}
}

type fakeScheduledSnapshotScheduler struct {
	states []queue.TaskState
}

func (f *fakeScheduledSnapshotScheduler) Reload(context.Context) error { return nil }
func (f *fakeScheduledSnapshotScheduler) Snapshot() []queue.TaskState  { return f.states }

func TestScheduledTasksProgressEndpoint(t *testing.T) {
	env := newSysTestEnv(t, nil)
	rec := env.request(http.MethodGet, "/api/system/scheduled-tasks/progress", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("scheduled-tasks/progress = %d %s", rec.Code, rec.Body)
	}
	body := rec.JSON(t)
	if body["scheduler_available"] != false {
		t.Errorf("scheduler_available = %v, want false（测试路由未注入 scheduler）", body["scheduler_available"])
	}
	tasks, _ := body["tasks"].([]any)
	if len(tasks) != 18 {
		t.Fatalf("tasks = %d, want 18", len(tasks))
	}
	summary, _ := body["summary"].(map[string]any)
	if summary["total"].(float64) != 18 {
		t.Errorf("summary = %v", summary)
	}
	found := false
	for _, raw := range tasks {
		m, _ := raw.(map[string]any)
		if m["key"] == "comments_download" {
			found = true
			if m["cron"] != "0 3 * * *" {
				t.Errorf("comments_download cron = %v, want 0 3 * * *", m["cron"])
			}
			if m["last_status"] != queue.TaskStatusIdle || m["current_status"] != queue.TaskStatusIdle {
				t.Errorf("comments_download status = %v/%v", m["current_status"], m["last_status"])
			}
		}
	}
	if !found {
		t.Error("缺少 comments_download 任务")
	}

	fixedNow := time.Date(2026, 12, 28, 20, 0, 0, 0, storage.DefaultLocation())
	fake := &fakeScheduledSnapshotScheduler{states: []queue.TaskState{
		{
			Key: "update_fav", Name: "收藏夹同步", Description: "desc", Enabled: true,
			Frequency: "everyTenMinutes", Time: "", Cron: "*/10 * * * *",
			WithoutOverlapping: true, GateSetting: "favorite_sync_enabled",
			Running: true, NextRun: fixedNow.Add(5 * time.Minute),
			StartedAt: fixedNow.Add(-30 * time.Second), LastStatus: queue.TaskStatusRunning,
			LastRunAt: fixedNow.Add(-30 * time.Second), LastDuration: 2 * time.Second,
			RunCount: 4, SuccessCount: 3, FailureCount: 1,
		},
		{
			Key: "cover_scan", Name: "封面扫描", Enabled: true,
			Frequency: "hourly", Cron: "0 * * * *", LastStatus: queue.TaskStatusFailed,
			LastMessage: "boom", LastFinishedAt: fixedNow.Add(-time.Minute),
			LastDuration: 1500 * time.Millisecond, RunCount: 2, SuccessCount: 1, FailureCount: 1,
		},
	}}
	sys := service.NewSystemService(service.SystemServiceDeps{
		DB: env.db, Config: env.cfg, Logger: env.logger, Now: func() time.Time { return fixedNow },
	})
	h := NewSystemToolsHandler(SystemToolsDeps{
		DB: env.db, Config: env.cfg, Logger: env.logger, SystemService: sys,
		Scheduler: fake, Now: func() time.Time { return fixedNow },
	})
	r := chi.NewRouter()
	h.Register(r)
	req := httptest.NewRequest(http.MethodGet, "/api/system/scheduled-tasks/progress", nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("fake progress = %d %s", rr.Code, rr.Body.String())
	}
	var out struct {
		Now                string `json:"now"`
		Timezone           string `json:"timezone"`
		SchedulerAvailable bool   `json:"scheduler_available"`
		Summary            struct {
			Total      int `json:"total"`
			Enabled    int `json:"enabled"`
			Running    int `json:"running"`
			FailedLast int `json:"failed_last"`
		} `json:"summary"`
		Tasks []scheduledTaskProgressJSON `json:"tasks"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("解析响应失败: %v body=%s", err, rr.Body.String())
	}
	if !out.SchedulerAvailable || out.Now != "2026-12-28 20:00:00" || out.Timezone != "Asia/Shanghai" {
		t.Errorf("meta = %+v", out)
	}
	if out.Summary.Total != 18 || out.Summary.Running != 1 || out.Summary.FailedLast != 1 || out.Summary.Enabled != 18 {
		t.Errorf("summary = %+v", out.Summary)
	}
	var update, cover *scheduledTaskProgressJSON
	for i := range out.Tasks {
		switch out.Tasks[i].Key {
		case "update_fav":
			update = &out.Tasks[i]
		case "cover_scan":
			cover = &out.Tasks[i]
		}
	}
	if update == nil || cover == nil {
		t.Fatalf("缺少 update_fav/cover_scan: %s", rr.Body.String())
	}
	if !update.Running || update.CurrentStatus != "running" || update.ElapsedMs == nil || *update.ElapsedMs != 30000 {
		t.Errorf("update_fav running = %+v", update)
	}
	if update.NextRun == nil || *update.NextRun != "2026-12-28 20:05:00" ||
		update.NextRunInSeconds == nil || *update.NextRunInSeconds != 300 {
		t.Errorf("update_fav next_run = %+v", update)
	}
	if update.StartedAt == nil || *update.StartedAt != "2026-12-28 19:59:30" ||
		update.LastDurationMs != 2000 || update.RunCount != 4 || update.SuccessCount != 3 || update.FailureCount != 1 {
		t.Errorf("update_fav runtime = %+v", update)
	}
	if cover.LastStatus != queue.TaskStatusFailed || cover.LastMessage != "boom" ||
		cover.LastDurationMs != 1500 || cover.LastFinishedAt == nil || *cover.LastFinishedAt != "2026-12-28 19:59:00" {
		t.Errorf("cover_scan failed = %+v", cover)
	}
}

func TestLogsReadClearAndRingBuffer(t *testing.T) {
	env := newSysTestEnv(t, nil)
	logPath := filepath.Join(env.storageRoot, "logs", "laravel.log")
	if err := os.WriteFile(logPath, []byte("line-1\nline-2\nline-3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := env.request(http.MethodGet, "/api/system/logs", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("logs = %d %s", rec.Code, rec.Body)
	}
	if rec.JSON(t)["data"] != "line-1\nline-2\nline-3" {
		t.Errorf("logs data = %q", rec.JSON(t)["data"])
	}
	rec = env.request(http.MethodPost, "/api/system/logs/clear", "application/json", `{"type":"laravel"}`)
	if rec.Code != http.StatusOK || rec.JSON(t)["success"] != true {
		t.Fatalf("clear logs = %d %s", rec.Code, rec.Body)
	}
	if info, err := os.Stat(logPath); err != nil || info.Size() != 0 {
		t.Errorf("日志文件应被截断为空: err=%v size=%v", err, info)
	}
	rec = env.request(http.MethodGet, "/api/system/logs?type=foo", "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.JSON(t)["data"].(string), "No logs found for [foo]") {
		t.Errorf("未知 type logs = %d %s", rec.Code, rec.Body)
	}
	rec = env.request(http.MethodPost, "/api/system/logs/clear", "application/json", `{"type":"supervisor"}`)
	if rec.Code != http.StatusNotFound || rec.JSON(t)["success"] != false {
		t.Errorf("clear missing = %d %s", rec.Code, rec.Body)
	}

	// logger 环形缓冲 + SSE
	env2 := newSysTestEnv(t, nil)
	env2.logger.Info("ring-buffer-message")
	rec = env2.request(http.MethodGet, "/api/system/logs", "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.JSON(t)["data"].(string), "ring-buffer-message") {
		t.Errorf("环形缓冲日志 = %d %s", rec.Code, rec.Body)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	sseReq := httptest.NewRequest(http.MethodGet, "/api/system/logs?stream=1", nil).WithContext(ctx)
	sseRec := httptest.NewRecorder()
	env2.router.ServeHTTP(sseRec, sseReq)
	if !strings.Contains(sseRec.Header().Get("Content-Type"), "text/event-stream") {
		t.Errorf("SSE Content-Type = %q", sseRec.Header().Get("Content-Type"))
	}
	if !strings.Contains(sseRec.Body.String(), "ring-buffer-message") {
		t.Errorf("SSE body 未包含环形缓冲日志: %q", sseRec.Body.String())
	}
}

func TestQueueStatsMaintenanceAndNotifications(t *testing.T) {
	env := newSysTestEnv(t, nil)
	if err := storage.NewSystemRepo(env.db).EnqueueJob(context.Background(), "default", "update_fav_list", map[string]any{}, 3); err != nil {
		t.Fatal(err)
	}
	rec := env.request(http.MethodGet, "/api/system/queue-stats?queue=default", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("queue-stats = %d %s", rec.Code, rec.Body)
	}
	qs := rec.JSON(t)
	if total, _ := qs["queue_total"].(float64); total < 1 {
		t.Errorf("queue_total = %v", qs["queue_total"])
	}
	data, _ := qs["data"].([]any)
	if len(data) == 0 || data[0].(map[string]any)["name"] != "update_fav_list" {
		t.Errorf("queue-stats data = %v", data)
	}

	rec = env.request(http.MethodGet, "/api/system/maintenance/metadata", "", "")
	if rec.Code != http.StatusOK || rec.JSON(t)["success"] != true {
		t.Fatalf("metadata = %d %s", rec.Code, rec.Body)
	}
	md := rec.JSON(t)["data"].(map[string]any)
	if favs, _ := md["favs"].([]any); len(favs) != 43 {
		t.Errorf("metadata favs = %d, want 43", len(favs))
	}
	if queues, _ := md["queues"].([]any); len(queues) < 6 {
		t.Errorf("metadata queues = %v", md["queues"])
	}

	rec = env.request(http.MethodPost, "/api/system/maintenance/run-command", "application/json", `{"command":"nope"}`)
	if rec.Code != http.StatusBadRequest || rec.JSON(t)["message"] != "未知命令" {
		t.Errorf("unknown command = %d %s", rec.Code, rec.Body)
	}
	rec = env.request(http.MethodPost, "/api/system/maintenance/run-command", "application/json", `{"command":"clear-queue","queue":"bad name"}`)
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.JSON(t)["message"].(string), "安全警告") {
		t.Errorf("bad clear-queue = %d %s", rec.Code, rec.Body)
	}
	rec = env.request(http.MethodPost, "/api/system/maintenance/run-command", "application/json", `{"command":"clear-queue","queue":"all"}`)
	if rec.Code != http.StatusOK || rec.JSON(t)["success"] != true {
		t.Errorf("clear-queue all = %d %s", rec.Code, rec.Body)
	}
	rec = env.request(http.MethodPost, "/api/system/maintenance/run-command", "application/json", `{"command":"calc-stats"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("calc-stats = %d %s", rec.Code, rec.Body)
	}
	if !waitForCondition(t, 5*time.Second, func() bool {
		var v string
		return env.db.MainRead().QueryRow(`SELECT value FROM go_cache WHERE key = ?`, "stat_videos_size").Scan(&v) == nil && v == "1024"
	}) {
		t.Fatalf("calc-stats 后台媒体尺寸缓存未写入 1024")
	}

	rec = env.request(http.MethodPost, "/api/settings/test-mail", "application/json", `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("test-mail = %d %s", rec.Code, rec.Body)
	}
	mailBody := rec.JSON(t)
	if mailBody["code"] != float64(1) || !strings.Contains(mailBody["message"].(string), "发送失败") {
		t.Errorf("test-mail body = %v", mailBody)
	}

	rec = env.request(http.MethodPost, "/api/settings/test-telegram", "application/json", `{}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("test-telegram 缺参数 = %d %s", rec.Code, rec.Body)
	}
	tg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/getMe") || strings.HasSuffix(r.URL.Path, "/sendMessage") {
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer tg.Close()
	body := `{"telegram_bot_token":"TOKEN","telegram_chat_id":"42","telegram_bot_api_url":"` + tg.URL + `"}`
	rec = env.request(http.MethodPost, "/api/settings/test-telegram", "application/json", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("test-telegram = %d %s", rec.Code, rec.Body)
	}
	tgBody := rec.JSON(t)
	if tgBody["result"] != true || tgBody["message"] != "Telegram connection test successful" {
		t.Errorf("test-telegram body = %v", tgBody)
	}
}

func TestSystemInfoColdCacheNonBlockingAndSingleBackgroundScan(t *testing.T) {
	env := newSysTestEnv(t, nil)
	if _, err := env.db.MainWrite().Exec(`DELETE FROM go_cache WHERE key IN ('stat_videos_size','stat_images_size')`); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var hookCalls atomic.Int32
	var scanStarts atomic.Int32
	var scanStartedOnce sync.Once
	scanStarted := make(chan struct{})
	releaseScan := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseScan) }) }
	defer release()

	// 可控制的阻塞式扫盘钩子：首次进入后阻塞在 releaseScan（同时监听 ctx.Done 兜底防泄漏），
	// 用确定性栅栏替代原来的墙钟耗时断言。
	hook := func(hctx context.Context, dir string) (int64, error) {
		hookCalls.Add(1)
		if strings.HasSuffix(dir, "videos") {
			// RefreshMediaSizes 每轮先扫 videos 再扫 images，以此统计后台扫描循环次数。
			scanStarts.Add(1)
			scanStartedOnce.Do(func() { close(scanStarted) })
		}
		select {
		case <-releaseScan:
			return 4096, nil
		case <-hctx.Done():
			return 0, hctx.Err()
		}
	}
	svc := service.NewSystemService(service.SystemServiceDeps{
		DB: env.db, Config: env.cfg, Context: ctx, MediaCacheTTL: time.Hour, DirSizeFunc: hook,
	})
	h := NewSystemToolsHandler(SystemToolsDeps{DB: env.db, Config: env.cfg, SystemService: svc})
	r := chi.NewRouter()
	h.Register(r)

	type response struct {
		code int
		body []byte
	}
	const concurrent = 8
	results := make(chan response, concurrent)
	for i := 0; i < concurrent; i++ {
		go func() {
			req := httptest.NewRequest(http.MethodGet, "/api/system/info", nil)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			results <- response{code: rec.Code, body: append([]byte(nil), rec.Body.Bytes()...)}
		}()
	}

	// 等待后台扫盘真正进入 hook 并阻塞（此时 releaseScan 仍未关闭）。
	select {
	case <-scanStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("冷缓存请求未触发后台扫盘")
	}
	if got := scanStarts.Load(); got != 1 {
		t.Errorf("后台扫盘循环次数 = %d, want 1", got)
	}
	// 扫盘确定仍在进行中（releaseScan 未关闭）时，8 个并发请求必须在宽松保护超时内全部返回
	// HTTP 200，从逻辑上 100% 证明接口未同步等待后台扫盘完成。
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for i := 0; i < concurrent; i++ {
		select {
		case resp := <-results:
			if resp.code != http.StatusOK {
				t.Errorf("并发请求#%d = %d, want 200", i, resp.code)
				continue
			}
			var parsed map[string]any
			if err := json.Unmarshal(resp.body, &parsed); err != nil {
				t.Errorf("并发请求#%d 解析响应失败: %v", i, err)
				continue
			}
			media, _ := parsed["media_usage"].(map[string]any)
			if media["videos_size"] != "0 B" || media["images_size"] != "0 B" {
				t.Errorf("后台扫盘阻塞期间并发请求#%d media_usage = %v, want 0 B/0 B", i, media)
			}
		case <-deadline.C:
			t.Fatalf("后台扫盘阻塞期间仍有 %d 个请求未返回（接口疑似同步等待扫盘）", concurrent-i)
		}
	}
	if got := hookCalls.Load(); got != 1 {
		t.Fatalf("扫盘阻塞期间 hook 调用数 = %d, want 1（仅 videos 目录，尚未进入 images）", got)
	}

	// 放行扫盘并等待结束：单次扫描循环内访问 videos/images 两个目录，且仅被触发 1 次。
	release()
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer waitCancel()
	if err := svc.WaitBackgroundScan(waitCtx); err != nil {
		t.Fatalf("等待后台扫盘结束失败: %v", err)
	}
	if got := scanStarts.Load(); got != 1 {
		t.Errorf("后台扫盘循环次数 = %d, want 1（不得重复触发）", got)
	}
	if got := hookCalls.Load(); got != 2 {
		t.Errorf("单次后台扫描应扫描 videos/images 两个目录，调用数 = %d", got)
	}
	for _, key := range []string{"stat_videos_size", "stat_images_size"} {
		var val string
		var expiresAt int64
		if err := env.db.MainRead().QueryRow(`SELECT value, expires_at FROM go_cache WHERE key = ?`, key).Scan(&val, &expiresAt); err != nil {
			t.Fatalf("读取 %s 缓存失败: %v", key, err)
		}
		if val != "4096" {
			t.Errorf("%s = %q, want 4096", key, val)
		}
		if expiresAt <= time.Now().Unix()+3500 {
			t.Errorf("%s expires_at = %d, want ~1h TTL", key, expiresAt)
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/api/system/info", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	resp := &httptestResponse{Code: rec.Code, Header: rec.Header(), Body: rec.Body.Bytes()}
	warmMedia, _ := resp.JSON(t)["media_usage"].(map[string]any)
	if warmMedia["videos_size"] != "4 KB" || warmMedia["images_size"] != "4 KB" {
		t.Errorf("缓存命中 media_usage = %v, want 4 KB/4 KB", warmMedia)
	}
	if got := scanStarts.Load(); got != 1 {
		t.Errorf("缓存命中后不应再次触发扫盘，循环次数 = %d", got)
	}
	if got := hookCalls.Load(); got != 2 {
		t.Errorf("缓存命中后不应再次调用扫盘钩子，调用数 = %d", got)
	}

	// 取消生命周期上下文：后台扫盘应随 ctx 退出且不写入脏缓存
	if _, err := env.db.MainWrite().Exec(`DELETE FROM go_cache WHERE key IN ('stat_videos_size','stat_images_size')`); err != nil {
		t.Fatal(err)
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	scanStarted2 := make(chan struct{})
	var scanStarted2Once sync.Once
	svc2 := service.NewSystemService(service.SystemServiceDeps{
		DB: env.db, Config: env.cfg, Context: ctx2, MediaCacheTTL: time.Hour,
		DirSizeFunc: func(hctx context.Context, _ string) (int64, error) {
			scanStarted2Once.Do(func() { close(scanStarted2) })
			<-hctx.Done()
			return 0, hctx.Err()
		},
	})
	if _, err := svc2.GetSystemInfo(context.Background()); err != nil {
		t.Fatalf("首次 GetSystemInfo: %v", err)
	}
	select {
	case <-scanStarted2:
	case <-time.After(5 * time.Second):
		t.Fatal("取消测试未启动后台扫盘")
	}
	cancel2()
	waitCtx2, waitCancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer waitCancel2()
	if err := svc2.WaitBackgroundScan(waitCtx2); err != nil {
		t.Fatalf("取消后后台扫盘未及时退出: %v", err)
	}
	var cnt int
	if err := env.db.MainRead().QueryRow(`SELECT COUNT(*) FROM go_cache WHERE key IN ('stat_videos_size','stat_images_size')`).Scan(&cnt); err != nil {
		t.Fatal(err)
	}
	if cnt != 0 {
		t.Errorf("取消后不应写入媒体缓存，剩余 %d 行", cnt)
	}
}

// deadlineCaptureWriter 是支持 SetWriteDeadline 的测试响应写入器：用于验证
// http.NewResponseController 能穿过 Router 中间件包装（chi WrapResponseWriter 的 Unwrap）
// 抵达底层，而不是退化为 http.ErrNotSupported。
type deadlineCaptureWriter struct {
	mu        sync.Mutex
	header    http.Header
	body      bytes.Buffer
	code      int
	deadlines []time.Time
}

func newDeadlineCaptureWriter() *deadlineCaptureWriter {
	return &deadlineCaptureWriter{header: make(http.Header)}
}

func (w *deadlineCaptureWriter) Header() http.Header { return w.header }

func (w *deadlineCaptureWriter) WriteHeader(code int) {
	w.mu.Lock()
	w.code = code
	w.mu.Unlock()
}

func (w *deadlineCaptureWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.body.Write(p)
}

func (w *deadlineCaptureWriter) Flush() {}

func (w *deadlineCaptureWriter) SetWriteDeadline(t time.Time) error {
	w.mu.Lock()
	w.deadlines = append(w.deadlines, t)
	w.mu.Unlock()
	return nil
}

func (w *deadlineCaptureWriter) snapshot() (code int, body string, deadlines []time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.code, w.body.String(), append([]time.Time(nil), w.deadlines...)
}

// 复核（SSE 中间件穿透）：经过完整 Router 链（Recoverer → RealIP → requestLogMiddleware 的
// chi WrapResponseWriter）后，SSE 的 SetWriteDeadline 必须能通过 Unwrap 抵达底层 writer。
func TestLogSSEThroughRouterChainAppliesWriteDeadline(t *testing.T) {
	env := newSysTestEnv(t, nil)
	env.logger.Info("sse-deadline-message")

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // 预取消：handler 回放快照后立即返回，测试不会阻塞在订阅循环
	req := httptest.NewRequest(http.MethodGet, "/api/system/logs?stream=1", nil).WithContext(ctx)
	w := newDeadlineCaptureWriter()
	env.router.ServeHTTP(w, req)

	code, body, deadlines := w.snapshot()
	if code != http.StatusOK {
		t.Fatalf("SSE status = %d, want 200", code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Errorf("SSE Content-Type = %q, want text/event-stream", ct)
	}
	if !strings.Contains(body, "sse-deadline-message") {
		t.Fatalf("SSE body 未包含环形缓冲日志: %q", body)
	}
	if len(deadlines) < 2 {
		t.Fatalf("SetWriteDeadline 调用次数 = %d, want >= 2（每次写出前后各一次，说明已穿过中间件 Unwrap）", len(deadlines))
	}
	var sawDeadline, sawClear bool
	now := time.Now()
	for _, d := range deadlines {
		if d.IsZero() {
			sawClear = true
			continue
		}
		if d.After(now) && !d.After(now.Add(sseWriteTimeout+time.Minute)) {
			sawDeadline = true
		}
	}
	if !sawDeadline {
		t.Errorf("未观察到写入 deadline（应约为 now+%v）: %v", sseWriteTimeout, deadlines)
	}
	if !sawClear {
		t.Errorf("未观察到写完清除 deadline（零值 time.Time）: %v", deadlines)
	}
}

// deadlineNotSupportedWriter 模拟不支持写 deadline 的底层（如 httptest.ResponseRecorder 包装）：
// SetWriteDeadline 返回包装后的 http.ErrNotSupported。
type deadlineNotSupportedWriter struct {
	*httptest.ResponseRecorder
	calls atomic.Int32
}

func (w *deadlineNotSupportedWriter) SetWriteDeadline(time.Time) error {
	w.calls.Add(1)
	return fmt.Errorf("%w", http.ErrNotSupported)
}

// 复核（ErrNotSupported 安全忽略）：底层返回 http.ErrNotSupported 时 SSE 必须继续输出完整快照，
// 不能把它误判为连接断开而提前退出。
func TestLogSSEDeadlineNotSupportedIsIgnoredNotDisconnect(t *testing.T) {
	env := newSysTestEnv(t, nil)
	env.logger.Info("sse-not-supported-1")
	env.logger.Info("sse-not-supported-2")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/system/logs?stream=1", nil).WithContext(ctx)
	rec := &deadlineNotSupportedWriter{ResponseRecorder: httptest.NewRecorder()}
	env.router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("SSE status = %d, want 200", rec.Code)
	}
	if rec.calls.Load() == 0 {
		t.Fatal("SetWriteDeadline 未被调用（预期可穿过中间件 Unwrap 抵达底层）")
	}
	body := rec.Body.String()
	if !strings.Contains(body, "sse-not-supported-1") || !strings.Contains(body, "sse-not-supported-2") {
		t.Fatalf("ErrNotSupported 下 SSE 应输出完整快照: %q", body)
	}
	if n := strings.Count(body, "data: "); n < 2 {
		t.Errorf("SSE data 帧数 = %d, want >= 2（不得因 ErrNotSupported 提前中断）", n)
	}
}

// TestClearLogsWithoutLegacyFileClearsRingBuffer 回归：Go 不写 legacy laravel.log，
// 生产环境点「清空日志」曾返回 404「日志文件不存在」；清空后空文件也不应挡住环形缓冲新日志。
func TestClearLogsWithoutLegacyFileClearsRingBuffer(t *testing.T) {
	env := newSysTestEnv(t, nil)
	env.logger.Info("before-clear-message")
	rec := env.request(http.MethodGet, "/api/system/logs", "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.JSON(t)["data"].(string), "before-clear-message") {
		t.Fatalf("logs = %d %s", rec.Code, rec.Body)
	}
	rec = env.request(http.MethodPost, "/api/system/logs/clear", "application/json", `{"type":"laravel"}`)
	if rec.Code != http.StatusOK || rec.JSON(t)["success"] != true {
		t.Fatalf("无 legacy 文件时清空日志应成功: %d %s", rec.Code, rec.Body)
	}
	env.logger.Info("after-clear-message")
	rec = env.request(http.MethodGet, "/api/system/logs", "", "")
	got, _ := rec.JSON(t)["data"].(string)
	if !strings.Contains(got, "after-clear-message") {
		t.Errorf("清空后新日志应可见: %q", got)
	}
	if strings.Contains(got, "before-clear-message") {
		t.Errorf("清空后旧日志不应残留: %q", got)
	}
	// supervisor 仍保持既有 404 语义
	rec = env.request(http.MethodPost, "/api/system/logs/clear", "application/json", `{"type":"supervisor"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("supervisor 清空 = %d, want 404", rec.Code)
	}
}

// 回归：/api/system/logs 按环形缓冲版本缓存格式化结果——无新日志复用缓存，
// 有新日志/清空后必须立即反映；SSE 响应补齐反代理缓冲头（X-Accel-Buffering: no）。
func TestLogsSnapshotCacheVersionedAndSSEHeaders(t *testing.T) {
	env := newSysTestEnv(t, nil)
	env.logger.Info("cache-log-1")
	rec := env.request(http.MethodGet, "/api/system/logs", "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.JSON(t)["data"].(string), "cache-log-1") {
		t.Fatalf("logs = %d %s", rec.Code, rec.Body)
	}
	// 命中缓存路径（版本不变）。
	rec = env.request(http.MethodGet, "/api/system/logs", "", "")
	if !strings.Contains(rec.JSON(t)["data"].(string), "cache-log-1") {
		t.Fatalf("缓存命中返回内容错误: %s", rec.Body)
	}
	// 新日志必须立即可见（版本递增使缓存失效）。
	env.logger.Info("cache-log-2")
	rec = env.request(http.MethodGet, "/api/system/logs", "", "")
	if got := rec.JSON(t)["data"].(string); !strings.Contains(got, "cache-log-2") || !strings.Contains(got, "cache-log-1") {
		t.Errorf("新日志应立即可见: %q", got)
	}
	// 清空后旧内容立即消失（Clear 亦递增版本）。
	rec = env.request(http.MethodPost, "/api/system/logs/clear", "application/json", `{"type":"laravel"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("clear = %d %s", rec.Code, rec.Body)
	}
	rec = env.request(http.MethodGet, "/api/system/logs", "", "")
	if got, _ := rec.JSON(t)["data"].(string); strings.Contains(got, "cache-log-1") {
		t.Errorf("清空后旧日志不应残留: %q", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	sseReq := httptest.NewRequest(http.MethodGet, "/api/system/logs?stream=1", nil).WithContext(ctx)
	sseRec := httptest.NewRecorder()
	env.router.ServeHTTP(sseRec, sseReq)
	if got := sseRec.Header().Get("X-Accel-Buffering"); got != "no" {
		t.Errorf("SSE X-Accel-Buffering = %q, want no", got)
	}
}
