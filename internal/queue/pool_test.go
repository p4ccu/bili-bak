package queue

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func zeroJitter(max int64) int64 { return 0 }

func testPool(t *testing.T, env *queueEnv, reg *Registry, queues []QueueConfig) *Pool {
	t.Helper()
	p, err := NewPool(env.DB, reg, PoolOptions{
		Queues:          queues,
		PollInterval:    15 * time.Millisecond,
		ReclaimInterval: time.Hour,
		ReclaimGrace:    time.Millisecond,
		Jitter:          zeroJitter,
	})
	if err != nil {
		t.Fatalf("NewPool 失败: %v", err)
	}
	return p
}

func shutdownPool(t *testing.T, p *Pool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := p.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown 失败: %v", err)
	}
}

func TestDefaultQueueConfigsMatchHorizonTopology(t *testing.T) {
	configs := DefaultQueueConfigs()
	want := []struct {
		name        string
		queues      []string
		concurrency int
	}{
		{"default", []string{"fast", "default"}, 10},
		{"slow", []string{"slow"}, 2},
		{"bilibili-rate-limit", []string{"bilibili-rate-limit"}, 2},
		{"transcode", []string{"transcode"}, 2},
		{"comments", []string{"comments", "comments-batch"}, 2},
		{"mail", []string{"mail"}, 1},
	}
	if len(configs) != len(want) {
		t.Fatalf("队列组数 = %d, want %d", len(configs), len(want))
	}
	for i, w := range want {
		got := configs[i]
		if got.Name != w.name {
			t.Errorf("configs[%d].Name = %q, want %q", i, got.Name, w.name)
		}
		if got.Concurrency != w.concurrency {
			t.Errorf("%s 并发度 = %d, want %d", got.Name, got.Concurrency, w.concurrency)
		}
		if strings.Join(got.Queues, ",") != strings.Join(w.queues, ",") {
			t.Errorf("%s queues = %v, want %v", got.Name, got.Queues, w.queues)
		}
	}
}

func TestPoolExecutesAllJobsExactlyOnceWithoutDuplicates(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	reg := NewRegistry()

	var (
		mu       sync.Mutex
		executed = make(map[int64]int)
		inflight atomic.Int64
		maxSeen  atomic.Int64
	)
	reg.Register(JobUpdateFavList, func(ctx context.Context, job *Job) error {
		cur := inflight.Add(1)
		for {
			prev := maxSeen.Load()
			if cur <= prev || maxSeen.CompareAndSwap(prev, cur) {
				break
			}
		}
		time.Sleep(3 * time.Millisecond)
		mu.Lock()
		executed[job.ID]++
		mu.Unlock()
		inflight.Add(-1)
		return nil
	})
	reg.Register(JobRebuildVideosCache, func(ctx context.Context, job *Job) error {
		mu.Lock()
		executed[job.ID]++
		mu.Unlock()
		return nil
	})

	pool := testPool(t, env, reg, []QueueConfig{
		{Name: "default", Queues: []string{QueueFast, QueueDefault}, Concurrency: 4},
	})
	const total = 12
	ids := make([]int64, 0, total)
	for i := 0; i < total; i++ {
		jobType := JobUpdateFavList // default 队列
		if i%3 == 0 {
			jobType = JobRebuildVideosCache // fast 队列
		}
		res, err := pool.Enqueue(ctx, EnqueueRequest{JobType: jobType})
		if err != nil {
			t.Fatalf("Enqueue 失败: %v", err)
		}
		if res.Deduplicated {
			t.Fatalf("不应去重: %+v", res)
		}
		ids = append(ids, res.ID)
	}
	if err := pool.Start(ctx); err != nil {
		t.Fatalf("Start 失败: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		n, err := pool.Store().CountByStatus(ctx, "", JobStatusDone)
		return err == nil && n == total
	}, "全部任务应执行完成")
	shutdownPool(t, pool)

	if maxSeen.Load() > 4 {
		t.Errorf("并发执行数 = %d, 超过配置并发度 4", maxSeen.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	for _, id := range ids {
		if executed[id] != 1 {
			t.Errorf("任务 %d 执行 %d 次, want 1", id, executed[id])
		}
	}
	if len(executed) != total {
		t.Errorf("执行任务数 = %d, want %d", len(executed), total)
	}
}

func TestPoolQueueIsolationAndWakeUp(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	reg := NewRegistry()
	var ran atomic.Int64
	reg.Register(JobUpdateFavList, func(ctx context.Context, job *Job) error {
		ran.Add(1)
		return nil
	})
	reg.Register(JobDownloadDanmaku, func(ctx context.Context, job *Job) error {
		ran.Add(1)
		return nil
	})

	// 只配置 default 组：slow 队列任务不得被消费。
	pool := testPool(t, env, reg, []QueueConfig{
		{Name: "default", Queues: []string{QueueFast, QueueDefault}, Concurrency: 2},
	})
	slowRes, err := pool.Enqueue(ctx, EnqueueRequest{JobType: JobDownloadDanmaku})
	if err != nil {
		t.Fatalf("Enqueue slow 失败: %v", err)
	}
	if err := pool.Start(ctx); err != nil {
		t.Fatalf("Start 失败: %v", err)
	}
	defer shutdownPool(t, pool)

	time.Sleep(120 * time.Millisecond)
	job, err := pool.Store().Get(ctx, slowRes.ID)
	if err != nil {
		t.Fatalf("Get 失败: %v", err)
	}
	if job.Status != JobStatusPending {
		t.Fatalf("slow 队列任务不应被 default 组消费: %+v", job)
	}
	if ran.Load() != 0 {
		t.Fatalf("处理器不应被调用: %d", ran.Load())
	}

	// 入队 default 任务应被唤醒并立即执行（不依赖轮询间隔）。
	res, err := pool.Enqueue(ctx, EnqueueRequest{JobType: JobUpdateFavList})
	if err != nil {
		t.Fatalf("Enqueue 失败: %v", err)
	}
	waitFor(t, 2*time.Second, func() bool {
		j, err := pool.Store().Get(ctx, res.ID)
		return err == nil && j.Status == JobStatusDone
	}, "default 任务应执行完成")
}

func TestPoolRetriesWithBackoffThenExhausts(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	reg := NewRegistry()

	var (
		mu        sync.Mutex
		callTimes []time.Time
	)
	reg.RegisterSpec("flaky_job", JobSpec{
		Queue:       QueueDefault,
		MaxAttempts: 3,
		Timeout:     5 * time.Second,
		Backoff:     []time.Duration{120 * time.Millisecond, 120 * time.Millisecond},
	}, func(ctx context.Context, job *Job) error {
		mu.Lock()
		callTimes = append(callTimes, time.Now())
		mu.Unlock()
		return errors.New("boom")
	})

	pool := testPool(t, env, reg, []QueueConfig{
		{Name: "default", Queues: []string{QueueDefault}, Concurrency: 2},
	})
	res, err := pool.Enqueue(ctx, EnqueueRequest{JobType: "flaky_job"})
	if err != nil {
		t.Fatalf("Enqueue 失败: %v", err)
	}
	if err := pool.Start(ctx); err != nil {
		t.Fatalf("Start 失败: %v", err)
	}
	defer shutdownPool(t, pool)

	// 第一次失败后应进入 pending（带 run_at 未来时间），而不是立即重跑。
	waitFor(t, 2*time.Second, func() bool {
		j, err := pool.Store().Get(ctx, res.ID)
		return err == nil && j.Status == JobStatusPending && j.Attempts == 1
	}, "首次失败后应退回 pending 等待退避")
	retryJob, _ := pool.Store().Get(ctx, res.ID)
	if retryJob.LastError != "boom" {
		t.Errorf("last_error = %q, want boom", retryJob.LastError)
	}
	if !retryJob.RunAt.After(time.Now()) {
		t.Errorf("run_at = %s, 应晚于当前时间（退避生效）", retryJob.RunAt)
	}

	// 退避耗尽后转 failed（次数有限，绝不死循环）。
	waitFor(t, 5*time.Second, func() bool {
		j, err := pool.Store().Get(ctx, res.ID)
		return err == nil && j.Status == JobStatusFailed
	}, "重试耗尽后应转 failed")
	final, _ := pool.Store().Get(ctx, res.ID)
	if final.Attempts != 3 {
		t.Errorf("最终 attempts = %d, want 3", final.Attempts)
	}
	if final.LastError != "boom" {
		t.Errorf("最终 last_error = %q, want boom", final.LastError)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(callTimes) != 3 {
		t.Fatalf("处理器调用次数 = %d, want 3（不得超过 max_attempts）", len(callTimes))
	}
	if gap := callTimes[1].Sub(callTimes[0]); gap < 100*time.Millisecond {
		t.Errorf("重试间隔 = %s, 应 >= 退避 120ms", gap)
	}
}

func TestPoolTimeoutControlAndWorkerRecovery(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	reg := NewRegistry()

	blockedStarted := make(chan struct{})
	reg.RegisterSpec("blocking_job", JobSpec{
		Queue:       QueueDefault,
		MaxAttempts: 1,
		Timeout:     60 * time.Millisecond,
	}, func(ctx context.Context, job *Job) error {
		select {
		case <-blockedStarted:
		default:
			close(blockedStarted)
		}
		<-ctx.Done()
		return ctx.Err()
	})
	var quickRan atomic.Bool
	reg.RegisterSpec("quick_job", JobSpec{
		Queue:       QueueDefault,
		MaxAttempts: 1,
		Timeout:     5 * time.Second,
	}, func(ctx context.Context, job *Job) error {
		quickRan.Store(true)
		return nil
	})

	// 并发 1：阻塞任务超时后同一个 Worker 必须能继续处理后续任务。
	pool := testPool(t, env, reg, []QueueConfig{
		{Name: "default", Queues: []string{QueueDefault}, Concurrency: 1},
	})
	slowRes, err := pool.Enqueue(ctx, EnqueueRequest{JobType: "blocking_job"})
	if err != nil {
		t.Fatalf("Enqueue 失败: %v", err)
	}
	quickRes, err := pool.Enqueue(ctx, EnqueueRequest{JobType: "quick_job"})
	if err != nil {
		t.Fatalf("Enqueue 失败: %v", err)
	}

	start := time.Now()
	if err := pool.Start(ctx); err != nil {
		t.Fatalf("Start 失败: %v", err)
	}
	defer shutdownPool(t, pool)

	waitFor(t, 3*time.Second, func() bool {
		j, err := pool.Store().Get(ctx, quickRes.ID)
		return err == nil && j.Status == JobStatusDone
	}, "超时后 Worker 应继续执行下一个任务")
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("处理耗时 = %s, 超时控制未生效", elapsed)
	}
	if !quickRan.Load() {
		t.Error("quick_job 未执行")
	}
	slowJob, _ := pool.Store().Get(ctx, slowRes.ID)
	if slowJob.Status != JobStatusFailed {
		t.Errorf("超时任务 status = %q, want failed", slowJob.Status)
	}
	if !strings.Contains(slowJob.LastError, "超时") {
		t.Errorf("超时任务 last_error = %q, 应包含超时说明", slowJob.LastError)
	}
}

func TestPoolPanicRecoveryAndUnregisteredHandler(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	reg := NewRegistry()
	reg.RegisterSpec("panic_job", JobSpec{Queue: QueueDefault, MaxAttempts: 1, Timeout: time.Second},
		func(ctx context.Context, job *Job) error {
			panic("炸了")
		})

	pool := testPool(t, env, reg, []QueueConfig{
		{Name: "default", Queues: []string{QueueDefault}, Concurrency: 2},
	})
	panicRes, err := pool.Enqueue(ctx, EnqueueRequest{JobType: "panic_job"})
	if err != nil {
		t.Fatalf("Enqueue panic_job 失败: %v", err)
	}
	unknownRes, err := pool.Enqueue(ctx, EnqueueRequest{Queue: QueueDefault, JobType: "no_such_handler"})
	if err != nil {
		t.Fatalf("Enqueue unknown 失败: %v", err)
	}
	if err := pool.Start(ctx); err != nil {
		t.Fatalf("Start 失败: %v", err)
	}
	defer shutdownPool(t, pool)

	waitFor(t, 3*time.Second, func() bool {
		j, err := pool.Store().Get(ctx, panicRes.ID)
		return err == nil && j.Status == JobStatusFailed
	}, "panic 任务应被标记失败而不是崩溃进程")
	panicked, _ := pool.Store().Get(ctx, panicRes.ID)
	if !strings.Contains(panicked.LastError, "panic") {
		t.Errorf("panic 任务 last_error = %q, 应包含 panic", panicked.LastError)
	}

	waitFor(t, 3*time.Second, func() bool {
		j, err := pool.Store().Get(ctx, unknownRes.ID)
		return err == nil && j.Status == JobStatusFailed
	}, "未注册处理器的任务应标记失败")
	unknown, _ := pool.Store().Get(ctx, unknownRes.ID)
	if !strings.Contains(unknown.LastError, "未注册任务处理器") {
		t.Errorf("未注册任务 last_error = %q", unknown.LastError)
	}
}

func TestPoolGracefulShutdownWaitsForInFlightJob(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	reg := NewRegistry()

	started := make(chan struct{})
	release := make(chan struct{})
	reg.RegisterSpec("long_job", JobSpec{Queue: QueueDefault, MaxAttempts: 1, Timeout: 10 * time.Second},
		func(ctx context.Context, job *Job) error {
			close(started)
			<-release
			return nil
		})

	pool := testPool(t, env, reg, []QueueConfig{
		{Name: "default", Queues: []string{QueueDefault}, Concurrency: 1},
	})
	res, err := pool.Enqueue(ctx, EnqueueRequest{JobType: "long_job"})
	if err != nil {
		t.Fatalf("Enqueue 失败: %v", err)
	}
	if err := pool.Start(ctx); err != nil {
		t.Fatalf("Start 失败: %v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("等待任务开始超时")
	}

	shutdownDone := make(chan error, 1)
	go func() {
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		shutdownDone <- pool.Shutdown(sctx)
	}()

	// 在飞任务未结束前，Shutdown 必须继续等待。
	select {
	case err := <-shutdownDone:
		t.Fatalf("Shutdown 提前返回: %v", err)
	case <-time.After(120 * time.Millisecond):
	}

	close(release)
	select {
	case err := <-shutdownDone:
		if err != nil {
			t.Fatalf("优雅停机应成功: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待 Shutdown 完成超时")
	}
	job, _ := pool.Store().Get(ctx, res.ID)
	if job.Status != JobStatusDone {
		t.Errorf("在飞任务应在优雅停机中完成: %+v", job)
	}
}

func TestPoolForcedShutdownCancelsHandlerContext(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	reg := NewRegistry()

	started := make(chan struct{})
	reg.RegisterSpec("hang_job", JobSpec{Queue: QueueDefault, MaxAttempts: 1, Timeout: 10 * time.Second},
		func(ctx context.Context, job *Job) error {
			close(started)
			<-ctx.Done()
			return ctx.Err()
		})

	pool := testPool(t, env, reg, []QueueConfig{
		{Name: "default", Queues: []string{QueueDefault}, Concurrency: 1},
	})
	res, err := pool.Enqueue(ctx, EnqueueRequest{JobType: "hang_job"})
	if err != nil {
		t.Fatalf("Enqueue 失败: %v", err)
	}
	if err := pool.Start(ctx); err != nil {
		t.Fatalf("Start 失败: %v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("等待任务开始超时")
	}

	sctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	err = pool.Shutdown(sctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("强制停机应返回 DeadlineExceeded: %v", err)
	}
	waitFor(t, 2*time.Second, func() bool {
		j, err := pool.Store().Get(ctx, res.ID)
		return err == nil && j.Status == JobStatusFailed
	}, "被强制中断的任务应记录为失败")
	job, _ := pool.Store().Get(ctx, res.ID)
	if !strings.Contains(job.LastError, "停机中断") {
		t.Errorf("被中断任务 last_error = %q, 应包含停机说明", job.LastError)
	}
}

func TestPoolReclaimsStuckJobOnStartup(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	reg := NewRegistry()
	var ran atomic.Int64
	reg.RegisterSpec(JobPullVideoInfo, JobSpec{Queue: QueueDefault, MaxAttempts: 3, Timeout: 120 * time.Second},
		func(ctx context.Context, job *Job) error {
			ran.Add(1)
			return nil
		})

	// 模拟上次进程崩溃：遗留一条 locked_at 很旧的 running 任务（attempts 已 1 次 < 3）。
	store := NewJobStore(env.DB)
	old := time.Now().Add(-2 * time.Hour)
	store.SetClock(func() time.Time { return old })
	res, err := store.Enqueue(ctx, EnqueueRequest{JobType: JobPullVideoInfo})
	if err != nil {
		t.Fatalf("Enqueue 失败: %v", err)
	}
	if job, err := store.Claim(ctx, []string{QueueDefault}, old); err != nil || job == nil {
		t.Fatalf("预置抢占失败: job=%v err=%v", job, err)
	}
	store.SetClock(time.Now)
	if job, _ := store.Get(ctx, res.ID); job.Status != JobStatusRunning || job.Attempts != 1 {
		t.Fatalf("预置 running 状态异常: %+v", job)
	}

	pool := testPool(t, env, reg, []QueueConfig{
		{Name: "default", Queues: []string{QueueDefault}, Concurrency: 1},
	})
	if err := pool.Start(ctx); err != nil {
		t.Fatalf("Start 失败: %v", err)
	}
	defer shutdownPool(t, pool)

	waitFor(t, 3*time.Second, func() bool {
		j, err := pool.Store().Get(ctx, res.ID)
		return err == nil && j.Status == JobStatusDone
	}, "启动回收循环应回收卡死任务并重新执行")
	if ran.Load() != 1 {
		t.Errorf("处理器调用次数 = %d, want 1", ran.Load())
	}
	job, _ := pool.Store().Get(ctx, res.ID)
	if job.Attempts != 2 {
		t.Errorf("回收重跑后 attempts = %d, want 2", job.Attempts)
	}
}
