package media

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/logger"
)

const (
	gigabyte = int64(1024 * 1024 * 1024)
	megabyte = int64(1024 * 1024)
)

// FilterEngineOptions 注入时区、时钟与日志（测试用）。
type FilterEngineOptions struct {
	Location *time.Location
	Now      func() time.Time
	Logger   *logger.Logger
}

// FilterEngine 实现 6 类下载过滤规则（含已确认审计修复）。
type FilterEngine struct {
	cfg FiltersConfig
	loc *time.Location
	now func() time.Time
	log *logger.Logger
}

// NewFilterEngine 构造过滤引擎。
func NewFilterEngine(cfg FiltersConfig, opts FilterEngineOptions) *FilterEngine {
	e := &FilterEngine{cfg: cfg, loc: opts.Location, now: opts.Now, log: opts.Logger}
	if e.loc == nil {
		e.loc = DefaultLocation()
	}
	if e.now == nil {
		e.now = time.Now
	}
	return e
}

// NewFilterEngineFromSettings 读取 settings 并构造过滤引擎。
func NewFilterEngineFromSettings(ctx context.Context, src FilterSettingSource, opts FilterEngineOptions) (*FilterEngine, error) {
	cfg, err := LoadFiltersConfig(ctx, src)
	if err != nil {
		return nil, err
	}
	return NewFilterEngine(cfg, opts), nil
}

// Filters 返回当前过滤配置副本。
func (e *FilterEngine) Filters() FiltersConfig { return e.cfg }

// Location 返回引擎使用的时区。
func (e *FilterEngine) Location() *time.Location {
	if e != nil && e.loc != nil {
		return e.loc
	}
	return DefaultLocation()
}

func (e *FilterEngine) logWarn(msg string, args ...any) {
	if e != nil && e.log != nil {
		e.log.Warn(msg, args...)
	}
}

// ShouldExcludeByName 复刻 DownloadFilterService::shouldExcludeByName：
//   - name_exclude 缺失 → ErrNameExcludeNotSet；
//   - type == "off" → false；
//   - contains 为真值且出现在名称中 → true；
//   - regex 非空：以 PHP `/.../` 分隔语义（含未转义 "/" 视为非法）执行匹配，异常记日志返回 false；
//   - 其余 false。注意 type 只用于判断 off，contains 与 regex 按代码顺序都会尝试（对齐 PHP）。
func (e *FilterEngine) ShouldExcludeByName(name string) (bool, error) {
	if e == nil || e.cfg.NameExclude == nil {
		return false, ErrNameExcludeNotSet
	}
	cfg := e.cfg.NameExclude
	if cfg.Type == "off" {
		return false, nil
	}
	if phpTruthyString(cfg.Contains) && strings.Contains(name, cfg.Contains) {
		return true, nil
	}
	if phpTruthyString(cfg.Regex) {
		re, err := compilePHPRegex(cfg.Regex)
		if err != nil {
			e.logWarn("Regex error", "pattern", cfg.Regex, "error", err)
			return false, nil
		}
		if re.MatchString(name) {
			return true, nil
		}
	}
	return false, nil
}

// phpTruthyString 复刻 PHP 字符串布尔真值："" 与 "0" 为假。
func phpTruthyString(s string) bool {
	return s != "" && s != "0"
}

// compilePHPRegex 以 PHP preg_match('/'.$regex.'/') 语义编译正则：
// 模式内未转义的 "/" 会提前闭合分隔符 → 视为编译错误（PHP 抛异常被捕获）。
func compilePHPRegex(pattern string) (*regexp.Regexp, error) {
	escaped := false
	for _, r := range pattern {
		if r == '\\' {
			escaped = !escaped
			continue
		}
		if r == '/' && !escaped {
			return nil, errors.New("regex 含未转义的分隔符 /")
		}
		escaped = false
	}
	return regexp.Compile(pattern)
}

// ShouldExcludeBySize 复刻 DownloadFilterService::shouldExcludeBySize，
// 按审计决策 2 修正 custom_size 单位为 MB：
//   - 1GB → size > 1073741824；2GB → size > 2147483648；
//   - custom → size > custom_size * 1024 * 1024。
func (e *FilterEngine) ShouldExcludeBySize(size int64) bool {
	cfg := e.cfg.SizeExclude
	switch cfg.Type {
	case "1GB":
		return size > gigabyte
	case "2GB":
		return size > 2*gigabyte
	case "custom":
		return size > cfg.CustomSize*megabyte
	default:
		return false
	}
}

// ShouldExcludeByFav 判断收藏夹/订阅 ID 是否被 fav_exclude 命中。
// 订阅使用负 ID（-subscription.id）。
func (e *FilterEngine) ShouldExcludeByFav(favID int64) bool {
	if !e.cfg.FavExclude.Enabled {
		return false
	}
	for _, id := range e.cfg.FavExclude.Selected {
		if id == favID {
			return true
		}
	}
	return false
}

// ShouldExcludeByVideo 复刻 shouldExcludeByVideo：
// 无任何收藏夹/订阅关联 → false；只有至少存在一个关联且全部关联都被排除时才 true。
func (e *FilterEngine) ShouldExcludeByVideo(favoriteIDs, subscriptionIDs []int64) bool {
	if !e.cfg.FavExclude.Enabled {
		return false
	}
	if len(favoriteIDs) == 0 && len(subscriptionIDs) == 0 {
		return false
	}
	for _, id := range favoriteIDs {
		if !e.ShouldExcludeByFav(id) {
			return false
		}
	}
	for _, id := range subscriptionIDs {
		if !e.ShouldExcludeByFav(-id) {
			return false
		}
	}
	return true
}

// ShouldExcludeByDuration 按 video.duration（秒）判定 duration_video_exclude。
// 审计决策 2：补齐 120min → duration > 7200；custom 以分钟解释。
func (e *FilterEngine) ShouldExcludeByDuration(duration int) bool {
	return durationExcluded(e.cfg.DurationVideo, int64(duration))
}

// ShouldExcludeByDurationPart 按 video_parts.duration（秒）判定 duration_video_part_exclude。
func (e *FilterEngine) ShouldExcludeByDurationPart(duration int) bool {
	return durationExcluded(e.cfg.DurationVideoPart, int64(duration))
}

func durationExcluded(cfg DurationExcludeConfig, duration int64) bool {
	switch cfg.Type {
	case "30min":
		return duration > 1800
	case "60min":
		return duration > 3600
	case "120min":
		return duration > 7200
	case "custom":
		return duration > cfg.CustomDuration*60
	default:
		return false
	}
}
