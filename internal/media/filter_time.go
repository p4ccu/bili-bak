package media

import (
	"strings"
	"time"
)

// ShouldExcludeByFavTime 复刻 shouldExcludeByFavTime（Asia/Shanghai 截止日公式）：
//   - 取 favTime，缺失（0）回落到 pubTime；两者都缺失 → false；
//   - cutoff：1m/3m/6m 用 subMonthsNoOverflow + startOfDay；custom 用 Y-m-d 当日 00:00:00；
//   - 返回 favTime 严格早于（lt）cutoff。
func (e *FilterEngine) ShouldExcludeByFavTime(favTime, pubTime int64, now time.Time) bool {
	cfg := e.cfg.FavTimeExclude
	if cfg.Type == "" || cfg.Type == "off" {
		return false
	}
	ts := favTime
	if ts == 0 {
		ts = pubTime
	}
	if ts == 0 {
		return false
	}
	if now.IsZero() {
		now = e.now()
	}
	loc := e.Location()
	now = now.In(loc)

	var cutoff time.Time
	switch cfg.Type {
	case "1m":
		cutoff = startOfDay(subMonthsNoOverflow(now, 1))
	case "3m":
		cutoff = startOfDay(subMonthsNoOverflow(now, 3))
	case "6m":
		cutoff = startOfDay(subMonthsNoOverflow(now, 6))
	case "custom":
		if strings.TrimSpace(cfg.CustomDate) == "" {
			return false
		}
		parsed, err := time.ParseInLocation("2006-01-02", cfg.CustomDate, loc)
		if err != nil {
			return false
		}
		cutoff = startOfDay(parsed)
	default:
		return false
	}
	return time.Unix(ts, 0).Before(cutoff)
}

// subMonthsNoOverflow 复刻 Carbon::subMonthsNoOverflow（月减法不溢出：3/31 - 1m → 2/28）。
func subMonthsNoOverflow(t time.Time, months int) time.Time {
	y, m, d := t.Date()
	hh, mm, ss := t.Clock()
	total := y*12 + int(m) - 1 - months
	ty := total / 12
	tm := total % 12
	if tm < 0 {
		tm += 12
		ty--
	}
	targetMonth := time.Month(tm + 1)
	lastDay := time.Date(ty, targetMonth+1, 0, 0, 0, 0, 0, t.Location()).Day()
	if d > lastDay {
		d = lastDay
	}
	return time.Date(ty, targetMonth, d, hh, mm, ss, t.Nanosecond(), t.Location())
}

func startOfDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}
