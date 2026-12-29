package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

type favVideosPayload struct {
	Fav  int64 `json:"fav"`
	Page int   `json:"page"`
}

// WireScheduler 将全部 18 项 scheduled_tasks 绑定到对应业务动作。
// 闸门与 withoutOverlapping 由 queue.Scheduler 统一处理，本函数只负责动作语义。
func WireScheduler(sched *queue.Scheduler, deps Deps) error {
	if sched == nil {
		return errors.New("jobs: Scheduler 为 nil")
	}
	d := deps.normalize(deps.Pool)
	if d.Queue == nil && deps.Queue != nil {
		d.Queue = deps.Queue
		d.Pool = deps.Queue
	}
	if d.Scheduler == nil {
		d.Scheduler = sched
	}
	handlers := map[string]func(context.Context, queue.TaskDef) error{
		"update_fav": func(ctx context.Context, _ queue.TaskDef) error {
			if d.skipScheduledBilibiliTask(ctx, "update_fav") {
				return nil
			}
			_, err := d.enqueue(ctx, queue.EnqueueRequest{
				Queue: queue.QueueDefault, JobType: queue.JobUpdateFavList, UniqueKey: "update_fav_list",
			})
			return err
		},
		"update_fav_videos": func(ctx context.Context, _ queue.TaskDef) error {
			if d.now().In(storage.DefaultLocation()).Hour() == 4 {
				d.logInfo("jobs: 04:00 时段让位全量同步，跳过增量收藏视频任务")
				return nil
			}
			count, err := newJobStore(d.DB).countVideos(ctx)
			if err != nil {
				return err
			}
			if count == 0 {
				return d.enqueueFavVideos(ctx, true)
			}
			return d.enqueueFavVideos(ctx, false)
		},
		"update_fav_videos_all": func(ctx context.Context, _ queue.TaskDef) error {
			return d.enqueueFavVideos(ctx, true)
		},
		"fix_invalid_fav_videos": func(ctx context.Context, _ queue.TaskDef) error {
			return d.enqueueFixInvalidFavs(ctx)
		},
		"comments_download": func(ctx context.Context, _ queue.TaskDef) error {
			return d.enqueueDownloadAllComments(ctx)
		},
		"video_stats": func(ctx context.Context, _ queue.TaskDef) error {
			return d.enqueueAutoVideoStats(ctx, 3, 5*time.Second)
		},
		"update_subscription": func(ctx context.Context, _ queue.TaskDef) error {
			return d.enqueueAllSubscriptions(ctx)
		},
		"download_queue": func(ctx context.Context, _ queue.TaskDef) error {
			return d.processDownloadQueue(ctx)
		},
		"human_readable_names": func(ctx context.Context, _ queue.TaskDef) error {
			return d.makeHumanReadableNames(ctx)
		},
		"cover_scan": func(ctx context.Context, _ queue.TaskDef) error {
			return d.scanCoverImages(ctx, "favorite")
		},
		"no_parts_valid": func(ctx context.Context, _ queue.TaskDef) error {
			return d.updateNoPartsValidVideo(ctx, 0, false)
		},
		"freeze_fix": func(ctx context.Context, _ queue.TaskDef) error {
			return d.fixFreezeStatus(ctx)
		},
		"system_stats": func(ctx context.Context, _ queue.TaskDef) error {
			return d.calculateSystemStats(ctx)
		},
		"rotate_system_logs": func(ctx context.Context, _ queue.TaskDef) error {
			return d.rotateSystemLogs(ctx)
		},
		"database_analyze": func(ctx context.Context, _ queue.TaskDef) error {
			return d.analyzeDatabase(ctx)
		},
		"database_vacuum": func(ctx context.Context, _ queue.TaskDef) error {
			return d.vacuumDatabase(ctx)
		},
		"horizon_snapshot": func(ctx context.Context, _ queue.TaskDef) error {
			return d.handleHorizonSnapshot(ctx, nil)
		},
		"stats_send": func(ctx context.Context, _ queue.TaskDef) error {
			return d.handleStatsSend(ctx, nil)
		},
	}
	for _, def := range queue.ScheduledTasks {
		fn, ok := handlers[def.Key]
		if !ok {
			return fmt.Errorf("jobs: 缺少定时任务处理器 %s", def.Key)
		}
		sched.Handle(def.Key, fn)
	}
	return nil
}

// RegisterScheduledTasks 是 WireScheduler 的语义别名。
func RegisterScheduledTasks(sched *queue.Scheduler, deps Deps) error {
	return WireScheduler(sched, deps)
}

func (d *Deps) favoriteListSummaries(ctx context.Context) ([]struct{ ID, MediaCount int64 }, error) {
	rows, err := d.DB.MainRead().QueryContext(ctx, `SELECT id, media_count FROM favorite_lists ORDER BY sort_order ASC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]struct{ ID, MediaCount int64 }, 0)
	for rows.Next() {
		var item struct{ ID, MediaCount int64 }
		if err := rows.Scan(&item.ID, &item.MediaCount); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (d *Deps) enqueueFavVideos(ctx context.Context, allPages bool) error {
	if d.skipScheduledBilibiliTask(ctx, "update_fav_videos") {
		return nil
	}
	favs, err := d.favoriteListSummaries(ctx)
	if err != nil {
		return err
	}
	base := d.now()
	seq := 0
	const pageSize = 40
	for _, fav := range favs {
		maxPage := int((fav.MediaCount + pageSize - 1) / pageSize)
		if maxPage < 1 {
			maxPage = 1
		}
		if !allPages && maxPage > 1 {
			maxPage = 1
		}
		for page := 1; page <= maxPage; page++ {
			// 批量分页任务错峰派发（旧版更新类任务 ~1 req/s 限流），避免并发打满 fav/resource/list 触发 412。
			runAt := time.Time{}
			if seq > 0 {
				runAt = base.Add(time.Duration(seq) * FavVideoSyncStagger)
			}
			seq++
			if _, err := d.enqueue(ctx, queue.EnqueueRequest{
				Queue: queue.QueueDefault, JobType: queue.JobUpdateFavVideos,
				RunAt: runAt, Payload: favVideosPayload{Fav: fav.ID, Page: page},
				UniqueKey: fmt.Sprintf("update_fav_videos:%d:%d", fav.ID, page),
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *Deps) enqueueFixInvalidFavs(ctx context.Context) error {
	if d.skipScheduledBilibiliTask(ctx, "fix_invalid_fav_videos") {
		return nil
	}
	favs, err := d.favoriteListSummaries(ctx)
	if err != nil {
		return err
	}
	base := d.now()
	seq := 0
	const pageSize = 40
	for _, fav := range favs {
		maxPage := int((fav.MediaCount + pageSize - 1) / pageSize)
		if maxPage < 1 {
			maxPage = 1
		}
		for page := 1; page <= maxPage; page++ {
			// 与旧版 SyncMedia 一致按页派发；单 Job 拉全部页会并发打爆 fav/resource/list（04:00 412 根因）。
			runAt := time.Time{}
			if seq > 0 {
				runAt = base.Add(time.Duration(seq) * FavVideoSyncStagger)
			}
			seq++
			if _, err := d.enqueue(ctx, queue.EnqueueRequest{
				Queue: queue.QueueDefault, JobType: queue.JobFixInvalidFavVideos,
				RunAt: runAt, Payload: favVideosPayload{Fav: fav.ID, Page: page},
				UniqueKey: fmt.Sprintf("fix_invalid_fav_videos:%d:%d", fav.ID, page),
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *Deps) enqueueAllSubscriptions(ctx context.Context) error {
	if d.skipScheduledBilibiliTask(ctx, "update_subscription") {
		return nil
	}
	rows, err := d.DB.MainRead().QueryContext(ctx, `SELECT id FROM subscriptions ORDER BY id`)
	if err != nil {
		return err
	}
	ids := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	base := d.now()
	for i, id := range ids {
		runAt := time.Time{}
		if i > 0 {
			runAt = base.Add(time.Duration(i) * FavVideoSyncStagger)
		}
		if _, err := d.enqueue(ctx, queue.EnqueueRequest{
			Queue: queue.QueueDefault, JobType: queue.JobUpdateSubscription,
			RunAt: runAt, Payload: map[string]any{"subscription_id": id, "pull_all": false},
			UniqueKey: fmt.Sprintf("update_subscription:%d:0", id),
		}); err != nil {
			return err
		}
	}
	return nil
}

func (d *Deps) enqueueAutoVideoStats(ctx context.Context, percent int, stagger time.Duration) error {
	if d.skipScheduledBilibiliTask(ctx, "video_stats") {
		return nil
	}
	if percent < 1 {
		percent = 1
	}
	if percent > 100 {
		percent = 100
	}
	var total int64
	if err := d.DB.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM videos WHERE deleted_at IS NULL AND invalid = 0`).Scan(&total); err != nil {
		return err
	}
	if total == 0 {
		return nil
	}
	limit := int((total*int64(percent) + 99) / 100)
	if limit < 1 {
		limit = 1
	}
	rows, err := d.DB.MainRead().QueryContext(ctx,
		`SELECT id, bvid FROM videos WHERE deleted_at IS NULL AND invalid = 0 ORDER BY updated_at ASC, id ASC LIMIT ?`, limit)
	if err != nil {
		return err
	}
	type vrow struct {
		id   int64
		bvid string
	}
	list := make([]vrow, 0)
	for rows.Next() {
		var v vrow
		if err := rows.Scan(&v.id, &v.bvid); err != nil {
			rows.Close()
			return err
		}
		list = append(list, v)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	now := d.now()
	for i, v := range list {
		if v.bvid == "" {
			continue
		}
		if _, err := d.enqueue(ctx, queue.EnqueueRequest{
			Queue: queue.QueueDefault, JobType: queue.JobPullVideoInfo,
			Payload: pullVideoInfoPayload{BVID: v.bvid},
			RunAt:   now.Add(time.Duration(i) * stagger),
		}); err != nil {
			return err
		}
	}
	return nil
}

func (d *Deps) enqueueDownloadAllComments(ctx context.Context) error {
	if d.skipScheduledBilibiliTask(ctx, "comments_download") {
		return nil
	}
	if !d.settingBoolOn(ctx, storage.SettingDownloadCommentsEnabled, true) {
		return nil
	}
	cfg, err := d.Settings.GetCommentDownloadConfig(ctx)
	if err != nil {
		return err
	}
	var total int64
	if err := d.DB.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM videos WHERE deleted_at IS NULL AND invalid = 0`).Scan(&total); err != nil {
		return err
	}
	if total == 0 {
		return nil
	}
	maxVideos := cfg.MaxVideos
	if maxVideos <= 0 {
		if cfg.AutoUpdate {
			maxVideos = int(total * int64(cfg.Percent) / 100)
			if maxVideos < 50 {
				maxVideos = 50
			}
		} else {
			maxVideos = 3000
		}
	}
	rows, err := d.DB.MainRead().QueryContext(ctx,
		`SELECT id FROM videos WHERE deleted_at IS NULL AND invalid = 0 ORDER BY comments_updated_at ASC, id ASC LIMIT ?`, maxVideos)
	if err != nil {
		return err
	}
	ids := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	if len(ids) == 0 {
		return nil
	}
	localCounts := make(map[int64]int64, len(ids))
	if commentRead, err := d.DB.CommentReadDB(); err == nil {
		for _, id := range ids {
			var cnt int64
			if err := commentRead.QueryRowContext(ctx, `SELECT COUNT(*) FROM comments WHERE video_id = ?`, id).Scan(&cnt); err == nil {
				localCounts[id] = cnt
			}
		}
	}
	interval := cfg.Interval
	if interval <= 0 {
		interval = 72000 / len(ids)
		if interval < 1 {
			interval = 1
		}
	}
	now := d.now()
	for i, id := range ids {
		var limitPtr *int64
		if cfg.Incremental > 0 {
			lim := localCounts[id] + int64(cfg.Incremental)
			limitPtr = &lim
		}
		if _, err := d.enqueue(ctx, queue.EnqueueRequest{
			Queue: queue.QueueCommentsBatch, JobType: queue.JobDownloadComments,
			Payload:   downloadCommentsPayload{VideoID: id, Limit: limitPtr, Sleep: 0, QueueName: queue.QueueCommentsBatch},
			RunAt:     now.Add(time.Duration(i*interval) * time.Second),
			UniqueKey: fmt.Sprintf("download_comments:batch:%d", id),
		}); err != nil {
			return err
		}
	}
	// 轮询调度成功后批量刷新 comments_updated_at（DownloadCommentsAction 本身不更新）。
	nowText := now.In(storage.DefaultLocation()).Format("2006-01-02 15:04:05")
	placeholders := make([]string, len(ids))
	args := make([]any, 0, len(ids)+1)
	args = append(args, nowText)
	for i, id := range ids {
		placeholders[i] = "?"
		args = append(args, id)
	}
	_, err = d.DB.MainWrite().ExecContext(ctx,
		`UPDATE videos SET comments_updated_at = ? WHERE id IN (`+joinStrings(placeholders, ",")+`)`, args...)
	return err
}

func joinStrings(parts []string, sep string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += sep
		}
		out += p
	}
	return out
}
