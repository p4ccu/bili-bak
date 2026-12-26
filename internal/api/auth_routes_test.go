package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/p4ccu/bili-bak/internal/config"
)

func TestSSORoutesFlowAndLogout(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"authorization_endpoint": srv.URL + "/authorize",
				"token_endpoint":         srv.URL + "/token",
				"userinfo_endpoint":      srv.URL + "/userinfo",
				"end_session_endpoint":   srv.URL + "/end_session",
			})
		case "/token":
			if r.Method != http.MethodPost || r.FormValue("grant_type") != "authorization_code" || r.FormValue("code") != "code-123" {
				http.Error(w, "bad token request", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"token-abc"}`))
		case "/userinfo":
			if r.Header.Get("Authorization") != "Bearer token-abc" {
				http.Error(w, "bad userinfo auth", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"sub":"u-1","name":"用户","email":"u@example.com"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	env := newSysTestEnv(t, func(cfg *config.Config) {
		cfg.SSOEnabled = true
		cfg.SSOIssuer = srv.URL + "/"
		cfg.SSOClientID = "cid"
		cfg.SSOClientSecret = "csecret"
		cfg.SSORedirectURI = srv.URL + "/auth/sso/callback"
		cfg.SSOPostLogoutRedirectURI = srv.URL + "/logged-out"
	})

	rec := env.request(http.MethodGet, "/auth/sso/redirect", "", "")
	if rec.Code != http.StatusFound {
		t.Fatalf("redirect = %d %s", rec.Code, rec.Body)
	}
	loc, err := url.Parse(rec.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(loc.String(), srv.URL+"/authorize?") {
		t.Errorf("redirect Location = %q", loc.String())
	}
	q := loc.Query()
	if q.Get("client_id") != "cid" || q.Get("response_type") != "code" || q.Get("scope") != "openid profile email" {
		t.Errorf("authorize query = %v", q)
	}
	state := q.Get("state")
	if state == "" || q.Get("nonce") == "" {
		t.Errorf("state/nonce 缺失: %v", q)
	}
	var stateCookie *http.Cookie
	for _, c := range rec.Header.Values("Set-Cookie") {
		if strings.HasPrefix(c, "sso_state=") {
			part := strings.SplitN(c, ";", 2)[0]
			stateCookie = &http.Cookie{Name: "sso_state", Value: strings.TrimPrefix(part, "sso_state=")}
		}
	}
	if stateCookie == nil || stateCookie.Value != state {
		t.Fatalf("sso_state cookie 缺失/不匹配: %v state=%q", stateCookie, state)
	}

	// 回调无 state cookie → 400
	rec = env.request(http.MethodGet, "/auth/sso/callback?code=code-123&state="+state, "", "")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("无 state cookie callback = %d, want 400", rec.Code)
	}

	// 带 state cookie 的回调成功
	req := httptest.NewRequest(http.MethodGet, "/auth/sso/callback?code=code-123&state="+url.QueryEscape(state), nil)
	req.AddCookie(stateCookie)
	recorder := httptest.NewRecorder()
	env.router.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusFound {
		t.Fatalf("callback = %d %s", recorder.Code, recorder.Body.String())
	}
	var ticket string
	for _, c := range recorder.Result().Cookies() {
		if c.Name == TicketCookieName {
			ticket = c.Value
			if !c.Secure || c.SameSite != http.SameSiteLaxMode {
				t.Errorf("ticket cookie 属性 = secure:%v samesite:%v", c.Secure, c.SameSite)
			}
		}
	}
	claims, ok := env.tickets.Verify(ticket)
	if !ok || claims.Sub != "u-1" || claims.Email != "u@example.com" || claims.Pwd != "" {
		t.Errorf("ticket claims = %+v ok=%v", claims, ok)
	}

	rec = env.request(http.MethodGet, "/auth/sso/logout", "", "")
	if rec.Code != http.StatusFound {
		t.Fatalf("logout = %d", rec.Code)
	}
	logoutLoc := rec.Header.Get("Location")
	if !strings.HasPrefix(logoutLoc, srv.URL+"/end_session?") || !strings.Contains(logoutLoc, "client_id=cid") || !strings.Contains(logoutLoc, "post_logout_redirect_uri=") {
		t.Errorf("logout Location = %q", logoutLoc)
	}
	if !strings.Contains(strings.Join(rec.Header.Values("Set-Cookie"), ";"), TicketCookieName+"=;") {
		t.Errorf("logout 未清除 sso_ticket: %v", rec.Header.Values("Set-Cookie"))
	}

	// 缺 client_id → 500
	cfgMissing := *env.cfg
	cfgMissing.SSOClientID = ""
	h := NewAuthRoutesHandler(AuthRoutesDeps{Config: &cfgMissing, Tickets: env.tickets})
	r := chi.NewRouter()
	h.Register(r)
	recMissing := doSysRequest(t, r, http.MethodGet, "/auth/sso/redirect", "", "")
	if recMissing.Code != http.StatusInternalServerError || !strings.Contains(string(recMissing.Body), "SSO_CLIENT_ID") {
		t.Errorf("缺 client_id = %d %s", recMissing.Code, recMissing.Body)
	}
}

func TestPasswordLoginAuthRoutes(t *testing.T) {
	env := newSysTestEnv(t, func(cfg *config.Config) {
		cfg.PasswordLoginEnabled = true
		cfg.PasswordLoginBasePath = "/pw"
	})
	rec := env.request(http.MethodGet, "/auth/login", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /auth/login = %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(string(rec.Body), `action="/pw/auth/login"`) {
		t.Errorf("登录页缺少表单 action: %s", rec.Body)
	}
	data, err := os.ReadFile(env.cfg.PasswordLoginFile)
	if err != nil || len(strings.TrimSpace(string(data))) != 43 {
		t.Fatalf("首次访问应生成 43 字符密码: err=%v data=%q", err, data)
	}
	generated := strings.TrimSpace(string(data))
	if info, err := os.Stat(env.cfg.PasswordLoginFile); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("密码文件权限 err=%v mode=%v", err, info)
	}

	form := url.Values{"password": {"wrong-password"}}
	rec = env.request(http.MethodPost, "/auth/login", "application/x-www-form-urlencoded", form.Encode())
	if rec.Code != http.StatusFound || rec.Header.Get("Location") != "/pw/auth/login?error=1" {
		t.Errorf("错误密码 = %d Location=%q", rec.Code, rec.Header.Get("Location"))
	}
	for i := 0; i < 4; i++ {
		env.request(http.MethodPost, "/auth/login", "application/x-www-form-urlencoded", form.Encode())
	}
	rec = env.request(http.MethodPost, "/auth/login", "application/x-www-form-urlencoded", form.Encode())
	if rec.Code != http.StatusFound || rec.Header.Get("Retry-After") == "" {
		t.Errorf("限流响应 = %d Retry-After=%q", rec.Code, rec.Header.Get("Retry-After"))
	}

	// 成功登录
	env2 := newSysTestEnv(t, func(cfg *config.Config) {
		cfg.PasswordLoginEnabled = true
		cfg.PasswordLoginBasePath = "/pw"
	})
	if err := os.WriteFile(env2.cfg.PasswordLoginFile, []byte(generated+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	form = url.Values{"password": {generated}}
	rec = env2.request(http.MethodPost, "/auth/login", "application/x-www-form-urlencoded", form.Encode())
	if rec.Code != http.StatusFound || rec.Header.Get("Location") != "/pw/" {
		t.Fatalf("密码登录成功 = %d Location=%q body=%s", rec.Code, rec.Header.Get("Location"), rec.Body)
	}
	var ticket string
	for _, c := range rec.Header.Values("Set-Cookie") {
		if strings.HasPrefix(c, TicketCookieName+"=") {
			part := strings.SplitN(c, ";", 2)[0]
			ticket = strings.TrimPrefix(part, TicketCookieName+"=")
		}
	}
	claims, ok := env2.tickets.Verify(ticket)
	if !ok || claims.Sub != "password" || claims.Pwd != PasswordFingerprint(generated) {
		t.Errorf("password ticket claims = %+v ok=%v", claims, ok)
	}
	rec = env2.request(http.MethodGet, "/auth/logout", "", "")
	if rec.Code != http.StatusFound || rec.Header.Get("Location") != "/pw/auth/login" {
		t.Errorf("GET /auth/logout = %d Location=%q", rec.Code, rec.Header.Get("Location"))
	}
	if !strings.Contains(strings.Join(rec.Header.Values("Set-Cookie"), ";"), TicketCookieName+"=;") {
		t.Errorf("logout 未清除 sso_ticket: %v", rec.Header.Values("Set-Cookie"))
	}
}

func TestLocalLoginAuthRoutes(t *testing.T) {
	env := newSysTestEnv(t, nil)
	rec := env.request(http.MethodGet, "/auth/local", "", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET /auth/local 无 local=true = %d, want 404", rec.Code)
	}
	rec = env.request(http.MethodGet, "/auth/local?local=true", "", "")
	if rec.Code != http.StatusOK || !strings.Contains(string(rec.Body), `action="/auth/local"`) {
		t.Fatalf("GET /auth/local?local=true = %d %s", rec.Code, rec.Body)
	}
	data, err := os.ReadFile(env.cfg.LocalPasswordFile)
	if err != nil || len(strings.TrimSpace(string(data))) != 43 {
		t.Fatalf("本地登录密码文件: err=%v data=%q", err, data)
	}
	localPW := strings.TrimSpace(string(data))

	rec = env.request(http.MethodPost, "/auth/local", "application/x-www-form-urlencoded", url.Values{"password": {"bad"}}.Encode())
	if rec.Code != http.StatusFound || rec.Header.Get("Location") != "/auth/local?local=true&error=1" {
		t.Errorf("本地登录错误密码 = %d Location=%q", rec.Code, rec.Header.Get("Location"))
	}
	rec = env.request(http.MethodPost, "/auth/local", "application/x-www-form-urlencoded", url.Values{"password": {localPW}}.Encode())
	if rec.Code != http.StatusFound || rec.Header.Get("Location") != "/" {
		t.Fatalf("本地登录成功 = %d Location=%q body=%s", rec.Code, rec.Header.Get("Location"), rec.Body)
	}
	var ticket string
	for _, c := range rec.Header.Values("Set-Cookie") {
		if strings.HasPrefix(c, TicketCookieName+"=") {
			part := strings.SplitN(c, ";", 2)[0]
			ticket = strings.TrimPrefix(part, TicketCookieName+"=")
		}
	}
	claims, ok := env.tickets.Verify(ticket)
	if !ok || claims.Sub != "local" {
		t.Errorf("local ticket claims = %+v ok=%v", claims, ok)
	}
	rec = env.request(http.MethodGet, "/?local=true", "", "")
	if rec.Code != http.StatusOK || !strings.Contains(string(rec.Body), "本地应急密码") {
		t.Errorf("GET /?local=true = %d %s", rec.Code, rec.Body)
	}
}

func TestAuthRoutesDisabledStatusCodes(t *testing.T) {
	env := newSysTestEnv(t, nil)
	for _, target := range []string{"/auth/login", "/auth/logout"} {
		rec := env.request(http.MethodGet, target, "", "")
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s（密码登录关闭）= %d, want 404", target, rec.Code)
		}
	}
	// SSO 路由不受开关短路：SSO_ENABLED=false 但仍有 client_id 时仍会 302
	env2 := newSysTestEnv(t, func(cfg *config.Config) {
		cfg.SSOEnabled = false
		cfg.SSOClientID = "cid"
		cfg.SSOIssuer = ""
	})
	rec := env2.request(http.MethodGet, "/auth/sso/redirect", "", "")
	if rec.Code != http.StatusFound {
		t.Errorf("SSO_ENABLED=false 时 redirect = %d, want 302", rec.Code)
	}
}
