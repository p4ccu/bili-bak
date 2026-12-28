package queue

import "time"

// DeferError 让 Worker 将任务退回 pending 并延后到 Until 再执行，且不消耗尝试次数。
// 用于 412 风控暂停期间延后 B 站依赖任务（对齐旧版 setSuspend + release 语义：
// 任务不再 3 次重试后永久失败，而是等熔断冷却结束后继续执行）。
type DeferError struct {
	Until  time.Time
	Reason string
}

// Error 实现 error 接口。
func (e *DeferError) Error() string {
	if e == nil {
		return "queue: task deferred"
	}
	if e.Reason != "" {
		return e.Reason
	}
	if !e.Until.IsZero() {
		return "queue: task deferred until " + e.Until.Format(time.RFC3339)
	}
	return "queue: task deferred"
}

// DeferUntil 构造延后错误；Until 为零值时 Worker 回退为当前时间 + 1 分钟。
func DeferUntil(until time.Time, reason string) error {
	return &DeferError{Until: until, Reason: reason}
}
