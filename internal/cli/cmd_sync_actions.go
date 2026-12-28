package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/p4ccu/bili-bak/internal/jobs"
	"github.com/p4ccu/bili-bak/internal/queue"
)

func (r *Registry) syncMediaFavVideos(ctx context.Context, favOpt string, favPage int, pageProvided bool, out io.Writer) error {
	selected, err := r.favoriteTargets(ctx, favOpt)
	if err != nil {
		return err
	}
	if pageProvided && favPage < 1 {
		return fmt.Errorf("--fav-page 必须 >= 1: %d", favPage)
	}
	base := r.deps.Now()
	seq := 0
	nextRunAt := func() time.Time {
		runAt := time.Time{}
		if seq > 0 {
			runAt = base.Add(time.Duration(seq) * jobs.FavVideoSyncStagger)
		}
		seq++
		return runAt
	}
	enqueued := 0
	for _, favID := range selected {
		if pageProvided {
			if _, err := r.deps.enqueue(ctx, queue.EnqueueRequest{
				Queue: queue.QueueDefault, JobType: queue.JobUpdateFavVideos,
				RunAt: nextRunAt(), Payload: map[string]any{"fav": favID, "page": favPage},
				UniqueKey: fmt.Sprintf("update_fav_videos:%d:%d", favID, favPage),
			}); err != nil {
				return err
			}
			enqueued++
			continue
		}
		var mediaCount int64
		_ = r.deps.DB.MainRead().QueryRowContext(ctx, `SELECT media_count FROM favorite_lists WHERE id = ?`, favID).Scan(&mediaCount)
		maxPage := int((mediaCount + favPageSize - 1) / favPageSize)
		if maxPage < 1 {
			maxPage = 1
		}
		for page := 1; page <= maxPage; page++ {
			if _, err := r.deps.enqueue(ctx, queue.EnqueueRequest{
				Queue: queue.QueueDefault, JobType: queue.JobUpdateFavVideos,
				RunAt: nextRunAt(), Payload: map[string]any{"fav": favID, "page": page},
				UniqueKey: fmt.Sprintf("update_fav_videos:%d:%d", favID, page),
			}); err != nil {
				return err
			}
			enqueued++
		}
	}
	fmt.Fprintf(out, "已派发收藏视频同步任务 %d 个（收藏夹 %d 个）\n", enqueued, len(selected))
	return nil
}

func (r *Registry) syncMediaFixInvalid(ctx context.Context, favOpt string, favPage int, pageProvided bool, out io.Writer) error {
	selected, err := r.favoriteTargets(ctx, favOpt)
	if err != nil {
		return err
	}
	if pageProvided && favPage < 1 {
		return fmt.Errorf("--fav-page 必须 >= 1: %d", favPage)
	}
	base := r.deps.Now()
	seq := 0
	enqueued := 0
	for _, favID := range selected {
		if pageProvided {
			if _, err := r.deps.enqueue(ctx, queue.EnqueueRequest{
				Queue: queue.QueueDefault, JobType: queue.JobFixInvalidFavVideos,
				RunAt:     base.Add(time.Duration(seq) * jobs.FavVideoSyncStagger),
				Payload:   map[string]any{"fav": favID, "page": favPage},
				UniqueKey: fmt.Sprintf("fix_invalid_fav_videos:%d:%d", favID, favPage),
			}); err != nil {
				return err
			}
			seq++
			enqueued++
			continue
		}
		var mediaCount int64
		_ = r.deps.DB.MainRead().QueryRowContext(ctx, `SELECT media_count FROM favorite_lists WHERE id = ?`, favID).Scan(&mediaCount)
		maxPage := int((mediaCount + favPageSize - 1) / favPageSize)
		if maxPage < 1 {
			maxPage = 1
		}
		for page := 1; page <= maxPage; page++ {
			if _, err := r.deps.enqueue(ctx, queue.EnqueueRequest{
				Queue: queue.QueueDefault, JobType: queue.JobFixInvalidFavVideos,
				RunAt:     base.Add(time.Duration(seq) * jobs.FavVideoSyncStagger),
				Payload:   map[string]any{"fav": favID, "page": page},
				UniqueKey: fmt.Sprintf("fix_invalid_fav_videos:%d:%d", favID, page),
			}); err != nil {
				return err
			}
			seq++
			enqueued++
		}
	}
	fmt.Fprintf(out, "已派发失效收藏视频修复任务（fix_invalid_fav_videos）%d 个（收藏夹 %d 个）\n", enqueued, len(selected))
	return nil
}

func (r *Registry) syncMediaSubscriptions(ctx context.Context, subOpt string, pullAll bool, out io.Writer) error {
	subIDs, err := r.subscriptionTargets(ctx, subOpt)
	if err != nil {
		return err
	}
	for _, id := range subIDs {
		if _, err := r.deps.enqueue(ctx, queue.EnqueueRequest{
			Queue: queue.QueueDefault, JobType: queue.JobUpdateSubscription,
			Payload:   map[string]any{"subscription_id": id, "pull_all": pullAll},
			UniqueKey: fmt.Sprintf("update_subscription:%d:%t", id, pullAll),
		}); err != nil {
			return err
		}
	}
	fmt.Fprintf(out, "已派发订阅更新任务 %d 个（pull_all=%v）\n", len(subIDs), pullAll)
	return nil
}

func (r *Registry) syncMediaVideoParts(ctx context.Context, videoID int64, out io.Writer) error {
	query := `SELECT id FROM videos WHERE deleted_at IS NULL AND invalid = 0`
	qargs := []any{}
	if videoID > 0 {
		query += ` AND id = ?`
		qargs = append(qargs, videoID)
	}
	ids, err := r.queryInt64Column(ctx, r.deps.DB.MainRead(), query, qargs...)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := r.deps.enqueue(ctx, queue.EnqueueRequest{
			Queue: queue.QueueDefault, JobType: queue.JobPullVideoInfo,
			Payload: map[string]any{"video_id": id}, UniqueKey: fmt.Sprintf("pull_video_info:video:%d", id),
		}); err != nil {
			return err
		}
	}
	fmt.Fprintf(out, "已派发视频分 P 更新任务（pull_video_info）%d 个\n", len(ids))
	return nil
}

func (r *Registry) syncMediaDownload(ctx context.Context, videoID int64, out io.Writer) error {
	query := `SELECT id FROM video_parts`
	qargs := []any{}
	if videoID > 0 {
		query += ` WHERE video_id = ?`
		qargs = append(qargs, videoID)
	}
	query += ` ORDER BY id`
	ids, err := r.queryInt64Column(ctx, r.deps.DB.MainRead(), query, qargs...)
	if err != nil {
		return err
	}
	jd := r.deps.jobsDeps()
	processed := 0
	for _, partID := range ids {
		if err := jobs.RunJobOnce(ctx, jd, queue.JobScanVideoLocalFile, map[string]any{
			"video_part_id": partID, "download": true,
		}); err != nil {
			return fmt.Errorf("检查分 P %d 下载失败: %w", partID, err)
		}
		processed++
	}
	fmt.Fprintf(out, "已检查分 P 本地文件并尝试入队下载：%d 个\n", processed)
	return nil
}

func (r *Registry) cmdProcessDownloadQueue(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("app:process-download-queue", flag.ContinueOnError)
	fs.SetOutput(out)
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	if err := rejectPositional(fs); err != nil {
		return err
	}
	if err := jobs.RunProcessDownloadQueue(ctx, r.deps.jobsDeps()); err != nil {
		return err
	}
	fmt.Fprintln(out, "download_queue 处理完成")
	return nil
}
