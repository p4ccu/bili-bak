package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/p4ccu/bili-bak/internal/queue"
)

func (r *Registry) cmdUpdateVideoStats(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("app:update-video-stats", flag.ContinueOnError)
	fs.SetOutput(out)
	force := fs.Bool("force", false, "全量更新有效视频")
	status := fs.Bool("status", false, "仅输出统计")
	autoUpdate := fs.Bool("auto-update", false, "按比例抽样最久未更新的视频")
	percent := fs.Int("percent", 3, "auto-update 抽样百分比")
	sleep := fs.Int("sleep", 5, "每个任务错峰延迟秒数")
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
		var total, needFix int64
		_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM videos WHERE deleted_at IS NULL AND invalid = 0`).Scan(&total)
		_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM videos WHERE deleted_at IS NULL AND invalid = 0 AND (view = 0 OR duration = 0)`).Scan(&needFix)
		fmt.Fprintf(out, "播放量统计：有效视频 %d，view=0 或 duration=0 需修复 %d\n", total, needFix)
		return nil
	}
	var ids []int64
	switch {
	case videoID > 0:
		found, qerr := r.queryInt64Column(ctx, db.MainRead(),
			`SELECT id FROM videos WHERE id = ? AND deleted_at IS NULL AND invalid = 0`, videoID)
		if qerr != nil {
			return qerr
		}
		if len(found) == 0 {
			fmt.Fprintf(out, "视频 %d 不存在、已软删或已失效，跳过\n", videoID)
			return nil
		}
		ids = found
	case *force:
		ids, err = r.queryInt64Column(ctx, db.MainRead(),
			`SELECT id FROM videos WHERE deleted_at IS NULL AND invalid = 0 ORDER BY updated_at ASC, id ASC`)
	case *autoUpdate:
		var total int64
		if qerr := db.MainRead().QueryRowContext(ctx,
			`SELECT COUNT(*) FROM videos WHERE deleted_at IS NULL AND invalid = 0`).Scan(&total); qerr != nil {
			return qerr
		}
		limit := int((total*int64(*percent) + 99) / 100)
		if limit < 1 {
			limit = 1
		}
		ids, err = r.queryInt64Column(ctx, db.MainRead(),
			`SELECT id FROM videos WHERE deleted_at IS NULL AND invalid = 0 ORDER BY updated_at ASC, id ASC LIMIT ?`, limit)
	default:
		ids, err = r.queryInt64Column(ctx, db.MainRead(),
			`SELECT id FROM videos WHERE deleted_at IS NULL AND invalid = 0 AND (view = 0 OR duration = 0) ORDER BY id`)
	}
	if err != nil {
		return err
	}
	now := r.deps.Now()
	stagger := time.Duration(*sleep) * time.Second
	if *sleep < 0 {
		stagger = 0
	}
	for i, id := range ids {
		var runAt time.Time
		if stagger > 0 {
			runAt = now.Add(time.Duration(i) * stagger)
		}
		if _, err := r.deps.enqueue(ctx, queue.EnqueueRequest{
			Queue: queue.QueueDefault, JobType: queue.JobPullVideoInfo,
			Payload: map[string]any{"video_id": id}, RunAt: runAt,
		}); err != nil {
			return err
		}
	}
	fmt.Fprintf(out, "已派发播放量更新任务（pull_video_info）%d 个（错峰 %ds）\n", len(ids), *sleep)
	return nil
}
