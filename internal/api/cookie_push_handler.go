package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/storage"
)

func (h *SystemToolsHandler) reserveCookiePushNonce(nonce string, now time.Time) bool {
	nonce = strings.TrimSpace(nonce)
	if nonce == "" {
		return false
	}
	h.cookiePushMu.Lock()
	defer h.cookiePushMu.Unlock()
	if h.cookiePushNonces == nil {
		h.cookiePushNonces = make(map[string]time.Time)
	}
	for k, exp := range h.cookiePushNonces {
		if !exp.After(now) {
			delete(h.cookiePushNonces, k)
		}
	}
	if _, exists := h.cookiePushNonces[nonce]; exists {
		return false
	}
	h.cookiePushNonces[nonce] = now.Add(cookiePushMaxSkewSeconds * time.Second)
	return true
}

// cookiePush 处理 POST /api/cookie/push：AES-256-GCM 加密的 Cookie 自动推送。
// 该端点在门禁中自认证放行，鉴权完全依赖配置的推送密钥解密校验（见 auth.go）。
func (h *SystemToolsHandler) cookiePush(w http.ResponseWriter, r *http.Request) {
	allowed, retryAfter := h.limiter.allow("cookie-push:"+clientIPKey(r), cookiePushRateLimitPerMin)
	if !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		WriteJSONError(w, http.StatusTooManyRequests, "推送过于频繁，请稍后再试")
		return
	}
	secret, err := readCookiePushKeyFile(h.cookiePushKeyPath())
	if errors.Is(err, ErrCookiePushKeyNotConfigured) {
		WriteJSONError(w, http.StatusServiceUnavailable, "Cookie 推送密钥未配置，请先在设置中配置")
		return
	}
	if err != nil {
		writeServerError(w)
		return
	}
	var req cookiePushRequest
	if err := DecodeJSONBody(r, &req); err != nil {
		WriteJSONError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	now := time.Now()
	if h.now != nil {
		now = h.now()
	}
	plain, err := decryptCookiePushRequest(secret, req, now)
	if err != nil {
		switch {
		case errors.Is(err, errCookiePushAuthFailed):
			WriteJSONError(w, http.StatusUnauthorized, "Cookie 推送认证失败（密钥错误或数据被篡改）")
		case errors.Is(err, errCookiePushExpired):
			WriteJSONError(w, http.StatusBadRequest, "推送时间戳超出允许范围，请校准系统时间后重试")
		default:
			WriteJSONError(w, http.StatusBadRequest, "推送数据格式无效")
		}
		return
	}
	if !h.reserveCookiePushNonce(req.Nonce, now) {
		WriteJSONError(w, http.StatusBadRequest, "重复的推送请求（nonce 已使用）")
		return
	}
	content := strings.TrimSpace(plain.Cookies)
	cookies, err := storage.ParseCookiesNetscape(content)
	if err != nil || len(cookies) == 0 {
		WriteJSONError(w, http.StatusBadRequest, "Cookie 格式无效（需要 Netscape 7 列 Tab 格式）")
		return
	}
	if v, ok := storage.FindCookie(cookies, "SESSDATA"); !ok || strings.TrimSpace(v) == "" {
		WriteJSONError(w, http.StatusBadRequest, "Cookie 缺少 SESSDATA")
		return
	}
	if h.sys == nil {
		writeServerError(w)
		return
	}
	existing, exists, err := h.sys.CookieContent(r.Context())
	if err != nil {
		writeServerError(w)
		return
	}
	if exists && strings.TrimSpace(existing) == content {
		until, suspended := h.sys.CookieSuspendUntil(r.Context())
		untilText := ""
		reason := ""
		if suspended {
			untilText = until.In(storage.DefaultLocation()).Format("2006-01-02 15:04:05")
			reason = "B 站风控暂停中，暂未发起登录校验"
		}
		_ = WriteJSON(w, http.StatusOK, struct {
			Success      bool   `json:"success"`
			Unchanged    bool   `json:"unchanged"`
			FormatValid  bool   `json:"format_valid"`
			CookieCount  int    `json:"cookie_count"`
			HasSESSDATA  bool   `json:"has_sessdata"`
			Suspended    bool   `json:"suspended"`
			SuspendUntil string `json:"suspend_until,omitempty"`
			Reason       string `json:"reason,omitempty"`
		}{
			Success: true, Unchanged: true, FormatValid: true, CookieCount: len(cookies), HasSESSDATA: true,
			Suspended: suspended, SuspendUntil: untilText, Reason: reason,
		})
		return
	}
	if err := h.sys.SaveCookieContent(r.Context(), content); err != nil {
		writeServerError(w)
		return
	}
	validation := h.sys.ValidateCookieContent(r.Context(), content)
	if validation.Logged {
		if err := h.sys.EnqueueUpdateFavList(r.Context()); err != nil && h.log != nil {
			h.log.Warn("Cookie 自动推送有效但入队收藏夹同步失败", "error", err)
		}
	}
	if h.log != nil {
		h.log.Info("Cookie 自动推送已保存",
			"bytes", len(content), "valid", validation.Logged,
			"format_valid", validation.FormatValid, "cookie_count", validation.CookieCount,
			"suspended", validation.Suspended)
	}
	_ = WriteJSON(w, http.StatusOK, struct {
		Success      bool   `json:"success"`
		Valid        bool   `json:"valid"`
		Unchanged    bool   `json:"unchanged"`
		FormatValid  bool   `json:"format_valid"`
		CookieCount  int    `json:"cookie_count"`
		HasSESSDATA  bool   `json:"has_sessdata"`
		Suspended    bool   `json:"suspended"`
		SuspendUntil string `json:"suspend_until,omitempty"`
		Reason       string `json:"reason,omitempty"`
	}{
		Success: true, Valid: validation.Logged, Unchanged: false,
		FormatValid: validation.FormatValid, CookieCount: validation.CookieCount,
		HasSESSDATA: validation.HasSESSDATA, Suspended: validation.Suspended,
		SuspendUntil: validation.SuspendUntil, Reason: validation.Reason,
	})
}
