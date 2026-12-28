package api

import (
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/storage"
)

func TestDownloadQueueEndpoints(t *testing.T) {
	env := newSysTestEnv(t, nil)
	now := time.Now().In(storage.DefaultLocation()).Format("2006-01-02 15:04:05")
	var videoID int64
	if err := env.db.MainRead().QueryRow(`SELECT id FROM videos WHERE deleted_at IS NULL LIMIT 1`).Scan(&videoID); err != nil {
		t.Fatalf("查询样本视频失败: %v", err)
	}
	res, err := env.db.MainWrite().Exec(`INSERT INTO download_queue
		(type, video_id, video_part_id, status, priority, created_at, updated_at, unique_key, retry_count)
		VALUES ('video', ?, NULL, 'pending', 5, ?, ?, 'video:test-pending', 0)`, videoID, now, now)
	if err != nil {
		t.Fatalf("插入 pending 任务失败: %v", err)
	}
	pendingID, _ := res.LastInsertId()

	rec := env.request(http.MethodGet, "/api/download-queue", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET download-queue = %d %s", rec.Code, rec.Body)
	}
	body := rec.JSON(t)
	if total, _ := body["total"].(float64); total < 1 {
		t.Errorf("total = %v, want >=1", body["total"])
	}
	list, _ := body["list"].([]any)
	if len(list) == 0 {
		t.Fatalf("list 为空: %s", rec.Body)
	}
	item := list[0].(map[string]any)
	requiredKeys := []string{"id", "type", "video_id", "video_part_id", "status", "priority", "error_msg",
		"scheduled_at", "completed_at", "created_at", "video_title", "video_cover", "video_bvid", "video_type"}
	if len(item) != len(requiredKeys) {
		t.Errorf("队列项键数 = %d, want %d: %v", len(item), len(requiredKeys), item)
	}
	for _, k := range requiredKeys {
		if _, ok := item[k]; !ok {
			t.Errorf("队列项缺键 %s", k)
		}
	}
	if item["id"].(float64) == float64(pendingID) {
		cover, _ := item["video_cover"].(map[string]any)
		if cover == nil {
			t.Errorf("pending 任务 video_cover 为空: %v", item)
		} else {
			if s, _ := cover["image_url"].(string); !strings.HasPrefix(s, "/storage/images/") {
				t.Errorf("video_cover.image_url = %q", s)
			}
			pivot, _ := cover["pivot"].(map[string]any)
			if pivot == nil || pivot["coverable_type"] != "App\\Models\\Video" {
				t.Errorf("video_cover.pivot = %v", cover["pivot"])
			}
			if ts, _ := cover["created_at"].(string); !strings.HasSuffix(ts, "Z") {
				t.Errorf("video_cover.created_at = %q, want UTC ISO", ts)
			}
		}
		if item["video_title"] == nil || item["video_bvid"] == nil {
			t.Errorf("视频摘要缺失: %v", item)
		}
	}
	stat, _ := body["stat"].(map[string]any)
	if stat["pending"].(float64) < 1 || stat["failed"].(float64) < 2 {
		t.Errorf("stat = %v", stat)
	}

	rec = env.request(http.MethodGet, "/api/download-queue/stat", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET download-queue/stat = %d %s", rec.Code, rec.Body)
	}
	for _, k := range []string{"pending", "running", "done", "failed", "cancelled"} {
		if _, ok := rec.JSON(t)[k]; !ok {
			t.Errorf("stat 缺键 %s", k)
		}
	}

	rec = env.request(http.MethodPost, "/api/download-queue/"+strconv.FormatInt(pendingID, 10)+"/cancel", "", "")
	if rec.Code != http.StatusOK || rec.JSON(t)["success"] != true {
		t.Errorf("cancel pending = %d %s", rec.Code, rec.Body)
	}
	rec = env.request(http.MethodPost, "/api/download-queue/"+strconv.FormatInt(pendingID, 10)+"/cancel", "", "")
	if rec.Code != http.StatusOK || rec.JSON(t)["success"] != false {
		t.Errorf("重复 cancel = %d %s", rec.Code, rec.Body)
	}
	rec = env.request(http.MethodPost, "/api/download-queue/999999/cancel", "", "")
	if rec.Code != http.StatusOK || rec.JSON(t)["success"] != false {
		t.Errorf("不存在 cancel = %d %s", rec.Code, rec.Body)
	}

	var failedID sql.NullInt64
	if err := env.db.MainRead().QueryRow(`SELECT id FROM download_queue WHERE status = 'failed' LIMIT 1`).Scan(&failedID); err != nil || !failedID.Valid {
		t.Fatalf("样本缺少 failed 任务: %v", err)
	}
	rec = env.request(http.MethodPost, "/api/download-queue/"+strconv.FormatInt(failedID.Int64, 10)+"/retry", "", "")
	if rec.Code != http.StatusOK || rec.JSON(t)["success"] != true {
		t.Errorf("retry failed = %d %s", rec.Code, rec.Body)
	}
	rec = env.request(http.MethodPost, "/api/download-queue/"+strconv.FormatInt(failedID.Int64, 10)+"/retry", "", "")
	if rec.Code != http.StatusOK || rec.JSON(t)["success"] != false {
		t.Errorf("重复 retry = %d %s", rec.Code, rec.Body)
	}

	rec = env.request(http.MethodPost, "/api/download-queue/"+strconv.FormatInt(pendingID, 10)+"/priority", "application/json", `{}`)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(string(rec.Body), "priority") {
		t.Errorf("priority 缺字段 = %d %s", rec.Code, rec.Body)
	}
	rec = env.request(http.MethodPost, "/api/download-queue/"+strconv.FormatInt(pendingID, 10)+"/priority", "application/json", `{"priority":10000}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("priority 越界 = %d %s", rec.Code, rec.Body)
	}
	rec = env.request(http.MethodPost, "/api/download-queue/"+strconv.FormatInt(pendingID, 10)+"/priority", "application/json", `{"priority":"7"}`)
	if rec.Code != http.StatusOK || rec.JSON(t)["success"] != true {
		t.Errorf("priority 成功 = %d %s", rec.Code, rec.Body)
	}
	rec = env.request(http.MethodPost, "/api/download-queue/999999/priority", "application/json", `{"priority":1}`)
	if rec.Code != http.StatusOK || rec.JSON(t)["success"] != false {
		t.Errorf("priority 不存在 = %d %s", rec.Code, rec.Body)
	}
}

func TestDownloadQueueTasksEndpoint(t *testing.T) {
	env := newSysTestEnv(t, nil)
	now := time.Now().In(storage.DefaultLocation()).Format("2006-01-02 15:04:05")
	var videoID, partID int64
	if err := env.db.MainRead().QueryRow(`SELECT id FROM videos WHERE deleted_at IS NULL LIMIT 1`).Scan(&videoID); err != nil {
		t.Fatalf("查询样本视频失败: %v", err)
	}
	if err := env.db.MainRead().QueryRow(`SELECT id FROM video_parts WHERE video_id = ? LIMIT 1`, videoID).Scan(&partID); err != nil {
		partID = 21916
	}
	insertJob := func(jobType, status, payload, lastError string) {
		t.Helper()
		var errMsg any
		if lastError != "" {
			errMsg = lastError
		}
		if _, err := env.db.MainWrite().Exec(`INSERT INTO go_jobs
			(queue, job_type, payload, status, attempts, max_attempts, run_at, last_error, created_at, updated_at)
			VALUES ('default', ?, ?, ?, 1, 3, ?, ?, ?, ?)`,
			jobType, payload, status, now, errMsg, now, now); err != nil {
			t.Fatalf("insert job %s: %v", jobType, err)
		}
	}
	commentsPending := fmt.Sprintf(`{"video_id":%d}`, videoID)
	commentsRunning := fmt.Sprintf(`{"video_id":%d}`, videoID)
	insertJob("download_comments", "pending", commentsPending, "")
	insertJob("download_comments", "running", commentsRunning, "")
	insertJob("download_comments", "failed", commentsPending, "boom")
	insertJob("download_danmaku", "pending", fmt.Sprintf(`{"video_part_id":%d}`, partID), "")
	insertJob("download_cover_image", "running", fmt.Sprintf(`{"url":"http://example.com/v.jpg","type":"video","model_type":"video","model_id":%d}`, videoID), "")
	insertJob("download_cover_image", "pending", `{"url":"http://example.com/face.jpg","type":"avatar","model_type":"upper","model_id":12345}`, "")
	insertJob("transcode_video", "done", fmt.Sprintf(`{"video_part_id":%d}`, partID), "")

	rec := env.request(http.MethodGet, "/api/download-queue/tasks?category=comments", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("comments tasks = %d %s", rec.Code, rec.Body)
	}
	body := rec.JSON(t)
	if total, _ := body["total"].(float64); total != 2 {
		t.Errorf("comments active total = %v, want 2", body["total"])
	}
	stat, _ := body["stat"].(map[string]any)
	if stat == nil || stat["pending"].(float64) != 1 || stat["running"].(float64) != 1 || stat["failed"].(float64) != 1 {
		t.Errorf("stat = %v", body["stat"])
	}
	list, _ := body["list"].([]any)
	if len(list) != 2 {
		t.Fatalf("comments active list len = %d, want 2: %s", len(list), rec.Body)
	}
	item := list[0].(map[string]any)
	for _, key := range []string{"id", "job_type", "category", "status", "attempts", "max_attempts", "error_msg",
		"run_at", "created_at", "updated_at", "video_id", "video_part_id", "video_title", "video_bvid", "video_cover", "part_title", "target"} {
		if _, ok := item[key]; !ok {
			t.Errorf("tasks 项缺键 %s: %v", key, item)
		}
	}
	if item["video_title"] == nil || item["video_id"] == nil {
		t.Errorf("comments 任务未解析视频摘要: %v", item)
	}

	rec = env.request(http.MethodGet, "/api/download-queue/tasks?category=danmaku&status=all", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("danmaku tasks = %d %s", rec.Code, rec.Body)
	}
	danmakuList, _ := rec.JSON(t)["list"].([]any)
	if len(danmakuList) != 1 {
		t.Fatalf("danmaku list len = %d, want 1", len(danmakuList))
	}
	dItem := danmakuList[0].(map[string]any)
	if dItem["part_title"] == nil || dItem["video_id"] == nil {
		t.Errorf("danmaku 任务未解析分P/视频: %v", dItem)
	}

	rec = env.request(http.MethodGet, "/api/download-queue/tasks?category=cover&status=all", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("cover tasks = %d %s", rec.Code, rec.Body)
	}
	coverBody := rec.JSON(t)
	coverList, _ := coverBody["list"].([]any)
	if len(coverList) != 2 {
		t.Fatalf("cover list len = %d, want 2: %s", len(coverList), rec.Body)
	}
	foundTarget := false
	for _, raw := range coverList {
		ci := raw.(map[string]any)
		if s, _ := ci["target"].(string); strings.HasPrefix(s, "UP 头像 #12345") {
			foundTarget = true
		}
	}
	if !foundTarget {
		t.Errorf("cover 列表缺少 UP 头像 target: %s", rec.Body)
	}

	rec = env.request(http.MethodGet, "/api/download-queue/tasks?category=transcode&status=done", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("transcode tasks = %d %s", rec.Code, rec.Body)
	}
	if trList, _ := rec.JSON(t)["list"].([]any); len(trList) != 1 {
		t.Errorf("transcode done list = %d, want 1", len(trList))
	}

	rec = env.request(http.MethodGet, "/api/download-queue/tasks?category=bogus", "", "")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("invalid category = %d, want 400", rec.Code)
	}
}
