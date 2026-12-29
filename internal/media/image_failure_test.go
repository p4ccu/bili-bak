package media

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImageOptimizerFailureCleansTarget(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "broken.jpg")
	writeBytes(t, src, []byte{0xff, 0xd8, 0xff, 0xe0})

	conv := &fakeConverter{failErr: errors.New("convert failed")}
	opt := NewImageOptimizer(conv, 70, nil)
	if got := opt.Optimize(context.Background(), src); got != src {
		t.Fatalf("failed conversion should return original, got %q", got)
	}
	if len(conv.calls) != 1 || conv.calls[0].quality != 70 {
		t.Fatalf("custom quality not propagated: %+v", conv.calls)
	}
	target := filepath.Join(dir, "broken.webp")
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("failed target should be cleaned, stat err = %v", err)
	}
	for _, e := range mustReadDir(t, dir) {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Fatalf("转换失败后残留临时文件: %s", e.Name())
		}
	}

	// 已存在有效旧目标时：转换失败不得破坏旧目标（临时文件清理即可）。
	if err := os.WriteFile(target, []byte("old-webp"), 0o444); err != nil {
		t.Fatal(err)
	}
	if got := opt.Optimize(context.Background(), src); got != src {
		t.Fatalf("existing target preserved case should return original, got %q", got)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "old-webp" {
		t.Fatalf("转换失败不应破坏已有目标: data=%q err=%v", string(data), err)
	}

	_ = os.Remove(target)
	zeroConv := &fakeConverter{content: nil}
	zeroOpt := NewImageOptimizer(zeroConv, 80, nil)
	if got := zeroOpt.Optimize(context.Background(), src); got != src {
		t.Fatalf("zero-byte output should return original, got %q", got)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("zero-byte target should be removed, stat err = %v", err)
	}
}

func TestFFmpegImageConverter(t *testing.T) {
	dir := t.TempDir()
	argsOut := filepath.Join(dir, "args.txt")
	ffmpeg := writeFakeScript(t, dir, "ffmpeg-img", `for a in "$@"; do last="$a"; done
printf '%s\n' "$@" > "`+argsOut+`"
echo webp > "$last"
exit 0`)
	src := filepath.Join(dir, "in.jpg")
	dst := filepath.Join(dir, "in.webp")
	conv := &FFmpegImageConverter{FFmpegPath: ffmpeg}
	if err := conv.ConvertToWebP(context.Background(), src, dst, 80); err != nil {
		t.Fatalf("ConvertToWebP err = %v", err)
	}
	got, err := os.ReadFile(argsOut)
	if err != nil {
		t.Fatalf("read args: %v", err)
	}
	want := "-y\n-i\n" + src + "\n-c:v\nlibwebp\n-quality\n80\n" + dst + "\n"
	if string(got) != want {
		t.Fatalf("ffmpeg webp args = %q, want %q", string(got), want)
	}

	failing := &FFmpegImageConverter{FFmpegPath: writeFakeScript(t, dir, "ffmpeg-img-fail", "exit 1")}
	if err := failing.ConvertToWebP(context.Background(), src, dst, 80); err == nil {
		t.Fatal("expected error for non-zero ffmpeg exit")
	}
}

func TestBuildWebPConvertArgsDefaultQuality(t *testing.T) {
	got := BuildWebPConvertArgs("s.jpg", "s.webp", 0)
	want := []string{"-y", "-i", "s.jpg", "-c:v", "libwebp", "-quality", "80", "s.webp"}
	if len(got) != len(want) {
		t.Fatalf("args = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("args = %v, want %v", got, want)
		}
	}
}

func TestNewFFmpegImageOptimizerDefaults(t *testing.T) {
	opt := NewFFmpegImageOptimizer("", nil, nil)
	if opt.Quality != DefaultWebPQuality || opt.Converter == nil {
		t.Fatalf("optimizer = %+v", opt)
	}
}
