package jobs

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/bilibili"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// danmakuRefreshWindow 对齐旧版 VideoPartDanmakuDownload 监听器：
// 已下载且 7 天内不再重复派发弹幕任务。
const danmakuRefreshWindow = 7 * 24 * time.Hour

// upperAvatarCovered 判断 UP 主头像是否已有封面关联（避免每次收藏同步重复派发）。
func (d *Deps) upperAvatarCovered(ctx context.Context, mid int64) bool {
	if d == nil || d.DB == nil || mid <= 0 {
		return false
	}
	var n int
	if err := d.DB.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM coverables WHERE coverable_type = ? AND coverable_id = ?`,
		storage.CoverableTypeUpper, mid).Scan(&n); err != nil {
		return false
	}
	return n > 0
}

// enqueuePartFollowUps 复刻旧版「VideoPartUpdated 事件」触发的自动下载副作用：
// 旧版 PHP 在收藏同步 / PullVideoInfo 创建 video_parts 后 1 分钟内即完成分 P 下载与弹幕抓取；
// Go 侧此前只写 video_parts，从未派发下载/弹幕任务（go_jobs 中不存在 scan_video_local_file /
// download_danmaku 记录），导致新同步的视频永远不下。
//
//   - 本地无下载记录（video_download_path 为空）的分 P → scan_video_local_file{download:true}
//     （由该 Job 走过滤链并写 download_queue）；
//   - danmaku_download_enabled=on 且弹幕未下载 / 超过 7 天 → download_danmaku。
//
// 以 go_jobs.unique_key 去重（scan_video_local_file:<partID> / download_danmaku:<partID>），
// 重复调用不会堆积同一分 P 的待执行任务。
func (d *Deps) enqueuePartFollowUps(ctx context.Context, videoID int64, parts []bilibili.VideoPart, nowTime time.Time) {
	if d == nil || d.DB == nil || videoID <= 0 || len(parts) == 0 {
		return
	}
	rows, err := d.DB.MainRead().QueryContext(ctx,
		`SELECT id, cid, COALESCE(video_download_path, ''), COALESCE(danmaku_downloaded_at, '')
		 FROM video_parts WHERE video_id = ?`, videoID)
	if err != nil {
		return
	}
	type partState struct {
		id        int64
		download  string
		danmakuAt string
	}
	byCID := make(map[int64]partState, len(parts))
	for rows.Next() {
		var st partState
		var cid int64
		if scanErr := rows.Scan(&st.id, &cid, &st.download, &st.danmakuAt); scanErr != nil {
			continue
		}
		byCID[cid] = st
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		d.logWarn("jobs: 读取视频分P状态失败", "error", err)
		return
	}
	_ = rows.Close()

	now := nowTime
	if now.IsZero() {
		now = d.now()
	}
	danmakuEnabled := d.settingBoolOn(ctx, storage.SettingDanmakuDownloadEnabled, true)
	seen := make(map[int64]struct{}, len(parts))
	for _, part := range parts {
		st, ok := byCID[part.Cid]
		if !ok {
			continue
		}
		if _, dup := seen[st.id]; dup {
			continue
		}
		seen[st.id] = struct{}{}
		partKey := strconv.FormatInt(st.id, 10)
		if strings.TrimSpace(st.download) == "" {
			_, _ = d.enqueue(ctx, queue.EnqueueRequest{
				Queue:     queue.QueueSlow,
				JobType:   queue.JobScanVideoLocalFile,
				Payload:   scanVideoLocalFilePayload{VideoPartID: st.id, Download: true},
				UniqueKey: "scan_video_local_file:" + partKey,
			})
		}
		if danmakuEnabled && danmakuNeedsRefresh(st.danmakuAt, now) {
			_, _ = d.enqueue(ctx, queue.EnqueueRequest{
				Queue:     queue.QueueSlow,
				JobType:   queue.JobDownloadDanmaku,
				Payload:   downloadDanmakuPayload{VideoPartID: st.id},
				UniqueKey: "download_danmaku:" + partKey,
			})
		}
	}
}

// enqueuePartFollowUpsByVideo 从 DB 读取该视频现有分 P 后派发下载检查/弹幕任务。
// 用于存量补偿（旧版本只创建了 video_parts 但未派发后续任务，或同步时已有分 P 但无下载记录），
// 返回是否实际存在分 P 且已调用派发。
func (d *Deps) enqueuePartFollowUpsByVideo(ctx context.Context, videoID int64, nowTime time.Time) bool {
	if d == nil || d.DB == nil || videoID <= 0 {
		return false
	}
	rows, err := d.DB.MainRead().QueryContext(ctx,
		`SELECT cid FROM video_parts WHERE video_id = ? ORDER BY page, id`, videoID)
	if err != nil {
		return false
	}
	defer rows.Close()
	parts := make([]bilibili.VideoPart, 0, 4)
	for rows.Next() {
		var cid int64
		if err := rows.Scan(&cid); err != nil {
			continue
		}
		if cid > 0 {
			parts = append(parts, bilibili.VideoPart{Cid: cid})
		}
	}
	if err := rows.Err(); err != nil {
		return false
	}
	if len(parts) == 0 {
		return false
	}
	d.enqueuePartFollowUps(ctx, videoID, parts, nowTime)
	return true
}

// danmakuNeedsRefresh：未下载、时间无法解析或早于 7 天窗口 → 需要派发弹幕下载。
func danmakuNeedsRefresh(downloadedAt string, now time.Time) bool {
	s := strings.TrimSpace(downloadedAt)
	if s == "" {
		return true
	}
	t, err := time.ParseInLocation("2006-01-02 15:04:05", s, storage.DefaultLocation())
	if err != nil {
		return true
	}
	return !t.After(now.Add(-danmakuRefreshWindow))
}
