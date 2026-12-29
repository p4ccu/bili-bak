package storage

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func dqTestRepo(t *testing.T) (*DownloadQueueRepo, *DBManager) {
	t.Helper()
	env := prepareSample(t, false)
	db := openTestManager(t, env)
	repo := NewDownloadQueueRepo(db)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, DefaultLocation())
	repo.SetClock(func() time.Time { return now })
	return repo, db
}

func dqInsertVideo(t *testing.T, db *DBManager, id int64, title, bvid string, typ int64) {
	t.Helper()
	_, err := db.MainWrite().ExecContext(context.Background(),
		`INSERT INTO videos (id, link, title, intro, cover, bvid, pubtime, attr, invalid, frozen, cache_image, page,
			created_at, updated_at, video_downloaded_num, duration, type, audio_downloaded_num, view)
		 VALUES (?, 'link', ?, '', 'cover', ?, '2024-01-01 00:00:00', 0, 0, 0, '', 1,
			'2024-01-01 00:00:00', '2024-01-01 00:00:00', 0, 60, ?, 0, 0)`,
		id, title, bvid, typ)
	if err != nil {
		t.Fatalf("insert video %d: %v", id, err)
	}
}

func dqInsertRow(t *testing.T, db *DBManager, id, videoID, partID int64, status string, priority int64, uniqueKey string, errMsg any, scheduled any, completed any, retryCount int64) {
	t.Helper()
	_, err := db.MainWrite().ExecContext(context.Background(),
		`INSERT INTO download_queue (id, type, video_id, video_part_id, status, priority, error_msg,
			scheduled_at, completed_at, created_at, updated_at, unique_key, retry_count)
		 VALUES (?, 'video', ?, ?, ?, ?, ?, ?, ?, '2026-01-01 00:00:00', '2026-01-01 00:00:00', ?, ?)`,
		id, videoID, sql.NullInt64{Int64: partID, Valid: partID > 0}, status, priority, errMsg, scheduled, completed, uniqueKey, retryCount)
	if err != nil {
		t.Fatalf("insert download_queue %d: %v", id, err)
	}
}

func dqIDs(rows []DownloadQueueRow) []int64 {
	out := make([]int64, len(rows))
	for i, r := range rows {
		out[i] = r.ID
	}
	return out
}

func TestDownloadQueueRepoListFiltersOrderingAndPagination(t *testing.T) {
	repo, db := dqTestRepo(t)
	ctx := context.Background()
	if _, err := db.MainWrite().ExecContext(ctx, `DELETE FROM download_queue`); err != nil {
		t.Fatal(err)
	}
	dqInsertVideo(t, db, 910001, "视频一", "BV1DQ910001", 2)
	dqInsertVideo(t, db, 910002, "视频二", "BV1DQ910002", 12)

	dqInsertRow(t, db, 1, 910001, 1001, "running", 0, "video:1001", nil, "2026-01-02 03:00:00", nil, 0)
	dqInsertRow(t, db, 2, 910002, 0, "pending", 5, "audio:910002", nil, nil, nil, 0)
	dqInsertRow(t, db, 3, 999999, 0, "pending", 9, "video:9999", nil, nil, nil, 0)
	dqInsertRow(t, db, 4, 910001, 1004, "failed", 100, "video:1004", "boom", nil, "2026-01-01 01:00:00", 2)
	dqInsertRow(t, db, 5, 910002, 1005, "done", 0, "video:1005", nil, "2026-01-02 02:00:00", "2026-01-02 02:10:00", 0)
	dqInsertRow(t, db, 6, 910001, 1006, "pending", 9, "video:1006", nil, nil, nil, 0)

	rows, total, err := repo.List(ctx, nil, 10, 0)
	if err != nil {
		t.Fatalf("List all: %v", err)
	}
	if total != 6 || len(rows) != 6 {
		t.Fatalf("List all total=%d len=%d, want 6/6", total, len(rows))
	}
	wantOrder := []int64{1, 6, 3, 2, 4, 5}
	for i, id := range wantOrder {
		if rows[i].ID != id {
			t.Fatalf("rows[%d].ID=%d want %d (order=%v)", i, rows[i].ID, id, dqIDs(rows))
		}
	}
	if rows[0].VideoTitle.String != "视频一" || rows[0].VideoBvid.String != "BV1DQ910001" || rows[0].VideoType.Int64 != 2 {
		t.Fatalf("running join fields = %+v", rows[0])
	}
	if !rows[1].VideoPartID.Valid || rows[1].VideoPartID.Int64 != 1006 {
		t.Fatalf("pending row part=%+v", rows[1].VideoPartID)
	}
	if rows[2].VideoTitle.Valid || rows[2].VideoPartID.Valid {
		t.Fatalf("missing video should have NULL join fields: %+v", rows[2])
	}
	if rows[3].VideoTitle.String != "视频二" || rows[3].VideoType.Int64 != 12 || rows[3].VideoPartID.Valid {
		t.Fatalf("audio row fields = %+v", rows[3])
	}
	if rows[4].ErrorMsg.String != "boom" || rows[4].RetryCount != 2 {
		t.Fatalf("failed row fields = %+v", rows[4])
	}
	if !rows[4].ScheduledAt.Null || rows[4].CompletedAt.Null || rows[4].CompletedAt.Raw == "" {
		t.Fatalf("failed timestamps = scheduled=%+v completed=%+v", rows[4].ScheduledAt, rows[4].CompletedAt)
	}

	rows, total, err = repo.List(ctx, []string{"pending"}, 2, 1)
	if err != nil {
		t.Fatalf("List pending page: %v", err)
	}
	if total != 3 || len(rows) != 2 || rows[0].ID != 3 || rows[1].ID != 2 {
		t.Fatalf("pending page total=%d ids=%v, want total=3 ids=[3 2]", total, dqIDs(rows))
	}
	rows, total, err = repo.List(ctx, []string{"done", "failed"}, 10, 0)
	if err != nil {
		t.Fatalf("List terminal: %v", err)
	}
	if total != 2 || len(rows) != 2 || rows[0].ID != 4 || rows[1].ID != 5 {
		t.Fatalf("terminal total=%d ids=%v, want [4 5]", total, dqIDs(rows))
	}
	for _, statuses := range [][]string{nil, {}} {
		rows, total, err = repo.List(ctx, statuses, 100, 0)
		if err != nil || total != 6 || len(rows) != 6 {
			t.Fatalf("List statuses=%v total=%d len=%d err=%v", statuses, total, len(rows), err)
		}
	}
}

func TestDownloadQueueRepoStatCancelRetryPriorityAndStatusCounts(t *testing.T) {
	repo, db := dqTestRepo(t)
	ctx := context.Background()
	if _, err := db.MainWrite().ExecContext(ctx, `DELETE FROM download_queue`); err != nil {
		t.Fatal(err)
	}
	dqInsertRow(t, db, 11, 1, 101, "pending", 1, "video:101", nil, nil, nil, 0)
	dqInsertRow(t, db, 12, 1, 102, "running", 2, "video:102", "running-error", "2026-01-02 02:00:00", nil, 0)
	dqInsertRow(t, db, 13, 1, 103, "failed", 3, "video:103", "failed-error", "2026-01-02 01:00:00", "2026-01-02 01:30:00", 2)
	dqInsertRow(t, db, 14, 1, 104, "cancelled", 4, "video:104", "cancelled-error", "2026-01-02 00:00:00", "2026-01-02 00:30:00", 1)
	dqInsertRow(t, db, 15, 1, 105, "failed", 5, "video:105", "failed-2", nil, nil, 3)
	dqInsertRow(t, db, 16, 1, 106, "paused", 0, "video:106", nil, nil, nil, 0)
	dqInsertRow(t, db, 17, 1, 107, "", 0, "video:107", nil, nil, nil, 0)

	stat, err := repo.Stat(ctx)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	want := DownloadQueueStat{Pending: 1, Running: 1, Done: 0, Failed: 2, Cancelled: 1}
	if stat != want {
		t.Fatalf("Stat=%+v want %+v", stat, want)
	}

	if ok, err := repo.Cancel(ctx, 11); err != nil || !ok {
		t.Fatalf("Cancel pending = (%v,%v), want (true,nil)", ok, err)
	}
	for _, id := range []int64{12, 14, 99999} {
		if ok, err := repo.Cancel(ctx, id); err != nil || ok {
			t.Fatalf("Cancel(%d) = (%v,%v), want (false,nil)", id, ok, err)
		}
	}
	checkRow := func(id int64) (status string, priority, retry int64, errMsg, scheduled, completed, updated sql.NullString) {
		t.Helper()
		var em, sc, cp, up sql.NullString
		if err := db.MainRead().QueryRowContext(ctx,
			`SELECT status, priority, retry_count, error_msg, scheduled_at, completed_at, updated_at FROM download_queue WHERE id=?`, id).
			Scan(&status, &priority, &retry, &em, &sc, &cp, &up); err != nil {
			t.Fatalf("query row %d: %v", id, err)
		}
		return status, priority, retry, em, sc, cp, up
	}
	status, _, retry, errMsg, scheduled, completed, updated := checkRow(11)
	if status != "cancelled" || retry != 0 || !updated.Valid || updated.String == "2026-01-01 00:00:00" {
		t.Fatalf("Cancel pending row status=%q retry=%d updated=%q", status, retry, updated.String)
	}

	for _, id := range []int64{13, 14} {
		ok, err := repo.Retry(ctx, id)
		if err != nil || !ok {
			t.Fatalf("Retry(%d) = (%v,%v), want (true,nil)", id, ok, err)
		}
		status, _, retry, errMsg, scheduled, completed, updated = checkRow(id)
		if status != "pending" || retry != 0 || errMsg.Valid || scheduled.Valid || completed.Valid || !updated.Valid || updated.String == "2026-01-01 00:00:00" {
			t.Fatalf("Retry(%d) row=%q/%d/%v/%v/%v/%q", id, status, retry, errMsg, scheduled, completed, updated.String)
		}
	}
	for _, id := range []int64{12, 13, 99999} {
		if ok, err := repo.Retry(ctx, id); err != nil || ok {
			t.Fatalf("Retry(%d) = (%v,%v), want (false,nil)", id, ok, err)
		}
	}

	if ok, err := repo.SetPriority(ctx, 12, 77); err != nil || !ok {
		t.Fatalf("SetPriority existing = (%v,%v), want (true,nil)", ok, err)
	}
	_, priority, _, _, _, _, priorityUpdated := checkRow(12)
	if priority != 77 || !priorityUpdated.Valid || priorityUpdated.String == "2026-01-01 00:00:00" {
		t.Fatalf("SetPriority existing priority=%d updated=%q", priority, priorityUpdated.String)
	}
	if ok, err := repo.SetPriority(ctx, 99999, 5); err != nil || ok {
		t.Fatalf("SetPriority missing = (%v,%v), want (false,nil)", ok, err)
	}

	items, err := repo.DownloadQueueStatusCounts(ctx)
	if err != nil {
		t.Fatalf("DownloadQueueStatusCounts: %v", err)
	}
	counts := map[string]int64{}
	for _, it := range items {
		counts[it.Name] = it.Count
	}
	if counts["pending"] != 2 || counts["failed"] != 1 || counts["cancelled"] != 1 || counts["running"] != 1 || counts["paused"] != 1 || counts["Unknown"] != 1 {
		t.Fatalf("status counts = %v items=%+v", counts, items)
	}
	for i := 1; i < len(items); i++ {
		if items[i-1].Count < items[i].Count {
			t.Fatalf("status counts 未按 COUNT DESC 排序: %+v", items)
		}
	}
}
