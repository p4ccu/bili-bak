package media

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

type fakeConverter struct {
	calls   []convertCall
	failErr error
	content []byte
}

type convertCall struct {
	source  string
	target  string
	quality int
}

func (f *fakeConverter) ConvertToWebP(_ context.Context, source, target string, quality int) error {
	f.calls = append(f.calls, convertCall{source: source, target: target, quality: quality})
	if f.failErr != nil {
		return f.failErr
	}
	if err := os.WriteFile(target, f.content, 0o644); err != nil {
		return err
	}
	return nil
}

func writeBytes(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestDetectImageFormatBytes(t *testing.T) {
	pngSig := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	apng := append(append([]byte{}, pngSig...), []byte("....acTL....")...)
	cases := []struct {
		name string
		data []byte
		want ImageFormat
	}{
		{"jpeg", []byte{0xff, 0xd8, 0xff, 0xe0, 0x00}, ImageFormatJPEG},
		{"gif87", []byte("GIF87a...."), ImageFormatGIF},
		{"gif89", []byte("GIF89a...."), ImageFormatGIF},
		{"webp", append([]byte("RIFF\x00\x00\x00\x00WEBP"), 0x00), ImageFormatWebP},
		{"png", append(append([]byte{}, pngSig...), 0x00, 0x00), ImageFormatPNG},
		{"apng", apng, ImageFormatAPNG},
		{"empty", nil, ImageFormatUnknown},
		{"text", []byte("hello world"), ImageFormatUnknown},
	}
	for _, tc := range cases {
		if got := DetectImageFormatBytes(tc.data); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestImageOptimizerConvertsJpegAndPNG(t *testing.T) {
	dir := t.TempDir()
	jpeg := filepath.Join(dir, "cover.raw.jpg")
	writeBytes(t, jpeg, []byte{0xff, 0xd8, 0xff, 0xe0, 'd', 'a', 't', 'a'})
	png := filepath.Join(dir, "face.png")
	writeBytes(t, png, append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, []byte("pngdata")...))

	conv := &fakeConverter{content: []byte("webp-bytes")}
	opt := NewImageOptimizer(conv, 0, nil)

	got := opt.Optimize(context.Background(), jpeg)
	want := filepath.Join(dir, "cover.raw.webp")
	if got != want {
		t.Fatalf("jpeg optimized path = %q, want %q", got, want)
	}
	if len(conv.calls) != 1 || conv.calls[0].quality != DefaultWebPQuality {
		t.Fatalf("converter calls = %+v, want quality 80", conv.calls)
	}
	if fi, err := os.Stat(want); err != nil || fi.Size() == 0 {
		t.Fatalf("webp output missing: %v", err)
	}

	got = opt.Optimize(context.Background(), png)
	want = filepath.Join(dir, "face.webp")
	if got != want {
		t.Fatalf("png optimized path = %q, want %q", got, want)
	}
	if conv.calls[1].target != want {
		t.Fatalf("png target = %q, want %q", conv.calls[1].target, want)
	}
}

func TestImageOptimizerSkipsGifWebPAPNGAndUnknown(t *testing.T) {
	dir := t.TempDir()
	files := map[string][]byte{
		"anim.gif":  []byte("GIF89a...."),
		"anim.webp": append([]byte("RIFF\x00\x00\x00\x00WEBP"), 0x00),
		"anim.png":  append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, []byte("xacTLx")...),
		"blob.bin":  []byte("not an image"),
	}
	conv := &fakeConverter{content: []byte("webp")}
	opt := NewImageOptimizer(conv, DefaultWebPQuality, nil)

	for name, data := range files {
		path := filepath.Join(dir, name)
		writeBytes(t, path, data)
		if got := opt.Optimize(context.Background(), path); got != path {
			t.Errorf("%s should be skipped and return original, got %q", name, got)
		}
	}
	if len(conv.calls) != 0 {
		t.Fatalf("converter must not be called for skipped formats: %+v", conv.calls)
	}
	missing := filepath.Join(dir, "missing.jpg")
	if got := opt.Optimize(context.Background(), missing); got != missing {
		t.Errorf("missing file should return original, got %q", got)
	}
}
