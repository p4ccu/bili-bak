package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/p4ccu/bili-bak/internal/jobs"
	"github.com/p4ccu/bili-bak/internal/storage"
)

func (r *Registry) cmdUpdateNoPartsValidVideo(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("app:update-no-parts-valid-video", flag.ContinueOnError)
	fs.SetOutput(out)
	idStr := fs.String("id", "", "限定视频 ID")
	force := fs.Bool("force", false, "绕过 24h 去重缓存")
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	if err := rejectPositional(fs); err != nil {
		return err
	}
	id, err := parseOptionalInt64(*idStr)
	if err != nil {
		return fmt.Errorf("--id 非法: %w", err)
	}
	if err := jobs.RunUpdateNoPartsValidVideo(ctx, r.deps.jobsDeps(), id, *force); err != nil {
		return err
	}
	fmt.Fprintf(out, "无分 P 有效视频检查完成（id=%d force=%v）\n", id, *force)
	return nil
}

func (r *Registry) cmdDownloadDiagnose(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("app:download-diagnose", flag.ContinueOnError)
	fs.SetOutput(out)
	pruneInvalid := fs.Bool("prune-invalid", false, "将失效视频的 pending/running/failed video 队列行置 cancelled")
	resetStale := fs.Bool("reset-stale", false, "将 running 超过 stale-hours 的队列行置 pending")
	staleHours := fs.Int("stale-hours", 6, "running 超时小时数")
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	if err := rejectPositional(fs); err != nil {
		return err
	}
	db := r.deps.DB
	count := func(q string, qargs ...any) int64 {
		var n int64
		_ = db.MainRead().QueryRowContext(ctx, q, qargs...).Scan(&n)
		return n
	}
	invalidParts := count(`SELECT COUNT(*) FROM video_parts vp JOIN videos v ON v.id = vp.video_id WHERE v.invalid = 1`)
	validPending := count(`SELECT COUNT(*) FROM video_parts vp JOIN videos v ON v.id = vp.video_id
		WHERE v.deleted_at IS NULL AND v.invalid = 0 AND (vp.video_download_path IS NULL OR vp.video_download_path = '')`)
	stuckRunning := count(`SELECT COUNT(*) FROM download_queue WHERE status = 'running'`)
	invalidQueue := count(`SELECT COUNT(*) FROM download_queue q WHERE q.type = 'video' AND q.status IN ('pending','running','failed')
		AND EXISTS (SELECT 1 FROM videos v WHERE v.id = q.video_id AND (v.invalid = 1 OR v.deleted_at IS NOT NULL))`)

	fmt.Fprintf(out, "下载诊断报告：\n")
	fmt.Fprintf(out, "  失效视频遗留分 P：%d\n", invalidParts)
	fmt.Fprintf(out, "  有效视频待下载分 P：%d\n", validPending)
	fmt.Fprintf(out, "  滞留 running 下载队列行：%d\n", stuckRunning)
	fmt.Fprintf(out, "  失效视频队列残留（pending/running/failed）：%d\n", invalidQueue)

	if *pruneInvalid {
		now := r.deps.nowString()
		res, err := db.MainWrite().ExecContext(ctx,
			`UPDATE download_queue SET status = 'cancelled', updated_at = ?
			 WHERE type = 'video' AND status IN ('pending','running','failed')
			   AND video_id IN (SELECT id FROM videos WHERE invalid = 1 OR deleted_at IS NOT NULL)`, now)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		fmt.Fprintf(out, "已取消失效视频残留队列行：%d 行（未删除数据）\n", n)
	}
	if *resetStale {
		hours := *staleHours
		if hours <= 0 {
			hours = 6
		}
		cutoff := r.deps.Now().Add(-time.Duration(hours) * time.Hour).In(storage.DefaultLocation()).Format("2006-01-02 15:04:05")
		now := r.deps.nowString()
		res, err := db.MainWrite().ExecContext(ctx,
			`UPDATE download_queue SET status = 'pending', error_msg = 'Reset: stale running', updated_at = ?
			 WHERE status = 'running' AND COALESCE(scheduled_at, updated_at, created_at) < ?`, now, cutoff)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		fmt.Fprintf(out, "已重置滞留 running 队列行为 pending：%d 行（阈值 %d 小时）\n", n, hours)
	}
	return nil
}
