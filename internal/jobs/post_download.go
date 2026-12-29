package jobs

import (
	"context"
	"strconv"
	"time"

	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

const (
	// 所有视频下载完成 2 小时后重抓一次播放量/时长等统计。
	postDownloadStatsDelay = 2 * time.Hour
	// 订阅来源的视频下载完成 1 小时后额外抓取一次弹幕与评论。
	postDownloadSubscriptionMediaDelay = time.Hour
)

// schedulePostDownloadFollowUps 安排下载后的延迟刷新任务：
//   - 所有视频：2h 后 pull_video_info（刷新播放量/时长，保留已有非零播放量语义）；
//   - 订阅视频（存在于 subscription_videos）：1h 后额外重抓评论与分 P 弹幕。
//
// 使用队列原生 RunAt + unique_key 去重；不阻塞下载主链路。
func (d *Deps) schedulePostDownloadFollowUps(ctx context.Context, videoID, partID int64, now time.Time) {
	if d == nil || d.DB == nil || videoID <= 0 {
		return
	}
	if now.IsZero() {
		now = d.now()
	}
	videoKey := strconv.FormatInt(videoID, 10)
	_, _ = d.enqueue(ctx, queue.EnqueueRequest{
		Queue:     queue.QueueDefault,
		JobType:   queue.JobPullVideoInfo,
		Payload:   pullVideoInfoPayload{VideoID: videoID},
		RunAt:     now.Add(postDownloadStatsDelay),
		UniqueKey: "pull_video_info:post_download:" + videoKey,
	})

	var subCount int
	if err := d.DB.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM subscription_videos WHERE video_id = ?`, videoID).Scan(&subCount); err != nil || subCount == 0 {
		return
	}
	runAt := now.Add(postDownloadSubscriptionMediaDelay)
	if d.settingBoolOn(ctx, storage.SettingDownloadCommentsEnabled, true) {
		_, _ = d.enqueue(ctx, queue.EnqueueRequest{
			Queue:     queue.QueueComments,
			JobType:   queue.JobDownloadComments,
			Payload:   downloadCommentsPayload{VideoID: videoID, Limit: nil, Sleep: 0, QueueName: queue.QueueComments},
			RunAt:     runAt,
			UniqueKey: "download_comments:sub_after_download:" + videoKey,
		})
	}
	if !d.settingBoolOn(ctx, storage.SettingDanmakuDownloadEnabled, true) {
		return
	}
	partIDs := make([]int64, 0, 1)
	if partID > 0 {
		partIDs = append(partIDs, partID)
	} else {
		rows, err := d.DB.MainRead().QueryContext(ctx,
			`SELECT id FROM video_parts WHERE video_id = ? ORDER BY page, id`, videoID)
		if err == nil {
			for rows.Next() {
				var id int64
				if scanErr := rows.Scan(&id); scanErr == nil && id > 0 {
					partIDs = append(partIDs, id)
				}
			}
			if err := rows.Err(); err != nil {
				d.logWarn("jobs: 读取视频分P失败", "error", err)
			}
			_ = rows.Close()
		}
	}
	for _, pid := range partIDs {
		_, _ = d.enqueue(ctx, queue.EnqueueRequest{
			Queue:     queue.QueueSlow,
			JobType:   queue.JobDownloadDanmaku,
			Payload:   downloadDanmakuPayload{VideoPartID: pid},
			RunAt:     runAt,
			UniqueKey: "download_danmaku:sub_after_download:" + strconv.FormatInt(pid, 10),
		})
	}
}
