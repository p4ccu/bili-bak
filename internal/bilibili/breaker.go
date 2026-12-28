package bilibili

import (
	"sync"
	"time"
)

// BreakerConfig 是全局 412 熔断器配置。
// BaseCooldown 为首次触发冷却（默认 2 小时）；MaxCooldown 为指数退避上限（默认 8 小时）；
// 连续触发且期间未成功请求时按 2 倍递增冷却；Now 可注入时钟（测试）。
type BreakerConfig struct {
	BaseCooldown time.Duration
	MaxCooldown  time.Duration
	Now          func() time.Time
	// OnTrip 在熔断器新触发或延长冷却时同步回调（不入锁内执行），
	// 用于持久化 bilibili:suspend 缓存并安排恢复任务（对齐旧版 BilibiliSuspendService）。
	OnTrip func(until time.Time, reason, source string)
}

// DefaultBreakerConfig 返回默认熔断配置（2h 起始，8h 上限）。
func DefaultBreakerConfig() BreakerConfig {
	return BreakerConfig{
		BaseCooldown: DefaultSuspendDuration,
		MaxCooldown:  DefaultMaxSuspendDuration,
		Now:          time.Now,
	}
}

// BreakerStatus 是熔断器状态快照（用于运维查询与测试）。
type BreakerStatus struct {
	Open      bool
	Until     time.Time
	Remaining time.Duration
	Reason    string
	Source    string
	TrippedAt time.Time
	Strikes   int
}

// CircuitBreaker 是线程安全的全局 412 熔断器：
//   - 任一请求触发 HTTP 412/429 或业务码 -412/412 时立即打开并进入冷却；
//   - 冷却期间所有出站请求直接返回 CircuitOpenError，避免 412 雪崩；
//   - 冷却到期后自动恢复（允许请求）；连续失败且无成功请求时提升冷却级别（指数退避）；
//   - 支持手动 Reset 与 Clock 注入。
type CircuitBreaker struct {
	mu           sync.Mutex
	baseCooldown time.Duration
	maxCooldown  time.Duration
	now          func() time.Time

	until     time.Time
	reason    string
	source    string
	trippedAt time.Time
	strikes   int
	onTrip    func(until time.Time, reason, source string)
}

// NewCircuitBreaker 构造熔断器；零值配置回退默认值。
func NewCircuitBreaker(cfg BreakerConfig) *CircuitBreaker {
	if cfg.BaseCooldown <= 0 {
		cfg.BaseCooldown = DefaultSuspendDuration
	}
	if cfg.MaxCooldown <= 0 {
		cfg.MaxCooldown = DefaultMaxSuspendDuration
	}
	if cfg.MaxCooldown < cfg.BaseCooldown {
		cfg.MaxCooldown = cfg.BaseCooldown
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &CircuitBreaker{
		baseCooldown: cfg.BaseCooldown,
		maxCooldown:  cfg.MaxCooldown,
		now:          cfg.Now,
		onTrip:       cfg.OnTrip,
	}
}

// Trip 以当前指数退避冷却打开熔断器。
// 若熔断器已处于打开状态（冷却未到期），重复触发不会延长冷却或升级退避，
// 从而避免并发 Worker 同时收到 412 时把冷却无限放大。
func (b *CircuitBreaker) Trip(reason, source string) time.Time {
	if b == nil {
		return time.Time{}
	}
	b.mu.Lock()
	now := b.currentTime()
	if b.openLocked(now) {
		until := b.until
		b.mu.Unlock()
		return until
	}
	// 若上一次冷却已自然到期，openLocked 会清空 until 但保留 strikes，
	// 因此连续失败（期间无成功请求）会按指数级别提升冷却。
	b.strikes++
	cooldown := b.cooldownForStrikeLocked(b.strikes)
	b.until = now.Add(cooldown)
	b.reason = reason
	b.source = source
	b.trippedAt = now
	until := b.until
	cb := b.onTrip
	b.mu.Unlock()
	if cb != nil {
		cb(until, reason, source)
	}
	return until
}

// TripFor 使用显式冷却时长打开熔断器（对应旧版 setSuspend($hours) 覆盖默认值）。
// 不改变连续触发次数 strikes。
func (b *CircuitBreaker) TripFor(cooldown time.Duration, reason, source string) time.Time {
	if b == nil {
		return time.Time{}
	}
	if cooldown <= 0 {
		return b.Trip(reason, source)
	}
	b.mu.Lock()
	now := b.currentTime()
	if b.openLocked(now) && now.Add(cooldown).Before(b.until) {
		until := b.until
		b.mu.Unlock()
		return until
	}
	b.until = now.Add(cooldown)
	b.reason = reason
	b.source = source
	b.trippedAt = now
	until := b.until
	cb := b.onTrip
	b.mu.Unlock()
	if cb != nil {
		cb(until, reason, source)
	}
	return until
}

// Open 返回熔断器当前是否打开（冷却中）；冷却到期会自动转为关闭。
func (b *CircuitBreaker) Open() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.openLocked(b.currentTime())
}

// Remaining 返回当前冷却剩余时长；未打开时返回 0。
func (b *CircuitBreaker) Remaining() time.Duration {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.currentTime()
	if !b.openLocked(now) {
		return 0
	}
	return b.until.Sub(now)
}

// Status 返回熔断器状态快照（包含剩余冷却倒计时、最近触发原因/来源）。
func (b *CircuitBreaker) Status() BreakerStatus {
	if b == nil {
		return BreakerStatus{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.currentTime()
	open := b.openLocked(now)
	status := BreakerStatus{
		Open:      open,
		Reason:    b.reason,
		Source:    b.source,
		TrippedAt: b.trippedAt,
		Strikes:   b.strikes,
	}
	if open {
		status.Until = b.until
		status.Remaining = b.until.Sub(now)
	}
	return status
}

// RecordSuccess 记录一次成功请求，重置连续触发计数（清除指数退避级别）。
// 若熔断器仍处于打开状态则忽略（冷却未到期不接受成功请求）。
func (b *CircuitBreaker) RecordSuccess() {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.openLocked(b.currentTime()) {
		return
	}
	b.strikes = 0
}

// Reset 手动恢复熔断器：立即关闭并清空退避级别与最近触发信息。
func (b *CircuitBreaker) Reset() {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.until = time.Time{}
	b.reason = ""
	b.source = ""
	b.trippedAt = time.Time{}
	b.strikes = 0
}

// ErrorSnapshot 在熔断器打开时构造 CircuitOpenError；未打开返回 nil。
func (b *CircuitBreaker) ErrorSnapshot() *CircuitOpenError {
	status := b.Status()
	if !status.Open {
		return nil
	}
	return &CircuitOpenError{
		Until:     status.Until,
		Remaining: status.Remaining,
		Reason:    status.Reason,
		Source:    status.Source,
	}
}

// openLocked 检查冷却状态；自然到期时自动关闭（保留 strikes 用于连续失败退避）。
func (b *CircuitBreaker) openLocked(now time.Time) bool {
	if b.until.IsZero() {
		return false
	}
	if now.Before(b.until) {
		return true
	}
	b.until = time.Time{}
	return false
}

func (b *CircuitBreaker) cooldownForStrikeLocked(strikes int) time.Duration {
	if strikes < 1 {
		strikes = 1
	}
	cooldown := b.baseCooldown
	for i := 1; i < strikes; i++ {
		if cooldown >= b.maxCooldown/2 {
			cooldown = b.maxCooldown
			break
		}
		cooldown *= 2
	}
	if cooldown > b.maxCooldown {
		cooldown = b.maxCooldown
	}
	return cooldown
}

func (b *CircuitBreaker) currentTime() time.Time {
	if b.now != nil {
		return b.now()
	}
	return time.Now()
}
