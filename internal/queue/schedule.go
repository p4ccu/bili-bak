package queue

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/p4ccu/bili-bak/internal/storage"
)

// 7 种定时频率枚举（ScheduleConfigService::FREQUENCIES）。
const (
	FrequencyEveryMinute        = "everyMinute"
	FrequencyEveryFiveMinutes   = "everyFiveMinutes"
	FrequencyEveryTenMinutes    = "everyTenMinutes"
	FrequencyEveryThirtyMinutes = "everyThirtyMinutes"
	FrequencyHourly             = "hourly"
	FrequencyDaily              = "daily"
	FrequencyWeekly             = "weekly"
)

// frequencyOrder 是频率枚举的固定返回顺序（GET /api/system/scheduled-tasks 的 frequencies）。
var frequencyOrder = []string{
	FrequencyEveryMinute, FrequencyEveryFiveMinutes, FrequencyEveryTenMinutes,
	FrequencyEveryThirtyMinutes, FrequencyHourly, FrequencyDaily, FrequencyWeekly,
}

// frequencyCronTemplates 是频率枚举 → 标准 5 字段 Cron 模板（规则 04 §2.2）。
var frequencyCronTemplates = map[string]string{
	FrequencyEveryMinute:        "* * * * *",
	FrequencyEveryFiveMinutes:   "*/5 * * * *",
	FrequencyEveryTenMinutes:    "*/10 * * * *",
	FrequencyEveryThirtyMinutes: "*/30 * * * *",
	FrequencyHourly:             "0 * * * *",
	FrequencyDaily:              "{time} * * *",
	FrequencyWeekly:             "{time} * * 0", // 0 = Sunday
}

// scheduleTimePattern 是 `HH:MM` 合法性正则（等价 PHP `/^([01]\d|2[0-3]):[0-5]\d$/`）。
var scheduleTimePattern = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

// standardCronParser 解析标准 5 字段 Cron（分 时 日 月 周），与 Scheduler 使用同一解析选项。
var standardCronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

// parseStandardCron 校验并解析严格 5 字段 Cron（拒绝 6 字段秒级、@descriptor、TZ= 前缀等非标准写法），
// 并将 schedule 时区固定为 Asia/Shanghai（与 Scheduler 一致）。
func parseStandardCron(expr string) (cron.Schedule, string, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return nil, "", fmt.Errorf("queue: 非法 Cron 表达式 %q（需为 5 位：分 时 日 月 周）", expr)
	}
	normalized := strings.Join(fields, " ")
	sched, err := standardCronParser.Parse(normalized)
	if err != nil {
		return nil, normalized, fmt.Errorf("queue: 非法 Cron 表达式 %q: %w", expr, err)
	}
	if spec, ok := sched.(*cron.SpecSchedule); ok {
		if loc := storage.DefaultLocation(); loc != nil {
			spec.Location = loc
		}
	}
	return sched, normalized, nil
}

// NormalizeCron 校验并规范化标准 5 位 Cron 表达式（分 时 日 月 周）。
// 合法返回空白统一为单空格的表达式；非法返回清晰错误。
func NormalizeCron(expr string) (string, error) {
	_, normalized, err := parseStandardCron(expr)
	if err != nil {
		return "", err
	}
	return normalized, nil
}

// CronNextRun 计算标准 5 位 Cron 表达式在 from 之后的下一次触发时间（Asia/Shanghai）。
func CronNextRun(expr string, from time.Time) (time.Time, error) {
	sched, _, err := parseStandardCron(expr)
	if err != nil {
		return time.Time{}, err
	}
	if from.IsZero() {
		from = time.Now()
	}
	return sched.Next(from), nil
}

// LegacyPresetToCron 将 7 个旧频率常量（+ HH:MM）透明映射为标准 5 位 Cron 表达式；
// 等价于 CronFor，供旧数据兼容解析/表单回显复用。
func LegacyPresetToCron(frequency, timeStr string) (string, error) {
	return CronFor(frequency, timeStr)
}

// FrequencyNames 返回 7 种频率枚举（副本，固定顺序）。
func FrequencyNames() []string {
	return append([]string(nil), frequencyOrder...)
}

// IsValidFrequency 判断频率枚举是否合法。
func IsValidFrequency(frequency string) bool {
	_, ok := frequencyCronTemplates[frequency]
	return ok
}

// TimeToCron 将 `HH:MM` 转换为 Cron 的「分 时」片段（等价 PHP timeToCron：去前导零）。
// 例："04:00" → "0 4"；"05:45" → "45 5"。非法值返回 ("", false)。
func TimeToCron(timeStr string) (string, bool) {
	if !scheduleTimePattern.MatchString(timeStr) {
		return "", false
	}
	parts := strings.SplitN(timeStr, ":", 2)
	hour, err := strconv.Atoi(parts[0])
	if err != nil {
		return "", false
	}
	minute, err := strconv.Atoi(parts[1])
	if err != nil {
		return "", false
	}
	return strconv.Itoa(minute) + " " + strconv.Itoa(hour), true
}

// CronFor 将（频率枚举, HH:MM）映射为标准 5 字段 Cron 表达式（时区由 Scheduler 锁定 Asia/Shanghai）。
func CronFor(frequency, timeStr string) (string, error) {
	tpl, ok := frequencyCronTemplates[frequency]
	if !ok {
		return "", fmt.Errorf("queue: 未知频率枚举 %q", frequency)
	}
	if !strings.Contains(tpl, "{time}") {
		return tpl, nil
	}
	timeCron, ok := TimeToCron(timeStr)
	if !ok {
		return "", fmt.Errorf("queue: 非法时间 %q（应为 HH:MM）", timeStr)
	}
	return strings.ReplaceAll(tpl, "{time}", timeCron), nil
}

// TaskDef 是一项定时任务的注册表定义（ScheduleConfigService::TASKS + routes/console.php）。
type TaskDef struct {
	Key              string
	Name             string
	Description      string
	DefaultFrequency string
	DefaultTime      string
	// WithoutOverlapping 对应原 `withoutOverlapping()`：执行期间持有 go_locks `schedule:{key}`。
	WithoutOverlapping bool
	// GateSetting 对应原 `$taskGate` 的运行时设置闸门（空串表示无闸门）。
	GateSetting storage.SettingKey
}

// ScheduledTasks 是全部 18 项定时任务注册表（顺序与 ScheduleConfigService::TASKS 一致）。
var ScheduledTasks = []TaskDef{
	{"update_fav", "收藏夹同步", "定时同步收藏夹基础信息与封面", FrequencyEveryTenMinutes, "",
		true, storage.SettingFavoriteSyncEnabled},
	{"update_fav_videos", "收藏视频增量更新", "按页增量同步收藏夹视频", FrequencyEveryTenMinutes, "",
		true, storage.SettingFavoriteSyncEnabled},
	{"update_fav_videos_all", "收藏视频全量同步", "全量同步全部收藏夹视频分页", FrequencyDaily, "04:00",
		true, storage.SettingFavoriteSyncEnabled},
	{"fix_invalid_fav_videos", "失效视频修复", "修复收藏视频中的失效记录", FrequencyDaily, "04:00",
		true, ""},
	{"comments_download", "评论批量下载", "按\"评论下载设置\"批量下载/增量刷新视频评论，任务错峰投递避免堆积",
		FrequencyDaily, "03:00", false, ""},
	{"video_stats", "播放量更新", "自动更新视频播放量等统计信息", FrequencyDaily, "05:00",
		true, ""},
	{"update_subscription", "订阅更新", "同步订阅 UP/合集/系列更新", FrequencyEveryTenMinutes, "",
		true, ""},
	{"download_queue", "下载队列处理", "调度 download_queue 下载任务", FrequencyEveryMinute, "",
		true, ""},
	{"human_readable_names", "可读文件名", "整理 Emby 目录硬链接文件名", FrequencyDaily, "06:00",
		true, storage.SettingHumanReadableNameEnabled},
	{"cover_scan", "封面扫描", "扫描本地缺失封面并下载", FrequencyHourly, "",
		false, ""},
	{"no_parts_valid", "无效视频清理", "检查无有效分 P 的视频状态", FrequencyHourly, "",
		false, ""},
	{"freeze_fix", "冻结状态修复", "修复视频冻结状态", FrequencyDaily, "00:00",
		true, ""},
	{"system_stats", "系统统计", "计算系统用量指标缓存", FrequencyDaily, "06:00",
		true, ""},
	{"rotate_system_logs", "日志瘦身", "日志超过 50MB 时保留末 5000 行", FrequencyDaily, "03:30",
		false, ""},
	{"database_analyze", "数据库统计更新", "执行 SQLite ANALYZE", FrequencyDaily, "03:40",
		true, ""},
	{"database_vacuum", "数据库空间回收", "执行 SQLite VACUUM", FrequencyWeekly, "05:45",
		true, ""},
	{"horizon_snapshot", "队列监控快照", "记录 go_jobs 队列监控快照", FrequencyEveryMinute, "",
		false, ""},
	{"stats_send", "使用统计上报", "usage_analytics_enabled=on 时上报使用统计", FrequencyDaily, "00:00",
		false, storage.SettingUsageAnalyticsEnabled},
}

// ScheduledTaskDefs 返回 18 项任务定义（副本）。
func ScheduledTaskDefs() []TaskDef {
	return append([]TaskDef(nil), ScheduledTasks...)
}

// TaskDefByKey 按任务键查找定义。
func TaskDefByKey(key string) (TaskDef, bool) {
	key = strings.TrimSpace(key)
	for _, def := range ScheduledTasks {
		if def.Key == key {
			return def, true
		}
	}
	return TaskDef{}, false
}

// TaskConfig 是任务在 `settings.scheduled_tasks` 与默认值合并后的生效配置。
type TaskConfig struct {
	Key                string
	Enabled            bool
	Frequency          string
	Time               string
	Cron               string
	WithoutOverlapping bool
	GateSetting        storage.SettingKey
	Def                TaskDef
}

// ResolveTaskConfig 解析 `settings.scheduled_tasks[key]` 与默认值合并后的生效配置：
//   - 新格式：`cron` 为合法标准 5 位 Cron 表达式时直接生效（此时 Frequency/Time 留空，仅保留向后兼容字段）；
//   - 兼容旧格式：`frequency` 可为 7 个旧预设常量（配合 `time` 的 HH:MM 映射），
//     也可直接写入合法 5 位 Cron（同样按 Cron 生效）；
//   - enabled 缺省为 true，非布尔按 PHP 真值判断；
//   - 非法/缺省配置回落任务默认值，绝不中断整张调度表；
//   - 最终 `Cron` 恒为合法的 5 位 Cron 表达式。
func ResolveTaskConfig(configured map[string]any, def TaskDef) TaskConfig {
	cfg := TaskConfig{
		Key:                def.Key,
		Enabled:            true,
		Frequency:          def.DefaultFrequency,
		Time:               def.DefaultTime,
		WithoutOverlapping: def.WithoutOverlapping,
		GateSetting:        def.GateSetting,
		Def:                def,
	}
	var entry map[string]any
	if configured != nil {
		if entryRaw, ok := configured[def.Key]; ok {
			entry, _ = entryRaw.(map[string]any)
		}
	}
	if entry != nil {
		if v, has := entry["enabled"]; has {
			cfg.Enabled = phpTruthy(v)
		}
		// 1) 新 cron 字段优先；2) 旧 frequency 字段若为 5 位 Cron 也直接生效
		for _, field := range []string{"cron", "frequency"} {
			v, has := entry[field]
			if !has {
				continue
			}
			s, okStr := v.(string)
			if !okStr {
				continue
			}
			if normalized, err := NormalizeCron(s); err == nil {
				cfg.Cron = normalized
				cfg.Frequency = ""
				cfg.Time = ""
				return cfg
			}
			if field == "frequency" && IsValidFrequency(s) {
				cfg.Frequency = s
			}
		}
		if v, has := entry["time"]; has {
			if s, okStr := v.(string); okStr && scheduleTimePattern.MatchString(s) {
				cfg.Time = s
			}
		}
	}
	if cfg.Time == "" {
		cfg.Time = "00:00"
	}
	if !IsValidFrequency(cfg.Frequency) || !scheduleTimePattern.MatchString(cfg.Time) {
		// 兜底：默认值本身异常时回落 daily 00:00，避免单个任务配置破坏整张调度表。
		cfg.Frequency = FrequencyDaily
		cfg.Time = "00:00"
	}
	cronExpr, err := CronFor(cfg.Frequency, cfg.Time)
	if err != nil {
		cfg.Frequency = FrequencyDaily
		cfg.Time = "00:00"
		cronExpr = "0 0 * * *"
	}
	cfg.Cron = cronExpr
	return cfg
}

// phpTruthy 复刻 PHP 布尔真值：null、false、0、0.0、"0"、""、空数组/空对象为假。
func phpTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != "" && x != "0"
	case float64:
		return x != 0
	case int:
		return x != 0
	case int64:
		return x != 0
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	default:
		return true
	}
}
