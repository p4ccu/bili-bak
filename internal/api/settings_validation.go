package api

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/p4ccu/bili-bak/internal/queue"
)

var (
	settingsDatePattern  = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	settingsTimePattern  = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)
	settingsEmailPattern = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
)

func settingIntValue(v any) (int64, bool) {
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || x != math.Trunc(x) {
			return 0, false
		}
		return int64(x), true
	case int:
		return int64(x), true
	case int64:
		return x, true
	case json.Number:
		n, err := x.Int64()
		return n, err == nil
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, false
		}
		n, err := strconv.ParseInt(s, 10, 64)
		return n, err == nil
	default:
		return 0, false
	}
}

func settingBoolValue(v any) (bool, bool) {
	switch x := v.(type) {
	case bool:
		return x, true
	case float64:
		if x == 0 {
			return false, true
		}
		if x == 1 {
			return true, true
		}
		return false, false
	case int:
		if x == 0 || x == 1 {
			return x == 1, true
		}
		return false, false
	case string:
		switch strings.TrimSpace(x) {
		case "0":
			return false, true
		case "1":
			return true, true
		default:
			return false, false
		}
	default:
		return false, false
	}
}

func containsString(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func isEmptyInputString(v any) bool {
	s, ok := v.(string)
	return ok && s == ""
}

func validateSettingsPayload(raw map[string]json.RawMessage) (map[string]any, *validationErrorResponse) {
	fe := newFieldErrors()
	decoded := make(map[string]any, len(raw))
	for k, rv := range raw {
		var v any
		if err := json.Unmarshal(rv, &v); err == nil {
			decoded[k] = v
		} else {
			decoded[k] = string(rv)
		}
	}
	values := make(map[string]any)

	switchKeys := []string{
		"multi_partition_download_enabled", "danmaku_download_enabled", "video_download_enabled",
		"favorite_sync_enabled", "human_readable_name_enabled", "usage_analytics_enabled",
		"transcode_video_enabled", "download_comments_enabled", "telegram_bot_enabled",
	}
	for _, k := range switchKeys {
		v, ok := decoded[k]
		if !ok || v == nil || v == "" {
			fe.add(k, "The "+k+" field is required.")
			continue
		}
		s, isStr := v.(string)
		if !isStr {
			fe.add(k, "The "+k+" field must be a string.")
			continue
		}
		if s != "on" && s != "off" {
			fe.add(k, "The selected "+k+" is invalid.")
			continue
		}
		values[k] = v
	}

	// mail_enabled（新增独立邮件通知开关，兼容旧调用方未传该键：仅传则校验，且缺省不报错）
	if v, present := decoded["mail_enabled"]; present {
		switch s := v.(type) {
		case nil:
			fe.add("mail_enabled", "The mail_enabled field is required.")
		case string:
			if s == "" {
				fe.add("mail_enabled", "The mail_enabled field is required.")
			} else if s != "on" && s != "off" {
				fe.add("mail_enabled", "The selected mail_enabled is invalid.")
			} else {
				values["mail_enabled"] = s
			}
		default:
			fe.add("mail_enabled", "The mail_enabled field must be a string.")
		}
	}

	enabled, _ := decoded["telegram_bot_enabled"].(string)
	for _, k := range []string{"telegram_bot_token", "telegram_chat_id"} {
		v, present := decoded[k]
		if present {
			if v == nil || isEmptyInputString(v) {
				if enabled == "on" {
					fe.add(k, "The "+k+" field is required.")
					continue
				}
				values[k] = v
				continue
			}
			if _, ok := v.(string); !ok {
				fe.add(k, "The "+k+" field must be a string.")
				continue
			}
		}
		if enabled == "on" {
			s, ok := v.(string)
			if !present || !ok || s == "" {
				if _, already := fe.msgs[k]; !already {
					fe.add(k, "The "+k+" field is required.")
				}
				continue
			}
		}
		if present {
			values[k] = v
		}
	}
	if v, present := decoded["telegram_bot_api_url"]; present {
		if v != nil {
			if _, ok := v.(string); !ok {
				fe.add("telegram_bot_api_url", "The telegram bot api url field must be a string.")
			}
		}
		values["telegram_bot_api_url"] = v
	}
	return validateSettingsNested(decoded, values, fe)
}

func validateSettingsNested(decoded, values map[string]any, fe *fieldErrors) (map[string]any, *validationErrorResponse) {
	// name_exclude
	requireExcludeObject(decoded, values, fe, "name_exclude", func(m map[string]any, field string) {
		typeVal, ok := requireEnumField(m, "type", field, []string{"off", "contains", "regex"}, fe)
		if !ok {
			return
		}
		validateConditionalString(m, field, "contains", typeVal == "contains", fe)
		validateConditionalString(m, field, "regex", typeVal == "regex", fe)
	})
	// size_exclude
	requireExcludeObject(decoded, values, fe, "size_exclude", func(m map[string]any, field string) {
		typeVal, ok := requireEnumField(m, "type", field, []string{"off", "1GB", "2GB", "custom"}, fe)
		if !ok {
			return
		}
		validateConditionalInt(m, field, "custom_size", typeVal == "custom", nil, fe)
	})
	// duration_video_exclude
	requireExcludeObject(decoded, values, fe, "duration_video_exclude", func(m map[string]any, field string) {
		typeVal, ok := requireEnumField(m, "type", field, []string{"off", "30min", "60min", "120min", "custom"}, fe)
		if !ok {
			return
		}
		validateConditionalInt(m, field, "custom_duration", typeVal == "custom", nil, fe)
	})
	// duration_video_part_exclude
	requireExcludeObject(decoded, values, fe, "duration_video_part_exclude", func(m map[string]any, field string) {
		typeVal, ok := requireEnumField(m, "type", field, []string{"off", "30min", "60min", "120min", "custom"}, fe)
		if !ok {
			return
		}
		validateConditionalInt(m, field, "custom_duration", typeVal == "custom", nil, fe)
	})
	// fav_time_exclude
	requireExcludeObject(decoded, values, fe, "fav_time_exclude", func(m map[string]any, field string) {
		typeVal, ok := requireEnumField(m, "type", field, []string{"off", "1m", "3m", "6m", "custom"}, fe)
		if !ok {
			return
		}
		key := field + ".custom_date"
		v, has := m["custom_date"]
		required := typeVal == "custom"
		if required && (!has || v == nil || v == "") {
			fe.add(key, "The custom_date field is required.")
			return
		}
		if has && v != nil && v != "" {
			s, ok := v.(string)
			if !ok || !settingsDatePattern.MatchString(s) {
				fe.add(key, "The custom_date field must match the format Y-m-d.")
			}
		}
	})
	// fav_exclude
	requireExcludeObject(decoded, values, fe, "fav_exclude", func(m map[string]any, field string) {
		enabledKey := field + ".enabled"
		enabledRaw, has := m["enabled"]
		enabled := false
		if !has || enabledRaw == nil || enabledRaw == "" {
			fe.add(enabledKey, "The enabled field is required.")
		} else if b, ok := settingBoolValue(enabledRaw); !ok {
			fe.add(enabledKey, "The enabled field must be true or false.")
		} else {
			enabled = b
		}
		selectedKey := field + ".selected"
		selRaw, hasSel := m["selected"]
		if hasSel && selRaw != nil {
			arr, ok := selRaw.([]any)
			if !ok {
				fe.add(selectedKey, "The selected field must be an array.")
			} else if enabled && len(arr) == 0 {
				fe.add(selectedKey, "The selected field is required.")
			}
		} else if enabled {
			fe.add(selectedKey, "The selected field is required.")
		}
	})

	// nullable/complex configs
	for _, key := range []string{"scheduled_tasks", "comment_download_config", "transcode_config", "mail_config"} {
		v, present := decoded[key]
		if !present {
			continue
		}
		values[key] = v
	}
	validateScheduledTasks(decoded["scheduled_tasks"], fe)
	validateCommentDownloadConfig(decoded["comment_download_config"], fe)
	validateTranscodeConfig(decoded["transcode_config"], fe)
	validateMailConfig(decoded["mail_config"], fe)
	return values, fe.toResponse()
}

func requireExcludeObject(decoded, values map[string]any, fe *fieldErrors, key string, validate func(map[string]any, string)) {
	raw, present := decoded[key]
	if !present || raw == nil {
		fe.add(key, "The "+key+" field is required.")
		return
	}
	m, ok := raw.(map[string]any)
	if !ok {
		fe.add(key, "The "+key+" field must be an array.")
		return
	}
	values[key] = raw
	validate(m, key)
}

func requireEnumField(m map[string]any, field, parent string, enum []string, fe *fieldErrors) (string, bool) {
	key := parent + "." + field
	v, has := m[field]
	if !has || v == nil || v == "" {
		fe.add(key, "The "+field+" field is required.")
		return "", false
	}
	s, ok := v.(string)
	if !ok {
		fe.add(key, "The "+field+" field must be a string.")
		return "", false
	}
	if !containsString(enum, s) {
		fe.add(key, "The selected "+field+" is invalid.")
		return "", false
	}
	return s, true
}

func validateConditionalString(m map[string]any, parent, field string, required bool, fe *fieldErrors) {
	key := parent + "." + field
	v, has := m[field]
	if required && (!has || v == nil || v == "") {
		fe.add(key, "The "+field+" field is required.")
		return
	}
	if has && v != nil {
		if _, ok := v.(string); !ok {
			fe.add(key, "The "+field+" field must be a string.")
		}
	}
}

func validateConditionalInt(m map[string]any, parent, field string, required bool, rangeCheck func(int64) bool, fe *fieldErrors) {
	key := parent + "." + field
	v, has := m[field]
	if required && (!has || v == nil || v == "") {
		fe.add(key, "The "+field+" field is required.")
		return
	}
	if has && v != nil && v != "" {
		n, ok := settingIntValue(v)
		if !ok {
			fe.add(key, "The "+field+" field must be an integer.")
			return
		}
		if rangeCheck != nil && !rangeCheck(n) {
			fe.add(key, "The "+field+" is invalid.")
		}
	}
}

func validateScheduledTasks(raw any, fe *fieldErrors) {
	if raw == nil {
		return
	}
	m, ok := raw.(map[string]any)
	if !ok {
		if _, isArr := raw.([]any); !isArr {
			fe.add("scheduled_tasks", "The scheduled_tasks field must be an array.")
		}
		return
	}
	freqs := []string{"everyMinute", "everyFiveMinutes", "everyTenMinutes", "everyThirtyMinutes", "hourly", "daily", "weekly"}
	for taskKey, taskRaw := range m {
		prefix := "scheduled_tasks." + taskKey
		entry, ok := taskRaw.(map[string]any)
		if !ok {
			if taskRaw != nil {
				fe.add(prefix, "The "+taskKey+" must be an array.")
			}
			continue
		}
		if v, has := entry["enabled"]; has && v != nil && v != "" {
			if _, ok := settingBoolValue(v); !ok {
				fe.add(prefix+".enabled", "The enabled field must be true or false.")
			}
		}
		// 新格式：标准 5 位 Cron 表达式（分 时 日 月 周）
		if v, has := entry["cron"]; has && v != nil && v != "" {
			s, ok := v.(string)
			if !ok {
				fe.add(prefix+".cron", "The cron field must be a string.")
			} else if _, err := queue.NormalizeCron(s); err != nil {
				fe.add(prefix+".cron", "The cron field must be a valid 5-field cron expression (minute hour day month weekday).")
			}
		}
		// 旧格式兼容：frequency 仍接受 7 个旧预设，也接受直接写入的 5 位 Cron 表达式
		if v, has := entry["frequency"]; has && v != nil && v != "" {
			s, ok := v.(string)
			if !ok {
				fe.add(prefix+".frequency", "The selected frequency is invalid.")
			} else if !containsString(freqs, s) {
				if _, err := queue.NormalizeCron(s); err != nil {
					fe.add(prefix+".frequency", "The selected frequency is invalid.")
				}
			}
		}
		if v, has := entry["time"]; has && v != nil && v != "" {
			s, ok := v.(string)
			if !ok || !settingsTimePattern.MatchString(s) {
				fe.add(prefix+".time", "The time field must match the format H:i.")
			}
		}
	}
}

func validateNullableIntField(m map[string]any, parent, field string, min, max int64, fe *fieldErrors) {
	v, has := m[field]
	if !has || v == nil || v == "" {
		return
	}
	n, ok := settingIntValue(v)
	if !ok {
		fe.add(parent+"."+field, "The "+field+" field must be an integer.")
		return
	}
	if n < min {
		fe.add(parent+"."+field, "The "+field+" field must be at least "+strconv.FormatInt(min, 10)+".")
	}
	if n > max {
		fe.add(parent+"."+field, "The "+field+" field must not be greater than "+strconv.FormatInt(max, 10)+".")
	}
}

func validateCommentDownloadConfig(raw any, fe *fieldErrors) {
	if raw == nil {
		return
	}
	m, ok := raw.(map[string]any)
	if !ok {
		if _, isArr := raw.([]any); !isArr {
			fe.add("comment_download_config", "The comment_download_config field must be an array.")
		}
		return
	}
	if v, has := m["auto_update"]; has && v != nil && v != "" {
		if _, ok := settingBoolValue(v); !ok {
			fe.add("comment_download_config.auto_update", "The auto_update field must be true or false.")
		}
	}
	validateNullableIntField(m, "comment_download_config", "percent", 1, 100, fe)
	validateNullableIntField(m, "comment_download_config", "incremental", 0, 1000, fe)
	validateNullableIntField(m, "comment_download_config", "limit", 0, 20000, fe)
	validateNullableIntField(m, "comment_download_config", "max_videos", 0, 5000, fe)
	validateNullableIntField(m, "comment_download_config", "interval", 0, 3600, fe)
	validateNullableIntField(m, "comment_download_config", "sleep", 0, 60, fe)
}

func validateNullableStringIn(m map[string]any, parent, field string, enum []string, fe *fieldErrors) {
	v, has := m[field]
	if !has || v == nil || v == "" {
		return
	}
	s, ok := v.(string)
	if !ok {
		fe.add(parent+"."+field, "The "+field+" field must be a string.")
		return
	}
	if !containsString(enum, s) {
		fe.add(parent+"."+field, "The selected "+field+" is invalid.")
	}
}

func validateTranscodeConfig(raw any, fe *fieldErrors) {
	if raw == nil {
		return
	}
	m, ok := raw.(map[string]any)
	if !ok {
		if _, isArr := raw.([]any); !isArr {
			fe.add("transcode_config", "The transcode_config field must be an array.")
		}
		return
	}
	validateNullableStringIn(m, "transcode_config", "hwaccel", []string{"auto", "cpu", "cuda", "qsv"}, fe)
	validateNullableIntField(m, "transcode_config", "quality", 0, 51, fe)
	validateNullableStringIn(m, "transcode_config", "preset", []string{"ultrafast", "veryfast", "faster", "fast", "medium", "slow", "p1", "p2", "p3", "p4", "p5", "p6", "p7"}, fe)
}

func validateNullableMaxString(m map[string]any, parent, field string, maxRunes int, fe *fieldErrors) {
	v, has := m[field]
	if !has || v == nil {
		return
	}
	s, ok := v.(string)
	if !ok {
		fe.add(parent+"."+field, "The "+field+" field must be a string.")
		return
	}
	if utf8.RuneCountInString(s) > maxRunes {
		fe.add(parent+"."+field, "The "+field+" field must not be greater than "+strconv.Itoa(maxRunes)+" characters.")
	}
}

func validateMailConfig(raw any, fe *fieldErrors) {
	if raw == nil {
		return
	}
	m, ok := raw.(map[string]any)
	if !ok {
		if _, isArr := raw.([]any); !isArr {
			fe.add("mail_config", "The mail_config field must be an array.")
		}
		return
	}
	validateNullableMaxString(m, "mail_config", "host", 255, fe)
	validateNullableIntField(m, "mail_config", "port", 1, 65535, fe)
	validateNullableMaxString(m, "mail_config", "username", 255, fe)
	validateNullableMaxString(m, "mail_config", "password", 255, fe)
	validateNullableStringIn(m, "mail_config", "encryption", []string{"", "ssl", "tls", "starttls"}, fe)
	if v, has := m["from_address"]; has && v != nil && v != "" {
		s, ok := v.(string)
		if !ok || utf8.RuneCountInString(s) > 255 || !settingsEmailPattern.MatchString(s) {
			fe.add("mail_config.from_address", "The from_address field must be a valid email address.")
		}
	}
	validateNullableMaxString(m, "mail_config", "from_name", 100, fe)
	validateNullableMaxString(m, "mail_config", "to", 500, fe)
}
