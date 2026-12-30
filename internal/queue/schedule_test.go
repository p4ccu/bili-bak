package queue

import (
	"context"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/storage"
)

func TestFrequencyNamesMatchSevenEnums(t *testing.T) {
	want := []string{
		"everyMinute", "everyFiveMinutes", "everyTenMinutes", "everyThirtyMinutes",
		"hourly", "daily", "weekly",
	}
	got := FrequencyNames()
	if len(got) != len(want) {
		t.Fatalf("FrequencyNames() = %v, want %d 项", got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("FrequencyNames()[%d] = %q, want %q", i, got[i], want[i])
		}
		if !IsValidFrequency(want[i]) {
			t.Errorf("%q 应为合法频率", want[i])
		}
	}
	if IsValidFrequency("everySecond") || IsValidFrequency("") || IsValidFrequency("DAILY") {
		t.Error("非法频率不应通过校验")
	}
}

func TestCronForFrequencyMapping(t *testing.T) {
	cases := []struct {
		frequency string
		timeStr   string
		want      string
	}{
		{FrequencyEveryMinute, "", "* * * * *"},
		{FrequencyEveryMinute, "04:00", "* * * * *"},
		{FrequencyEveryFiveMinutes, "", "*/5 * * * *"},
		{FrequencyEveryTenMinutes, "", "*/10 * * * *"},
		{FrequencyEveryThirtyMinutes, "", "*/30 * * * *"},
		{FrequencyHourly, "", "0 * * * *"},
		{FrequencyDaily, "04:00", "0 4 * * *"},
		{FrequencyDaily, "00:00", "0 0 * * *"},
		{FrequencyDaily, "23:59", "59 23 * * *"},
		{FrequencyWeekly, "05:45", "45 5 * * 0"},
		{FrequencyWeekly, "00:00", "0 0 * * 0"},
	}
	for _, tc := range cases {
		got, err := CronFor(tc.frequency, tc.timeStr)
		if err != nil {
			t.Errorf("CronFor(%q,%q) 报错: %v", tc.frequency, tc.timeStr, err)
			continue
		}
		if got != tc.want {
			t.Errorf("CronFor(%q,%q) = %q, want %q", tc.frequency, tc.timeStr, got, tc.want)
		}
	}
	if _, err := CronFor("unknown", "04:00"); err == nil {
		t.Error("未知频率应报错")
	}
	if _, err := CronFor(FrequencyDaily, "4:00"); err == nil {
		t.Error("非 HH:MM 时间应报错")
	}
}

func TestTimeToCron(t *testing.T) {
	cases := []struct {
		in     string
		want   string
		wantOK bool
	}{
		{"00:00", "0 0", true},
		{"04:00", "0 4", true},
		{"05:45", "45 5", true},
		{"23:59", "59 23", true},
		{"12:30", "30 12", true},
		{"24:00", "", false},
		{"4:00", "", false},
		{"12:60", "", false},
		{"12:5", "", false},
		{"", "", false},
		{"ab:cd", "", false},
		{"04:00:00", "", false},
	}
	for _, tc := range cases {
		got, ok := TimeToCron(tc.in)
		if ok != tc.wantOK || got != tc.want {
			t.Errorf("TimeToCron(%q) = (%q,%v), want (%q,%v)", tc.in, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestScheduledTasksRegistryHas18Tasks(t *testing.T) {
	defs := ScheduledTaskDefs()
	if len(defs) != 18 {
		t.Fatalf("任务数 = %d, want 18", len(defs))
	}
	wantKeys := []string{
		"update_fav", "update_fav_videos", "update_fav_videos_all", "fix_invalid_fav_videos",
		"comments_download", "video_stats", "update_subscription", "download_queue",
		"human_readable_names", "cover_scan", "no_parts_valid", "freeze_fix",
		"system_stats", "rotate_system_logs", "database_analyze", "database_vacuum",
		"horizon_snapshot", "stats_send",
	}
	for i, key := range wantKeys {
		if defs[i].Key != key {
			t.Errorf("任务[%d].Key = %q, want %q", i, defs[i].Key, key)
		}
	}
	type freqTime struct {
		freq string
		time string
	}
	defaults := map[string]freqTime{
		"update_fav":             {FrequencyEveryTenMinutes, ""},
		"update_fav_videos":      {FrequencyEveryTenMinutes, ""},
		"update_fav_videos_all":  {FrequencyDaily, "04:00"},
		"fix_invalid_fav_videos": {FrequencyDaily, "04:00"},
		"comments_download":      {FrequencyDaily, "03:00"},
		"video_stats":            {FrequencyDaily, "05:00"},
		"update_subscription":    {FrequencyEveryTenMinutes, ""},
		"download_queue":         {FrequencyEveryMinute, ""},
		"human_readable_names":   {FrequencyDaily, "06:00"},
		"cover_scan":             {FrequencyHourly, ""},
		"no_parts_valid":         {FrequencyHourly, ""},
		"freeze_fix":             {FrequencyDaily, "00:00"},
		"system_stats":           {FrequencyDaily, "06:00"},
		"rotate_system_logs":     {FrequencyDaily, "03:30"},
		"database_analyze":       {FrequencyDaily, "03:40"},
		"database_vacuum":        {FrequencyWeekly, "05:45"},
		"horizon_snapshot":       {FrequencyEveryMinute, ""},
		"stats_send":             {FrequencyDaily, "00:00"},
	}
	for _, def := range defs {
		w, ok := defaults[def.Key]
		if !ok {
			t.Errorf("未预期的任务键 %q", def.Key)
			continue
		}
		if def.DefaultFrequency != w.freq || def.DefaultTime != w.time {
			t.Errorf("%s 默认值 = (%q,%q), want (%q,%q)", def.Key, def.DefaultFrequency, def.DefaultTime, w.freq, w.time)
		}
		if def.Name == "" || def.Description == "" {
			t.Errorf("%s 缺少名称或描述", def.Key)
		}
		if _, ok := TaskDefByKey(def.Key); !ok {
			t.Errorf("TaskDefByKey(%q) 未找到", def.Key)
		}
	}
	if _, ok := TaskDefByKey("no_such_task"); ok {
		t.Error("未知任务键不应找到定义")
	}
}

func TestTaskWithoutOverlappingAndGates(t *testing.T) {
	overlap := map[string]bool{}
	gates := map[string]storage.SettingKey{}
	for _, def := range ScheduledTasks {
		overlap[def.Key] = def.WithoutOverlapping
		gates[def.Key] = def.GateSetting
	}
	wantOverlap := map[string]bool{
		"update_fav": true, "update_fav_videos": true, "update_fav_videos_all": true,
		"fix_invalid_fav_videos": true, "comments_download": false, "video_stats": true,
		"update_subscription": true, "download_queue": true, "human_readable_names": true,
		"cover_scan": false, "no_parts_valid": false, "freeze_fix": true,
		"system_stats": true, "rotate_system_logs": false, "database_analyze": true,
		"database_vacuum": true, "horizon_snapshot": false, "stats_send": false,
	}
	for key, want := range wantOverlap {
		if overlap[key] != want {
			t.Errorf("%s withoutOverlapping = %v, want %v", key, overlap[key], want)
		}
	}
	if gates["update_fav"] != storage.SettingFavoriteSyncEnabled ||
		gates["update_fav_videos"] != storage.SettingFavoriteSyncEnabled ||
		gates["update_fav_videos_all"] != storage.SettingFavoriteSyncEnabled {
		t.Error("收藏夹同步类任务应绑定 favorite_sync_enabled 闸门")
	}
	if gates["human_readable_names"] != storage.SettingHumanReadableNameEnabled {
		t.Error("human_readable_names 应绑定 human_readable_name_enabled 闸门")
	}
	if gates["stats_send"] != storage.SettingUsageAnalyticsEnabled {
		t.Error("stats_send 应绑定 usage_analytics_enabled 闸门")
	}
	if gates["update_subscription"] != "" {
		t.Error("update_subscription 不应绑定 favorite_sync_enabled 闸门")
	}
	if gates["comments_download"] != "" || gates["download_queue"] != "" {
		t.Error("comments_download / download_queue 不应有闸门")
	}
}

func TestResolveTaskConfigDefaultsAndFallbacks(t *testing.T) {
	def, _ := TaskDefByKey("database_vacuum") // weekly 05:45

	// 未配置 → 默认值。
	cfg := ResolveTaskConfig(nil, def)
	if !cfg.Enabled || cfg.Frequency != FrequencyWeekly || cfg.Time != "05:45" || cfg.Cron != "45 5 * * 0" {
		t.Errorf("默认配置异常: %+v", cfg)
	}

	// 合法覆盖。
	cfg = ResolveTaskConfig(map[string]any{
		def.Key: map[string]any{"enabled": false, "frequency": "daily", "time": "01:30"},
	}, def)
	if cfg.Enabled || cfg.Frequency != FrequencyDaily || cfg.Time != "01:30" || cfg.Cron != "30 1 * * *" {
		t.Errorf("覆盖后配置异常: %+v", cfg)
	}

	// 非法 frequency / time 回落默认值（不报错、不中断调度）。
	cfg = ResolveTaskConfig(map[string]any{
		def.Key: map[string]any{"frequency": "everySecond", "time": "24:61"},
	}, def)
	if cfg.Frequency != FrequencyWeekly || cfg.Time != "05:45" || cfg.Cron != "45 5 * * 0" {
		t.Errorf("非法值未回落默认: %+v", cfg)
	}

	// 非对象 entry（如数组/字符串）按未配置处理。
	cfg = ResolveTaskConfig(map[string]any{def.Key: []any{1, 2}}, def)
	if cfg.Frequency != FrequencyWeekly || !cfg.Enabled {
		t.Errorf("非对象配置应回落默认: %+v", cfg)
	}

	// enabled 使用 PHP 真值语义（"0"/""/0 → false；"on"/1 → true）。
	for v, want := range map[any]bool{"0": false, "": false, float64(0): false, "on": true, float64(1): true, true: true} {
		cfg = ResolveTaskConfig(map[string]any{def.Key: map[string]any{"enabled": v}}, def)
		if cfg.Enabled != want {
			t.Errorf("enabled=%v 解析为 %v, want %v", v, cfg.Enabled, want)
		}
	}

	// 仅频率配置（无 time）：默认时间保持默认值；非时间型任务 time 归一为 00:00。
	minuteDef, _ := TaskDefByKey("download_queue") // everyMinute, 默认 time ""
	cfg = ResolveTaskConfig(nil, minuteDef)
	if cfg.Time != "00:00" || cfg.Cron != "* * * * *" {
		t.Errorf("每分钟任务配置异常: %+v", cfg)
	}

	// 非法默认值（防御性）回落 daily 00:00。
	broken := TaskDef{Key: "broken", DefaultFrequency: "nope", DefaultTime: "bad"}
	cfg = ResolveTaskConfig(nil, broken)
	if cfg.Frequency != FrequencyDaily || cfg.Time != "00:00" || cfg.Cron != "0 0 * * *" {
		t.Errorf("异常默认值未兜底: %+v", cfg)
	}
}

func TestNormalizeCronAndNextRun(t *testing.T) {
	cases := []struct {
		in     string
		want   string
		wantOK bool
	}{
		{"*/10 * * * *", "*/10 * * * *", true},
		{"  0   3 * * *  ", "0 3 * * *", true},
		{"0 0 * * 0", "0 0 * * 0", true},
		{"0 3 * *", "", false},
		{"0 0 3 * * *", "", false},
		{"60 * * * *", "", false},
		{"0 24 * * *", "", false},
		{"@daily", "", false},
		{"TZ=Asia/Shanghai 0 3 * * *", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, err := NormalizeCron(tc.in)
		if tc.wantOK {
			if err != nil || got != tc.want {
				t.Errorf("NormalizeCron(%q) = (%q,%v), want (%q,nil)", tc.in, got, err, tc.want)
			}
		} else if err == nil {
			t.Errorf("NormalizeCron(%q) 应报错，got %q", tc.in, got)
		}
	}

	loc := storage.DefaultLocation()
	from := time.Date(2026, 12, 28, 20, 3, 0, 0, loc)
	got, err := CronNextRun("*/10 * * * *", from)
	if err != nil || !got.Equal(time.Date(2026, 12, 28, 20, 10, 0, 0, loc)) {
		t.Errorf("CronNextRun(*/10...) = (%v,%v), want 2026-12-28 20:10", got, err)
	}
	got, err = CronNextRun("0 3 * * *", from)
	if err != nil || !got.Equal(time.Date(2026, 12, 29, 3, 0, 0, 0, loc)) {
		t.Errorf("CronNextRun(0 3 * * *) = (%v,%v), want 2026-12-29 03:00", got, err)
	}
	// UTC 输入：15:00 UTC = 上海 23:00，下一次 03:00 为次日上海 03:00（= 当日 19:00 UTC）。
	utcFrom := time.Date(2026, 12, 28, 15, 0, 0, 0, time.UTC)
	got, err = CronNextRun("0 3 * * *", utcFrom)
	if err != nil || !got.Equal(time.Date(2026, 12, 28, 19, 0, 0, 0, time.UTC)) {
		t.Errorf("CronNextRun UTC 输入 = (%v,%v), want 2026-12-28T19:00Z", got, err)
	}
	weekly, err := CronNextRun("45 5 * * 0", from)
	if err != nil || weekly.In(loc).Weekday() != time.Sunday || weekly.In(loc).Hour() != 5 || weekly.In(loc).Minute() != 45 || !weekly.After(from) {
		t.Errorf("CronNextRun 每周 = %v err=%v", weekly, err)
	}
}

func TestLegacyPresetToCronMappingTable(t *testing.T) {
	cases := []struct{ freq, timeStr, want string }{
		{FrequencyEveryMinute, "", "* * * * *"},
		{FrequencyEveryFiveMinutes, "", "*/5 * * * *"},
		{FrequencyEveryTenMinutes, "", "*/10 * * * *"},
		{FrequencyEveryThirtyMinutes, "", "*/30 * * * *"},
		{FrequencyHourly, "", "0 * * * *"},
		{FrequencyDaily, "03:00", "0 3 * * *"},
		{FrequencyWeekly, "05:45", "45 5 * * 0"},
	}
	for _, tc := range cases {
		got, err := LegacyPresetToCron(tc.freq, tc.timeStr)
		if err != nil || got != tc.want {
			t.Errorf("LegacyPresetToCron(%q,%q) = (%q,%v), want %q", tc.freq, tc.timeStr, got, err, tc.want)
		}
	}
}

func TestResolveTaskConfigCronExpressions(t *testing.T) {
	def, _ := TaskDefByKey("video_stats") // 默认 daily 05:00

	cfg := ResolveTaskConfig(map[string]any{
		def.Key: map[string]any{"enabled": false, "cron": "  */15 1-3 * * *  "},
	}, def)
	if cfg.Enabled || cfg.Cron != "*/15 1-3 * * *" || cfg.Frequency != "" || cfg.Time != "" {
		t.Errorf("显式 cron 配置异常: %+v", cfg)
	}

	// 旧 frequency 字段直接写入 5 位 Cron 也生效。
	cfg = ResolveTaskConfig(map[string]any{
		def.Key: map[string]any{"frequency": "0 2 * * 1"},
	}, def)
	if cfg.Cron != "0 2 * * 1" || cfg.Frequency != "" || cfg.Time != "" {
		t.Errorf("frequency=Cron 配置异常: %+v", cfg)
	}

	// 非法 cron 回落默认，不中断调度。
	cfg = ResolveTaskConfig(map[string]any{
		def.Key: map[string]any{"cron": "bad cron"},
	}, def)
	if cfg.Cron != "0 5 * * *" || cfg.Frequency != FrequencyDaily || cfg.Time != "05:00" {
		t.Errorf("非法 cron 回落异常: %+v", cfg)
	}

	// 旧预设 + time 透明映射。
	cfg = ResolveTaskConfig(map[string]any{
		def.Key: map[string]any{"frequency": FrequencyWeekly, "time": "05:45"},
	}, def)
	if cfg.Cron != "45 5 * * 0" || cfg.Frequency != FrequencyWeekly || cfg.Time != "05:45" {
		t.Errorf("旧预设映射异常: %+v", cfg)
	}
}

func TestSchedulerReloadCronExpressionsAndNextRun(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	sched := newTestScheduler(t, env, -1)
	env.setSetting(t, storage.SettingScheduledTasks, map[string]any{
		"video_stats":     map[string]any{"cron": "*/15 1-3 * * *"},
		"database_vacuum": map[string]any{"enabled": true, "cron": "0 2 * * 1"},
		"download_queue":  map[string]any{"cron": "not a cron"},
	})
	if err := sched.Start(ctx); err != nil {
		t.Fatalf("Start 失败: %v", err)
	}
	defer func() { _ = sched.Shutdown(context.Background()) }()
	states := sched.Snapshot()
	loc := storage.DefaultLocation()

	vs, _ := snapshotByKey(states, "video_stats")
	if vs.Cron != "*/15 1-3 * * *" || vs.Frequency != "" || vs.Time != "" {
		t.Errorf("video_stats cron 异常: %+v", vs)
	}
	next := vs.NextRun.In(loc)
	if vs.NextRun.IsZero() || next.Minute()%15 != 0 || next.Hour() < 1 || next.Hour() > 3 {
		t.Errorf("video_stats 下次执行异常: %v", next)
	}

	vac, _ := snapshotByKey(states, "database_vacuum")
	if vac.Cron != "0 2 * * 1" {
		t.Errorf("database_vacuum cron 异常: %+v", vac)
	}
	vacNext := vac.NextRun.In(loc)
	if vac.NextRun.IsZero() || vacNext.Weekday() != time.Monday || vacNext.Hour() != 2 || vacNext.Minute() != 0 {
		t.Errorf("database_vacuum 下次执行异常: %v", vacNext)
	}

	dq, _ := snapshotByKey(states, "download_queue")
	if dq.Cron != "* * * * *" || dq.Frequency != FrequencyEveryMinute {
		t.Errorf("非法 cron 应回落默认: %+v", dq)
	}
}
