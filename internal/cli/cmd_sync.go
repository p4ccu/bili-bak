package cli

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/p4ccu/bili-bak/internal/queue"
)

const favPageSize = 40 // 收藏夹每页视频数（B 站接口 pageSize）

func (r *Registry) cmdSyncMedia(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("app:sync-media", flag.ContinueOnError)
	fs.SetOutput(out)
	favList := fs.Bool("fav-list", false, "同步收藏夹基础信息")
	favVideos := fs.Bool("fav-videos", false, "同步收藏夹视频（按 media_count/pageSize 分页）")
	fav := fs.String("fav", "", "指定收藏夹 ID（与 --fav-videos 联用）")
	favPage := fs.Int("fav-page", 0, "仅同步指定页（与 --fav-videos 联用）")
	subscriptions := fs.Bool("subscriptions", false, "同步订阅（全部或 --subscription 指定）")
	subscription := fs.String("subscription", "", "指定订阅 ID")
	pullAll := fs.Bool("pull-all", false, "订阅全量拉取")
	videoParts := fs.Bool("video-parts", false, "更新视频分 P 信息（派发 pull_video_info）")
	videoIDStr := fs.String("video-id", "", "限定视频 ID（与 --video-parts/--download 联用）")
	download := fs.Bool("download", false, "遍历分 P 检查本地文件并尝试入队下载")
	fixInvalid := fs.Bool("fix-invalid", false, "派发失效收藏视频修复")
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	if err := rejectPositional(fs); err != nil {
		return err
	}
	if !*favList && !*favVideos && !*subscriptions && !*videoParts && !*download && !*fixInvalid {
		return errors.New("app:sync-media 至少需要一个动作参数（--fav-list/--fav-videos/--subscriptions/--video-parts/--download/--fix-invalid）")
	}
	visited := visitedFlags(fs)
	videoID, err := parseOptionalInt64(*videoIDStr)
	if err != nil {
		return fmt.Errorf("--video-id 非法: %w", err)
	}
	if *favList {
		if _, err := r.deps.enqueue(ctx, queue.EnqueueRequest{Queue: queue.QueueDefault, JobType: queue.JobUpdateFavList}); err != nil {
			return err
		}
		fmt.Fprintln(out, "已派发收藏夹基础信息同步任务（update_fav_list）")
	}
	if *favVideos {
		if err := r.syncMediaFavVideos(ctx, *fav, *favPage, visited["fav-page"], out); err != nil {
			return err
		}
	}
	if *subscriptions {
		if err := r.syncMediaSubscriptions(ctx, *subscription, *pullAll, out); err != nil {
			return err
		}
	}
	if *videoParts {
		if err := r.syncMediaVideoParts(ctx, videoID, out); err != nil {
			return err
		}
	}
	if *download {
		if err := r.syncMediaDownload(ctx, videoID, out); err != nil {
			return err
		}
	}
	if *fixInvalid {
		if _, err := r.deps.enqueue(ctx, queue.EnqueueRequest{
			Queue: queue.QueueDefault, JobType: queue.JobFixInvalidFavVideos,
			Payload: map[string]any{},
		}); err != nil {
			return err
		}
		fmt.Fprintln(out, "已派发失效收藏视频修复任务（fix_invalid_fav_videos）")
	}
	return nil
}

func (r *Registry) favoriteTargets(ctx context.Context, favOpt string) ([]int64, error) {
	if id, err := parseOptionalInt64(favOpt); err != nil {
		return nil, fmt.Errorf("--fav 非法: %w", err)
	} else if id > 0 {
		return []int64{id}, nil
	}
	return r.queryInt64Column(ctx, r.deps.DB.MainRead(),
		`SELECT id FROM favorite_lists ORDER BY sort_order ASC, id DESC`)
}

func (r *Registry) subscriptionTargets(ctx context.Context, subOpt string) ([]int64, error) {
	if id, err := parseOptionalInt64(subOpt); err != nil {
		return nil, fmt.Errorf("--subscription 非法: %w", err)
	} else if id > 0 {
		return []int64{id}, nil
	}
	return r.queryInt64Column(ctx, r.deps.DB.MainRead(), `SELECT id FROM subscriptions ORDER BY id`)
}

func (r *Registry) queryInt64Column(ctx context.Context, db *sql.DB, query string, args ...any) ([]int64, error) {
	if db == nil {
		return nil, errors.New("cli: 数据库连接未初始化")
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
