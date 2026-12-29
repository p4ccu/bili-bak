package queue

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestVideoAndAudioQueueUniqueKeys(t *testing.T) {
	if got := VideoQueueUniqueKey(77); got != "video:77" {
		t.Errorf("VideoQueueUniqueKey = %q, want video:77", got)
	}
	if got := AudioQueueUniqueKey(88); got != "audio:88" {
		t.Errorf("AudioQueueUniqueKey = %q, want audio:88", got)
	}
	if DownloadQueueMaxRetries != 3 {
		t.Errorf("MAX_RETRIES = %d, want 3", DownloadQueueMaxRetries)
	}
	if DownloadQueueStuckTimeout <= 3600*time.Second {
		t.Errorf("STUCK_TIMEOUT = %s, 必须大于下载 Job 3600s 超时（避免长视频被重复派发）", DownloadQueueStuckTimeout)
	}
	if DownloadQueueHistoryDays != 7 {
		t.Errorf("HISTORY_DAYS = %d, want 7", DownloadQueueHistoryDays)
	}
}

func TestDownloadQueueEnqueueDedupeAndReuse(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	coord := NewDownloadQueueCoordinator(env.DB)
	clock := newFakeClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	coord.SetClock(clock.Now)

	id, created, err := coord.Enqueue(ctx, DownloadQueueRequest{VideoID: 5, VideoPartID: 77})
	if err != nil || !created || id == 0 {
		t.Fatalf("首次 Enqueue = (%d,%v,%v)", id, created, err)
	}
	task, err := coord.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get 失败: %v", err)
	}
	if task.Type != DownloadQueueTypeVideo || task.UniqueKey != "video:77" || task.Status != DownloadQueuePending {
		t.Errorf("任务字段异常: %+v", task)
	}
	if task.VideoPartID != 77 || task.VideoID != 5 || task.Priority != 0 || task.RetryCount != 0 {
		t.Errorf("任务数值异常: %+v", task)
	}

	// 活动任务（pending）不重复入队。
	dupID, created, err := coord.Enqueue(ctx, DownloadQueueRequest{VideoID: 5, VideoPartID: 77, Priority: 9})
	if err != nil || created || dupID != id {
		t.Fatalf("重复 Enqueue = (%d,%v,%v), want (%d,false,nil)", dupID, created, err, id)
	}
	// running 状态同样去重。
	if ok, err := coord.MarkRunning(ctx, id); err != nil || !ok {
		t.Fatalf("MarkRunning = (%v,%v)", ok, err)
	}
	if _, created, _ := coord.Enqueue(ctx, DownloadQueueRequest{VideoID: 5, VideoPartID: 77}); created {
		t.Error("running 任务不应重复入队")
	}

	// 终态后复用同一行并重置字段。
	clock.Advance(time.Minute)
	if ok, err := coord.MarkFailed(ctx, id, "boom"); err != nil || !ok {
		t.Fatalf("MarkFailed = (%v,%v)", ok, err)
	}
	reuseID, created, err := coord.Enqueue(ctx, DownloadQueueRequest{VideoID: 5, VideoPartID: 77, Priority: 3})
	if err != nil || !created || reuseID != id {
		t.Fatalf("终态后 Enqueue = (%d,%v,%v), want 复用 id=%d", reuseID, created, err, id)
	}
	reused, _ := coord.Get(ctx, id)
	if reused.Status != DownloadQueuePending || reused.RetryCount != 0 || reused.ErrorMsg != "" || reused.Priority != 3 {
		t.Errorf("复用后字段未重置: %+v", reused)
	}
	if !reused.CompletedAt.IsZero() || !reused.ScheduledAt.IsZero() {
		t.Errorf("复用后 completed_at/scheduled_at 应清空: %+v", reused)
	}

	// audio 任务：unique_key=audio:{video_id}，video_part_id 为 NULL。
	audioID, created, err := coord.Enqueue(ctx, DownloadQueueRequest{Type: DownloadQueueTypeAudio, VideoID: 5})
	if err != nil || !created || audioID == 0 {
		t.Fatalf("audio Enqueue = (%d,%v,%v)", audioID, created, err)
	}
	audioTask, _ := coord.Get(ctx, audioID)
	if audioTask.Type != DownloadQueueTypeAudio || audioTask.UniqueKey != "audio:5" || audioTask.VideoPartID != 0 {
		t.Errorf("audio 任务字段异常: %+v", audioTask)
	}

	// 参数校验。
	if _, _, err := coord.Enqueue(ctx, DownloadQueueRequest{Type: "podcast", VideoID: 1, VideoPartID: 2}); err == nil {
		t.Error("非法 type 应报错")
	}
	if _, _, err := coord.Enqueue(ctx, DownloadQueueRequest{VideoID: 0, VideoPartID: 2}); err == nil {
		t.Error("缺少 video_id 应报错")
	}
	if _, _, err := coord.Enqueue(ctx, DownloadQueueRequest{VideoID: 1}); err == nil {
		t.Error("视频任务缺少 video_part_id 应报错")
	}
	if _, err := coord.Get(ctx, 999999); err == nil {
		t.Error("不存在的 id 应报错")
	}
}

func TestDownloadQueueNextBatchAndRunningCount(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	coord := NewDownloadQueueCoordinator(env.DB)
	clock := newFakeClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	coord.SetClock(clock.Now)

	lowID, _, _ := coord.Enqueue(ctx, DownloadQueueRequest{VideoID: 1, VideoPartID: 1, Priority: 0})
	highID, _, _ := coord.Enqueue(ctx, DownloadQueueRequest{VideoID: 2, VideoPartID: 2, Priority: 10})
	midID, _, _ := coord.Enqueue(ctx, DownloadQueueRequest{VideoID: 3, VideoPartID: 3, Priority: 5})

	batch, err := coord.NextBatch(ctx, 10)
	if err != nil || len(batch) != 3 {
		t.Fatalf("NextBatch = (%d,%v), want 3 行", len(batch), err)
	}
	if batch[0].ID != highID || batch[1].ID != midID || batch[2].ID != lowID {
		t.Errorf("NextBatch 顺序 = [%d,%d,%d], want [%d,%d,%d]（priority DESC, id ASC）",
			batch[0].ID, batch[1].ID, batch[2].ID, highID, midID, lowID)
	}
	limited, err := coord.NextBatch(ctx, 2)
	if err != nil || len(limited) != 2 || limited[0].ID != highID {
		t.Errorf("NextBatch(2) = %+v (err=%v)", limited, err)
	}
	if empty, err := coord.NextBatch(ctx, 0); err != nil || len(empty) != 0 {
		t.Errorf("NextBatch(0) 应为空: %+v (err=%v)", empty, err)
	}

	if n, err := coord.RunningCount(ctx); err != nil || n != 0 {
		t.Errorf("RunningCount 初始 = (%d,%v), want 0", n, err)
	}
	if ok, err := coord.MarkRunning(ctx, highID); err != nil || !ok {
		t.Fatalf("MarkRunning = (%v,%v)", ok, err)
	}
	if n, err := coord.RunningCount(ctx); err != nil || n != 1 {
		t.Errorf("RunningCount = (%d,%v), want 1", n, err)
	}
	batch, err = coord.NextBatch(ctx, 10)
	if err != nil || len(batch) != 2 {
		t.Fatalf("MarkRunning 后 NextBatch = (%d,%v), want 2 行", len(batch), err)
	}
	running, _ := coord.Get(ctx, highID)
	if running.Status != DownloadQueueRunning || running.ScheduledAt.IsZero() {
		t.Errorf("MarkRunning 后字段异常: %+v", running)
	}
}

func TestDownloadQueueMarkStates(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	coord := NewDownloadQueueCoordinator(env.DB)
	clock := newFakeClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	coord.SetClock(clock.Now)

	id, _, _ := coord.Enqueue(ctx, DownloadQueueRequest{VideoID: 1, VideoPartID: 11})

	// pending 状态下 MarkPending 无效（仅 running → pending）。
	if ok, err := coord.MarkPending(ctx, id); err != nil || ok {
		t.Errorf("pending MarkPending = (%v,%v), want false", ok, err)
	}
	if ok, err := coord.MarkRunning(ctx, id); err != nil || !ok {
		t.Fatalf("MarkRunning = (%v,%v)", ok, err)
	}
	if ok, err := coord.MarkPending(ctx, id); err != nil || !ok {
		t.Fatalf("running MarkPending = (%v,%v)", ok, err)
	}
	task, _ := coord.Get(ctx, id)
	if task.Status != DownloadQueuePending {
		t.Errorf("MarkPending 后 status = %q", task.Status)
	}

	// MarkDone 清空 error_msg 并写 completed_at。
	_, _ = coord.MarkRunning(ctx, id)
	if ok, err := coord.MarkFailed(ctx, id, "boom"); err != nil || !ok {
		t.Fatalf("MarkFailed = (%v,%v)", ok, err)
	}
	failed, _ := coord.Get(ctx, id)
	if failed.Status != DownloadQueueFailed || failed.ErrorMsg != "boom" || failed.CompletedAt.IsZero() {
		t.Errorf("MarkFailed 后字段异常: %+v", failed)
	}
	if ok, err := coord.MarkDone(ctx, id); err != nil || !ok {
		t.Fatalf("MarkDone = (%v,%v)", ok, err)
	}
	done, _ := coord.Get(ctx, id)
	if done.Status != DownloadQueueDone || done.ErrorMsg != "" || done.CompletedAt.IsZero() {
		t.Errorf("MarkDone 后字段异常: %+v", done)
	}

	// 错误信息按 500 字符截断。
	long := strings.Repeat("错", 600)
	if ok, err := coord.MarkFailed(ctx, id, long); err != nil || !ok {
		t.Fatalf("MarkFailed(长错误) = (%v,%v)", ok, err)
	}
	truncated, _ := coord.Get(ctx, id)
	if got := len([]rune(truncated.ErrorMsg)); got != downloadQueueErrorMaxRunes {
		t.Errorf("error_msg 长度 = %d, want %d", got, downloadQueueErrorMaxRunes)
	}

	if ok, err := coord.MarkRunning(ctx, 999999); err != nil || ok {
		t.Errorf("不存在 id MarkRunning = (%v,%v), want false", ok, err)
	}
}

func TestTruncateDownloadQueueErrorKeepsTail(t *testing.T) {
	msg := strings.Repeat("a", 600) + "ERROR: unable to download video data: HTTP Error 424"
	got := truncateDownloadQueueError(msg)
	if n := len([]rune(got)); n != downloadQueueErrorMaxRunes {
		t.Fatalf("截断长度 = %d, want %d", n, downloadQueueErrorMaxRunes)
	}
	if !strings.HasSuffix(got, "HTTP Error 424") {
		t.Fatalf("应保留末尾错误原因，got=%q", got)
	}
}

func TestDownloadQueueMarkRetryOrFailedExhaustsAtThree(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	coord := NewDownloadQueueCoordinator(env.DB)
	clock := newFakeClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	coord.SetClock(clock.Now)

	id, _, _ := coord.Enqueue(ctx, DownloadQueueRequest{VideoID: 1, VideoPartID: 21})

	status, retries, err := coord.MarkRetryOrFailed(ctx, id, "boom")
	if err != nil || status != DownloadQueuePending || retries != 1 {
		t.Fatalf("第 1 次失败 = (%q,%d,%v), want (pending,1,nil)", status, retries, err)
	}
	task, _ := coord.Get(ctx, id)
	if task.ErrorMsg != "[retry 1] boom" || task.Status != DownloadQueuePending || task.RetryCount != 1 {
		t.Errorf("第 1 次失败后字段异常: %+v", task)
	}
	if !task.CompletedAt.IsZero() {
		t.Errorf("重试中不应写 completed_at: %+v", task)
	}

	status, retries, err = coord.MarkRetryOrFailed(ctx, id, "boom2")
	if err != nil || status != DownloadQueuePending || retries != 2 {
		t.Fatalf("第 2 次失败 = (%q,%d,%v), want (pending,2,nil)", status, retries, err)
	}
	task, _ = coord.Get(ctx, id)
	if task.ErrorMsg != "[retry 2] boom2" {
		t.Errorf("第 2 次失败 error_msg = %q", task.ErrorMsg)
	}

	status, retries, err = coord.MarkRetryOrFailed(ctx, id, "boom3")
	if err != nil || status != DownloadQueueFailed || retries != 3 {
		t.Fatalf("第 3 次失败 = (%q,%d,%v), want (failed,3,nil)", status, retries, err)
	}
	task, _ = coord.Get(ctx, id)
	if task.Status != DownloadQueueFailed || task.RetryCount != 3 || task.CompletedAt.IsZero() {
		t.Errorf("耗尽重试后字段异常: %+v", task)
	}
	if task.ErrorMsg != "boom3" {
		t.Errorf("最终 error_msg = %q, want boom3（不带 [retry N] 前缀）", task.ErrorMsg)
	}
	// 截断：长错误不超 500 字符。
	if _, _, err := coord.MarkRetryOrFailed(ctx, 999999, "x"); err == nil {
		t.Error("不存在的 id 应报错")
	}
}

func TestDownloadQueueResetStuckTasks(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	coord := NewDownloadQueueCoordinator(env.DB)
	clock := newFakeClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	coord.SetClock(clock.Now)

	stuckID, _, _ := coord.Enqueue(ctx, DownloadQueueRequest{VideoID: 1, VideoPartID: 31})
	freshID, _, _ := coord.Enqueue(ctx, DownloadQueueRequest{VideoID: 1, VideoPartID: 32})
	nullID, _, _ := coord.Enqueue(ctx, DownloadQueueRequest{VideoID: 1, VideoPartID: 33})
	for _, id := range []int64{stuckID, freshID, nullID} {
		if ok, err := coord.MarkRunning(ctx, id); err != nil || !ok {
			t.Fatalf("MarkRunning(%d) = (%v,%v)", id, ok, err)
		}
	}

	// 3600s：不超过单次下载 Job 超时，不应回收（否则长视频会被重复派发）。
	clock.Advance(3600 * time.Second)
	if n, err := coord.ResetStuckTasks(ctx); err != nil || n != 0 {
		t.Fatalf("3600s 时 ResetStuckTasks = (%d,%v), want 0", n, err)
	}

	// 再推进 200s（累计 3800s > 3700s）：stuckID 应退回 pending。
	clock.Advance(200 * time.Second)
	if ok, err := coord.MarkRunning(ctx, freshID); err != nil || !ok {
		t.Fatalf("重新 MarkRunning(fresh) = (%v,%v)", ok, err)
	}
	// nullID 的 scheduled_at 置空（历史异常数据），不应被回收（与 PHP 一致）。
	if _, err := env.DB.MainWrite().Exec(`UPDATE download_queue SET scheduled_at = NULL WHERE id = ?`, nullID); err != nil {
		t.Fatalf("清空 scheduled_at 失败: %v", err)
	}

	n, err := coord.ResetStuckTasks(ctx)
	if err != nil {
		t.Fatalf("ResetStuckTasks 失败: %v", err)
	}
	if n != 1 {
		t.Fatalf("ResetStuckTasks 回收数 = %d, want 1", n)
	}
	stuck, _ := coord.Get(ctx, stuckID)
	if stuck.Status != DownloadQueuePending || stuck.ErrorMsg != "Reset: stuck timeout" {
		t.Errorf("卡死任务回收后异常: %+v", stuck)
	}
	if fresh, _ := coord.Get(ctx, freshID); fresh.Status != DownloadQueueRunning {
		t.Errorf("刚标记 running 的任务不应被回收: %+v", fresh)
	}
	if nullTask, _ := coord.Get(ctx, nullID); nullTask.Status != DownloadQueueRunning {
		t.Errorf("scheduled_at 为空不应被回收: %+v", nullTask)
	}
}

func TestDownloadQueueCleanupHistoryKeepsFailedAndRecent(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	coord := NewDownloadQueueCoordinator(env.DB)
	clock := newFakeClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	coord.SetClock(clock.Now)

	oldDoneID, _, _ := coord.Enqueue(ctx, DownloadQueueRequest{VideoID: 1, VideoPartID: 41})
	oldCancelledID, _, _ := coord.Enqueue(ctx, DownloadQueueRequest{VideoID: 1, VideoPartID: 42})
	oldFailedID, _, _ := coord.Enqueue(ctx, DownloadQueueRequest{VideoID: 1, VideoPartID: 43})
	if ok, _ := coord.MarkDone(ctx, oldDoneID); !ok {
		t.Fatal("MarkDone 失败")
	}
	if ok, _ := coord.MarkFailed(ctx, oldFailedID, "boom"); !ok {
		t.Fatal("MarkFailed 失败")
	}
	if _, err := env.DB.MainWrite().Exec(
		`UPDATE download_queue SET status = ? WHERE id = ?`, DownloadQueueCancelled, oldCancelledID); err != nil {
		t.Fatalf("设置 cancelled 失败: %v", err)
	}

	// 8 天后：清理 7 天前的 done/cancelled；failed 保留。
	clock.Advance(8 * 24 * time.Hour)
	recentDoneID, _, _ := coord.Enqueue(ctx, DownloadQueueRequest{VideoID: 1, VideoPartID: 44})
	if ok, _ := coord.MarkDone(ctx, recentDoneID); !ok {
		t.Fatal("MarkDone 失败")
	}

	removed, err := coord.CleanupHistory(ctx)
	if err != nil {
		t.Fatalf("CleanupHistory 失败: %v", err)
	}
	if removed != 2 {
		t.Fatalf("CleanupHistory 删除数 = %d, want 2（old done + old cancelled）", removed)
	}
	if _, err := coord.Get(ctx, oldDoneID); err == nil {
		t.Error("7 天前 done 行应被删除")
	}
	if _, err := coord.Get(ctx, oldCancelledID); err == nil {
		t.Error("7 天前 cancelled 行应被删除")
	}
	if _, err := coord.Get(ctx, oldFailedID); err != nil {
		t.Errorf("failed 行不应被清理: %v", err)
	}
	if _, err := coord.Get(ctx, recentDoneID); err != nil {
		t.Errorf("近期 done 行不应被清理: %v", err)
	}
}
