package media

import (
	"testing"
	"time"
)

func mustShanghai(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load Asia/Shanghai: %v", err)
	}
	return loc
}

func TestFilterFavTimeExclude(t *testing.T) {
	loc := mustShanghai(t)
	// 固定 now = 2026-12-26 12:00:00 +08:00
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, loc)

	engineFor := func(cfg FavTimeExcludeConfig) *FilterEngine {
		return NewFilterEngine(FiltersConfig{FavTimeExclude: cfg}, FilterEngineOptions{Location: loc})
	}
	ts := func(y, m, d, h, min int) int64 {
		return time.Date(y, time.Month(m), d, h, min, 0, 0, loc).Unix()
	}

	// off
	if engineFor(FavTimeExcludeConfig{Type: "off"}).ShouldExcludeByFavTime(ts(2020, 1, 1, 0, 0), 0, now) {
		t.Error("off must not exclude")
	}

	// 1m cutoff = 2026-11-26 00:00:00 +08:00（严格小于才排除）
	oneMonth := engineFor(FavTimeExcludeConfig{Type: "1m"})
	if oneMonth.ShouldExcludeByFavTime(ts(2026, 11, 25, 23, 59), 0, now) != true {
		t.Error("before cutoff should exclude")
	}
	if oneMonth.ShouldExcludeByFavTime(ts(2026, 11, 26, 0, 0), 0, now) != false {
		t.Error("equal cutoff must not exclude (lt)")
	}
	if oneMonth.ShouldExcludeByFavTime(ts(2026, 12, 1, 0, 0), 0, now) != false {
		t.Error("after cutoff must not exclude")
	}

	// favTime 缺失回落 pubTime
	if oneMonth.ShouldExcludeByFavTime(0, ts(2026, 11, 1, 0, 0), now) != true {
		t.Error("pubTime fallback should exclude")
	}
	// 两者都缺失 → false
	if oneMonth.ShouldExcludeByFavTime(0, 0, now) {
		t.Error("missing both timestamps must not exclude")
	}

	// 3m cutoff = 2026-09-26 00:00:00 +08:00
	threeMonths := engineFor(FavTimeExcludeConfig{Type: "3m"})
	if !threeMonths.ShouldExcludeByFavTime(ts(2026, 9, 25, 23, 59), 0, now) {
		t.Error("3m before cutoff should exclude")
	}
	if threeMonths.ShouldExcludeByFavTime(ts(2026, 9, 26, 0, 0), 0, now) {
		t.Error("3m equal cutoff must not exclude")
	}

	// 6m cutoff = 2026-06-26 00:00:00 +08:00
	sixMonths := engineFor(FavTimeExcludeConfig{Type: "6m"})
	if !sixMonths.ShouldExcludeByFavTime(ts(2026, 6, 25, 23, 59), 0, now) {
		t.Error("6m before cutoff should exclude")
	}
	if sixMonths.ShouldExcludeByFavTime(ts(2026, 6, 26, 0, 0), 0, now) {
		t.Error("6m equal cutoff must not exclude")
	}

	// custom cutoff = 2026-01-01 00:00:00 +08:00
	custom := engineFor(FavTimeExcludeConfig{Type: "custom", CustomDate: "2026-01-01"})
	if !custom.ShouldExcludeByFavTime(ts(2025, 12, 31, 23, 59), 0, now) {
		t.Error("custom before cutoff should exclude")
	}
	if custom.ShouldExcludeByFavTime(ts(2026, 1, 1, 0, 0), 0, now) {
		t.Error("custom equal cutoff must not exclude")
	}
	if engineFor(FavTimeExcludeConfig{Type: "custom", CustomDate: ""}).ShouldExcludeByFavTime(ts(2000, 1, 1, 0, 0), 0, now) {
		t.Error("empty custom date must not exclude")
	}
	if engineFor(FavTimeExcludeConfig{Type: "custom", CustomDate: "bad-date"}).ShouldExcludeByFavTime(ts(2000, 1, 1, 0, 0), 0, now) {
		t.Error("invalid custom date must not exclude")
	}

	// 未知类型 → false
	if engineFor(FavTimeExcludeConfig{Type: "unknown"}).ShouldExcludeByFavTime(ts(2000, 1, 1, 0, 0), 0, now) {
		t.Error("unknown type must not exclude")
	}
}

func TestSubMonthsNoOverflowMonthEnd(t *testing.T) {
	loc := mustShanghai(t)
	// 2026-03-31 - 1m 不溢出到 03-03，应为 2026-02-28
	got := subMonthsNoOverflow(time.Date(2026, 3, 31, 15, 0, 0, 0, loc), 1)
	want := time.Date(2026, 2, 28, 15, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("subMonthsNoOverflow = %v, want %v", got, want)
	}
	// 闰年 2024-03-31 - 1m → 2024-02-29
	got = subMonthsNoOverflow(time.Date(2024, 3, 31, 0, 0, 0, 0, loc), 1)
	want = time.Date(2024, 2, 29, 0, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("leap subMonthsNoOverflow = %v, want %v", got, want)
	}
	// 跨年：2026-01-15 - 3m → 2025-10-15
	got = subMonthsNoOverflow(time.Date(2026, 1, 15, 0, 0, 0, 0, loc), 3)
	want = time.Date(2025, 10, 15, 0, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("cross-year subMonthsNoOverflow = %v, want %v", got, want)
	}
}

func TestFavTimeExcludeUsesShippedTimezoneBoundary(t *testing.T) {
	loc := mustShanghai(t)
	// UTC 2026-11-25 16:00:00 == 上海 2026-11-26 00:00:00（等于 cutoff 不排除）
	// UTC 2026-11-25 15:59:59 == 上海 2026-11-25 23:59:59（早于 cutoff 排除）
	eng := NewFilterEngine(FiltersConfig{
		FavTimeExclude: FavTimeExcludeConfig{Type: "1m"},
	}, FilterEngineOptions{Location: loc})
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, loc)
	equalBoundary := time.Date(2026, 11, 25, 16, 0, 0, 0, time.UTC).Unix()
	beforeBoundary := time.Date(2026, 11, 25, 15, 59, 59, 0, time.UTC).Unix()
	if eng.ShouldExcludeByFavTime(equalBoundary, 0, now) {
		t.Error("UTC-16:00 boundary equals Shanghai midnight cutoff, must not exclude")
	}
	if !eng.ShouldExcludeByFavTime(beforeBoundary, 0, now) {
		t.Error("one second before must exclude")
	}
}
