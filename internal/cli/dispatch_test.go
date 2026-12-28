package cli_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestSyncMediaDispatch(t *testing.T) {
	env := newCLIEnv(t)
	var validVideoID int64
	if err := env.db.MainRead().QueryRow(
		`SELECT id FROM videos WHERE deleted_at IS NULL AND invalid = 0 ORDER BY id LIMIT 1`).Scan(&validVideoID); err != nil {
		t.Fatalf("选取有效视频失败: %v", err)
	}

	env.mustRun("app:sync-media", "--fav-list")
	if got := env.count(`SELECT COUNT(*) FROM go_jobs WHERE job_type = 'update_fav_list'`); got != 1 {
		t.Errorf("update_fav_list 任务数 = %d, want 1", got)
	}
	env.clearJobs()

	env.mustRun("app:sync-media", "--fav-videos", "--fav=124416686", "--fav-page=1")
	if got := env.count(`SELECT COUNT(*) FROM go_jobs WHERE job_type = 'update_fav_videos'`); got != 1 {
		t.Errorf("update_fav_videos 任务数 = %d, want 1", got)
	}
	payload := env.lastJobPayload("update_fav_videos")
	if payload["fav"] != float64(124416686) || payload["page"] != float64(1) {
		t.Errorf("update_fav_videos payload = %v", payload)
	}
	env.clearJobs()

	env.mustRun("app:sync-media", "--subscriptions", "--subscription=1", "--pull-all")
	if got := env.count(`SELECT COUNT(*) FROM go_jobs WHERE job_type = 'update_subscription'`); got != 1 {
		t.Errorf("update_subscription 任务数 = %d, want 1", got)
	}
	payload = env.lastJobPayload("update_subscription")
	if payload["subscription_id"] != float64(1) || payload["pull_all"] != true {
		t.Errorf("update_subscription payload = %v", payload)
	}
	env.clearJobs()

	env.mustRun("app:sync-media", "--fix-invalid", "--fav=124416686", "--fav-page=1")
	if got := env.count(`SELECT COUNT(*) FROM go_jobs WHERE job_type = 'fix_invalid_fav_videos'`); got != 1 {
		t.Errorf("fix_invalid_fav_videos 任务数 = %d, want 1", got)
	}
	payload = env.lastJobPayload("fix_invalid_fav_videos")
	if payload["fav"] != float64(124416686) || payload["page"] != float64(1) {
		t.Errorf("fix_invalid_fav_videos payload = %v", payload)
	}
	env.clearJobs()

	// 未传 --fav-page 时按收藏夹 media_count/40 逐页错峰派发（不再单 Job 拉全部页）
	env.mustRun("app:sync-media", "--fix-invalid")
	if got := env.count(`SELECT COUNT(*) FROM go_jobs WHERE job_type = 'fix_invalid_fav_videos'`); got <= 1 {
		t.Errorf("fix_invalid_fav_videos 全量分页任务数 = %d, want > 1", got)
	}
	env.clearJobs()

	env.mustRun("app:sync-media", "--video-parts", fmt.Sprintf("--video-id=%d", validVideoID))
	if got := env.count(`SELECT COUNT(*) FROM go_jobs WHERE job_type = 'pull_video_info'`); got != 1 {
		t.Errorf("pull_video_info 任务数 = %d, want 1", got)
	}
	env.clearJobs()

	out := env.mustRun("app:sync-media", "--download", fmt.Sprintf("--video-id=%d", validVideoID))
	if !strings.Contains(out, "已检查分 P 本地文件") {
		t.Errorf("sync-media --download 输出 = %q", out)
	}
}

func TestDownloadCommandsDispatch(t *testing.T) {
	env := newCLIEnv(t)
	var onePartVideo int64
	if err := env.db.MainRead().QueryRow(
		`SELECT vp.video_id FROM video_parts vp JOIN videos v ON v.id = vp.video_id
		 WHERE v.deleted_at IS NULL AND v.invalid = 0
		 GROUP BY vp.video_id HAVING COUNT(*) = 1 LIMIT 1`).Scan(&onePartVideo); err != nil {
		t.Fatalf("选取单分 P 视频失败: %v", err)
	}

	// download-all-comments --status
	out := env.mustRun("app:download-all-comments", "--status")
	if !strings.Contains(out, "评论下载统计") {
		t.Errorf("download-all-comments --status 输出 = %q", out)
	}

	// download-all-comments 轮询模式（统一默认 incremental=20）：3 个视频、limit=local+20、sleep=0
	env.clearJobs()
	env.mustRun("app:download-all-comments", "--max-videos=3", "--incremental=20")
	if got := env.count(`SELECT COUNT(*) FROM go_jobs WHERE job_type = 'download_comments' AND queue = 'comments-batch'`); got != 3 {
		t.Fatalf("评论轮询任务数 = %d, want 3", got)
	}
	rows, err := env.db.MainRead().Query(`SELECT payload FROM go_jobs WHERE job_type = 'download_comments'`)
	if err != nil {
		t.Fatal(err)
	}
	videoIDs := make([]int64, 0, 3)
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var p map[string]any
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			t.Fatal(err)
		}
		if lim, ok := p["limit"].(float64); !ok || lim <= 0 {
			t.Errorf("轮询任务 limit = %v, want >0（local+20）", p["limit"])
		}
		if p["sleep"] != float64(0) {
			t.Errorf("轮询任务 sleep = %v, want 0", p["sleep"])
		}
		videoIDs = append(videoIDs, int64(p["video_id"].(float64)))
	}
	rows.Close()
	for _, id := range videoIDs {
		var updated sql.NullString
		if err := env.db.MainRead().QueryRow(`SELECT comments_updated_at FROM videos WHERE id = ?`, id).Scan(&updated); err != nil {
			t.Fatal(err)
		}
		if !updated.Valid || strings.TrimSpace(updated.String) == "" {
			t.Errorf("轮询投递后 video %d comments_updated_at 未刷新", id)
		}
	}
	env.clearJobs()

	// 非轮询单视频 + 显式 limit
	env.mustRun("app:download-all-comments", "--limit=5", fmt.Sprintf("%d", onePartVideo))
	if got := env.count(`SELECT COUNT(*) FROM go_jobs WHERE job_type = 'download_comments'`); got != 1 {
		t.Fatalf("单视频评论任务数 = %d, want 1", got)
	}
	payload := env.lastJobPayload("download_comments")
	if payload["limit"] != float64(5) || payload["sleep"] != float64(3) {
		t.Errorf("单视频评论 payload = %v", payload)
	}
	env.clearJobs()

	// danmaku-download
	out = env.mustRun("app:danmaku-download", "--status")
	if !strings.Contains(out, "弹幕下载统计") {
		t.Errorf("danmaku-download --status 输出 = %q", out)
	}
	env.mustRun("app:danmaku-download", fmt.Sprintf("%d", onePartVideo))
	if got := env.count(`SELECT COUNT(*) FROM go_jobs WHERE job_type = 'download_danmaku' AND queue = 'slow'`); got < 1 {
		t.Errorf("danmaku-download 任务数 = %d, want >=1", got)
	}
	env.clearJobs()

	// download-tags --max-videos=2 --force
	env.mustRun("app:download-tags", "--max-videos=2", "--force")
	if got := env.count(`SELECT COUNT(*) FROM go_jobs WHERE job_type = 'download_video_tags' AND queue = 'default'`); got != 2 {
		t.Errorf("download-tags 任务数 = %d, want 2", got)
	}
	env.clearJobs()

	// update-video-stats --auto-update --percent=1 --sleep=0 → ceil(200*1%)=2
	env.mustRun("app:update-video-stats", "--auto-update", "--percent=1", "--sleep=0")
	if got := env.count(`SELECT COUNT(*) FROM go_jobs WHERE job_type = 'pull_video_info'`); got != 2 {
		t.Errorf("update-video-stats 任务数 = %d, want 2", got)
	}
	env.clearJobs()

	// scan-video-file 指定 video_id
	env.mustRun("app:scan-video-file", fmt.Sprintf("--video-id=%d", onePartVideo), "--download")
	if got := env.count(`SELECT COUNT(*) FROM go_jobs WHERE job_type = 'scan_video_local_file' AND queue = 'slow'`); got < 1 {
		t.Errorf("scan-video-file 任务数 = %d, want >=1", got)
	}
	env.clearJobs()

	// scan-cover 合法目标
	if _, err := env.run("app:scan-cover-image", "--target=favorite", "--id=124416686"); err != nil {
		t.Errorf("scan-cover-image 合法目标失败: %v", err)
	}
}
