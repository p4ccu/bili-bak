package api

import (
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/p4ccu/bili-bak/internal/config"
	"github.com/p4ccu/bili-bak/web"
)

func TestGateAuthenticatedSPAWithBasePrefix(t *testing.T) {
	requireSPAIndex(t)
	root, payload := newStorageFixture(t)
	cfg := &config.Config{
		AppKey: "test-key", SSOEnabled: true, SSOClientID: "cid", SSOBasePath: "/mybili",
		SSOTicketTTLHours: 24, StoragePublicPath: root,
	}
	tickets := NewTicketManager("test-key")
	r := NewRouter(RouterDeps{Cfg: cfg, Tickets: tickets, WebsiteID: "site-1"})
	ticket := tickets.Make("u-1", "用户", "u@example.com", 24, "")

	for _, target := range []string{"/", "/fav/123", "/mybili/fav/123"} {
		rec := doRequest(r, http.MethodGet, target, withCookie(TicketCookieName, ticket))
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s（已登录）= %d, want 200", target, rec.Code)
			continue
		}
		body := rec.Body.String()
		if !strings.Contains(body, `window.__MYBILI_BASE__ = "/mybili";`) {
			t.Errorf("GET %s 未注入子路径: %s", target, body)
		}
		if !strings.Contains(body, `src="/mybili/assets/`) {
			t.Errorf("GET %s 资源未带前缀: %s", target, body)
		}
		if !strings.Contains(body, `data-website-id="site-1"`) {
			t.Errorf("GET %s 未注入 umami WebsiteID: %s", target, body)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Errorf("GET %s Cache-Control = %q, want no-cache", target, cc)
		}
	}

	entries, err := fs.ReadDir(web.DistFS(), "assets")
	if err != nil {
		t.Fatal(err)
	}
	var jsName string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".js") {
			jsName = e.Name()
			break
		}
	}
	if jsName == "" {
		t.Fatal("dist/assets 缺少 JS 产物")
	}
	for _, assetPath := range []string{"/assets/" + jsName, "/mybili/assets/" + jsName} {
		rec := doRequest(r, http.MethodGet, assetPath, withCookie(TicketCookieName, ticket))
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", assetPath, rec.Code)
			continue
		}
		js := rec.Body.String()
		if strings.Contains(js, "/__MYBILI_BASE__/") {
			t.Errorf("GET %s 仍残留占位符", assetPath)
		}
		if !strings.Contains(js, "/mybili/") {
			t.Errorf("GET %s 未按子路径重写 Vite 预加载 base", assetPath)
		}
	}

	// 门禁开启下 /storage 仍公开且支持带前缀路径
	rec := doRequest(r, http.MethodGet, "/mybili/storage/videos/100.part1.mp4", nil)
	if rec.Code != http.StatusOK || rec.Body.Len() != len(payload) {
		t.Errorf("GET /mybili/storage = %d len=%d", rec.Code, rec.Body.Len())
	}
}

func TestGateSSOPriorityOverPasswordLogin(t *testing.T) {
	cfg := &config.Config{
		SSOEnabled: true, SSOBasePath: "/sso",
		PasswordLoginEnabled: true, PasswordLoginBasePath: "/pw",
		PasswordLoginFile: filepath.Join(t.TempDir(), "pw.txt"),
	}
	auth := NewAuth(cfg, NewTicketManager("k"))
	if got := cfg.AuthRedirectPath(); got != "/sso/auth/sso/redirect" {
		t.Errorf("AuthRedirectPath = %q, want /sso/auth/sso/redirect", got)
	}
	called := false
	rec := doRequest(auth.Gate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})), http.MethodGet, "/", nil)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/sso/auth/sso/redirect" {
		t.Errorf("同时开启时优先 SSO: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if called {
		t.Error("未登录请求不应放行到 next")
	}
}

func TestGateDisabledAllowsAll(t *testing.T) {
	root, _ := newStorageFixture(t)
	cfg := &config.Config{
		AppKey: "k", SSOBasePath: "/residual", PasswordLoginBasePath: "/pw-residual",
		StoragePublicPath: root,
	}
	auth := NewAuth(cfg, nil)
	if auth.Enabled() {
		t.Error("两开关都关时门禁应禁用")
	}
	if cfg.BasePath() != "" {
		t.Errorf("两开关都关时 BasePath 必须为空: %q", cfg.BasePath())
	}
	r := NewRouter(RouterDeps{Cfg: cfg})
	rec := doRequest(r, http.MethodGet, "/api/videos", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("门禁关闭时 API 占位应 404 而非 401: %d", rec.Code)
	}
	rec = doRequest(r, http.MethodPost, "/fav/1", nil)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/fav/1" {
		t.Errorf("门禁关闭时 POST 应直接 302 /fav/1: %d %q", rec.Code, rec.Header().Get("Location"))
	}
}
