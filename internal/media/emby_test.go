package media

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func seedVideoFile(t *testing.T, publicRoot string, videoID, cid int64, withMobile bool) string {
	t.Helper()
	rel := VideoPartRelativePath(videoID, cid)
	abs := filepath.Join(publicRoot, filepath.FromSlash(rel))
	writeFile(t, abs)
	writeFile(t, abs+HashFileSuffix)
	if withMobile {
		writeFile(t, MobilePathFromSource(abs))
	}
	return abs
}

func assertHardLink(t *testing.T, src, dst string) {
	t.Helper()
	sfi, err := os.Stat(src)
	if err != nil {
		t.Fatalf("stat source %s: %v", src, err)
	}
	dfi, err := os.Lstat(dst)
	if err != nil {
		t.Fatalf("lstat target %s: %v", dst, err)
	}
	if dfi.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("target %s must not be a symlink", dst)
	}
	if !os.SameFile(sfi, dfi) {
		t.Fatalf("target %s is not a hard link to %s", dst, src)
	}
}

func TestEmbyBuilderMovieTreeWithCoverAndMobile(t *testing.T) {
	publicRoot := t.TempDir()
	mediasDir := t.TempDir()
	src := seedVideoFile(t, publicRoot, 123, 12345, true)
	writeFile(t, filepath.Join(publicRoot, "images", "cover.webp"))

	builder := NewEmbyBuilder(mediasDir, publicRoot, nil)
	summary, err := builder.Build(context.Background(), []EmbyVideo{
		{
			ID:            123,
			Title:         "测试视频",
			DownloadedNum: 1,
			CoverInfo:     &EmbyCoverInfo{Path: "images/cover.webp"},
			FavoriteNames: []string{"我的收藏"},
			Parts:         []EmbyPart{{Page: 1, Part: "正片", CID: 12345}},
		},
	})
	if err != nil {
		t.Fatalf("Build err = %v", err)
	}
	dir := filepath.Join(mediasDir, "我的收藏", "测试视频")
	assertHardLink(t, src, filepath.Join(dir, "测试视频.mp4"))
	assertHardLink(t, filepath.Join(publicRoot, "images", "cover.webp"), filepath.Join(dir, "测试视频.jpg"))
	assertHardLink(t, MobilePathFromSource(src), filepath.Join(dir, "测试视频 - Mobile.mp4"))
	if summary.VideoLinks != 1 || summary.MobileLinks != 1 || summary.CoverLinks != 1 {
		t.Errorf("summary = %+v", summary)
	}
	assertNoSymlinkOrNFO(t, mediasDir)
}

func TestEmbyBuilderTVSeriesAndEpisodeNames(t *testing.T) {
	publicRoot := t.TempDir()
	mediasDir := t.TempDir()
	src1 := seedVideoFile(t, publicRoot, 200, 22201, false)
	src2 := seedVideoFile(t, publicRoot, 200, 22202, false)
	writeFile(t, filepath.Join(publicRoot, "images", "tv.png"))

	builder := NewEmbyBuilder(mediasDir, publicRoot, nil)
	summary, err := builder.Build(context.Background(), []EmbyVideo{
		{
			ID:                200,
			Title:             "剧集/测试:名称",
			DownloadedNum:     2,
			CoverInfo:         &EmbyCoverInfo{Path: "images/tv.png"},
			FavoriteNames:     []string{"收藏A"},
			SubscriptionNames: []string{"订阅B", "收藏A"},
			Parts: []EmbyPart{
				{Page: 1, Part: "第一集", CID: 22201},
				{Page: 2, Part: "第二集", CID: 22202},
			},
		},
	})
	if err != nil {
		t.Fatalf("Build err = %v", err)
	}
	title := "剧集 测试 名称"
	for _, fav := range []string{"收藏A", "订阅B"} {
		dir := filepath.Join(mediasDir, fav, title)
		assertHardLink(t, src1, filepath.Join(dir, "第一集 S00E01.mp4"))
		assertHardLink(t, src2, filepath.Join(dir, "第二集 S00E02.mp4"))
		assertHardLink(t, filepath.Join(publicRoot, "images", "tv.png"), filepath.Join(dir, "第一集 S00E01.jpg"))
		assertHardLink(t, filepath.Join(publicRoot, "images", "tv.png"), filepath.Join(dir, "第二集 S00E02.jpg"))
		assertHardLink(t, filepath.Join(publicRoot, "images", "tv.png"), filepath.Join(dir, title+".jpg"))
	}
	if summary.VideoLinks != 4 || summary.CoverLinks != 6 {
		t.Errorf("summary = %+v", summary)
	}
	assertNoSymlinkOrNFO(t, mediasDir)
}

func assertNoSymlinkOrNFO(t *testing.T, root string) {
	t.Helper()
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			t.Errorf("symlink found at %s", path)
		}
		if strings.HasSuffix(strings.ToLower(info.Name()), ".nfo") {
			t.Errorf("NFO file found at %s (must not generate NFO)", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
}
