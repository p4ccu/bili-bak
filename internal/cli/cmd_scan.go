package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/p4ccu/bili-bak/internal/jobs"
	"github.com/p4ccu/bili-bak/internal/media"
	"github.com/p4ccu/bili-bak/internal/queue"
)

func (r *Registry) cmdScanVideoFile(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("app:scan-video-file", flag.ContinueOnError)
	fs.SetOutput(out)
	videoIDStr := fs.String("video-id", "", "限定视频 ID")
	force := fs.Bool("force", false, "不限制 video_download_path 为空")
	download := fs.Bool("download", false, "本地文件检查后尝试入队下载")
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	if err := rejectPositional(fs); err != nil {
		return err
	}
	videoID, err := parseOptionalInt64(*videoIDStr)
	if err != nil {
		return fmt.Errorf("--video-id 非法: %w", err)
	}
	var ids []int64
	switch {
	case videoID > 0:
		ids, err = r.queryInt64Column(ctx, r.deps.DB.MainRead(),
			`SELECT id FROM video_parts WHERE video_id = ? ORDER BY id`, videoID)
	case *force:
		ids, err = r.queryInt64Column(ctx, r.deps.DB.MainRead(),
			`SELECT id FROM video_parts ORDER BY id`)
	default:
		ids, err = r.queryInt64Column(ctx, r.deps.DB.MainRead(),
			`SELECT id FROM video_parts WHERE video_download_path IS NULL OR video_download_path = '' ORDER BY id`)
	}
	if err != nil {
		return err
	}
	for _, partID := range ids {
		if _, err := r.deps.enqueue(ctx, queue.EnqueueRequest{
			Queue: queue.QueueSlow, JobType: queue.JobScanVideoLocalFile,
			Payload: map[string]any{"video_part_id": partID, "download": *download},
		}); err != nil {
			return err
		}
	}
	fmt.Fprintf(out, "已派发本地视频文件扫描任务 %d 个（download=%v）\n", len(ids), *download)
	return nil
}

func (r *Registry) cmdSyncMobileVideos(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("app:sync-mobile-videos", flag.ContinueOnError)
	fs.SetOutput(out)
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	if err := rejectPositional(fs); err != nil {
		return err
	}
	rows, err := r.deps.DB.MainRead().QueryContext(ctx,
		`SELECT id, video_download_path FROM video_parts
		 WHERE video_download_path IS NOT NULL AND video_download_path != ''
		   AND (mobile_download_path IS NULL OR mobile_download_path = '')
		 ORDER BY id`)
	if err != nil {
		return err
	}
	type partRow struct {
		id  int64
		rel string
	}
	parts := make([]partRow, 0)
	for rows.Next() {
		var p partRow
		if err := rows.Scan(&p.id, &p.rel); err != nil {
			rows.Close()
			return err
		}
		parts = append(parts, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	now := r.deps.nowString()
	updated := 0
	for _, p := range parts {
		sourceAbs := media.AbsoluteFromRelative(r.deps.StoragePublic, p.rel)
		mobileAbs := media.MobilePathFromSource(sourceAbs)
		if !media.RegularFileExists(mobileAbs) {
			continue
		}
		relMobile := media.RelativeFromAbsolute(r.deps.StoragePublic, mobileAbs)
		if _, err := r.deps.DB.MainWrite().ExecContext(ctx,
			`UPDATE video_parts SET mobile_download_path = ?, updated_at = ? WHERE id = ?`, relMobile, now, p.id); err != nil {
			return err
		}
		updated++
	}
	fmt.Fprintf(out, "移动端副本回填完成：扫描 %d 个分 P，回填 %d 个 mobile_download_path\n", len(parts), updated)
	return nil
}

func (r *Registry) cmdScanCoverImage(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("app:scan-cover-image", flag.ContinueOnError)
	fs.SetOutput(out)
	target := fs.String("target", "", "扫描目标：favorite|subscription|video|upper（必填）")
	idStr := fs.String("id", "", "限定目标 ID")
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	if err := rejectPositional(fs); err != nil {
		return err
	}
	t := strings.ToLower(strings.TrimSpace(*target))
	switch t {
	case "favorite", "subscription", "video", "upper":
	case "":
		return errors.New("app:scan-cover-image 必须指定 --target=favorite|subscription|video|upper")
	default:
		return fmt.Errorf("非法的 --target 值: %q（可选 favorite|subscription|video|upper）", *target)
	}
	id, err := parseOptionalInt64(*idStr)
	if err != nil {
		return fmt.Errorf("--id 非法: %w", err)
	}
	if err := jobs.RunScanCoverImages(ctx, r.deps.jobsDeps(), t, id); err != nil {
		return err
	}
	fmt.Fprintf(out, "封面扫描完成并已派发下载任务（target=%s id=%d）\n", t, id)
	return nil
}

func (r *Registry) cmdFixFreezeStatus(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("app:fix-freeze-status", flag.ContinueOnError)
	fs.SetOutput(out)
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	if err := rejectPositional(fs); err != nil {
		return err
	}
	if err := jobs.RunFixFreezeStatus(ctx, r.deps.jobsDeps()); err != nil {
		return err
	}
	fmt.Fprintln(out, "冻结状态修复完成")
	return nil
}
