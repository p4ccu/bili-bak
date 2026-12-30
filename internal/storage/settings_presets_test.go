package storage

import (
	"context"
	"testing"
)

func openSettingsRepo(t *testing.T) (*SettingsRepo, *DBManager) {
	t.Helper()
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	return NewSettingsRepo(m), m
}

func TestSettingKeysCountAndPresets(t *testing.T) {
	if len(SettingKeys) != 25 {
		t.Fatalf("SettingKeys = %d, want 25", len(SettingKeys))
	}
	def := DefaultPresets()
	if len(def) != 23 {
		t.Fatalf("DefaultPresets = %d, want 23", len(def))
	}
	for _, k := range SettingKeys {
		_, isPreset := def[string(k)]
		wantPreset := k != SettingCookiesContent && k != SettingInstalledDatetime
		if isPreset != wantPreset {
			t.Errorf("键 %s 预设存在=%v, want %v", k, isPreset, wantPreset)
		}
	}
}

func TestGetAllPresetsFromSampleDatabase(t *testing.T) {
	repo, _ := openSettingsRepo(t)
	ctx := context.Background()

	presets, err := repo.GetAllPresets(ctx)
	if err != nil {
		t.Fatalf("GetAllPresets 失败: %v", err)
	}
	if len(presets) != 23 {
		t.Fatalf("GetAllPresets 返回 %d 个键, want 23", len(presets))
	}
	if _, ok := presets["cookies_content"]; ok {
		t.Error("GET 预设不得包含 cookies_content")
	}
	if _, ok := presets["installed_datetime"]; ok {
		t.Error("GET 预设不得包含 installed_datetime")
	}

	strChecks := map[string]string{
		"favorite_sync_enabled":     "on",
		"video_download_enabled":    "on",
		"danmaku_download_enabled":  "on",
		"download_comments_enabled": "on",
		"transcode_video_enabled":   "on", // DB 覆盖预设默认 off
		"usage_analytics_enabled":   "off",
		"telegram_bot_enabled":      "off",
		"telegram_chat_id":          "2",
		"telegram_bot_token":        "", // 样本 REDACTED 非合法 JSON → 回落默认
		"telegram_bot_api_url":      "https://api.telegram.org",
	}
	for key, want := range strChecks {
		if got, _ := presets[key].(string); got != want {
			t.Errorf("presets[%s] = %#v, want %q", key, presets[key], want)
		}
	}

	commentCfg, ok := presets["comment_download_config"].(map[string]any)
	if !ok || len(commentCfg) != 7 {
		t.Fatalf("comment_download_config = %#v", presets["comment_download_config"])
	}
	if commentCfg["auto_update"] != true || commentCfg["percent"] != float64(1) || commentCfg["incremental"] != float64(20) {
		t.Errorf("comment_download_config = %#v", commentCfg)
	}
	for _, k := range []string{"limit", "max_videos", "interval", "sleep"} {
		if commentCfg[k] != float64(0) {
			t.Errorf("comment_download_config.%s = %#v, want 0", k, commentCfg[k])
		}
	}

	transcode, _ := presets["transcode_config"].(map[string]any)
	if transcode["hwaccel"] != "auto" || transcode["quality"] != float64(26) || transcode["preset"] != "veryfast" {
		t.Errorf("transcode_config = %#v", transcode)
	}

	mail, _ := presets["mail_config"].(map[string]any)
	if len(mail) != 8 || mail["host"] != nil || mail["port"] != float64(465) || mail["encryption"] != "ssl" || mail["from_name"] != "mybili" {
		t.Errorf("mail_config = %#v", mail)
	}

	favExclude, _ := presets["fav_exclude"].(map[string]any)
	if favExclude["enabled"] != true {
		t.Errorf("fav_exclude.enabled = %#v", favExclude["enabled"])
	}
	if selected, ok := favExclude["selected"].([]any); !ok || len(selected) != 2 {
		t.Errorf("fav_exclude.selected = %#v, want 2 项", favExclude["selected"])
	}

	scheduled, _ := presets["scheduled_tasks"].(map[string]any)
	updateFav, ok := scheduled["update_fav"].(map[string]any)
	if !ok {
		t.Fatalf("scheduled_tasks.update_fav 缺失: %#v", scheduled["update_fav"])
	}
	if updateFav["enabled"] != true || updateFav["frequency"] != "everyTenMinutes" || updateFav["time"] != "00:00" {
		t.Errorf("scheduled_tasks.update_fav = %#v", updateFav)
	}
}

func TestMailEnabledPresetBackwardCompat(t *testing.T) {
	repo, m := openSettingsRepo(t)
	ctx := context.Background()
	if _, err := m.MainWrite().ExecContext(ctx, `DELETE FROM settings`); err != nil {
		t.Fatal(err)
	}
	getPresets := func() map[string]any {
		p, err := repo.GetAllPresets(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	upsert := func(name, rawJSON string) {
		if _, err := m.MainWrite().ExecContext(ctx, `INSERT INTO settings (name, value, created_at, updated_at)
			VALUES (?, ?, '2026-01-01 00:00:00', '2026-01-01 00:00:00')
			ON CONFLICT(name) DO UPDATE SET value = excluded.value`, name, rawJSON); err != nil {
			t.Fatal(err)
		}
	}

	// 空表：默认关闭。
	if got := getPresets()["mail_enabled"]; got != "off" {
		t.Fatalf("空表 mail_enabled = %v, want off", got)
	}

	// 存量配置（缺 mail_enabled）：host + to → 默认启用。
	upsert("mail_config", `{"host":"smtp.example.com","to":"me@example.com","from_address":""}`)
	if got := getPresets()["mail_enabled"]; got != "on" {
		t.Fatalf("host+to 存量配置 mail_enabled = %v, want on", got)
	}

	// host + from_address → 默认启用。
	upsert("mail_config", `{"host":"smtp.example.com","to":"","from_address":"from@example.com"}`)
	if got := getPresets()["mail_enabled"]; got != "on" {
		t.Fatalf("host+from_address 存量配置 mail_enabled = %v, want on", got)
	}

	// 仅 host（无发件人/收件人）→ 默认关闭。
	upsert("mail_config", `{"host":"smtp.example.com","to":"","from_address":""}`)
	if got := getPresets()["mail_enabled"]; got != "off" {
		t.Fatalf("仅 host mail_enabled = %v, want off", got)
	}

	// 显式 off 覆盖存量配置。
	upsert("mail_config", `{"host":"smtp.example.com","to":"me@example.com"}`)
	upsert("mail_enabled", `"off"`)
	if got := getPresets()["mail_enabled"]; got != "off" {
		t.Fatalf("显式 off mail_enabled = %v, want off", got)
	}

	// 显式 on 无配置也保持 on。
	upsert("mail_config", `{"host":"","to":""}`)
	upsert("mail_enabled", `"on"`)
	if got := getPresets()["mail_enabled"]; got != "on" {
		t.Fatalf("显式 on mail_enabled = %v, want on", got)
	}
}
