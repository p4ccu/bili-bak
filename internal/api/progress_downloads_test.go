package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/media"
	"github.com/p4ccu/bili-bak/internal/storage"
)

func TestProgressDownloadsEndpoint(t *testing.T) {
	fx := newVideoAPIFixture(t, true, false)
	ctx := context.Background()
	var videoID int64
	if err := fx.db.MainRead().QueryRowContext(ctx, `SELECT id FROM videos WHERE deleted_at IS NULL LIMIT 1`).Scan(&videoID); err != nil {
		t.Fatalf("query video: %v", err)
	}
	now := storage.FormatJobTime(time.Now())
	const runningPartID = int64(8800123)
	if _, err := fx.db.MainWrite().ExecContext(ctx,
		`INSERT INTO download_queue (type, video_id, video_part_id, status, priority, created_at, updated_at, unique_key, retry_count)
		 VALUES ('video', ?, ?, 'pending', 0, ?, ?, 'progress:pending', 0)`, videoID, nil, now, now); err != nil {
		t.Fatalf("insert pending: %v", err)
	}
	if _, err := fx.db.MainWrite().ExecContext(ctx,
		`INSERT INTO download_queue (type, video_id, video_part_id, status, priority, created_at, updated_at, unique_key, retry_count)
		 VALUES ('video', ?, ?, 'running', 0, ?, ?, 'progress:running', 0)`, videoID, runningPartID, now, now); err != nil {
		t.Fatalf("insert running: %v", err)
	}
	tracker := media.DefaultDownloadProgress()
	tracker.Set(runningPartID, media.DownloadProgress{Percent: 42.34, Speed: 1234567})
	t.Cleanup(func() { tracker.Delete(runningPartID) })

	rec := doRequest(fx.handler, http.MethodGet, "/api/progress/downloads", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/progress/downloads = %d %s", rec.Code, rec.Body.String())
	}
	m := apiMap(t, apiDecode(t, rec.Body.Bytes()))
	if apiNum(t, m["running"]) != "1" || apiNum(t, m["pending"]) != "1" {
		t.Fatalf("running/pending = %v/%v, want 1/1", m["running"], m["pending"])
	}
	list := apiSlice(t, m["list"])
	if len(list) != 2 {
		t.Fatalf("list len=%d want 2: %v", len(list), list)
	}
	first := apiMap(t, list[0]) // running 优先
	if first["status"] != "running" || apiNum(t, first["progress"]) != "42.3" || apiNum(t, first["speed"]) != "1234567" {
		t.Fatalf("running item = %v", first)
	}
	if apiNum(t, first["video_id"]) != "1" && first["video_id"] == nil {
		t.Fatalf("video_id missing: %v", first)
	}
	second := apiMap(t, list[1])
	if second["status"] != "pending" || apiNum(t, second["progress"]) != "0" {
		t.Fatalf("pending item = %v", second)
	}

	// 清空活动任务后返回空数组而非 null
	if _, err := fx.db.MainWrite().ExecContext(ctx, `DELETE FROM download_queue WHERE unique_key LIKE 'progress:%'`); err != nil {
		t.Fatal(err)
	}
	rec = doRequest(fx.handler, http.MethodGet, "/api/progress/downloads", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"list":[]`) {
		t.Fatalf("空列表响应 = %d %s", rec.Code, rec.Body.String())
	}
}
