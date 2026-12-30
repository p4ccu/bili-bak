package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/p4ccu/bili-bak/internal/config"
)

func fullSettingsPayload() map[string]any {
	return map[string]any{
		"multi_partition_download_enabled": "on",
		"danmaku_download_enabled":         "on",
		"video_download_enabled":           "on",
		"favorite_sync_enabled":            "off",
		"human_readable_name_enabled":      "on",
		"usage_analytics_enabled":          "off",
		"transcode_video_enabled":          "on",
		"download_comments_enabled":        "on",
		"name_exclude":                     map[string]any{"contains": "测试", "regex": "", "type": "contains"},
		"size_exclude":                     map[string]any{"custom_size": 1024, "type": "custom"},
		"duration_video_exclude":           map[string]any{"custom_duration": 45, "type": "custom"},
		"duration_video_part_exclude":      map[string]any{"custom_duration": 0, "type": "off"},
		"fav_time_exclude":                 map[string]any{"custom_date": "2024-01-01", "type": "custom"},
		"fav_exclude":                      map[string]any{"enabled": true, "selected": []any{1, 2}},
		"telegram_bot_api_url":             "https://api.telegram.org",
		"telegram_bot_enabled":             "off",
		"telegram_bot_token":               "",
		"telegram_chat_id":                 "",
		"scheduled_tasks": map[string]any{
			"comments_download": map[string]any{"enabled": false, "frequency": "daily", "time": "03:15"},
		},
		"comment_download_config": map[string]any{
			"auto_update": true, "percent": 5, "incremental": 30, "limit": 0, "max_videos": 0, "interval": 0, "sleep": 0,
		},
		"transcode_config": map[string]any{"hwaccel": "cpu", "quality": 24, "preset": "fast"},
		"mail_config": map[string]any{
			"host": "smtp.example.com", "port": 465, "username": "u", "password": "p",
			"encryption": "ssl", "from_address": "noreply@example.com", "from_name": "mybili", "to": "me@example.com",
		},
	}
}

func postSettings(t *testing.T, env *sysTestEnv, payload map[string]any, contentType string) *httptestResponse {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return env.request(http.MethodPost, "/api/settings", contentType, string(body))
}

func TestSettingsGetSaveAndValidation(t *testing.T) {
	env := newSysTestEnv(t, nil)

	rec := env.request(http.MethodGet, "/api/settings", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/settings = %d %s", rec.Code, rec.Body)
	}
	got := rec.JSON(t)
	if len(got) != 23 {
		t.Errorf("GET /api/settings keys = %d, want 23", len(got))
	}
	if _, ok := got["cookies_content"]; ok {
		t.Error("GET /api/settings 不应返回 cookies_content")
	}
	if _, ok := got["installed_datetime"]; ok {
		t.Error("GET /api/settings 不应返回 installed_datetime")
	}
	if got["favorite_sync_enabled"] != "on" {
		t.Errorf("默认 favorite_sync_enabled = %v", got["favorite_sync_enabled"])
	}

	payload := fullSettingsPayload()
	rec = postSettings(t, env, payload, "text/plain;charset=UTF-8")
	if rec.Code != http.StatusOK || !strings.Contains(string(rec.Body), "Settings saved successfully") {
		t.Fatalf("POST /api/settings = %d %s", rec.Code, rec.Body)
	}
	// DB 值必须是 JSON 文本（字符串带双引号）
	rawEnabled := env.queryString(`SELECT value FROM settings WHERE name = ?`, "favorite_sync_enabled").String
	if rawEnabled != `"off"` {
		t.Errorf("favorite_sync_enabled DB value = %q, want \"off\"", rawEnabled)
	}
	rawMail := env.queryString(`SELECT value FROM settings WHERE name = ?`, "mail_config").String
	var mail map[string]any
	if err := json.Unmarshal([]byte(rawMail), &mail); err != nil || mail["host"] != "smtp.example.com" {
		t.Errorf("mail_config DB value = %q err=%v", rawMail, err)
	}
	rec = env.request(http.MethodGet, "/api/settings", "", "")
	got = rec.JSON(t)
	if got["favorite_sync_enabled"] != "off" {
		t.Errorf("保存后 favorite_sync_enabled = %v", got["favorite_sync_enabled"])
	}

	// 缺少必填字段 → 422 errors
	rec = env.request(http.MethodPost, "/api/settings", "application/json", `{"favorite_sync_enabled":"on"}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("缺字段 POST = %d %s", rec.Code, rec.Body)
	}
	errBody := rec.JSON(t)
	errs, _ := errBody["errors"].(map[string]any)
	if errs == nil || errs["multi_partition_download_enabled"] == nil {
		t.Errorf("422 errors 缺少字段: %v", errBody)
	}

	// 只读开关 403
	t.Setenv("BILIBILI_SETTING_READ_ONLY", "1")
	rec = postSettings(t, env, payload, "application/json")
	if rec.Code != http.StatusForbidden {
		t.Errorf("只读 POST /api/settings = %d, want 403", rec.Code)
	}
	t.Setenv("BILIBILI_SETTING_READ_ONLY", "")

	// 安全状态默认关闭
	rec = env.request(http.MethodGet, "/api/settings/security/status", "", "")
	sec := rec.JSON(t)
	if sec["password_login_enabled"] != false || sec["sso_enabled"] != false {
		t.Errorf("security status = %v", sec)
	}
}

func TestCookieEndpointsAndUpload(t *testing.T) {
	env := newSysTestEnv(t, nil)
	rec := env.request(http.MethodGet, "/api/cookie/exist", "", "")
	if rec.Code != http.StatusOK || rec.JSON(t)["exist"] != false {
		t.Errorf("初始 exist = %d %s", rec.Code, rec.Body)
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", "cookie.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write([]byte("not-a-valid-netscape-cookie\n"))
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/cookie/upload", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec = doSysRequest(t, env.router, req.Method, req.URL.String(), "", "")
	_ = rec
	// 直接发送 multipart 请求（doSysRequest 无法带 body，改用 recorder）
	recorder := httptest.NewRecorder()
	env.router.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("upload = %d %s", recorder.Code, recorder.Body.String())
	}
	up := httptestResponse{Code: recorder.Code, Header: recorder.Header(), Body: recorder.Body.Bytes()}
	upJSON := up.JSON(t)
	if upJSON["success"] != true || upJSON["valid"] != false {
		t.Errorf("upload body = %v", upJSON)
	}
	raw := env.queryString(`SELECT value FROM settings WHERE name = ?`, "cookies_content").String
	var text string
	if err := json.Unmarshal([]byte(raw), &text); err != nil || !strings.Contains(text, "not-a-valid") {
		t.Errorf("cookies_content DB value = %q err=%v", raw, err)
	}
	rec = env.request(http.MethodGet, "/api/cookie/exist", "", "")
	if rec.JSON(t)["exist"] != true {
		t.Errorf("上传后 exist = %v", rec.JSON(t))
	}
	rec = env.request(http.MethodGet, "/api/cookie/status", "", "")
	if rec.Code != http.StatusOK || rec.JSON(t)["logged"] != false {
		t.Errorf("status = %d %s", rec.Code, rec.Body)
	}
}

func TestPasswordChangeAndAPIKeyEndpoints(t *testing.T) {
	pwPath := ""
	env := newSysTestEnv(t, func(cfg *config.Config) {
		cfg.PasswordLoginEnabled = true
		cfg.PasswordLoginBasePath = "/pw"
	})
	pwPath = env.cfg.PasswordLoginFile
	if err := os.WriteFile(pwPath, []byte("old-password\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	rec := env.requestAuthed(http.MethodGet, "/api/settings/api-key", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET api-key = %d %s", rec.Code, rec.Body)
	}
	body := rec.JSON(t)
	key, _ := body["api_key"].(string)
	if len(key) != 43 {
		t.Errorf("api_key 长度 = %d, want 43", len(key))
	}
	if file, _ := body["file"].(string); file == "" || !filepath.IsAbs(file) {
		t.Errorf("api-key file = %v, want 绝对路径", body["file"])
	}
	if info, err := os.Stat(env.cfg.APIKeyFile); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("api-key 文件权限 err=%v mode=%v", err, info)
	}
	rec = env.requestAuthed(http.MethodPost, "/api/settings/api-key/rotate", "application/json", `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("rotate = %d %s", rec.Code, rec.Body)
	}
	newKey, _ := rec.JSON(t)["api_key"].(string)
	if newKey == "" || newKey == key || len(newKey) != 43 {
		t.Errorf("rotate 后 key = %q (old=%q)", newKey, key)
	}

	// 密码修改校验
	rec = env.requestAuthed(http.MethodPost, "/api/settings/password-login", "application/json",
		`{"current_password":"old-password","new_password":"new-password","new_password_confirmation":"new-password"}`)
	if rec.Code != http.StatusOK || !strings.Contains(string(rec.Body), "密码已修改") {
		t.Fatalf("password-login = %d %s", rec.Code, rec.Body)
	}
	if !VerifyPasswordFile(pwPath, "new-password") || VerifyPasswordFile(pwPath, "old-password") {
		t.Error("密码文件未更新")
	}
	rec = env.requestAuthed(http.MethodPost, "/api/settings/password-login", "application/json",
		`{"current_password":"wrong","new_password":"new-password","new_password_confirmation":"new-password"}`)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(string(rec.Body), "当前密码不正确") {
		t.Errorf("错误当前密码 = %d %s", rec.Code, rec.Body)
	}
	rec = env.requestAuthed(http.MethodPost, "/api/settings/password-login", "application/json",
		`{"current_password":"new-password","new_password":"short","new_password_confirmation":"short"}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("短密码 = %d %s", rec.Code, rec.Body)
	}
}

func TestAPIKeyEndpointsDisabled404(t *testing.T) {
	env := newSysTestEnv(t, nil)
	if rec := env.request(http.MethodGet, "/api/settings/api-key", "", ""); rec.Code != http.StatusNotFound {
		t.Errorf("禁用时 GET api-key = %d, want 404", rec.Code)
	}
	if rec := env.request(http.MethodPost, "/api/settings/api-key/rotate", "application/json", `{}`); rec.Code != http.StatusNotFound {
		t.Errorf("禁用时 rotate = %d, want 404", rec.Code)
	}
}
