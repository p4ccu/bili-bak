package bilibili

import (
	"testing"
	"time"
)

func TestCircuitBreakerLifecycle(t *testing.T) {
	clock := testClock()
	breaker := NewCircuitBreaker(BreakerConfig{
		BaseCooldown: 10 * time.Second,
		MaxCooldown:  40 * time.Second,
		Now:          clock.Now,
	})
	if err := breaker.ErrorSnapshot(); err != nil {
		t.Fatalf("初始不应打开: %+v", err)
	}

	until := breaker.Trip("HTTP 412", "/nav")
	if !until.Equal(clock.Now().Add(10 * time.Second)) {
		t.Fatalf("until=%v", until)
	}
	st := breaker.Status()
	if !st.Open || st.Remaining != 10*time.Second || st.Reason != "HTTP 412" || st.Source != "/nav" || st.Strikes != 1 {
		t.Fatalf("状态错误: %+v", st)
	}
	if err := breaker.ErrorSnapshot(); err == nil || err.Remaining != 10*time.Second {
		t.Fatalf("ErrorSnapshot=%+v", err)
	}

	// 已打开时重复 Trip 不延长冷却、不增加 strikes（防并发 412 雪崩放大）。
	clock.Advance(4 * time.Second)
	if got := breaker.Trip("again", "/other"); !got.Equal(clock.Now().Add(6 * time.Second)) {
		t.Fatalf("重复 Trip 改变了冷却: %v", got)
	}
	st = breaker.Status()
	if st.Strikes != 1 || st.Remaining != 6*time.Second || st.Reason != "HTTP 412" {
		t.Fatalf("重复 Trip 后状态错误: %+v", st)
	}

	// 自然到期自动恢复，但保留 strikes 用于连续失败指数退避。
	clock.Advance(6 * time.Second)
	st = breaker.Status()
	if st.Open || st.Remaining != 0 || !st.Until.IsZero() {
		t.Fatalf("到期后应关闭: %+v", st)
	}
	if st.Strikes != 1 {
		t.Fatalf("到期后 strikes=%d, want 1", st.Strikes)
	}
	if got := breaker.Trip("second", "/x"); !got.Equal(clock.Now().Add(20 * time.Second)) {
		t.Fatalf("第二次冷却 want 20s, got %v", got)
	}
	clock.Advance(20 * time.Second)
	if got := breaker.Trip("third", "/x"); !got.Equal(clock.Now().Add(40 * time.Second)) {
		t.Fatalf("第三次冷却 want 40s, got %v", got)
	}
	clock.Advance(40 * time.Second)
	if got := breaker.Trip("fourth", "/x"); !got.Equal(clock.Now().Add(40 * time.Second)) {
		t.Fatalf("冷却上限应为 40s, got %v", got)
	}

	// 成功请求重置连续计数；之后从基础冷却重新开始。
	clock.Advance(40 * time.Second)
	breaker.RecordSuccess()
	if breaker.Status().Strikes != 0 {
		t.Fatalf("RecordSuccess 后 strikes=%d", breaker.Status().Strikes)
	}
	if got := breaker.Trip("fresh", "/x"); !got.Equal(clock.Now().Add(10 * time.Second)) {
		t.Fatalf("重置后首次冷却 want 10s, got %v", got)
	}

	// TripFor 显式冷却；Reset 手动恢复并清空历史。
	if got := breaker.TripFor(3*time.Second, "manual", "/y"); !got.Equal(clock.Now().Add(10 * time.Second)) {
		t.Fatalf("已打开时 TripFor 较短冷却不应缩短: %v", got)
	}
	clock.Advance(10 * time.Second)
	if got := breaker.TripFor(3*time.Second, "manual", "/y"); !got.Equal(clock.Now().Add(3 * time.Second)) {
		t.Fatalf("TripFor want now+3s, got %v", got)
	}
	breaker.Reset()
	st = breaker.Status()
	if st.Open || st.Strikes != 0 || st.Reason != "" || st.Source != "" || !st.TrippedAt.IsZero() {
		t.Fatalf("Reset 后状态错误: %+v", st)
	}
}

func TestCircuitBreakerOnTripCallback(t *testing.T) {
	clock := testClock()
	type tripEvent struct {
		until  time.Time
		reason string
		source string
	}
	var events []tripEvent
	var breaker *CircuitBreaker
	breaker = NewCircuitBreaker(BreakerConfig{
		BaseCooldown: 10 * time.Second,
		MaxCooldown:  40 * time.Second,
		Now:          clock.Now,
		OnTrip: func(until time.Time, reason, source string) {
			// 回调在锁外执行：这里读取 breaker 状态不应死锁。
			_ = breaker.Status()
			events = append(events, tripEvent{until: until, reason: reason, source: source})
		},
	})

	until := breaker.Trip("HTTP 412", "/x/v3/fav/resource/list")
	if len(events) != 1 {
		t.Fatalf("首次 Trip 应触发一次回调: %+v", events)
	}
	if !events[0].until.Equal(until) || events[0].reason != "HTTP 412" || events[0].source != "/x/v3/fav/resource/list" {
		t.Fatalf("回调内容错误: %+v", events[0])
	}

	// 已打开时重复 Trip 不延长冷却，也不应重复触发回调。
	breaker.Trip("again", "/other")
	if len(events) != 1 {
		t.Fatalf("已打开时重复 Trip 不应重复回调: %+v", events)
	}

	// 冷却到期后第二次触发（指数退避 20s）再次回调。
	clock.Advance(10 * time.Second)
	until2 := breaker.Trip("second", "/x")
	if len(events) != 2 {
		t.Fatalf("到期后再次 Trip 应回调: %+v", events)
	}
	if !events[1].until.Equal(until2) || events[1].until.Sub(clock.Now()) != 20*time.Second {
		t.Fatalf("第二次回调 until=%v want now+20s", events[1].until)
	}

	// TripFor 延长冷却时回调；较短冷却被忽略时不回调。
	clock.Advance(20 * time.Second)
	if got := breaker.TripFor(3*time.Second, "manual", "/y"); got.Sub(clock.Now()) != 3*time.Second {
		t.Fatalf("TripFor got %v", got)
	}
	if len(events) != 3 {
		t.Fatalf("TripFor 应触发回调: %+v", events)
	}
	if got := breaker.TripFor(2*time.Second, "manual", "/z"); got.Sub(clock.Now()) != 3*time.Second {
		t.Fatalf("较短 TripFor 不应缩短冷却: %v", got)
	}
	if len(events) != 3 {
		t.Fatalf("较短 TripFor 不应重复回调: %+v", events)
	}
}
