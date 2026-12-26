package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/p4ccu/bili-bak/internal/storage"
)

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
	if mediaUsage["videos_size"] != "1 KB" || mediaUsage["images_size"] != "2 KB" {
		t.Errorf("media_usage = %v", mediaUsage)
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
			if cur["enabled"] != true || cur["frequency"] != "daily" {
				t.Errorf("comments_download current = %v", cur)
			}
		}
	}
	if !found {
		t.Error("缺少 comments_download 任务")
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
	sizeCache := env.queryString(`SELECT value FROM go_cache WHERE key = ?`, "stat_videos_size")
	if sizeCache.String != "1024" {
		t.Errorf("stat_videos_size cache = %q, want 1024", sizeCache.String)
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
