package media

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWriteFileAtomicReplacesExistingAndCleansTemp 验证原子替换写入：
// 覆盖既有文件（含只读/旧属主文件可用目录写权限 rename 替换的场景），权限正确且不残留临时文件。
func TestWriteFileAtomicReplacesExistingAndCleansTemp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "avatar.jpg")
	if err := os.WriteFile(path, []byte("old"), 0o444); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if err := WriteFileAtomic(path, []byte("new-avatar-bytes"), 0o644); err != nil {
		t.Fatalf("WriteFileAtomic: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(got) != "new-avatar-bytes" {
		t.Fatalf("content=%q want new-avatar-bytes", string(got))
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if fi.Mode().Perm() != 0o644 {
		t.Fatalf("perm=%o want 644", fi.Mode().Perm())
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Fatalf("残留临时文件: %s", e.Name())
		}
	}
}

// TestImageOptimizerRemovesStaleTargetBeforeConvert 验证旧版 root 属主只读 .webp 目标不会阻塞转换
// （Optimize 先移除旧目标再让 ffmpeg 重建）。
func TestImageOptimizerRemovesStaleTargetBeforeConvert(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "pic.jpg")
	writeBytes(t, src, []byte{0xff, 0xd8, 0xff, 0xe0})
	target := filepath.Join(dir, "pic.webp")
	if err := os.WriteFile(target, []byte("stale"), 0o444); err != nil {
		t.Fatalf("setup target: %v", err)
	}
	conv := &staleTargetConverter{}
	opt := NewImageOptimizer(conv, 80, nil)
	if got := opt.Optimize(context.Background(), src); got != target {
		t.Fatalf("Optimize=%q want %q", got, target)
	}
	if conv.calls != 1 {
		t.Fatalf("converter calls=%d want 1", conv.calls)
	}
}

type staleTargetConverter struct{ calls int }

func (c *staleTargetConverter) ConvertToWebP(ctx context.Context, sourcePath, targetPath string, quality int) error {
	c.calls++
	if _, err := os.Stat(targetPath); !os.IsNotExist(err) {
		return &os.PathError{Op: "create", Path: targetPath, Err: os.ErrExist}
	}
	return os.WriteFile(targetPath, []byte("webp-out"), 0o644)
}
