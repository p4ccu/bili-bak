package api

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/p4ccu/bili-bak/internal/config"
	"github.com/p4ccu/bili-bak/web"
)

func doRequest(h http.Handler, method, target string, mutate func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	if mutate != nil {
		mutate(req)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func requireSPAIndex(t *testing.T) {
	t.Helper()
	if _, err := fs.Stat(web.DistFS(), "index.html"); err != nil {
		t.Skip("web/dist/index.html 未构建（先在 web/ 下执行 pnpm install && pnpm build）")
	}
}

func TestRouterHealthAndStaticWithoutAuth(t *testing.T) {
	root, payload := newStorageFixture(t)
	cfg := &config.Config{Port: "8081", AppKey: "k", StoragePublicPath: root}
	r := NewRouter(RouterDeps{Cfg: cfg})

	rec := doRequest(r, http.MethodGet, "/up", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "OK" {
		t.Errorf("GET /up = %d %q, want 200 OK", rec.Code, rec.Body.String())
	}
	rec = doRequest(r, http.MethodHead, "/up", nil)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Errorf("HEAD /up = %d body=%d", rec.Code, rec.Body.Len())
	}
	// 旧版 POST /up 会落入 web 组 POST /{any} → 302 /up
	rec = doRequest(r, http.MethodPost, "/up", nil)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/up" {
		t.Errorf("POST /up = %d Location=%q, want 302 /up", rec.Code, rec.Header().Get("Location"))
	}

	rec = doRequest(r, http.MethodGet, "/storage/videos/100.part1.mp4", nil)
	if rec.Code != http.StatusOK || rec.Body.Len() != len(payload) {
		t.Errorf("GET /storage file = %d len=%d", rec.Code, rec.Body.Len())
	}
	rec = doRequest(r, http.MethodGet, "/storage/videos/100.part1.mp4", func(req *http.Request) {
		req.Header.Set("Range", "bytes=0-3")
	})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "0123" {
		t.Errorf("Range /storage = %d %q", rec.Code, rec.Body.String())
	}

	// /auth 与 /api 占位：免门禁 404 / JSON 404
	if rec := doRequest(r, http.MethodGet, "/auth/login", nil); rec.Code != http.StatusNotFound {
		t.Errorf("GET /auth/login（无 AuthRoutes）= %d, want 404", rec.Code)
	}
	rec = doRequest(r, http.MethodGet, "/api/videos", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET /api/videos（无 APIHandler）= %d, want 404", rec.Code)
	}
	var apiErr map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &apiErr); err != nil || apiErr["message"] != "Not Found" {
		t.Errorf("API 占位 404 body = %s", rec.Body.String())
	}
}

func TestRouterSPAFallbackAndPostRedirect(t *testing.T) {
	requireSPAIndex(t)
	root, _ := newStorageFixture(t)
	cfg := &config.Config{AppKey: "k", StoragePublicPath: root}
	r := NewRouter(RouterDeps{Cfg: cfg})

	for _, target := range []string{"/", "/fav/123", "/fav/123/video/456", "/settings", "/about"} {
		rec := doRequest(r, http.MethodGet, target, nil)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", target, rec.Code)
			continue
		}
		body := rec.Body.String()
		if !strings.Contains(body, `id="app"`) || !strings.Contains(body, `window.__MYBILI_BASE__ = "";`) {
			t.Errorf("GET %s 未返回根部署 index.html", target)
		}
	}

	// POST /{any} → 302 到同路径 GET（不带 query）
	for _, tc := range []struct{ target, wantLoc string }{
		{"/fav/123", "/fav/123"},
		{"/settings?x=1", "/settings"},
		{"/", "/"},
	} {
		rec := doRequest(r, http.MethodPost, tc.target, nil)
		if rec.Code != http.StatusFound {
			t.Errorf("POST %s = %d, want 302", tc.target, rec.Code)
		}
		if loc := rec.Header().Get("Location"); loc != tc.wantLoc {
			t.Errorf("POST %s Location = %q, want %q", tc.target, loc, tc.wantLoc)
		}
	}

	// SPA 静态资源缺失与点文件 404；未知方法 405
	for _, tc := range []struct{ method, target string }{
		{http.MethodGet, "/assets/missing.js"},
		{http.MethodGet, "/.gitkeep"},
		{http.MethodDelete, "/fav/1"},
	} {
		rec := doRequest(r, tc.method, tc.target, nil)
		want := http.StatusNotFound
		if tc.method == http.MethodDelete {
			want = http.StatusMethodNotAllowed
		}
		if rec.Code != want {
			t.Errorf("%s %s = %d, want %d", tc.method, tc.target, rec.Code, want)
		}
	}
}

func TestRouterNilConfigDoesNotPanic(t *testing.T) {
	r := NewRouter(RouterDeps{})
	rec := doRequest(r, http.MethodGet, "/", nil)
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("nil config 请求状态码 = %d, want 500", rec.Code)
	}
}
