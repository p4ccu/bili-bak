package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/config"
)

func withCookie(name, value string) func(*http.Request) {
	return func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: name, Value: value})
	}
}

func TestGateSSOMatrixWithBasePath(t *testing.T) {
	root, _ := newStorageFixture(t)
	cfg := &config.Config{
		AppKey:            "test-key",
		SSOEnabled:        true,
		SSOClientID:       "cid",
		SSOBasePath:       "/mybili",
		SSOTicketTTLHours: 24,
		StoragePublicPath: root,
	}
	tickets := NewTicketManager("test-key")
	r := NewRouter(RouterDeps{Cfg: cfg, Tickets: tickets})

	// 未登录页面 → 302 到 {base}/auth/sso/redirect
	for _, target := range []string{"/", "/fav/1", "/settings", "/mybili/settings"} {
		rec := doRequest(r, http.MethodGet, target, nil)
		if rec.Code != http.StatusFound {
			t.Errorf("GET %s = %d, want 302", target, rec.Code)
			continue
		}
		if loc := rec.Header().Get("Location"); loc != "/mybili/auth/sso/redirect" {
			t.Errorf("GET %s Location = %q, want /mybili/auth/sso/redirect", target, loc)
		}
	}

	// 未登录 API → 401 JSON，两字段同值且指向 SSO 跳转
	rec := doRequest(r, http.MethodGet, "/api/videos", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("GET /api/videos = %d, want 401", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("401 body 非 JSON: %s", rec.Body.String())
	}
	if body["message"] != "Unauthenticated." || body["sso_redirect"] != "/mybili/auth/sso/redirect" ||
		body["login_redirect"] != "/mybili/auth/sso/redirect" {
		t.Errorf("401 body = %+v", body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("401 Content-Type = %q", ct)
	}

	// expectsJson 对页面路径同样返回 401
	rec = doRequest(r, http.MethodGet, "/settings", func(req *http.Request) {
		req.Header.Set("Accept", "application/json")
	})
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("Accept: application/json 页面请求 = %d, want 401", rec.Code)
	}
	rec = doRequest(r, http.MethodGet, "/settings", func(req *http.Request) {
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		req.Header.Set("Accept", "*/*")
	})
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("AJAX 页面请求 = %d, want 401", rec.Code)
	}

	// 白名单：/up、/storage/*、/auth/*、根路径 ?local=true
	if rec := doRequest(r, http.MethodGet, "/up", nil); rec.Code != http.StatusOK {
		t.Errorf("GET /up 免门禁失败: %d", rec.Code)
	}
	if rec := doRequest(r, http.MethodGet, "/storage/videos/100.part1.mp4", nil); rec.Code != http.StatusOK {
		t.Errorf("GET /storage 免门禁失败: %d", rec.Code)
	}
	if rec := doRequest(r, http.MethodGet, "/auth/login", nil); rec.Code != http.StatusNotFound {
		t.Errorf("GET /auth/login 应直达占位 404 而非 302: %d", rec.Code)
	}
	rec = doRequest(r, http.MethodGet, "/settings?local=true", nil)
	if rec.Code != http.StatusFound {
		t.Errorf("非根路径 ?local=true 不得绕过门禁: %d", rec.Code)
	}
	rec = doRequest(r, http.MethodGet, "/?local=true", nil)
	if rec.Code == http.StatusFound {
		t.Error("根路径 ?local=true 应放行门禁")
	}

	// 有效票据（POST 302 无需 SPA 构建）
	validTicket := tickets.Make("u-1", "用户", "u@example.com", 24, "")
	rec = doRequest(r, http.MethodPost, "/fav/1", withCookie(TicketCookieName, validTicket))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/mybili/fav/1" {
		t.Errorf("有效票据 POST /fav/1 = %d Location=%q", rec.Code, rec.Header().Get("Location"))
	}
	rec = doRequest(r, http.MethodPost, "/mybili/fav/1", withCookie(TicketCookieName, validTicket))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/mybili/fav/1" {
		t.Errorf("带前缀有效票据 POST = %d Location=%q", rec.Code, rec.Header().Get("Location"))
	}

	// 过期/篡改/错误密钥票据 → 302 登录
	expired, _ := tickets.Issue(TicketClaims{Sub: "u", Name: "n", Exp: time.Now().Add(-time.Hour).Unix()})
	other := NewTicketManager("wrong-key")
	for name, ticket := range map[string]string{
		"expired":   expired,
		"tampered":  validTicket + "x",
		"wrong-key": other.Make("u", "n", "", 24, ""),
	} {
		rec = doRequest(r, http.MethodPost, "/fav/1", withCookie(TicketCookieName, ticket))
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/mybili/auth/sso/redirect" {
			t.Errorf("%s 票据应被拒绝: code=%d loc=%q", name, rec.Code, rec.Header().Get("Location"))
		}
	}
}
