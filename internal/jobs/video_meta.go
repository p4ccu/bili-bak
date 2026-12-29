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

// enqueueModelCoverIfNeeded 在模型缺少本地封面（coverables 无行）或远端封面 URL 与已绑定
// 本地封面的 covers.url 不同时派发 download_cover_image（unique_key 按模型去重）。
// 必要性：读取侧（LocalImagePrioritizer 语义）在存在 coverables 时始终返回本地封面，
// 若远端封面变化（如收藏夹新增视频后 B 站更换封面、UP 更换头像）不重新下载并更新绑定，
// 首页/详情页就会一直显示旧封面。
func (d *Deps) enqueueModelCoverIfNeeded(ctx context.Context, coverType, modelType, coverableType string, modelID int64, coverURL string) {
	coverURL = strings.TrimSpace(coverURL)
	if d == nil || d.DB == nil || modelID <= 0 || coverURL == "" {
		return
	}
	var existingURL sql.NullString
	err := d.DB.MainRead().QueryRowContext(ctx,
		`SELECT c.url FROM coverables cv JOIN covers c ON c.id = cv.cover_id
		 WHERE cv.coverable_type = ? AND cv.coverable_id = ? LIMIT 1`,
		coverableType, modelID).Scan(&existingURL)
	if err == nil && sameCoverURL(existingURL.String, coverURL) {
		return
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return
	}
	_, _ = d.enqueue(ctx, queue.EnqueueRequest{
		Queue:     queue.QueueDefault,
		JobType:   queue.JobDownloadCoverImage,
		Payload:   downloadCoverPayload{URL: coverURL, Type: coverType, ModelType: modelType, ModelID: modelID},
		UniqueKey: "download_cover_image:" + modelType + ":" + strconv.FormatInt(modelID, 10),
	})
}

// enqueueVideoCoverIfNeeded 是视频封面的专用入口（语义见 enqueueModelCoverIfNeeded）：
// 仅依赖 videos.cover 中保存的原始 URL 时，订阅同步先写入 cover、随后 pull_video_info 会因
// oldCover == info.Pic 而跳过封面下载，最终导致视频详情 cover_info 为 null、页面丢失封面。
func (d *Deps) enqueueVideoCoverIfNeeded(ctx context.Context, videoID int64, coverURL string) {
	d.enqueueModelCoverIfNeeded(ctx, "video", "video", storage.CoverableTypeVideo, videoID, coverURL)
}
