package api

import (
	"math"
	"sync"
	"time"
)

type rateWindow struct {
	count   int
	resetAt time.Time
}

// memoryRateLimiter 近似 Laravel RateLimiter（fixed window，hit 时延长窗口）。
type memoryRateLimiter struct {
	mu        sync.Mutex
	windows   map[string]*rateWindow
	now       func() time.Time
	window    time.Duration
	lastPrune time.Time
}

// rateLimiterPruneThreshold 达到该窗口数量后触发一次过期窗口清理，避免长跑 map 无限增长。
const rateLimiterPruneThreshold = 1024

func newMemoryRateLimiter(window time.Duration) *memoryRateLimiter {
	if window <= 0 {
		window = time.Minute
	}
	return &memoryRateLimiter{
		windows: make(map[string]*rateWindow),
		now:     time.Now,
		window:  window,
	}
}

// pruneLocked 清理已过期的窗口（调用方已持有 l.mu）。
func (l *memoryRateLimiter) pruneLocked(now time.Time) {
	for k, w := range l.windows {
		if !now.Before(w.resetAt) {
			delete(l.windows, k)
		}
	}
	l.lastPrune = now
}

// allow 检查 key 是否未超限并计入一次请求；超限返回 allowed=false 与 Retry-After 秒数。
func (l *memoryRateLimiter) allow(key string, max int) (allowed bool, retryAfter int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	// 达到阈值且距上次清理超过一个窗口时清理过期项（限频，避免每次请求都全表扫）。
	if len(l.windows) >= rateLimiterPruneThreshold &&
		(l.lastPrune.IsZero() || now.Sub(l.lastPrune) >= l.window) {
		l.pruneLocked(now)
	}
	w, ok := l.windows[key]
	if !ok || !now.Before(w.resetAt) {
		w = &rateWindow{count: 0, resetAt: now.Add(l.window)}
		l.windows[key] = w
	}
	if w.count >= max {
		secs := int(math.Ceil(w.resetAt.Sub(now).Seconds()))
		if secs < 1 {
			secs = 1
		}
		return false, secs
	}
	w.count++
	return true, 0
}

func (l *memoryRateLimiter) clear(key string) {
	l.mu.Lock()
	delete(l.windows, key)
	l.mu.Unlock()
}
