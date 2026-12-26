package media

import (
	"errors"
	"testing"
)

func TestFilterNameExclude(t *testing.T) {
	// name_exclude 未配置 → 对应 PHP 抛异常
	e := NewFilterEngine(FiltersConfig{}, FilterEngineOptions{})
	if _, err := e.ShouldExcludeByName("任意"); !errors.Is(err, ErrNameExcludeNotSet) {
		t.Fatalf("missing name_exclude err = %v, want ErrNameExcludeNotSet", err)
	}

	cases := []struct {
		name string
		cfg  NameExcludeConfig
		in   string
		want bool
	}{
		{"off", NameExcludeConfig{Type: "off", Contains: "pv"}, "pv 合集", false},
		{"contains hit", NameExcludeConfig{Type: "contains", Contains: "pv"}, "pv 合集", true},
		{"contains miss", NameExcludeConfig{Type: "contains", Contains: "pv"}, "原神", false},
		{"regex hit", NameExcludeConfig{Type: "regex", Regex: "^【.*】"}, "【切片】测试", true},
		{"regex miss", NameExcludeConfig{Type: "regex", Regex: "^【.*】"}, "测试", false},
		{"invalid regex ignored", NameExcludeConfig{Type: "regex", Regex: "("}, "任何", false},
		{"unescaped slash invalid", NameExcludeConfig{Type: "regex", Regex: "a/b"}, "a/b", false},
		{"escaped slash ok", NameExcludeConfig{Type: "regex", Regex: `a\/b`}, "a/b", true},
		{"contains checked even if type regex", NameExcludeConfig{Type: "regex", Contains: "广告", Regex: "^x$"}, "含广告", true},
		{"regex checked even if type contains", NameExcludeConfig{Type: "contains", Contains: "无", Regex: "^hit"}, "hit-me", true},
	}
	for _, tc := range cases {
		eng := NewFilterEngine(FiltersConfig{NameExclude: &tc.cfg}, FilterEngineOptions{})
		got, err := eng.ShouldExcludeByName(tc.in)
		if err != nil {
			t.Errorf("%s: unexpected err %v", tc.name, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%s: ShouldExcludeByName(%q) = %v, want %v", tc.name, tc.in, got, tc.want)
		}
	}
}

func TestFilterSizeExcludeMB(t *testing.T) {
	cases := []struct {
		name string
		cfg  SizeExcludeConfig
		size int64
		want bool
	}{
		{"off", SizeExcludeConfig{Type: "off"}, 10 * gigabyte, false},
		{"1GB equal not excluded", SizeExcludeConfig{Type: "1GB"}, 1073741824, false},
		{"1GB plus one", SizeExcludeConfig{Type: "1GB"}, 1073741825, true},
		{"2GB equal not excluded", SizeExcludeConfig{Type: "2GB"}, 2147483648, false},
		{"2GB plus one", SizeExcludeConfig{Type: "2GB"}, 2147483649, true},
		{"custom 10MB equal", SizeExcludeConfig{Type: "custom", CustomSize: 10}, 10 * 1024 * 1024, false},
		{"custom 10MB plus one", SizeExcludeConfig{Type: "custom", CustomSize: 10}, 10*1024*1024 + 1, true},
		// 关键回归：custom_size 按 MB 而非 GB（2GB 文件在 10MB 阈值下必须排除）
		{"custom MB not GB", SizeExcludeConfig{Type: "custom", CustomSize: 10}, 2 * 1024 * 1024 * 1024, true},
	}
	for _, tc := range cases {
		eng := NewFilterEngine(FiltersConfig{SizeExclude: tc.cfg}, FilterEngineOptions{})
		if got := eng.ShouldExcludeBySize(tc.size); got != tc.want {
			t.Errorf("%s: ShouldExcludeBySize(%d) = %v, want %v", tc.name, tc.size, got, tc.want)
		}
	}
}

func TestFilterFavExclude(t *testing.T) {
	cfg := FiltersConfig{FavExclude: FavExcludeConfig{Enabled: true, Selected: []int64{1, -2}}}
	e := NewFilterEngine(cfg, FilterEngineOptions{})

	if got := e.ShouldExcludeByFav(1); !got {
		t.Error("fav 1 should be excluded")
	}
	if got := e.ShouldExcludeByFav(2); got {
		t.Error("fav 2 should not be excluded")
	}
	if got := e.ShouldExcludeByFav(-2); !got {
		t.Error("subscription -2 should be excluded")
	}
	if got := e.ShouldExcludeByVideo(nil, nil); got {
		t.Error("no associations should not be excluded")
	}
	if got := e.ShouldExcludeByVideo([]int64{1}, nil); !got {
		t.Error("all favorites excluded should exclude video")
	}
	if got := e.ShouldExcludeByVideo([]int64{1, 3}, nil); got {
		t.Error("partially excluded favorites should not exclude video")
	}
	if got := e.ShouldExcludeByVideo([]int64{1}, []int64{2}); !got {
		t.Error("all favorites+subscriptions excluded should exclude video")
	}
	if got := e.ShouldExcludeByVideo([]int64{1}, []int64{9}); got {
		t.Error("unexcluded subscription should keep video")
	}
	if got := e.ShouldExcludeByVideo(nil, []int64{9}); got {
		t.Error("unexcluded subscription only should keep video")
	}
	disabled := NewFilterEngine(FiltersConfig{FavExclude: FavExcludeConfig{Enabled: false, Selected: []int64{1}}}, FilterEngineOptions{})
	if disabled.ShouldExcludeByVideo([]int64{1}, nil) {
		t.Error("disabled fav_exclude must not exclude")
	}
}

func TestFilterDurationExclude(t *testing.T) {
	cases := []struct {
		cfg      DurationExcludeConfig
		duration int
		want     bool
	}{
		{DurationExcludeConfig{Type: "off"}, 99999, false},
		{DurationExcludeConfig{Type: "30min"}, 1800, false},
		{DurationExcludeConfig{Type: "30min"}, 1801, true},
		{DurationExcludeConfig{Type: "60min"}, 3600, false},
		{DurationExcludeConfig{Type: "60min"}, 3601, true},
		// 审计决策 2：补齐 120min 分支
		{DurationExcludeConfig{Type: "120min"}, 7200, false},
		{DurationExcludeConfig{Type: "120min"}, 7201, true},
		{DurationExcludeConfig{Type: "custom", CustomDuration: 10}, 600, false},
		{DurationExcludeConfig{Type: "custom", CustomDuration: 10}, 601, true},
	}
	for _, tc := range cases {
		eng := NewFilterEngine(FiltersConfig{DurationVideo: tc.cfg}, FilterEngineOptions{})
		if got := eng.ShouldExcludeByDuration(tc.duration); got != tc.want {
			t.Errorf("video duration cfg=%+v d=%d => %v, want %v", tc.cfg, tc.duration, got, tc.want)
		}
		engPart := NewFilterEngine(FiltersConfig{DurationVideoPart: tc.cfg}, FilterEngineOptions{})
		if got := engPart.ShouldExcludeByDurationPart(tc.duration); got != tc.want {
			t.Errorf("part duration cfg=%+v d=%d => %v, want %v", tc.cfg, tc.duration, got, tc.want)
		}
	}
}
