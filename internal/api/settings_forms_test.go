package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// TestSettingsAllSwitchesAndNestedFormsRoundTrip 覆盖设置页全部开关与表单：
//   - 9 个功能开关 on/off 全部可保存并回读（DB 为 JSON 字符串）；
//   - 过滤/合集排除/定时任务/评论/转码/通知(Telegram/邮件) 表单原样持久化且不丢字段；
//   - 表单校验（非法枚举/越界/非法日期）返回 422。
func TestSettingsAllSwitchesAndNestedFormsRoundTrip(t *testing.T) {
	env := newSysTestEnv(t, nil)

	switches := []string{
		"multi_partition_download_enabled", "danmaku_download_enabled", "video_download_enabled",
		"favorite_sync_enabled", "human_readable_name_enabled", "usage_analytics_enabled",
		"transcode_video_enabled", "download_comments_enabled", "telegram_bot_enabled", "mail_enabled",
	}

	// 初始 GET：22 个预设键，包含所有表单默认结构
	rec := env.request(http.MethodGet, "/api/settings", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/settings = %d", rec.Code)
	}
	initial := rec.JSON(t)
	if len(initial) != 23 {
		t.Fatalf("GET keys=%d want 23", len(initial))
	}
	for _, key := range []string{"name_exclude", "size_exclude", "duration_video_exclude", "duration_video_part_exclude",
		"fav_time_exclude", "fav_exclude", "scheduled_tasks", "comment_download_config", "transcode_config", "mail_config"} {
		if _, ok := initial[key]; !ok {
			t.Fatalf("GET 缺少表单键 %s", key)
		}
	}

	buildPayload := func(overrides map[string]any) map[string]any {
		p := fullSettingsPayload()
		p["telegram_bot_enabled"] = "on"
		p["telegram_bot_token"] = "123456:TEST-TOKEN"
		p["telegram_chat_id"] = "987654"
		for k, v := range overrides {
			p[k] = v
		}
		return p
	}

	// 1) 全部开关逐一切换 on/off，验证持久化与回读
	for _, key := range switches {
		for _, val := range []string{"on", "off"} {
			payload := buildPayload(map[string]any{key: val})
			rec = postSettings(t, env, payload, "application/json")
			if rec.Code != http.StatusOK {
				t.Fatalf("POST %s=%s => %d %s", key, val, rec.Code, rec.Body)
			}
			raw := env.queryString(`SELECT value FROM settings WHERE name = ?`, key).String
			wantRaw, _ := json.Marshal(val)
			if raw != string(wantRaw) {
				t.Fatalf("%s 原始 DB 值=%q want %q（必须 JSON 编码）", key, raw, string(wantRaw))
			}
			got := env.request(http.MethodGet, "/api/settings", "", "").JSON(t)
			if got[key] != val {
				t.Fatalf("GET %s=%v want %q", key, got[key], val)
			}
		}
	}

	// 2) 完整表单（含字符串形态 custom_size，覆盖前端未 .number 的输入）
	payload := buildPayload(map[string]any{
		"name_exclude":                map[string]any{"type": "regex", "contains": "", "regex": "^广告"},
		"size_exclude":                map[string]any{"type": "custom", "custom_size": "123"},
		"duration_video_exclude":      map[string]any{"type": "custom", "custom_duration": 45},
		"duration_video_part_exclude": map[string]any{"type": "custom", "custom_duration": 90},
		"fav_time_exclude":            map[string]any{"type": "custom", "custom_date": "2024-01-01"},
		"fav_exclude":                 map[string]any{"enabled": true, "selected": []any{11, 22}},
		"scheduled_tasks": map[string]any{
			"comments_download": map[string]any{"enabled": true, "frequency": "daily", "time": "03:15"},
			"update_fav":        map[string]any{"enabled": false, "frequency": "hourly", "time": "00:00"},
		},
		"comment_download_config": map[string]any{
			"auto_update": false, "percent": 55, "incremental": 30, "limit": 10, "max_videos": 5, "interval": 60, "sleep": 2,
		},
		"transcode_config": map[string]any{"hwaccel": "qsv", "quality": 24, "preset": "fast"},
		"mail_config": map[string]any{
			"host": "smtp.example.com", "port": 587, "username": "mailer", "password": "secret",
			"encryption": "tls", "from_address": "noreply@example.com", "from_name": "Bili-bak", "to": "me@example.com",
		},
	})
	rec = postSettings(t, env, payload, "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST full forms = %d %s", rec.Code, rec.Body)
	}
	got := env.request(http.MethodGet, "/api/settings", "", "").JSON(t)
	assertForm := func(name string, check func(map[string]any)) {
		t.Helper()
		m, ok := got[name].(map[string]any)
		if !ok {
			t.Fatalf("%s 类型=%T", name, got[name])
		}
		check(m)
	}
	assertForm("name_exclude", func(m map[string]any) {
		if m["type"] != "regex" || m["regex"] != "^广告" {
			t.Fatalf("name_exclude=%v", m)
		}
	})
	assertForm("size_exclude", func(m map[string]any) {
		if m["type"] != "custom" || m["custom_size"] != "123" {
			t.Fatalf("size_exclude=%v", m)
		}
	})
	assertForm("duration_video_exclude", func(m map[string]any) {
		if m["type"] != "custom" || m["custom_duration"] != float64(45) {
			t.Fatalf("duration_video_exclude=%v", m)
		}
	})
	assertForm("fav_time_exclude", func(m map[string]any) {
		if m["type"] != "custom" || m["custom_date"] != "2024-01-01" {
			t.Fatalf("fav_time_exclude=%v", m)
		}
	})
	assertForm("fav_exclude", func(m map[string]any) {
		if m["enabled"] != true || len(m["selected"].([]any)) != 2 {
			t.Fatalf("fav_exclude=%v", m)
		}
	})
	assertForm("scheduled_tasks", func(m map[string]any) {
		entry := m["comments_download"].(map[string]any)
		if entry["enabled"] != true || entry["frequency"] != "daily" || entry["time"] != "03:15" {
			t.Fatalf("scheduled_tasks.comments_download=%v", entry)
		}
		fav := m["update_fav"].(map[string]any)
		if fav["enabled"] != false || fav["frequency"] != "hourly" {
			t.Fatalf("scheduled_tasks.update_fav=%v", fav)
		}
	})
	assertForm("comment_download_config", func(m map[string]any) {
		if m["auto_update"] != false || m["percent"] != float64(55) || m["incremental"] != float64(30) ||
			m["limit"] != float64(10) || m["max_videos"] != float64(5) || m["interval"] != float64(60) || m["sleep"] != float64(2) {
			t.Fatalf("comment_download_config=%v", m)
		}
	})
	assertForm("transcode_config", func(m map[string]any) {
		if m["hwaccel"] != "qsv" || m["quality"] != float64(24) || m["preset"] != "fast" {
			t.Fatalf("transcode_config=%v", m)
		}
	})
	assertForm("mail_config", func(m map[string]any) {
		if m["host"] != "smtp.example.com" || m["port"] != float64(587) || m["encryption"] != "tls" ||
			m["from_name"] != "Bili-bak" || m["to"] != "me@example.com" {
			t.Fatalf("mail_config=%v", m)
		}
	})
	if got["telegram_bot_enabled"] != "on" || got["telegram_bot_token"] != "123456:TEST-TOKEN" || got["telegram_chat_id"] != "987654" {
		t.Fatalf("telegram settings not persisted: enabled=%v token=%v chat=%v",
			got["telegram_bot_enabled"], got["telegram_bot_token"], got["telegram_chat_id"])
	}

	// 3) 校验失败分支：非法枚举 / 越界 / 非法日期 / 启用 Telegram 但缺 token
	badCases := []struct {
		name     string
		override map[string]any
		wantKey  string
	}{
		{"bad switch", map[string]any{"video_download_enabled": "maybe"}, "video_download_enabled"},
		{"bad filter enum", map[string]any{"name_exclude": map[string]any{"type": "bogus", "contains": "", "regex": ""}}, "name_exclude.type"},
		{"bad size int", map[string]any{"size_exclude": map[string]any{"type": "custom", "custom_size": "abc"}}, "size_exclude.custom_size"},
		{"bad transcode", map[string]any{"transcode_config": map[string]any{"hwaccel": "vulkan", "quality": 99, "preset": "p9"}}, "transcode_config.hwaccel"},
		{"bad mail email", map[string]any{"mail_config": map[string]any{"host": "smtp", "port": 465, "username": "", "password": "", "encryption": "ssl", "from_address": "not-an-email", "from_name": "x", "to": ""}}, "mail_config.from_address"},
		{"telegram missing token", map[string]any{"telegram_bot_enabled": "on", "telegram_bot_token": "", "telegram_chat_id": ""}, "telegram_bot_token"},
	}
	for _, bc := range badCases {
		rec = postSettings(t, env, buildPayload(bc.override), "application/json")
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: status=%d want 422 body=%s", bc.name, rec.Code, rec.Body)
		}
		if !strings.Contains(string(rec.Body), bc.wantKey) {
			t.Fatalf("%s: 422 应包含 %s, body=%s", bc.name, bc.wantKey, rec.Body)
		}
	}
}
