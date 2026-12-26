package media

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func openTempDanmakuDB(t *testing.T) *sql.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "main.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ddl := []string{
		`CREATE TABLE danmaku (
			id integer primary key autoincrement not null,
			video_id integer not null,
			cid integer not null,
			progress integer not null default 0,
			mode integer not null default 1,
			color integer,
			content varchar not null,
			created_at datetime not null
		)`,
		`CREATE TABLE danmaku_files (
			cid integer not null,
			video_id integer,
			count integer not null default 0,
			path varchar not null,
			updated_at datetime,
			primary key (cid)
		)`,
	}
	for _, stmt := range ddl {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("create table: %v", err)
		}
	}
	return db
}

func TestSQLDanmakuIndexUpsertAndDelete(t *testing.T) {
	db := openTempDanmakuDB(t)
	ctx := context.Background()
	fixedNow := time.Date(2026, 12, 26, 20, 0, 0, 0, DefaultLocation())
	index := &SQLDanmakuIndex{DB: db, Now: func() time.Time { return fixedNow }}

	vid := int64(123)
	if err := index.UpsertDanmakuFile(ctx, DanmakuFileRecord{
		CID: 12345, VideoID: &vid, Count: 3, Path: "danmaku/12345.json.gz",
	}); err != nil {
		t.Fatalf("upsert insert: %v", err)
	}
	var (
		videoID   sql.NullInt64
		count     int64
		path      string
		updatedAt string
	)
	if err := db.QueryRow(`SELECT video_id, count, path, CAST(updated_at AS TEXT) FROM danmaku_files WHERE cid = 12345`).
		Scan(&videoID, &count, &path, &updatedAt); err != nil {
		t.Fatalf("query inserted row: %v", err)
	}
	if !videoID.Valid || videoID.Int64 != 123 || count != 3 || path != "danmaku/12345.json.gz" || updatedAt != "2026-12-26 20:00:00" {
		t.Fatalf("inserted row = (%v,%d,%q,%q)", videoID, count, path, updatedAt)
	}

	// 冲突更新为 upsert，video_id 置空
	if err := index.UpsertDanmakuFile(ctx, DanmakuFileRecord{
		CID: 12345, VideoID: nil, Count: 5, Path: "danmaku/12345.json.gz",
		UpdatedAt: time.Date(2026, 12, 27, 1, 2, 3, 0, DefaultLocation()),
	}); err != nil {
		t.Fatalf("upsert update: %v", err)
	}
	if err := db.QueryRow(`SELECT video_id, count, CAST(updated_at AS TEXT) FROM danmaku_files WHERE cid = 12345`).
		Scan(&videoID, &count, &updatedAt); err != nil {
		t.Fatalf("query updated row: %v", err)
	}
	if videoID.Valid || count != 5 || updatedAt != "2026-12-27 01:02:03" {
		t.Fatalf("updated row = (%v,%d,%q)", videoID, count, updatedAt)
	}

	if err := index.DeleteDanmakuFile(ctx, 12345); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM danmaku_files`).Scan(&count); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if count != 0 {
		t.Fatalf("rows after delete = %d, want 0", count)
	}
}

func TestSQLLegacyDanmakuRowsAndSaveIntegration(t *testing.T) {
	db := openTempDanmakuDB(t)
	ctx := context.Background()
	if _, err := db.Exec(`INSERT INTO danmaku (video_id, cid, progress, mode, color, content, created_at) VALUES
		(123, 555, 1000, 1, NULL, 'legacy-null-color', '2026-01-01 00:00:00'),
		(123, 555, 2000, 5, 255, 'legacy-color', '2026-01-01 00:00:00')`); err != nil {
		t.Fatalf("seed legacy rows: %v", err)
	}
	legacy := &SQLLegacyDanmaku{DB: db}
	rows, err := legacy.DanmakuLegacyRows(ctx, 555)
	if err != nil {
		t.Fatalf("DanmakuLegacyRows err = %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("legacy rows = %+v", rows)
	}
	if rows[0].Color != DanmakuDefaultColor {
		t.Errorf("NULL color should default to %d, got %d", DanmakuDefaultColor, rows[0].Color)
	}
	if rows[1].Mode != 5 || rows[1].Color != 255 {
		t.Errorf("second row = %+v", rows[1])
	}

	// 与 DanmakuStore 集成：保存合并遗留行 + 写索引 + 清理遗留行
	publicRoot := t.TempDir()
	index := &SQLDanmakuIndex{DB: db}
	store := NewDanmakuStore(DanmakuStoreOptions{PublicRoot: publicRoot, Index: index, Legacy: legacy})
	count, err := store.Save(ctx, 555, nil, []DanmakuItem{{Progress: 3000, Color: 16711680, Content: "new"}})
	if err != nil {
		t.Fatalf("Save err = %v", err)
	}
	if count != 3 {
		t.Fatalf("saved count = %d, want 3 (2 legacy + 1 new)", count)
	}
	if _, err := os.Stat(store.FilePath(555)); err != nil {
		t.Fatalf("danmaku file missing: %v", err)
	}
	var fileCount int64
	if err := db.QueryRow(`SELECT count FROM danmaku_files WHERE cid = 555`).Scan(&fileCount); err != nil {
		t.Fatalf("query danmaku_files: %v", err)
	}
	if fileCount != 3 {
		t.Fatalf("danmaku_files.count = %d, want 3", fileCount)
	}
	if left, err := legacy.DanmakuLegacyRows(ctx, 555); err != nil || len(left) != 0 {
		t.Fatalf("legacy rows after save = (%+v,%v), want empty", left, err)
	}
}
