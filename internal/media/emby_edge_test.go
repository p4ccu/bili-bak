package media

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestEmbyBuilderNilCoverSkipsSafely(t *testing.T) {
	publicRoot := t.TempDir()
	mediasDir := t.TempDir()
	src := seedVideoFile(t, publicRoot, 300, 33300, false)

	builder := NewEmbyBuilder(mediasDir, publicRoot, nil)
	summary, err := builder.Build(context.Background(), []EmbyVideo{
		{
			ID:            300,
			Title:         "无封面视频",
			DownloadedNum: 1,
			CoverInfo:     nil, // 审计决策 13：安全跳过
			FavoriteNames: []string{"收藏"},
			Parts:         []EmbyPart{{Page: 1, CID: 33300}},
		},
	})
	if err != nil {
		t.Fatalf("nil cover must not error, got %v", err)
	}
	dir := filepath.Join(mediasDir, "收藏", "无封面视频")
	assertHardLink(t, src, filepath.Join(dir, "无封面视频.mp4"))
	if _, err := os.Stat(filepath.Join(dir, "无封面视频.jpg")); !os.IsNotExist(err) {
		t.Errorf("cover should not exist, stat err = %v", err)
	}
	if summary.VideoLinks != 1 || summary.SkippedLinks != 1 {
		t.Errorf("summary = %+v", summary)
	}
	assertNoSymlinkOrNFO(t, mediasDir)
}

func TestEmbyBuilderSkipsUndownloadedAndInvalidPartFiles(t *testing.T) {
	publicRoot := t.TempDir()
	mediasDir := t.TempDir()
	// 只有 mp4 没有 .hash → 无效
	writeFile(t, filepath.Join(publicRoot, "videos", "400.part44400.mp4"))

	builder := NewEmbyBuilder(mediasDir, publicRoot, nil)
	summary, err := builder.Build(context.Background(), []EmbyVideo{
		{
			ID: 400, Title: "未下载", DownloadedNum: 0, FavoriteNames: []string{"收藏"},
			Parts: []EmbyPart{{Page: 1, CID: 44400}},
		},
		{
			ID: 401, Title: "无哈希", DownloadedNum: 1, FavoriteNames: []string{"收藏"},
			Parts: []EmbyPart{{Page: 1, CID: 44400}},
		},
	})
	if err != nil {
		t.Fatalf("Build err = %v", err)
	}
	if summary.VideoLinks != 0 || summary.VideosProcessed != 1 {
		t.Errorf("summary = %+v", summary)
	}
	entries, err := os.ReadDir(mediasDir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("no links should be created when hash missing, entries=%v", entries)
	}
}

func TestEmbyPrepareDirectories(t *testing.T) {
	root := filepath.Join(t.TempDir(), "medias")
	builder := NewEmbyBuilder(root, t.TempDir(), nil)
	if err := builder.PrepareDirectories(); err == nil {
		t.Fatal("missing human readable dir must error")
	}
	if err := os.MkdirAll(filepath.Join(root, "oldfav", "series"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	writeFile(t, filepath.Join(root, "oldfav", "series", "a.mp4"))
	writeFile(t, filepath.Join(root, "root-file.txt"))
	if err := builder.PrepareDirectories(); err != nil {
		t.Fatalf("PrepareDirectories err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "oldfav")); !os.IsNotExist(err) {
		t.Errorf("subdirectory should be removed, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "root-file.txt")); err != nil {
		t.Errorf("root-level file should be kept: %v", err)
	}
}

func TestEmbyBuildRequiresHumanReadableDir(t *testing.T) {
	builder := NewEmbyBuilder("", t.TempDir(), nil)
	if _, err := builder.Build(context.Background(), nil); err == nil {
		t.Fatal("empty HumanReadableDir must error")
	}
}
