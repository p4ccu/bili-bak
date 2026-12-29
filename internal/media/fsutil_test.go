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

// TestImageOptimizerReplacesReadOnlyTargetAtomically 验证目标 .webp 为只读（模拟旧版
// root:root 0644 遗留文件）、父目录可写时：写入同目录临时文件后原子 rename 覆盖成功，
// 转换期间旧目标保持原样，成功后无临时文件残留且权限正确。
func TestImageOptimizerReplacesReadOnlyTargetAtomically(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "pic.jpg")
	writeBytes(t, src, []byte{0xff, 0xd8, 0xff, 0xe0})
	target := filepath.Join(dir, "pic.webp")
	if err := os.WriteFile(target, []byte("stale"), 0o444); err != nil {
		t.Fatalf("setup target: %v", err)
	}
	conv := &readOnlyTargetConverter{dir: dir, target: target}
	opt := NewImageOptimizer(conv, 80, nil)
	if got := opt.Optimize(context.Background(), src); got != target {
		t.Fatalf("Optimize=%q want %q", got, target)
	}
	if conv.calls != 1 {
		t.Fatalf("converter calls=%d want 1", conv.calls)
	}
	if conv.tempPath == target || filepath.Dir(conv.tempPath) != dir {
		t.Fatalf("converter 应写同目录临时文件，got=%q target=%q", conv.tempPath, target)
	}
	if !conv.sawStaleTarget {
		t.Fatal("转换期间旧目标应保持原样（不得提前删除/截断）")
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read target: %v", err)
	}
	if string(got) != "webp-out" {
		t.Fatalf("target content=%q want webp-out", string(got))
	}
	fi, err := os.Stat(target)
	if err != nil {
		t.Fatalf("stat target: %v", err)
	}
	if fi.Mode().Perm() != 0o644 {
		t.Fatalf("target mode=%o want 644", fi.Mode().Perm())
	}
	for _, e := range mustReadDir(t, dir) {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Fatalf("残留临时文件: %s", e.Name())
		}
	}
}

type readOnlyTargetConverter struct {
	dir            string
	target         string
	tempPath       string
	calls          int
	sawStaleTarget bool
}

func (c *readOnlyTargetConverter) ConvertToWebP(_ context.Context, _, targetPath string, _ int) error {
	c.calls++
	c.tempPath = targetPath
	if data, err := os.ReadFile(c.target); err == nil && string(data) == "stale" {
		c.sawStaleTarget = true
	}
	// 模拟 ffmpeg 以默认权限写临时文件（0644/0600 均可，由 Optimize 统一 chmod）。
	return os.WriteFile(targetPath, []byte("webp-out"), 0o600)
}
