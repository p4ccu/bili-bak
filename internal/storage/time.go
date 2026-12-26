// 时间兼容层：SQLite 历史数据混用多种时间格式（红线 9）。
//   - 数据库存 `Y-m-d H:i:s`（Asia/Shanghai 本地时间）、UTC ISO-8601、Unix 秒数值、空串与 NULL；
//   - 输出按字段区分 4 种显式 JSON 格式：Unix 秒 / UTC ISO（6 位微秒）/ 本地 `Y-m-d H:i` / 原始字符串。
package storage

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata"
)

var (
	defaultLocMu sync.RWMutex
	defaultLoc   = mustLocation("Asia/Shanghai")
)

func mustLocation(name string) *time.Location {
	if loc, err := time.LoadLocation(name); err == nil {
		return loc
	}
	return time.UTC
}

// SetDefaultLocation 设置历史无时区时间的解析与输出时区（main 中由 APP_TIMEZONE 注入）。
func SetDefaultLocation(loc *time.Location) {
	if loc == nil {
		return
	}
	defaultLocMu.Lock()
	defaultLoc = loc
	defaultLocMu.Unlock()
}

// DefaultLocation 返回当前默认时区（默认 Asia/Shanghai）。
func DefaultLocation() *time.Location {
	defaultLocMu.RLock()
	defer defaultLocMu.RUnlock()
	return defaultLoc
}

// FlexTime 是 SQLite 混合历史时间列的通用扫描目标。
type FlexTime struct {
	Time  time.Time
	Valid bool
}

// ParseFlexTime 解析任意受支持的历史时间值（nil/空串 → 无效）。
func ParseFlexTime(src any) (FlexTime, error) {
	return parseFlexTime(src)
}

func parseFlexTime(src any) (FlexTime, error) {
	switch v := src.(type) {
	case nil:
		return FlexTime{}, nil
	case FlexTime:
		return v, nil
	case time.Time:
		if v.IsZero() {
			return FlexTime{}, nil
		}
		return FlexTime{Time: normalizeDriverTime(v), Valid: true}, nil
	case int64:
		return FlexTime{Time: time.Unix(v, 0), Valid: true}, nil
	case int:
		return FlexTime{Time: time.Unix(int64(v), 0), Valid: true}, nil
	case float64:
		return FlexTime{Time: time.Unix(int64(v), 0), Valid: true}, nil
	case json.Number:
		return parseTimeString(string(v))
	case []byte:
		return parseTimeString(string(v))
	case string:
		return parseTimeString(v)
	default:
		return FlexTime{}, fmt.Errorf("storage: 不支持的时间值类型 %T", src)
	}
}

func parseTimeString(s string) (FlexTime, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return FlexTime{}, nil
	}
	// 历史脏数据占位（MySQL 风格零日期）按无效处理
	if strings.HasPrefix(s, "0000-00-00") {
		return FlexTime{}, nil
	}
	if isDigits(s) {
		if sec, err := strconv.ParseInt(s, 10, 64); err == nil {
			return FlexTime{Time: time.Unix(sec, 0), Valid: true}, nil
		}
	}
	// 带时区/UTC ISO（RFC3339Nano 同时兼容带与不带小数秒）
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05Z07:00"} {
		if t, err := time.Parse(layout, s); err == nil {
			return FlexTime{Time: t, Valid: true}, nil
		}
	}
	// 无时区：按应用时区（默认 Asia/Shanghai）解析
	for _, layout := range []string{
		"2006-01-02 15:04:05.999999999",
		"2006-01-02T15:04:05.999999999",
		"2006-01-02 15:04",
		"2006-01-02",
	} {
		if t, err := time.ParseInLocation(layout, s, DefaultLocation()); err == nil {
			return FlexTime{Time: t, Valid: true}, nil
		}
	}
	return FlexTime{}, fmt.Errorf("storage: 无法解析时间字符串 %q", s)
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// normalizeDriverTime 消除 modernc.org/sqlite 对 DATE/DATETIME/TIMESTAMP 列的自动时间解析差异：
// 驱动用 time.Parse 解析无时区文本（历史数据均为 Asia/Shanghai 本地 Y-m-d H:i:s 墙钟），
// 得到的是 UTC location 的 time.Time；这里按其墙钟分量在默认时区重建，
// 与 PDO 返回原始字符串 + Laravel 按应用时区解析的语义保持一致。
// 显式带非 UTC 偏移的值（fixed zone）保留原时间点。
func normalizeDriverTime(t time.Time) time.Time {
	if t.Location() == time.UTC {
		y, m, d := t.Date()
		hh, mm, ss := t.Clock()
		return time.Date(y, m, d, hh, mm, ss, t.Nanosecond(), DefaultLocation())
	}
	return t
}

// wallClockString 将驱动解析后的 time.Time 还原为原始墙钟文本（用于 RawTime 保真）。
func wallClockString(t time.Time) string {
	if t.Location() == time.UTC {
		if t.Nanosecond() == 0 {
			return t.Format("2006-01-02 15:04:05")
		}
		return t.Format("2006-01-02 15:04:05.999999999")
	}
	return t.Format("2006-01-02 15:04:05Z07:00")
}

// Scan 实现 sql.Scanner（database/sql 传入 nil/string/[]byte/int64/float64/time.Time）。
func (t *FlexTime) Scan(src any) error {
	parsed, err := parseFlexTime(src)
	if err != nil {
		return err
	}
	*t = parsed
	return nil
}

// Value 实现 driver.Valuer：写回本地 `Y-m-d H:i:s`；无效写 NULL。
func (t FlexTime) Value() (driver.Value, error) {
	if !t.Valid {
		return nil, nil
	}
	return t.Time.In(DefaultLocation()).Format("2006-01-02 15:04:05"), nil
}

// UnixTime 输出 Unix 秒整数（无效 → JSON null）：
// videos.pubtime / videos.fav_time / favorite_lists.ctime / favorite_lists.mtime。
type UnixTime struct {
	FlexTime
}

// UnixTimeFrom 构造 UnixTime。
func UnixTimeFrom(t time.Time) UnixTime {
	if t.IsZero() {
		return UnixTime{}
	}
	return UnixTime{FlexTime: FlexTime{Time: t, Valid: true}}
}

func (t UnixTime) MarshalJSON() ([]byte, error) {
	if !t.Valid {
		return []byte("null"), nil
	}
	return []byte(strconv.FormatInt(t.Time.Unix(), 10)), nil
}

func (t *UnixTime) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		*t = UnixTime{}
		return nil
	}
	var sec int64
	if err := json.Unmarshal(trimmed, &sec); err == nil {
		*t = UnixTime{FlexTime: FlexTime{Time: time.Unix(sec, 0), Valid: true}}
		return nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return fmt.Errorf("storage: UnixTime 无法解析 %s: %w", string(trimmed), err)
	}
	parsed, err := parseTimeString(s)
	if err != nil {
		return err
	}
	*t = UnixTime{FlexTime: parsed}
	return nil
}

// UTCTime 输出 UTC ISO-8601（6 位微秒，`2006-01-02T15:04:05.000000Z`）：
// comments.ctime / created_at / updated_at 等 Eloquent datetime cast 字段。
type UTCTime struct {
	FlexTime
}

// UTCTimeFormat 是 Laravel serializeDate 输出格式（UTC 微秒）。
const UTCTimeFormat = "2006-01-02T15:04:05.000000Z"

func (t UTCTime) MarshalJSON() ([]byte, error) {
	if !t.Valid {
		return []byte("null"), nil
	}
	return json.Marshal(t.Time.UTC().Format(UTCTimeFormat))
}

func (t *UTCTime) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		*t = UTCTime{}
		return nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return err
	}
	parsed, err := parseTimeString(s)
	if err != nil {
		return err
	}
	*t = UTCTime{FlexTime: parsed}
	return nil
}

// LocalMinuteTime 输出应用时区 `2006-01-02 15:04`（subscriptions.last_check_at）。
type LocalMinuteTime struct {
	FlexTime
}

// LocalMinuteFormat 是 datetime:Y-m-d H:i cast 的输出格式。
const LocalMinuteFormat = "2006-01-02 15:04"

func (t LocalMinuteTime) MarshalJSON() ([]byte, error) {
	if !t.Valid {
		return []byte("null"), nil
	}
	return json.Marshal(t.Time.In(DefaultLocation()).Format(LocalMinuteFormat))
}

// RawTime 原样保留数据库字符串（如 videos.comments_updated_at 无 cast 时间列）。
type RawTime struct {
	Raw  string
	Null bool
}

func (t *RawTime) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		t.Raw, t.Null = "", true
	case string:
		t.Raw, t.Null = v, false
	case []byte:
		t.Raw, t.Null = string(v), false
	case time.Time:
		t.Raw, t.Null = wallClockString(v), false
	case int64:
		t.Raw, t.Null = strconv.FormatInt(v, 10), false
	default:
		return fmt.Errorf("storage: RawTime 不支持的类型 %T", src)
	}
	return nil
}

func (t RawTime) Value() (driver.Value, error) {
	if t.Null {
		return nil, nil
	}
	return t.Raw, nil
}

func (t RawTime) MarshalJSON() ([]byte, error) {
	if t.Null {
		return []byte("null"), nil
	}
	return json.Marshal(t.Raw)
}

func (t RawTime) String() string {
	if t.Null {
		return ""
	}
	return t.Raw
}

// 编译期断言：FlexTime 满足 sql.Scanner / driver.Valuer。
var (
	_ interface{ Scan(any) error } = (*FlexTime)(nil)
	_ driver.Valuer                = FlexTime{}
)
