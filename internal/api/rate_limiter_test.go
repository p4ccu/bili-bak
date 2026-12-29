package api

import (
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestMemoryRateLimiterDefaultsAndWindowRecovery(t *testing.T) {
	for _, w := range []time.Duration{0, -time.Second} {
		l := newMemoryRateLimiter(w)
		if l.window != time.Minute {
			t.Fatalf("newMemoryRateLimiter(%v).window = %v, want 1m", w, l.window)
		}
		if l.windows == nil || l.now == nil {
			t.Fatal("limiter 初始字段未初始化")
		}
	}
	l := newMemoryRateLimiter(1500 * time.Millisecond)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	l.now = func() time.Time { return now }

	if allowed, retry := l.allow("k", 2); !allowed || retry != 0 {
		t.Fatalf("第 1 次 allow = (%v,%d), want (true,0)", allowed, retry)
	}
	if allowed, retry := l.allow("k", 2); !allowed || retry != 0 {
		t.Fatalf("第 2 次 allow = (%v,%d), want (true,0)", allowed, retry)
	}
	// 超限：Retry-After = ceil(剩余秒数)，且固定窗口不被命中延长。
	if allowed, retry := l.allow("k", 2); allowed || retry != 2 {
		t.Fatalf("第 3 次 allow = (%v,%d), want (false,2)", allowed, retry)
	}
	now = now.Add(600 * time.Millisecond)
	if allowed, retry := l.allow("k", 2); allowed || retry != 1 {
		t.Fatalf("剩余 0.9s allow = (%v,%d), want (false,1)", allowed, retry)
	}
	// 其他 key 互不影响。
	if allowed, retry := l.allow("other", 2); !allowed || retry != 0 {
		t.Fatalf("other key allow = (%v,%d), want (true,0)", allowed, retry)
	}
	// 窗口到期边界 now == resetAt 时恢复。
	now = now.Add(900 * time.Millisecond)
	if !now.Equal(l.windows["k"].resetAt) {
		t.Fatalf("测试时钟未对齐窗口边界: now=%v reset=%v", now, l.windows["k"].resetAt)
	}
	if allowed, retry := l.allow("k", 2); !allowed || retry != 0 {
		t.Fatalf("窗口恢复 allow = (%v,%d), want (true,0)", allowed, retry)
	}
	// clear 后计数立即清零。
	l.clear("k")
	if allowed, retry := l.allow("k", 2); !allowed || retry != 0 {
		t.Fatalf("clear 后 allow = (%v,%d), want (true,0)", allowed, retry)
	}
	l.clear("never-existed")
}

func TestMemoryRateLimiterZeroAndNegativeMax(t *testing.T) {
	l := newMemoryRateLimiter(time.Minute)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	l.now = func() time.Time { return now }
	for _, max := range []int{0, -1, -100} {
		key := "max-" + string(rune('0'+len(t.Name())))
		allowed, retry := l.allow(key, max)
		if allowed || retry < 1 {
			t.Fatalf("max=%d allow = (%v,%d), want (false, >=1)", max, allowed, retry)
		}
		// 负数/零 max 下窗口仍应被创建，但 count 不增长。
		if w, ok := l.windows[key]; !ok || w.count != 0 {
			t.Fatalf("max=%d 窗口状态 = %+v ok=%v", max, w, ok)
		}
	}
	if allowed, _ := l.allow("single", 1); !allowed {
		t.Fatal("max=1 首次应允许")
	}
	if allowed, retry := l.allow("single", 1); allowed || retry != 60 {
		t.Fatalf("max=1 第二次 = (%v,%d), want (false,60)", allowed, retry)
	}
}

func TestMemoryRateLimiterConcurrentBurstAndRecovery(t *testing.T) {
	l := newMemoryRateLimiter(time.Minute)
	now := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	var clockMu sync.Mutex
	l.now = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	const (
		workers = 200
		max     = 10
	)
	var allowedCount atomic.Int64
	var deniedCount atomic.Int64
	var badRetry atomic.Int64
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			allowed, retry := l.allow("hot", max)
			if allowed {
				allowedCount.Add(1)
				if retry != 0 {
					badRetry.Add(1)
				}
				return
			}
			deniedCount.Add(1)
			if retry < 1 || retry > 60 {
				badRetry.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if got := allowedCount.Load(); got != max {
		t.Fatalf("并发突发允许次数=%d, want %d", got, max)
	}
	if got := deniedCount.Load(); got != workers-max {
		t.Fatalf("并发突发拒绝次数=%d, want %d", got, workers-max)
	}
	if got := badRetry.Load(); got != 0 {
		t.Fatalf("异常 retryAfter 次数=%d", got)
	}
	l.mu.Lock()
	win := l.windows["hot"]
	l.mu.Unlock()
	if win == nil || win.count != max || !win.resetAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("并发后窗口 = %+v", win)
	}

	// 窗口恢复后新一轮突发重新拥有完整配额。
	clockMu.Lock()
	now = now.Add(time.Minute)
	clockMu.Unlock()
	allowedCount.Store(0)
	deniedCount.Store(0)
	var wg2 sync.WaitGroup
	start2 := make(chan struct{})
	for i := 0; i < max+5; i++ {
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			<-start2
			if ok, _ := l.allow("hot", max); ok {
				allowedCount.Add(1)
			} else {
				deniedCount.Add(1)
			}
		}()
	}
	close(start2)
	wg2.Wait()
	if allowedCount.Load() != max || deniedCount.Load() != 5 {
		t.Fatalf("窗口恢复后突发 allowed=%d denied=%d, want %d/5", allowedCount.Load(), deniedCount.Load(), max)
	}
}

// 回归：限流器在窗口数量达到阈值后清理过期窗口，避免长跑内存无限增长。
func TestMemoryRateLimiterPrunesExpiredWindows(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	l := newMemoryRateLimiter(time.Minute)
	l.now = func() time.Time { return now }

	for i := 0; i < rateLimiterPruneThreshold+10; i++ {
		key := "client-" + strconv.Itoa(i)
		if allowed, _ := l.allow(key, 5); !allowed {
			t.Fatalf("首次请求 %s 应放行", key)
		}
	}
	if got := len(l.windows); got < rateLimiterPruneThreshold {
		t.Fatalf("窗口数 = %d, want >= %d", got, rateLimiterPruneThreshold)
	}

	// 窗口全部过期后，再来一次请求触发清理：旧窗口被移除，仅保留新窗口。
	now = now.Add(2 * time.Minute)
	if allowed, _ := l.allow("fresh-client", 5); !allowed {
		t.Fatal("过期后新客户端应放行")
	}
	if got := len(l.windows); got != 1 {
		t.Fatalf("清理后窗口数 = %d, want 1", got)
	}
	if _, ok := l.windows["fresh-client"]; !ok {
		t.Error("新窗口应保留")
	}
}
