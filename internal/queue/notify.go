package queue

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// NotificationDetailsProvider 由 Phase 3.5 注入：为通知事件补充视频/分P标题、时长、文件大小等详情。
// 未注入（nil）时按事件载荷渲染最小文案，不影响通知链路。
type NotificationDetailsProvider interface {
	// VideoDownloadedDetails 返回分 P 下载完成通知所需详情。
	VideoDownloadedDetails(ctx context.Context, videoPartID int64) (*VideoDownloadedDetails, error)
	// VideoFrozenDetails 返回视频冻结通知所需详情。
	VideoFrozenDetails(ctx context.Context, videoID int64) (*VideoFrozenDetails, error)
}

// VideoDownloadedDetails 是分 P 下载完成通知的详情。
type VideoDownloadedDetails struct {
	Title    string
	Part     string
	Duration int64 // 秒
	FileSize int64 // 字节
	Source   string
}

// VideoFrozenDetails 是视频冻结通知的详情。
type VideoFrozenDetails struct {
	VideoID int64
	Title   string
	BVID    string
	Parts   []VideoFrozenPartDetails
}

// VideoFrozenPartDetails 是单个分 P 的冻结汇总信息。
type VideoFrozenPartDetails struct {
	Page     int
	Title    string
	Duration int64
	FileSize int64
}

// TotalFileSize 返回全部分 P 文件大小合计。
func (d *VideoFrozenDetails) TotalFileSize() int64 {
	if d == nil {
		return 0
	}
	var total int64
	for _, p := range d.Parts {
		total += p.FileSize
	}
	return total
}

// NotifierDeps 是 Notifier 的依赖集合。
type NotifierDeps struct {
	Settings *storage.SettingsRepo
	Logger   *logger.Logger
	Telegram *TelegramSender
	Mail     *MailSender
	Enqueuer JobEnqueuer
	Cache    *CacheStore
	Details  NotificationDetailsProvider
	Now      func() time.Time
}

// Notifier 编排三类通知事件（Cookie 过期、分 P 下载完成、视频冻结）：
//   - Enqueue* 入口把事件投递为 fast 队列 go_jobs 任务；
//   - Handle* 处理器同时发送 Telegram（HTML）与入队 mail 队列邮件（mail_config 已配置时）；
//   - 未配置 Telegram/邮件时记日志跳过，不报错。
type Notifier struct {
	settings *storage.SettingsRepo
	log      *logger.Logger
	telegram *TelegramSender
	mail     *MailSender
	enqueuer JobEnqueuer
	cache    *CacheStore
	details  NotificationDetailsProvider
	now      func() time.Time
}

// NewNotifier 构造通知编排器（Telegram/Mail 未显式注入时按 Settings 自动装配）。
func NewNotifier(deps NotifierDeps) *Notifier {
	now := deps.Now
	if now == nil {
		now = time.Now
	}
	n := &Notifier{
		settings: deps.Settings,
		log:      deps.Logger,
		telegram: deps.Telegram,
		mail:     deps.Mail,
		enqueuer: deps.Enqueuer,
		cache:    deps.Cache,
		details:  deps.Details,
		now:      now,
	}
	if n.telegram == nil && deps.Settings != nil {
		n.telegram = NewTelegramSender(deps.Settings, deps.Logger, nil)
	}
	if n.mail == nil && deps.Settings != nil {
		n.mail = NewMailSender(MailSenderDeps{
			Settings: deps.Settings,
			Logger:   deps.Logger,
			Enqueuer: deps.Enqueuer,
			Now:      now,
		})
	}
	return n
}

// Register 向任务注册表注册 4 个通知处理器（notify_* 与 send_mail）。
func (n *Notifier) Register(reg *Registry) {
	if reg == nil {
		return
	}
	reg.Register(JobNotifyCookieExpired, n.HandleCookieExpired)
	reg.Register(JobNotifyVideoDownloaded, n.HandleVideoDownloaded)
	reg.Register(JobNotifyVideoFrozen, n.HandleVideoFrozen)
	reg.Register(JobSendMail, n.HandleSendMail)
}

// ShouldNotifyVideoFrozen 判断视频冻结是否发生 frozen: false → true 跃迁
// （已确认审计决策：监听 frozen 而非 PHP 源码中的 freeze 键）。
func ShouldNotifyVideoFrozen(oldFrozen, newFrozen bool) bool {
	return !oldFrozen && newFrozen
}

// ShouldNotifyCookieExpired 复刻 CookieControlService::checkAndNotifyCookieExpired 的 24h 防重复：
// 首次调用返回 true 并写入 go_cache cookie:expired:notification:sent（TTL 86400s）；
// 24h 内再次调用返回 false。未注入 CacheStore 时恒返回 true。
func (n *Notifier) ShouldNotifyCookieExpired(ctx context.Context) (bool, error) {
	if n.cache == nil {
		return true, nil
	}
	return n.cache.SetNX(ctx, CacheKeyCookieExpiredNotified, []byte("1"), 24*time.Hour)
}

// EnqueueCookieExpired 投递 Cookie 过期通知任务（notify_cookie_expired / fast / 1 次尝试）。
func (n *Notifier) EnqueueCookieExpired(ctx context.Context) (EnqueueResult, error) {
	return n.enqueue(ctx, EnqueueRequest{
		Queue:       QueueFast,
		JobType:     JobNotifyCookieExpired,
		MaxAttempts: 1,
		Payload:     NotifyCookieExpiredPayload{OccurredAt: storage.FormatJobTime(n.now())},
	})
}

// EnqueueVideoDownloaded 投递分 P 下载完成通知任务（notify_video_downloaded / fast）。
func (n *Notifier) EnqueueVideoDownloaded(ctx context.Context, videoID, videoPartID int64) (EnqueueResult, error) {
	return n.enqueue(ctx, EnqueueRequest{
		Queue:       QueueFast,
		JobType:     JobNotifyVideoDownloaded,
		MaxAttempts: 1,
		Payload:     NotifyVideoDownloadedPayload{VideoID: videoID, VideoPartID: videoPartID},
	})
}

// EnqueueVideoFrozen 投递视频冻结通知任务（notify_video_frozen / fast，载荷键 `video`）。
func (n *Notifier) EnqueueVideoFrozen(ctx context.Context, videoID int64) (EnqueueResult, error) {
	return n.enqueue(ctx, EnqueueRequest{
		Queue:       QueueFast,
		JobType:     JobNotifyVideoFrozen,
		MaxAttempts: 1,
		Payload:     NotifyVideoFrozenPayload{VideoID: videoID},
	})
}

func (n *Notifier) enqueue(ctx context.Context, req EnqueueRequest) (EnqueueResult, error) {
	if n.enqueuer == nil {
		return EnqueueResult{}, errors.New("queue: Notifier 未注入入队器")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return n.enqueuer.Enqueue(ctx, req)
}

// HandleCookieExpired 处理 notify_cookie_expired：Telegram HTML + 邮件入队。
func (n *Notifier) HandleCookieExpired(ctx context.Context, job *Job) error {
	now := n.now()
	return n.deliver(ctx,
		RenderCookieExpiredHTML(now),
		"mybili 通知：Cookie 已过期",
		RenderCookieExpiredText(now),
	)
}

// HandleVideoDownloaded 处理 notify_video_downloaded：Telegram HTML + 邮件入队。
func (n *Notifier) HandleVideoDownloaded(ctx context.Context, job *Job) error {
	payload := NotifyVideoDownloadedPayload{}
	if err := job.Decode(&payload); err != nil {
		return err
	}
	details := &VideoDownloadedDetails{
		Title: fmt.Sprintf("Video #%d", payload.VideoID),
		Part:  fmt.Sprintf("Part #%d", payload.VideoPartID),
	}
	if n.details != nil {
		if got, err := n.details.VideoDownloadedDetails(ctx, payload.VideoPartID); err != nil {
			n.logWarn("queue: 读取分 P 下载详情失败，使用最小文案", "video_part_id", payload.VideoPartID, "error", err)
		} else if got != nil {
			details = got
		}
	}
	return n.deliver(ctx,
		RenderVideoDownloadedHTML(details),
		"mybili 通知：视频下载完成 - "+details.Title,
		RenderVideoDownloadedText(details),
	)
}

// HandleVideoFrozen 处理 notify_video_frozen：Telegram HTML + 邮件入队。
func (n *Notifier) HandleVideoFrozen(ctx context.Context, job *Job) error {
	payload := NotifyVideoFrozenPayload{}
	if err := job.Decode(&payload); err != nil {
		return err
	}
	details := &VideoFrozenDetails{VideoID: payload.VideoID, Title: fmt.Sprintf("Video #%d", payload.VideoID)}
	if n.details != nil {
		if got, err := n.details.VideoFrozenDetails(ctx, payload.VideoID); err != nil {
			n.logWarn("queue: 读取视频冻结详情失败，使用最小文案", "video_id", payload.VideoID, "error", err)
		} else if got != nil {
			details = got
		}
	}
	return n.deliver(ctx,
		RenderVideoFrozenHTML(details),
		"mybili 通知：视频已冻结 - "+details.Title,
		RenderVideoFrozenText(details),
	)
}

// HandleSendMail 处理 send_mail（mail 队列）：同步 SMTP 发送；开关关闭或未配置时记日志跳过。
func (n *Notifier) HandleSendMail(ctx context.Context, job *Job) error {
	payload := SendMailPayload{}
	if err := job.Decode(&payload); err != nil {
		return err
	}
	if n.mail == nil {
		n.logInfo("[邮件推送] 未配置 SMTP，跳过发送")
		return nil
	}
	configured, err := n.mail.Configured(ctx)
	if err != nil {
		return err
	}
	if !configured {
		n.logInfo("[邮件推送] 未配置 SMTP，跳过发送")
		return nil
	}
	enabled, err := n.mail.Enabled(ctx)
	if err != nil {
		return err
	}
	if !enabled {
		n.logInfo("[邮件推送] 邮件通知未启用，跳过发送")
		return nil
	}
	err = n.mail.SendNow(ctx, payload.Subject, payload.Body, payload.To)
	if errors.Is(err, ErrMailNotConfigured) {
		n.logInfo("[邮件推送] 未配置 SMTP，跳过发送")
		return nil
	}
	return err
}

// deliver 发送 Telegram（HTML）并把邮件投递到 mail 队列；两者错误合并返回，未配置时静默跳过。
func (n *Notifier) deliver(ctx context.Context, telegramHTML, mailSubject, mailBody string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	var errs []error
	if n.telegram != nil {
		sent, err := n.telegram.SendHTML(ctx, telegramHTML)
		if err != nil {
			errs = append(errs, fmt.Errorf("telegram: %w", err))
		} else if !sent {
			n.logDebug("queue: Telegram 未启用或未配置，跳过本次通知")
		}
	}
	if n.mail != nil {
		if _, skipped, err := n.mail.Queue(ctx, mailSubject, mailBody, ""); err != nil {
			errs = append(errs, fmt.Errorf("mail: %w", err))
		} else if skipped {
			n.logDebug("queue: 邮件未配置，跳过本次通知")
		}
	}
	return errors.Join(errs...)
}

// ---------------------------------------------------------------------------
// 通知文案渲染（Telegram HTML / 邮件纯文本）
// ---------------------------------------------------------------------------

// RenderCookieExpiredHTML 渲染 Cookie 过期 Telegram HTML 文案。
func RenderCookieExpiredHTML(now time.Time) string {
	ts := now.In(storage.DefaultLocation()).Format("2006-01-02 15:04:05")
	return strings.Join([]string{
		"🤖 <b>Mybili Notification</b>",
		"",
		"⚠️ <b>Cookie Expired</b>",
		"Time: " + htmlEscape(ts),
	}, "\n")
}

// RenderCookieExpiredText 渲染 Cookie 过期邮件纯文本。
func RenderCookieExpiredText(now time.Time) string {
	ts := now.In(storage.DefaultLocation()).Format("2006-01-02 15:04:05")
	return strings.Join([]string{
		"Mybili Notification",
		"Cookie Expired",
		"Time: " + ts,
	}, "\n")
}

// RenderVideoDownloadedHTML 渲染分 P 下载完成 Telegram HTML 文案。
func RenderVideoDownloadedHTML(d *VideoDownloadedDetails) string {
	if d == nil {
		d = &VideoDownloadedDetails{}
	}
	part := d.Part
	if part == "" {
		part = "-"
	}
	source := d.Source
	if source == "" {
		source = "-"
	}
	return strings.Join([]string{
		"🤖 <b>Mybili Notification</b>",
		"",
		"🎬 <b>Video Download Completed</b>",
		"Title: " + htmlEscape(d.Title),
		"Part: " + htmlEscape(part),
		"Duration: " + FormatDuration(d.Duration),
		"File Size: " + FormatFileSize(d.FileSize),
		"Source: " + htmlEscape(source),
	}, "\n")
}

// RenderVideoDownloadedText 渲染分 P 下载完成邮件纯文本。
func RenderVideoDownloadedText(d *VideoDownloadedDetails) string {
	if d == nil {
		d = &VideoDownloadedDetails{}
	}
	part := d.Part
	if part == "" {
		part = "-"
	}
	source := d.Source
	if source == "" {
		source = "-"
	}
	return strings.Join([]string{
		"Video Download Completed",
		"Title: " + d.Title,
		"Part: " + part,
		"Duration: " + FormatDuration(d.Duration),
		"File Size: " + FormatFileSize(d.FileSize),
		"Source: " + source,
	}, "\n")
}

// RenderVideoFrozenHTML 渲染视频冻结 Telegram HTML 文案（含各分 P 文件大小汇总）。
func RenderVideoFrozenHTML(d *VideoFrozenDetails) string {
	if d == nil {
		d = &VideoFrozenDetails{}
	}
	lines := []string{
		"🤖 <b>Mybili Notification</b>",
		"",
		"🧊 <b>Video Frozen</b>",
		"Title: " + htmlEscape(d.Title),
		"Video ID: " + fmt.Sprintf("%d", d.VideoID),
	}
	if d.BVID != "" {
		lines = append(lines, "BVID: "+htmlEscape(d.BVID))
	}
	lines = append(lines,
		"Parts: "+fmt.Sprintf("%d", len(d.Parts)),
		"Total File Size: "+FormatFileSize(d.TotalFileSize()),
	)
	for _, p := range d.Parts {
		title := p.Title
		if title == "" {
			title = fmt.Sprintf("P%d", p.Page)
		}
		lines = append(lines, fmt.Sprintf("- P%d %s (%s)", p.Page, htmlEscape(title), FormatFileSize(p.FileSize)))
	}
	return strings.Join(lines, "\n")
}

// RenderVideoFrozenText 渲染视频冻结邮件纯文本。
func RenderVideoFrozenText(d *VideoFrozenDetails) string {
	if d == nil {
		d = &VideoFrozenDetails{}
	}
	lines := []string{
		"Video Frozen",
		"Title: " + d.Title,
		"Video ID: " + fmt.Sprintf("%d", d.VideoID),
	}
	if d.BVID != "" {
		lines = append(lines, "BVID: "+d.BVID)
	}
	lines = append(lines,
		"Parts: "+fmt.Sprintf("%d", len(d.Parts)),
		"Total File Size: "+FormatFileSize(d.TotalFileSize()),
	)
	for _, p := range d.Parts {
		title := p.Title
		if title == "" {
			title = fmt.Sprintf("P%d", p.Page)
		}
		lines = append(lines, fmt.Sprintf("- P%d %s (%s)", p.Page, title, FormatFileSize(p.FileSize)))
	}
	return strings.Join(lines, "\n")
}

func (n *Notifier) logDebug(msg string, args ...any) {
	if n.log != nil {
		n.log.Debug(msg, args...)
	}
}

func (n *Notifier) logInfo(msg string, args ...any) {
	if n.log != nil {
		n.log.Info(msg, args...)
	}
}

func (n *Notifier) logWarn(msg string, args ...any) {
	if n.log != nil {
		n.log.Warn(msg, args...)
	}
}
