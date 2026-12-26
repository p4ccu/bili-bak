package cli

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/p4ccu/bili-bak/internal/queue"
)

func (r *Registry) cmdDanmakuDownload(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("app:danmaku-download", flag.ContinueOnError)
	fs.SetOutput(out)
	force := fs.Bool("force", false, "不跳过已下载分 P")
	status := fs.Bool("status", false, "仅输出统计")
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	videoID, _, err := optionalPositionalInt64(fs, "video_id")
	if err != nil {
		return err
	}
	db := r.deps.DB
	if *status {
		var totalParts, downloadedParts, legacyCount, fileCount int64
		_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM video_parts`).Scan(&totalParts)
		_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM video_parts WHERE danmaku_downloaded_at IS NOT NULL`).Scan(&downloadedParts)
		_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM danmaku`).Scan(&legacyCount)
		_ = db.MainRead().QueryRowContext(ctx, `SELECT COALESCE(SUM(count), 0) FROM danmaku_files`).Scan(&fileCount)
		fmt.Fprintf(out, "弹幕下载统计：分 P 总数 %d，已下载 %d，弹幕条数（遗留表 %d + 文件索引 %d）= %d\n",
			totalParts, downloadedParts, legacyCount, fileCount, legacyCount+fileCount)
		return nil
	}
	var query string
	qargs := []any{}
	if videoID > 0 {
		query = `SELECT id FROM video_parts WHERE video_id = ? ORDER BY id`
		qargs = append(qargs, videoID)
	} else {
		query = `SELECT vp.id FROM video_parts vp JOIN videos v ON v.id = vp.video_id
			WHERE v.deleted_at IS NULL AND v.invalid = 0`
		if !*force {
			query += ` AND vp.danmaku_downloaded_at IS NULL`
		}
		query += ` ORDER BY vp.id`
	}
	ids, err := r.queryInt64Column(ctx, db.MainRead(), query, qargs...)
	if err != nil {
		return err
	}
	for _, partID := range ids {
		if _, err := r.deps.enqueue(ctx, queue.EnqueueRequest{
			Queue: queue.QueueSlow, JobType: queue.JobDownloadDanmaku,
			Payload: map[string]any{"video_part_id": partID},
		}); err != nil {
			return err
		}
	}
	fmt.Fprintf(out, "已派发弹幕下载任务 %d 个（slow 队列，force=%v）\n", len(ids), *force)
	return nil
}

func (r *Registry) cmdDownloadTags(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("app:download-tags", flag.ContinueOnError)
	fs.SetOutput(out)
	force := fs.Bool("force", false, "不跳过已有 tags 的视频")
	maxVideos := fs.Int("max-videos", 3000, "最大处理视频数（未指定 video_id 时）")
	status := fs.Bool("status", false, "仅输出统计")
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	videoID, _, err := optionalPositionalInt64(fs, "video_id")
	if err != nil {
		return err
	}
	db := r.deps.DB
	if *status {
		var total, missing int64
		_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM videos WHERE deleted_at IS NULL AND invalid = 0`).Scan(&total)
		_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM videos WHERE deleted_at IS NULL AND invalid = 0 AND tags IS NULL`).Scan(&missing)
		fmt.Fprintf(out, "标签补全统计：有效视频 %d，tags 为空 %d\n", total, missing)
		return nil
	}
	query := `SELECT id FROM videos WHERE deleted_at IS NULL AND invalid = 0`
	qargs := []any{}
	if !*force {
		query += ` AND tags IS NULL`
	}
	if videoID > 0 {
		query += ` AND id = ?`
		qargs = append(qargs, videoID)
	} else {
		limit := *maxVideos
		if limit <= 0 {
			limit = 3000
		}
		query += ` ORDER BY id LIMIT ?`
		qargs = append(qargs, limit)
	}
	ids, err := r.queryInt64Column(ctx, db.MainRead(), query, qargs...)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := r.deps.enqueue(ctx, queue.EnqueueRequest{
			Queue: queue.QueueDefault, JobType: queue.JobDownloadVideoTags,
			Payload: map[string]any{"video_id": id},
		}); err != nil {
			return err
		}
	}
	fmt.Fprintf(out, "已派发视频标签下载任务 %d 个（default 队列）\n", len(ids))
	return nil
}
