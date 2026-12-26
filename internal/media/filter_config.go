package media

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// ErrNameExcludeNotSet 对应旧版 DownloadFilterService：name_exclude 为 null 时抛出
// Exception('name_exclude is not set')。
var ErrNameExcludeNotSet = errors.New("name_exclude is not set")

// NameExcludeConfig 对应 settings.name_exclude（type: off|contains|regex）。
type NameExcludeConfig struct {
	Type     string `json:"type"`
	Contains string `json:"contains"`
	Regex    string `json:"regex"`
}

// SizeExcludeConfig 对应 settings.size_exclude。
// 审计决策 2：custom_size 按 MB 解释（修复 PHP 按 GB 的偏差）。
type SizeExcludeConfig struct {
	Type       string `json:"type"`
	CustomSize int64  `json:"custom_size"`
}

// DurationExcludeConfig 对应 duration_video_exclude / duration_video_part_exclude。
type DurationExcludeConfig struct {
	Type           string `json:"type"`
	CustomDuration int64  `json:"custom_duration"`
}

// FavTimeExcludeConfig 对应 settings.fav_time_exclude。
type FavTimeExcludeConfig struct {
	Type       string `json:"type"`
	CustomDate string `json:"custom_date"`
}

// FavExcludeConfig 对应 settings.fav_exclude（selected 中正数为收藏夹 ID，负数为订阅 ID）。
type FavExcludeConfig struct {
	Enabled  bool    `json:"enabled"`
	Selected []int64 `json:"selected"`
}

// FiltersConfig 是 6 类过滤规则的解码后集合。
// NameExclude 为指针：nil 表示 settings 缺失（ShouldExcludeByName 返回 ErrNameExcludeNotSet）。
type FiltersConfig struct {
	NameExclude       *NameExcludeConfig
	SizeExclude       SizeExcludeConfig
	DurationVideo     DurationExcludeConfig
	DurationVideoPart DurationExcludeConfig
	FavTimeExclude    FavTimeExcludeConfig
	FavExclude        FavExcludeConfig
}

// FilterSettingSource 抽象 settings 读取（storage.SettingsRepo 通过 StorageFilterSource 适配）。
type FilterSettingSource interface {
	GetSetting(ctx context.Context, key string) (value any, ok bool, err error)
}

// ParseFiltersConfig 把 settings 解码值（map[string]any）解析为 FiltersConfig。
// 非法/缺失字段按预设默认（off / 0 / 空），不返回错误（与 PHP 宽松读取一致）。
func ParseFiltersConfig(raw map[string]any) FiltersConfig {
	cfg := FiltersConfig{
		SizeExclude:       SizeExcludeConfig{Type: "off"},
		DurationVideo:     DurationExcludeConfig{Type: "off"},
		DurationVideoPart: DurationExcludeConfig{Type: "off"},
		FavTimeExclude:    FavTimeExcludeConfig{Type: "off"},
		FavExclude:        FavExcludeConfig{Enabled: false, Selected: []int64{}},
	}
	if raw == nil {
		return cfg
	}
	if obj := asStringMap(raw["name_exclude"]); obj != nil {
		cfg.NameExclude = &NameExcludeConfig{
			Type:     asString(obj["type"]),
			Contains: asString(obj["contains"]),
			Regex:    asString(obj["regex"]),
		}
	}
	if obj := asStringMap(raw["size_exclude"]); obj != nil {
		cfg.SizeExclude.Type = asString(obj["type"])
		if v, ok := asInt64(obj["custom_size"]); ok {
			cfg.SizeExclude.CustomSize = v
		}
	}
	if obj := asStringMap(raw["duration_video_exclude"]); obj != nil {
		cfg.DurationVideo.Type = asString(obj["type"])
		if v, ok := asInt64(obj["custom_duration"]); ok {
			cfg.DurationVideo.CustomDuration = v
		}
	}
	if obj := asStringMap(raw["duration_video_part_exclude"]); obj != nil {
		cfg.DurationVideoPart.Type = asString(obj["type"])
		if v, ok := asInt64(obj["custom_duration"]); ok {
			cfg.DurationVideoPart.CustomDuration = v
		}
	}
	if obj := asStringMap(raw["fav_time_exclude"]); obj != nil {
		cfg.FavTimeExclude.Type = asString(obj["type"])
		cfg.FavTimeExclude.CustomDate = asString(obj["custom_date"])
	}
	if obj := asStringMap(raw["fav_exclude"]); obj != nil {
		cfg.FavExclude.Enabled = asBool(obj["enabled"])
		cfg.FavExclude.Selected = asInt64Slice(obj["selected"])
	}
	return cfg
}

// LoadFiltersConfig 从任意 FilterSettingSource 读取 6 个过滤键并解析。
func LoadFiltersConfig(ctx context.Context, src FilterSettingSource) (FiltersConfig, error) {
	keys := []string{
		"name_exclude", "size_exclude", "duration_video_exclude",
		"duration_video_part_exclude", "fav_time_exclude", "fav_exclude",
	}
	raw := make(map[string]any, len(keys))
	for _, key := range keys {
		v, ok, err := src.GetSetting(ctx, key)
		if err != nil {
			return FiltersConfig{}, fmt.Errorf("media: 读取过滤配置 %s 失败: %w", key, err)
		}
		if ok && v != nil {
			raw[key] = v
		}
	}
	return ParseFiltersConfig(raw), nil
}

func asStringMap(v any) map[string]any {
	switch x := v.(type) {
	case map[string]any:
		return x
	case map[string]string:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = val
		}
		return out
	default:
		return nil
	}
}

func asString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func asBool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "1", "true", "on", "yes":
			return true
		}
	case float64:
		return x != 0
	case int:
		return x != 0
	case int64:
		return x != 0
	}
	return false
}

func asInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case nil:
		return 0, false
	case int:
		return int64(x), true
	case int64:
		return x, true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		return int64(x), true
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n, true
		}
		if f, err := x.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return int64(f), true
		}
		return 0, false
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, false
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n, true
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return int64(f), true
		}
		return 0, false
	default:
		return 0, false
	}
}

func asInt64Slice(v any) []int64 {
	out := make([]int64, 0)
	switch x := v.(type) {
	case []int64:
		return append(out, x...)
	case []any:
		for _, item := range x {
			if n, ok := asInt64(item); ok {
				out = append(out, n)
			}
		}
	case []int:
		for _, item := range x {
			out = append(out, int64(item))
		}
	}
	return out
}
