package api

import (
	"encoding/json"
	"errors"
	"math"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

func settingsBasePayload() map[string]any {
	return map[string]any{
		"multi_partition_download_enabled": "on",
		"danmaku_download_enabled":         "on",
		"video_download_enabled":           "on",
		"favorite_sync_enabled":            "on",
		"human_readable_name_enabled":      "on",
		"usage_analytics_enabled":          "off",
		"transcode_video_enabled":          "off",
		"download_comments_enabled":        "on",
		"telegram_bot_enabled":             "off",
		"name_exclude":                     map[string]any{"type": "off"},
		"size_exclude":                     map[string]any{"type": "off"},
		"duration_video_exclude":           map[string]any{"type": "off"},
		"duration_video_part_exclude":      map[string]any{"type": "off"},
		"fav_time_exclude":                 map[string]any{"type": "off"},
		"fav_exclude":                      map[string]any{"enabled": false, "selected": []any{}},
	}
}

func settingsClonePayload(t *testing.T, payload map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func settingsRawFromPayload(t *testing.T, payload map[string]any) map[string]json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func settingsRunValidate(t *testing.T, payload map[string]any) (map[string]any, *validationErrorResponse) {
	t.Helper()
	return validateSettingsPayload(settingsRawFromPayload(t, payload))
}

func settingsRunValidateExpectErr(t *testing.T, payload map[string]any) *validationErrorResponse {
	t.Helper()
	_, verr := settingsRunValidate(t, payload)
	if verr == nil {
		t.Fatal("期望校验失败，实际通过")
	}
	if verr.Message == "" {
		t.Fatal("validation message 为空")
	}
	return verr
}

func settingsRequireError(t *testing.T, name string, payload map[string]any, field string) *validationErrorResponse {
	t.Helper()
	_, verr := settingsRunValidate(t, payload)
	if verr == nil {
		t.Fatalf("%s: 期望校验失败（%s），实际通过", name, field)
	}
	if field != "" {
		if _, ok := verr.Errors[field]; !ok {
			t.Fatalf("%s: 缺少字段错误 %q，errors=%v", name, field, verr.Errors)
		}
	}
	if verr.Message == "" {
		t.Fatalf("%s: validation message 为空", name)
	}
	return verr
}

func TestValidateSettingsPayloadBaseAndUnknownKeysIgnored(t *testing.T) {
	base := settingsBasePayload()
	values, verr := settingsRunValidate(t, base)
	if verr != nil {
		t.Fatalf("基础合法 payload 校验失败: %+v", verr)
	}
	if len(values) != 15 {
		t.Fatalf("values 顶层键数=%d, want 15: %+v", len(values), values)
	}
	for _, key := range []string{"video_download_enabled", "name_exclude", "fav_exclude"} {
		if _, ok := values[key]; !ok {
			t.Errorf("values 缺少 %s", key)
		}
	}

	// 未知 key（含路径穿越/控制字符/畸形 JSON 值）不得进入 values，也不应引发错误。
	raw := settingsRawFromPayload(t, base)
	raw["../../etc/passwd"] = json.RawMessage(`"root:x:0:0"`)
	raw["name_exclude/../escape"] = json.RawMessage(`{"type":"off"}`)
	raw["bad\u0000key"] = json.RawMessage(`{"a":1}`)
	raw["malformed_unknown"] = json.RawMessage(`{not-json`)
	values, verr = validateSettingsPayload(raw)
	if verr != nil {
		t.Fatalf("未知 key 不应触发校验失败: %+v", verr)
	}
	if len(values) != 15 {
		t.Fatalf("未知 key 不应写入 values: len=%d vals=%v", len(values), values)
	}
	for _, bad := range []string{"../../etc/passwd", "name_exclude/../escape", "bad\u0000key", "malformed_unknown"} {
		if _, ok := values[bad]; ok {
			t.Errorf("未知 key %q 不应进入 values", bad)
		}
	}

	// 已知 key 的畸形 JSON 退化为字符串，命中 switch 校验（不得静默通过）。
	raw = settingsRawFromPayload(t, base)
	raw["video_download_enabled"] = json.RawMessage(`{bad`)
	_, verr = validateSettingsPayload(raw)
	if verr == nil {
		t.Fatal("已知 switch key 畸形 JSON 应校验失败")
	}
	if _, ok := verr.Errors["video_download_enabled"]; !ok {
		t.Fatalf("畸形 switch 错误字段缺失: %+v", verr.Errors)
	}

	// 多个错误时 message 汇聚 (and N more errors)，errors 保留全部字段。
	broken := settingsBasePayload()
	delete(broken, "video_download_enabled")
	delete(broken, "multi_partition_download_enabled")
	delete(broken, "name_exclude")
	verr = settingsRequireError(t, "multi-errors", broken, "video_download_enabled")
	if len(verr.Errors) < 3 || !containsSubstring(verr.Message, "(and ") {
		t.Fatalf("多错误汇总异常: message=%q errors=%v", verr.Message, verr.Errors)
	}
}

func containsSubstring(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestValidateSettingsSwitchKeysAndTelegramFields(t *testing.T) {
	switchKeys := []string{
		"multi_partition_download_enabled", "danmaku_download_enabled", "video_download_enabled",
		"favorite_sync_enabled", "human_readable_name_enabled", "usage_analytics_enabled",
		"transcode_video_enabled", "download_comments_enabled",
	}
	for _, key := range switchKeys {
		t.Run(key, func(t *testing.T) {
			for _, bad := range []any{nil, "", true, false, float64(1), "ON", "on ", "off\n", "invalid"} {
				p := settingsClonePayload(t, settingsBasePayload())
				if bad == nil {
					delete(p, key)
				} else {
					p[key] = bad
				}
				settingsRequireError(t, key, p, key)
			}
			for _, good := range []string{"on", "off"} {
				p := settingsClonePayload(t, settingsBasePayload())
				p[key] = good
				if _, verr := settingsRunValidate(t, p); verr != nil {
					t.Fatalf("%s=%q 应通过: %+v", key, good, verr)
				}
			}
		})
	}

	on := settingsClonePayload(t, settingsBasePayload())
	on["telegram_bot_enabled"] = "1"
	settingsRequireError(t, "telegram-enabled-invalid", on, "telegram_bot_enabled")
	on["telegram_bot_enabled"] = "on"
	verr := settingsRequireError(t, "telegram-on-missing", on, "telegram_bot_token")
	if _, ok := verr.Errors["telegram_chat_id"]; !ok {
		t.Fatalf("telegram 开启缺 chat_id 错误缺失: %+v", verr.Errors)
	}
	on["telegram_bot_token"] = 123
	on["telegram_chat_id"] = []any{"x"}
	verr = settingsRunValidateExpectErr(t, on)
	if _, ok := verr.Errors["telegram_bot_token"]; !ok {
		t.Errorf("token 非字符串错误缺失: %+v", verr.Errors)
	}
	if _, ok := verr.Errors["telegram_chat_id"]; !ok {
		t.Errorf("chat_id 非字符串错误缺失: %+v", verr.Errors)
	}
	on["telegram_bot_token"] = "token"
	on["telegram_chat_id"] = "chat"
	on["telegram_bot_api_url"] = "https://example.com"
	values, verr := settingsRunValidate(t, on)
	if verr != nil || values["telegram_bot_token"] != "token" || values["telegram_bot_api_url"] != "https://example.com" {
		t.Fatalf("telegram 开启合法值失败: values=%v err=%+v", values, verr)
	}
	on["telegram_bot_api_url"] = 42
	settingsRequireError(t, "telegram-api-url-type", on, "telegram_bot_api_url")

	off := settingsClonePayload(t, settingsBasePayload())
	off["telegram_bot_token"] = ""
	off["telegram_chat_id"] = nil
	off["telegram_bot_api_url"] = nil
	if _, verr := settingsRunValidate(t, off); verr != nil {
		t.Fatalf("telegram 关闭时空 token/chat 应通过: %+v", verr)
	}
	off["telegram_bot_token"] = 7
	settingsRequireError(t, "telegram-off-token-type", off, "telegram_bot_token")
}

func settingsCloneMap(t *testing.T, m map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestValidateSettingsExcludeObjectBasics(t *testing.T) {
	objectKeys := []string{"name_exclude", "size_exclude", "duration_video_exclude", "duration_video_part_exclude", "fav_time_exclude", "fav_exclude"}
	for _, key := range objectKeys {
		for _, variant := range []string{"missing", "nil", "string", "array"} {
			p := settingsClonePayload(t, settingsBasePayload())
			switch variant {
			case "missing":
				delete(p, key)
			case "nil":
				p[key] = nil
			case "string":
				p[key] = "off"
			case "array":
				p[key] = []any{}
			}
			settingsRequireError(t, key+"-"+variant, p, key)
		}
	}
	for _, key := range []string{"name_exclude", "size_exclude", "duration_video_exclude", "duration_video_part_exclude", "fav_time_exclude"} {
		for _, badType := range []any{nil, "", 12, "bogus"} {
			p := settingsClonePayload(t, settingsBasePayload())
			obj := settingsCloneMap(t, p[key].(map[string]any))
			if badType == nil {
				delete(obj, "type")
			} else {
				obj["type"] = badType
			}
			p[key] = obj
			settingsRequireError(t, key+"-type", p, key+".type")
		}
	}
}

func TestValidateSettingsNameSizeDurationRules(t *testing.T) {
	p := settingsClonePayload(t, settingsBasePayload())
	p["name_exclude"] = map[string]any{"type": "contains"}
	settingsRequireError(t, "name-contains-missing", p, "name_exclude.contains")
	p["name_exclude"] = map[string]any{"type": "contains", "contains": 42}
	settingsRequireError(t, "name-contains-type", p, "name_exclude.contains")
	p["name_exclude"] = map[string]any{"type": "regex"}
	settingsRequireError(t, "name-regex-missing", p, "name_exclude.regex")
	p["name_exclude"] = map[string]any{"type": "regex", "regex": ""}
	settingsRequireError(t, "name-regex-empty", p, "name_exclude.regex")
	p["name_exclude"] = map[string]any{"type": "regex", "regex": "..\\..\\etc\\passwd"}
	if _, verr := settingsRunValidate(t, p); verr != nil {
		t.Fatalf("regex 字符串仅做类型校验，应通过: %+v", verr)
	}
	p["name_exclude"] = map[string]any{"type": "off", "contains": 42}
	settingsRequireError(t, "name-off-contains-type", p, "name_exclude.contains")

	for _, good := range []map[string]any{
		{"type": "1GB"}, {"type": "2GB"}, {"type": "off"},
		{"type": "custom", "custom_size": 2048}, {"type": "custom", "custom_size": "512"},
	} {
		p = settingsClonePayload(t, settingsBasePayload())
		p["size_exclude"] = good
		if _, verr := settingsRunValidate(t, p); verr != nil {
			t.Fatalf("size_exclude=%v 应通过: %+v", good, verr)
		}
	}
	p["size_exclude"] = map[string]any{"type": "custom"}
	settingsRequireError(t, "size-custom-missing", p, "size_exclude.custom_size")
	for _, bad := range []any{1.5, "abc", true, []any{}} {
		p["size_exclude"] = map[string]any{"type": "custom", "custom_size": bad}
		settingsRequireError(t, "size-custom-bad", p, "size_exclude.custom_size")
	}

	for _, key := range []string{"duration_video_exclude", "duration_video_part_exclude"} {
		p = settingsClonePayload(t, settingsBasePayload())
		p[key] = map[string]any{"type": "120min"}
		if _, verr := settingsRunValidate(t, p); verr != nil {
			t.Fatalf("%s=120min 应通过: %+v", key, verr)
		}
		p[key] = map[string]any{"type": "custom"}
		settingsRequireError(t, key+"-custom-missing", p, key+".custom_duration")
		p[key] = map[string]any{"type": "custom", "custom_duration": 30.5}
		settingsRequireError(t, key+"-custom-float", p, key+".custom_duration")
		p[key] = map[string]any{"type": "custom", "custom_duration": "7200"}
		if _, verr := settingsRunValidate(t, p); verr != nil {
			t.Fatalf("%s custom_duration 字符串整数应通过: %+v", key, verr)
		}
	}
}

func TestValidateSettingsFavTimeAndFavExcludeRules(t *testing.T) {
	p := settingsClonePayload(t, settingsBasePayload())
	p["fav_time_exclude"] = map[string]any{"type": "custom"}
	settingsRequireError(t, "favtime-custom-missing", p, "fav_time_exclude.custom_date")
	for _, badDate := range []any{12, "2024-1-1", "2024/01/01", "20240101", "2024-01-01 "} {
		p["fav_time_exclude"] = map[string]any{"type": "custom", "custom_date": badDate}
		settingsRequireError(t, "favtime-custom-baddate", p, "fav_time_exclude.custom_date")
	}
	p["fav_time_exclude"] = map[string]any{"type": "custom", "custom_date": "2024-02-29"}
	if _, verr := settingsRunValidate(t, p); verr != nil {
		t.Fatalf("fav_time_exclude 合法日期应通过: %+v", verr)
	}
	p["fav_time_exclude"] = map[string]any{"type": "off", "custom_date": "bad-date"}
	settingsRequireError(t, "favtime-off-baddate", p, "fav_time_exclude.custom_date")

	p = settingsClonePayload(t, settingsBasePayload())
	for _, enabled := range []any{true, false, "1", "0", float64(1), float64(0), 1, 0} {
		p["fav_exclude"] = map[string]any{"enabled": enabled, "selected": []any{1}}
		if _, verr := settingsRunValidate(t, p); verr != nil {
			t.Fatalf("fav_exclude enabled=%#v 应通过: %+v", enabled, verr)
		}
	}
	for _, badEnabled := range []any{nil, "", "yes", "true", float64(2), 2} {
		obj := map[string]any{"selected": []any{}}
		if badEnabled != nil {
			obj["enabled"] = badEnabled
		}
		p["fav_exclude"] = obj
		settingsRequireError(t, "fav-exclude-enabled", p, "fav_exclude.enabled")
	}
	p["fav_exclude"] = map[string]any{"enabled": true}
	settingsRequireError(t, "fav-enabled-empty-missing", p, "fav_exclude.selected")
	p["fav_exclude"] = map[string]any{"enabled": "1", "selected": []any{}}
	settingsRequireError(t, "fav-enabled-empty", p, "fav_exclude.selected")
	p["fav_exclude"] = map[string]any{"enabled": false, "selected": "x"}
	settingsRequireError(t, "fav-selected-not-array", p, "fav_exclude.selected")
	p["fav_exclude"] = map[string]any{"enabled": false}
	if _, verr := settingsRunValidate(t, p); verr != nil {
		t.Fatalf("fav_exclude disabled 且无 selected 应通过: %+v", verr)
	}
}

func TestValidateSettingsScheduledTasksAndCommentConfig(t *testing.T) {
	p := settingsClonePayload(t, settingsBasePayload())
	p["scheduled_tasks"] = "not-an-array"
	settingsRequireError(t, "sched-scalar", p, "scheduled_tasks")
	p["scheduled_tasks"] = []any{}
	if _, verr := settingsRunValidate(t, p); verr != nil {
		t.Fatalf("scheduled_tasks 数组应通过: %+v", verr)
	}
	p["scheduled_tasks"] = map[string]any{
		"t-str":       "not-map",
		"t-array":     []any{1},
		"t-nil":       nil,
		"t-bad-en":    map[string]any{"enabled": "yes"},
		"t-bad-freq":  map[string]any{"frequency": "always"},
		"t-bad-freq2": map[string]any{"frequency": 123},
		"t-bad-time":  map[string]any{"time": "24:00"},
		"t-bad-time2": map[string]any{"time": "9:00"},
		"t-bad-time3": map[string]any{"time": 930},
	}
	verr := settingsRunValidateExpectErr(t, p)
	wantFields := []string{
		"scheduled_tasks.t-str", "scheduled_tasks.t-array", "scheduled_tasks.t-bad-en.enabled",
		"scheduled_tasks.t-bad-freq.frequency", "scheduled_tasks.t-bad-freq2.frequency",
		"scheduled_tasks.t-bad-time.time", "scheduled_tasks.t-bad-time2.time", "scheduled_tasks.t-bad-time3.time",
	}
	for _, field := range wantFields {
		if _, ok := verr.Errors[field]; !ok {
			t.Errorf("scheduled_tasks 缺少错误字段 %s: %v", field, verr.Errors)
		}
	}
	if _, ok := verr.Errors["scheduled_tasks.t-nil"]; ok {
		t.Errorf("nil 任务项不应报错: %v", verr.Errors)
	}
	p["scheduled_tasks"] = map[string]any{
		"comments_download": map[string]any{"enabled": "1", "frequency": "everyMinute", "time": "00:00"},
		"database_vacuum":   map[string]any{"enabled": 0, "frequency": "weekly", "time": "23:59"},
		"unknown_path/../":  map[string]any{"enabled": true, "frequency": "daily", "time": "05:45"},
	}
	if _, verr := settingsRunValidate(t, p); verr != nil {
		t.Fatalf("合法 scheduled_tasks 应通过: %+v", verr)
	}

	p = settingsClonePayload(t, settingsBasePayload())
	p["comment_download_config"] = "not-an-array"
	settingsRequireError(t, "commentcfg-scalar", p, "comment_download_config")
	p["comment_download_config"] = []any{}
	if _, verr := settingsRunValidate(t, p); verr != nil {
		t.Fatalf("comment_download_config 数组应通过: %+v", verr)
	}
	p["comment_download_config"] = map[string]any{"auto_update": "yes"}
	settingsRequireError(t, "commentcfg-auto-bad", p, "comment_download_config.auto_update")
	p["comment_download_config"] = map[string]any{"auto_update": 2}
	settingsRequireError(t, "commentcfg-auto-bad2", p, "comment_download_config.auto_update")
	for _, goodBool := range []any{true, false, 1, 0, "1", "0"} {
		p["comment_download_config"] = map[string]any{"auto_update": goodBool}
		if _, verr := settingsRunValidate(t, p); verr != nil {
			t.Fatalf("auto_update=%#v 应通过: %+v", goodBool, verr)
		}
	}

	limits := []struct {
		field string
		min   int
		max   int
	}{
		{"percent", 1, 100}, {"incremental", 0, 1000}, {"limit", 0, 20000},
		{"max_videos", 0, 5000}, {"interval", 0, 3600}, {"sleep", 0, 60},
	}
	for _, lim := range limits {
		key := "comment_download_config." + lim.field
		for _, bad := range []int{lim.min - 1, lim.max + 1} {
			p["comment_download_config"] = map[string]any{lim.field: bad}
			settingsRequireError(t, lim.field+"-range", p, key)
		}
		for _, good := range []int{lim.min, lim.max} {
			p["comment_download_config"] = map[string]any{lim.field: good}
			if _, verr := settingsRunValidate(t, p); verr != nil {
				t.Fatalf("%s=%d 应通过: %+v", lim.field, good, verr)
			}
		}
		for _, bad := range []any{1.5, "abc", true, []any{}} {
			p["comment_download_config"] = map[string]any{lim.field: bad}
			settingsRequireError(t, lim.field+"-type", p, key)
		}
		p["comment_download_config"] = map[string]any{lim.field: strconv.Itoa(lim.max)}
		if _, verr := settingsRunValidate(t, p); verr != nil {
			t.Fatalf("%s 字符串整数应通过: %+v", lim.field, verr)
		}
		for _, skip := range []any{nil, ""} {
			p["comment_download_config"] = map[string]any{lim.field: skip}
			if _, verr := settingsRunValidate(t, p); verr != nil {
				t.Fatalf("%s=%#v 应跳过校验: %+v", lim.field, skip, verr)
			}
		}
	}
	p["comment_download_config"] = map[string]any{"limit": 0, "max_videos": 0, "interval": 0, "sleep": 0, "incremental": 0}
	if _, verr := settingsRunValidate(t, p); verr != nil {
		t.Fatalf("零值可空字段应通过: %+v", verr)
	}
}

func TestValidateSettingsTranscodeAndMailConfig(t *testing.T) {
	p := settingsClonePayload(t, settingsBasePayload())
	p["transcode_config"] = "not-an-array"
	settingsRequireError(t, "transcode-scalar", p, "transcode_config")
	p["transcode_config"] = []any{}
	if _, verr := settingsRunValidate(t, p); verr != nil {
		t.Fatalf("transcode_config 数组应通过: %+v", verr)
	}
	for _, good := range []map[string]any{
		{"hwaccel": "auto", "quality": 0, "preset": "p1"},
		{"hwaccel": "cpu", "quality": 51, "preset": "ultrafast"},
		{"hwaccel": "cuda", "quality": 23, "preset": "p7"},
		{"hwaccel": "qsv", "quality": "23", "preset": "medium"},
		{"hwaccel": "", "quality": nil, "preset": ""},
	} {
		p["transcode_config"] = good
		if _, verr := settingsRunValidate(t, p); verr != nil {
			t.Fatalf("transcode_config=%v 应通过: %+v", good, verr)
		}
	}
	p["transcode_config"] = map[string]any{"hwaccel": "vulkan"}
	settingsRequireError(t, "transcode-hwaccel-bad", p, "transcode_config.hwaccel")
	p["transcode_config"] = map[string]any{"hwaccel": 1}
	settingsRequireError(t, "transcode-hwaccel-type", p, "transcode_config.hwaccel")
	p["transcode_config"] = map[string]any{"preset": "p8"}
	settingsRequireError(t, "transcode-preset-bad", p, "transcode_config.preset")
	p["transcode_config"] = map[string]any{"preset": true}
	settingsRequireError(t, "transcode-preset-type", p, "transcode_config.preset")
	for _, badQuality := range []any{-1, 52, 23.5, "abc", true} {
		p["transcode_config"] = map[string]any{"quality": badQuality}
		settingsRequireError(t, "transcode-quality-bad", p, "transcode_config.quality")
	}

	p = settingsClonePayload(t, settingsBasePayload())
	p["mail_config"] = "not-an-array"
	settingsRequireError(t, "mail-scalar", p, "mail_config")
	p["mail_config"] = []any{}
	if _, verr := settingsRunValidate(t, p); verr != nil {
		t.Fatalf("mail_config 数组应通过: %+v", verr)
	}
	validMail := map[string]any{
		"host": "smtp.example.com", "port": 587, "username": "user", "password": "pass",
		"encryption": "tls", "from_address": "a@example.com", "from_name": "群主", "to": "b@example.com",
	}
	p["mail_config"] = validMail
	if _, verr := settingsRunValidate(t, p); verr != nil {
		t.Fatalf("合法 mail_config 应通过: %+v", verr)
	}
	p["mail_config"] = map[string]any{"host": strings.Repeat("中", 256)}
	settingsRequireError(t, "mail-host-long", p, "mail_config.host")
	p["mail_config"] = map[string]any{"host": strings.Repeat("中", 255)}
	if _, verr := settingsRunValidate(t, p); verr != nil {
		t.Fatalf("host 255 个多字节字符应通过: %+v", verr)
	}
	for _, key := range []string{"host", "username", "password"} {
		p["mail_config"] = map[string]any{key: 123}
		settingsRequireError(t, "mail-"+key+"-type", p, "mail_config."+key)
	}
	p["mail_config"] = map[string]any{"from_name": strings.Repeat("名", 101)}
	settingsRequireError(t, "mail-from-name-long", p, "mail_config.from_name")
	p["mail_config"] = map[string]any{"to": strings.Repeat("x", 501)}
	settingsRequireError(t, "mail-to-long", p, "mail_config.to")
	for _, badPort := range []any{0, 65536, -1, 25.5, "smtp", true} {
		p["mail_config"] = map[string]any{"port": badPort}
		settingsRequireError(t, "mail-port-bad", p, "mail_config.port")
	}
	for _, goodPort := range []any{1, 65535, "587"} {
		p["mail_config"] = map[string]any{"port": goodPort}
		if _, verr := settingsRunValidate(t, p); verr != nil {
			t.Fatalf("mail port=%#v 应通过: %+v", goodPort, verr)
		}
	}
	p["mail_config"] = map[string]any{"encryption": "starttls"}
	if _, verr := settingsRunValidate(t, p); verr != nil {
		t.Fatalf("encryption=starttls 应通过: %+v", verr)
	}
	for _, badEnc := range []any{"none", 1, true} {
		p["mail_config"] = map[string]any{"encryption": badEnc}
		settingsRequireError(t, "mail-enc-bad", p, "mail_config.encryption")
	}
	for _, badAddr := range []any{
		"not-an-email", "a@b", "a b@example.com", "@example.com", "a@example.com\n",
		strings.Repeat("a", 250) + "@example.com",
	} {
		p["mail_config"] = map[string]any{"from_address": badAddr}
		settingsRequireError(t, "mail-from-address-bad", p, "mail_config.from_address")
	}
	p["mail_config"] = map[string]any{"port": nil, "host": nil, "encryption": nil, "from_address": nil}
	if _, verr := settingsRunValidate(t, p); verr != nil {
		t.Fatalf("mail_config nil 字段应跳过校验: %+v", verr)
	}
}

func TestSettingsValidationHelperValues(t *testing.T) {
	intCases := []struct {
		in   any
		want int64
		ok   bool
	}{
		{float64(3), 3, true}, {float64(3.5), 0, false}, {math.NaN(), 0, false},
		{math.Inf(1), 0, false}, {math.Inf(-1), 0, false}, {int(-7), -7, true},
		{int64(9007199254740991), 9007199254740991, true}, {json.Number("42"), 42, true},
		{json.Number("4.2"), 0, false}, {json.Number("bad"), 0, false},
		{" 42 ", 42, true}, {"-5", -5, true}, {"", 0, false}, {"4.2", 0, false},
		{"0x10", 0, false}, {true, 0, false}, {nil, 0, false}, {[]any{1}, 0, false},
	}
	for _, tc := range intCases {
		got, ok := settingIntValue(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("settingIntValue(%#v) = (%d,%v), want (%d,%v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
	boolCases := []struct {
		in   any
		want bool
		ok   bool
	}{
		{true, true, true}, {false, false, true}, {float64(0), false, true}, {float64(1), true, true},
		{float64(2), false, false}, {float64(0.5), false, false}, {int(0), false, true}, {int(1), true, true},
		{int(2), false, false}, {"0", false, true}, {"1", true, true}, {" 1 ", true, true},
		{"true", false, false}, {"", false, false}, {int64(1), false, false}, {nil, false, false},
	}
	for _, tc := range boolCases {
		got, ok := settingBoolValue(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("settingBoolValue(%#v) = (%v,%v), want (%v,%v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
	if !containsString([]string{"a", "b"}, "b") || containsString([]string{"a"}, "b") || containsString(nil, "a") {
		t.Error("containsString 行为异常")
	}
	if !isEmptyInputString("") || isEmptyInputString("x") || isEmptyInputString(nil) || isEmptyInputString(0) {
		t.Error("isEmptyInputString 行为异常")
	}
	if utf8.RuneCountInString("中文😀") != 3 {
		t.Fatal("utf8 运行时异常")
	}
}

func TestDecodeJSONBodyRejectsOversizedPayload(t *testing.T) {
	oversized := strings.Repeat(" ", MaxJSONBodyBytes+1)
	req := httptest.NewRequest("POST", "/api/settings", strings.NewReader(oversized))
	var dst map[string]any
	err := DecodeJSONBodyUseNumber(req, &dst)
	if !errors.Is(err, ErrInvalidJSON) || !strings.Contains(err.Error(), "超过") {
		t.Fatalf("超长 body err=%v, want ErrInvalidJSON 超限", err)
	}
	req2 := httptest.NewRequest("POST", "/api/settings", strings.NewReader(strings.Repeat("a", MaxJSONBodyBytes+1)))
	if data, err := readJSONBody(req2); err == nil || data != nil || !errors.Is(err, ErrInvalidJSON) {
		t.Fatalf("readJSONBody 超限 = (%v,%v), want nil/ErrInvalidJSON", data, err)
	}
	if data, err := readJSONBody(nil); err != nil || data != nil {
		t.Fatalf("readJSONBody(nil) = (%v,%v), want nil/nil", data, err)
	}

	// 超长配置字段同样必须被边界校验拦截（rune 计数，非字节计数）。
	p := settingsClonePayload(t, settingsBasePayload())
	p["mail_config"] = map[string]any{
		"host":         strings.Repeat("h", 256),
		"username":     strings.Repeat("u", 256),
		"password":     strings.Repeat("p", 256),
		"from_name":    strings.Repeat("名", 101),
		"to":           strings.Repeat("t", 501),
		"from_address": strings.Repeat("a", 250) + "@example.com",
	}
	verr := settingsRunValidateExpectErr(t, p)
	for _, field := range []string{
		"mail_config.host", "mail_config.username", "mail_config.password",
		"mail_config.from_name", "mail_config.to", "mail_config.from_address",
	} {
		if _, ok := verr.Errors[field]; !ok {
			t.Errorf("超长字段缺少错误 %s: %v", field, verr.Errors)
		}
	}
	_ = strconv.IntSize
}

func TestValidateSettingsMailEnabledAndCronExpressions(t *testing.T) {
	p := settingsClonePayload(t, settingsBasePayload())

	// mail_enabled 可选：旧客户端未传该键仍通过。
	if _, verr := settingsRunValidate(t, p); verr != nil {
		t.Fatalf("未传 mail_enabled 应通过: %+v", verr)
	}
	for _, v := range []string{"on", "off"} {
		p2 := settingsClonePayload(t, p)
		p2["mail_enabled"] = v
		values, verr := settingsRunValidate(t, p2)
		if verr != nil || values["mail_enabled"] != v {
			t.Errorf("mail_enabled=%q values=%v verr=%v", v, values["mail_enabled"], verr)
		}
	}
	for name, bad := range map[string]any{
		"nil": nil, "empty": "", "yes": "yes", "num": float64(1), "bool": true,
	} {
		p3 := settingsClonePayload(t, p)
		p3["mail_enabled"] = bad
		settingsRequireError(t, "mail-enabled-"+name, p3, "mail_enabled")
	}

	// 合法 5 位 Cron：新字段 cron、旧 frequency 直接写 Cron、旧预设均通过。
	p4 := settingsClonePayload(t, p)
	p4["scheduled_tasks"] = map[string]any{
		"comments_download": map[string]any{"enabled": true, "cron": "*/10 * * * *"},
		"video_stats":       map[string]any{"enabled": true, "frequency": "0 3 * * *"},
		"database_vacuum":   map[string]any{"enabled": true, "frequency": "weekly", "time": "05:45"},
	}
	if _, verr := settingsRunValidate(t, p4); verr != nil {
		t.Fatalf("合法 cron / 旧预设应通过: %+v", verr)
	}

	// 非法 Cron：非 5 位、越界、descriptor、非字符串全部拦截。
	p5 := settingsClonePayload(t, p)
	p5["scheduled_tasks"] = map[string]any{
		"t-four":  map[string]any{"cron": "0 3 * *"},
		"t-six":   map[string]any{"cron": "0 0 3 * * *"},
		"t-range": map[string]any{"cron": "60 * * * *"},
		"t-desc":  map[string]any{"cron": "@daily"},
		"t-int":   map[string]any{"cron": float64(123)},
		"t-freq":  map[string]any{"frequency": "always"},
		"t-time":  map[string]any{"time": "24:00"},
	}
	verr := settingsRunValidateExpectErr(t, p5)
	for _, field := range []string{
		"scheduled_tasks.t-four.cron", "scheduled_tasks.t-six.cron", "scheduled_tasks.t-range.cron",
		"scheduled_tasks.t-desc.cron", "scheduled_tasks.t-int.cron",
		"scheduled_tasks.t-freq.frequency", "scheduled_tasks.t-time.time",
	} {
		if _, ok := verr.Errors[field]; !ok {
			t.Errorf("缺少 cron 校验错误字段 %s: %v", field, verr.Errors)
		}
	}
}
