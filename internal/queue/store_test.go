package queue

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"
)

func newTestStore(env *queueEnv, clock *fakeClock) *JobStore {
	store := NewJobStore(env.DB)
	store.SetClock(clock.Now)
	return store
}

func TestEnqueueDefaultsAndPayload(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	clock := newFakeClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	store := newTestStore(env, clock)

	res, err := store.Enqueue(ctx, EnqueueRequest{
		JobType: JobDownloadComments,
		Payload: DownloadCommentsPayload{VideoID: 99, Sleep: 3},
	})
	if err != nil || res.ID == 0 || res.Deduplicated {
		t.Fatalf("Enqueue = (%+v,%v)", res, err)
	}
	job, err := store.Get(ctx, res.ID)
	if err != nil {
		t.Fatalf("Get 失败: %v", err)
	}
	if job.Queue != QueueComments {
		t.Errorf("queue = %q, want %q（按 spec 默认队列）", job.Queue, QueueComments)
	}
	if job.MaxAttempts != 3 || job.Attempts != 0 {
		t.Errorf("max_attempts = %d attempts = %d, want 3/0", job.MaxAttempts, job.Attempts)
	}
	if job.Status != JobStatusPending || job.LockedAt.IsZero() == false || job.LastError != "" {
		t.Errorf("初始状态异常: %+v", job)
	}
	if !job.RunAt.Equal(clock.Now().Truncate(time.Second)) {
		t.Errorf("run_at = %s, want %s", job.RunAt, clock.Now())
	}
	var payload DownloadCommentsPayload
	if err := job.Decode(&payload); err != nil {
		t.Fatalf("Decode 失败: %v", err)
	}
	if payload.VideoID != 99 || payload.Sleep != 3 || payload.Limit != nil {
		t.Errorf("payload = %+v", payload)
	}

	// 显式 queue / max_attempts 覆盖默认值；nil payload → {}。
	res2, err := store.Enqueue(ctx, EnqueueRequest{Queue: QueueFast, JobType: JobPullVideoInfo, MaxAttempts: 5})
	if err != nil {
		t.Fatalf("Enqueue 失败: %v", err)
	}
	job2, _ := store.Get(ctx, res2.ID)
	if job2.Queue != QueueFast || job2.MaxAttempts != 5 {
		t.Errorf("覆盖失败: queue=%q max_attempts=%d", job2.Queue, job2.MaxAttempts)
	}
	if string(job2.Payload) != "{}" {
		t.Errorf("nil payload = %q, want {}", string(job2.Payload))
	}

	// 未知 jobType 可入队（回落 default / 1 次尝试）。
	res3, err := store.Enqueue(ctx, EnqueueRequest{JobType: "custom_unknown"})
	if err != nil {
		t.Fatalf("未知类型 Enqueue 失败: %v", err)
	}
	job3, _ := store.Get(ctx, res3.ID)
	if job3.Queue != QueueDefault || job3.MaxAttempts != 1 {
		t.Errorf("未知类型默认值: queue=%q max_attempts=%d", job3.Queue, job3.MaxAttempts)
	}

	if _, err := store.Enqueue(ctx, EnqueueRequest{JobType: "  "}); err == nil {
		t.Error("空 job_type 应报错")
	}
	if _, err := store.Enqueue(ctx, EnqueueRequest{JobType: JobSendMail, Payload: json.RawMessage("{bad")}); err == nil {
		t.Error("非法 RawMessage payload 应报错")
	}
}

func TestEnqueueUniqueKeyDeduplicates(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	clock := newFakeClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	store := newTestStore(env, clock)

	first, err := store.Enqueue(ctx, EnqueueRequest{JobType: JobRebuildVideosCache, UniqueKey: "rebuild"})
	if err != nil || first.Deduplicated {
		t.Fatalf("首次 Enqueue = (%+v,%v)", first, err)
	}
	second, err := store.Enqueue(ctx, EnqueueRequest{JobType: JobRebuildVideosCache, UniqueKey: "rebuild"})
	if err != nil {
		t.Fatalf("二次 Enqueue 失败: %v", err)
	}
	if !second.Deduplicated || second.ID != first.ID {
		t.Errorf("二次 Enqueue = %+v, want 去重返回 id=%d", second, first.ID)
	}
	if n := countJobs(t, env, "", ""); n != 1 {
		t.Errorf("go_jobs 行数 = %d, want 1", n)
	}

	// 任务完成后 unique_key 释放，可再次入队。
	if err := store.Complete(ctx, first.ID); err != nil {
		t.Fatalf("Complete 失败: %v", err)
	}
	third, err := store.Enqueue(ctx, EnqueueRequest{JobType: JobRebuildVideosCache, UniqueKey: "rebuild"})
	if err != nil {
		t.Fatalf("完成后 Enqueue 失败: %v", err)
	}
	if third.Deduplicated || third.ID == first.ID {
		t.Errorf("完成后应新建任务: %+v", third)
	}
}

func TestEnqueueRunAtAndClaimDelay(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	clock := newFakeClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	store := newTestStore(env, clock)

	res, err := store.Enqueue(ctx, EnqueueRequest{
		JobType: JobBilibiliSuspendResume,
		RunAt:   clock.Now().Add(2 * time.Hour),
	})
	if err != nil {
		t.Fatalf("Enqueue 失败: %v", err)
	}
	job, err := store.Claim(ctx, []string{QueueDefault}, clock.Now())
	if err != nil {
		t.Fatalf("Claim 失败: %v", err)
	}
	if job != nil {
		t.Fatalf("未到 run_at 不应被抢占: %+v", job)
	}

	clock.Advance(2*time.Hour + time.Minute)
	job, err = store.Claim(ctx, []string{QueueDefault}, clock.Now())
	if err != nil || job == nil {
		t.Fatalf("到点后应可抢占: job=%v err=%v", job, err)
	}
	if job.ID != res.ID {
		t.Errorf("抢占 id = %d, want %d", job.ID, res.ID)
	}
	if job.Status != JobStatusRunning || job.Attempts != 1 || job.LockedAt.IsZero() {
		t.Errorf("抢占后状态异常: %+v", job)
	}
}

func TestClaimIsAtomicAcrossConcurrentClaimers(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	clock := newFakeClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))

	const total = 40
	setup := newTestStore(env, clock)
	for i := 0; i < total; i++ {
		if _, err := setup.Enqueue(ctx, EnqueueRequest{JobType: JobDownloadVideoTags, Payload: map[string]any{"video_id": i}}); err != nil {
			t.Fatalf("Enqueue 失败: %v", err)
		}
	}

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		claimed = make(map[int64]int)
		errs    []error
	)
	// 用独立 JobStore 实例模拟多个并发消费者（共享同一 SQLite 写连接池）。
	for w := 0; w < total; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			store := NewJobStore(env.DB)
			store.SetClock(clock.Now)
			for {
				job, err := store.Claim(ctx, []string{QueueDefault}, clock.Now())
				if err != nil {
					mu.Lock()
					errs = append(errs, err)
					mu.Unlock()
					return
				}
				if job == nil {
					return
				}
				mu.Lock()
				claimed[job.ID]++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	for _, err := range errs {
		t.Fatalf("并发 Claim 出错: %v", err)
	}
	if len(claimed) != total {
		t.Fatalf("被抢占任务数 = %d, want %d", len(claimed), total)
	}
	for id, count := range claimed {
		if count != 1 {
			t.Errorf("任务 %d 被抢占 %d 次，want 1（必须原子不重复）", id, count)
		}
	}
	if running := countJobs(t, env, "", JobStatusRunning); running != total {
		t.Errorf("running 行数 = %d, want %d", running, total)
	}
	if n, err := setup.CountByStatus(ctx, "", JobStatusRunning); err != nil || n != total {
		t.Errorf("CountByStatus running = (%d,%v), want %d", n, err, total)
	}
}

func TestClaimQueuePriorityAndIsolation(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	clock := newFakeClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	store := newTestStore(env, clock)

	defaultJob, err := store.Enqueue(ctx, EnqueueRequest{Queue: QueueDefault, JobType: JobUpdateFavList})
	if err != nil {
		t.Fatalf("Enqueue default 失败: %v", err)
	}
	fastJob, err := store.Enqueue(ctx, EnqueueRequest{Queue: QueueFast, JobType: JobRebuildVideosCache})
	if err != nil {
		t.Fatalf("Enqueue fast 失败: %v", err)
	}
	slowJob, err := store.Enqueue(ctx, EnqueueRequest{JobType: JobDownloadDanmaku})
	if err != nil {
		t.Fatalf("Enqueue slow 失败: %v", err)
	}
	if job, _ := store.Get(ctx, slowJob.ID); job.Queue != QueueSlow {
		t.Fatalf("download_danmaku 默认队列 = %q, want slow", job.Queue)
	}

	if job, err := store.Claim(ctx, []string{QueueDefault}, clock.Now()); err != nil || job == nil || job.ID != defaultJob.ID {
		t.Fatalf("Claim(default) = %v (err=%v), want 任务 %d", job, err, defaultJob.ID)
	}
	// fast 优先于 default。
	if job, err := store.Claim(ctx, []string{QueueFast, QueueDefault}, clock.Now()); err != nil || job == nil || job.ID != fastJob.ID {
		t.Fatalf("Claim(fast,default) = %v (err=%v), want 任务 %d", job, err, fastJob.ID)
	}
	// 队列隔离：只消费 fast/default 时不会再拿到 slow 任务。
	if job, err := store.Claim(ctx, []string{QueueFast, QueueDefault}, clock.Now()); err != nil || job != nil {
		t.Fatalf("Claim(fast,default) = %v (err=%v), want nil（slow 任务不可见）", job, err)
	}
	if job, err := store.Claim(ctx, []string{QueueSlow}, clock.Now()); err != nil || job == nil || job.ID != slowJob.ID {
		t.Fatalf("Claim(slow) = %v (err=%v), want 任务 %d", job, err, slowJob.ID)
	}
	if job, err := store.Claim(ctx, nil, clock.Now()); err != nil || job != nil {
		t.Errorf("Claim(nil) = %v (err=%v), want nil", job, err)
	}
}

func TestCompleteRetryLaterFailFinalAndCancel(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	clock := newFakeClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	store := newTestStore(env, clock)

	// 1) Complete
	res, _ := store.Enqueue(ctx, EnqueueRequest{JobType: JobUpdateFavList})
	if _, err := store.Claim(ctx, []string{QueueDefault}, clock.Now()); err != nil {
		t.Fatalf("Claim 失败: %v", err)
	}
	if err := store.Complete(ctx, res.ID); err != nil {
		t.Fatalf("Complete 失败: %v", err)
	}
	job, _ := store.Get(ctx, res.ID)
	if job.Status != JobStatusDone || !job.LockedAt.IsZero() || job.LastError != "" {
		t.Errorf("Complete 后状态异常: %+v", job)
	}

	// 2) RetryLater
	res2, _ := store.Enqueue(ctx, EnqueueRequest{JobType: JobUpdateFavList, MaxAttempts: 3})
	if _, err := store.Claim(ctx, []string{QueueDefault}, clock.Now()); err != nil {
		t.Fatalf("Claim 失败: %v", err)
	}
	nextRun := clock.Now().Add(90 * time.Second)
	if err := store.RetryLater(ctx, res2.ID, "第一次失败", nextRun); err != nil {
		t.Fatalf("RetryLater 失败: %v", err)
	}
	job2, _ := store.Get(ctx, res2.ID)
	if job2.Status != JobStatusPending || job2.LastError != "第一次失败" || job2.Attempts != 1 {
		t.Errorf("RetryLater 后状态异常: %+v", job2)
	}
	if !job2.RunAt.Equal(nextRun.Truncate(time.Second)) {
		t.Errorf("RetryLater run_at = %s, want %s", job2.RunAt, nextRun)
	}
	if again, _ := store.Claim(ctx, []string{QueueDefault}, clock.Now()); again != nil {
		t.Fatalf("未到重试时间不应抢占: %+v", again)
	}

	// 3) FailFinal
	if err := store.FailFinal(ctx, res2.ID, "最终失败"); err != nil {
		t.Fatalf("FailFinal 失败: %v", err)
	}
	job2, _ = store.Get(ctx, res2.ID)
	if job2.Status != JobStatusFailed || job2.LastError != "最终失败" {
		t.Errorf("FailFinal 后状态异常: %+v", job2)
	}

	// 4) Cancel 仅 pending 可取消。
	res3, _ := store.Enqueue(ctx, EnqueueRequest{JobType: JobUpdateFavList})
	cancelled, err := store.Cancel(ctx, res3.ID)
	if err != nil || !cancelled {
		t.Fatalf("Cancel pending = (%v,%v), want true", cancelled, err)
	}
	if job3, _ := store.Get(ctx, res3.ID); job3.Status != JobStatusCancelled {
		t.Errorf("Cancel 后 status = %q", job3.Status)
	}
	if cancelled, err := store.Cancel(ctx, res3.ID); err != nil || cancelled {
		t.Errorf("重复 Cancel = (%v,%v), want false", cancelled, err)
	}
	if cancelled, _ := store.Cancel(ctx, 999999); cancelled {
		t.Error("不存在的任务 Cancel 应为 false")
	}

	// 5) Get 不存在 → ErrJobNotFound；错误信息按 rune 截断。
	if _, err := store.Get(ctx, 999999); !errors.Is(err, ErrJobNotFound) {
		t.Errorf("Get 不存在 = %v, want ErrJobNotFound", err)
	}
	long := make([]rune, 1500)
	for i := range long {
		long[i] = '中'
	}
	res4, _ := store.Enqueue(ctx, EnqueueRequest{JobType: JobUpdateFavList})
	if err := store.FailFinal(ctx, res4.ID, string(long)); err != nil {
		t.Fatalf("FailFinal 长错误失败: %v", err)
	}
	job4, _ := store.Get(ctx, res4.ID)
	if got := len([]rune(job4.LastError)); got != jobErrorMaxRunes {
		t.Errorf("last_error 长度 = %d, want %d", got, jobErrorMaxRunes)
	}
}

func TestReclaimStuckRequeuesOrFails(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	clock := newFakeClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	store := newTestStore(env, clock)
	timeoutFor := func(jobType string) time.Duration {
		if spec, ok := SpecFor(jobType); ok {
			return spec.Timeout
		}
		return 0
	}

	// a: pull_video_info（timeout 120s、max 3）→ attempts 1 < 3，应退回 pending。
	a, err := store.Enqueue(ctx, EnqueueRequest{JobType: JobPullVideoInfo})
	if err != nil {
		t.Fatalf("Enqueue a 失败: %v", err)
	}
	// b: rebuild_videos_cache（fast、max 1）→ attempts 1 >= 1，应最终失败。
	b, err := store.Enqueue(ctx, EnqueueRequest{JobType: JobRebuildVideosCache})
	if err != nil {
		t.Fatalf("Enqueue b 失败: %v", err)
	}
	// 抢占顺序：fast 优先 → b，然后 a。
	if job, _ := store.Claim(ctx, []string{QueueFast, QueueDefault}, clock.Now()); job == nil || job.ID != b.ID {
		t.Fatalf("首次抢占 = %v, want b(%d)", job, b.ID)
	}
	if job, _ := store.Claim(ctx, []string{QueueFast, QueueDefault}, clock.Now()); job == nil || job.ID != a.ID {
		t.Fatalf("二次抢占 = %v, want a(%d)", job, a.ID)
	}

	// 推进 3 分钟：a/b 已超过 timeout（120s / 1800s? rebuild 为 1800s）。用 40 分钟覆盖两者。
	clock.Advance(40 * time.Minute)
	// c: 刚刚抢占，不应被回收。
	c, _ := store.Enqueue(ctx, EnqueueRequest{JobType: JobPullVideoInfo})
	if job, _ := store.Claim(ctx, []string{QueueDefault}, clock.Now()); job == nil || job.ID != c.ID {
		t.Fatalf("三次抢占 = %v, want c(%d)", job, c.ID)
	}
	// d: running 但 locked_at 丢失（异常数据）应视为卡死。
	d, _ := store.Enqueue(ctx, EnqueueRequest{JobType: JobPullVideoInfo})
	if job, _ := store.Claim(ctx, []string{QueueDefault}, clock.Now()); job == nil || job.ID != d.ID {
		t.Fatalf("四次抢占 = %v, want d(%d)", job, d.ID)
	}
	if _, err := env.DB.MainWrite().Exec(`UPDATE go_jobs SET locked_at = NULL WHERE id = ?`, d.ID); err != nil {
		t.Fatalf("清空 locked_at 失败: %v", err)
	}

	res, err := store.ReclaimStuck(ctx, timeoutFor, 0, clock.Now())
	if err != nil {
		t.Fatalf("ReclaimStuck 失败: %v", err)
	}
	if res.Requeued != 2 || res.Failed != 1 {
		t.Fatalf("ReclaimStuck = %+v, want requeued=2 failed=1", res)
	}

	jobA, _ := store.Get(ctx, a.ID)
	if jobA.Status != JobStatusPending || jobA.Attempts != 1 || jobA.LastError == "" || !jobA.LockedAt.IsZero() {
		t.Errorf("a 回收后状态异常: %+v", jobA)
	}
	if !jobA.RunAt.Equal(clock.Now().Truncate(time.Second)) {
		t.Errorf("a 回收后 run_at = %s, want %s", jobA.RunAt, clock.Now())
	}
	jobB, _ := store.Get(ctx, b.ID)
	if jobB.Status != JobStatusFailed || jobB.LastError == "" {
		t.Errorf("b 回收后应最终失败: %+v", jobB)
	}
	jobC, _ := store.Get(ctx, c.ID)
	if jobC.Status != JobStatusRunning {
		t.Errorf("c 未超时不应被回收: %+v", jobC)
	}
	jobD, _ := store.Get(ctx, d.ID)
	if jobD.Status != JobStatusPending {
		t.Errorf("d（locked_at 缺失）应被回收为 pending: %+v", jobD)
	}

	// 回收后的 a 可再次被抢占（attempts 变 2，仍未超过 max 3）。
	again, err := store.Claim(ctx, []string{QueueFast, QueueDefault}, clock.Now())
	if err != nil || again == nil || again.ID != a.ID {
		t.Fatalf("回收后再次抢占 = %v (err=%v), want a(%d)", again, err, a.ID)
	}
	if again.Attempts != 2 {
		t.Errorf("再次抢占 attempts = %d, want 2", again.Attempts)
	}
}

func TestListAndCountByStatus(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	clock := newFakeClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	store := newTestStore(env, clock)

	first, _ := store.Enqueue(ctx, EnqueueRequest{Queue: QueueMail, JobType: JobSendMail, Payload: SendMailPayload{Subject: "s"}})
	second, _ := store.Enqueue(ctx, EnqueueRequest{Queue: QueueFast, JobType: JobRebuildVideosCache})
	if _, err := store.Claim(ctx, []string{QueueFast}, clock.Now()); err != nil {
		t.Fatalf("Claim 失败: %v", err)
	}

	all, err := store.List(ctx, JobFilter{})
	if err != nil || len(all) != 2 {
		t.Fatalf("List(全部) = (%d,%v), want 2", len(all), err)
	}
	if all[0].ID != first.ID || all[1].ID != second.ID {
		t.Errorf("List 顺序异常: %d,%d", all[0].ID, all[1].ID)
	}

	mailOnly, err := store.List(ctx, JobFilter{Queue: QueueMail})
	if err != nil || len(mailOnly) != 1 || mailOnly[0].ID != first.ID {
		t.Errorf("List(queue=mail) = %+v (err=%v)", mailOnly, err)
	}
	byType, err := store.List(ctx, JobFilter{Type: JobRebuildVideosCache})
	if err != nil || len(byType) != 1 || byType[0].ID != second.ID {
		t.Errorf("List(type) = %+v (err=%v)", byType, err)
	}
	running, err := store.List(ctx, JobFilter{Status: JobStatusRunning})
	if err != nil || len(running) != 1 || running[0].ID != second.ID {
		t.Errorf("List(status=running) = %+v (err=%v)", running, err)
	}
	limited, err := store.List(ctx, JobFilter{Limit: 1})
	if err != nil || len(limited) != 1 {
		t.Errorf("List(limit=1) = %d 行 (err=%v), want 1", len(limited), err)
	}

	if n, err := store.CountByStatus(ctx, QueueMail, JobStatusPending); err != nil || n != 1 {
		t.Errorf("CountByStatus(mail,pending) = (%d,%v), want 1", n, err)
	}
	if n, err := store.CountByStatus(ctx, "", JobStatusPending); err != nil || n != 1 {
		t.Errorf("CountByStatus(全部,pending) = (%d,%v), want 1", n, err)
	}
	if n, err := store.CountByStatus(ctx, "", JobStatusRunning); err != nil || n != 1 {
		t.Errorf("CountByStatus(全部,running) = (%d,%v), want 1", n, err)
	}
}
