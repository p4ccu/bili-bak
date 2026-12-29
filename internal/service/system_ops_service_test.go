package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/bilibili"
	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

type fakeCookieChecker struct {
	ok    bool
	err   error
	calls atomic.Int64
}

func (f *fakeCookieChecker) CheckCookie(context.Context) (bool, error) {
	f.calls.Add(1)
	return f.ok, f.err
}

type fakeTelegramTester struct {
	ok     bool
	err    error
	token  string
	chatID string
	botURL *string
	total  int
}

func (f *fakeTelegramTester) TestConnection(_ context.Context, token, chatID string, botURL *string) (bool, error) {
	f.total++
	f.token, f.chatID = token, chatID
	f.botURL = botURL
	return f.ok, f.err
}

type fakeMailTester struct {
	err     error
	subject string
	body    string
	to      string
	calls   int
}

func (f *fakeMailTester) SendNow(_ context.Context, subject, body, to string) error {
	f.calls++
	f.subject, f.body, f.to = subject, body, to
	return f.err
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func sysJSONResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

const validCookieText = "# Netscape HTTP Cookie File\n.bilibili.com\tTRUE\t/\tFALSE\t2000000000\tSESSDATA\tsess-value\n"

func TestSystemServiceLogPathReadTailClear(t *testing.T) {
	f := newSysSvcFixture(t, false)
	var buf bytes.Buffer
	log := logger.New(&buf, slog.LevelInfo)
	svc := f.service(func(d *SystemServiceDeps) { d.Logger = log })

	if got, known := svc.LogFilePath("laravel"); !known || got != filepath.Join(f.storageRoot, "logs", "laravel.log") {
		t.Fatalf("LogFilePath(laravel) = (%q,%v)", got, known)
	}
	if got, known := svc.LogFilePath("supervisor"); !known || got != "/var/log/supervisord.log" {
		t.Fatalf("LogFilePath(supervisor) = (%q,%v)", got, known)
	}
	if got, known := svc.LogFilePath("bogus"); known || got != "" {
		t.Fatalf("LogFilePath(bogus) = (%q,%v), want (\"\",false)", got, known)
	}
	emptyRoot := &SystemService{}
	if got, known := emptyRoot.LogFilePath("laravel"); !known || got != filepath.Join("storage", "logs", "laravel.log") {
		t.Fatalf("LogFilePath(empty root) = (%q,%v)", got, known)
	}

	path, _ := svc.LogFilePath("laravel")
	if err := os.WriteFile(path, []byte("l1\nl2\nl3\nl4\nl5\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, ok := ReadLogTailFile(path, 2); !ok || got != "l4\nl5" {
		t.Fatalf("ReadLogTailFile(2) = (%q,%v), want l4\\nl5", got, ok)
	}
	if got, ok := ReadLogTailFile(path, 0); !ok || got != "l1\nl2\nl3\nl4\nl5" {
		t.Fatalf("ReadLogTailFile(0) = (%q,%v)", got, ok)
	}
	if got, ok := ReadLogTailFile(filepath.Join(f.storageRoot, "logs", "missing.log"), 10); ok || got != "" {
		t.Fatalf("ReadLogTailFile(missing) = (%q,%v), want (\"\",false)", got, ok)
	}
	if got, ok := ReadLogTailFile(filepath.Join(f.storageRoot, "logs"), 10); ok || got != "" {
		t.Fatalf("ReadLogTailFile(dir) = (%q,%v), want (\"\",false)", got, ok)
	}

	log.Info("before-clear")
	if len(log.Snapshot()) == 0 {
		t.Fatal("日志缓冲写入失败")
	}
	if err := svc.ClearLogFile("laravel"); err != nil {
		t.Fatalf("ClearLogFile(laravel existing): %v", err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Size() != 0 {
		t.Fatalf("日志文件未截断: fi=%v err=%v", fi, err)
	}
	if len(log.Snapshot()) != 0 {
		t.Fatalf("ClearLogFile 应清空环形缓冲，剩余 %d", len(log.Snapshot()))
	}
	// laravel 类型文件不存在也视为成功（只清环形缓冲）。
	log.Info("again")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := svc.ClearLogFile("laravel"); err != nil {
		t.Fatalf("ClearLogFile(laravel missing): %v", err)
	}
	if len(log.Snapshot()) != 0 {
		t.Fatal("laravel 文件缺失时也应清空环形缓冲")
	}
	if err := svc.ClearLogFile("supervisor"); !errors.Is(err, ErrLogFileNotFound) {
		t.Fatalf("ClearLogFile(supervisor missing) err=%v, want ErrLogFileNotFound", err)
	}
	if err := svc.ClearLogFile("unknown"); !errors.Is(err, ErrLogFileNotFound) {
		t.Fatalf("ClearLogFile(unknown) err=%v, want ErrLogFileNotFound", err)
	}
}

func TestSystemServiceQueueStatsMetadataAndTriggers(t *testing.T) {
	f := newSysSvcFixture(t, false)
	ctx := context.Background()
	svc := f.service(nil)
	if _, err := f.db.MainWrite().ExecContext(ctx, `DELETE FROM go_jobs`); err != nil {
		t.Fatal(err)
	}
	if err := svc.EnqueueUpdateFavList(ctx); err != nil {
		t.Fatal(err)
	}
	if err := storage.NewSystemRepo(f.db).EnqueueJob(ctx, "default", "custom_job", nil, 1); err != nil {
		t.Fatal(err)
	}
	total, sampled, items, err := svc.QueueStats(ctx, "default")
	if err != nil || total != 2 || sampled != 2 || len(items) != 2 {
		t.Fatalf("QueueStats(default) total=%d sampled=%d items=%+v err=%v", total, sampled, items, err)
	}
	counts := map[string]int64{}
	for _, it := range items {
		counts[it.Name] = it.Count
	}
	if counts["update_fav_list"] != 1 || counts["custom_job"] != 1 {
		t.Fatalf("QueueStats items = %+v", items)
	}
	if total, sampled, items, err := svc.QueueStats(ctx, "other"); err != nil || total != 0 || sampled != 0 || len(items) != 0 {
		t.Fatalf("QueueStats(other) = (%d,%d,%v,%v)", total, sampled, items, err)
	}

	var expectedDQRows int64
	if err := f.db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM download_queue`).Scan(&expectedDQRows); err != nil {
		t.Fatal(err)
	}
	total, sampled, items, err = svc.QueueStats(ctx, "download_queue")
	if err != nil || total != expectedDQRows || len(items) == 0 {
		t.Fatalf("QueueStats(download_queue) total=%d want=%d items=%+v err=%v", total, expectedDQRows, items, err)
	}
	if expectedDQRows > 500 {
		if sampled != 500 {
			t.Fatalf("download_queue sampled=%d want 500", sampled)
		}
	} else if sampled != total {
		t.Fatalf("download_queue sampled=%d want %d", sampled, total)
	}

	favs, subs, queues, err := svc.MaintenanceMetadata(ctx)
	if err != nil || len(favs) != 43 || len(subs) != 23 {
		t.Fatalf("MaintenanceMetadata favs=%d subs=%d err=%v", len(favs), len(subs), err)
	}
	wantQueues := []string{"default", "fast", "slow", "comments", "comments-batch", "transcode", "bilibili-rate-limit"}
	if strings.Join(queues, ",") != strings.Join(wantQueues, ",") {
		t.Fatalf("queues = %v, want %v", queues, wantQueues)
	}

	if err := svc.EnqueueProcessDownloadQueue(ctx); err != nil {
		t.Fatalf("EnqueueProcessDownloadQueue: %v", err)
	}
	var qName, jobType string
	var maxAttempts int
	if err := f.db.MainRead().QueryRowContext(ctx,
		`SELECT queue, job_type, max_attempts FROM go_jobs ORDER BY id DESC LIMIT 1`).Scan(&qName, &jobType, &maxAttempts); err != nil {
		t.Fatal(err)
	}
	if qName != "fast" || jobType != "trigger_process_download_queue" || maxAttempts != 1 {
		t.Fatalf("process queue job queue=%q type=%q max=%d", qName, jobType, maxAttempts)
	}

	ft := &fakeTelegramTester{ok: true}
	svcT := f.service(func(d *SystemServiceDeps) { d.TelegramTester = ft })
	if !svcT.TestTelegramConnection(ctx, "tok", "chat", nil) {
		t.Fatal("Telegram 测试连接应成功")
	}
	if ft.total != 1 || ft.token != "tok" || ft.chatID != "chat" {
		t.Fatalf("telegram tester args = %+v", ft)
	}
	ft.err = errors.New("tg failed")
	if svcT.TestTelegramConnection(ctx, "tok", "chat", nil) {
		t.Fatal("Telegram 测试连接出错应返回 false")
	}
	if (&SystemService{}).TestTelegramConnection(ctx, "tok", "chat", nil) {
		t.Fatal("未注入 telegramTester 应返回 false")
	}

	fm := &fakeMailTester{}
	svcM := f.service(func(d *SystemServiceDeps) { d.MailTester = fm })
	if err := svcM.TestMailConnection(ctx); err != nil {
		t.Fatalf("TestMailConnection: %v", err)
	}
	if fm.calls != 1 || fm.subject != "mybili 邮件推送测试" || fm.to != "" || !strings.Contains(fm.body, "2026-01-02 03:04:05") {
		t.Fatalf("mail tester args = %+v", fm)
	}
	fm.err = errors.New("mail failed")
	if err := svcM.TestMailConnection(ctx); !errors.Is(err, fm.err) {
		t.Fatalf("TestMailConnection err=%v, want mail failed", err)
	}
	if err := (&SystemService{}).TestMailConnection(ctx); err == nil {
		t.Fatal("未注入 mailTester 应报错")
	}

	// 空服务（未注入 repo/CLI）错误分支。
	empty := &SystemService{}
	if _, _, _, err := empty.QueueStats(ctx, "download_queue"); err == nil {
		t.Fatal("download_queue 未注入 repo 应报错")
	}
	if _, _, _, err := empty.MaintenanceMetadata(ctx); err == nil {
		t.Fatal("MaintenanceMetadata 未注入 repo 应报错")
	}
	if err := empty.EnqueueProcessDownloadQueue(ctx); err == nil {
		t.Fatal("EnqueueProcessDownloadQueue 未注入 repo 应报错")
	}

	// CookieSuspendUntil：命中未过期时间 / 过期 / 非法 / nil。
	cache := queue.NewCacheStore(f.db)
	if _, ok := svc.CookieSuspendUntil(ctx); ok {
		t.Fatal("无 suspend 缓存时应返回 false")
	}
	until := f.now.Add(time.Hour)
	if err := cache.SetString(ctx, queue.CacheKeyBilibiliSuspend, strconv.FormatInt(until.Unix(), 10), time.Hour); err != nil {
		t.Fatal(err)
	}
	gotUntil, ok := svc.CookieSuspendUntil(ctx)
	if !ok || !gotUntil.Equal(until) {
		t.Fatalf("CookieSuspendUntil = (%v,%v), want %v/true", gotUntil, ok, until)
	}
	if err := cache.SetString(ctx, queue.CacheKeyBilibiliSuspend, strconv.FormatInt(f.now.Add(-time.Hour).Unix(), 10), time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.CookieSuspendUntil(ctx); ok {
		t.Fatal("过期 suspend 应返回 false")
	}
	if err := cache.SetString(ctx, queue.CacheKeyBilibiliSuspend, "not-a-timestamp", time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.CookieSuspendUntil(ctx); ok {
		t.Fatal("非法 suspend 值应返回 false")
	}
	var nilSvc *SystemService
	if _, ok := nilSvc.CookieSuspendUntil(ctx); ok {
		t.Fatal("nil service 应返回 false")
	}
}

func clearCookieSuspendCache(t *testing.T, db *storage.DBManager) {
	t.Helper()
	if _, err := db.MainWrite().ExecContext(context.Background(), `DELETE FROM go_cache WHERE key = ?`, queue.CacheKeyBilibiliSuspend); err != nil {
		t.Fatal(err)
	}
}

func TestSystemServiceValidateCookieContentAndCheckers(t *testing.T) {
	f := newSysSvcFixture(t, false)
	ctx := context.Background()
	if got := formatCookieSuspendUntil(time.Time{}); got != "" {
		t.Fatalf("formatCookieSuspendUntil(zero) = %q, want empty", got)
	}
	expectedUntil := time.Date(2026, 1, 2, 4, 4, 5, 0, storage.DefaultLocation())
	if got := formatCookieSuspendUntil(expectedUntil); got != "2026-01-02 04:04:05" {
		t.Fatalf("formatCookieSuspendUntil = %q", got)
	}

	// 格式无效 / 缺少 SESSDATA：均不触发上游校验。
	checker := &fakeCookieChecker{ok: true}
	svc := f.service(func(d *SystemServiceDeps) { d.CookieChecker = checker })
	clearCookieSuspendCache(t, f.db)
	res := svc.ValidateCookieContent(ctx, "not-a-cookie")
	if res.FormatValid || res.CookieCount != 0 || res.Reason == "" || checker.calls.Load() != 0 {
		t.Fatalf("非法格式结果 = %+v calls=%d", res, checker.calls.Load())
	}
	noSession := ".bilibili.com\tTRUE\t/\tFALSE\t2000000000\tDedeUserID\t12345\n"
	res = svc.ValidateCookieContent(ctx, noSession)
	if !res.FormatValid || res.CookieCount != 1 || res.HasSESSDATA || res.Logged || res.Reason == "" || checker.calls.Load() != 0 {
		t.Fatalf("缺 SESSDATA 结果 = %+v calls=%d", res, checker.calls.Load())
	}

	// 风控暂停期间不发起登录校验，返回 suspended + 截止时间。
	until := f.now.Add(time.Hour)
	if err := queue.NewCacheStore(f.db).SetString(ctx, queue.CacheKeyBilibiliSuspend, strconv.FormatInt(until.Unix(), 10), time.Hour); err != nil {
		t.Fatal(err)
	}
	res = svc.ValidateCookieContent(ctx, validCookieText)
	if !res.FormatValid || !res.HasSESSDATA || !res.Suspended || res.Logged || res.SuspendUntil != "2026-01-02 04:04:05" || checker.calls.Load() != 0 {
		t.Fatalf("suspend 期间结果 = %+v calls=%d", res, checker.calls.Load())
	}
	clearCookieSuspendCache(t, f.db)

	// Checker 成功 / 未登录 / 普通错误 / 风控错误。
	res = svc.ValidateCookieContent(ctx, validCookieText)
	if !res.Logged || res.Suspended || res.Reason != "" || checker.calls.Load() != 1 {
		t.Fatalf("checker ok 结果 = %+v calls=%d", res, checker.calls.Load())
	}
	if !svc.CheckCookieValid(ctx, validCookieText) {
		t.Fatal("CheckCookieValid 应为 true")
	}
	checker.ok = false
	res = svc.ValidateCookieContent(ctx, validCookieText)
	if res.Logged || !res.FormatValid || !res.HasSESSDATA || res.Reason == "" {
		t.Fatalf("checker not logged 结果 = %+v", res)
	}
	if svc.CheckCookieValid(ctx, validCookieText) {
		t.Fatal("CheckCookieValid 应为 false")
	}
	checker.err = errors.New("network down")
	res = svc.ValidateCookieContent(ctx, validCookieText)
	if res.Logged || res.Suspended || !strings.Contains(res.Reason, "登录校验请求失败") {
		t.Fatalf("checker 普通错误结果 = %+v", res)
	}
	checker.err = &bilibili.RiskControlError{HTTPStatus: http.StatusPreconditionFailed, Endpoint: "/x/web-interface/nav"}
	res = svc.ValidateCookieContent(ctx, validCookieText)
	if res.Logged || !res.Suspended || res.Reason == "" {
		t.Fatalf("checker 风控错误结果 = %+v", res)
	}
	// 风控错误 + 已有 suspend 缓存时携带 suspend_until。
	if err := queue.NewCacheStore(f.db).SetString(ctx, queue.CacheKeyBilibiliSuspend, strconv.FormatInt(until.Unix(), 10), time.Hour); err != nil {
		t.Fatal(err)
	}
	res = svc.ValidateCookieContent(ctx, validCookieText)
	if !res.Suspended || res.SuspendUntil != "2026-01-02 04:04:05" {
		t.Fatalf("checker 风控错误 + 缓存结果 = %+v", res)
	}
	clearCookieSuspendCache(t, f.db)

	// HTTP 兜底路径（cookieChecker=nil）：成功 / 未登录 / 非法 JSON / 传输错误。
	var requests atomic.Int64
	var gotCookie, gotUA, gotReferer string
	httpSvc := f.service(nil)
	httpSvc.cookieChecker = nil
	httpSvc.httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests.Add(1)
		gotCookie = req.Header.Get("Cookie")
		gotUA = req.Header.Get("User-Agent")
		gotReferer = req.Header.Get("Referer")
		return sysJSONResponse(http.StatusOK, `{"code":0,"data":{"isLogin":true}}`), nil
	})}
	res = httpSvc.ValidateCookieContent(ctx, validCookieText)
	if !res.Logged || res.Suspended || res.Reason != "" || !strings.Contains(gotCookie, "SESSDATA=sess-value") {
		t.Fatalf("HTTP 校验成功结果 = %+v cookie=%q", res, gotCookie)
	}
	if gotUA == "" || gotReferer == "" || requests.Load() != 1 {
		t.Fatalf("HTTP 校验请求头缺失: ua=%q referer=%q requests=%d", gotUA, gotReferer, requests.Load())
	}
	httpSvc.httpClient.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return sysJSONResponse(http.StatusOK, `{"code":0,"data":{"isLogin":false}}`), nil
	})
	res = httpSvc.ValidateCookieContent(ctx, validCookieText)
	if res.Logged || res.Reason == "" {
		t.Fatalf("HTTP 未登录结果 = %+v", res)
	}
	httpSvc.httpClient.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return sysJSONResponse(http.StatusOK, `{bad`), nil
	})
	res = httpSvc.ValidateCookieContent(ctx, validCookieText)
	if res.Logged || !strings.Contains(res.Reason, "解析失败") {
		t.Fatalf("HTTP 非法 JSON 结果 = %+v", res)
	}
	httpSvc.httpClient.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("dial failed")
	})
	res = httpSvc.ValidateCookieContent(ctx, validCookieText)
	if res.Logged || !strings.Contains(res.Reason, "登录校验请求失败") {
		t.Fatalf("HTTP 传输错误结果 = %+v", res)
	}
}

func sysLastJob(t *testing.T, db *storage.DBManager) (string, string) {
	t.Helper()
	var jobType, payload string
	if err := db.MainRead().QueryRowContext(context.Background(),
		`SELECT job_type, payload FROM go_jobs WHERE job_type IN ('run_cli_command','queue_flush','horizon_clear') ORDER BY id DESC LIMIT 1`).
		Scan(&jobType, &payload); err != nil {
		t.Fatalf("查询维护任务失败: %v", err)
	}
	return jobType, payload
}

func TestSystemServiceMaintenanceQueuedCommands(t *testing.T) {
	f := newSysSvcFixture(t, false)
	ctx := context.Background()
	svc := f.service(nil)

	cases := []struct {
		name     string
		params   map[string]any
		wantCmd  string
		wantArgs []string
	}{
		{"sync-fav-list", map[string]any{"command": "sync-fav-list"}, "app:sync-media", []string{"--fav-list"}},
		{"sync-target-fav", map[string]any{"command": "sync-target", "type": "fav", "favId": "123", "page1": true, "pullAll": true}, "app:sync-media", []string{"--fav-videos", "--fav=123", "--fav-page=1", "--pull-all"}},
		{"sync-target-fav-only", map[string]any{"command": "sync-target", "type": "fav"}, "app:sync-media", []string{"--fav-videos"}},
		{"sync-target-sub", map[string]any{"command": "sync-target", "type": "sub", "subId": "456"}, "app:sync-media", []string{"--subscriptions", "--subscription=456"}},
		{"sync-all-favs", map[string]any{"command": "sync-all-favs"}, "app:sync-media", []string{"--fav-videos"}},
		{"sync-all-subs", map[string]any{"command": "sync-all-subs", "pullAll": true}, "app:sync-media", []string{"--subscriptions", "--pull-all"}},
		{"scan-cover", map[string]any{"command": "scan-cover", "target": "VIDEO", "id": "789"}, "app:scan-cover-image", []string{"--target=video", "--id=789"}},
		{"scan-cover-upper", map[string]any{"command": "scan-cover", "target": "upper"}, "app:scan-cover-image", []string{"--target=upper"}},
		{"transcode-all", map[string]any{"command": "transcode-all"}, "app:transcode-all", []string{}},
		{"download-comments", map[string]any{"command": "download-comments"}, "app:download-all-comments", []string{}},
		{"download-tags", map[string]any{"command": "download-tags"}, "app:download-tags", []string{}},
		{"download-danmaku", map[string]any{"command": "download-danmaku"}, "app:danmaku-download", []string{}},
		{"update-stats", map[string]any{"command": "update-stats"}, "app:update-video-stats", []string{}},
		{"scan-video-file", map[string]any{"command": "scan-video-file"}, "app:scan-video-file", []string{}},
		{"sync-mobile-videos", map[string]any{"command": "sync-mobile-videos"}, "app:sync-mobile-videos", []string{}},
		{"optimize-images", map[string]any{"command": "optimize-images"}, "app:optimize-images", []string{}},
		{"fix-freeze-status", map[string]any{"command": "fix-freeze-status"}, "app:fix-freeze-status", []string{}},
		{"process-download-queue", map[string]any{"command": "process-download-queue"}, "app:process-download-queue", []string{}},
		{"update-no-parts", map[string]any{"command": "update-no-parts", "id": 9988, "force": true}, "app:update-no-parts-valid-video", []string{"--id=9988", "--force"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := f.db.MainWrite().ExecContext(ctx, `DELETE FROM go_jobs`); err != nil {
				t.Fatal(err)
			}
			if err := svc.RunMaintenanceCommand(ctx, tc.params); err != nil {
				t.Fatalf("RunMaintenanceCommand(%s): %v", tc.name, err)
			}
			jobType, payload := sysLastJob(t, f.db)
			if jobType != queue.JobRunCLICommand {
				t.Fatalf("%s job_type=%q want %s", tc.name, jobType, queue.JobRunCLICommand)
			}
			var parsed struct {
				Command string   `json:"command"`
				Args    []string `json:"args"`
			}
			if err := json.Unmarshal([]byte(payload), &parsed); err != nil {
				t.Fatalf("解析 payload: %v (%s)", err, payload)
			}
			if parsed.Command != tc.wantCmd || strings.Join(parsed.Args, "|") != strings.Join(tc.wantArgs, "|") {
				t.Fatalf("%s cmd=%q args=%q, want %q/%q", tc.name, parsed.Command, parsed.Args, tc.wantCmd, tc.wantArgs)
			}
		})
	}

	if _, err := f.db.MainWrite().ExecContext(ctx, `DELETE FROM go_jobs`); err != nil {
		t.Fatal(err)
	}
	if err := svc.RunMaintenanceCommand(ctx, map[string]any{"command": "clear-queue", "queue": "all"}); err != nil {
		t.Fatal(err)
	}
	if jobType, payload := sysLastJob(t, f.db); jobType != queue.JobQueueFlush || payload != "{}" {
		t.Fatalf("clear-queue all = %q %s", jobType, payload)
	}
	if _, err := f.db.MainWrite().ExecContext(ctx, `DELETE FROM go_jobs`); err != nil {
		t.Fatal(err)
	}
	if err := svc.RunMaintenanceCommand(ctx, map[string]any{"command": "clear-queue", "queue": "fast"}); err != nil {
		t.Fatal(err)
	}
	if jobType, payload := sysLastJob(t, f.db); jobType != queue.JobHorizonClear || !strings.Contains(payload, `"queue":"fast"`) {
		t.Fatalf("clear-queue fast = %q %s", jobType, payload)
	}
}

func TestSystemServiceMaintenanceValidationAndSync(t *testing.T) {
	f := newSysSvcFixture(t, false)
	ctx := context.Background()
	svc := f.service(nil)

	badParams := []struct {
		name   string
		params map[string]any
	}{
		{"invalid-sub-id", map[string]any{"command": "sync-target", "type": "sub", "subId": "12abc"}},
		{"invalid-scan-target", map[string]any{"command": "scan-cover", "target": "bogus"}},
		{"invalid-scan-id", map[string]any{"command": "scan-cover", "target": "video", "id": "abc"}},
		{"invalid-no-parts-id", map[string]any{"command": "update-no-parts", "id": "../1"}},
		{"invalid-clear-queue-path", map[string]any{"command": "clear-queue", "queue": "../etc"}},
		{"invalid-clear-queue-meta", map[string]any{"command": "clear-queue", "queue": "fast;rm -rf"}},
		{"invalid-clear-queue-empty", map[string]any{"command": "clear-queue", "queue": ""}},
		{"unknown-command", map[string]any{"command": "no-such"}},
		{"empty-command", map[string]any{}},
	}
	for _, tc := range badParams {
		if err := svc.RunMaintenanceCommand(ctx, tc.params); err == nil {
			t.Errorf("%s: RunMaintenanceCommand(%+v) 应报错", tc.name, tc.params)
		}
	}
	if err := svc.RunMaintenanceCommand(ctx, map[string]any{"command": "no-such"}); !errors.Is(err, ErrUnknownCommand) {
		t.Fatalf("未知命令 err=%v, want ErrUnknownCommand", err)
	}
	noCLI := f.service(nil)
	noCLI.cliRegistry = nil
	if err := noCLI.RunMaintenanceCommand(ctx, map[string]any{"command": "download-diagnose"}); err == nil || !strings.Contains(err.Error(), "CLI Registry 未初始化") {
		t.Fatalf("nil CLI registry err=%v", err)
	}
	// 真实同步命令走 CLI Registry（只读诊断）不应报错。
	if err := svc.RunMaintenanceCommand(ctx, map[string]any{"command": "download-diagnose"}); err != nil {
		t.Fatalf("sync download-diagnose: %v", err)
	}
	if err := svc.RunMaintenanceCommand(ctx, map[string]any{
		"command": "download-diagnose", "pruneInvalid": true, "resetStale": true, "staleHours": 9999,
	}); err != nil {
		t.Fatalf("sync download-diagnose with filters: %v", err)
	}
}
