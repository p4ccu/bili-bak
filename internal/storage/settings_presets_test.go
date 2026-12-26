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
	if len(SettingKeys) != 24 {
		t.Fatalf("SettingKeys = %d, want 24", len(SettingKeys))
	}
	def := DefaultPresets()
	if len(def) != 22 {
		t.Fatalf("DefaultPresets = %d, want 22", len(def))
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
	if len(presets) != 22 {
		t.Fatalf("GetAllPresets 返回 %d 个键, want 22", len(presets))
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
