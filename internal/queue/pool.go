package queue

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// QueueConfig 是一个 Worker 组：按 Queues 顺序消费，Concurrency 为并发 Worker 数。
// 对齐 config/horizon.php 的 supervisor（规则 04 §1.2）。
type QueueConfig struct {
	Name        string
	Queues      []string
	Concurrency int
}

// DefaultQueueConfigs 返回 Worker 并发拓扑：
//   - fast + default：10（production processes=10）
//   - slow：2
//   - transcode：2（同时 2 个 ffmpeg）
//   - comments + comments-batch：2
//   - mail：1（已确认审计决策：启用 mail 队列 Worker）
//
// 旧版 Horizon `supervisor-bilibili-rate-limit` 队列已移除：该队列在旧 PHP 中也没有具体 Job，
// 仅为 BilibiliSuspendService 的 Pause/Continue 语义存在；Go 已用共享限流器 + 412 熔断 +
// suspend 缓存门禁实现同等且更强的风控语义（QueueBilibiliRateLimit 名称仅保留给运维元数据兼容）。
func DefaultQueueConfigs() []QueueConfig {
	return []QueueConfig{
		{Name: "default", Queues: []string{QueueFast, QueueDefault}, Concurrency: 10},
		{Name: "slow", Queues: []string{QueueSlow}, Concurrency: 2},
		{Name: "transcode", Queues: []string{QueueTranscode}, Concurrency: 2},
		{Name: "comments", Queues: []string{QueueComments, QueueCommentsBatch}, Concurrency: 2},
		{Name: "mail", Queues: []string{QueueMail}, Concurrency: 1},
	}
}

// 轮询/回收默认参数。
const (
	DefaultPollInterval    = time.Second
	DefaultReclaimInterval = 30 * time.Second
	DefaultReclaimGrace    = 30 * time.Second
)

// PoolOptions 是 Worker Pool 的可选配置。
type PoolOptions struct {
	// Queues 为空时使用 DefaultQueueConfigs；Concurrency<=0 的组不启动 Worker。
	Queues []QueueConfig
	// PollInterval 为空闲轮询间隔（默认 1s）。
	PollInterval time.Duration
	// ReclaimInterval 为卡死任务回收间隔（默认 30s）。
	ReclaimInterval time.Duration
	// ReclaimGrace 为超时判定额外宽限（默认 30s）。
	ReclaimGrace time.Duration
	// Logger 为空时使用标准 slog 默认 logger（不落环形缓冲）。
	Logger *logger.Logger
	// Now 为空时使用 time.Now。
	Now func() time.Time
	// Jitter 为退避抖动随机源（参数为上界，返回 [0,上界)）；为空时使用默认随机源。
	Jitter func(max int64) int64
}

// Pool 是 SQLite go_jobs 持久化队列的多队列 Worker Pool。
//   - Enqueue 写入任务并唤醒空闲 Worker；
//   - Start 启动各队列组的 Worker goroutine 与回收循环；
//   - Shutdown 优雅停机（等待在飞任务结束，超时则取消任务 ctx）。
type Pool struct {
	store    *JobStore
	registry *Registry
	log      *logger.Logger

	queues          []QueueConfig
	pollInterval    time.Duration
	reclaimInterval time.Duration
	reclaimGrace    time.Duration
	now             func() time.Time
	jitter          func(max int64) int64

	labelMu sync.RWMutex
	labeler func(ctx context.Context, job *Job) []any

	mu      sync.Mutex
	started bool
	ctx     context.Context
	cancel  context.CancelFunc
	stopCh  chan struct{}
	stopOne sync.Once
	wg      sync.WaitGroup
	wakeCh  chan struct{}
}

// NewPool 构造 Worker Pool（不启动 Worker，需调用 Start）。
func NewPool(db *storage.DBManager, reg *Registry, opts PoolOptions) (*Pool, error) {
	if db == nil {
		return nil, fmt.Errorf("queue: NewPool 需要 DBManager")
	}
	if reg == nil {
		reg = NewRegistry()
	}
	queues := opts.Queues
	if len(queues) == 0 {
		queues = DefaultQueueConfigs()
	}
	normQueues := make([]QueueConfig, 0, len(queues))
	for _, q := range queues {
		items := make([]string, 0, len(q.Queues))
		for _, name := range q.Queues {
			if name = strings.TrimSpace(name); name != "" {
				items = append(items, name)
			}
		}
		normQueues = append(normQueues, QueueConfig{Name: q.Name, Queues: items, Concurrency: q.Concurrency})
	}
	p := &Pool{
		store:           NewJobStore(db),
		registry:        reg,
		log:             opts.Logger,
		queues:          normQueues,
		pollInterval:    opts.PollInterval,
		reclaimInterval: opts.ReclaimInterval,
		reclaimGrace:    opts.ReclaimGrace,
		now:             opts.Now,
		jitter:          opts.Jitter,
		stopCh:          make(chan struct{}),
		wakeCh:          make(chan struct{}, 1),
	}
	if p.pollInterval <= 0 {
		p.pollInterval = DefaultPollInterval
	}
	if p.reclaimInterval <= 0 {
		p.reclaimInterval = DefaultReclaimInterval
	}
	if p.reclaimGrace < 0 {
		p.reclaimGrace = 0
	} else if p.reclaimGrace == 0 {
		p.reclaimGrace = DefaultReclaimGrace
	}
	if p.now == nil {
		p.now = time.Now
	}
	return p, nil
}

// Store 返回底层 go_jobs 仓库（入队/查询/状态统计）。
func (p *Pool) Store() *JobStore { return p.store }

// SetLabeler 注入任务日志附加字段解析器（如从 payload 解析 video_id/bvid/title 供队列日志携带）。
// fn 为 nil 时关闭附加字段；解析器 panic 时安全回退为无附加字段。
func (p *Pool) SetLabeler(fn func(ctx context.Context, job *Job) []any) {
	if p == nil {
		return
	}
	p.labelMu.Lock()
	p.labeler = fn
	p.labelMu.Unlock()
}

// labelAttrs 调用日志标签解析器并合并为 log args（失败/panic 时返回 nil）。
func (p *Pool) labelAttrs(ctx context.Context, job *Job) (attrs []any) {
	if p == nil || job == nil {
		return nil
	}
	p.labelMu.RLock()
	fn := p.labeler
	p.labelMu.RUnlock()
	if fn == nil {
		return nil
	}
	defer func() {
		if r := recover(); r != nil {
			attrs = nil
		}
	}()
	return fn(ctx, job)
}

// Registry 返回任务注册表。
func (p *Pool) Registry() *Registry { return p.registry }

// Register 便捷方法：等价 p.Registry().Register(jobType, fn)，Phase 3.5 可直接注入业务处理器。
func (p *Pool) Register(jobType string, fn HandlerFunc) {
	p.registry.Register(jobType, fn)
}

// Queues 返回全部 Worker 组配置（副本）。
func (p *Pool) Queues() []QueueConfig {
	out := make([]QueueConfig, 0, len(p.queues))
	for _, q := range p.queues {
		out = append(out, QueueConfig{Name: q.Name, Queues: append([]string(nil), q.Queues...), Concurrency: q.Concurrency})
	}
	return out
}

// SetClock 注入时钟（测试用，同时作用于内部 JobStore）。
func (p *Pool) SetClock(now func() time.Time) {
	if now != nil {
		p.now = now
		p.store.SetClock(now)
	}
}

// Enqueue 入队一条任务（补齐 Registry 中的默认队列/尝试次数）并唤醒 Worker。
func (p *Pool) Enqueue(ctx context.Context, req EnqueueRequest) (EnqueueResult, error) {
	if strings.TrimSpace(req.JobType) == "" {
		return EnqueueResult{}, fmt.Errorf("queue: job_type 不能为空")
	}
	if spec, ok := p.registry.Spec(req.JobType); ok {
		if strings.TrimSpace(req.Queue) == "" {
			req.Queue = spec.Queue
		}
		if req.MaxAttempts < 1 {
			req.MaxAttempts = spec.MaxAttempts
		}
	}
	res, err := p.store.Enqueue(ctx, req)
	if err != nil {
		return res, err
	}
	if !res.Deduplicated {
		p.wake()
	}
	return res, nil
}

func (p *Pool) wake() {
	select {
	case p.wakeCh <- struct{}{}:
	default:
	}
}

func (p *Pool) logInfo(msg string, args ...any) {
	if p.log != nil {
		p.log.Info(msg, args...)
	}
}

func (p *Pool) logWarn(msg string, args ...any) {
	if p.log != nil {
		p.log.Warn(msg, args...)
	}
}

func (p *Pool) logError(msg string, args ...any) {
	if p.log != nil {
		p.log.Error(msg, args...)
	}
}

// Start 启动 Worker Pool：每个队列组启动 Concurrency 个 Worker，并启动卡死任务回收循环。
// ctx 取消（或调用 Stop/Shutdown）后 Worker 停止抢占新任务。
func (p *Pool) Start(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.started {
		return fmt.Errorf("queue: Worker Pool 已启动")
	}
	p.ctx, p.cancel = context.WithCancel(ctx)
	p.started = true

	p.wg.Add(1)
	go p.reclaimLoop()

	for _, cfg := range p.queues {
		if cfg.Concurrency <= 0 || len(cfg.Queues) == 0 {
			continue
		}
		for i := 0; i < cfg.Concurrency; i++ {
			p.wg.Add(1)
			go p.worker(cfg)
		}
	}
	return nil
}

// Stop 通知 Worker 停止抢占新任务（不等待在飞任务结束；如需等待请用 Shutdown）。
func (p *Pool) Stop() {
	p.stopOne.Do(func() { close(p.stopCh) })
}

// Shutdown 优雅停机：停止抢占并等待在飞任务结束；
// ctx 超时则取消任务 context（Handler 应及时返回）并返回 ctx.Err()。
func (p *Pool) Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	p.Stop()

	done := make(chan struct{})
	go func() {
		p.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		if p.cancel != nil {
			p.cancel()
		}
		return nil
	case <-ctx.Done():
		if p.cancel != nil {
			p.cancel()
		}
		// 取消任务 context 后再给一小段收尾时间，确保状态回写完成。
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
		return ctx.Err()
	}
}

func (p *Pool) reclaimLoop() {
	defer p.wg.Done()
	p.reclaimOnce()
	ticker := time.NewTicker(p.reclaimInterval)
	defer ticker.Stop()
	for {
		select {
		case <-p.stopCh:
			return
		case <-p.ctx.Done():
			return
		case <-ticker.C:
			p.reclaimOnce()
		}
	}
}

func (p *Pool) reclaimOnce() {
	if p.ctx == nil || p.ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(p.ctx, 10*time.Second)
	defer cancel()
	res, err := p.store.ReclaimStuck(ctx, p.timeoutFor, p.reclaimGrace, p.now())
	if err != nil {
		if p.ctx.Err() == nil {
			p.logWarn("queue: 回收卡死任务失败", "error", err)
		}
		return
	}
	if res.Requeued > 0 || res.Failed > 0 {
		p.logInfo("queue: 回收卡死任务", "requeued", res.Requeued, "failed", res.Failed)
	}
}

func (p *Pool) timeoutFor(jobType string) time.Duration {
	if spec, ok := p.registry.Spec(jobType); ok && spec.Timeout > 0 {
		return spec.Timeout
	}
	if spec, ok := SpecFor(jobType); ok && spec.Timeout > 0 {
		return spec.Timeout
	}
	return DefaultTimeout
}

func (p *Pool) worker(cfg QueueConfig) {
	defer p.wg.Done()
	for {
		select {
		case <-p.stopCh:
			return
		case <-p.ctx.Done():
			return
		default:
		}
		job, err := p.store.Claim(p.ctx, cfg.Queues, p.now())
		if err != nil {
			if p.ctx.Err() != nil {
				return
			}
			p.logError("queue: 抢占任务失败", "group", cfg.Name, "error", err)
			if !p.waitIdle() {
				return
			}
			continue
		}
		if job == nil {
			if !p.waitIdle() {
				return
			}
			continue
		}
		p.execute(p.ctx, job)
	}
}

// waitIdle 等待新任务唤醒、轮询间隔或停机信号；返回 false 表示应退出 Worker。
func (p *Pool) waitIdle() bool {
	timer := time.NewTimer(p.pollInterval)
	defer timer.Stop()
	select {
	case <-p.stopCh:
		return false
	case <-p.ctx.Done():
		return false
	case <-p.wakeCh:
		return true
	case <-timer.C:
		return true
	}
}

// execute 执行单个已抢占任务：超时控制 + panic 恢复 + 成功完成/退避重试/最终失败。
func (p *Pool) execute(ctx context.Context, job *Job) {
	handler, ok := p.registry.Handler(job.Type)
	if !ok {
		msg := "queue: 未注册任务处理器: " + job.Type
		p.logError("queue: 未注册任务处理器", "job_id", job.ID, "job_type", job.Type, "queue", job.Queue)
		p.persist(ctx, func(pctx context.Context) error {
			return p.store.FailFinal(pctx, job.ID, msg)
		})
		return
	}
	spec := p.registry.SpecOr(job.Type, JobSpec{})
	timeout := spec.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}

	err := p.runHandler(ctx, handler, job, timeout)
	if err == nil {
		p.persist(ctx, func(pctx context.Context) error {
			return p.store.Complete(pctx, job.ID)
		})
		return
	}

	// 风控暂停/任务延后：退回 pending、回退 attempts，不消耗重试次数。
	var deferErr *DeferError
	if errors.As(err, &deferErr) {
		until := deferErr.Until
		if until.IsZero() {
			until = p.now().Add(time.Minute)
		}
		until = roundJobRunAt(until)
		args := []any{"job_id", job.ID, "job_type", job.Type, "until", storage.FormatJobTime(until), "reason", deferErr.Reason}
		args = append(args, p.labelAttrs(ctx, job)...)
		p.logWarn("queue: 任务延后（风控暂停）", args...)
		p.persist(ctx, func(pctx context.Context) error {
			return p.store.Defer(pctx, job.ID, until, deferErr.Reason)
		})
		return
	}

	maxAttempts := job.MaxAttempts
	if maxAttempts < 1 {
		maxAttempts = spec.MaxAttempts
	}
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	attempt := job.Attempts
	if attempt < 1 {
		attempt = 1
	}

	if attempt < maxAttempts {
		delay := BackoffDelayJitter(spec, attempt, p.jitter)
		nextRun := roundJobRunAt(p.now().Add(delay))
		args := []any{"job_id", job.ID, "job_type", job.Type, "attempt", attempt, "max_attempts", maxAttempts,
			"delay", delay.String(), "error", err.Error()}
		args = append(args, p.labelAttrs(ctx, job)...)
		p.logWarn("queue: 任务失败，稍后重试", args...)
		p.persist(ctx, func(pctx context.Context) error {
			return p.store.RetryLater(pctx, job.ID, err.Error(), nextRun)
		})
		return
	}

	args := []any{"job_id", job.ID, "job_type", job.Type, "attempts", attempt, "error", err.Error()}
	args = append(args, p.labelAttrs(ctx, job)...)
	p.logError("queue: 任务最终失败", args...)
	p.persist(ctx, func(pctx context.Context) error {
		return p.store.FailFinal(pctx, job.ID, err.Error())
	})
}

// runHandler 在带超时的子 context 中执行 Handler：超时或停机时立即放弃等待，
// 未返回的 Handler goroutine 的结果会被丢弃（缓存 1，不阻塞）。Handler 必须响应 ctx 取消。
func (p *Pool) runHandler(ctx context.Context, handler HandlerFunc, job *Job, timeout time.Duration) error {
	if ctx == nil {
		ctx = context.Background()
	}
	jobCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	resCh := make(chan error, 1)
	go func() {
		resCh <- invokeHandler(jobCtx, handler, job)
	}()

	select {
	case err := <-resCh:
		return err
	case <-jobCtx.Done():
		if ctx.Err() != nil {
			return fmt.Errorf("queue: 停机中断任务 %d(%s): %w", job.ID, job.Type, ctx.Err())
		}
		select {
		case err := <-resCh:
			if err != nil {
				return fmt.Errorf("queue: 任务 %d(%s) 执行超时（%s）: %w", job.ID, job.Type, timeout, err)
			}
			return nil
		case <-time.After(50 * time.Millisecond):
		}
		return fmt.Errorf("queue: 任务 %d(%s) 执行超时（%s）", job.ID, job.Type, timeout)
	}
}

// invokeHandler 执行 Handler 并将 panic 转成错误（Worker 不因单个任务崩溃）。
func invokeHandler(ctx context.Context, handler HandlerFunc, job *Job) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("queue: 任务 %d(%s) panic: %v", job.ID, job.Type, r)
		}
	}()
	return handler(ctx, job)
}

// persist 用不受停机取消影响的 context（5s 超时）回写任务状态。
func (p *Pool) persist(parent context.Context, fn func(ctx context.Context) error) {
	if parent == nil {
		parent = context.Background()
	}
	base := context.WithoutCancel(parent)
	ctx, cancel := context.WithTimeout(base, 5*time.Second)
	defer cancel()
	if err := fn(ctx); err != nil {
		p.logError("queue: 回写任务状态失败", "error", err)
	}
}

// roundJobRunAt 把重试时间向上取整到整秒：go_jobs.run_at 为秒级文本（Y-m-d H:i:s），
// 若不取整，亚秒级退避会被截断成同一秒而立即重试。
func roundJobRunAt(t time.Time) time.Time {
	truncated := t.Truncate(time.Second)
	if truncated.Before(t) {
		return truncated.Add(time.Second)
	}
	return t
}
