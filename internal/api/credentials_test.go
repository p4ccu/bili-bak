package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPasswordFingerprintAndVerify(t *testing.T) {
	fp := PasswordFingerprint("hunter2")
	want := sha256Hex("hunter2")[:32]
	if fp != want || len(fp) != 32 {
		t.Errorf("PasswordFingerprint = %q, want %q（sha256 前 32 位 hex）", fp, want)
	}

	dir := t.TempDir()
	file := filepath.Join(dir, "password-login.txt")
	if err := os.WriteFile(file, []byte("  my-secret-pass \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gotFP, err := ReadPasswordFingerprint(file)
	if err != nil || gotFP != PasswordFingerprint("my-secret-pass") {
		t.Errorf("ReadPasswordFingerprint = %q, %v", gotFP, err)
	}
	if !VerifyPasswordFile(file, " my-secret-pass ") {
		t.Error("VerifyPasswordFile 应通过（双方 trim + sha256）")
	}
	if VerifyPasswordFile(file, "wrong-pass") {
		t.Error("错误密码应拒绝")
	}

	empty := filepath.Join(dir, "empty.txt")
	if err := os.WriteFile(empty, []byte("  \n\t"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPasswordFingerprint(empty); !errors.Is(err, ErrPasswordNotConfigured) {
		t.Errorf("空密码文件应返回 ErrPasswordNotConfigured, got %v", err)
	}
	if _, err := ReadPasswordFingerprint(filepath.Join(dir, "missing.txt")); err == nil {
		t.Error("缺失密码文件应返回错误")
	}
	if VerifyPasswordFile(empty, "anything") {
		t.Error("空密码文件校验必须失败")
	}
}

func TestAPIKeyExtractionAndVerification(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "api-key.txt")
	key := "abcDEF123-_key-0123456789"
	if err := os.WriteFile(file, []byte("  "+key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if !VerifyAPIKeyFile(file, key) {
		t.Error("正确 API Key 应通过")
	}
	if VerifyAPIKeyFile(file, "") || VerifyAPIKeyFile(file, key+"x") {
		t.Error("空/错误 API Key 应拒绝")
	}
	empty := filepath.Join(dir, "empty-key.txt")
	if err := os.WriteFile(empty, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if VerifyAPIKeyFile(empty, "") || VerifyAPIKeyFile(empty, key) {
		t.Error("空密钥文件必须恒拒绝")
	}
	if _, err := ReadAPIKey(empty); !errors.Is(err, ErrAPIKeyNotConfigured) {
		t.Errorf("空密钥文件应返回 ErrAPIKeyNotConfigured, got %v", err)
	}

	// 提取顺序：X-API-Key → Authorization Bearer → query apikey → form apikey
	r := httptest.NewRequest(http.MethodGet, "/api/cookie/exist?apikey=qkey", nil)
	r.Header.Set("X-API-Key", "hkey")
	r.Header.Set("Authorization", "Bearer bkey")
	if got := ExtractAPIKey(r); got != "hkey" {
		t.Errorf("优先 X-API-Key，got %q", got)
	}

	r = httptest.NewRequest(http.MethodGet, "/api/cookie/exist?apikey=qkey", nil)
	r.Header.Set("Authorization", "Bearer bkey")
	if got := ExtractAPIKey(r); got != "bkey" {
		t.Errorf("次选 Bearer，got %q", got)
	}
	r = httptest.NewRequest(http.MethodGet, "/api/cookie/exist", nil)
	r.Header.Set("Authorization", "bearer lower-key")
	if got := ExtractAPIKey(r); got != "lower-key" {
		t.Errorf("Bearer 大小写不敏感，got %q", got)
	}

	r = httptest.NewRequest(http.MethodGet, "/api/cookie/exist?apikey=qkey", nil)
	if got := ExtractAPIKey(r); got != "qkey" {
		t.Errorf("再次 query apikey，got %q", got)
	}

	r = httptest.NewRequest(http.MethodPost, "/api/cookie/upload", strings.NewReader("apikey=fkey"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if got := ExtractAPIKey(r); got != "fkey" {
		t.Errorf("表单 apikey，got %q", got)
	}

	r = httptest.NewRequest(http.MethodGet, "/api/cookie/exist", nil)
	if got := ExtractAPIKey(r); got != "" {
		t.Errorf("无条件时应为空，got %q", got)
	}
	if got := ExtractAPIKey(nil); got != "" {
		t.Errorf("nil request 应返回空，got %q", got)
	}
}
