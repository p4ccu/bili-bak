package jobs

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// applyVideoViewField 以“非破坏式合并”写入 videos.view：
//   - 上游未提供统计（hasSource=false）时不动已有值；
//   - 已有播放量 > 0 而上游本次为 0（常见于订阅列表接口统计延迟/缺失）时保留已有值，
//     避免周期同步把真实播放量清零。
func applyVideoViewField(fields map[string]any, hasSource bool, view int64, exists bool, existingView int64) {
	if !hasSource {
		return
	}
	if exists && view == 0 && existingView > 0 {
		return
	}
	fields["view"] = view
}

func sameCoverURL(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if a == b {
		return true
	}
	if i := strings.Index(a, "://"); i >= 0 {
		a = a[i+3:]
	}
	if i := strings.Index(b, "://"); i >= 0 {
		b = b[i+3:]
	}
	return a == b
}

// enqueueVideoCoverIfNeeded 在视频缺少本地封面（coverables 无行）或封面 URL
// 已变化时派发 download_cover_image。仅依赖 videos.cover 中保存的原始 URL 时，
// 订阅同步先写入 cover、随后 pull_video_info 会因 oldCover == info.Pic 而跳过封面
// 下载，最终导致视频详情 cover_info 为 null、页面丢失封面。
func (d *Deps) enqueueVideoCoverIfNeeded(ctx context.Context, videoID int64, coverURL string) {
	coverURL = strings.TrimSpace(coverURL)
	if d == nil || d.DB == nil || videoID <= 0 || coverURL == "" {
		return
	}
	var existingURL sql.NullString
	err := d.DB.MainRead().QueryRowContext(ctx,
		`SELECT c.url FROM coverables cv JOIN covers c ON c.id = cv.cover_id
		 WHERE cv.coverable_type = ? AND cv.coverable_id = ? LIMIT 1`,
		storage.CoverableTypeVideo, videoID).Scan(&existingURL)
	if err == nil && sameCoverURL(existingURL.String, coverURL) {
		return
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return
	}
	_, _ = d.enqueue(ctx, queue.EnqueueRequest{
		Queue:     queue.QueueDefault,
		JobType:   queue.JobDownloadCoverImage,
		Payload:   downloadCoverPayload{URL: coverURL, Type: "video", ModelType: "video", ModelID: videoID},
		UniqueKey: "download_cover_image:video:" + strconv.FormatInt(videoID, 10),
	})
}
