package media

import (
	"context"
	"testing"
)

func TestParseFiltersConfig(t *testing.T) {
	raw := map[string]any{
		"name_exclude":                map[string]any{"type": "contains", "contains": "寄", "regex": ""},
		"size_exclude":                map[string]any{"type": "custom", "custom_size": float64(5)},
		"duration_video_exclude":      map[string]any{"type": "120min", "custom_duration": float64(0)},
		"duration_video_part_exclude": map[string]any{"type": "custom", "custom_duration": float64(15)},
		"fav_time_exclude":            map[string]any{"type": "custom", "custom_date": "2026-01-01"},
		"fav_exclude": map[string]any{
			"enabled":  true,
			"selected": []any{float64(1), "-2", "bad"},
		},
	}
	cfg := ParseFiltersConfig(raw)
	if cfg.NameExclude == nil || cfg.NameExclude.Type != "contains" || cfg.NameExclude.Contains != "寄" {
		t.Fatalf("name config = %+v", cfg.NameExclude)
	}
	if cfg.SizeExclude.CustomSize != 5 || cfg.SizeExclude.Type != "custom" {
		t.Fatalf("size config = %+v", cfg.SizeExclude)
	}
	if cfg.DurationVideo.Type != "120min" || cfg.DurationVideoPart.CustomDuration != 15 {
		t.Fatalf("duration configs = %+v / %+v", cfg.DurationVideo, cfg.DurationVideoPart)
	}
	if cfg.FavTimeExclude.CustomDate != "2026-01-01" {
		t.Fatalf("fav time config = %+v", cfg.FavTimeExclude)
	}
	if !cfg.FavExclude.Enabled || len(cfg.FavExclude.Selected) != 2 ||
		cfg.FavExclude.Selected[0] != 1 || cfg.FavExclude.Selected[1] != -2 {
		t.Fatalf("fav config = %+v", cfg.FavExclude)
	}

	empty := ParseFiltersConfig(nil)
	if empty.NameExclude != nil || empty.SizeExclude.Type != "off" {
		t.Fatalf("empty config = %+v", empty)
	}
}

type fakeSettingSource map[string]any

func (f fakeSettingSource) GetSetting(_ context.Context, key string) (any, bool, error) {
	v, ok := f[key]
	if !ok {
		return nil, false, nil
	}
	return v, true, nil
}

func TestNewFilterEngineFromSettings(t *testing.T) {
	src := fakeSettingSource{
		"name_exclude":           map[string]any{"type": "contains", "contains": "直播回放"},
		"duration_video_exclude": map[string]any{"type": "120min"},
	}
	eng, err := NewFilterEngineFromSettings(context.Background(), src, FilterEngineOptions{})
	if err != nil {
		t.Fatalf("NewFilterEngineFromSettings err = %v", err)
	}
	if got, _ := eng.ShouldExcludeByName("直播回放 01"); !got {
		t.Error("expected name excluded from settings")
	}
	if got := eng.ShouldExcludeByDuration(7201); !got {
		t.Error("expected 120min duration excluded from settings")
	}
}

func TestToggleSettingsStrictOn(t *testing.T) {
	if !IsMultiPartitionEnabled("on") || IsMultiPartitionEnabled("off") ||
		IsMultiPartitionEnabled("ON") || IsMultiPartitionEnabled("") {
		t.Error("IsMultiPartitionEnabled must be strict === on")
	}
	if !IsHumanReadableNameEnabled("on") || IsHumanReadableNameEnabled("1") {
		t.Error("IsHumanReadableNameEnabled must be strict")
	}
	if !IsTranscodeVideoEnabled("on") || IsTranscodeVideoEnabled("true") {
		t.Error("IsTranscodeVideoEnabled must be strict")
	}
}
