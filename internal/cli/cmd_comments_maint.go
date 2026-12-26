package cli

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/p4ccu/bili-bak/internal/jobs"
	"github.com/p4ccu/bili-bak/internal/queue"
)

func (r *Registry) cmdCommentsBackfillUsers(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("app:comments-backfill-users", flag.ContinueOnError)
	fs.SetOutput(out)
	batch := fs.Int("batch", 500, "游标批大小（最小 50）")
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	if err := rejectPositional(fs); err != nil {
		return err
	}
	b := *batch
	if b < 50 {
		b = 500
	}
	if err := jobs.RunJobOnce(ctx, r.deps.jobsDeps(), queue.JobCommentsBackfillUsers, map[string]any{
		"batch": b,
	}); err != nil {
		return err
	}
	fmt.Fprintf(out, "评论用户回填完成（batch=%d）\n", b)
	return nil
}

func (r *Registry) cmdCommentsReclaimSpace(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("app:comments-reclaim-space", flag.ContinueOnError)
	fs.SetOutput(out)
	chunk := fs.Int("chunk", 1000, "按 id 范围分块大小")
	vacuum := fs.Bool("vacuum", false, "完成后对 comments.sqlite 执行 VACUUM")
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	if err := rejectPositional(fs); err != nil {
		return err
	}
	ch := *chunk
	if ch <= 0 {
		ch = 1000
	}
	if err := jobs.RunJobOnce(ctx, r.deps.jobsDeps(), queue.JobCommentsReclaimSpace, map[string]any{
		"chunk": ch, "vacuum": *vacuum,
	}); err != nil {
		return err
	}
	fmt.Fprintf(out, "评论空间回收完成（chunk=%d vacuum=%v）\n", ch, *vacuum)
	return nil
}

func (r *Registry) cmdCleanupOrphanData(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("app:cleanup-orphan-data", flag.ContinueOnError)
	fs.SetOutput(out)
	force := fs.Bool("force", false, "真正执行清理（默认仅报告）")
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	if err := rejectPositional(fs); err != nil {
		return err
	}
	if err := jobs.RunJobOnce(ctx, r.deps.jobsDeps(), queue.JobCleanupOrphanData, map[string]any{
		"force": *force,
	}); err != nil {
		return err
	}
	if *force {
		fmt.Fprintln(out, "孤儿数据清理完成（force=true，已删除主库/评论库孤儿行）")
	} else {
		fmt.Fprintln(out, "孤儿数据扫描完成（仅报告，未删除；使用 --force 才执行清理）")
	}
	return nil
}
