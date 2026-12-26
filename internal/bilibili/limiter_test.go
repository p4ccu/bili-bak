package bilibili

import (
	"context"
	"testing"
	"time"
)

func TestLimiterDisabled(t *testing.T) {
	limiter := NewLimiter(LimiterConfig{RequestsPerSecond: 0, Burst: 0})
	if limiter.Enabled() {
		t.Fatal("RequestsPerSecond<=0 应禁用令牌桶")
	}
	if err := limiter.Wait(context.Background()); err != nil {
		t.Fatalf("Wait err=%v", err)
	}
	if (&Limiter{}).Enabled() {
		t.Fatal("零值 Limiter 不应启用")
	}
}

func TestLimiterRateLimit(t *testing.T) {
	limiter := NewLimiter(LimiterConfig{
		RequestsPerSecond: 10,
		Burst:             1,
		Jitter:            0,
	})
	ctx := context.Background()
	start := time.Now()
	if err := limiter.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	if err := limiter.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(start)
	// 第二个令牌需约 100ms；留出计时器抖动余量。
	if elapsed < 70*time.Millisecond {
		t.Fatalf("elapsed=%v, want >=70ms", elapsed)
	}
}

func TestLimiterJitterUsesInjectedSleep(t *testing.T) {
	sleeps := &recordingSleep{}
	limiter := NewLimiter(LimiterConfig{
		RequestsPerSecond: 100000,
		Burst:             1000,
		Jitter:            80 * time.Millisecond,
		SleepFunc:         sleeps.Sleep,
		RandFloat64:       func() float64 { return 0.5 },
	})
	if !limiter.Enabled() {
		t.Fatal("应启用令牌桶")
	}
	if got := limiter.Jitter(); got != 80*time.Millisecond {
		t.Fatalf("Jitter=%v", got)
	}
	if err := limiter.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := limiter.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := sleeps.Calls()
	if len(calls) != 2 || calls[0] != 40*time.Millisecond || calls[1] != 40*time.Millisecond {
		t.Fatalf("jitter sleeps=%v, want [40ms 40ms]", calls)
	}
}

func TestLimiterContextCancellation(t *testing.T) {
	limiter := NewLimiter(LimiterConfig{
		RequestsPerSecond: 1,
		Burst:             1,
		Jitter:            0,
	})
	if err := limiter.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	if err := limiter.Wait(ctx); err == nil {
		t.Fatal("ctx 超时应返回错误")
	}

	// 抖动睡眠阶段也应尊重 ctx。
	canceled, cancel2 := context.WithCancel(context.Background())
	cancel2()
	jitterLimiter := NewLimiter(LimiterConfig{
		RequestsPerSecond: 100000,
		Burst:             10,
		Jitter:            time.Second,
		RandFloat64:       func() float64 { return 0.9 },
	})
	if err := jitterLimiter.Wait(canceled); err == nil {
		t.Fatal("抖动睡眠应返回 ctx 取消错误")
	}
}
