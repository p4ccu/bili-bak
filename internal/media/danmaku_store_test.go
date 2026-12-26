package media

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeDanmakuIndex struct {
	records     map[int64]DanmakuFileRecord
	upsertCalls int
	deleteCalls int
}

func (f *fakeDanmakuIndex) UpsertDanmakuFile(_ context.Context, rec DanmakuFileRecord) error {
	if f.records == nil {
		f.records = make(map[int64]DanmakuFileRecord)
	}
	f.records[rec.CID] = rec
	f.upsertCalls++
	return nil
}

func (f *fakeDanmakuIndex) DeleteDanmakuFile(_ context.Context, cid int64) error {
	delete(f.records, cid)
	f.deleteCalls++
	return nil
}

type fakeDanmakuLegacy struct {
	rows        map[int64][]DanmakuItem
	deleteCalls int
}

func (f *fakeDanmakuLegacy) DanmakuLegacyRows(_ context.Context, cid int64) ([]DanmakuItem, error) {
	out := make([]DanmakuItem, len(f.rows[cid]))
	copy(out, f.rows[cid])
	return out, nil
}

func (f *fakeDanmakuLegacy) DeleteDanmakuLegacyRows(_ context.Context, cid int64) error {
	delete(f.rows, cid)
	f.deleteCalls++
	return nil
}

func readGzipJSON(t *testing.T, path string) ([]DanmakuItem, string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if len(raw) < 2 || raw[0] != 0x1f || raw[1] != 0x8b {
		t.Fatalf("file %s is not gzip (magic=%x)", path, raw[:min(2, len(raw))])
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	unzipped, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("gunzip: %v", err)
	}
	if err := zr.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	items, ok := decodeDanmakuPayload(unzipped)
	if !ok {
		t.Fatalf("decode danmaku payload failed: %q", string(unzipped))
	}
	return items, string(unzipped)
}

func TestDanmakuStoreSaveAtomicallyMergesAndDedupes(t *testing.T) {
	publicRoot := t.TempDir()
	index := &fakeDanmakuIndex{}
	legacy := &fakeDanmakuLegacy{rows: map[int64][]DanmakuItem{
		12345: {{ID: int64(5), Progress: 10, Mode: 1, Color: 100, Content: "legacy"}},
	}}
	fixedNow := time.Date(2026, 12, 26, 12, 30, 0, 0, DefaultLocation())
	store := NewDanmakuStore(DanmakuStoreOptions{
		PublicRoot: publicRoot,
		Index:      index,
		Legacy:     legacy,
		Now:        func() time.Time { return fixedNow },
	})
	ctx := context.Background()
	videoID := int64(123)

	count, err := store.Save(ctx, 12345, &videoID, []DanmakuItem{
		{ID: int64(5), Progress: 10, Content: "new wins"},
		{Progress: 50, Content: ""}, // 空 content 被过滤
		{Progress: 100, Mode: 5, Color: 255, Content: "no id"},
	})
	if err != nil {
		t.Fatalf("Save err = %v", err)
	}
	if count != 2 {
		t.Fatalf("count = %d, want 2", count)
	}
	filePath := filepath.Join(publicRoot, "danmaku", "12345.json.gz")
	if store.FilePath(12345) != filePath {
		t.Fatalf("FilePath = %q, want %q", store.FilePath(12345), filePath)
	}
	items, text := readGzipJSON(t, filePath)
	if len(items) != 2 {
		t.Fatalf("stored items = %+v", items)
	}
	if items[0].ID != int64(5) || items[0].Content != "new wins" || items[0].Progress != 10 {
		t.Errorf("first item = %+v, want merged id=5 with new content", items[0])
	}
	if items[1].ID != nil || items[1].Mode != 5 || items[1].Color != 255 || items[1].Content != "no id" {
		t.Errorf("second item = %+v", items[1])
	}
	if !strings.Contains(text, `"id":null`) {
		t.Errorf("null id should be serialized explicitly: %s", text)
	}

	rec, ok := index.records[12345]
	if !ok {
		t.Fatal("index record not upserted")
	}
	if rec.Count != 2 || rec.Path != "danmaku/12345.json.gz" || rec.VideoID == nil || *rec.VideoID != 123 {
		t.Errorf("index record = %+v", rec)
	}
	if !rec.UpdatedAt.Equal(fixedNow) {
		t.Errorf("updated_at = %v, want %v", rec.UpdatedAt, fixedNow)
	}
	if legacy.deleteCalls != 1 || len(legacy.rows) != 0 {
		t.Errorf("legacy rows should be deleted after save: calls=%d rows=%v", legacy.deleteCalls, legacy.rows)
	}
	entries, err := os.ReadDir(filepath.Join(publicRoot, "danmaku"))
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "12345.json.gz" {
		t.Errorf("unexpected leftover files (temp not cleaned): %v", entries)
	}

	// 第二次保存：同 id 覆盖 + 同 content 指纹去重 → 仍 2 条
	count, err = store.Save(ctx, 12345, &videoID, []DanmakuItem{
		{ID: int64(5), Content: "second update"},
		{Progress: 100, Mode: 5, Color: 255, Content: "no id"},
	})
	if err != nil {
		t.Fatalf("second Save err = %v", err)
	}
	if count != 2 {
		t.Fatalf("second count = %d, want 2", count)
	}
	items, _ = readGzipJSON(t, filePath)
	if items[0].Content != "second update" || items[1].Content != "no id" {
		t.Errorf("after second save items = %+v", items)
	}
	if index.upsertCalls != 2 || index.records[12345].Count != 2 {
		t.Errorf("index updates = %d rec=%+v", index.upsertCalls, index.records[12345])
	}

	// Merged 读取（无遗留行）
	merged, err := store.Merged(ctx, 12345)
	if err != nil || len(merged) != 2 {
		t.Fatalf("Merged = (%+v, %v)", merged, err)
	}

	// 删除
	if err := store.Delete(ctx, 12345); err != nil {
		t.Fatalf("Delete err = %v", err)
	}
	if store.Exists(12345) {
		t.Error("file should be deleted")
	}
	if index.deleteCalls != 1 || legacy.deleteCalls != 3 {
		// legacy 删除：两次 Save 各 DELETE 一次 + Delete 一次（DELETE 幂等）
		t.Errorf("delete calls: index=%d legacy=%d", index.deleteCalls, legacy.deleteCalls)
	}
}

func TestDanmakuStoreExternalBasePathStoresAbsolutePath(t *testing.T) {
	publicRoot := t.TempDir()
	external := t.TempDir()
	index := &fakeDanmakuIndex{}
	store := NewDanmakuStore(DanmakuStoreOptions{BasePath: external, PublicRoot: publicRoot, Index: index})
	if _, err := store.Save(context.Background(), 99, nil, []DanmakuItem{{Content: "x"}}); err != nil {
		t.Fatalf("Save err = %v", err)
	}
	rec := index.records[99]
	wantPath := filepath.ToSlash(filepath.Join(external, "99.json.gz"))
	if rec.Path != wantPath {
		t.Errorf("external path = %q, want absolute %q", rec.Path, wantPath)
	}
	if rec.VideoID != nil {
		t.Errorf("nil video id should stay nil, got %v", rec.VideoID)
	}
}
