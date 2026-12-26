package storage

import (
	"context"
	"testing"
	"time"
)

func TestUpsertPartialForcesJSONEncodingAndOnlyTouchesGivenKeys(t *testing.T) {
	repo, m := openSettingsRepo(t)
	ctx := context.Background()
	repo.SetClock(func() time.Time { return time.Date(2026, 1, 1, 4, 0, 0, 0, time.UTC) }) // Asia/Shanghai 12:00:00

	err := repo.UpsertPartial(ctx, map[string]any{
		string(SettingUsageAnalyticsEnabled): "on",
		string(SettingFavExclude): map[string]any{
			"enabled":  true,
			"selected": []int64{1, 2},
		},
		string(SettingInstalledDatetime): "2026-12-26 01:02:03",
	})
	if err != nil {
		t.Fatalf("UpsertPartial 失败: %v", err)
	}

	rawValue := func(key string) string {
		t.Helper()
		var v string
		if err := m.MainWrite().QueryRowContext(ctx, `SELECT value FROM settings WHERE name=?`, key).Scan(&v); err != nil {
			t.Fatalf("读取 %s 原始值失败: %v", key, err)
		}
		return v
	}

	// 标量必须带 JSON 双引号，禁止裸文本
	if got := rawValue("usage_analytics_enabled"); got != `"on"` {
		t.Errorf("usage_analytics_enabled 原始值 = %s, want \"on\"", got)
	}
	if got := rawValue("fav_exclude"); got != `{"enabled":true,"selected":[1,2]}` {
		t.Errorf("fav_exclude 原始值 = %s", got)
	}
	if got := rawValue("installed_datetime"); got != `"2026-12-26 01:02:03"` {
		t.Errorf("installed_datetime 原始值 = %s, want JSON string", got)
	}
	if got := rawValue("telegram_chat_id"); got != `"2"` {
		t.Errorf("未提供的 telegram_chat_id 被改动: %s", got)
	}

	var createdAt, updatedAt RawTime
	if err := m.MainWrite().QueryRowContext(ctx,
		`SELECT created_at, updated_at FROM settings WHERE name='installed_datetime'`).Scan(&createdAt, &updatedAt); err != nil {
		t.Fatal(err)
	}
	if createdAt.Raw != "2026-01-01 12:00:00" || updatedAt.Raw != "2026-01-01 12:00:00" {
		t.Errorf("时间戳 = %q / %q, want 2026-01-01 12:00:00", createdAt.Raw, updatedAt.Raw)
	}

	presets, err := repo.GetAllPresets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if presets["usage_analytics_enabled"] != "on" {
		t.Errorf("回读 usage_analytics_enabled = %#v", presets["usage_analytics_enabled"])
	}
	fav, _ := presets["fav_exclude"].(map[string]any)
	if selected, ok := fav["selected"].([]any); !ok || len(selected) != 2 {
		t.Errorf("回读 fav_exclude = %#v", presets["fav_exclude"])
	}

	if err := repo.UpsertPartial(ctx, map[string]any{"not_a_key": 1}); err == nil {
		t.Error("未知 setting 键应返回错误")
	}
	if err := repo.UpsertPartial(ctx, map[string]any{}); err != nil {
		t.Errorf("空 map 应为 no-op: %v", err)
	}
}

func TestPHPTruthinessControlsPresetOverride(t *testing.T) {
	repo, _ := openSettingsRepo(t)
	ctx := context.Background()

	cases := []struct {
		name string
		val  any
		want any
	}{
		{"empty-string-falsy", "", "on"},
		{"string-zero-falsy", "0", "on"},
		{"off-overrides", "off", "off"},
		{"nil-falsy", nil, "on"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := repo.UpsertPartial(ctx, map[string]any{string(SettingFavoriteSyncEnabled): tc.val}); err != nil {
				t.Fatal(err)
			}
			presets, err := repo.GetAllPresets(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if presets["favorite_sync_enabled"] != tc.want {
				t.Errorf("favorite_sync_enabled = %#v, want %#v", presets["favorite_sync_enabled"], tc.want)
			}
		})
	}

	// 空对象（falsy）不覆盖预设
	if err := repo.UpsertPartial(ctx, map[string]any{string(SettingFavExclude): map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	presets, _ := repo.GetAllPresets(ctx)
	if _, ok := presets["fav_exclude"].(map[string]any); !ok {
		t.Errorf("空 map 不应覆盖预设: %#v", presets["fav_exclude"])
	}
	// 空数组（falsy）→ 预设仍为空数组
	if err := repo.UpsertPartial(ctx, map[string]any{string(SettingScheduledTasks): []any{}}); err != nil {
		t.Fatal(err)
	}
	presets, _ = repo.GetAllPresets(ctx)
	if arr, ok := presets["scheduled_tasks"].([]any); !ok || len(arr) != 0 {
		t.Errorf("scheduled_tasks = %#v, want []", presets["scheduled_tasks"])
	}
}
