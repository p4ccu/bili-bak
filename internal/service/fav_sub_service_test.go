package service

import (
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/p4ccu/bili-bak/internal/storage"
)

func TestParseFavoriteMediaID(t *testing.T) {
	cases := []struct {
		url  string
		want string
		ok   bool
	}{
		{"https://space.bilibili.com/7810173/favlist?fid=3428703873", "3428703873", true},
		{"https://space.bilibili.com/1/ml23456", "23456", true},
		{"777", "777", true},
		{"https://example.com/nope", "", false},
		{"", "", false},
		{"12abc", "", false},
	}
	for _, tc := range cases {
		got, ok := parseFavoriteMediaID(tc.url)
		if got != tc.want || ok != tc.ok {
			t.Errorf("parseFavoriteMediaID(%q) = (%q,%v), want (%q,%v)", tc.url, got, ok, tc.want, tc.ok)
		}
	}
}

func TestParseUpMid(t *testing.T) {
	cases := []struct {
		url  string
		want string
		ok   bool
	}{
		{"https://space.bilibili.com/91136837", "91136837", true},
		{"https://space.bilibili.com/123/upload/video", "123", true},
		{"https://example.com/123/upload", "123", true},
		{"not-a-url", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, ok := parseUpMid(tc.url)
		if got != tc.want || ok != tc.ok {
			t.Errorf("parseUpMid(%q) = (%q,%v), want (%q,%v)", tc.url, got, ok, tc.want, tc.ok)
		}
	}
}

func TestPHPIntval(t *testing.T) {
	cases := []struct {
		in   string
		want int64
	}{
		{"", 0},
		{"abc", 0},
		{"12", 12},
		{"-3", -3},
		{"  +7", 7},
		{"12abc", 12},
		{"12.9", 12},
		{"1e3", 1000},
		{"0", 0},
	}
	for _, tc := range cases {
		if got := phpIntval(tc.in); got != tc.want {
			t.Errorf("phpIntval(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestSubscriptionPatchValueDecoding(t *testing.T) {
	s, err := rawJSONStringField(json.RawMessage(`"abc"`))
	if err != nil || s != "abc" {
		t.Errorf("rawJSONStringField string = %q, %v", s, err)
	}
	if s, err := rawJSONStringField(json.RawMessage(`12`)); err != nil || s != "12" {
		t.Errorf("rawJSONStringField number = %q, %v", s, err)
	}
	if _, err := rawJSONStringField(json.RawMessage(`null`)); err == nil {
		t.Error("null 字符串字段应报错")
	}
	if _, err := rawJSONStringField(json.RawMessage(`true`)); err == nil {
		t.Error("bool 字符串字段应报错")
	}
	if p, err := rawJSONNullableStringField(json.RawMessage(`null`)); err != nil || p != nil {
		t.Errorf("null media_id = %v, %v", p, err)
	}
	if n, err := rawJSONIntField(json.RawMessage(`0`)); err != nil || n != 0 {
		t.Errorf("rawJSONIntField 0 = %d, %v", n, err)
	}
	if n, err := rawJSONIntField(json.RawMessage(`"1"`)); err != nil || n != 1 {
		t.Errorf("rawJSONIntField \"1\" = %d, %v", n, err)
	}
	if _, err := rawJSONIntField(json.RawMessage(`"abc"`)); err == nil {
		t.Error("非法整数应报错")
	}
	if v, err := rawJSONNullableTimeString(json.RawMessage(`null`)); err != nil || v != nil {
		t.Errorf("null time = %v, %v", v, err)
	}
	if v, err := rawJSONNullableTimeString(json.RawMessage(`""`)); err != nil || v != nil {
		t.Errorf("空串 time 应视为 null: %v, %v", v, err)
	}
	if v, err := rawJSONNullableTimeString(json.RawMessage(`"2026-01-02 03:04:05"`)); err != nil || v == nil || *v != "2026-01-02 03:04:05" {
		t.Errorf("time = %v, %v", v, err)
	}
	if _, err := rawJSONNullableTimeString(json.RawMessage(`"not-a-time"`)); err == nil {
		t.Error("非法时间应报错")
	}
}

func writeTestPNG(t *testing.T, path string, c color.NRGBA, w, h int) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestFileDominantColorExtractor(t *testing.T) {
	dir := t.TempDir()
	pngPath := filepath.Join(dir, "solid.png")
	writeTestPNG(t, pngPath, color.NRGBA{R: 0x21, G: 0x43, B: 0x65, A: 0xff}, 4, 4)
	var extractor FileDominantColorExtractor
	got := extractor.Extract(pngPath)
	if got == nil || *got != "#214365" {
		t.Fatalf("PNG dominant color = %v, want #214365", got)
	}

	// 少数像素为其他颜色时返回众数桶颜色。
	mixed := image.NewNRGBA(image.Rect(0, 0, 10, 10))
	for y := 0; y < 10; y++ {
		for x := 0; x < 10; x++ {
			c := color.NRGBA{R: 0xff, G: 0x00, B: 0x00, A: 0xff}
			if x == 0 && y == 0 {
				c = color.NRGBA{R: 0x00, G: 0x00, B: 0xff, A: 0xff}
			}
			mixed.SetNRGBA(x, y, c)
		}
	}
	mixedPath := filepath.Join(dir, "mixed.png")
	f, err := os.Create(mixedPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, mixed); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if got := extractor.Extract(mixedPath); got == nil || *got != "#ff0000" {
		t.Errorf("mixed dominant color = %v, want #ff0000", got)
	}

	// JPEG 可解码。
	jpegPath := filepath.Join(dir, "solid.jpg")
	jf, err := os.Create(jpegPath)
	if err != nil {
		t.Fatal(err)
	}
	jimg := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			jimg.SetRGBA(x, y, color.RGBA{R: 0x10, G: 0x80, B: 0x20, A: 0xff})
		}
	}
	if err := jpeg.Encode(jf, jimg, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	_ = jf.Close()
	if got := extractor.Extract(jpegPath); got == nil {
		t.Error("JPEG 主色调提取失败")
	}

	// 全透明 PNG 无有效像素 → nil。
	transparent := filepath.Join(dir, "transparent.png")
	writeTestPNG(t, transparent, color.NRGBA{R: 0, G: 0, B: 0, A: 0}, 4, 4)
	if got := extractor.Extract(transparent); got != nil {
		t.Errorf("全透明 PNG = %v, want nil", got)
	}

	// 无法解码（模拟 WebP 字节）与缺失文件 → nil（等价 PHP 提取失败）。
	webpPath := filepath.Join(dir, "fake.webp")
	if err := os.WriteFile(webpPath, []byte("RIFF\x00\x00\x00\x00WEBPVP8 "), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := extractor.Extract(webpPath); got != nil {
		t.Errorf("无法解码文件 = %v, want nil", got)
	}
	if got := extractor.Extract(filepath.Join(dir, "missing.png")); got != nil {
		t.Errorf("缺失文件 = %v, want nil", got)
	}
}

type fakeColorExtractor struct {
	gotPath string
	result  *string
}

func (f *fakeColorExtractor) Extract(filePath string) *string {
	f.gotPath = filePath
	return f.result
}

func TestDominantColorForRules(t *testing.T) {
	dir := t.TempDir()
	hex := "#abcdef"
	extractor := &fakeColorExtractor{result: &hex}
	svc := &FavSubService{storagePublicRoot: dir, dominantColor: extractor}
	covers := []storage.CoverRow{{Path: "images/up.webp"}}

	if got := svc.dominantColorFor("up", covers); got == nil || *got != hex {
		t.Errorf("up 类型 dominant_color = %v", got)
	}
	if extractor.gotPath != filepath.Join(dir, "images", "up.webp") {
		t.Errorf("提取路径 = %q", extractor.gotPath)
	}
	if got := svc.dominantColorFor("seasons", covers); got != nil {
		t.Errorf("非 up 类型应为 nil, got %v", got)
	}
	if got := svc.dominantColorFor("up", nil); got != nil {
		t.Errorf("无封面应为 nil, got %v", got)
	}
	if got := svc.dominantColorFor("up", []storage.CoverRow{{Path: ""}}); got != nil {
		t.Errorf("空 path 应为 nil, got %v", got)
	}
	if got := svc.dominantColorFor("up", []storage.CoverRow{{Path: "../escape.png"}}); got != nil {
		t.Errorf("越界 path 应为 nil, got %v", got)
	}
}
