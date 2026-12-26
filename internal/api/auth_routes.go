package api

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/p4ccu/bili-bak/internal/config"
	"github.com/p4ccu/bili-bak/internal/logger"
)

// AuthRoutesDeps 是 8 条 Auth/SSO 路由的依赖。
type AuthRoutesDeps struct {
	Config     *config.Config
	Tickets    *TicketManager
	Logger     *logger.Logger
	HTTPClient *http.Client
	Now        func() time.Time
}

// AuthRoutesHandler 实现 /auth/sso/*、/auth/login|logout、/auth/local。
type AuthRoutesHandler struct {
	cfg        *config.Config
	tickets    *TicketManager
	log        *logger.Logger
	httpClient *http.Client
	now        func() time.Time
	limiter    *memoryRateLimiter

	oidcMu      sync.Mutex
	oidcIssuer  string
	oidcCache   oidcEndpoints
	oidcExpires time.Time
}

type oidcEndpoints struct {
	Authorization string
	Token         string
	Userinfo      string
	EndSession    string
}

var (
	authDepsMu     sync.RWMutex
	authDepsGlobal *AuthRoutesDeps
)

// SetAuthRoutesDeps 注入默认 Auth 依赖（供 RegisterAuthRoutes 使用）。
func SetAuthRoutesDeps(deps AuthRoutesDeps) {
	authDepsMu.Lock()
	d := deps
	authDepsGlobal = &d
	authDepsMu.Unlock()
}

func getAuthRoutesDeps() AuthRoutesDeps {
	authDepsMu.RLock()
	d := authDepsGlobal
	authDepsMu.RUnlock()
	if d != nil {
		return *d
	}
	cfg, _ := config.Load()
	if cfg == nil {
		cfg = &config.Config{}
	}
	return AuthRoutesDeps{Config: cfg, Tickets: NewTicketManager(cfg.AppKey)}
}

// NewAuthRoutesHandler 构造 Auth 路由处理器。
func NewAuthRoutesHandler(deps AuthRoutesDeps) *AuthRoutesHandler {
	cfg := deps.Config
	if cfg == nil {
		cfg = &config.Config{}
	}
	tickets := deps.Tickets
	if tickets == nil {
		tickets = NewTicketManager(cfg.AppKey)
	}
	client := deps.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	now := deps.Now
	if now == nil {
		now = time.Now
	}
	return &AuthRoutesHandler{
		cfg:        cfg,
		tickets:    tickets,
		log:        deps.Logger,
		httpClient: client,
		now:        now,
		limiter:    newMemoryRateLimiter(time.Minute),
	}
}

// RegisterAuthRoutes 挂载 8 条 Auth/SSO 路由（完整 /auth/... 路径）。
func RegisterAuthRoutes(r chi.Router) {
	NewAuthRoutesHandler(getAuthRoutesDeps()).Register(r)
}

// Register 挂载 8 条路由。
func (h *AuthRoutesHandler) Register(r chi.Router) {
	if r == nil {
		return
	}
	r.Get("/auth/sso/redirect", h.ssoRedirect)
	r.Get("/auth/sso/callback", h.ssoCallback)
	r.Get("/auth/sso/logout", h.ssoLogout)
	r.Get("/auth/login", h.passwordLoginPage)
	r.Post("/auth/login", h.passwordLoginSubmit)
	r.Get("/auth/logout", h.passwordLogout)
	r.Get("/auth/local", h.localLoginPage)
	r.Post("/auth/local", h.localLoginSubmit)
}

func (h *AuthRoutesHandler) ticketManager() *TicketManager {
	if h.tickets != nil {
		return h.tickets
	}
	return NewTicketManager(h.cfg.AppKey)
}

func schemeHost(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if proto := strings.ToLower(firstCSV(r.Header.Get("X-Forwarded-Proto"))); proto != "" {
		scheme = proto
	}
	host := strings.TrimSpace(r.Host)
	if host == "" {
		host = firstCSV(r.Header.Get("X-Forwarded-Host"))
	}
	if host == "" {
		host = "localhost"
	}
	return scheme + "://" + host
}

func (h *AuthRoutesHandler) redirectURI(r *http.Request) string {
	if uri := strings.TrimSpace(h.cfg.SSORedirectURI); uri != "" {
		return uri
	}
	return schemeHost(r) + h.cfg.WithBase("/auth/sso/callback")
}

func (h *AuthRoutesHandler) normalizeIssuer() string {
	issuer := strings.TrimSpace(h.cfg.SSOIssuer)
	if issuer == "" {
		return "/"
	}
	issuer = strings.TrimRight(issuer, "/")
	return issuer + "/"
}

func requestIsSecure(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return strings.EqualFold(firstCSV(r.Header.Get("X-Forwarded-Proto")), "https")
}

func clientIPKey(r *http.Request) string {
	if xff := firstCSV(r.Header.Get("X-Forwarded-For")); xff != "" {
		return xff
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	if strings.TrimSpace(r.RemoteAddr) != "" {
		return strings.TrimSpace(r.RemoteAddr)
	}
	return "127.0.0.1"
}

const authIntendedCookie = "mybili_intended"

func (h *AuthRoutesHandler) intendedOrDefault(r *http.Request) string {
	if c, err := r.Cookie(authIntendedCookie); err == nil && c.Value != "" {
		if decoded, err := url.QueryUnescape(c.Value); err == nil && decoded != "" {
			return decoded
		}
	}
	return h.cfg.WithBase("/")
}

func clearIntendedCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: authIntendedCookie, Value: "", Path: "/", MaxAge: -1,
		Expires: time.Unix(1, 0), SameSite: http.SameSiteLaxMode,
	})
}

func (h *AuthRoutesHandler) setTicketCookie(w http.ResponseWriter, ticket string, ttlHours int, secure bool) {
	if ttlHours < 1 {
		ttlHours = 1
	}
	http.SetCookie(w, &http.Cookie{
		Name:     TicketCookieName,
		Value:    ticket,
		Path:     "/",
		MaxAge:   ttlHours * 3600,
		Secure:   secure,
		HttpOnly: false,
		SameSite: http.SameSiteLaxMode,
	})
}

func (h *AuthRoutesHandler) clearTicketCookie(w http.ResponseWriter, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     TicketCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Expires:  time.Unix(1, 0),
		Secure:   secure,
		HttpOnly: false,
		SameSite: http.SameSiteLaxMode,
	})
}

func setStateCookie(w http.ResponseWriter, name, value string) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Path: "/", MaxAge: 600, HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

func clearStateCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: "", Path: "/", MaxAge: -1, Expires: time.Unix(1, 0),
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}

func (h *AuthRoutesHandler) oidcEndpoints(ctx context.Context) oidcEndpoints {
	issuer := h.normalizeIssuer()
	h.oidcMu.Lock()
	if h.oidcIssuer == issuer && h.now().Before(h.oidcExpires) {
		cached := h.oidcCache
		h.oidcMu.Unlock()
		return cached
	}
	h.oidcMu.Unlock()

	fallback := oidcEndpoints{
		Authorization: issuer + "authorize/",
		Token:         issuer + "token/",
		Userinfo:      issuer + "userinfo/",
		EndSession:    issuer + "end_session/",
	}
	resolved := fallback
	discCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(discCtx, http.MethodGet, issuer+".well-known/openid-configuration", nil)
	if err == nil {
		client := h.httpClient
		if client == nil {
			client = &http.Client{Timeout: 5 * time.Second}
		}
		resp, doErr := client.Do(req)
		if doErr == nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			_ = resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				var doc map[string]any
				if json.Unmarshal(body, &doc) == nil {
					if s, ok := doc["authorization_endpoint"].(string); ok && strings.TrimSpace(s) != "" {
						resolved.Authorization = s
						if v, ok := doc["token_endpoint"].(string); ok && v != "" {
							resolved.Token = v
						}
						if v, ok := doc["userinfo_endpoint"].(string); ok && v != "" {
							resolved.Userinfo = v
						}
						if v, ok := doc["end_session_endpoint"].(string); ok && v != "" {
							resolved.EndSession = v
						}
					}
				}
			}
		}
	}
	h.oidcMu.Lock()
	h.oidcIssuer = issuer
	h.oidcCache = resolved
	h.oidcExpires = h.now().Add(time.Hour)
	h.oidcMu.Unlock()
	return resolved
}

func anyToString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	default:
		return fmt.Sprint(x)
	}
}

func (h *AuthRoutesHandler) ssoRedirect(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSpace(h.cfg.SSOClientID) == "" {
		WriteJSONError(w, http.StatusInternalServerError, "SSO 未配置：缺少 SSO_CLIENT_ID")
		return
	}
	state, err := randomBase64URL(24)
	if err != nil {
		WriteJSONError(w, http.StatusInternalServerError, "Server Error")
		return
	}
	nonce, err := randomBase64URL(24)
	if err != nil {
		WriteJSONError(w, http.StatusInternalServerError, "Server Error")
		return
	}
	setStateCookie(w, "sso_state", state)
	setStateCookie(w, "sso_nonce", nonce)

	endpoints := h.oidcEndpoints(r.Context())
	scope := strings.TrimSpace(h.cfg.SSOScope)
	if scope == "" {
		scope = "openid profile email"
	}
	q := "client_id=" + url.QueryEscape(h.cfg.SSOClientID) +
		"&redirect_uri=" + url.QueryEscape(h.redirectURI(r)) +
		"&response_type=code" +
		"&scope=" + url.QueryEscape(scope) +
		"&state=" + url.QueryEscape(state) +
		"&nonce=" + url.QueryEscape(nonce)
	http.Redirect(w, r, endpoints.Authorization+"?"+q, http.StatusFound)
}

func (h *AuthRoutesHandler) ssoCallback(w http.ResponseWriter, r *http.Request) {
	code := r.URL.Query().Get("code")
	state := r.URL.Query().Get("state")
	stateCookie, err := r.Cookie("sso_state")
	if code == "" || state == "" || err != nil || stateCookie.Value == "" || stateCookie.Value != state {
		WriteJSONError(w, http.StatusBadRequest, "SSO 回调校验失败（state/code 无效）")
		return
	}
	clearStateCookie(w, "sso_state")
	clearStateCookie(w, "sso_nonce")

	endpoints := h.oidcEndpoints(r.Context())
	client := h.httpClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", h.redirectURI(r))
	form.Set("client_id", h.cfg.SSOClientID)
	form.Set("client_secret", h.cfg.SSOClientSecret)
	tokenReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, endpoints.Token, strings.NewReader(form.Encode()))
	if err != nil {
		WriteJSONError(w, http.StatusBadGateway, "SSO 换取 token 失败：")
		return
	}
	tokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokenResp, err := client.Do(tokenReq)
	if err != nil {
		WriteJSONError(w, http.StatusInternalServerError, "Server Error")
		return
	}
	tokenBody, _ := io.ReadAll(io.LimitReader(tokenResp.Body, 1<<20))
	_ = tokenResp.Body.Close()
	if tokenResp.StatusCode >= 400 {
		WriteJSONError(w, http.StatusBadGateway, "SSO 换取 token 失败："+string(tokenBody))
		return
	}
	var tokenJSON map[string]any
	if err := json.Unmarshal(tokenBody, &tokenJSON); err != nil {
		WriteJSONError(w, http.StatusBadGateway, "SSO 换取 token 失败："+string(tokenBody))
		return
	}
	accessToken, _ := tokenJSON["access_token"].(string)
	if strings.TrimSpace(accessToken) == "" {
		WriteJSONError(w, http.StatusBadGateway, "SSO 换取 token 失败："+string(tokenBody))
		return
	}

	userReq, err := http.NewRequestWithContext(r.Context(), http.MethodGet, endpoints.Userinfo, nil)
	if err != nil {
		WriteJSONError(w, http.StatusBadGateway, "SSO 获取用户信息失败")
		return
	}
	userReq.Header.Set("Authorization", "Bearer "+accessToken)
	userReq.Header.Set("Accept", "application/json")
	userResp, err := client.Do(userReq)
	if err != nil {
		WriteJSONError(w, http.StatusInternalServerError, "Server Error")
		return
	}
	userBody, _ := io.ReadAll(io.LimitReader(userResp.Body, 1<<20))
	_ = userResp.Body.Close()
	if userResp.StatusCode >= 400 {
		WriteJSONError(w, http.StatusBadGateway, "SSO 获取用户信息失败")
		return
	}
	var user map[string]any
	if err := json.Unmarshal(userBody, &user); err != nil {
		WriteJSONError(w, http.StatusBadGateway, "SSO 获取用户信息失败")
		return
	}
	sub := anyToString(user["sub"])
	if strings.TrimSpace(sub) == "" {
		WriteJSONError(w, http.StatusBadGateway, "SSO 获取用户信息失败")
		return
	}
	name := anyToString(user["name"])
	email := anyToString(user["email"])
	ttl := h.cfg.SSOTicketTTLHours
	if ttl < 1 {
		ttl = 1
	}
	ticket := h.ticketManager().Make(sub, name, email, ttl, "")
	h.setTicketCookie(w, ticket, ttl, true)
	target := h.intendedOrDefault(r)
	clearIntendedCookie(w)
	http.Redirect(w, r, target, http.StatusFound)
}

func (h *AuthRoutesHandler) ssoLogout(w http.ResponseWriter, r *http.Request) {
	endpoints := h.oidcEndpoints(r.Context())
	parts := make([]string, 0, 2)
	if id := strings.TrimSpace(h.cfg.SSOClientID); id != "" {
		parts = append(parts, "client_id="+url.QueryEscape(id))
	}
	if post := strings.TrimSpace(h.cfg.SSOPostLogoutRedirectURI); post != "" {
		parts = append(parts, "post_logout_redirect_uri="+url.QueryEscape(post))
	}
	location := endpoints.EndSession + "?" + strings.Join(parts, "&")
	h.clearTicketCookie(w, true)
	http.Redirect(w, r, location, http.StatusFound)
}

func renderAuthLoginHTML(w http.ResponseWriter, title, action string, hasError bool, hint string) {
	w.Header().Set("Content-Type", "text/html; charset=UTF-8")
	w.WriteHeader(http.StatusOK)
	errHTML := ""
	if hasError {
		errHTML = `<p class="error">密码错误或尝试过于频繁，请重试。</p>`
	}
	_, _ = fmt.Fprintf(w, `<!DOCTYPE html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>%s</title></head>
<body><main style="max-width:420px;margin:10vh auto;font-family:system-ui,sans-serif;"><h1>%s</h1>%s
<form method="POST" action="%s"><label>%s <input type="password" name="password" autocomplete="current-password" required autofocus></label><button type="submit">登录</button></form>
</body></html>`, html.EscapeString(title), html.EscapeString(title), errHTML, html.EscapeString(action), html.EscapeString(hint))
}

func (h *AuthRoutesHandler) passwordLoginPage(w http.ResponseWriter, r *http.Request) {
	if !h.cfg.PasswordLoginEnabled {
		writeAbortJSON(w, http.StatusNotFound)
		return
	}
	if err := ensurePasswordFile(h.cfg.PasswordLoginFile); err != nil {
		WriteJSONError(w, http.StatusInternalServerError, "Server Error")
		return
	}
	_, hasError := r.URL.Query()["error"]
	renderAuthLoginHTML(w, "密码登录", h.cfg.WithBase("/auth/login"), hasError, "访问密码")
}

func (h *AuthRoutesHandler) passwordLoginSubmit(w http.ResponseWriter, r *http.Request) {
	if !h.cfg.PasswordLoginEnabled {
		writeAbortJSON(w, http.StatusNotFound)
		return
	}
	key := "password-login:" + clientIPKey(r)
	allowed, retryAfter := h.limiter.allow(key, 5)
	if !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		http.Redirect(w, r, h.cfg.WithBase("/auth/login?error=1"), http.StatusFound)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, h.cfg.WithBase("/auth/login?error=1"), http.StatusFound)
		return
	}
	password := r.PostFormValue("password")
	if password == "" || !VerifyPasswordFile(h.cfg.PasswordLoginFile, password) {
		http.Redirect(w, r, h.cfg.WithBase("/auth/login?error=1"), http.StatusFound)
		return
	}
	h.limiter.clear(key)
	fp, err := ReadPasswordFingerprint(h.cfg.PasswordLoginFile)
	if err != nil {
		fp = ""
	}
	ttl := h.cfg.PasswordLoginTTLHours
	if ttl < 1 {
		ttl = 1
	}
	ticket := h.ticketManager().Make("password", "local", "", ttl, fp)
	h.setTicketCookie(w, ticket, ttl, requestIsSecure(r))
	target := h.intendedOrDefault(r)
	clearIntendedCookie(w)
	http.Redirect(w, r, target, http.StatusFound)
}

func (h *AuthRoutesHandler) passwordLogout(w http.ResponseWriter, r *http.Request) {
	if !h.cfg.PasswordLoginEnabled {
		if h.cfg.SSOEnabled {
			http.Redirect(w, r, h.cfg.WithBase("/auth/sso/logout"), http.StatusFound)
			return
		}
		writeAbortJSON(w, http.StatusNotFound)
		return
	}
	h.clearTicketCookie(w, requestIsSecure(r))
	http.Redirect(w, r, h.cfg.WithBase("/auth/login"), http.StatusFound)
}

// RenderLocalLoginPage 渲染隐藏本地登录页（供 GET /?local=true 复用）。
func (h *AuthRoutesHandler) RenderLocalLoginPage(w http.ResponseWriter, r *http.Request) {
	if err := ensurePasswordFile(h.cfg.LocalPasswordFile); err != nil {
		WriteJSONError(w, http.StatusInternalServerError, "Server Error")
		return
	}
	_, hasError := r.URL.Query()["error"]
	renderAuthLoginHTML(w, "本地登录", h.cfg.WithBase("/auth/local"), hasError, "本地应急密码")
}

func (h *AuthRoutesHandler) localLoginPage(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("local") != "true" {
		writeAbortJSON(w, http.StatusNotFound)
		return
	}
	h.RenderLocalLoginPage(w, r)
}

func (h *AuthRoutesHandler) localLoginSubmit(w http.ResponseWriter, r *http.Request) {
	key := "sso-local:" + clientIPKey(r)
	allowed, retryAfter := h.limiter.allow(key, 5)
	if !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		http.Redirect(w, r, h.cfg.WithBase("/auth/local?local=true&error=1"), http.StatusFound)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, h.cfg.WithBase("/auth/local?local=true&error=1"), http.StatusFound)
		return
	}
	password := r.PostFormValue("password")
	if password == "" || !VerifyPasswordFile(h.cfg.LocalPasswordFile, password) {
		http.Redirect(w, r, h.cfg.WithBase("/auth/local?local=true&error=1"), http.StatusFound)
		return
	}
	h.limiter.clear(key)
	ttl := h.cfg.SSOTicketTTLHours
	if ttl < 1 {
		ttl = 1
	}
	ticket := h.ticketManager().Make("local", "local", "", ttl, "")
	h.setTicketCookie(w, ticket, ttl, true)
	target := h.intendedOrDefault(r)
	clearIntendedCookie(w)
	http.Redirect(w, r, target, http.StatusFound)
}
