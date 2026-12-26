package queue

import (
	"context"
	"sort"
	"strings"
	"sync"
)

// HandlerFunc 是任务处理器签名：ctx 已带单次执行超时（JobSpec.Timeout）。
// 返回 error 触发退避重试或最终失败；panic 会被 Worker Pool 捕获并转成错误。
type HandlerFunc func(ctx context.Context, job *Job) error

// Registry 是 Job Type → 处理器 与 Job Type → JobSpec 的注册表（并发安全）。
// Phase 3.5 通过 Register(jobType, fn) 注入具体业务逻辑。
type Registry struct {
	mu       sync.RWMutex
	handlers map[string]HandlerFunc
	specs    map[string]JobSpec
}

// NewRegistry 构造注册表，预填 DefaultJobSpecs（21 种核心 Job + 运维辅助 Job）。
func NewRegistry() *Registry {
	return &Registry{
		handlers: make(map[string]HandlerFunc),
		specs:    DefaultJobSpecs(),
	}
}

// Register 注册任务处理器；未显式设置过 spec 时沿用该 jobType 的默认 spec
// （未知类型回落 default 队列 / 1 次尝试 / DefaultTimeout）。
// 空 jobType 或 nil fn 为空操作。
func (r *Registry) Register(jobType string, fn HandlerFunc) {
	jobType = strings.TrimSpace(jobType)
	if jobType == "" || fn == nil {
		return
	}
	r.mu.Lock()
	r.handlers[jobType] = fn
	if _, ok := r.specs[jobType]; !ok {
		r.specs[jobType] = JobSpec{Queue: QueueDefault, MaxAttempts: 1, Timeout: DefaultTimeout}
	}
	r.mu.Unlock()
}

// RegisterSpec 注册任务处理器并覆盖其调度属性（队列/尝试次数/超时/退避）。
// spec 中非法/零值字段回落默认值：Queue→default、MaxAttempts<1→1、Timeout<=0→DefaultTimeout。
func (r *Registry) RegisterSpec(jobType string, spec JobSpec, fn HandlerFunc) {
	jobType = strings.TrimSpace(jobType)
	if jobType == "" || fn == nil {
		return
	}
	r.mu.Lock()
	r.handlers[jobType] = fn
	r.specs[jobType] = normalizeSpec(spec)
	r.mu.Unlock()
}

// SetSpec 仅覆盖调度属性（不注册处理器）。
func (r *Registry) SetSpec(jobType string, spec JobSpec) {
	jobType = strings.TrimSpace(jobType)
	if jobType == "" {
		return
	}
	r.mu.Lock()
	r.specs[jobType] = normalizeSpec(spec)
	r.mu.Unlock()
}

// Handler 返回已注册的处理器。
func (r *Registry) Handler(jobType string) (HandlerFunc, bool) {
	r.mu.RLock()
	fn, ok := r.handlers[jobType]
	r.mu.RUnlock()
	return fn, ok
}

// Spec 返回任务调度属性（第二个返回值表示是否存在）。
func (r *Registry) Spec(jobType string) (JobSpec, bool) {
	r.mu.RLock()
	spec, ok := r.specs[jobType]
	r.mu.RUnlock()
	if !ok {
		return JobSpec{}, false
	}
	return CloneJobSpec(spec), true
}

// SpecOr 返回任务调度属性；缺失时返回 fallback（同样做归一化）。
func (r *Registry) SpecOr(jobType string, fallback JobSpec) JobSpec {
	if spec, ok := r.Spec(jobType); ok {
		return normalizeSpec(spec)
	}
	return normalizeSpec(fallback)
}

// Handlers 返回已注册处理器的 jobType（字典序）。
func (r *Registry) Handlers() []string {
	r.mu.RLock()
	out := make([]string, 0, len(r.handlers))
	for k := range r.handlers {
		out = append(out, k)
	}
	r.mu.RUnlock()
	sort.Strings(out)
	return out
}

func normalizeSpec(spec JobSpec) JobSpec {
	spec = CloneJobSpec(spec)
	if strings.TrimSpace(spec.Queue) == "" {
		spec.Queue = QueueDefault
	}
	if spec.MaxAttempts < 1 {
		spec.MaxAttempts = 1
	}
	if spec.Timeout <= 0 {
		spec.Timeout = DefaultTimeout
	}
	return spec
}
