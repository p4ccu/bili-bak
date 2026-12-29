package jobs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/bilibili"
	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/media"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

func newCaptureLogger() *logger.Logger {
	return logger.New(io.Discard, slog.LevelInfo)
}

func findLogEntry(log *logger.Logger, msg string) (logger.Entry, bool) {
	for _, e := range log.Snapshot() {
		if e.Message == msg {
			return e, true
		}
	}
	return logger.Entry{}, false
}

func argsMap(args []any) map[string]any {
	out := make(map[string]any, len(args)/2)
	for i := 0; i+1 < len(args); i += 2 {
		key, ok := args[i].(string)
		if !ok {
			continue
		}
		out[key] = args[i+1]
	}
	return out
}

// TestSeasonsSubscription404SkipsGracefully 验证上游合集 -404「啥都木有」不再重试报错：
// 记录带订阅上下文的告警、返回成功并刷新 last_check_at。
func TestSeasonsSubscription404SkipsGracefully(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":-404,"message":"啥都木有"}`))
	}))
	defer srv.Close()
	db, _ := newTestDB(t, false)
	ctx := context.Background()
	const subID = int64(424242)
	if _, err := db.MainWrite().ExecContext(ctx,
		`INSERT INTO subscriptions (id, type, mid, list_id, name, url, cover, description, total, status, last_check_at, created_at, updated_at, cache_image, media_id, sort_order)
		 VALUES (?, 'seasons', '650825426', '7449808', '测试合集', 'https://space.bilibili.com/650825426/lists/7449808', '', '', '0', 1, NULL, '2024-01-01 00:00:00', '2024-01-01 00:00:00', '', NULL, 0)`, subID); err != nil {
		t.Fatalf("insert subscription: %v", err)
	}
	log := newCaptureLogger()
	base := time.Now().Truncate(time.Second)
	client := newTestClient(t, srv, nil)
	deps := testDeps(t, db, t.TempDir(), client, nil)
	deps.Logger = log
	deps.Now = func() time.Time { return base }
	d := deps.normalize(nil)

	job := &queue.Job{Type: queue.JobUpdateSubscription, Payload: []byte(fmt.Sprintf(`{"subscription_id":%d}`, subID))}
	if err := d.handleUpdateSubscription(ctx, job); err != nil {
		t.Fatalf("合集 404 应优雅跳过而非报错: %v", err)
	}
	var lastCheck storage.RawTime
	if err := db.MainRead().QueryRowContext(ctx, `SELECT last_check_at FROM subscriptions WHERE id = ?`, subID).Scan(&lastCheck); err != nil {
		t.Fatalf("查询 last_check_at 失败: %v", err)
	}
	if lastCheck.Null || strings.TrimSpace(lastCheck.Raw) == "" {
		t.Fatalf("404 跳过后仍应刷新 last_check_at: %+v", lastCheck)
	}
	entry, ok := findLogEntry(log, "jobs: 合集订阅不存在或为空，跳过")
	if !ok {
		t.Fatalf("缺少合集跳过告警日志，现有=%+v", log.Snapshot())
	}
	if entry.Level != "warn" {
		t.Fatalf("日志级别=%q want warn", entry.Level)
	}
	if got := fmt.Sprint(entry.Attrs["season_id"]); got != "7449808" {
		t.Fatalf("season_id=%q want 7449808", got)
	}
	if got := fmt.Sprint(entry.Attrs["subscription_id"]); got != "424242" {
		t.Fatalf("subscription_id=%q want 424242", got)
	}
}

// TestJobLogLabelerIncludesBVIDAndTitle 验证队列日志标签解析器覆盖 part/video/bvid/model 四类 payload，
// 且非视频封面（UP 头像）不误报视频字段。
func TestJobLogLabelerIncludesBVIDAndTitle(t *testing.T) {
	db, _ := newTestDB(t, false)
	ctx := context.Background()
	st := newJobStore(db)
	now := st.nowLocalAt(time.Now())
	const vid = int64(880011)
	if _, err := st.saveVideo(ctx, vid, map[string]any{"title": "标签测试视频", "bvid": "BV1LABELTEST"}, now); err != nil {
		t.Fatalf("saveVideo: %v", err)
	}
	if err := st.upsertVideoPart(ctx, vid, bilibili.VideoPart{Cid: 880012, Page: 1, Part: "P1", Duration: 10}, now); err != nil {
		t.Fatalf("upsertVideoPart: %v", err)
	}
	var partID int64
	if err := db.MainRead().QueryRowContext(ctx, `SELECT id FROM video_parts WHERE video_id = ? AND cid = ?`, vid, 880012).Scan(&partID); err != nil {
		t.Fatalf("query part id: %v", err)
	}
	deps := testDeps(t, db, t.TempDir(), nil, nil)
	d := deps.normalize(nil)

	cases := []struct {
		name    string
		payload string
		wantNil bool
	}{
		{"part", fmt.Sprintf(`{"video_part_id":%d}`, partID), false},
		{"video", fmt.Sprintf(`{"video_id":%d}`, vid), false},
		{"bvid", `{"bvid":"BV1LABELTEST"}`, false},
		{"model_video", fmt.Sprintf(`{"model_type":"video","model_id":%d}`, vid), false},
		{"avatar_upper", `{"url":"http://x/a.jpg","type":"avatar","model_type":"upper","model_id":77}`, true},
	}
	for _, tc := range cases {
		job := &queue.Job{Type: queue.JobDownloadVideo, Payload: []byte(tc.payload)}
		attrs := d.jobLogLabeler(ctx, job)
		if tc.wantNil {
			if len(attrs) != 0 {
				t.Fatalf("%s: 不应返回视频字段，got=%v", tc.name, attrs)
			}
			continue
		}
		m := argsMap(attrs)
		if m["bvid"] != "BV1LABELTEST" || m["title"] != "标签测试视频" || fmt.Sprint(m["video_id"]) != "880011" {
			t.Fatalf("%s: attrs=%v, want bvid/title/video_id", tc.name, attrs)
		}
	}
}

// TestScheduledBilibiliTasksSkippedWhileSuspended 验证 suspend 生效期间，依赖 B 站 API 的定时任务
// 不再继续派发（旧行为每 10 分钟继续堆积重复 pending，持续 12 小时可积累 5000+ 任务）。
func TestScheduledBilibiliTasksSkippedWhileSuspended(t *testing.T) {
	ctx := context.Background()
	db, _ := newTestDB(t, false)
	base := time.Date(2026, 12, 28, 15, 0, 0, 0, storage.DefaultLocation())
	deps := testDeps(t, db, t.TempDir(), nil, nil)
	deps.Now = func() time.Time { return base }
	until := base.Add(2 * time.Hour)
	cache := queue.NewCacheStore(db)
	if err := cache.SetString(ctx, queue.CacheKeyBilibiliSuspend, strconv.FormatInt(until.Unix(), 10), 2*time.Hour); err != nil {
		t.Fatalf("写入 suspend 缓存失败: %v", err)
	}
	sched, err := queue.NewScheduler(queue.SchedulerOptions{
		Settings: storage.NewSettingsRepo(db), Locks: queue.NewLockStore(db), Logger: testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := WireScheduler(sched, deps); err != nil {
		t.Fatal(err)
	}
	for _, task := range []string{
		"update_fav", "update_fav_videos", "update_fav_videos_all", "fix_invalid_fav_videos",
		"comments_download", "video_stats", "update_subscription", "no_parts_valid",
	} {
		executed, err := sched.RunTask(ctx, task)
		if err != nil {
			t.Fatalf("%s: RunTask error: %v", task, err)
		}
		if !executed {
			t.Fatalf("%s: 默认配置应执行 handler（返回 executed=false）", task)
		}
	}
	var total int
	if err := db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM go_jobs`).Scan(&total); err != nil {
		t.Fatal(err)
	}
	if total != 0 {
		t.Fatalf("风控暂停期间不应派发新任务，got %d", total)
	}
}

// TestPrepareBilibiliResumeDedupesAndSpreads 验证恢复前处理：重复 pending 去重为 cancelled，
// 剩余任务按错峰 run_at 释放（不再同时到期形成 412 雪崩）。
func TestPrepareBilibiliResumeDedupesAndSpreads(t *testing.T) {
	ctx := context.Background()
	db, _ := newTestDB(t, false)
	base := time.Date(2026, 12, 28, 16, 0, 0, 0, storage.DefaultLocation())
	deps := testDeps(t, db, t.TempDir(), nil, nil)
	deps.Now = func() time.Time { return base }
	d := deps.normalize(nil)
	store := queue.NewJobStore(db)
	for i := 0; i < 3; i++ {
		if _, err := store.Enqueue(ctx, queue.EnqueueRequest{
			Queue: queue.QueueDefault, JobType: queue.JobUpdateFavVideos,
			Payload: favVideosPayload{Fav: 9001, Page: 1}, RunAt: base.Add(-time.Hour),
		}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if _, err := store.Enqueue(ctx, queue.EnqueueRequest{
			Queue: queue.QueueDefault, JobType: queue.JobUpdateSubscription,
			Payload: map[string]any{"subscription_id": 77, "pull_all": false}, RunAt: base.Add(-time.Hour),
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, bvid := range []string{"BV1RESUME001", "BV1RESUME002"} {
		if _, err := store.Enqueue(ctx, queue.EnqueueRequest{
			Queue: queue.QueueDefault, JobType: queue.JobPullVideoInfo,
			Payload: pullVideoInfoPayload{BVID: bvid}, RunAt: base.Add(-time.Hour),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.Enqueue(ctx, queue.EnqueueRequest{
		Queue: queue.QueueDefault, JobType: queue.JobUpdateFavList, Payload: map[string]any{}, RunAt: base.Add(-time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.handleBilibiliSuspendResume(ctx, &queue.Job{Type: queue.JobBilibiliSuspendResume}); err != nil {
		t.Fatalf("resume: %v", err)
	}
	var pendFav, cancelFav, pendSub, cancelSub, pendPull int
	_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM go_jobs WHERE job_type=? AND status='pending'`, queue.JobUpdateFavVideos).Scan(&pendFav)
	_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM go_jobs WHERE job_type=? AND status='cancelled'`, queue.JobUpdateFavVideos).Scan(&cancelFav)
	_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM go_jobs WHERE job_type=? AND status='pending'`, queue.JobUpdateSubscription).Scan(&pendSub)
	_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM go_jobs WHERE job_type=? AND status='cancelled'`, queue.JobUpdateSubscription).Scan(&cancelSub)
	_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM go_jobs WHERE job_type=? AND status='pending'`, queue.JobPullVideoInfo).Scan(&pendPull)
	if pendFav != 1 || cancelFav != 2 {
		t.Fatalf("update_fav_videos pending=%d cancelled=%d, want 1/2", pendFav, cancelFav)
	}
	if pendSub != 1 || cancelSub != 1 {
		t.Fatalf("update_subscription pending=%d cancelled=%d, want 1/1", pendSub, cancelSub)
	}
	if pendPull != 2 {
		t.Fatalf("pull_video_info pending=%d, want 2", pendPull)
	}
	rows, err := db.MainRead().QueryContext(ctx,
		`SELECT job_type, run_at FROM go_jobs WHERE status='pending' AND job_type IN (?,?,?,?,?) ORDER BY run_at, id`,
		queue.JobUpdateFavList, queue.JobUpdateSubscription, queue.JobUpdateFavVideos,
		queue.JobFixInvalidFavVideos, queue.JobPullVideoInfo)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var minRun, maxRun time.Time
	seen := 0
	for rows.Next() {
		var jt, runAt string
		if err := rows.Scan(&jt, &runAt); err != nil {
			t.Fatal(err)
		}
		tm, err := time.ParseInLocation("2006-01-02 15:04:05", runAt, storage.DefaultLocation())
		if err != nil {
			t.Fatalf("parse run_at %q: %v", runAt, err)
		}
		if seen == 0 || tm.Before(minRun) {
			minRun = tm
		}
		if seen == 0 || tm.After(maxRun) {
			maxRun = tm
		}
		seen++
	}
	if seen != 5 {
		t.Fatalf("待错峰 B 站任务 = %d, want 5", seen)
	}
	if !minRun.After(base) {
		t.Fatalf("错峰首个 run_at=%v 应晚于 now=%v", minRun, base)
	}
	if maxRun.Sub(minRun) < 1500*time.Millisecond {
		t.Fatalf("错峰跨度 %v 过小（min=%v max=%v）", maxRun.Sub(minRun), minRun, maxRun)
	}
}

// TestFixInvalidFanoutPerPage 验证 fix_invalid_fav_videos 按收藏夹 media_count/40 逐页派发且页码从 1 开始。
func TestFixInvalidFanoutPerPage(t *testing.T) {
	ctx := context.Background()
	db, _ := newTestDB(t, false)
	base := time.Date(2026, 12, 28, 4, 0, 0, 0, storage.DefaultLocation())
	deps := testDeps(t, db, t.TempDir(), nil, nil)
	deps.Now = func() time.Time { return base }
	d := deps.normalize(nil)
	if err := d.enqueueFixInvalidFavs(ctx); err != nil {
		t.Fatalf("enqueueFixInvalidFavs: %v", err)
	}
	rows, err := db.MainRead().QueryContext(ctx, `SELECT media_count FROM favorite_lists`)
	if err != nil {
		t.Fatal(err)
	}
	want := 0
	for rows.Next() {
		var mc int64
		if err := rows.Scan(&mc); err != nil {
			t.Fatal(err)
		}
		pages := int((mc + 39) / 40)
		if pages < 1 {
			pages = 1
		}
		want += pages
	}
	rows.Close()
	var got, zeroPage, withUnique int
	_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM go_jobs WHERE job_type=?`, queue.JobFixInvalidFavVideos).Scan(&got)
	_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM go_jobs WHERE job_type=? AND payload LIKE '%"page":0%'`, queue.JobFixInvalidFavVideos).Scan(&zeroPage)
	_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM go_jobs WHERE job_type=? AND unique_key LIKE 'fix_invalid_fav_videos:%'`, queue.JobFixInvalidFavVideos).Scan(&withUnique)
	if got != want {
		t.Fatalf("fix_invalid_fav_videos 页任务数=%d want %d", got, want)
	}
	if zeroPage != 0 {
		t.Fatalf("仍存在 page=0 的任务 %d 个", zeroPage)
	}
	if withUnique != got {
		t.Fatalf("带 unique_key 的 fix_invalid 任务=%d want %d", withUnique, got)
	}
}

type scriptedRunner struct {
	exitCode int
	output   string
}

func (r scriptedRunner) Run(ctx context.Context, spec media.CommandSpec) (media.ProcessResult, error) {
	return media.ProcessResult{ExitCode: r.exitCode, Output: r.output}, nil
}

// TestDownloadVideo412DefersAndReleasesDownloadQueue 验证 yt-dlp 412 风控：
// 触发熔断并持久化 suspend、download_queue 归还 pending（retry_count 不变）、
// 返回 DeferError 延后任务而非累计失败。
func TestDownloadVideo412DefersAndReleasesDownloadQueue(t *testing.T) {
	db, _ := newTestDB(t, false)
	ctx := context.Background()
	base := time.Now().Truncate(time.Second)
	cache := queue.NewCacheStore(db)
	hook := NewRiskControlHook(RiskControlHookOptions{
		DB: db, Cache: cache, Now: func() time.Time { return base }, Logger: testLogger(),
		Enqueue: func(ctx context.Context, req queue.EnqueueRequest) (queue.EnqueueResult, error) {
			return queue.NewJobStore(db).Enqueue(ctx, req)
		},
	})
	breaker := bilibili.NewCircuitBreaker(bilibili.BreakerConfig{
		BaseCooldown: 2 * time.Hour, MaxCooldown: 2 * time.Hour,
		Now: func() time.Time { return base }, OnTrip: hook,
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	defer srv.Close()
	client := newTestClient(t, srv, breaker)
	dir := t.TempDir()
	deps := testDeps(t, db, dir, client, nil)
	deps.Cache = cache
	deps.Settings = storage.NewSettingsRepo(db)
	qc := queue.NewDownloadQueueCoordinator(db)
	deps.DownloadQueue = qc
	deps.Now = func() time.Time { return base }
	deps.YTDLP = media.NewYTDLP(media.YTDLPOptions{
		Binary: "yt-dlp", CookieFile: filepath.Join(dir, "cookie.txt"), IgnoreCookies: true,
		Runner: scriptedRunner{exitCode: 1, output: "ERROR: HTTP Error 412: Precondition Failed"},
		Logger: testLogger(),
	})
	d := deps.normalize(nil)

	st := newJobStore(db)
	now := st.nowLocalAt(base)
	const vid = int64(770001)
	if _, err := st.saveVideo(ctx, vid, map[string]any{
		"title": "412风控测试视频", "bvid": "BV1RISK412", "duration": 120,
	}, now); err != nil {
		t.Fatalf("saveVideo: %v", err)
	}
	if err := st.upsertVideoPart(ctx, vid, bilibili.VideoPart{Cid: 770002, Page: 1, Part: "P1", Duration: 120}, now); err != nil {
		t.Fatalf("upsertVideoPart: %v", err)
	}
	var partID int64
	if err := db.MainRead().QueryRowContext(ctx, `SELECT id FROM video_parts WHERE video_id = ? AND cid = ?`, vid, 770002).Scan(&partID); err != nil {
		t.Fatalf("query part: %v", err)
	}
	dqID, _, err := qc.Enqueue(ctx, queue.DownloadQueueRequest{Type: queue.DownloadQueueTypeVideo, VideoID: vid, VideoPartID: partID})
	if err != nil {
		t.Fatalf("download_queue enqueue: %v", err)
	}
	if _, err := qc.MarkRunning(ctx, dqID); err != nil {
		t.Fatalf("download_queue mark running: %v", err)
	}

	job := &queue.Job{ID: 1, Type: queue.JobDownloadVideo, Payload: []byte(fmt.Sprintf(`{"video_part_id":%d,"download_queue_id":%d}`, partID, dqID))}
	err = d.handleDownloadVideo(ctx, job)
	if err != nil {
		t.Fatalf("yt-dlp 412 应归还槽位并干净退出（不累计失败），got %T %v", err, err)
	}
	if !breaker.Open() {
		t.Fatal("412 后熔断器应打开")
	}
	value, ok, _ := cache.GetString(ctx, queue.CacheKeyBilibiliSuspend)
	if !ok || value != strconv.FormatInt(base.Add(2*time.Hour).Unix(), 10) {
		t.Fatalf("suspend 缓存=%q ok=%v want %d", value, ok, base.Add(2*time.Hour).Unix())
	}
	task, err := qc.Get(ctx, dqID)
	if err != nil {
		t.Fatalf("download_queue get: %v", err)
	}
	if task.Status != queue.DownloadQueuePending || task.RetryCount != 0 {
		t.Fatalf("download_queue status=%q retry_count=%d want pending/0", task.Status, task.RetryCount)
	}
	var resume int
	if err := db.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM go_jobs WHERE job_type = ? AND status = ?`,
		queue.JobBilibiliSuspendResume, queue.JobStatusPending).Scan(&resume); err != nil || resume != 1 {
		t.Fatalf("应安排 1 个恢复任务, count=%d err=%v", resume, err)
	}
}

// TestGateBilibiliReleasesDownloadQueueDuringSuspend 验证暂停期间被派发的下载任务
// 不会占用 download_queue running 槽位：归还 pending 并干净退出（不调用处理器/yt-dlp）。
func TestGateBilibiliReleasesDownloadQueueDuringSuspend(t *testing.T) {
	db, _ := newTestDB(t, false)
	ctx := context.Background()
	base := time.Now().Truncate(time.Second)
	cache := queue.NewCacheStore(db)
	qc := queue.NewDownloadQueueCoordinator(db)
	deps := testDeps(t, db, t.TempDir(), nil, nil)
	deps.Cache = cache
	deps.DownloadQueue = qc
	deps.Now = func() time.Time { return base }
	d := deps.normalize(nil)

	if err := cache.SetString(ctx, queue.CacheKeyBilibiliSuspend, strconv.FormatInt(base.Add(time.Hour).Unix(), 10), 2*time.Hour); err != nil {
		t.Fatal(err)
	}
	dqID, _, err := qc.Enqueue(ctx, queue.DownloadQueueRequest{Type: queue.DownloadQueueTypeVideo, VideoID: 61001, VideoPartID: 61002})
	if err != nil {
		t.Fatalf("enqueue dq: %v", err)
	}
	if _, err := qc.MarkRunning(ctx, dqID); err != nil {
		t.Fatalf("mark running: %v", err)
	}
	called := false
	gated := d.gateBilibili(func(ctx context.Context, job *queue.Job) error {
		called = true
		return nil
	})
	job := &queue.Job{Type: queue.JobDownloadVideo, Payload: []byte(fmt.Sprintf(`{"video_part_id":61002,"download_queue_id":%d}`, dqID))}
	if err := gated(ctx, job); err != nil {
		t.Fatalf("暂停期间下载任务应干净退出: %v", err)
	}
	if called {
		t.Fatal("暂停期间不应执行下载处理器")
	}
	task, err := qc.Get(ctx, dqID)
	if err != nil {
		t.Fatalf("get dq: %v", err)
	}
	if task.Status != queue.DownloadQueuePending {
		t.Fatalf("download_queue status=%q want pending", task.Status)
	}
}

// TestCommentAvatarWarningIncludesVideoIdentity 验证评论头像下载失败日志携带 bvid/title/video_id。
func TestCommentAvatarWarningIncludesVideoIdentity(t *testing.T) {
	db, _ := newTestDB(t, false)
	log := newCaptureLogger()
	deps := testDeps(t, db, t.TempDir(), nil, nil)
	deps.Logger = log
	d := deps.normalize(nil)
	ctx := context.Background()
	rawURL := "http://127.0.0.1:1/avatar.jpg"
	attrs := []any{"video_id", int64(123), "bvid", "BV1AVATARLOG", "title", "头像日志标题"}
	if got := d.processCommentAvatar(ctx, rawURL, attrs...); got != rawURL {
		t.Fatalf("下载失败应保留远链: got=%q want %q", got, rawURL)
	}
	entry, ok := findLogEntry(log, "jobs: 评论头像下载失败，保留远链")
	if !ok {
		t.Fatalf("缺少头像下载失败告警，现有=%+v", log.Snapshot())
	}
	if entry.Attrs["bvid"] != "BV1AVATARLOG" || entry.Attrs["title"] != "头像日志标题" {
		t.Fatalf("告警缺少视频身份字段: %+v", entry.Attrs)
	}
}

// TestCommentImageReplacesReadOnlyTargetAtomically 验证评论头像原始文件为只读（模拟旧版
// root:root 0644 遗留文件）、父目录可写时，下载后可通过临时文件 + rename 原子覆盖，
// 不产生权限失败回退远链，也不残留临时文件。
func TestCommentImageReplacesReadOnlyTargetAtomically(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/gif")
		_, _ = w.Write([]byte("new-gif-avatar"))
	}))
	defer srv.Close()

	db, _ := newTestDB(t, false)
	deps := testDeps(t, db, t.TempDir(), nil, nil)
	deps.HTTPClient = srv.Client()
	deps.ImageOptimizer = nil
	d := deps.normalize(nil)
	ctx := context.Background()

	rawURL := srv.URL + "/bfs/face/readonly.gif"
	rel := media.CommentImageRelativePath(media.AvatarsDirName, rawURL, "gif")
	abs := filepath.Join(d.StoragePublic, rel)
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte("old-avatar"), 0o444); err != nil {
		t.Fatal(err)
	}

	got := d.processCommentAvatar(ctx, rawURL)
	want := media.StorageURLForRelative(rel)
	if got != want {
		t.Fatalf("processCommentAvatar=%q want %q", got, want)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		t.Fatalf("read avatar: %v", err)
	}
	if string(data) != "new-gif-avatar" {
		t.Fatalf("avatar content=%q want new-gif-avatar", string(data))
	}
	fi, err := os.Stat(abs)
	if err != nil {
		t.Fatalf("stat avatar: %v", err)
	}
	if fi.Mode().Perm() != 0o644 {
		t.Fatalf("avatar perm=%o want 644", fi.Mode().Perm())
	}
	entries, err := os.ReadDir(filepath.Dir(abs))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Fatalf("残留临时文件: %s", e.Name())
		}
	}
}

// TestEnqueueFavVideosStaggersBulkPages 验证收藏夹批量分页同步任务错峰派发（降低 412 风险）。
func TestEnqueueFavVideosStaggersBulkPages(t *testing.T) {
	db, _ := newTestDB(t, false)
	clearMainTables(t, db)
	ctx := context.Background()
	for _, id := range []int64{9901, 9902} {
		if _, err := db.MainWrite().ExecContext(ctx,
			`INSERT INTO favorite_lists (id, title, cover, ctime, mtime, media_count, cache_image, created_at, updated_at, sort_order)
			 VALUES (?, ?, '', '2024-01-01 00:00:00', '2024-01-01 00:00:00', 100, '', '2024-01-01 00:00:00', '2024-01-01 00:00:00', 0)`,
			id, fmt.Sprintf("错峰收藏夹%d", id)); err != nil {
			t.Fatalf("insert favorite: %v", err)
		}
	}
	base := time.Date(2026, 12, 28, 1, 0, 0, 0, storage.DefaultLocation())
	pool, err := queue.NewPool(db, queue.NewRegistry(), queue.PoolOptions{})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	pool.SetClock(func() time.Time { return base })
	deps := testDeps(t, db, t.TempDir(), nil, nil)
	deps.Now = func() time.Time { return base }
	deps.Pool = pool
	deps.Queue = pool
	d := deps.normalize(pool)
	if err := d.enqueueFavVideos(ctx, true); err != nil {
		t.Fatalf("enqueueFavVideos: %v", err)
	}
	rows, err := db.MainRead().QueryContext(ctx, `SELECT CAST(run_at AS TEXT) FROM go_jobs WHERE job_type = ? ORDER BY id`, queue.JobUpdateFavVideos)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var runAts []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		runAts = append(runAts, s)
	}
	if len(runAts) != 6 {
		t.Fatalf("jobs=%d want 6 (2 favs × 3 pages)", len(runAts))
	}
	if runAts[0] != storage.FormatJobTime(base) {
		t.Fatalf("首条任务应立即执行: run_at=%q want %q", runAts[0], storage.FormatJobTime(base))
	}
	if runAts[5] == runAts[0] {
		t.Fatalf("批量分页任务未错峰: run_at 全为 %q", runAts[0])
	}
	for i := 1; i < len(runAts); i++ {
		if runAts[i] < runAts[i-1] {
			t.Fatalf("run_at 非递增: %v", runAts)
		}
	}
	var pending int
	if err := db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM go_jobs WHERE job_type = ? AND status = ?`, queue.JobUpdateFavVideos, queue.JobStatusPending).Scan(&pending); err != nil || pending != 6 {
		t.Fatalf("pending=%d err=%v", pending, err)
	}
}

// TestRiskControlHookPersistsSuspendAndSchedulesResume 验证 412 风控回调复刻旧版 setSuspend：
// 写入 bilibili:suspend 缓存（值为恢复时间 Unix 秒，TTL=冷却时长）并安排/顺延恢复任务。
func TestRiskControlHookPersistsSuspendAndSchedulesResume(t *testing.T) {
	db, _ := newTestDB(t, false)
	ctx := context.Background()
	base := time.Now().Truncate(time.Second)
	cache := queue.NewCacheStore(db)
	hook := NewRiskControlHook(RiskControlHookOptions{
		DB: db, Cache: cache, Now: func() time.Time { return base }, Logger: testLogger(),
		Enqueue: func(ctx context.Context, req queue.EnqueueRequest) (queue.EnqueueResult, error) {
			return queue.NewJobStore(db).Enqueue(ctx, req)
		},
	})
	until := base.Add(2 * time.Hour)
	hook(until, "HTTP 412", "/x/v3/fav/resource/list")

	value, ok, err := cache.GetString(ctx, queue.CacheKeyBilibiliSuspend)
	if err != nil || !ok || value != strconv.FormatInt(until.Unix(), 10) {
		t.Fatalf("suspend 缓存 = %q ok=%v err=%v, want %d", value, ok, err, until.Unix())
	}
	var expiresAt int64
	if err := db.MainRead().QueryRowContext(ctx, `SELECT expires_at FROM go_cache WHERE key = ?`, queue.CacheKeyBilibiliSuspend).Scan(&expiresAt); err != nil {
		t.Fatalf("查询 go_cache 失败: %v", err)
	}
	if expiresAt != until.Unix() {
		t.Fatalf("go_cache.expires_at=%d want %d", expiresAt, until.Unix())
	}

	var count int
	var runAt, uniqueKey string
	if err := db.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*), CAST(MIN(run_at) AS TEXT), COALESCE(MAX(unique_key), '') FROM go_jobs WHERE job_type = ? AND status = ?`,
		queue.JobBilibiliSuspendResume, queue.JobStatusPending).Scan(&count, &runAt, &uniqueKey); err != nil {
		t.Fatalf("查询恢复任务失败: %v", err)
	}
	if count != 1 || runAt != storage.FormatJobTime(until) || uniqueKey != RiskControlResumeUniqueKey {
		t.Fatalf("恢复任务 count=%d run_at=%q key=%q, want 1/%q/%q", count, runAt, uniqueKey, storage.FormatJobTime(until), RiskControlResumeUniqueKey)
	}

	// 同一轮冷却内再次触发（冷却顺延）：顺延已有 pending 恢复任务，不重复入队。
	until2 := until.Add(time.Hour)
	hook(until2, "again", "/x")
	value, _, _ = cache.GetString(ctx, queue.CacheKeyBilibiliSuspend)
	if value != strconv.FormatInt(until2.Unix(), 10) {
		t.Fatalf("顺延后 suspend 缓存 = %q, want %d", value, until2.Unix())
	}
	var updatedRunAt string
	if err := db.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM go_jobs WHERE job_type = ? AND status = ?`,
		queue.JobBilibiliSuspendResume, queue.JobStatusPending).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if err := db.MainRead().QueryRowContext(ctx,
		`SELECT CAST(run_at AS TEXT) FROM go_jobs WHERE job_type = ? AND status = ?`,
		queue.JobBilibiliSuspendResume, queue.JobStatusPending).Scan(&updatedRunAt); err != nil {
		t.Fatal(err)
	}
	if count != 1 || updatedRunAt != storage.FormatJobTime(until2) {
		t.Fatalf("顺延后 count=%d run_at=%q, want 1/%q", count, updatedRunAt, storage.FormatJobTime(until2))
	}

	// 暂停期间恢复任务应继续延后（不提前清缓存/重置熔断）。
	deps := testDeps(t, db, t.TempDir(), nil, nil)
	deps.Cache = cache
	deps.Now = func() time.Time { return base }
	d := deps.normalize(nil)
	err = d.handleBilibiliSuspendResume(ctx, &queue.Job{Type: queue.JobBilibiliSuspendResume})
	var deferErr *queue.DeferError
	if !errors.As(err, &deferErr) {
		t.Fatalf("暂停中恢复任务应返回 DeferError, got %v", err)
	}
	if deferErr.Until.Unix() != until2.Unix() {
		t.Fatalf("延后 Until=%v want %v", deferErr.Until, until2)
	}

	// 暂停结束后恢复任务清理缓存并重置熔断器，同时触发下载队列处理。
	if err := cache.Delete(ctx, queue.CacheKeyBilibiliSuspend); err != nil {
		t.Fatal(err)
	}
	if err := d.handleBilibiliSuspendResume(ctx, &queue.Job{Type: queue.JobBilibiliSuspendResume}); err != nil {
		t.Fatalf("暂停结束后恢复任务应成功: %v", err)
	}
	if _, ok, _ := cache.Get(ctx, queue.CacheKeyBilibiliSuspend); ok {
		t.Fatal("恢复后 suspend 缓存应被删除")
	}
	if err := db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM go_jobs WHERE job_type = ?`, queue.JobTriggerProcessDownloadQueue).Scan(&count); err != nil || count < 1 {
		t.Fatalf("恢复后应入队 trigger_process_download_queue, count=%d err=%v", count, err)
	}
}

// TestGateBilibiliDefersWhileSuspendedAndOnRiskError 验证 B 站依赖任务门禁：
// suspend 期间不调用上游直接延后；执行中遇 RiskControl 同样延后；普通错误保持原样。
func TestGateBilibiliDefersWhileSuspendedAndOnRiskError(t *testing.T) {
	db, _ := newTestDB(t, false)
	ctx := context.Background()
	base := time.Now().Truncate(time.Second)
	cache := queue.NewCacheStore(db)
	deps := testDeps(t, db, t.TempDir(), nil, nil)
	deps.Cache = cache
	deps.Now = func() time.Time { return base }
	d := deps.normalize(nil)

	future := base.Add(time.Hour)
	if err := cache.SetString(ctx, queue.CacheKeyBilibiliSuspend, strconv.FormatInt(future.Unix(), 10), 2*time.Hour); err != nil {
		t.Fatal(err)
	}
	called := false
	gated := d.gateBilibili(func(ctx context.Context, job *queue.Job) error {
		called = true
		return nil
	})
	var deferErr *queue.DeferError
	err := gated(ctx, &queue.Job{Type: queue.JobUpdateFavVideos})
	if !errors.As(err, &deferErr) {
		t.Fatalf("suspend 期间应返回 DeferError, got %v", err)
	}
	if called {
		t.Fatal("suspend 期间不应执行处理器")
	}
	if deferErr.Until.Unix() != future.Unix() {
		t.Fatalf("Defer Until=%v want %v", deferErr.Until, future)
	}
	if err := cache.Delete(ctx, queue.CacheKeyBilibiliSuspend); err != nil {
		t.Fatal(err)
	}

	// 执行中触发 412：转换为 DeferError（Until 默认 now+2h，因为测试 client 无 OnTrip 钩子）。
	gated = d.gateBilibili(func(ctx context.Context, job *queue.Job) error {
		return &bilibili.RiskControlError{HTTPStatus: http.StatusPreconditionFailed, Endpoint: "/x/v3/fav/resource/list"}
	})
	err = gated(ctx, &queue.Job{Type: queue.JobUpdateFavVideos})
	deferErr = nil
	if !errors.As(err, &deferErr) {
		t.Fatalf("RiskControl 应转换为 DeferError, got %T %v", err, err)
	}
	if deferErr.Until.Unix() != base.Add(bilibili.DefaultSuspendDuration).Unix() {
		t.Fatalf("Defer Until=%v want now+2h", deferErr.Until)
	}

	ordinary := errors.New("ordinary failure")
	gated = d.gateBilibili(func(ctx context.Context, job *queue.Job) error { return ordinary })
	if err := gated(ctx, &queue.Job{Type: queue.JobUpdateFavVideos}); !errors.Is(err, ordinary) {
		t.Fatalf("普通错误不应被改写: %v", err)
	}
}
