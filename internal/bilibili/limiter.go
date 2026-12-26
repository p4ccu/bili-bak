package bilibili

import (
	"context"
	mathrand "math/rand"
	"time"

	"golang.org/x/time/rate"
)

// LimiterConfig 是令牌桶限流器配置。
// RequestsPerSecond<=0 表示不限速（禁用令牌桶）；Jitter 为每次取令牌后的随机附加等待上限。
type LimiterConfig struct {
	RequestsPerSecond float64
	Burst             int
	Jitter            time.Duration
	SleepFunc         func(ctx context.Context, d time.Duration) error
	RandFloat64       func() float64
}

// DefaultLimiterConfig 返回保守的默认配置（5 请求/秒，突发 10，附加抖动 100ms）。
func DefaultLimiterConfig() LimiterConfig {
	return LimiterConfig{
		RequestsPerSecond: DefaultRequestsPerSecond,
		Burst:             DefaultBurst,
		Jitter:            DefaultJitter,
	}
}

// Limiter 是基于 golang.org/x/time/rate 的令牌桶限流器，支持取令牌后的随机抖动。
// 所有方法并发安全。
type Limiter struct {
	limiter *rate.Limiter
	jitter  time.Duration
	sleep   func(ctx context.Context, d time.Duration) error
	randFn  func() float64
}

// NewLimiter 构造限流器。SleepFunc/RandFloat64 为空时使用默认实现。
func NewLimiter(cfg LimiterConfig) *Limiter {
	if cfg.SleepFunc == nil {
		cfg.SleepFunc = sleepWithContext
	}
	if cfg.RandFloat64 == nil {
		cfg.RandFloat64 = defaultRandFloat64
	}
	l := &Limiter{
		jitter: cfg.Jitter,
		sleep:  cfg.SleepFunc,
		randFn: cfg.RandFloat64,
	}
	if cfg.RequestsPerSecond > 0 {
		burst := cfg.Burst
		if burst < 1 {
			burst = 1
		}
		l.limiter = rate.NewLimiter(rate.Limit(cfg.RequestsPerSecond), burst)
	}
	return l
}

// Wait 等待可用令牌，并在取到令牌后附加 [0, Jitter) 的随机等待。
// 返回 ctx 取消/超时错误。
func (l *Limiter) Wait(ctx context.Context) error {
	if l == nil {
		return nil
	}
	if l.limiter != nil {
		if err := l.limiter.Wait(ctx); err != nil {
			return err
		}
	}
	if l.jitter > 0 {
		d := time.Duration(l.random() * float64(l.jitter))
		if d > 0 {
			if err := l.sleep(ctx, d); err != nil {
				return err
			}
		}
	}
	return nil
}

// Enabled 表示令牌桶是否启用（RequestsPerSecond>0）。
func (l *Limiter) Enabled() bool {
	return l != nil && l.limiter != nil
}

// Jitter 返回配置的抖动上限。
func (l *Limiter) Jitter() time.Duration {
	if l == nil {
		return 0
	}
	return l.jitter
}

func (l *Limiter) random() float64 {
	r := l.randFn()
	if r < 0 {
		return 0
	}
	if r >= 1 {
		return 0.999999
	}
	return r
}

// defaultRandFloat64 返回 [0,1) 随机浮点数（math/rand 顶层函数并发安全）。
func defaultRandFloat64() float64 {
	return mathrand.Float64()
}

// sleepWithContext 是可取消的睡眠实现。
func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
