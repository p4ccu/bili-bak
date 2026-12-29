package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/p4ccu/bili-bak/internal/jobs"
	"github.com/p4ccu/bili-bak/internal/media"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

func (r *Registry) cmdMakeHumanReadableNames(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("app:make-human-readable-names", flag.ContinueOnError)
	fs.SetOutput(out)
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	if err := rejectPositional(fs); err != nil {
		return err
	}
	if err := jobs.RunMakeHumanReadableNames(ctx, r.deps.jobsDeps()); err != nil {
		return err
	}
	fmt.Fprintf(out, "Emby 可读文件名硬链接目录重建完成：%s\n", r.deps.HumanReadableDir)
	return nil
}

func (r *Registry) cmdDanmakuMigrateToFiles(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("app:danmaku-migrate-to-files", flag.ContinueOnError)
	fs.SetOutput(out)
	cidStr := fs.String("cid", "", "仅迁移指定 cid")
	limit := fs.Int("limit", 0, "最多迁移 cid 数（0 表示不限）")
	dryRun := fs.Bool("dry-run", false, "仅统计，不写文件不删行")
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	if err := rejectPositional(fs); err != nil {
		return err
	}
	cid, err := parseOptionalInt64(*cidStr)
	if err != nil {
		return fmt.Errorf("--cid 非法: %w", err)
	}
	if *limit < 0 {
		return fmt.Errorf("--limit 不能为负数: %d", *limit)
	}
	if err := jobs.RunJobOnce(ctx, r.deps.jobsDeps(), queue.JobDanmakuMigrateToFiles, map[string]any{
		"cid": cid, "limit": *limit, "dry_run": *dryRun,
	}); err != nil {
		return err
	}
	if *dryRun {
		fmt.Fprintf(out, "弹幕迁移 dry-run 完成（cid=%d limit=%d）\n", cid, *limit)
		return nil
	}
	var remain int64
	_ = r.deps.DB.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM danmaku`).Scan(&remain)
	fmt.Fprintf(out, "弹幕迁移完成（cid=%d limit=%d），danmaku 遗留行剩余 %d\n", cid, *limit, remain)
	return nil
}

func (r *Registry) cmdCalculateSystemStats(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("app:calculate-system-stats", flag.ContinueOnError)
	fs.SetOutput(out)
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	if err := rejectPositional(fs); err != nil {
		return err
	}
	repo := storage.NewSystemRepo(r.deps.DB)
	counts, err := repo.Counts(ctx)
	if err != nil {
		return err
	}
	dbSize, _ := repo.LiveDatabaseSize(ctx)
	videosSize := dirSize(filepath.Join(r.deps.StoragePublic, media.VideosDirName))
	imagesSize := dirSize(filepath.Join(r.deps.StoragePublic, media.ImagesDirName))
	values := map[string]int64{
		"stat_favorite_lists": counts.FavoriteLists,
		"stat_videos":         counts.Videos,
		"stat_video_parts":    counts.VideoParts,
		"stat_danmaku":        counts.Danmaku,
		"stat_comments":       counts.Comments,
		"stat_emotes":         counts.Emotes,
		"stat_db_size":        dbSize,
		"stat_videos_size":    videosSize,
		"stat_images_size":    imagesSize,
	}
	// 计数 + DB 大小单事务批量写入（300s TTL，供在线内存缓存判断「刚刷新」）；
	// 媒体目录大小按 1h TTL 单写，与 RefreshMediaSizes 保持一致。
	countValues := map[string]int64{
		queue.CacheKeyStatFavoriteLists: values["stat_favorite_lists"],
		queue.CacheKeyStatVideos:        values["stat_videos"],
		queue.CacheKeyStatVideoParts:    values["stat_video_parts"],
		queue.CacheKeyStatDanmaku:       values["stat_danmaku"],
		queue.CacheKeyStatComments:      values["stat_comments"],
		queue.CacheKeyStatEmotes:        values["stat_emotes"],
		queue.CacheKeyStatDBSize:        values["stat_db_size"],
	}
	if err := repo.WriteCacheInt64BatchWithTTL(ctx, countValues, 300*time.Second); err != nil {
		return err
	}
	if err := repo.WriteCacheInt64WithTTL(ctx, queue.CacheKeyStatVideosSize, videosSize, time.Hour); err != nil {
		return err
	}
	if err := repo.WriteCacheInt64WithTTL(ctx, queue.CacheKeyStatImagesSize, imagesSize, time.Hour); err != nil {
		return err
	}
	// 通知进程内统计内存缓存：统计已重算并发布，下一次读取立即采用新值。
	queue.MarkSystemStatsPublished()
	fmt.Fprintf(out, "系统统计缓存已刷新：收藏夹 %d，视频 %d，分 P %d，弹幕 %d，评论 %d，表情 %d，DB %d B，视频目录 %d B，图片目录 %d B\n",
		values["stat_favorite_lists"], values["stat_videos"], values["stat_video_parts"],
		values["stat_danmaku"], values["stat_comments"], values["stat_emotes"],
		values["stat_db_size"], values["stat_videos_size"], values["stat_images_size"])
	return nil
}

func (r *Registry) cmdDatabaseMaintenance(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("app:database-maintenance", flag.ContinueOnError)
	fs.SetOutput(out)
	initFlag := fs.Bool("init", false, "初始化连接 PRAGMA（WAL/busy_timeout/synchronous/foreign_keys）")
	analyze := fs.Bool("analyze", false, "执行 PRAGMA optimize")
	vacuum := fs.Bool("vacuum", false, "执行 WAL checkpoint + VACUUM + ANALYZE")
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	if err := rejectPositional(fs); err != nil {
		return err
	}
	if !*initFlag && !*analyze && !*vacuum {
		return errors.New("app:database-maintenance 至少需要 --init / --analyze / --vacuum 之一")
	}
	if *initFlag {
		for _, pragma := range []string{
			`PRAGMA journal_mode=WAL`, `PRAGMA busy_timeout=5000`,
			`PRAGMA synchronous=NORMAL`, `PRAGMA foreign_keys=ON`,
		} {
			rows, err := r.deps.DB.MainWrite().QueryContext(ctx, pragma)
			if err != nil {
				return fmt.Errorf("执行 %s 失败: %w", pragma, err)
			}
			_ = rows.Close()
		}
		fmt.Fprintln(out, "SQLite 连接 PRAGMA 初始化完成（WAL / busy_timeout=5000 / synchronous=NORMAL / foreign_keys=ON）")
	}
	if *analyze {
		if err := jobs.RunAnalyzeDatabase(ctx, r.deps.jobsDeps()); err != nil {
			return err
		}
		fmt.Fprintln(out, "PRAGMA optimize 完成")
	}
	if *vacuum {
		if err := jobs.RunVacuumDatabase(ctx, r.deps.jobsDeps()); err != nil {
			return err
		}
		fmt.Fprintln(out, "WAL checkpoint + VACUUM + ANALYZE 完成（主库）")
	}
	return nil
}
