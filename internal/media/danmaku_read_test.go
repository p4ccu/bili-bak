package media

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestDanmakuStoreReadEdgeCasesAndLegacyPrecedence(t *testing.T) {
	publicRoot := t.TempDir()
	dir := filepath.Join(publicRoot, "danmaku")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	store := NewDanmakuStore(DanmakuStoreOptions{PublicRoot: publicRoot})
	ctx := context.Background()

	// 缺失文件 → 空切片
	if got := store.Read(ctx, 1); got == nil || len(got) != 0 {
		t.Fatalf("missing read = %#v, want non-nil empty", got)
	}

	// 明文 JSON（非 gzip）兼容
	plain := `[{"id":1,"progress":100,"mode":1,"color":255,"content":"plain"}]`
	if err := os.WriteFile(filepath.Join(dir, "2.json.gz"), []byte(plain), 0o644); err != nil {
		t.Fatalf("write plaintext: %v", err)
	}
	got := store.Read(ctx, 2)
	if len(got) != 1 || got[0].Content != "plain" || got[0].ID != int64(1) {
		t.Fatalf("plaintext read = %+v", got)
	}

	// 损坏 JSON → 空
	if err := os.WriteFile(filepath.Join(dir, "3.json.gz"), []byte("{not json"), 0o644); err != nil {
		t.Fatalf("write corrupt: %v", err)
	}
	if got := store.Read(ctx, 3); len(got) != 0 {
		t.Fatalf("corrupt read = %+v, want empty", got)
	}

	// 截断 gzip → 空
	if err := os.WriteFile(filepath.Join(dir, "4.json.gz"), []byte{0x1f, 0x8b, 0x08, 0x00}, 0o644); err != nil {
		t.Fatalf("write truncated gzip: %v", err)
	}
	if got := store.Read(ctx, 4); len(got) != 0 {
		t.Fatalf("truncated gzip read = %+v, want empty", got)
	}

	// 文件 + 遗留行合并：遗留行后出现 → 同键覆盖文件值
	if _, err := store.Save(ctx, 5, nil, []DanmakuItem{
		{ID: int64(11), Progress: 1, Content: "file-11"},
		{ID: int64(12), Progress: 2, Content: "file-12"},
	}); err != nil {
		t.Fatalf("seed save: %v", err)
	}
	legacyStore := NewDanmakuStore(DanmakuStoreOptions{
		PublicRoot: publicRoot,
		Legacy: &fakeDanmakuLegacy{rows: map[int64][]DanmakuItem{
			5: {
				{ID: int64(11), Progress: 1, Content: "legacy-11"},
				{ID: int64(13), Progress: 3, Content: "legacy-13"},
			},
		}},
	})
	merged, err := legacyStore.Merged(ctx, 5)
	if err != nil {
		t.Fatalf("Merged err = %v", err)
	}
	if len(merged) != 3 {
		t.Fatalf("merged len = %d, want 3: %+v", len(merged), merged)
	}
	if merged[0].ID != int64(11) || merged[0].Content != "legacy-11" {
		t.Errorf("legacy row should override file item: %+v", merged[0])
	}
	if merged[2].ID != int64(13) || merged[2].Content != "legacy-13" {
		t.Errorf("legacy-only row missing: %+v", merged[2])
	}

	// DeleteMany 清理文件/索引/遗留
	index := &fakeDanmakuIndex{}
	legacy := &fakeDanmakuLegacy{rows: map[int64][]DanmakuItem{5: {{ID: int64(1), Content: "x"}}, 6: {{ID: int64(2), Content: "y"}}}}
	delStore := NewDanmakuStore(DanmakuStoreOptions{PublicRoot: publicRoot, Index: index, Legacy: legacy})
	if err := delStore.DeleteMany(ctx, []int64{5, 6}); err != nil {
		t.Fatalf("DeleteMany err = %v", err)
	}
	if legacy.deleteCalls != 2 || len(legacy.rows) != 0 || index.deleteCalls != 2 {
		t.Errorf("DeleteMany cleanup: legacy=%d index=%d rows=%v", legacy.deleteCalls, index.deleteCalls, legacy.rows)
	}
	if delStore.Exists(5) {
		t.Error("file 5 should be removed")
	}
}

func TestDanmakuStoreSaveValidatesLegacyError(t *testing.T) {
	store := NewDanmakuStore(DanmakuStoreOptions{
		PublicRoot: t.TempDir(),
		Legacy:     failingLegacy{},
	})
	if _, err := store.Save(context.Background(), 1, nil, []DanmakuItem{{Content: "x"}}); err == nil {
		t.Fatal("expected legacy read failure to abort save")
	}
}

type failingLegacy struct{}

func (failingLegacy) DanmakuLegacyRows(context.Context, int64) ([]DanmakuItem, error) {
	return nil, os.ErrInvalid
}
func (failingLegacy) DeleteDanmakuLegacyRows(context.Context, int64) error { return nil }
