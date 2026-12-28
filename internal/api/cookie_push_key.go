package api

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const (
	cookiePushKeyMinRunes    = 16
	cookiePushKeyMaxRunes    = 128
	cookiePushDefaultKeyName = "cookie-push-key.txt"
)

func (h *SystemToolsHandler) cookiePushKeyPath() string {
	if h != nil && h.cfg != nil {
		if p := strings.TrimSpace(h.cfg.CookiePushKeyFile); p != "" {
			return p
		}
		if db := strings.TrimSpace(h.cfg.DBPath); db != "" {
			return filepath.Join(filepath.Dir(db), cookiePushDefaultKeyName)
		}
	}
	return cookiePushDefaultKeyName
}

func readCookiePushKeyFile(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", ErrCookiePushKeyNotConfigured
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", ErrCookiePushKeyNotConfigured
	}
	key := strings.TrimSpace(string(data))
	if key == "" {
		return "", ErrCookiePushKeyNotConfigured
	}
	return key, nil
}

func normalizeCookiePushKey(input string) (string, error) {
	key := strings.TrimSpace(input)
	if key == "" {
		return "", fmt.Errorf("%w: 推送密钥不能为空", ErrCookiePushKeyInvalid)
	}
	n := utf8.RuneCountInString(key)
	if n < cookiePushKeyMinRunes {
		return "", fmt.Errorf("%w: 推送密钥至少需要 %d 位", ErrCookiePushKeyInvalid, cookiePushKeyMinRunes)
	}
	if n > cookiePushKeyMaxRunes {
		return "", fmt.Errorf("%w: 推送密钥不能超过 %d 位", ErrCookiePushKeyInvalid, cookiePushKeyMaxRunes)
	}
	if strings.IndexFunc(key, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		return "", fmt.Errorf("%w: 推送密钥不能包含控制字符", ErrCookiePushKeyInvalid)
	}
	return key, nil
}

func rotateCookiePushKeyFile(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", ErrCookiePushKeyNotConfigured
	}
	key, err := randomBase64URL(32)
	if err != nil {
		return "", fmt.Errorf("生成 Cookie 推送密钥失败: %w", err)
	}
	if err := writeFileAtomic0600(path, key+"\n"); err != nil {
		return "", fmt.Errorf("写入 Cookie 推送密钥失败: %w", err)
	}
	return key, nil
}

func saveCookiePushKeyFile(path, input string) (string, error) {
	key, err := normalizeCookiePushKey(input)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(path) == "" {
		return "", ErrCookiePushKeyNotConfigured
	}
	if err := writeFileAtomic0600(path, key+"\n"); err != nil {
		return "", fmt.Errorf("写入 Cookie 推送密钥失败: %w", err)
	}
	return key, nil
}

// cookiePushKeyResponse 是 GET/POST /api/settings/cookie-push-key 的响应。
type cookiePushKeyResponse struct {
	Configured bool   `json:"configured"`
	Key        string `json:"key"`
	File       string `json:"file"`
}

func (h *SystemToolsHandler) buildCookiePushKeyResponse(key string) cookiePushKeyResponse {
	return cookiePushKeyResponse{
		Configured: strings.TrimSpace(key) != "",
		Key:        key,
		File:       absoluteFilePath(h.cookiePushKeyPath()),
	}
}

func (h *SystemToolsHandler) getCookiePushKey(w http.ResponseWriter, r *http.Request) {
	key, err := readCookiePushKeyFile(h.cookiePushKeyPath())
	if errors.Is(err, ErrCookiePushKeyNotConfigured) {
		_ = WriteJSON(w, http.StatusOK, h.buildCookiePushKeyResponse(""))
		return
	}
	if err != nil {
		writeServerError(w)
		return
	}
	_ = WriteJSON(w, http.StatusOK, h.buildCookiePushKeyResponse(key))
}

func (h *SystemToolsHandler) saveCookiePushKey(w http.ResponseWriter, r *http.Request) {
	if settingReadOnlyEnabled() {
		writeAbortJSON(w, http.StatusForbidden)
		return
	}
	var body struct {
		Key    string `json:"key"`
		Rotate bool   `json:"rotate"`
	}
	if err := DecodeJSONBody(r, &body); err != nil {
		WriteJSONError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	var (
		key string
		err error
	)
	if body.Rotate {
		key, err = rotateCookiePushKeyFile(h.cookiePushKeyPath())
	} else {
		key, err = saveCookiePushKeyFile(h.cookiePushKeyPath(), body.Key)
	}
	if err != nil {
		if errors.Is(err, ErrCookiePushKeyInvalid) || errors.Is(err, ErrCookiePushKeyNotConfigured) {
			fe := newFieldErrors()
			fe.add("key", strings.TrimPrefix(err.Error(), ErrCookiePushKeyInvalid.Error()+": "))
			writeValidationError(w, fe.toResponse())
			return
		}
		writeServerError(w)
		return
	}
	_ = WriteJSON(w, http.StatusOK, h.buildCookiePushKeyResponse(key))
}
