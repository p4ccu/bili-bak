package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/p4ccu/bili-bak/internal/config"
)

func TestGatePasswordLoginChangePasswordInvalidatesTicket(t *testing.T) {
	root, _ := newStorageFixture(t)
	pwFile := filepath.Join(t.TempDir(), "password-login.txt")
	if err := os.WriteFile(pwFile, []byte("old-password"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		AppKey: "pw-key", PasswordLoginEnabled: true, PasswordLoginBasePath: "/pw",
		PasswordLoginFile: pwFile, PasswordLoginTTLHours: 24, StoragePublicPath: root,
	}
	tickets := NewTicketManager("pw-key")
	r := NewRouter(RouterDeps{Cfg: cfg, Tickets: tickets})

	rec := doRequest(r, http.MethodPost, "/fav/1", nil)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/pw/auth/login" {
		t.Errorf("未登录应跳 /pw/auth/login: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = doRequest(r, http.MethodGet, "/api/videos", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("未登录 API = %d, want 401", rec.Code)
	}
	var body map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body["sso_redirect"] != "/pw/auth/login" || body["login_redirect"] != "/pw/auth/login" {
		t.Errorf("密码模式 401 redirect = %+v", body)
	}

	oldTicket := tickets.Make("password", "local", "", 24, PasswordFingerprint("old-password"))
	rec = doRequest(r, http.MethodPost, "/fav/1", withCookie(TicketCookieName, oldTicket))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/pw/fav/1" {
		t.Errorf("改密前票据应有效: %d %q", rec.Code, rec.Header().Get("Location"))
	}

	// 模拟 POST /api/settings/password-login 原子改密
	if err := os.WriteFile(pwFile, []byte("new-password"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec = doRequest(r, http.MethodPost, "/fav/1", withCookie(TicketCookieName, oldTicket))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/pw/auth/login" {
		t.Errorf("改密后旧票据应立即失效: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = doRequest(r, http.MethodGet, "/api/videos", withCookie(TicketCookieName, oldTicket))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("改密后旧票据访问 API = %d, want 401", rec.Code)
	}

	newTicket := tickets.Make("password", "local", "", 24, PasswordFingerprint("new-password"))
	rec = doRequest(r, http.MethodPost, "/fav/1", withCookie(TicketCookieName, newTicket))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/pw/fav/1" {
		t.Errorf("新票据应有效: %d %q", rec.Code, rec.Header().Get("Location"))
	}

	// sub=local 票据不比对密码指纹 / 不检查开关
	localTicket := tickets.Make("local", "local", "", 24, "")
	rec = doRequest(r, http.MethodPost, "/fav/1", withCookie(TicketCookieName, localTicket))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/pw/fav/1" {
		t.Errorf("本地票据应有效: %d %q", rec.Code, rec.Header().Get("Location"))
	}

	// pwd 为空的 password 票据即使密码文件存在也必须拒绝
	emptyPwdTicket := tickets.Make("password", "local", "", 24, "")
	rec = doRequest(r, http.MethodPost, "/fav/1", withCookie(TicketCookieName, emptyPwdTicket))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/pw/auth/login" {
		t.Errorf("空 pwd 的 password 票据应拒绝: %d %q", rec.Code, rec.Header().Get("Location"))
	}

	// 密码文件缺失 → password 票据拒绝
	if err := os.Remove(pwFile); err != nil {
		t.Fatal(err)
	}
	rec = doRequest(r, http.MethodPost, "/fav/1", withCookie(TicketCookieName, newTicket))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/pw/auth/login" {
		t.Errorf("密码文件缺失时 password 票据应拒绝: %d %q", rec.Code, rec.Header().Get("Location"))
	}
}
