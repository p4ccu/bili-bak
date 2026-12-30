package queue

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/storage"
)

type fakeDetailsProvider struct {
	downloaded *VideoDownloadedDetails
	frozen     *VideoFrozenDetails
	err        error
}

func (p *fakeDetailsProvider) VideoDownloadedDetails(ctx context.Context, videoPartID int64) (*VideoDownloadedDetails, error) {
	if p.err != nil {
		return nil, p.err
	}
	if p.downloaded == nil {
		return nil, nil
	}
	cp := *p.downloaded
	return &cp, nil
}

func (p *fakeDetailsProvider) VideoFrozenDetails(ctx context.Context, videoID int64) (*VideoFrozenDetails, error) {
	if p.err != nil {
		return nil, p.err
	}
	if p.frozen == nil {
		return nil, nil
	}
	cp := *p.frozen
	return &cp, nil
}

func TestShouldNotifyVideoFrozenTransition(t *testing.T) {
	cases := []struct {
		old, new bool
		want     bool
	}{
		{false, true, true},
		{true, true, false},
		{false, false, false},
		{true, false, false},
	}
	for _, tc := range cases {
		if got := ShouldNotifyVideoFrozen(tc.old, tc.new); got != tc.want {
			t.Errorf("ShouldNotifyVideoFrozen(%v,%v) = %v, want %v", tc.old, tc.new, got, tc.want)
		}
	}
}

func TestNotifierRegisterAndEnqueueEvents(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	store := NewJobStore(env.DB)
	fixed := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	notifier := NewNotifier(NotifierDeps{
		Settings: env.Settings,
		Enqueuer: store,
		Now:      func() time.Time { return fixed },
	})

	reg := NewRegistry()
	notifier.Register(reg)
	for _, jobType := range []string{JobNotifyCookieExpired, JobNotifyVideoDownloaded, JobNotifyVideoFrozen, JobSendMail} {
		if _, ok := reg.Handler(jobType); !ok {
			t.Errorf("Register 后缺少处理器: %s", jobType)
		}
	}

	cookieRes, err := notifier.EnqueueCookieExpired(ctx)
	if err != nil || cookieRes.ID == 0 {
		t.Fatalf("EnqueueCookieExpired = (%+v,%v)", cookieRes, err)
	}
	cookieJob, _ := store.Get(ctx, cookieRes.ID)
	if cookieJob.Queue != QueueFast || cookieJob.Type != JobNotifyCookieExpired || cookieJob.MaxAttempts != 1 {
		t.Errorf("cookie 通知任务字段异常: %+v", cookieJob)
	}
	var cookiePayload NotifyCookieExpiredPayload
	if err := cookieJob.Decode(&cookiePayload); err != nil {
		t.Fatalf("Decode 失败: %v", err)
	}
	if cookiePayload.OccurredAt != storage.FormatJobTime(fixed) {
		t.Errorf("occurred_at = %q, want %q", cookiePayload.OccurredAt, storage.FormatJobTime(fixed))
	}

	dlRes, err := notifier.EnqueueVideoDownloaded(ctx, 10, 20)
	if err != nil {
		t.Fatalf("EnqueueVideoDownloaded 失败: %v", err)
	}
	dlJob, _ := store.Get(ctx, dlRes.ID)
	if dlJob.Queue != QueueFast || dlJob.Type != JobNotifyVideoDownloaded || dlJob.MaxAttempts != 1 {
		t.Errorf("下载完成通知任务字段异常: %+v", dlJob)
	}
	var dlPayload NotifyVideoDownloadedPayload
	_ = dlJob.Decode(&dlPayload)
	if dlPayload.VideoID != 10 || dlPayload.VideoPartID != 20 {
		t.Errorf("下载完成 payload = %+v", dlPayload)
	}

	frozenRes, err := notifier.EnqueueVideoFrozen(ctx, 30)
	if err != nil {
		t.Fatalf("EnqueueVideoFrozen 失败: %v", err)
	}
	frozenJob, _ := store.Get(ctx, frozenRes.ID)
	if frozenJob.Queue != QueueFast || frozenJob.Type != JobNotifyVideoFrozen || frozenJob.MaxAttempts != 1 {
		t.Errorf("冻结通知任务字段异常: %+v", frozenJob)
	}
	if string(frozenJob.Payload) != `{"video":30}` {
		t.Errorf("冻结 payload = %q, want {\"video\":30}（键名与规则表一致）", string(frozenJob.Payload))
	}

	// 未注入入队器时 Enqueue* 报错。
	bare := NewNotifier(NotifierDeps{Settings: env.Settings})
	if _, err := bare.EnqueueVideoFrozen(ctx, 1); err == nil {
		t.Error("未注入入队器应报错")
	}
}

func TestNotifierShouldNotifyCookieExpiredDedupe24h(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	clock := newFakeClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	cache := NewCacheStore(env.DB)
	cache.SetClock(clock.Now)
	notifier := NewNotifier(NotifierDeps{Settings: env.Settings, Cache: cache})

	first, err := notifier.ShouldNotifyCookieExpired(ctx)
	if err != nil || !first {
		t.Fatalf("首次 ShouldNotifyCookieExpired = (%v,%v), want true", first, err)
	}
	second, err := notifier.ShouldNotifyCookieExpired(ctx)
	if err != nil || second {
		t.Fatalf("24h 内二次调用 = (%v,%v), want false", second, err)
	}
	clock.Advance(25 * time.Hour)
	third, err := notifier.ShouldNotifyCookieExpired(ctx)
	if err != nil || !third {
		t.Fatalf("24h 后调用 = (%v,%v), want true", third, err)
	}

	// 未注入 CacheStore 时恒为 true（不阻断通知）。
	plain := NewNotifier(NotifierDeps{Settings: env.Settings})
	if ok, err := plain.ShouldNotifyCookieExpired(ctx); err != nil || !ok {
		t.Errorf("无缓存时 = (%v,%v), want true", ok, err)
	}
}

func TestNotifierHandleEventsSendsTelegramAndQueuesMail(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	store := NewJobStore(env.DB)
	srv, recorded := newTelegramRecorder(t, http.StatusOK, `{"ok":true}`)

	env.setSetting(t, storage.SettingTelegramBotEnabled, "on")
	env.setSetting(t, storage.SettingTelegramBotToken, "TOKEN-N")
	env.setSetting(t, storage.SettingTelegramChatID, "77")
	env.setSetting(t, storage.SettingTelegramBotAPIURL, srv.URL)
	env.setSetting(t, storage.SettingMailConfig, map[string]any{
		"host": "smtp.example.test", "port": 465, "to": "to@example.test",
	})

	fixed := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	notifier := NewNotifier(NotifierDeps{
		Settings: env.Settings,
		Telegram: NewTelegramSender(env.Settings, nil, srv.Client()),
		Enqueuer: store,
		Details: &fakeDetailsProvider{
			downloaded: &VideoDownloadedDetails{
				Title: "A <B> & C", Part: "P1 开头", Duration: 65, FileSize: 1572864, Source: "BV1xx",
			},
			frozen: &VideoFrozenDetails{
				VideoID: 30, Title: "冻结稿件", BVID: "BV1zz",
				Parts: []VideoFrozenPartDetails{
					{Page: 1, Title: "第一P", FileSize: 1048576},
					{Page: 2, Title: "第二P", FileSize: 2097152},
				},
			},
		},
		Now: func() time.Time { return fixed },
	})

	// 1) Cookie 过期：Telegram HTML + 邮件入队。
	job := &Job{ID: 1, Type: JobNotifyCookieExpired, Payload: json.RawMessage(`{}`)}
	if err := notifier.HandleCookieExpired(ctx, job); err != nil {
		t.Fatalf("HandleCookieExpired 失败: %v", err)
	}
	calls := recorded()
	if len(calls) != 1 {
		t.Fatalf("Telegram 请求次数 = %d, want 1", len(calls))
	}
	if calls[0].ParseMod != TelegramParseModeHTML || !strings.Contains(calls[0].Text, "Cookie Expired") {
		t.Errorf("Cookie 过期消息异常: %+v", calls[0])
	}
	if !strings.Contains(calls[0].Text, "2026-03-04 13:06:07") {
		t.Errorf("Cookie 过期消息应含 Asia/Shanghai 时间: %q", calls[0].Text)
	}
	mailJobs := jobsByType(t, env, JobSendMail)
	if len(mailJobs) != 1 {
		t.Fatalf("邮件任务数 = %d, want 1", len(mailJobs))
	}
	var mailPayload SendMailPayload
	if err := mailJobs[0].Decode(&mailPayload); err != nil {
		t.Fatalf("Decode 邮件 payload 失败: %v", err)
	}
	if mailJobs[0].Queue != QueueMail || !strings.Contains(mailPayload.Subject, "Cookie") || !strings.Contains(mailPayload.Body, "Cookie Expired") {
		t.Errorf("邮件任务异常: job=%+v payload=%+v", mailJobs[0], mailPayload)
	}

	// 2) 分 P 下载完成。
	dlJob := &Job{ID: 2, Type: JobNotifyVideoDownloaded, Payload: json.RawMessage(`{"video_id":10,"video_part_id":20}`)}
	if err := notifier.HandleVideoDownloaded(ctx, dlJob); err != nil {
		t.Fatalf("HandleVideoDownloaded 失败: %v", err)
	}
	calls = recorded()
	if len(calls) != 2 {
		t.Fatalf("Telegram 请求次数 = %d, want 2", len(calls))
	}
	text := calls[1].Text
	if !strings.Contains(text, "Video Download Completed") || !strings.Contains(text, "A &lt;B&gt; &amp; C") {
		t.Errorf("下载完成消息异常: %q", text)
	}
	if !strings.Contains(text, "Duration: 01:05") || !strings.Contains(text, "File Size: 1.5 MB") {
		t.Errorf("下载完成消息缺少时长/大小: %q", text)
	}
	if !strings.Contains(text, "Source: BV1xx") || !strings.Contains(text, "Part: P1 开头") {
		t.Errorf("下载完成消息缺少来源/分 P: %q", text)
	}
	if mailJobs := jobsByType(t, env, JobSendMail); len(mailJobs) != 2 {
		t.Errorf("下载完成应再入队 1 封邮件: %d", len(mailJobs))
	}

	// 3) 视频冻结。
	frozenJob := &Job{ID: 3, Type: JobNotifyVideoFrozen, Payload: json.RawMessage(`{"video":30}`)}
	if err := notifier.HandleVideoFrozen(ctx, frozenJob); err != nil {
		t.Fatalf("HandleVideoFrozen 失败: %v", err)
	}
	calls = recorded()
	if len(calls) != 3 {
		t.Fatalf("Telegram 请求次数 = %d, want 3", len(calls))
	}
	text = calls[2].Text
	if !strings.Contains(text, "Video Frozen") || !strings.Contains(text, "冻结稿件") || !strings.Contains(text, "BV1zz") {
		t.Errorf("冻结消息异常: %q", text)
	}
	if !strings.Contains(text, "Parts: 2") || !strings.Contains(text, "Total File Size: 3 MB") {
		t.Errorf("冻结消息缺少分 P/总大小: %q", text)
	}
	if !strings.Contains(text, "- P1 第一P (1 MB)") || !strings.Contains(text, "- P2 第二P (2 MB)") {
		t.Errorf("冻结消息缺少分 P 明细: %q", text)
	}
	if mailJobs := jobsByType(t, env, JobSendMail); len(mailJobs) != 3 {
		t.Errorf("冻结事件应再入队 1 封邮件: %d", len(mailJobs))
	}

	// 4) 详情提供者缺失/报错时降级为最小文案，不失败。
	fallback := NewNotifier(NotifierDeps{
		Settings: env.Settings,
		Telegram: NewTelegramSender(env.Settings, nil, srv.Client()),
		Enqueuer: store,
		Details:  &fakeDetailsProvider{err: errTestDetails},
	})
	if err := fallback.HandleVideoFrozen(ctx, &Job{ID: 4, Payload: json.RawMessage(`{"video":31}`)}); err != nil {
		t.Fatalf("详情失败时应降级而非报错: %v", err)
	}
	calls = recorded()
	if !strings.Contains(calls[len(calls)-1].Text, "Video #31") {
		t.Errorf("降级文案异常: %q", calls[len(calls)-1].Text)
	}

	// 5) Telegram 失败 → 处理器返回错误（记录到 go_jobs.last_error）。
	badSrv, _ := newTelegramRecorder(t, http.StatusInternalServerError, `{"ok":false,"description":"boom"}`)
	env.setSetting(t, storage.SettingTelegramBotAPIURL, badSrv.URL)
	failing := NewNotifier(NotifierDeps{
		Settings: env.Settings,
		Telegram: NewTelegramSender(env.Settings, nil, badSrv.Client()),
		Enqueuer: store,
	})
	err := failing.HandleCookieExpired(ctx, &Job{ID: 5, Payload: json.RawMessage(`{}`)})
	if err == nil || !strings.Contains(err.Error(), "telegram") {
		t.Errorf("Telegram 失败应返回错误: %v", err)
	}
}

func jobsByType(t *testing.T, env *queueEnv, jobType string) []Job {
	t.Helper()
	jobs, err := NewJobStore(env.DB).List(context.Background(), JobFilter{Type: jobType})
	if err != nil {
		t.Fatalf("List(%s) 失败: %v", jobType, err)
	}
	return jobs
}

var errTestDetails = errors.New("details unavailable")

func TestNotifierUnconfiguredSkipsWithoutError(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	store := NewJobStore(env.DB)
	srv, recorded := newTelegramRecorder(t, http.StatusOK, `{"ok":true}`)
	env.setSetting(t, storage.SettingTelegramBotAPIURL, srv.URL) // 未开启，仅设置 URL

	var buf strings.Builder
	notifier := NewNotifier(NotifierDeps{
		Settings: env.Settings,
		Logger:   logger.New(&buf, slog.LevelDebug),
		Enqueuer: store,
	})

	// 未启用 Telegram、未配置邮件 → 三类事件处理器都应静默跳过（不报错、不发请求、不入队邮件）。
	for _, job := range []*Job{
		{ID: 1, Type: JobNotifyCookieExpired, Payload: json.RawMessage(`{}`)},
		{ID: 2, Type: JobNotifyVideoDownloaded, Payload: json.RawMessage(`{"video_id":1,"video_part_id":2}`)},
		{ID: 3, Type: JobNotifyVideoFrozen, Payload: json.RawMessage(`{"video":3}`)},
	} {
		var err error
		switch job.Type {
		case JobNotifyCookieExpired:
			err = notifier.HandleCookieExpired(ctx, job)
		case JobNotifyVideoDownloaded:
			err = notifier.HandleVideoDownloaded(ctx, job)
		default:
			err = notifier.HandleVideoFrozen(ctx, job)
		}
		if err != nil {
			t.Errorf("%s 未配置时应静默跳过: %v", job.Type, err)
		}
	}
	if calls := recorded(); len(calls) != 0 {
		t.Errorf("未启用 Telegram 不应发请求: %d 次", len(calls))
	}
	if jobs := jobsByType(t, env, JobSendMail); len(jobs) != 0 {
		t.Errorf("未配置邮件不应入队 send_mail: %d 行", len(jobs))
	}
	if !strings.Contains(buf.String(), "跳过") {
		t.Errorf("跳过场景应有日志记录: %q", buf.String())
	}
	if strings.Contains(buf.String(), "smtp.example.test") {
		t.Errorf("日志不应包含邮件服务器配置: %q", buf.String())
	}
}

func TestNotifierHandleSendMail(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()

	// 未配置 → 记日志跳过，不报错。
	var buf strings.Builder
	notifier := NewNotifier(NotifierDeps{
		Settings: env.Settings,
		Logger:   logger.New(&buf, slog.LevelDebug),
	})
	job := &Job{ID: 1, Type: JobSendMail, Payload: json.RawMessage(`{"subject":"s","body":"b"}`)}
	if err := notifier.HandleSendMail(ctx, job); err != nil {
		t.Fatalf("未配置 send_mail 应跳过: %v", err)
	}
	if !strings.Contains(buf.String(), "未配置 SMTP") {
		t.Errorf("应记录未配置日志: %q", buf.String())
	}

	// 配置后真实投递到假 SMTP。
	smtpServer := newFakeSMTP(t)
	env.setSetting(t, storage.SettingMailConfig, map[string]any{
		"host": "127.0.0.1", "port": smtpServer.Port(), "encryption": "",
		"from_address": "sender@example.test", "to": "to@example.test",
	})
	configured := NewNotifier(NotifierDeps{Settings: env.Settings})
	payload, _ := json.Marshal(SendMailPayload{Subject: "通知主题", Body: "通知正文", To: "other@example.test"})
	job = &Job{ID: 2, Type: JobSendMail, Payload: payload}
	if err := configured.HandleSendMail(ctx, job); err != nil {
		t.Fatalf("已配置 send_mail 应发送成功: %v", err)
	}
	sessions := smtpServer.Sessions()
	if len(sessions) != 1 {
		t.Fatalf("假 SMTP 会话数 = %d, want 1", len(sessions))
	}
	if sessions[0].RcptTo[0] != "other@example.test" {
		t.Errorf("RCPT TO = %v, want other@example.test（payload.to 优先生效）", sessions[0].RcptTo)
	}
	if body := decodeMailBody(t, sessions[0].Data); body != "通知正文" {
		t.Errorf("邮件正文 = %q, want 通知正文", body)
	}

	// payload 非法 → 返回错误。
	bad := &Job{ID: 3, Type: JobSendMail, Payload: json.RawMessage("{oops")}
	if err := configured.HandleSendMail(ctx, bad); err == nil {
		t.Error("非法 payload 应报错")
	}
}

func TestFormatFileSizeAndDuration(t *testing.T) {
	sizeCases := []struct {
		bytes int64
		want  string
	}{
		{0, "0 B"},
		{-1, "0 B"},
		{512, "512 B"},
		{1024, "1 KB"},
		{1572864, "1.5 MB"},
		{3145728, "3 MB"},
		{1073741824, "1 GB"},
		{1099511627776, "1 TB"},
		{1125899906842624, "1 PB"},
	}
	for _, tc := range sizeCases {
		if got := FormatFileSize(tc.bytes); got != tc.want {
			t.Errorf("FormatFileSize(%d) = %q, want %q", tc.bytes, got, tc.want)
		}
	}
	durCases := []struct {
		seconds int64
		want    string
	}{
		{0, "00:00"},
		{-5, "00:00"},
		{5, "00:05"},
		{65, "01:05"},
		{3599, "59:59"},
		{3600, "1:00:00"},
		{3661, "1:01:01"},
		{90061, "25:01:01"},
	}
	for _, tc := range durCases {
		if got := FormatDuration(tc.seconds); got != tc.want {
			t.Errorf("FormatDuration(%d) = %q, want %q", tc.seconds, got, tc.want)
		}
	}
}

func TestMailQueueWorkerProcessesSendMailJob(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	smtpServer := newFakeSMTP(t)
	env.setSetting(t, storage.SettingMailConfig, map[string]any{
		"host": "127.0.0.1", "port": smtpServer.Port(), "encryption": "",
		"from_address": "sender@example.test", "to": "to@example.test",
	})

	reg := NewRegistry()
	notifier := NewNotifier(NotifierDeps{Settings: env.Settings})
	notifier.Register(reg)

	// 使用默认 Horizon 分组配置（含 mail 并发 1），仅启用 mail 组以隔离测试。
	pool, err := NewPool(env.DB, reg, PoolOptions{
		Queues:       []QueueConfig{{Name: "mail", Queues: []string{QueueMail}, Concurrency: 1}},
		PollInterval: 15 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewPool 失败: %v", err)
	}
	res, err := pool.Enqueue(ctx, EnqueueRequest{
		JobType: JobSendMail,
		Payload: SendMailPayload{Subject: "异步通知", Body: "异步正文"},
	})
	if err != nil {
		t.Fatalf("Enqueue 失败: %v", err)
	}
	job, err := pool.Store().Get(ctx, res.ID)
	if err != nil {
		t.Fatalf("Get 失败: %v", err)
	}
	if job.Queue != QueueMail {
		t.Fatalf("send_mail 默认队列 = %q, want mail", job.Queue)
	}
	if err := pool.Start(ctx); err != nil {
		t.Fatalf("Start 失败: %v", err)
	}
	defer shutdownPool(t, pool)

	waitFor(t, 3*time.Second, func() bool {
		j, err := pool.Store().Get(ctx, res.ID)
		return err == nil && j.Status == JobStatusDone
	}, "mail 队列 Worker 应消费 send_mail 任务")
	sessions := smtpServer.Sessions()
	if len(sessions) != 1 {
		t.Fatalf("假 SMTP 会话数 = %d, want 1", len(sessions))
	}
	if body := decodeMailBody(t, sessions[0].Data); body != "异步正文" {
		t.Errorf("邮件正文 = %q, want 异步正文", body)
	}
}

func TestRenderTextHelpers(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	html := RenderCookieExpiredHTML(now)
	if !strings.Contains(html, "<b>Cookie Expired</b>") || !strings.Contains(html, "Time: 2026-03-04 13:06:07") {
		t.Errorf("RenderCookieExpiredHTML = %q", html)
	}
	text := RenderCookieExpiredText(now)
	if text != "Mybili Notification\nCookie Expired\nTime: 2026-03-04 13:06:07" {
		t.Errorf("RenderCookieExpiredText = %q", text)
	}

	dl := &VideoDownloadedDetails{Title: "T<1>", Part: "P1", Duration: 3600, FileSize: 1024, Source: "BV1"}
	if got := RenderVideoDownloadedHTML(dl); !strings.Contains(got, "Title: T&lt;1&gt;") || !strings.Contains(got, "Duration: 1:00:00") {
		t.Errorf("RenderVideoDownloadedHTML = %q", got)
	}
	if got := RenderVideoDownloadedText(dl); !strings.Contains(got, "Title: T<1>") || !strings.Contains(got, "File Size: 1 KB") {
		t.Errorf("RenderVideoDownloadedText = %q", got)
	}
	// nil 详情不 panic。
	if got := RenderVideoDownloadedHTML(nil); !strings.Contains(got, "Video Download Completed") {
		t.Errorf("nil 详情渲染异常: %q", got)
	}
	if got := RenderVideoFrozenHTML(nil); !strings.Contains(got, "Video Frozen") {
		t.Errorf("nil 冻结详情渲染异常: %q", got)
	}
	if got := RenderVideoFrozenText(nil); !strings.Contains(got, "Video Frozen") {
		t.Errorf("nil 冻结详情文本异常: %q", got)
	}
	var nilDetails *VideoFrozenDetails
	if total := nilDetails.TotalFileSize(); total != 0 {
		t.Errorf("nil 详情 TotalFileSize = %d, want 0", total)
	}
}

func TestNotifierMailEnabledGate(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	smtpServer := newFakeSMTP(t)
	env.setSetting(t, storage.SettingMailConfig, map[string]any{
		"host": "127.0.0.1", "port": smtpServer.Port(), "encryption": "",
		"from_address": "sender@example.test", "to": "to@example.test",
	})
	env.setSetting(t, storage.SettingMailEnabled, "off")

	var buf strings.Builder
	notifier := NewNotifier(NotifierDeps{Settings: env.Settings, Logger: logger.New(&buf, slog.LevelDebug)})
	payload, _ := json.Marshal(SendMailPayload{Subject: "通知主题", Body: "通知正文"})
	if err := notifier.HandleSendMail(ctx, &Job{ID: 1, Type: JobSendMail, Payload: payload}); err != nil {
		t.Fatalf("mail_enabled=off HandleSendMail 应跳过: %v", err)
	}
	if sessions := smtpServer.Sessions(); len(sessions) != 0 {
		t.Fatalf("mail_enabled=off 不应发送邮件: sessions=%d", len(sessions))
	}
	if !strings.Contains(buf.String(), "邮件通知未启用") {
		t.Errorf("应记录未启用跳过日志: %q", buf.String())
	}

	env.setSetting(t, storage.SettingMailEnabled, "on")
	if err := notifier.HandleSendMail(ctx, &Job{ID: 2, Type: JobSendMail, Payload: payload}); err != nil {
		t.Fatalf("mail_enabled=on HandleSendMail: %v", err)
	}
	if sessions := smtpServer.Sessions(); len(sessions) != 1 {
		t.Fatalf("mail_enabled=on 应发送 1 封邮件: sessions=%d", len(sessions))
	}
}
