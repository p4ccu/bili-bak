package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/p4ccu/bili-bak/internal/media"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

func (r *Registry) cmdTranscodeAll(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("app:transcode-all", flag.ContinueOnError)
	fs.SetOutput(out)
	force := fs.Bool("force", false, "不限制 mobile_download_path 为空")
	hwaccel := fs.String("hwaccel", media.DefaultTranscodeAllHWAccel, "转码加速模式：auto|cpu|cuda|qsv（默认 cpu）")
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
	hw := strings.ToLower(strings.TrimSpace(*hwaccel))
	switch hw {
	case media.HWAccelAuto, media.HWAccelCPU, media.HWAccelCUDA, media.HWAccelQSV:
	default:
		return fmt.Errorf("非法的 --hwaccel 值: %q（可选 auto|cpu|cuda|qsv）", *hwaccel)
	}
	db := r.deps.DB
	statusArgs := []any{}
	statusWhere := `video_download_path IS NOT NULL AND video_download_path != ''`
	if videoID > 0 {
		statusWhere += ` AND video_id = ?`
		statusArgs = append(statusArgs, videoID)
	}
	if *status {
		var total, mobile int64
		_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM video_parts WHERE `+statusWhere, statusArgs...).Scan(&total)
		_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM video_parts WHERE `+statusWhere+` AND mobile_download_path IS NOT NULL AND mobile_download_path != ''`, statusArgs...).Scan(&mobile)
		fmt.Fprintf(out, "移动端转码统计：已下载分 P %d，已存在移动端副本 %d，待转码 %d\n", total, mobile, total-mobile)
		return nil
	}
	// app:transcode-all 严格保留默认 cpu（仅显式 --hwaccel=auto 才读取 transcode_config/探测）。
	enabled, ok, err := r.deps.Settings.GetString(ctx, storage.SettingTranscodeVideoEnabled)
	if err != nil {
		return err
	}
	if !ok || enabled != "on" {
		fmt.Fprintln(out, "transcode_video_enabled 未开启（非 on），跳过批量转码")
		return nil
	}
	configHwaccel := ""
	if hw == media.HWAccelAuto {
		if raw, exists, gerr := r.deps.Settings.Get(ctx, storage.SettingTranscodeConfig); gerr == nil && exists {
			if m, okMap := raw.(map[string]any); okMap {
				configHwaccel = media.ParseTranscodeConfig(m).Hwaccel
			}
		}
	}
	mode, err := media.ResolveTranscodeAllMode(hw, configHwaccel, r.deps.probe())
	if err != nil {
		return err
	}
	query := `SELECT id FROM video_parts WHERE video_download_path IS NOT NULL AND video_download_path != ''`
	qargs := []any{}
	if videoID > 0 {
		query += ` AND video_id = ?`
		qargs = append(qargs, videoID)
	}
	if !*force {
		query += ` AND (mobile_download_path IS NULL OR mobile_download_path = '')`
	}
	query += ` ORDER BY id`
	ids, err := r.queryInt64Column(ctx, db.MainRead(), query, qargs...)
	if err != nil {
		return err
	}
	for _, partID := range ids {
		if _, err := r.deps.enqueue(ctx, queue.EnqueueRequest{
			Queue: queue.QueueTranscode, JobType: queue.JobTranscodeVideo,
			Payload: map[string]any{"video_part_id": partID, "mode": mode},
		}); err != nil {
			return err
		}
	}
	fmt.Fprintf(out, "已派发移动端转码任务 %d 个（transcode 队列，mode=%s）\n", len(ids), mode)
	return nil
}

func (r *Registry) cmdOptimizeImages(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("app:optimize-images", flag.ContinueOnError)
	fs.SetOutput(out)
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	if err := rejectPositional(fs); err != nil {
		return err
	}
	commentDB, err := r.deps.DB.CommentReadDB()
	if err != nil {
		return err
	}
	commentIDs, err := r.queryInt64Column(ctx, commentDB, `SELECT id FROM comments ORDER BY id`)
	if err != nil {
		return err
	}
	const chunk = 1000
	enqueueChunked := func(ids []int64, typ string) error {
		for start := 0; start < len(ids); start += chunk {
			end := start + chunk
			if end > len(ids) {
				end = len(ids)
			}
			for _, id := range ids[start:end] {
				if _, err := r.deps.enqueue(ctx, queue.EnqueueRequest{
					Queue: queue.QueueSlow, JobType: queue.JobOptimizeImages,
					Payload: map[string]any{"type": typ, "model_id": id},
				}); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := enqueueChunked(commentIDs, "comment"); err != nil {
		return err
	}
	coverIDs, err := r.queryInt64Column(ctx, r.deps.DB.MainRead(),
		`SELECT id FROM covers WHERE filename NOT LIKE '%.webp' ORDER BY id`)
	if err != nil {
		return err
	}
	if err := enqueueChunked(coverIDs, "cover"); err != nil {
		return err
	}
	fmt.Fprintf(out, "已派发图片 WebP 优化任务：评论 %d 个、封面 %d 个（slow 队列）\n", len(commentIDs), len(coverIDs))
	return nil
}
