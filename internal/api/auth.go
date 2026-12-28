package api

import (
	"crypto/subtle"
	"net/http"
	"net/url"
	"strings"

	"github.com/p4ccu/bili-bak/internal/config"
)

// Auth 是 EnsureSsoAuthenticated 门禁的 Go 骨架：
//   - SSO_ENABLED 与 PASSWORD_LOGIN_ENABLED 都关 → 完全放行；
//   - 白名单：path 以 auth/ 开头、根路径 ?local=true、API Key 仅对 api/cookie* 生效；
//     POST api/cookie/push 为加密推送自认证端点（handler 内 AES-256-GCM 解密校验）；
//   - Cookie sso_ticket 验签通过且未过期放行（sub=password 时额外比对 pwd 指纹）；
//   - 未登录：expectsJson 或 api/* → 401 JSON（sso_redirect/login_redirect 相同）；
//     页面请求 → 302 到 SSO 或密码登录跳转地址。
type Auth struct {
	cfg     *config.Config
	tickets *TicketManager
}

// NewAuth 构造门禁。tickets 为 nil 时按空 APP_KEY 兜底（仅用于单测/极端场景）。
func NewAuth(cfg *config.Config, tickets *TicketManager) *Auth {
	if tickets == nil {
		tickets = NewTicketManager("")
	}
	return &Auth{cfg: cfg, tickets: tickets}
}

// Enabled 返回是否启用了任一登录门禁。
func (a *Auth) Enabled() bool {
	return a.cfg != nil && (a.cfg.SSOEnabled || a.cfg.PasswordLoginEnabled)
}

// Gate 返回挂载门禁中间件的 Handler。
func (a *Auth) Gate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.gate(w, r) {
			next.ServeHTTP(w, r)
		}
	})
}

// gate 返回 true 表示放行；返回 false 表示已写出响应（401/302）。
func (a *Auth) gate(w http.ResponseWriter, r *http.Request) bool {
	if !a.Enabled() {
		return true
	}

	relPath := strings.TrimPrefix(r.URL.Path, "/")

	// 认证端点白名单（/auth/sso/*、/auth/login、/auth/local 等）
	if strings.HasPrefix(relPath, "auth/") {
		return true
	}
	// 隐藏本地登录：仅根路径且 ?local=true 放行
	if (relPath == "" || relPath == "/") && r.URL.Query().Get("local") == "true" {
		return true
	}
	// Cookie 自动推送端点使用配置的共享密钥做 AES-256-GCM 自认证（handler 内解密校验），
	// 不依赖 sso_ticket/API Key；其余 api/cookie* 路径仍按 API Key 放行。
	if relPath == "api/cookie/push" {
		return true
	}
	// API Key 仅对 api/cookie* 路径生效
	if strings.HasPrefix(relPath, "api/cookie") &&
		VerifyAPIKeyFile(a.cfg.APIKeyFile, ExtractAPIKey(r)) {
		return true
	}
	// sso_ticket Cookie
	if c, err := r.Cookie(TicketCookieName); err == nil && c.Value != "" {
		if claims, ok := a.tickets.Verify(c.Value); ok && a.ticketAllowed(claims) {
			return true
		}
	}

	redirect := a.cfg.AuthRedirectPath()
	if ExpectsJSON(r) || strings.HasPrefix(relPath, "api/") {
		WriteJSON(w, http.StatusUnauthorized, map[string]string{
			"message":        "Unauthenticated.",
			"sso_redirect":   redirect,
			"login_redirect": redirect,
		})
		return false
	}
	intended := schemeHost(r) + a.intendedRequestURI(r)
	http.SetCookie(w, &http.Cookie{
		Name: authIntendedCookie, Value: url.QueryEscape(intended), Path: "/",
		MaxAge: 600, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, redirect, http.StatusFound)
	return false
}

// intendedRequestURI 还原带子路径前缀与原 query 的 intended 目标路径。
func (a *Auth) intendedRequestURI(r *http.Request) string {
	uri := strings.TrimSpace(r.RequestURI)
	if uri == "" {
		uri = r.URL.RequestURI()
	}
	base := ""
	if a != nil && a.cfg != nil {
		base = a.cfg.BasePath()
	}
	if base == "" {
		return uri
	}
	if uri == base || strings.HasPrefix(uri, base+"/") {
		return uri
	}
	if strings.HasPrefix(uri, "/") {
		return base + uri
	}
	return base + "/" + uri
}

// ticketAllowed 处理密码票据指纹校验：仅当 PASSWORD_LOGIN_ENABLED=true 且
// sub=="password" 时比对 pwd 与当前密码指纹（文件缺失/空指纹/空 pwd 即拒绝）。
func (a *Auth) ticketAllowed(claims *TicketClaims) bool {
	if claims == nil {
		return false
	}
	if claims.Sub == "password" && a.cfg.PasswordLoginEnabled {
		fp, err := ReadPasswordFingerprint(a.cfg.PasswordLoginFile)
		if err != nil || fp == "" || claims.Pwd == "" {
			return false
		}
		if subtle.ConstantTimeCompare([]byte(fp), []byte(claims.Pwd)) != 1 {
			return false
		}
	}
	return true
}

// ExpectsJSON 近似 Laravel Request::expectsJson():
//   - Accept 含 "/json" 或 "+json" → true；
//   - X-Requested-With: XMLHttpRequest 且 Accept 为空或 */* → true。
func ExpectsJSON(r *http.Request) bool {
	if r == nil {
		return false
	}
	accept := strings.ToLower(r.Header.Get("Accept"))
	if strings.Contains(accept, "/json") || strings.Contains(accept, "+json") {
		return true
	}
	if strings.EqualFold(r.Header.Get("X-Requested-With"), "XMLHttpRequest") {
		trimmed := strings.TrimSpace(accept)
		if trimmed == "" || trimmed == "*/*" || strings.Contains(trimmed, "*/*") {
			return true
		}
	}
	return false
}
