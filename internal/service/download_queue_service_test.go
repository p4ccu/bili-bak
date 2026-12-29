package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

type dqServiceFixture struct {
	svc *DownloadQueueService
	db  *storage.DBManager
	now *time.Time
}

func newDQServiceFixture(t *testing.T, basePath string) *dqServiceFixture {
	t.Helper()
	env := prepareServiceSample(t, false)
	db, err := storage.NewDBManager(storage.DBConfig{
		MainPath: env.mainPath, CommentsPath: env.commentsPath, MarkerPath: env.markerPath,
	})
	if err != nil {
		t.Fatalf("NewDBManager: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.EnsureOperationalTables(context.Background()); err != nil {
		t.Fatalf("EnsureOperationalTables: %v", err)
	}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, storage.DefaultLocation())
	svc := NewDownloadQueueService(DownloadQueueServiceDeps{
		DB: db, BasePath: basePath, Now: func() time.Time { return now },
	})
	return &dqServiceFixture{svc: svc, db: db, now: &now}
}

func dqSvcSeedVideoAndCover(t *testing.T, db *storage.DBManager, id int64, title, bvid string) {
	t.Helper()
	ctx := context.Background()
	if _, err := db.MainWrite().ExecContext(ctx,
		`INSERT INTO videos (id, link, title, intro, cover, bvid, pubtime, attr, invalid, frozen, cache_image, page,
			created_at, updated_at, video_downloaded_num, duration, type, audio_downloaded_num, view)
		 VALUES (?, 'link', ?, '', 'raw-cover', ?, '2024-01-01 00:00:00', 0, 0, 0, '', 1,
			'2024-01-01 00:00:00', '2024-01-01 00:00:00', 0, 60, 2, 0, 0)`, id, title, bvid); err != nil {
		t.Fatalf("insert video: %v", err)
	}
	if _, err := db.MainWrite().ExecContext(ctx,
		`INSERT INTO covers (id, type, url, filename, path, mime_type, size, width, height, created_at)
		 VALUES (?, 'video', 'http://example.com/cover.webp', 'cover.webp', 'images/cover.webp', 'image/webp', 1234, 1280, 720, '2026-01-02 03:00:00')`, id+100); err != nil {
		t.Fatalf("insert cover: %v", err)
	}
	if _, err := db.MainWrite().ExecContext(ctx,
		`INSERT INTO coverables (cover_id, coverable_type, coverable_id, created_at, updated_at)
		 VALUES (?, ?, ?, '2026-01-02 03:00:00', '2026-01-02 03:00:00')`, id+100, storage.CoverableTypeVideo, id); err != nil {
		t.Fatalf("insert coverable: %v", err)
	}
}

func dqSvcInsertRow(t *testing.T, db *storage.DBManager, id, videoID, partID int64, status string, priority int64, errMsg any, scheduled, completed any) {
	t.Helper()
	_, err := db.MainWrite().ExecContext(context.Background(),
		`INSERT INTO download_queue (id, type, video_id, video_part_id, status, priority, error_msg,
			scheduled_at, completed_at, created_at, updated_at, unique_key, retry_count)
		 VALUES (?, 'video', ?, ?, ?, ?, ?, ?, ?, '2026-01-02 03:00:00', '2026-01-02 03:00:00', ?, 0)`,
		id, videoID, sql.NullInt64{Int64: partID, Valid: partID > 0}, status, priority, errMsg, scheduled, completed,
		"video:"+strconv.FormatInt(partID, 10))
	if err != nil {
		t.Fatalf("insert download_queue: %v", err)
	}
}

func TestDownloadQueueServiceListMappingCoverAndPagination(t *testing.T) {
	fx := newDQServiceFixture(t, "/mybili")
	ctx := context.Background()
	if _, err := fx.db.MainWrite().ExecContext(ctx, `DELETE FROM download_queue`); err != nil {
		t.Fatal(err)
	}
	dqSvcSeedVideoAndCover(t, fx.db, 970001, "队列测试视频", "BV1DQ970001")
	dqSvcInsertRow(t, fx.db, 1, 970001, 11, "pending", 5, nil, nil, nil)
	dqSvcInsertRow(t, fx.db, 2, 970001, 12, "done", 3, nil, "2026-01-02 02:00:00", "2026-01-02 02:05:00")
	dqSvcInsertRow(t, fx.db, 3, 999999, 13, "failed", 2, "下载失败原因", nil, "2026-01-02 01:00:00")
	dqSvcInsertRow(t, fx.db, 4, 970001, 0, "cancelled", 1, nil, nil, nil)

	resp, err := fx.svc.List(ctx, nil, 0, 2)
	if err != nil {
		t.Fatalf("List(page=0): %v", err)
	}
	if resp.Total != 4 || len(resp.List) != 2 {
		t.Fatalf("List total=%d len=%d, want 4/2", resp.Total, len(resp.List))
	}
	if resp.Stat != (storage.DownloadQueueStat{Pending: 1, Running: 0, Done: 1, Failed: 1, Cancelled: 1}) {
		t.Fatalf("Stat=%+v", resp.Stat)
	}
	first := resp.List[0]
	if first.ID != 1 || first.Status != "pending" || first.Priority != 5 || first.VideoPartID == nil || *first.VideoPartID != 11 {
		t.Fatalf("first item = %+v", first)
	}
	if first.ScheduledAt != nil || first.CompletedAt != nil || first.ErrorMsg != nil {
		t.Fatalf("first item nil fields wrong: %+v", first)
	}
	if first.VideoTitle == nil || *first.VideoTitle != "队列测试视频" || first.VideoBvid == nil || *first.VideoBvid != "BV1DQ970001" || first.VideoType == nil || *first.VideoType != 2 {
		t.Fatalf("first item video fields = %+v", first)
	}
	if first.VideoCover == nil || first.VideoCover.ImageURL == nil || *first.VideoCover.ImageURL != "/mybili/storage/images/cover.webp" ||
		first.VideoCover.Pivot.CoverableID != 970001 || first.VideoCover.Pivot.CoverID != 970101 {
		t.Fatalf("first item cover = %+v", first.VideoCover)
	}
	if first.VideoCover.CreatedAt.Time.IsZero() || first.VideoCover.Pivot.CreatedAt.Time.IsZero() {
		t.Fatalf("cover timestamps not scanned: %+v", first.VideoCover)
	}

	second := resp.List[1]
	if second.ID != 2 || second.CompletedAt == nil || *second.CompletedAt == "" {
		t.Fatalf("second item = %+v", second)
	}
	raw, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	if len(obj) != 14 {
		t.Fatalf("DownloadQueueItem JSON keys=%d want 14: %s", len(obj), raw)
	}
	for _, key := range []string{"id", "type", "video_id", "video_part_id", "status", "priority", "error_msg",
		"scheduled_at", "completed_at", "created_at", "video_title", "video_cover", "video_bvid", "video_type"} {
		if _, ok := obj[key]; !ok {
			t.Errorf("JSON 缺少键 %s: %s", key, raw)
		}
	}

	resp, err = fx.svc.List(ctx, nil, 2, 2)
	if err != nil {
		t.Fatalf("List(page=2): %v", err)
	}
	if resp.Total != 4 || len(resp.List) != 2 || resp.List[0].ID != 3 || resp.List[1].ID != 4 {
		t.Fatalf("page2 total=%d list=%+v", resp.Total, resp.List)
	}
	orphan := resp.List[0]
	if orphan.VideoTitle != nil || orphan.VideoBvid != nil || orphan.VideoType != nil || orphan.VideoCover != nil {
		t.Fatalf("孤儿视频行应保留 null 视频字段: %+v", orphan)
	}
	if orphan.ErrorMsg == nil || *orphan.ErrorMsg != "下载失败原因" || orphan.VideoPartID == nil || *orphan.VideoPartID != 13 {
		t.Fatalf("failed item = %+v", orphan)
	}

	resp, err = fx.svc.List(ctx, []string{"done", "failed"}, 2, 10)
	if err != nil || resp.Total != 2 || len(resp.List) != 0 {
		t.Fatalf("filtered empty page total=%d len=%d err=%v", resp.Total, len(resp.List), err)
	}
	stat, err := fx.svc.Stat(ctx)
	if err != nil || stat.Done != 1 || stat.Failed != 1 {
		t.Fatalf("Stat=%+v err=%v", stat, err)
	}
}

func TestDownloadQueueCoordinatorStateMachineDedupeAndRetry(t *testing.T) {
	fx := newDQServiceFixture(t, "")
	ctx := context.Background()
	if _, err := fx.db.MainWrite().ExecContext(ctx, `DELETE FROM download_queue`); err != nil {
		t.Fatal(err)
	}
	coord := queue.NewDownloadQueueCoordinator(fx.db)
	coord.SetClock(func() time.Time { return *fx.now })

	videoID, created, err := coord.Enqueue(ctx, queue.DownloadQueueRequest{
		Type: queue.DownloadQueueTypeVideo, VideoID: 970001, VideoPartID: 201, Priority: 2,
	})
	if err != nil || !created || videoID <= 0 {
		t.Fatalf("Enqueue video = (%d,%v,%v)", videoID, created, err)
	}
	dupID, created, err := coord.Enqueue(ctx, queue.DownloadQueueRequest{
		Type: queue.DownloadQueueTypeVideo, VideoID: 970001, VideoPartID: 201, Priority: 9,
	})
	if err != nil || created || dupID != videoID {
		t.Fatalf("重复 Enqueue = (%d,%v,%v), want (%d,false,nil)", dupID, created, err, videoID)
	}
	audioID, created, err := coord.Enqueue(ctx, queue.DownloadQueueRequest{
		Type: queue.DownloadQueueTypeAudio, VideoID: 970001, Priority: 1,
	})
	if err != nil || !created || audioID <= 0 {
		t.Fatalf("Enqueue audio = (%d,%v,%v)", audioID, created, err)
	}
	if dup, created, _ := coord.Enqueue(ctx, queue.DownloadQueueRequest{Type: queue.DownloadQueueTypeAudio, VideoID: 970001}); created || dup != audioID {
		t.Fatalf("重复 audio Enqueue = (%d,%v), want (%d,false)", dup, created, audioID)
	}
	for _, bad := range []queue.DownloadQueueRequest{
		{Type: "bogus", VideoID: 1},
		{Type: queue.DownloadQueueTypeVideo, VideoID: 0, VideoPartID: 1},
		{Type: queue.DownloadQueueTypeVideo, VideoID: 1},
	} {
		if _, _, err := coord.Enqueue(ctx, bad); err == nil {
			t.Errorf("非法 Enqueue(%+v) 应报错", bad)
		}
	}

	if ok, err := coord.MarkRunning(ctx, videoID); err != nil || !ok {
		t.Fatalf("MarkRunning = (%v,%v)", ok, err)
	}
	if ok, err := coord.MarkPending(ctx, videoID); err != nil || !ok {
		t.Fatalf("MarkPending = (%v,%v)", ok, err)
	}
	if ok, err := coord.MarkPending(ctx, videoID); err != nil || ok {
		t.Fatalf("MarkPending 非 running 应为 false: (%v,%v)", ok, err)
	}
	if ok, _ := coord.MarkRunning(ctx, videoID); !ok {
		t.Fatal("重新 MarkRunning 失败")
	}
	if ok, err := coord.MarkDone(ctx, videoID); err != nil || !ok {
		t.Fatalf("MarkDone = (%v,%v)", ok, err)
	}
	task, err := coord.Get(ctx, videoID)
	if err != nil || task.Status != queue.DownloadQueueDone || task.CompletedAt.IsZero() {
		t.Fatalf("done task = %+v err=%v", task, err)
	}

	reusedID, created, err := coord.Enqueue(ctx, queue.DownloadQueueRequest{
		Type: queue.DownloadQueueTypeVideo, VideoID: 970001, VideoPartID: 201, Priority: 7,
	})
	if err != nil || !created || reusedID != videoID {
		t.Fatalf("复用终态行 Enqueue = (%d,%v,%v), want (%d,true,nil)", reusedID, created, err, videoID)
	}
	task, _ = coord.Get(ctx, videoID)
	if task.Status != queue.DownloadQueuePending || task.RetryCount != 0 || task.Priority != 7 ||
		!task.ScheduledAt.IsZero() || !task.CompletedAt.IsZero() || task.ErrorMsg != "" {
		t.Fatalf("复用后 task = %+v", task)
	}

	if ok, _ := coord.MarkRunning(ctx, audioID); !ok {
		t.Fatal("MarkRunning audio 失败")
	}
	for i, wantStatus := range []string{queue.DownloadQueuePending, queue.DownloadQueuePending, queue.DownloadQueueFailed} {
		status, retry, err := coord.MarkRetryOrFailed(ctx, audioID, "boom")
		if err != nil {
			t.Fatalf("MarkRetryOrFailed #%d: %v", i+1, err)
		}
		if status != wantStatus || retry != int64(i+1) {
			t.Fatalf("MarkRetryOrFailed #%d = status=%q retry=%d, want %q/%d", i+1, status, retry, wantStatus, i+1)
		}
		if i < 2 {
			task, _ = coord.Get(ctx, audioID)
			if task.Status != queue.DownloadQueuePending || task.ErrorMsg != "[retry "+strconv.Itoa(i+1)+"] boom" {
				t.Fatalf("retry #%d task = %+v", i+1, task)
			}
			if ok, _ := coord.MarkRunning(ctx, audioID); !ok {
				t.Fatalf("retry #%d 后 MarkRunning 失败", i+1)
			}
		}
	}
	if _, _, err := coord.MarkRetryOrFailed(ctx, 999999, "x"); err == nil {
		t.Fatal("不存在任务 MarkRetryOrFailed 应报错")
	}
	if ok, _ := coord.MarkPending(ctx, audioID); ok {
		t.Fatal("failed 任务 MarkPending 应为 false")
	}
}

func TestDownloadQueueCoordinatorStuckRecoveryAndSlots(t *testing.T) {
	fx := newDQServiceFixture(t, "")
	ctx := context.Background()
	if _, err := fx.db.MainWrite().ExecContext(ctx, `DELETE FROM download_queue`); err != nil {
		t.Fatal(err)
	}
	coord := queue.NewDownloadQueueCoordinator(fx.db)
	coord.SetClock(func() time.Time { return *fx.now })

	stuckID, _, err := coord.Enqueue(ctx, queue.DownloadQueueRequest{Type: queue.DownloadQueueTypeVideo, VideoID: 970001, VideoPartID: 202})
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := coord.MarkRunning(ctx, stuckID); !ok {
		t.Fatal("MarkRunning stuck task 失败")
	}
	if _, err := fx.db.MainWrite().ExecContext(ctx,
		`INSERT INTO download_queue (id, type, video_id, video_part_id, status, priority, created_at, updated_at, unique_key, retry_count, scheduled_at)
		 VALUES (980001, 'video', 970001, 203, 'running', 0, '2026-01-01 00:00:00', '2026-01-01 00:00:00', 'video:203', 0, NULL)`); err != nil {
		t.Fatal(err)
	}
	*fx.now = fx.now.Add(queue.DownloadQueueStuckTimeout + time.Second)
	reset, err := coord.ResetStuckTasks(ctx)
	if err != nil || reset != 1 {
		t.Fatalf("ResetStuckTasks = (%d,%v), want 1/nil", reset, err)
	}
	task, _ := coord.Get(ctx, stuckID)
	if task.Status != queue.DownloadQueuePending || task.ErrorMsg != "Reset: stuck timeout" {
		t.Fatalf("stuck task = %+v", task)
	}
	nullTask, _ := coord.Get(ctx, 980001)
	if nullTask.Status != queue.DownloadQueueRunning {
		t.Fatalf("scheduled_at=NULL 不应被回收: %+v", nullTask)
	}

	if _, err := fx.db.MainWrite().ExecContext(ctx, `DELETE FROM download_queue`); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 4; i++ {
		if _, _, err := coord.Enqueue(ctx, queue.DownloadQueueRequest{
			Type: queue.DownloadQueueTypeVideo, VideoID: 970001, VideoPartID: int64(300 + i), Priority: int64(i),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := coord.RunningCount(ctx); got != 0 {
		t.Fatalf("RunningCount=%d want 0", got)
	}
	batch, err := coord.NextBatch(ctx, 2)
	if err != nil || len(batch) != 2 || batch[0].Priority != 4 || batch[1].Priority != 3 {
		t.Fatalf("NextBatch(2) = %+v err=%v", batch, err)
	}
	if empty, err := coord.NextBatch(ctx, 0); err != nil || len(empty) != 0 {
		t.Fatalf("NextBatch(0) = (%v,%v), want empty/nil", empty, err)
	}
	for _, tsk := range batch {
		if ok, err := coord.MarkRunning(ctx, tsk.ID); err != nil || !ok {
			t.Fatalf("MarkRunning(%d) = (%v,%v)", tsk.ID, ok, err)
		}
	}
	if got, _ := coord.RunningCount(ctx); got != 2 {
		t.Fatalf("RunningCount=%d want 2", got)
	}
	remaining, err := coord.NextBatch(ctx, 10)
	if err != nil || len(remaining) != 2 || remaining[0].Priority != 2 || remaining[1].Priority != 1 {
		t.Fatalf("剩余 NextBatch = %+v err=%v", remaining, err)
	}

	pendingID := remaining[0].ID
	if ok, err := fx.svc.SetPriority(ctx, pendingID, 88); err != nil || !ok {
		t.Fatalf("service.SetPriority = (%v,%v)", ok, err)
	}
	if ok, err := fx.svc.Cancel(ctx, pendingID); err != nil || !ok {
		t.Fatalf("service.Cancel = (%v,%v)", ok, err)
	}
	if ok, err := fx.svc.Cancel(ctx, pendingID); err != nil || ok {
		t.Fatalf("二次 Cancel = (%v,%v), want false", ok, err)
	}
	if ok, err := fx.svc.Retry(ctx, pendingID); err != nil || !ok {
		t.Fatalf("service.Retry = (%v,%v)", ok, err)
	}
	task, _ = coord.Get(ctx, pendingID)
	if task.Status != queue.DownloadQueuePending || task.Priority != 88 || task.RetryCount != 0 {
		t.Fatalf("Retry/SetPriority 后 task = %+v", task)
	}
	if ok, err := fx.svc.Retry(ctx, 999999); err != nil || ok {
		t.Fatalf("Retry missing = (%v,%v), want false", ok, err)
	}
	if ok, err := fx.svc.SetPriority(ctx, 999999, 1); err != nil || ok {
		t.Fatalf("SetPriority missing = (%v,%v), want false", ok, err)
	}
	stat, err := fx.svc.Stat(ctx)
	if err != nil || stat.Running != 2 || stat.Pending != 2 {
		t.Fatalf("Stat = %+v err=%v (want running=2 pending=2)", stat, err)
	}
}

func TestDownloadQueueServiceHelpersAndConstructorDefaults(t *testing.T) {
	const valid = "2026-01-02 03:04:05"
	if got := rawTimeToUTC(storage.RawTime{}); !got.Time.IsZero() {
		t.Fatalf("空 RawTime 应返回零 UTC: %+v", got)
	}
	if got := rawTimeToUTC(storage.RawTime{Raw: "not-a-time"}); !got.Time.IsZero() {
		t.Fatalf("非法 RawTime 应返回零 UTC: %+v", got)
	}
	utc := rawTimeToUTC(storage.RawTime{Raw: valid})
	rawUTC, err := json.Marshal(utc)
	if err != nil || string(rawUTC) != `"2026-01-01T19:04:05.000000Z"` {
		t.Fatalf("RawTime→UTCTime JSON = %s err=%v, want 2026-01-01T19:04:05.000000Z", rawUTC, err)
	}
	if rawTimePtr(storage.RawTime{Null: true}) != nil {
		t.Fatal("NULL RawTime 应返回 nil")
	}
	ptr := rawTimePtr(storage.RawTime{Raw: valid})
	if ptr == nil || *ptr != valid {
		t.Fatalf("rawTimePtr = %v", ptr)
	}
	if nullStringValue(sql.NullString{}) != nil || nullInt64Value(sql.NullInt64{}) != nil {
		t.Fatal("无效 NullString/NullInt64 应返回 nil")
	}
	ns := "x"
	ni := int64(7)
	if got := nullStringValue(sql.NullString{String: ns, Valid: true}); got == nil || *got != ns {
		t.Fatalf("nullStringValue = %v", got)
	}
	if got := nullInt64Value(sql.NullInt64{Int64: ni, Valid: true}); got == nil || *got != ni {
		t.Fatalf("nullInt64Value = %v", got)
	}
	svc := &DownloadQueueService{basePath: "/mybili"}
	if got := svc.storageURL(`images\cover.webp`); got != "/mybili/storage/images/cover.webp" {
		t.Fatalf("storageURL = %q", got)
	}
	plain := &DownloadQueueService{}
	if got := plain.storageURL("images/a.webp"); got != "/storage/images/a.webp" {
		t.Fatalf("storageURL(empty base) = %q", got)
	}
	cover := plain.buildCoverJSON(storage.CoverRecord{
		ID: 1, Type: "video", Path: "", CreatedAt: storage.RawTime{Raw: valid},
		PivotCoverableType: storage.CoverableTypeVideo, PivotCoverableID: 2, PivotCoverID: 1,
	})
	if cover.ImageURL != nil {
		t.Fatalf("空 path 不应生成 image_url: %+v", cover)
	}
	if cover.CreatedAt.Time.IsZero() {
		t.Fatalf("cover CreatedAt 未解析: %+v", cover)
	}
}
