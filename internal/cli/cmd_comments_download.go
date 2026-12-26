package cli

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

type commentDownloadOptions struct {
	VideoID             int64
	Force               bool
	Incremental         int
	IncrementalProvided bool
	AutoUpdate          bool
	Percent             int
	Limit               int64
	LimitProvided       bool
	MaxVideos           int
	Interval            int
	Sleep               int
}

func (r *Registry) cmdDownloadAllComments(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("app:download-all-comments", flag.ContinueOnError)
	fs.SetOutput(out)
	force := fs.Bool("force", false, "强制处理（不跳过已有评论视频）")
	incremental := fs.Int("incremental", 0, "增量条数（0 表示自适应）")
	limit := fs.Int64("limit", 0, "每个视频抓取上限")
	maxVideos := fs.Int("max-videos", 0, "最多处理视频数")
	sleep := fs.Int("sleep", 3, "任务入口休眠秒数（非轮询模式）")
	interval := fs.Int("interval", 0, "轮询错峰间隔秒数（0 自动）")
	autoUpdate := fs.Bool("auto-update", false, "按比例抽样最久未更新视频")
	percent := fs.Int("percent", 3, "auto-update 抽样百分比")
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
	visited := visitedFlags(fs)
	if r.deps.Settings != nil {
		if v, ok, gerr := r.deps.Settings.GetString(ctx, storage.SettingDownloadCommentsEnabled); gerr != nil {
			return gerr
		} else if ok && v != "on" {
			fmt.Fprintln(out, "download_comments_enabled 未开启（非 on），跳过评论下载")
			return nil
		}
	}
	if *status {
		return r.printCommentDownloadStatus(ctx, out)
	}
	cfg, cerr := r.deps.Settings.GetCommentDownloadConfig(ctx)
	if cerr != nil {
		cfg = storage.DefaultCommentDownloadConfig()
	}
	opts := commentDownloadOptions{
		VideoID:             videoID,
		Force:               *force,
		Incremental:         cfg.Incremental,
		AutoUpdate:          cfg.AutoUpdate,
		Percent:             cfg.Percent,
		Limit:               int64(cfg.Limit),
		MaxVideos:           cfg.MaxVideos,
		Interval:            cfg.Interval,
		Sleep:               3,
		IncrementalProvided: cfg.Incremental != 0,
	}
	if visited["incremental"] {
		opts.Incremental = *incremental
		opts.IncrementalProvided = true
	}
	if visited["auto-update"] {
		opts.AutoUpdate = *autoUpdate
	}
	if visited["percent"] {
		opts.Percent = *percent
	}
	if opts.Percent < 1 {
		opts.Percent = 1
	}
	if visited["limit"] {
		opts.Limit = *limit
		opts.LimitProvided = true
	}
	if visited["max-videos"] {
		opts.MaxVideos = *maxVideos
	}
	if visited["interval"] {
		opts.Interval = *interval
	}
	if visited["sleep"] {
		opts.Sleep = *sleep
	} else if cfg.Sleep > 0 {
		opts.Sleep = cfg.Sleep
	}
	if opts.Sleep < 0 {
		opts.Sleep = 0
	}
	isPolling := (opts.IncrementalProvided || opts.AutoUpdate) && opts.VideoID == 0 && !opts.Force
	if isPolling {
		return r.downloadCommentsPolling(ctx, opts, out)
	}
	return r.downloadCommentsDirect(ctx, opts, out)
}

func (r *Registry) printCommentDownloadStatus(ctx context.Context, out io.Writer) error {
	var total int64
	if err := r.deps.DB.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM videos WHERE deleted_at IS NULL AND invalid = 0`).Scan(&total); err != nil {
		return err
	}
	commentDB, err := r.deps.DB.CommentReadDB()
	if err != nil {
		return err
	}
	commentCounts, err := commentCountsByVideo(ctx, commentDB)
	if err != nil {
		return err
	}
	validIDs, err := r.queryInt64Column(ctx, r.deps.DB.MainRead(),
		`SELECT id FROM videos WHERE deleted_at IS NULL AND invalid = 0`)
	if err != nil {
		return err
	}
	covered := 0
	for _, id := range validIDs {
		if commentCounts[id] > 0 {
			covered++
		}
	}
	var commentTotal int64
	if err := commentDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM comments`).Scan(&commentTotal); err != nil {
		return err
	}
	ratio := 0.0
	if total > 0 {
		ratio = float64(covered) * 100 / float64(total)
	}
	fmt.Fprintf(out, "评论下载统计：有效视频 %d，已抓取评论视频 %d（覆盖 %.2f%%），评论总数 %d\n",
		total, covered, ratio, commentTotal)
	return nil
}

func commentCountsByVideo(ctx context.Context, commentDB *sql.DB) (map[int64]int64, error) {
	rows, err := commentDB.QueryContext(ctx, `SELECT video_id, COUNT(*) FROM comments GROUP BY video_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]int64)
	for rows.Next() {
		var videoID, count int64
		if err := rows.Scan(&videoID, &count); err != nil {
			return nil, err
		}
		out[videoID] = count
	}
	return out, rows.Err()
}

func (r *Registry) downloadCommentsPolling(ctx context.Context, opts commentDownloadOptions, out io.Writer) error {
	db := r.deps.DB
	var total int64
	if err := db.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM videos WHERE deleted_at IS NULL AND invalid = 0`).Scan(&total); err != nil {
		return err
	}
	maxVideos := opts.MaxVideos
	if maxVideos <= 0 {
		if opts.AutoUpdate {
			maxVideos = int(total * int64(opts.Percent) / 100)
			if maxVideos < 50 {
				maxVideos = 50
			}
		} else {
			maxVideos = 3000
		}
	}
	ids, err := r.queryInt64Column(ctx, db.MainRead(),
		`SELECT id FROM videos WHERE deleted_at IS NULL AND invalid = 0
		 ORDER BY comments_updated_at ASC, id ASC LIMIT ?`, maxVideos)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		fmt.Fprintln(out, "没有需要轮询评论的有效视频")
		return nil
	}
	commentDB, err := db.CommentReadDB()
	if err != nil {
		return err
	}
	localCounts, err := commentCountsByVideo(ctx, commentDB)
	if err != nil {
		return err
	}
	interval := opts.Interval
	if interval <= 0 {
		interval = 72000 / len(ids)
		if interval < 1 {
			interval = 1
		}
	}
	now := r.deps.Now()
	for i, id := range ids {
		var limitPtr *int64
		if opts.Incremental > 0 {
			lim := localCounts[id] + int64(opts.Incremental)
			limitPtr = &lim
		}
		if _, err := r.deps.enqueue(ctx, queue.EnqueueRequest{
			Queue: queue.QueueCommentsBatch, JobType: queue.JobDownloadComments,
			Payload: map[string]any{
				"video_id": id, "limit": limitPtr, "sleep": 0, "queue_name": queue.QueueCommentsBatch,
			},
			RunAt: now.Add(time.Duration(i*interval) * time.Second),
		}); err != nil {
			return err
		}
	}
	// 轮询投递成功后批量刷新 comments_updated_at（DownloadCommentsAction 本身不更新）。
	nowStr := r.deps.nowString()
	for start := 0; start < len(ids); start += 500 {
		end := start + 500
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		placeholders := make([]string, len(chunk))
		args := make([]any, 0, len(chunk)+1)
		args = append(args, nowStr)
		for i, id := range chunk {
			placeholders[i] = "?"
			args = append(args, id)
		}
		if _, err := db.MainWrite().ExecContext(ctx,
			`UPDATE videos SET comments_updated_at = ? WHERE id IN (`+strings.Join(placeholders, ",")+`)`, args...); err != nil {
			return err
		}
	}
	fmt.Fprintf(out, "评论轮询投递完成：%d 个视频（incremental=%d auto_update=%v percent=%d interval=%ds）\n",
		len(ids), opts.Incremental, opts.AutoUpdate, opts.Percent, interval)
	return nil
}

func (r *Registry) downloadCommentsDirect(ctx context.Context, opts commentDownloadOptions, out io.Writer) error {
	db := r.deps.DB
	commentDB, err := db.CommentReadDB()
	if err != nil {
		return err
	}
	localCounts, err := commentCountsByVideo(ctx, commentDB)
	if err != nil {
		return err
	}
	query := `SELECT id FROM videos WHERE deleted_at IS NULL AND invalid = 0`
	qargs := []any{}
	if opts.VideoID > 0 {
		query += ` AND id = ?`
		qargs = append(qargs, opts.VideoID)
	}
	query += ` ORDER BY id`
	ids, err := r.queryInt64Column(ctx, db.MainRead(), query, qargs...)
	if err != nil {
		return err
	}
	skipExisting := !opts.Force && opts.VideoID == 0 && !opts.AutoUpdate && !opts.IncrementalProvided
	filtered := make([]int64, 0, len(ids))
	for _, id := range ids {
		if skipExisting && localCounts[id] > 0 {
			continue
		}
		filtered = append(filtered, id)
	}
	if len(filtered) == 0 {
		fmt.Fprintln(out, "没有需要下载评论的视频")
		return nil
	}
	dispatched := 0
	for _, id := range filtered {
		var limitPtr *int64
		if opts.LimitProvided {
			lim := opts.Limit
			limitPtr = &lim
		} else if opts.IncrementalProvided && opts.Incremental > 0 {
			lim := localCounts[id] + int64(opts.Incremental)
			limitPtr = &lim
		}
		if _, err := r.deps.enqueue(ctx, queue.EnqueueRequest{
			Queue: queue.QueueCommentsBatch, JobType: queue.JobDownloadComments,
			Payload: map[string]any{
				"video_id": id, "limit": limitPtr, "sleep": opts.Sleep, "queue_name": queue.QueueCommentsBatch,
			},
		}); err != nil {
			return err
		}
		dispatched++
	}
	fmt.Fprintf(out, "已派发评论下载任务 %d 个（comments-batch 队列，sleep=%ds，force=%v）\n",
		dispatched, opts.Sleep, opts.Force)
	return nil
}
