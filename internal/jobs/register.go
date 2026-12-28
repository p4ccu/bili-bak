package jobs

import (
	"context"

	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// jobStoreEnqueuer 在未显式注入 Worker Pool 时退回直写 go_jobs（便于调度器/测试）。
type jobStoreEnqueuer struct {
	db *storage.DBManager
}

func (e jobStoreEnqueuer) Enqueue(ctx context.Context, req queue.EnqueueRequest) (queue.EnqueueResult, error) {
	return queue.NewJobStore(e.db).Enqueue(ctx, req)
}

// RegisterAll 注册全部 21 种核心 Job Type 与 9 种运维辅助 Job Type。
// 若 deps.Scheduler 非空，同时完成 18 项 scheduled_tasks 绑定（等价调用 WireScheduler）。
func RegisterAll(pool *queue.Pool, deps Deps) error {
	d := deps.normalize(pool)
	if d.Queue == nil && d.Pool != nil {
		d.Queue = d.Pool
	}
	if d.Pool == nil && d.Queue != nil {
		d.Pool = d.Queue
	}
	reg := (*queue.Registry)(nil)
	if pool != nil {
		reg = pool.Registry()
	} else if d.Pool != nil {
		reg = d.Pool.Registry()
	} else if d.Queue != nil {
		reg = d.Queue.Registry()
	}
	if reg == nil && d.DB != nil {
		// 允许仅用 Registry 注册的场景：独立构造一个 registry（调用方需自行持有）。
		reg = queue.NewRegistry()
	}
	if reg == nil {
		return nil
	}
	for jobType, fn := range coreHandlers(d) {
		reg.Register(jobType, fn)
	}
	for jobType, fn := range opsHandlers(d) {
		reg.Register(jobType, fn)
	}
	if pool != nil {
		pool.SetLabeler(d.jobLogLabeler)
	}
	if d.Scheduler != nil {
		if err := WireScheduler(d.Scheduler, *d); err != nil {
			return err
		}
	}
	return nil
}

func coreHandlers(d *Deps) map[string]queue.HandlerFunc {
	gate := d.gateBilibili
	return map[string]queue.HandlerFunc{
		queue.JobDownloadVideo:               gate(d.handleDownloadVideo),
		queue.JobDownloadAudio:               gate(d.handleDownloadAudio),
		queue.JobDownloadComments:            gate(d.handleDownloadComments),
		queue.JobDownloadDanmaku:             gate(d.handleDownloadDanmaku),
		queue.JobDownloadVideoTags:           gate(d.handleDownloadVideoTags),
		queue.JobPullVideoInfo:               gate(d.handlePullVideoInfo),
		queue.JobTranscodeVideo:              d.handleTranscodeVideo,
		queue.JobUpdateFavList:               gate(d.handleUpdateFavList),
		queue.JobUpdateFavVideos:             gate(d.handleUpdateFavVideos),
		queue.JobUpdateSubscription:          gate(d.handleUpdateSubscription),
		queue.JobFixInvalidFavVideos:         gate(d.handleFixInvalidFavVideos),
		queue.JobDownloadCoverImage:          d.handleDownloadCoverImage,
		queue.JobRebuildVideosCache:          d.handleRebuildVideosCache,
		queue.JobOptimizeImages:              d.handleOptimizeImages,
		queue.JobScanVideoLocalFile:          d.handleScanVideoLocalFile,
		queue.JobTriggerProcessDownloadQueue: d.handleTriggerProcessDownloadQueue,
		queue.JobNotifyCookieExpired:         d.notifyHandler(func(n *queue.Notifier, ctx context.Context, j *queue.Job) error { return n.HandleCookieExpired(ctx, j) }),
		queue.JobNotifyVideoFrozen:           d.notifyHandler(func(n *queue.Notifier, ctx context.Context, j *queue.Job) error { return n.HandleVideoFrozen(ctx, j) }),
		queue.JobNotifyVideoDownloaded: d.notifyHandler(func(n *queue.Notifier, ctx context.Context, j *queue.Job) error {
			return n.HandleVideoDownloaded(ctx, j)
		}),
		queue.JobSendMail:              d.notifyHandler(func(n *queue.Notifier, ctx context.Context, j *queue.Job) error { return n.HandleSendMail(ctx, j) }),
		queue.JobBilibiliSuspendResume: d.handleBilibiliSuspendResume,
	}
}

func (d *Deps) notifyHandler(fn func(*queue.Notifier, context.Context, *queue.Job) error) queue.HandlerFunc {
	return func(ctx context.Context, job *queue.Job) error {
		if d.Notifier == nil {
			return nil
		}
		return fn(d.Notifier, ctx, job)
	}
}

func opsHandlers(d *Deps) map[string]queue.HandlerFunc {
	return map[string]queue.HandlerFunc{
		queue.JobScanCoverImage:         d.handleScanCoverImage,
		queue.JobMakeHumanReadableNames: d.handleMakeHumanReadableNames,
		queue.JobQueueFlush:             d.handleQueueFlush,
		queue.JobHorizonClear:           d.handleHorizonClear,
		queue.JobDanmakuMigrateToFiles:  d.handleDanmakuMigrateToFiles,
		queue.JobCommentsBackfillUsers:  d.handleCommentsBackfillUsers,
		queue.JobCommentsReclaimSpace:   d.handleCommentsReclaimSpace,
		queue.JobDatabaseMaintenance:    d.handleDatabaseMaintenance,
		queue.JobCleanupOrphanData:      d.handleCleanupOrphanData,
		queue.JobRunCLICommand:          d.handleRunCLICommand,
	}
}
