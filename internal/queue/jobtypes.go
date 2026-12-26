package queue

import (
	"math/rand/v2"
	"time"
)

// go_jobs.status 取值（docs/refactor/rules/04_jobs_cron_ops.md §1.4）。
const (
	JobStatusPending   = "pending"
	JobStatusRunning   = "running"
	JobStatusDone      = "done"
	JobStatusFailed    = "failed"
	JobStatusCancelled = "cancelled"
)

// 队列名：与 config/horizon.php 的 supervisor 队列及 Go 已确认决策保持一致
// （规则 04 §1.2 + 审计决策：启用 mail 队列，并发 1）。
const (
	QueueFast              = "fast"
	QueueDefault           = "default"
	QueueSlow              = "slow"
	QueueBilibiliRateLimit = "bilibili-rate-limit"
	QueueTranscode         = "transcode"
	QueueComments          = "comments"
	QueueCommentsBatch     = "comments-batch"
	QueueMail              = "mail"
)

// KnownQueues 是全部已知队列名（维护工具箱 queues 选项参考列表）。
var KnownQueues = []string{
	QueueFast, QueueDefault, QueueSlow, QueueBilibiliRateLimit,
	QueueTranscode, QueueComments, QueueCommentsBatch, QueueMail,
}

// 21 种核心 Job Type（规则 04 §1.4 Job 语义映射表 + 分 P 下载完成通知）。
// 常量声明为无类型字符串，可直接用于 Registry.Register(jobType string, fn)。
const (
	// 下载类（写 download_queue 事实表）
	JobDownloadVideo    = "download_video"
	JobDownloadAudio    = "download_audio"
	JobDownloadComments = "download_comments"
	JobDownloadDanmaku  = "download_danmaku"

	// 信息/媒体处理类
	JobDownloadVideoTags  = "download_video_tags"
	JobPullVideoInfo      = "pull_video_info"
	JobTranscodeVideo     = "transcode_video"
	JobDownloadCoverImage = "download_cover_image"
	JobRebuildVideosCache = "rebuild_videos_cache"
	JobOptimizeImages     = "optimize_images"
	JobScanVideoLocalFile = "scan_video_local_file"

	// 同步类
	JobUpdateFavList       = "update_fav_list"
	JobUpdateFavVideos     = "update_fav_videos"
	JobUpdateSubscription  = "update_subscription"
	JobFixInvalidFavVideos = "fix_invalid_fav_videos"

	// 队列/风控协调类
	JobTriggerProcessDownloadQueue = "trigger_process_download_queue"
	JobBilibiliSuspendResume       = "bilibili_suspend_resume"

	// 通知类
	JobNotifyCookieExpired   = "notify_cookie_expired"
	JobNotifyVideoFrozen     = "notify_video_frozen"
	JobNotifyVideoDownloaded = "notify_video_downloaded"
	JobSendMail              = "send_mail"
)

// coreJobTypes 是 21 种核心 Job Type 的固定顺序（测试与文档对齐）。
var coreJobTypes = []string{
	JobDownloadVideo, JobDownloadAudio, JobDownloadComments, JobDownloadDanmaku,
	JobDownloadVideoTags, JobPullVideoInfo, JobTranscodeVideo,
	JobUpdateFavList, JobUpdateFavVideos, JobUpdateSubscription, JobFixInvalidFavVideos,
	JobDownloadCoverImage, JobRebuildVideosCache, JobOptimizeImages, JobScanVideoLocalFile,
	JobTriggerProcessDownloadQueue, JobNotifyCookieExpired, JobNotifyVideoFrozen,
	JobNotifyVideoDownloaded, JobSendMail, JobBilibiliSuspendResume,
}

// 运维工具箱（Phase 2 已产出的）辅助 Job Type：不在 21 种核心 Job 映射表内，
// 但已由 internal/service 写入 go_jobs，Worker Pool 需要能识别并注册处理器。
const (
	JobScanCoverImage         = "scan_cover_image"
	JobMakeHumanReadableNames = "make_human_readable_names"
	JobQueueFlush             = "queue_flush"
	JobHorizonClear           = "horizon_clear"
	JobDanmakuMigrateToFiles  = "danmaku_migrate_to_files"
	JobCommentsBackfillUsers  = "comments_backfill_users"
	JobCommentsReclaimSpace   = "comments_reclaim_space"
	JobDatabaseMaintenance    = "database_maintenance"
	JobCleanupOrphanData      = "cleanup_orphan_data"
	// JobRunCLICommand 是 Phase 3.5B 新增的通用异步 CLI 维护任务：
	// payload {command,args}，由 jobs.Deps.CommandRunner（绑定 internal/cli.Registry）执行。
	JobRunCLICommand = "run_cli_command"
)

// opsJobTypes 是辅助运维 Job Type 的固定顺序。
var opsJobTypes = []string{
	JobScanCoverImage, JobMakeHumanReadableNames, JobQueueFlush, JobHorizonClear,
	JobDanmakuMigrateToFiles, JobCommentsBackfillUsers, JobCommentsReclaimSpace,
	JobDatabaseMaintenance, JobCleanupOrphanData, JobRunCLICommand,
}

// AllJobTypes 返回 21 种核心 Job Type（副本）。
func AllJobTypes() []string {
	return append([]string(nil), coreJobTypes...)
}

// OpsJobTypes 返回运维工具箱辅助 Job Type（副本）。
func OpsJobTypes() []string {
	return append([]string(nil), opsJobTypes...)
}

// 未显式声明 timeout 的任务按原 supervisor 默认值收紧（见 DefaultJobSpecs 注释）。
const (
	// DefaultTimeout 是未声明 timeout 的任务兜底超时（原 Horizon default/fast/slow 为 1800s）。
	DefaultTimeout = 1800 * time.Second
	// TranscodeTimeout 是 horizon supervisor-transcode 的 timeout=3600s。
	TranscodeTimeout = 3600 * time.Second
	// MailTimeout 是 mail 队列任务超时（原 Horizon 无 mail supervisor，Go 取 300s）。
	MailTimeout = 300 * time.Second
)

// JobSpec 是单类任务在队列中的调度属性（来自原 Laravel Job 的 tries/timeout/backoff 与 supervisor）。
type JobSpec struct {
	// Queue 默认队列名（EnqueueRequest.Queue 为空时使用）。
	Queue string
	// MaxAttempts 最大尝试次数（=1 表示不重试）。
	MaxAttempts int
	// Timeout 单次执行超时（context.WithTimeout）。
	Timeout time.Duration
	// Backoff 显式退避序列（按失败次数取索引，超出取最后一项）；为空时使用指数退避。
	Backoff []time.Duration
}

// defaultJobSpecs 是全部任务类型的默认属性，逐条对齐规则 04 §1.1/§1.2/§1.4：
//   - 显式 tries/timeout/backoff 取原 Job 类声明；
//   - 未声明 timeout 的按原 supervisor 配置（default/fast/slow/comments=1800s、transcode=3600s）；
//   - mail 队列原无 supervisor：Go 取 300s（SMTP 连接 10s + 写正文充裕）；
//   - 未声明 backoff 的按 Go 统一策略：指数退避 1s→2s→4s…上限 60s + jitter（与规则 04 §4.5.3 同类策略一致）。
var defaultJobSpecs = map[string]JobSpec{
	// DownloadVideoJob: tries=1 / timeout=3600 / default
	JobDownloadVideo: {Queue: QueueDefault, MaxAttempts: 1, Timeout: 3600 * time.Second},
	// DownloadAudioJob: tries=1 / timeout=3600 / default
	JobDownloadAudio: {Queue: QueueDefault, MaxAttempts: 1, Timeout: 3600 * time.Second},
	// DownloadCommentsJob: tries=3 / timeout=1800 / backoff [60,300,600] / comments（批量 comments-batch）
	JobDownloadComments: {Queue: QueueComments, MaxAttempts: 3, Timeout: 1800 * time.Second,
		Backoff: []time.Duration{60 * time.Second, 300 * time.Second, 600 * time.Second}},
	// DownloadDanmakuJob: tries=3 / backoff [60,300,600] / slow（supervisor timeout=1800）
	JobDownloadDanmaku: {Queue: QueueSlow, MaxAttempts: 3, Timeout: 1800 * time.Second,
		Backoff: []time.Duration{60 * time.Second, 300 * time.Second, 600 * time.Second}},
	// DownloadVideoTagsJob: tries=3 / maxExceptions=3 / default（supervisor timeout=1800）
	JobDownloadVideoTags: {Queue: QueueDefault, MaxAttempts: 3, Timeout: DefaultTimeout},
	// PullVideoInfoJob: tries=3 / timeout=120 / default（POST update-stats 可覆盖 fast）
	JobPullVideoInfo: {Queue: QueueDefault, MaxAttempts: 3, Timeout: 120 * time.Second},
	// TranscodeVideoJob: timeout=3600 / tries=1（supervisor-transcode）/ transcode
	JobTranscodeVideo: {Queue: QueueTranscode, MaxAttempts: 1, Timeout: TranscodeTimeout},
	// UpdateFavListJob: tries=3 / timeout=600 / default（无 backoff）
	JobUpdateFavList: {Queue: QueueDefault, MaxAttempts: 3, Timeout: 600 * time.Second},
	// UpdateFavVideosJob: tries=3 / timeout=600 / backoff [60,120] / default
	JobUpdateFavVideos: {Queue: QueueDefault, MaxAttempts: 3, Timeout: 600 * time.Second,
		Backoff: []time.Duration{60 * time.Second, 120 * time.Second}},
	// UpdateSubscriptionJob: tries=3 / timeout=600 / backoff [60,120] / default
	JobUpdateSubscription: {Queue: QueueDefault, MaxAttempts: 3, Timeout: 600 * time.Second,
		Backoff: []time.Duration{60 * time.Second, 120 * time.Second}},
	// FixInvalidFavVideosJob（已确认审计决策）：fix_invalid_fav_videos / default / tries=3 / timeout=600
	JobFixInvalidFavVideos: {Queue: QueueDefault, MaxAttempts: 3, Timeout: 600 * time.Second},
	// DownloadCoverImageJob: tries=3 / backoff [60,300,600] / default（Silenced）
	JobDownloadCoverImage: {Queue: QueueDefault, MaxAttempts: 3, Timeout: DefaultTimeout,
		Backoff: []time.Duration{60 * time.Second, 300 * time.Second, 600 * time.Second}},
	// RebuildVideosCacheJob: fast（调用方 onQueue('fast')，延迟 2s）
	JobRebuildVideosCache: {Queue: QueueFast, MaxAttempts: 1, Timeout: DefaultTimeout},
	// OptimizeImagesJob: tries=3 / timeout=120 / slow
	JobOptimizeImages: {Queue: QueueSlow, MaxAttempts: 3, Timeout: 120 * time.Second},
	// ScanCheckVideoLocalFileJob: slow / tries=2 / timeout=1800（supervisor-slow）
	JobScanVideoLocalFile: {Queue: QueueSlow, MaxAttempts: 2, Timeout: DefaultTimeout},
	// TriggerProcessDownloadQueueJob: fast / 5s 锁防并发（Silenced）
	JobTriggerProcessDownloadQueue: {Queue: QueueFast, MaxAttempts: 1, Timeout: DefaultTimeout},
	// SendCookieExpiredMessageJob: fast
	JobNotifyCookieExpired: {Queue: QueueFast, MaxAttempts: 1, Timeout: DefaultTimeout},
	// SendVideoFreezeMessageJob: fast
	JobNotifyVideoFrozen: {Queue: QueueFast, MaxAttempts: 1, Timeout: DefaultTimeout},
	// SendVideoDownloadedMessage（VideoPartDownloaded 事件监听，fast 队列）
	JobNotifyVideoDownloaded: {Queue: QueueFast, MaxAttempts: 1, Timeout: DefaultTimeout},
	// SendMailNotificationJob: mail / tries=3 / backoff [10,60]
	JobSendMail: {Queue: QueueMail, MaxAttempts: 3, Timeout: MailTimeout,
		Backoff: []time.Duration{10 * time.Second, 60 * time.Second}},
	// BilibiliSuspendResumeJob: default / tries=3 / backoff [60,120] / run_at +2h
	JobBilibiliSuspendResume: {Queue: QueueDefault, MaxAttempts: 3, Timeout: DefaultTimeout,
		Backoff: []time.Duration{60 * time.Second, 120 * time.Second}},

	// 运维工具箱辅助任务（Phase 2 写入 go_jobs）
	JobScanCoverImage:         {Queue: QueueDefault, MaxAttempts: 3, Timeout: DefaultTimeout},
	JobMakeHumanReadableNames: {Queue: QueueDefault, MaxAttempts: 1, Timeout: DefaultTimeout},
	JobQueueFlush:             {Queue: QueueDefault, MaxAttempts: 1, Timeout: DefaultTimeout},
	JobHorizonClear:           {Queue: QueueDefault, MaxAttempts: 1, Timeout: DefaultTimeout},
	JobDanmakuMigrateToFiles:  {Queue: QueueDefault, MaxAttempts: 1, Timeout: DefaultTimeout},
	JobCommentsBackfillUsers:  {Queue: QueueDefault, MaxAttempts: 1, Timeout: DefaultTimeout},
	JobCommentsReclaimSpace:   {Queue: QueueDefault, MaxAttempts: 1, Timeout: DefaultTimeout},
	JobDatabaseMaintenance:    {Queue: QueueDefault, MaxAttempts: 1, Timeout: DefaultTimeout},
	JobCleanupOrphanData:      {Queue: QueueDefault, MaxAttempts: 1, Timeout: DefaultTimeout},
	// 通用异步 CLI 维护任务（Phase 3.5B）：由 Worker Pool 调用 internal/cli.Registry。
	JobRunCLICommand: {Queue: QueueDefault, MaxAttempts: 1, Timeout: DefaultTimeout},
}

// CloneJobSpec 返回 JobSpec 的深拷贝（避免共享 Backoff 切片）。
func CloneJobSpec(s JobSpec) JobSpec {
	if len(s.Backoff) > 0 {
		s.Backoff = append([]time.Duration(nil), s.Backoff...)
	}
	return s
}

// DefaultJobSpecs 返回全部任务类型的默认属性副本（调用方可安全修改）。
func DefaultJobSpecs() map[string]JobSpec {
	out := make(map[string]JobSpec, len(defaultJobSpecs))
	for k, v := range defaultJobSpecs {
		out[k] = CloneJobSpec(v)
	}
	return out
}

// SpecFor 返回指定任务类型的默认属性（第二个返回值表示是否存在）。
func SpecFor(jobType string) (JobSpec, bool) {
	s, ok := defaultJobSpecs[jobType]
	if !ok {
		return JobSpec{}, false
	}
	return CloneJobSpec(s), true
}

// 退避参数：无显式 Backoff 时的指数退避基数/上限/抖动比例。
const (
	DefaultBackoffBase    = time.Second
	DefaultBackoffCap     = 60 * time.Second
	backoffJitterFraction = 0.25
)

// BackoffDelay 返回第 attempt 次失败（attempt>=1，对应 job.Attempts）后的重试延迟（不含 jitter）。
//   - spec.Backoff 非空：取 Backoff[min(attempt-1, len-1)]；
//   - 否则指数退避：base * 2^(attempt-1)，上限 DefaultBackoffCap（1s→2s→4s…≤60s）。
func BackoffDelay(spec JobSpec, attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if len(spec.Backoff) > 0 {
		idx := attempt - 1
		if idx >= len(spec.Backoff) {
			idx = len(spec.Backoff) - 1
		}
		if d := spec.Backoff[idx]; d > 0 {
			return d
		}
		return 0
	}
	delay := DefaultBackoffBase
	for i := 1; i < attempt; i++ {
		if delay >= DefaultBackoffCap {
			break
		}
		delay *= 2
	}
	if delay > DefaultBackoffCap {
		delay = DefaultBackoffCap
	}
	return delay
}

// BackoffDelayJitter 在 BackoffDelay 基础上叠加 [0, 25%] 抖动。
// jitter 为随机源函数（参数为上界，返回 [0,上界) 的整数）；为 nil 时使用默认随机源。
func BackoffDelayJitter(spec JobSpec, attempt int, jitter func(max int64) int64) time.Duration {
	base := BackoffDelay(spec, attempt)
	if base <= 0 {
		return 0
	}
	maxJitter := int64(float64(base) * backoffJitterFraction)
	if maxJitter <= 0 {
		return base
	}
	if jitter == nil {
		jitter = defaultJitter
	}
	j := jitter(maxJitter + 1)
	if j < 0 {
		j = 0
	}
	if j > maxJitter {
		j = maxJitter
	}
	return base + time.Duration(j)
}

func defaultJitter(max int64) int64 {
	if max <= 0 {
		return 0
	}
	return rand.Int64N(max)
}

// ---------------------------------------------------------------------------
// 任务 payload（规则 04 §1.4 Job 语义映射表；与 Phase 2 已写入 go_jobs 的字段保持一致）
// ---------------------------------------------------------------------------

// DownloadVideoPayload 是 download_video 任务载荷（失败时回写 download_queue）。
type DownloadVideoPayload struct {
	VideoPartID     int64 `json:"video_part_id"`
	DownloadQueueID int64 `json:"download_queue_id,omitempty"`
}

// DownloadAudioPayload 是 download_audio 任务载荷。
type DownloadAudioPayload struct {
	VideoID         int64 `json:"video_id"`
	DownloadQueueID int64 `json:"download_queue_id,omitempty"`
}

// DownloadCommentsPayload 是 download_comments 任务载荷；Limit 为 nil 表示自适应（不传 localCount+0）。
type DownloadCommentsPayload struct {
	VideoID   int64  `json:"video_id"`
	Limit     *int64 `json:"limit"`
	Sleep     int    `json:"sleep"`
	QueueName string `json:"queue_name,omitempty"`
}

// DownloadDanmakuPayload 是 download_danmaku 任务载荷。
type DownloadDanmakuPayload struct {
	VideoPartID  int64 `json:"video_part_id"`
	DelaySeconds int64 `json:"delay_seconds,omitempty"`
}

// DownloadVideoTagsPayload 是 download_video_tags 任务载荷。
type DownloadVideoTagsPayload struct {
	VideoID int64 `json:"video_id"`
}

// PullVideoInfoPayload 是 pull_video_info 任务载荷。
type PullVideoInfoPayload struct {
	BVID string `json:"bvid"`
}

// TranscodeVideoPayload 是 transcode_video 任务载荷（Mode 默认 cpu，auto 才读配置/探测）。
type TranscodeVideoPayload struct {
	VideoPartID int64  `json:"video_part_id"`
	Mode        string `json:"mode,omitempty"`
}

// UpdateFavVideosPayload 是 update_fav_videos 任务载荷（Fav=0/Page=0 表示未指定）。
type UpdateFavVideosPayload struct {
	Fav  int64 `json:"fav,omitempty"`
	Page int   `json:"page,omitempty"`
}

// UpdateSubscriptionPayload 是 update_subscription 任务载荷。
type UpdateSubscriptionPayload struct {
	SubscriptionID int64 `json:"subscription_id"`
	PullAll        bool  `json:"pull_all,omitempty"`
}

// FixInvalidFavVideosPayload 是 fix_invalid_fav_videos 任务载荷。
type FixInvalidFavVideosPayload struct {
	Fav  int64 `json:"fav,omitempty"`
	Page int   `json:"page,omitempty"`
}

// DownloadCoverImagePayload 是 download_cover_image 任务载荷。
type DownloadCoverImagePayload struct {
	URL       string `json:"url"`
	Type      string `json:"type,omitempty"`
	ModelType string `json:"model_type,omitempty"`
	ModelID   int64  `json:"model_id,omitempty"`
}

// OptimizeImagesPayload 是 optimize_images 任务载荷（type=comment|cover）。
type OptimizeImagesPayload struct {
	Type    string `json:"type"`
	ModelID int64  `json:"model_id"`
}

// ScanVideoLocalFilePayload 是 scan_video_local_file 任务载荷。
type ScanVideoLocalFilePayload struct {
	VideoPartID int64 `json:"video_part_id"`
	Download    bool  `json:"download,omitempty"`
}

// NotifyCookieExpiredPayload 是 notify_cookie_expired 任务载荷（原 Job 为无参构造）。
type NotifyCookieExpiredPayload struct {
	OccurredAt string `json:"occurred_at,omitempty"`
}

// NotifyVideoFrozenPayload 是 notify_video_frozen 任务载荷（键名与规则表 `{video}` 一致）。
type NotifyVideoFrozenPayload struct {
	VideoID int64 `json:"video"`
}

// NotifyVideoDownloadedPayload 是 notify_video_downloaded 任务载荷。
type NotifyVideoDownloadedPayload struct {
	VideoID     int64 `json:"video_id"`
	VideoPartID int64 `json:"video_part_id"`
}

// SendMailPayload 是 send_mail 任务载荷（原 SendMailNotificationJob 三元组）。
type SendMailPayload struct {
	Subject string `json:"subject"`
	Body    string `json:"body"`
	To      string `json:"to,omitempty"`
}
