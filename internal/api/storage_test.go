package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newStorageFixture(t *testing.T) (root string, payload []byte) {
	t.Helper()
	root = t.TempDir()

	write := func(rel string, data []byte) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	payload = bytes.Repeat([]byte("0123456789abcdef"), 4096) // 64 KiB
	write("videos/100.part1.mp4", payload)
	write("images/cover.webp", []byte("webp-bytes"))

	// 公开根之外的敏感文件
	secretName := "secret-" + filepath.Base(root) + ".txt"
	secretPath := filepath.Join(filepath.Dir(root), secretName)
	if err := os.WriteFile(secretPath, []byte("TOP-SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(secretPath) })
	// 公开根内指向外部敏感文件的符号链接（用于验证 symlink 逃逸拦截）
	if err := os.Symlink(secretPath, filepath.Join(root, "escape.txt")); err != nil {
		t.Logf("跳过 symlink 用例: %v", err)
	}
	return root, payload
}

func doStorageRequest(h http.Handler, method, target string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestStorageHandlerServesFilesWithRange(t *testing.T) {
	root, payload := newStorageFixture(t)
	h := NewStorageHandler(root, "")

	rec := doStorageRequest(h, http.MethodGet, "/storage/videos/100.part1.mp4", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET 状态码 = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "video/mp4" {
		t.Errorf("Content-Type = %q, want video/mp4", ct)
	}
	if ar := rec.Header().Get("Accept-Ranges"); ar != "bytes" {
		t.Errorf("Accept-Ranges = %q, want bytes", ar)
	}
	if !bytes.Equal(rec.Body.Bytes(), payload) {
		t.Error("GET 响应体与文件内容不一致")
	}
	// 媒体缓存头：允许短时公开缓存（自动连播预热与正式播放复用），并由 ETag/Last-Modified 校验更新。
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=3600" {
		t.Errorf("Cache-Control = %q, want public, max-age=3600", cc)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Error("ETag 不应为空")
	}
	if lm := rec.Header().Get("Last-Modified"); lm == "" {
		t.Error("Last-Modified 不应为空")
	}
	// 条件请求命中 ETag → 304。
	if rec304 := doStorageRequest(h, http.MethodGet, "/storage/videos/100.part1.mp4", map[string]string{"If-None-Match": etag}); rec304.Code != http.StatusNotModified {
		t.Errorf("If-None-Match 状态码 = %d, want 304", rec304.Code)
	}
	// Range 请求同样携带缓存头（预热前段字节可被浏览器缓存）。
	preheat := doStorageRequest(h, http.MethodGet, "/storage/videos/100.part1.mp4", map[string]string{"Range": "bytes=0-9"})
	if cc := preheat.Header().Get("Cache-Control"); cc != "public, max-age=3600" {
		t.Errorf("Range Cache-Control = %q, want public, max-age=3600", cc)
	}

	// 首个字节范围
	rec = doStorageRequest(h, http.MethodGet, "/storage/videos/100.part1.mp4", map[string]string{"Range": "bytes=0-9"})
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("Range 状态码 = %d, want 206", rec.Code)
	}
	if got := rec.Body.String(); got != "0123456789" {
		t.Errorf("Range 0-9 内容 = %q", got)
	}
	if cr := rec.Header().Get("Content-Range"); cr != "bytes 0-9/65536" {
		t.Errorf("Content-Range = %q", cr)
	}
	if cl := rec.Header().Get("Content-Length"); cl != "10" {
		t.Errorf("Content-Length = %q, want 10", cl)
	}

	// 后缀范围（拖动到末尾）
	rec = doStorageRequest(h, http.MethodGet, "/storage/videos/100.part1.mp4", map[string]string{"Range": "bytes=65530-"})
	if rec.Code != http.StatusPartialContent || !bytes.Equal(rec.Body.Bytes(), payload[65530:]) {
		t.Errorf("后缀 Range 失败: code=%d len=%d", rec.Code, rec.Body.Len())
	}

	// 越界范围 → 416
	rec = doStorageRequest(h, http.MethodGet, "/storage/videos/100.part1.mp4", map[string]string{"Range": "bytes=999999-"})
	if rec.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Errorf("越界 Range 状态码 = %d, want 416", rec.Code)
	}

	// HEAD 无响应体
	rec = doStorageRequest(h, http.MethodHead, "/storage/videos/100.part1.mp4", nil)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Errorf("HEAD code=%d body=%d", rec.Code, rec.Body.Len())
	}

	for _, target := range []string{"/storage/missing.mp4", "/storage/videos", "/storage/", "/storage"} {
		if rec := doStorageRequest(h, http.MethodGet, target, nil); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s 状态码 = %d, want 404", target, rec.Code)
		}
	}
	if rec := doStorageRequest(h, http.MethodPost, "/storage/videos/100.part1.mp4", nil); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST storage 状态码 = %d, want 405", rec.Code)
	}
}

func TestStorageHandlerBlocksTraversalAndSymlinkEscape(t *testing.T) {
	root, _ := newStorageFixture(t)
	h := NewStorageHandler(root, "")
	secretName := "secret-" + filepath.Base(root) + ".txt"

	targets := []string{
		"/storage/../" + secretName,
		"/storage/%2e%2e/" + secretName,
		"/storage/videos/../../" + secretName,
		"/storage/videos/..%2f..%2f" + secretName,
		"/storage/escape.txt",
		`/storage/videos\..\..\` + secretName,
		"/storage/videos/./100.part1.mp4",
		"/storage//videos/100.part1.mp4",
	}
	for _, target := range targets {
		rec := doStorageRequest(h, http.MethodGet, target, nil)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s 状态码 = %d, want 404", target, rec.Code)
		}
		if strings.Contains(rec.Body.String(), "TOP-SECRET") {
			t.Errorf("GET %s 泄漏公开根外文件", target)
		}
	}
}

func TestStorageHandlerSupportsBasePrefixBothModes(t *testing.T) {
	root, payload := newStorageFixture(t)
	h := NewStorageHandler(root, "/mybili")

	// 反向代理未剥前缀：/mybili/storage/...
	rec := doStorageRequest(h, http.MethodGet, "/mybili/storage/videos/100.part1.mp4", nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), payload) {
		t.Errorf("带前缀请求失败: code=%d len=%d", rec.Code, rec.Body.Len())
	}
	// nginx 已剥前缀：/storage/...
	rec = doStorageRequest(h, http.MethodGet, "/storage/images/cover.webp", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "webp-bytes" {
		t.Errorf("剥前缀请求失败: code=%d body=%q", rec.Code, rec.Body.String())
	}
	// 前缀本身（无 /storage）→ 404
	if rec := doStorageRequest(h, http.MethodGet, "/mybili/storage", nil); rec.Code != http.StatusNotFound {
		t.Errorf("GET /mybili/storage 状态码 = %d, want 404", rec.Code)
	}
}

func TestStorageURL(t *testing.T) {
	cases := []struct{ base, rel, want string }{
		{"", "images/a.webp", "/storage/images/a.webp"},
		{"", "/videos/a.mp4", "/storage/videos/a.mp4"},
		{"/mybili", "danmaku/1.json.gz", "/mybili/storage/danmaku/1.json.gz"},
		{"/mybili/", `videos\a.mp4`, "/mybili/storage/videos/a.mp4"},
	}
	for _, tc := range cases {
		if got := StorageURL(tc.base, tc.rel); got != tc.want {
			t.Errorf("StorageURL(%q, %q) = %q, want %q", tc.base, tc.rel, got, tc.want)
		}
	}
}
