package queue

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/logger"
)

func snapshotEntryWithMessage(log *logger.Logger, msg string) (logger.Entry, bool) {
	if log == nil {
		return logger.Entry{}, false
	}
	for _, e := range log.Snapshot() {
		if e.Message == msg {
			return e, true
		}
	}
	return logger.Entry{}, false
}

// TestPoolDeferErrorDefersWithoutConsumingAttempt 验证 412 风控延后语义：
// DeferError 让任务退回 pending 且回退 attempts（不消耗重试次数），
// 到 Until 后重新执行并成功；延后日志携带 labeler 注入的视频字段。
func TestPoolDeferErrorDefersWithoutConsumingAttempt(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	clock := newFakeClock(time.Date(2026, 12, 28, 1, 0, 0, 0, time.UTC))
	log := logger.New(io.Discard, slog.LevelInfo)

	reg := NewRegistry()
	var calls atomic.Int32
	deferUntil := clock.Now().Add(2 * time.Hour)
	reg.Register(JobUpdateFavList, func(ctx context.Context, job *Job) error {
		if calls.Add(1) == 1 {
			return DeferUntil(deferUntil, "bilibili suspend active")
		}
		return nil
	})

	pool, err := NewPool(env.DB, reg, PoolOptions{
		Queues:          []QueueConfig{{Name: "default", Queues: []string{QueueDefault}, Concurrency: 1}},
		PollInterval:    10 * time.Millisecond,
		ReclaimInterval: time.Hour,
		Jitter:          zeroJitter,
		Logger:          log,
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	pool.SetClock(clock.Now)
	pool.SetLabeler(func(ctx context.Context, job *Job) []any {
		return []any{"video_id", int64(7), "bvid", "BV1DEFER", "title", "延后测试标题"}
	})
	res, err := pool.Enqueue(ctx, EnqueueRequest{JobType: JobUpdateFavList})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if err := pool.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer shutdownPool(t, pool)

	waitFor(t, 2*time.Second, func() bool {
		j, err := pool.Store().Get(ctx, res.ID)
		return err == nil && j.Status == JobStatusPending && j.Attempts == 0 &&
			j.LastError == "bilibili suspend active" && j.RunAt.Unix() == deferUntil.Unix()
	}, "DeferError 应退回 pending、attempts=0 且 run_at=Until")

	entry, ok := snapshotEntryWithMessage(log, "queue: 任务延后（风控暂停）")
	if !ok {
		t.Fatalf("缺少延后日志，现有日志=%+v", log.Snapshot())
	}
	if entry.Attrs["bvid"] != "BV1DEFER" || entry.Attrs["title"] != "延后测试标题" {
		t.Fatalf("延后日志未携带视频字段: %+v", entry.Attrs)
	}

	// 未到 Until 不应被重新抢占。
	time.Sleep(30 * time.Millisecond)
	if got := calls.Load(); got != 1 {
		t.Fatalf("Until 前被提前执行: calls=%d", got)
	}

	clock.Advance(2*time.Hour + time.Second)
	waitFor(t, 2*time.Second, func() bool {
		j, err := pool.Store().Get(ctx, res.ID)
		return err == nil && j.Status == JobStatusDone
	}, "到达 Until 后应重新执行并完成")
	final, _ := pool.Store().Get(ctx, res.ID)
	if final.Attempts != 1 {
		t.Fatalf("最终 attempts=%d, want 1（延后不消耗次数，仅最终成功那次 Claim 计数）", final.Attempts)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("calls=%d, want 2", got)
	}
	if _, ok := snapshotEntryWithMessage(log, "queue: 任务最终失败"); ok {
		t.Fatalf("延后不应记录任务最终失败")
	}
}

// TestPoolFinalFailureLogIncludesLabelerAttrs 验证队列最终失败日志合并 labeler 字段。
func TestPoolFinalFailureLogIncludesLabelerAttrs(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	log := logger.New(io.Discard, slog.LevelInfo)
	reg := NewRegistry()
	reg.RegisterSpec(JobUpdateFavList, JobSpec{Queue: QueueDefault, MaxAttempts: 1, Timeout: 2 * time.Second},
		func(ctx context.Context, job *Job) error { return errors.New("boom") })
	pool, err := NewPool(env.DB, reg, PoolOptions{
		Queues:          []QueueConfig{{Name: "default", Queues: []string{QueueDefault}, Concurrency: 1}},
		PollInterval:    10 * time.Millisecond,
		ReclaimInterval: time.Hour,
		Jitter:          zeroJitter,
		Logger:          log,
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	pool.SetLabeler(func(ctx context.Context, job *Job) []any {
		return []any{"video_id", int64(99), "bvid", "BV1FAIL", "title", "失败标题"}
	})
	res, err := pool.Enqueue(ctx, EnqueueRequest{JobType: JobUpdateFavList})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if err := pool.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer shutdownPool(t, pool)

	waitFor(t, 2*time.Second, func() bool {
		j, err := pool.Store().Get(ctx, res.ID)
		return err == nil && j.Status == JobStatusFailed
	}, "失败任务应转 failed")

	entry, ok := snapshotEntryWithMessage(log, "queue: 任务最终失败")
	if !ok {
		t.Fatalf("缺少最终失败日志")
	}
	if entry.Attrs["bvid"] != "BV1FAIL" || entry.Attrs["title"] != "失败标题" || entry.Attrs["video_id"] != int64(99) {
		t.Fatalf("失败日志未携带视频字段: %+v", entry.Attrs)
	}
}
