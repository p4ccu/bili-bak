package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestGetAllPresetsDefaultsWhenTableEmpty(t *testing.T) {
	repo, m := openSettingsRepo(t)
	ctx := context.Background()
	if _, err := m.MainWrite().ExecContext(ctx, `DELETE FROM settings`); err != nil {
		t.Fatal(err)
	}
	presets, err := repo.GetAllPresets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(presets, DefaultPresets()) {
		t.Errorf("空表时 GetAllPresets 应等于 DefaultPresets\n got=%#v\nwant=%#v", presets, DefaultPresets())
	}
	favJSON, err := json.Marshal(presets["fav_exclude"])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(favJSON), `"selected":[]`) {
		t.Errorf("fav_exclude JSON = %s, want selected:[]", favJSON)
	}
	schedJSON, err := json.Marshal(presets["scheduled_tasks"])
	if err != nil {
		t.Fatal(err)
	}
	if string(schedJSON) != "[]" {
		t.Errorf("scheduled_tasks JSON = %s, want []", schedJSON)
	}
}

func TestGetRawGetGetStringSemantics(t *testing.T) {
	repo, _ := openSettingsRepo(t)
	ctx := context.Background()

	if raw, exists, err := repo.GetRaw(ctx, SettingInstalledDatetime); err != nil || exists || raw != nil {
		t.Errorf("GetRaw(installed_datetime) = %s, %v, %v; want nil,false,nil", raw, exists, err)
	}
	if v, exists, err := repo.Get(ctx, SettingInstalledDatetime); err != nil || exists || v != nil {
		t.Errorf("Get(installed_datetime) = %v, %v, %v", v, exists, err)
	}
	if v, exists, err := repo.GetString(ctx, SettingInstalledDatetime); err != nil || exists || v != "" {
		t.Errorf("GetString(installed_datetime) = %q, %v, %v", v, exists, err)
	}

	// 样本 cookies_content 为脱敏裸文本（非 JSON 字符串）→ 原始可读，解码按 json cast 视作 null
	if raw, exists, err := repo.GetRaw(ctx, SettingCookiesContent); err != nil || !exists || string(raw) != "REDACTED" {
		t.Errorf("GetRaw(cookies_content) = %s, %v, %v; want REDACTED,true,nil", raw, exists, err)
	}
	if v, exists, err := repo.Get(ctx, SettingCookiesContent); err != nil || exists || v != nil {
		t.Errorf("Get(cookies_content) = %v, %v, %v; want nil,false", v, exists, err)
	}
	if v, exists, err := repo.GetString(ctx, SettingCookiesContent); err != nil || exists || v != "" {
		t.Errorf("GetString(cookies_content) = %q, %v, %v; want empty,false", v, exists, err)
	}

	if got, exists, err := repo.GetString(ctx, SettingTelegramChatID); err != nil || !exists || got != "2" {
		t.Errorf("GetString(telegram_chat_id) = %q, %v, %v", got, exists, err)
	}
}

func TestSampleSettingsAll23RowsDecodable(t *testing.T) {
	repo, m := openSettingsRepo(t)
	ctx := context.Background()

	rows, err := m.MainRead().QueryContext(ctx, `SELECT name, value FROM settings ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	seen := 0
	for rows.Next() {
		var name string
		var value sql.NullString
		if err := rows.Scan(&name, &value); err != nil {
			t.Fatal(err)
		}
		raw, exists, err := repo.GetRaw(ctx, SettingKey(name))
		if err != nil || !exists {
			t.Errorf("样本行 %s 无法通过 GetRaw 读取: exists=%v err=%v", name, exists, err)
		}
		if value.Valid && string(raw) != value.String {
			t.Errorf("样本行 %s 原始值不一致: %q vs %q", name, raw, value.String)
		}
		seen++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if seen != 23 {
		t.Fatalf("样本 settings 行数 = %d, want 23", seen)
	}
	// 23 行 = 22 个预设键 + cookies_content（installed_datetime 未 seed）
	if _, exists, _ := repo.GetRaw(ctx, SettingInstalledDatetime); exists {
		t.Error("样本不应包含 installed_datetime")
	}
}
