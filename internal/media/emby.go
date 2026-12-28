package media

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/p4ccu/bili-bak/internal/logger"
)

// EmbyCoverInfo 是视频封面（cover_info）；Path 为相对 storage/app/public 的路径（如 images/x.webp）。
type EmbyCoverInfo struct {
	Path string
}

// EmbyPart 是参与 Emby 目录树的分 P。
type EmbyPart struct {
	Page int
	Part string
	CID  int64
}

// EmbyVideo 是参与 Emby 目录树的视频（仅需已下载且未软删的视频）。
type EmbyVideo struct {
	ID                int64
	BVID              string // 用于硬链接失败日志携带视频身份
	Title             string
	DownloadedNum     int
	CoverInfo         *EmbyCoverInfo // 可为 nil（审计决策 13：安全跳过封面硬链）
	FavoriteNames     []string
	SubscriptionNames []string
	Parts             []EmbyPart
}

// EmbySummary 统计硬链接生成结果。
type EmbySummary struct {
	VideosProcessed int
	VideoLinks      int
	MobileLinks     int
	CoverLinks      int
	SkippedLinks    int
}

// EmbyBuilder 复刻 HumanReadableNameService：在 HUMAN_READABLE_DIR 下生成
// medias/{sanitizedFav}/{sanitizedTitle}/... 硬链接树。
// 仅使用 os.Link 硬链接：无软链接、无 NFO 文件。
type EmbyBuilder struct {
	HumanReadableDir string
	PublicRoot       string
	Logger           *logger.Logger
}

// NewEmbyBuilder 构造 Emby 硬链接生成器。
func NewEmbyBuilder(humanReadableDir, publicRoot string, log *logger.Logger) *EmbyBuilder {
	return &EmbyBuilder{HumanReadableDir: humanReadableDir, PublicRoot: publicRoot, Logger: log}
}

// PrepareDirectories 复刻 prepareDirectories：
// HUMAN_READABLE_DIR 不存在则报错；递归删除根目录下所有一级子目录（保留根目录本身与根下普通文件）。
func (b *EmbyBuilder) PrepareDirectories() error {
	root := strings.TrimSpace(b.HumanReadableDir)
	if root == "" {
		return errors.New("media: HumanReadableDir 未配置")
	}
	fi, err := os.Stat(root)
	if err != nil {
		return fmt.Errorf("media: Human readable directory not found, path:%s: %w", root, err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("media: human readable path is not a directory: %s", root)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return fmt.Errorf("media: 读取 Human readable directory 失败: %w", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if err := os.RemoveAll(filepath.Join(root, entry.Name())); err != nil {
			return fmt.Errorf("media: 清理 Emby 子目录失败 %s: %w", entry.Name(), err)
		}
	}
	return nil
}

// Build 复刻 processVideos/processVideo：
// 跳过 DownloadedNum == 0 的视频；对收藏夹 + 订阅名称去重后各生成一棵树；
// 单分 P → movies；多分 P（或 0 分 P）→ tvs。
func (b *EmbyBuilder) Build(ctx context.Context, videos []EmbyVideo) (EmbySummary, error) {
	var summary EmbySummary
	if strings.TrimSpace(b.HumanReadableDir) == "" {
		return summary, errors.New("media: HumanReadableDir 未配置")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	for _, video := range videos {
		if err := ctx.Err(); err != nil {
			return summary, err
		}
		if video.DownloadedNum == 0 {
			continue
		}
		summary.VideosProcessed++
		if len(video.Parts) == 0 {
			continue
		}
		sanitizedTitle := SanitizeFileName(video.Title)
		names := uniqueStrings(append(append([]string{}, video.FavoriteNames...), video.SubscriptionNames...))
		for _, name := range names {
			if err := ctx.Err(); err != nil {
				return summary, err
			}
			sanitizedFav := SanitizeFileName(name)
			if len(video.Parts) == 1 {
				b.processMovie(&summary, video, video.Parts[0], sanitizedFav, sanitizedTitle)
				continue
			}
			b.processTVSeries(ctx, &summary, video, sanitizedFav, sanitizedTitle)
		}
	}
	return summary, nil
}

func (b *EmbyBuilder) processMovie(summary *EmbySummary, video EmbyVideo, part EmbyPart, favName, title string) {
	sourcePath, ok := ResolveValidVideoPartFile(b.PublicRoot, video.ID, part.CID, int64(part.Page))
	if !ok {
		summary.SkippedLinks++
		return
	}
	targetDir := filepath.Join(b.HumanReadableDir, favName, title)
	attrs := []any{"video_id", video.ID, "bvid", video.BVID, "title", video.Title}
	b.createVideoLink(summary, sourcePath, targetDir, title+".mp4", attrs...)
	b.createCoverLink(summary, video.CoverInfo, targetDir, title+".jpg", attrs...)
}

func (b *EmbyBuilder) processTVSeries(ctx context.Context, summary *EmbySummary, video EmbyVideo, favName, title string) {
	targetDir := filepath.Join(b.HumanReadableDir, favName, title)
	attrs := []any{"video_id", video.ID, "bvid", video.BVID, "title", video.Title}
	successCount := 0
	for _, part := range video.Parts {
		if ctx.Err() != nil {
			return
		}
		sourcePath, ok := ResolveValidVideoPartFile(b.PublicRoot, video.ID, part.CID, int64(part.Page))
		if !ok {
			summary.SkippedLinks++
			continue
		}
		episodeName := EpisodeFileName(part.Part, part.Page)
		b.createVideoLink(summary, sourcePath, targetDir, episodeName+".mp4", attrs...)
		b.createCoverLink(summary, video.CoverInfo, targetDir, episodeName+".jpg", attrs...)
		successCount++
	}
	if successCount >= 1 {
		b.createCoverLink(summary, video.CoverInfo, targetDir, title+".jpg", attrs...)
	}
}

func uniqueStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func (b *EmbyBuilder) logError(msg string, args ...any) {
	if b != nil && b.Logger != nil {
		b.Logger.Error(msg, args...)
	}
}
