package jobs

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/bilibili"
	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// FavVideoSyncStagger 是批量收藏夹分页同步任务的派发间隔。
// 旧版 BaseScheduledRateLimitedJob/RateLimitConfig 对更新类任务限流约 1 req/s；
// 收藏夹全量同步一次可产生数百个分页任务，立即并发派发会持续打满 B 站 fav/resource/list 触发 412，
// 因此按 ~0.67 req/s 错峰派发（仅影响批量分页任务，单页/小批量任务不受限）。
const FavVideoSyncStagger = 1500 * time.Millisecond

// RiskControlResumeUniqueKey 是恢复任务的去重键（同一时间只保留一个 pending 恢复任务）。
const RiskControlResumeUniqueKey = "bilibili_suspend_resume"

// RiskControlHookOptions 是构建 412 风控熔断回调的依赖。
type RiskControlHookOptions struct {
	DB      *storage.DBManager
	Cache   *queue.CacheStore
	Enqueue func(ctx context.Context, req queue.EnqueueRequest) (queue.EnqueueResult, error)
	Now     func() time.Time
	Logger  *logger.Logger
}

// NewRiskControlHook 返回熔断器 OnTrip 回调，复刻旧版 BilibiliSuspendService 的风控方案：
//  1. 将 `bilibili:suspend`（值为恢复时间 Unix 秒，TTL=冷却时长）写入 go_cache（旧版 Redis setex 2h）；
//  2. 把已有 pending 的 `bilibili_suspend_resume` 任务 run_at 顺延到恢复时间；没有则入队（旧版延迟 Job）；
//  3. 恢复任务到期后重置熔断器并删除 suspend 缓存（旧版继续限流 supervisor）。
//
// 注意：不改动任何视频/评论数据，仅控制后续 B 站任务节奏，确保 412 冷却期内不继续冲击上游。
func NewRiskControlHook(opts RiskControlHookOptions) func(until time.Time, reason, source string) {
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return func(until time.Time, reason, source string) {
		now := nowFn()
		if until.IsZero() {
			until = now.Add(bilibili.DefaultSuspendDuration)
		}
		ttl := until.Sub(now)
		if ttl <= 0 {
			ttl = bilibili.DefaultSuspendDuration
			until = now.Add(ttl)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		if opts.Cache != nil {
			if err := opts.Cache.SetString(ctx, queue.CacheKeyBilibiliSuspend, strconv.FormatInt(until.Unix(), 10), ttl); err != nil && opts.Logger != nil {
				opts.Logger.Warn("jobs: 写入 B 站 suspend 缓存失败", "error", err)
			}
		}

		updated := int64(0)
		if opts.DB != nil {
			res, err := opts.DB.MainWrite().ExecContext(ctx,
				`UPDATE go_jobs SET run_at = ?, updated_at = ? WHERE job_type = ? AND status = ?`,
				storage.FormatJobTime(until), storage.FormatJobTime(now), queue.JobBilibiliSuspendResume, queue.JobStatusPending)
			if err == nil {
				updated, _ = res.RowsAffected()
			} else if opts.Logger != nil {
				opts.Logger.Warn("jobs: 顺延 B 站风控恢复任务失败", "error", err)
			}
		}
		if updated == 0 && opts.Enqueue != nil {
			if _, err := opts.Enqueue(ctx, queue.EnqueueRequest{
				Queue:     queue.QueueDefault,
				JobType:   queue.JobBilibiliSuspendResume,
				RunAt:     until,
				UniqueKey: RiskControlResumeUniqueKey,
			}); err != nil && opts.Logger != nil {
				opts.Logger.Warn("jobs: 入队 B 站风控恢复任务失败", "error", err)
			}
		}

		if opts.Logger != nil {
			opts.Logger.Warn("jobs: 检测到 B 站风控(412)，已暂停 B 站任务并安排自动恢复",
				"until", storage.FormatJobTime(until), "reason", reason, "source", source)
		}
	}
}

// suspendUntil 返回当前 B 站风控暂停截止时间：
// 优先读取 go_cache `bilibili:suspend`，再回退进程内熔断器状态（两者任一有效即视为暂停中）。
func (d *Deps) suspendUntil(ctx context.Context) (time.Time, bool) {
	if d == nil {
		return time.Time{}, false
	}
	nowFn := d.now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn()
	if d.Cache != nil {
		if raw, ok, err := d.Cache.Get(ctx, queue.CacheKeyBilibiliSuspend); err == nil && ok {
			if ts, parseErr := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64); parseErr == nil {
				if until := time.Unix(ts, 0); until.After(now) {
					return until, true
				}
			}
		}
	}
	if d.Bilibili != nil && d.Bilibili.Breaker() != nil {
		if status := d.Bilibili.Breaker().Status(); status.Open && status.Until.After(now) {
			return status.Until, true
		}
	}
	return time.Time{}, false
}

// gateBilibili 包装依赖 B 站 API / yt-dlp 的任务处理器：
//   - 执行前若处于风控暂停（suspend 缓存或熔断器打开）→ 直接返回 DeferError，任务退回 pending 等恢复后继续；
//     下载类 Job 对应 download_queue 槽位，归还 pending 后本次任务干净退出，由恢复任务重新调度（不重复派发）；
//   - 执行中触发 RiskControl/CircuitOpen → 转为 DeferError（不消耗重试次数，避免批量任务 3 次后永久 failed）。
func (d *Deps) gateBilibili(fn queue.HandlerFunc) queue.HandlerFunc {
	return func(ctx context.Context, job *queue.Job) error {
		if until, suspended := d.suspendUntil(ctx); suspended {
			if d.releaseSuspendedDownloadJob(ctx, job) {
				return nil
			}
			return queue.DeferUntil(until, "bilibili suspend active")
		}
		err := fn(ctx, job)
		if err == nil {
			return nil
		}
		var deferErr *queue.DeferError
		if errors.As(err, &deferErr) {
			return err
		}
		if bilibili.IsRiskControl(err) || bilibili.IsCircuitOpen(err) {
			nowFn := d.now
			if nowFn == nil {
				nowFn = time.Now
			}
			until := nowFn().Add(bilibili.DefaultSuspendDuration)
			if t, ok := d.suspendUntil(ctx); ok {
				until = t
			}
			return queue.DeferUntil(until, err.Error())
		}
		return err
	}
}

// bilibiliResumeJobTypes 是风控恢复前需要去重并错峰释放的 B 站依赖队列任务类型。
var bilibiliResumeJobTypes = []string{
	queue.JobUpdateFavList, queue.JobUpdateFavVideos, queue.JobUpdateSubscription,
	queue.JobFixInvalidFavVideos, queue.JobPullVideoInfo, queue.JobDownloadComments,
	queue.JobDownloadDanmaku, queue.JobDownloadVideoTags, queue.JobDownloadVideo, queue.JobDownloadAudio,
}

// resumeSpreadWindow 是风控恢复后积压任务的目标释放窗口；避免持续风控期间积累的大量 pending
// 任务在恢复瞬间同时到期形成 412 雪崩。
const resumeSpreadWindow = 30 * time.Minute

func bilibiliResumeTypeArgs() (string, []any) {
	ph := strings.TrimSuffix(strings.Repeat("?,", len(bilibiliResumeJobTypes)), ",")
	args := make([]any, 0, len(bilibiliResumeJobTypes))
	for _, t := range bilibiliResumeJobTypes {
		args = append(args, t)
	}
	return ph, args
}

// skipScheduledBilibiliTask 在 B 站风控暂停期间跳过依赖 B 站 API 的定时任务派发，防止暂停期间
// 每 10 分钟继续产生大量重复 pending 任务（旧行为在 12 小时内堆积 5000+ 重复任务）。
func (d *Deps) skipScheduledBilibiliTask(ctx context.Context, task string) bool {
	if until, suspended := d.suspendUntil(ctx); suspended {
		d.logInfo("jobs: B 站风控暂停中，跳过定时任务派发", "task", task, "until", storage.FormatJobTime(until))
		return true
	}
	return false
}

// prepareBilibiliResume 在 suspend 结束、熔断器解除前整理积压的 B 站任务：
//  1. 按 (job_type,payload) 去重 pending 任务（重复的置为 cancelled）；
//  2. 将剩余待执行任务在 resumeSpreadWindow 内均匀错峰（最小间隔 1.5s、最大 30s），
//     避免恢复瞬间数千任务同时到期再次触发 412。
func (d *Deps) prepareBilibiliResume(ctx context.Context) {
	if d == nil || d.DB == nil || len(bilibiliResumeJobTypes) == 0 {
		return
	}
	nowFn := d.now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn()
	nowText := storage.FormatJobTime(now)
	ph, typeArgs := bilibiliResumeTypeArgs()

	cancelArgs := make([]any, 0, 4+2*len(bilibiliResumeJobTypes))
	cancelArgs = append(cancelArgs, queue.JobStatusCancelled, "deduplicated pending duplicate", nowText, queue.JobStatusPending)
	cancelArgs = append(cancelArgs, typeArgs...)
	cancelArgs = append(cancelArgs, queue.JobStatusPending)
	cancelArgs = append(cancelArgs, typeArgs...)
	res, err := d.DB.MainWrite().ExecContext(ctx,
		`UPDATE go_jobs SET status = ?, locked_at = NULL, last_error = ?, updated_at = ?
		 WHERE status = ? AND job_type IN (`+ph+`)
		   AND id NOT IN (
		     SELECT MIN(id) FROM go_jobs WHERE status = ? AND job_type IN (`+ph+`) GROUP BY job_type, payload
		   )`, cancelArgs...)
	deduped := int64(0)
	if err != nil {
		d.logWarn("jobs: 风控恢复前去重积压任务失败", "error", err)
	} else {
		deduped, _ = res.RowsAffected()
	}

	queryArgs := make([]any, 0, 1+len(bilibiliResumeJobTypes))
	queryArgs = append(queryArgs, queue.JobStatusPending)
	queryArgs = append(queryArgs, typeArgs...)
	rows, err := d.DB.MainRead().QueryContext(ctx,
		`SELECT id FROM go_jobs WHERE status = ? AND job_type IN (`+ph+`)
		 ORDER BY CASE job_type
		   WHEN 'update_fav_list' THEN 0
		   WHEN 'update_subscription' THEN 1
		   WHEN 'update_fav_videos' THEN 2
		   WHEN 'fix_invalid_fav_videos' THEN 3
		   WHEN 'pull_video_info' THEN 4
		   WHEN 'download_comments' THEN 5
		   ELSE 6 END, id`, queryArgs...)
	if err != nil {
		d.logWarn("jobs: 风控恢复前读取积压任务失败", "error", err)
		return
	}
	ids := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			d.logWarn("jobs: 风控恢复前扫描积压任务失败", "error", err)
			return
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		d.logWarn("jobs: 风控恢复前遍历积压任务失败", "error", err)
		return
	}
	_ = rows.Close()
	if len(ids) == 0 {
		d.logInfo("jobs: 风控恢复前检查积压任务", "deduplicated", deduped, "pending", 0)
		return
	}
	gap := resumeSpreadWindow / time.Duration(len(ids))
	if gap < 1500*time.Millisecond {
		gap = 1500 * time.Millisecond
	}
	if gap > 30*time.Second {
		gap = 30 * time.Second
	}
	base := now.Add(2 * time.Second)
	lastAt := base.Add(time.Duration(len(ids)-1) * gap)
	tx, err := d.DB.MainWrite().BeginTx(ctx, nil)
	if err != nil {
		d.logWarn("jobs: 风控恢复前开启错峰事务失败", "error", err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	for i, id := range ids {
		runAt := storage.FormatJobTime(base.Add(time.Duration(i) * gap))
		if _, err := tx.ExecContext(ctx,
			`UPDATE go_jobs SET run_at = ?, updated_at = ? WHERE id = ? AND status = ?`,
			runAt, nowText, id, queue.JobStatusPending); err != nil {
			d.logWarn("jobs: 风控恢复前错峰任务失败", "job_id", id, "error", err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		d.logWarn("jobs: 风控恢复前提交错峰事务失败", "error", err)
		return
	}
	d.logInfo("jobs: 风控恢复前已去重并错峰释放积压任务",
		"deduplicated", deduped, "pending", len(ids), "gap", gap.String(),
		"first_at", storage.FormatJobTime(base), "last_at", storage.FormatJobTime(lastAt))
}

// releaseSuspendedDownloadJob 处理风控暂停期间已被派发的下载任务（download_video/download_audio）：
// 将 download_queue 槽位归还 pending 并让本次 Job 干净退出（等价旧版下载 Job 归还槽位），
// 避免 2h 暂停期间占用 running 槽位或恢复后与 ProcessDownloadQueue 重复派发。
func (d *Deps) releaseSuspendedDownloadJob(ctx context.Context, job *queue.Job) bool {
	if d == nil || job == nil || d.DownloadQueue == nil {
		return false
	}
	if job.Type != queue.JobDownloadVideo && job.Type != queue.JobDownloadAudio {
		return false
	}
	params, err := decodePayloadMap(job)
	if err != nil {
		return false
	}
	dqID := payloadInt64(params, "download_queue_id")
	if dqID <= 0 {
		return false
	}
	_, _ = d.DownloadQueue.MarkPending(ctx, dqID)
	task, err := d.DownloadQueue.Get(ctx, dqID)
	if err != nil || task == nil {
		return false
	}
	if task.Status != queue.DownloadQueuePending {
		return false
	}
	d.logInfo("jobs: 风控暂停中，下载任务已归还 pending，跳过本次执行",
		appendLogAttrs(d.videoLogArgsByIDPayload(ctx, params), "download_queue_id", dqID)...)
	return true
}

// videoLogArgsByIDPayload 按 payload 中的 video_id / video_part_id 查询视频身份字段（用于无 videoState 的日志）。
func (d *Deps) videoLogArgsByIDPayload(ctx context.Context, params map[string]any) []any {
	if partID := payloadInt64(params, "video_part_id"); partID > 0 {
		if info := d.lookupVideoLogInfoByPartID(ctx, partID); info != nil {
			return videoLogArgsFor(info.ID, info.BVID, info.Title)
		}
	}
	if vid := payloadInt64(params, "video_id", "video"); vid > 0 {
		return d.videoLogArgs(ctx, vid)
	}
	return nil
}
