package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"strings"
)

// ErrPasswordNotConfigured 表示密码文件缺失或内容为空。
var ErrPasswordNotConfigured = errors.New("密码文件为空或不可读")

// PasswordFingerprint 返回票据 pwd 指纹：substr(sha256(stored), 0, 32)（小写 hex 前 32 位）。
func PasswordFingerprint(password string) string {
	sum := sha256.Sum256([]byte(password))
	return hex.EncodeToString(sum[:])[:32]
}

// ReadPasswordFingerprint 读取密码文件（trim 后）并返回指纹。
// 文件缺失/空文件返回错误（门禁对 sub=password 票据按拒绝处理）。
func ReadPasswordFingerprint(file string) (string, error) {
	if strings.TrimSpace(file) == "" {
		return "", ErrPasswordNotConfigured
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	stored := strings.TrimSpace(string(data))
	if stored == "" {
		return "", ErrPasswordNotConfigured
	}
	return PasswordFingerprint(stored), nil
}

// VerifyPasswordFile 复刻 PasswordLoginService::verify：
// 读取文件 trim 后与 trim 后的输入分别做 sha256，常量时间比较。
func VerifyPasswordFile(file, input string) bool {
	if strings.TrimSpace(file) == "" {
		return false
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	stored := strings.TrimSpace(string(data))
	if stored == "" {
		return false
	}
	want := sha256Hex(stored)
	got := sha256Hex(strings.TrimSpace(input))
	return subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// ErrAPIKeyNotConfigured 表示 API Key 文件缺失或为空。
var ErrAPIKeyNotConfigured = errors.New("API Key 文件为空或不可读")

// ReadAPIKey 读取 API Key 文件（trim 空白/换行）。
func ReadAPIKey(file string) (string, error) {
	if strings.TrimSpace(file) == "" {
		return "", ErrAPIKeyNotConfigured
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	key := strings.TrimSpace(string(data))
	if key == "" {
		return "", ErrAPIKeyNotConfigured
	}
	return key, nil
}

// VerifyAPIKeyFile 校验候选 API Key：SHA-256 后常量时间比较；空候选/空文件恒拒绝。
func VerifyAPIKeyFile(file, candidate string) bool {
	candidate = strings.TrimSpace(candidate)
	if candidate == "" || strings.TrimSpace(file) == "" {
		return false
	}
	stored, err := ReadAPIKey(file)
	if err != nil || stored == "" {
		return false
	}
	want := sha256Hex(stored)
	got := sha256Hex(candidate)
	return subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1
}

// ExtractAPIKey 按旧版 ApiKeyService 顺序提取：
// X-API-Key 头 → Authorization: Bearer <key> → 请求参数 apikey（query 或表单）。
// 仅 api/cookie* 路径会在门禁中接受该 Key。
func ExtractAPIKey(r *http.Request) string {
	if r == nil {
		return ""
	}
	if v := strings.TrimSpace(r.Header.Get("X-API-Key")); v != "" {
		return v
	}
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); auth != "" {
		if len(auth) >= 7 && strings.EqualFold(auth[:7], "Bearer ") {
			if v := strings.TrimSpace(auth[7:]); v != "" {
				return v
			}
		}
	}
	if v := strings.TrimSpace(r.URL.Query().Get("apikey")); v != "" {
		return v
	}
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "application/x-www-form-urlencoded") || strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseForm(); err == nil {
			if v := strings.TrimSpace(r.PostFormValue("apikey")); v != "" {
				return v
			}
		}
	}
	return ""
}
