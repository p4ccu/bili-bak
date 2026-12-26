package media

import (
	"crypto/md5"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestCommentImageAndStoragePaths(t *testing.T) {
	rawURL := "https://i0.hdslb.com/bfs/new_dyn/abc.png"
	sum := md5.Sum([]byte(rawURL))
	hash := hex.EncodeToString(sum[:])

	if got, want := CommentImageRelativePath(CommentsDirName, rawURL, "png"), "comments/"+hash+".png"; got != want {
		t.Errorf("raw path = %q, want %q", got, want)
	}
	if got, want := CommentImageWebPRelativePath(CommentsDirName, rawURL), "comments/"+hash+".webp"; got != want {
		t.Errorf("webp path = %q, want %q", got, want)
	}
	if got, want := CommentImageOptimizedRelativePath(AvatarsDirName, rawURL, "jpg"), "avatars/"+hash+".webp"; got != want {
		t.Errorf("avatar jpg optimized = %q, want %q", got, want)
	}
	if got, want := CommentImageOptimizedRelativePath(EmotesDirName, rawURL, "gif"), "emotes/"+hash+".gif"; got != want {
		t.Errorf("gif optimized = %q, want %q", got, want)
	}
	if got, want := StorageURLForRelative("comments/"+hash+".webp"), "/storage/comments/"+hash+".webp"; got != want {
		t.Errorf("storage url = %q, want %q", got, want)
	}
	if got, want := StoredRelativePath("/storage/videos/123.mp4"), "videos/123.mp4"; got != want {
		t.Errorf("stored relative = %q, want %q", got, want)
	}
}

func TestResolveValidVideoPartFile(t *testing.T) {
	root := t.TempDir()

	cidFile := filepath.Join(root, "videos", "123.part12345.mp4")
	writeFile(t, cidFile)
	writeFile(t, cidFile+".hash")
	if got, ok := ResolveValidVideoPartFile(root, 123, 12345, 1); !ok || got != cidFile {
		t.Fatalf("cid path resolve = (%q,%v), want (%q,true)", got, ok, cidFile)
	}

	writeFile(t, filepath.Join(root, "videos", "200.part20000.mp4"))
	if got, ok := ResolveValidVideoPartFile(root, 200, 20000, 1); ok {
		t.Fatalf("missing hash should not resolve, got %q", got)
	}

	legacy := filepath.Join(root, "videos", "300.mp4")
	writeFile(t, legacy)
	writeFile(t, legacy+".hash")
	cid300 := filepath.Join(root, "videos", "300.part30000.mp4")
	writeFile(t, cid300)
	writeFile(t, cid300+".hash")
	if got, ok := ResolveValidVideoPartFile(root, 300, 30000, 1); !ok || got != legacy {
		t.Fatalf("legacy page1 should win: got (%q,%v), want %q", got, ok, legacy)
	}

	page2 := filepath.Join(root, "videos", "400.part2.mp4")
	writeFile(t, page2)
	writeFile(t, page2+".hash")
	cid400 := filepath.Join(root, "videos", "400.part40000.mp4")
	writeFile(t, cid400)
	writeFile(t, cid400+".hash")
	if got, ok := ResolveValidVideoPartFile(root, 400, 40000, 2); !ok || got != page2 {
		t.Fatalf("page2 path should win: got (%q,%v), want %q", got, ok, page2)
	}
}

func TestRelativeAndDanmakuPaths(t *testing.T) {
	root := "/app/storage/app/public"
	abs := "/app/storage/app/public/videos/123.part12345.mp4"
	if got := RelativeFromAbsolute(root, abs); got != "videos/123.part12345.mp4" {
		t.Errorf("RelativeFromAbsolute = %q", got)
	}
	if got := RelativeFromAbsolute(root, "/other/dir/file.bin"); got != "/other/dir/file.bin" {
		t.Errorf("outside root should stay absolute: %q", got)
	}
	if got := AbsoluteFromRelative(root, "videos/123.mp4"); got != "/app/storage/app/public/videos/123.mp4" {
		t.Errorf("AbsoluteFromRelative = %q", got)
	}
	if got := AbsoluteFromRelative(root, "/custom/abs.mp4"); got != "/custom/abs.mp4" {
		t.Errorf("absolute input should remain absolute: %q", got)
	}
	if got := DanmakuFilePath("/app/storage/app/public/danmaku", 12345); got != "/app/storage/app/public/danmaku/12345.json.gz" {
		t.Errorf("DanmakuFilePath = %q", got)
	}
	if got := DanmakuRelativePath(root, "/app/storage/app/public/danmaku/12345.json.gz"); got != "danmaku/12345.json.gz" {
		t.Errorf("DanmakuRelativePath default = %q", got)
	}
	if got := DanmakuRelativePath(root, "/data/custom-danmaku/12345.json.gz"); got != "/data/custom-danmaku/12345.json.gz" {
		t.Errorf("DanmakuRelativePath external = %q", got)
	}
}
