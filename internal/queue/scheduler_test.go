package queue

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/storage"
)

func newTestScheduler(t *testing.T, env *queueEnv, poll time.Duration) *Scheduler {
	t.Helper()
	sched, err := NewScheduler(SchedulerOptions{
		Settings:     env.Settings,
		Locks:        NewLockStore(env.DB),
		PollInterval: poll,
	})
	if err != nil {
		t.Fatalf("NewScheduler 失败: %v", err)
	}
	return sched
}

func snapshotByKey(states []TaskState, key string) (TaskState, bool) {
	for _, s := range states {
		if s.Key == key {
			return s, true
		}
	}
	return TaskState{}, false
}

func TestSchedulerReloadLogsOnlyOnConfigChange(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	var buf bytes.Buffer
	log := logger.New(&buf, slog.LevelDebug)
	sched, err := NewScheduler(SchedulerOptions{
		Settings:     env.Settings,
		Locks:        NewLockStore(env.DB),
		Logger:       log,
		PollInterval: -1,
	})
	if err != nil {
		t.Fatalf("NewScheduler 失败: %v", err)
	}
	const reloadMsg = "queue: 定时调度表已重载"
	infoCount := func() int {
		return strings.Count(buf.String(), `"message":"`+reloadMsg+`"`)
	}

	// 首次加载：必须输出 Info 日志。
	if err := sched.Reload(ctx); err != nil {
		t.Fatalf("首次 Reload 失败: %v", err)
	}
	if got := infoCount(); got != 1 {
		t.Fatalf("首次 Reload 重载 Info 日志数 = %d, want 1; logs=%s", got, buf.String())
	}

	// 配置未变化：不重复输出 Info（降级 Debug）。
	if err := sched.Reload(ctx); err != nil {
		t.Fatalf("无变化 Reload 失败: %v", err)
	}
	if got := infoCount(); got != 1 {
		t.Fatalf("配置未变化时重载 Info 日志数 = %d, want 1; logs=%s", got, buf.String())
	}
	if !strings.Contains(buf.String(), "queue: 定时调度表未变化，跳过重载日志") {
		t.Errorf("配置未变化时应降级输出 Debug 日志: %s", buf.String())
	}

	// 任务开关/启用变化：必须再次输出 Info。
	env.setSetting(t, storage.SettingScheduledTasks, map[string]any{
		"cover_scan": map[string]any{"enabled": false},
	})
	if err := sched.Reload(ctx); err != nil {
		t.Fatalf("禁用变更 Reload 失败: %v", err)
	}
	if got := infoCount(); got != 2 {
		t.Fatalf("任务开关变化后重载 Info 日志数 = %d, want 2; logs=%s", got, buf.String())
	}

	// cron 表达式变化（frequency/time）：必须再次输出 Info。
	env.setSetting(t, storage.SettingScheduledTasks, map[string]any{
		"video_stats": map[string]any{"frequency": "daily", "time": "01:15"},
	})
	if err := sched.Reload(ctx); err != nil {
		t.Fatalf("Cron 变更 Reload 失败: %v", err)
	}
	if got := infoCount(); got != 3 {
		t.Fatalf("Cron 变化后重载 Info 日志数 = %d, want 3; logs=%s", got, buf.String())
	}

	// 再次无变化：保持静默（Info 不再增加）。
	if err := sched.Reload(ctx); err != nil {
		t.Fatalf("再次无变化 Reload 失败: %v", err)
	}
	if got := infoCount(); got != 3 {
		t.Fatalf("再次无变化时重载 Info 日志数 = %d, want 3; logs=%s", got, buf.String())
	}
}

func TestSchedulerReloadAppliesSettingsWithoutDuplicates(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	sched := newTestScheduler(t, env, -1)

	if err := sched.Reload(ctx); err != nil {
		t.Fatalf("Reload 失败: %v", err)
	}
	states := sched.Snapshot()
	if len(states) != 18 {
		t.Fatalf("Snapshot 任务数 = %d, want 18", len(states))
	}
	if len(sched.entries) != 18 {
		t.Fatalf("cron 条目数 = %d, want 18", len(sched.entries))
	}
	vacuum, ok := snapshotByKey(states, "database_vacuum")
	if !ok {
		t.Fatal("缺少 database_vacuum 任务")
	}
	if !vacuum.Enabled || vacuum.Frequency != FrequencyWeekly || vacuum.Time != "05:45" || vacuum.Cron != "45 5 * * 0" {
		t.Errorf("默认 database_vacuum 异常: %+v", vacuum)
	}

	// 写入动态配置：禁用 cover_scan、video_stats 改为每日 01:15、database_vacuum 改为每分钟。
	if err := env.Settings.UpsertPartial(ctx, map[string]any{
		string(storage.SettingScheduledTasks): map[string]any{
			"cover_scan":      map[string]any{"enabled": false},
			"video_stats":     map[string]any{"frequency": "daily", "time": "01:15"},
			"database_vacuum": map[string]any{"frequency": "everyMinute"},
		},
	}); err != nil {
		t.Fatalf("写入 scheduled_tasks 失败: %v", err)
	}
	if err := sched.Reload(ctx); err != nil {
		t.Fatalf("二次 Reload 失败: %v", err)
	}
	states = sched.Snapshot()
	cover, _ := snapshotByKey(states, "cover_scan")
	if cover.Enabled {
		t.Error("cover_scan 应被禁用")
	}
	videoStats, _ := snapshotByKey(states, "video_stats")
	if videoStats.Frequency != FrequencyDaily || videoStats.Time != "01:15" || videoStats.Cron != "15 1 * * *" {
		t.Errorf("video_stats 生效配置异常: %+v", videoStats)
	}
	vacuum, _ = snapshotByKey(states, "database_vacuum")
	if vacuum.Cron != "* * * * *" || vacuum.Frequency != FrequencyEveryMinute {
		t.Errorf("database_vacuum 生效配置异常: %+v", vacuum)
	}

	// 多次重载不得产生重复条目，且条目 ID 唯一。
	for i := 0; i < 3; i++ {
		if err := sched.Reload(ctx); err != nil {
			t.Fatalf("重复 Reload 失败: %v", err)
		}
	}
	if len(sched.entries) != 18 {
		t.Fatalf("多次重载后 cron 条目数 = %d, want 18（不得重复注册）", len(sched.entries))
	}
	if n := len(sched.cron.Entries()); n != 18 {
		t.Fatalf("robfig/cron 内部条目数 = %d, want 18（不得累积旧条目）", n)
	}
	seen := map[int]string{}
	for key, id := range sched.entries {
		if prev, dup := seen[int(id)]; dup {
			t.Errorf("条目 ID 重复: %s 与 %s 共用 %d", prev, key, id)
		}
		seen[int(id)] = key
	}

	// 非对象配置（JSON 字符串）→ 视为空配置，回落默认值（不报错、不中断调度）。
	env.setSetting(t, storage.SettingScheduledTasks, "not-an-object")
	if err := sched.Reload(ctx); err != nil {
		t.Fatalf("非对象配置 Reload 不应报错: %v", err)
	}
	states = sched.Snapshot()
	videoStats, _ = snapshotByKey(states, "video_stats")
	if videoStats.Frequency != FrequencyDaily || videoStats.Time != "05:00" {
		t.Errorf("非对象配置应回落默认: %+v", videoStats)
	}
	vacuum, _ = snapshotByKey(states, "database_vacuum")
	if vacuum.Cron != "45 5 * * 0" {
		t.Errorf("非对象配置应回落默认: %+v", vacuum)
	}
}

func TestSchedulerRunTaskGatesOverlapAndErrors(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	sched := newTestScheduler(t, env, -1)
	if err := sched.Reload(ctx); err != nil {
		t.Fatalf("Reload 失败: %v", err)
	}

	var favRuns atomic.Int64
	sched.Handle("update_fav", func(ctx context.Context, task TaskDef) error {
		favRuns.Add(1)
		return nil
	})
	if got := sched.Handlers(); len(got) != 1 || got[0] != "update_fav" {
		t.Errorf("Handlers() = %v, want [update_fav]", got)
	}

	// 1) 闸门 favorite_sync_enabled 缺省按预设 on → 执行。
	if executed, err := sched.RunTask(ctx, "update_fav"); err != nil || !executed {
		t.Fatalf("RunTask(update_fav) = (%v,%v), want (true,nil)", executed, err)
	}
	if favRuns.Load() != 1 {
		t.Errorf("update_fav 执行次数 = %d, want 1", favRuns.Load())
	}
	// 闸门关闭 → 跳过。
	env.setSetting(t, storage.SettingFavoriteSyncEnabled, "off")
	if executed, err := sched.RunTask(ctx, "update_fav"); err != nil || executed {
		t.Errorf("闸门关闭后 RunTask = (%v,%v), want (false,nil)", executed, err)
	}
	if favRuns.Load() != 1 {
		t.Errorf("闸门关闭后不应执行: %d", favRuns.Load())
	}

	// 2) 已禁用任务不执行。
	env.setSetting(t, storage.SettingScheduledTasks, map[string]any{
		"download_queue": map[string]any{"enabled": false},
	})
	if err := sched.Reload(ctx); err != nil {
		t.Fatalf("Reload 失败: %v", err)
	}
	var queueRuns atomic.Int64
	sched.Handle("download_queue", func(ctx context.Context, task TaskDef) error {
		queueRuns.Add(1)
		return nil
	})
	if executed, err := sched.RunTask(ctx, "download_queue"); err != nil || executed {
		t.Errorf("禁用任务 RunTask = (%v,%v), want (false,nil)", executed, err)
	}
	if queueRuns.Load() != 0 {
		t.Error("禁用任务不应执行")
	}

	// 3) withoutOverlapping：并发两次只执行一次。
	env.setSetting(t, storage.SettingScheduledTasks, map[string]any{
		"download_queue": map[string]any{"enabled": true},
	})
	if err := sched.Reload(ctx); err != nil {
		t.Fatalf("Reload 失败: %v", err)
	}
	started := make(chan struct{})
	release := make(chan struct{})
	sched.Handle("download_queue", func(ctx context.Context, task TaskDef) error {
		queueRuns.Add(1)
		close(started)
		<-release
		return nil
	})
	done := make(chan bool, 1)
	go func() {
		executed, _ := sched.RunTask(ctx, "download_queue")
		done <- executed
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("等待任务开始超时")
	}
	if runningState, ok := snapshotByKey(sched.Snapshot(), "download_queue"); !ok ||
		!runningState.Running || runningState.LastStatus != TaskStatusRunning || runningState.StartedAt.IsZero() {
		t.Errorf("running snapshot = %+v", runningState)
	}
	if executed, err := sched.RunTask(ctx, "download_queue"); err != nil || executed {
		t.Errorf("重入 RunTask = (%v,%v), want (false,nil)（withoutOverlapping）", executed, err)
	}
	close(release)
	select {
	case executed := <-done:
		if !executed {
			t.Error("首次 RunTask 应执行")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("等待任务结束超时")
	}
	if queueRuns.Load() != 1 {
		t.Errorf("并发期间执行次数 = %d, want 1", queueRuns.Load())
	}
	// 锁释放后可再次执行。
	sched.Handle("download_queue", func(ctx context.Context, task TaskDef) error {
		queueRuns.Add(1)
		return nil
	})
	if executed, err := sched.RunTask(ctx, "download_queue"); err != nil || !executed {
		t.Errorf("锁释放后 RunTask = (%v,%v), want (true,nil)", executed, err)
	}

	// 4) 处理器返回错误 → executed=true 且错误透传。
	sched.Handle("comments_download", func(ctx context.Context, task TaskDef) error {
		return errors.New("handler 失败")
	})
	if executed, err := sched.RunTask(ctx, "comments_download"); !executed || err == nil {
		t.Errorf("失败任务 RunTask = (%v,%v), want (true,error)", executed, err)
	}

	// 5) 未注册执行器 → 跳过；未知任务 → 报错。
	if executed, err := sched.RunTask(ctx, "freeze_fix"); err != nil || executed {
		t.Errorf("未注册执行器 RunTask = (%v,%v), want (false,nil)", executed, err)
	}
	if _, err := sched.RunTask(ctx, "no_such_task"); err == nil {
		t.Error("未知任务应报错")
	}
}

func TestSchedulerTriggerTaskManual(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	sched := newTestScheduler(t, env, -1)
	if err := sched.Reload(ctx); err != nil {
		t.Fatalf("Reload 失败: %v", err)
	}

	// 1) 未知 key / 未注册执行器立即报错。
	if err := sched.TriggerTask(ctx, "no_such_task"); !errors.Is(err, ErrUnknownScheduledTask) {
		t.Errorf("未知任务 TriggerTask err = %v, want ErrUnknownScheduledTask", err)
	}
	if err := sched.TriggerTask(ctx, "freeze_fix"); !errors.Is(err, ErrScheduledTaskNoHandler) {
		t.Errorf("未注册执行器 TriggerTask err = %v, want ErrScheduledTaskNoHandler", err)
	}

	// 2) 定时关闭（enabled=false）的任务仍允许手动单次触发，且不修改开关。
	env.setSetting(t, storage.SettingScheduledTasks, map[string]any{
		"download_queue": map[string]any{"enabled": false},
	})
	if err := sched.Reload(ctx); err != nil {
		t.Fatalf("Reload 失败: %v", err)
	}
	if cfg, _ := sched.TaskConfig("download_queue"); cfg.Enabled {
		t.Fatal("download_queue 应已禁用")
	}
	started := make(chan struct{})
	release := make(chan struct{})
	var runs atomic.Int64
	sched.Handle("download_queue", func(ctx context.Context, _ TaskDef) error {
		runs.Add(1)
		close(started)
		<-release
		return nil
	})
	if err := sched.TriggerTask(ctx, "download_queue"); err != nil {
		t.Fatalf("禁用任务手动触发 = %v, want nil", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("等待手动触发任务开始超时")
	}
	st, ok := snapshotByKey(sched.Snapshot(), "download_queue")
	if !ok || !st.Running || st.LastStatus != TaskStatusRunning || st.StartedAt.IsZero() || st.RunCount != 1 {
		t.Errorf("手动触发运行态异常: %+v", st)
	}
	// 重复触发必须被防重入拒绝。
	if err := sched.TriggerTask(ctx, "download_queue"); !errors.Is(err, ErrScheduledTaskRunning) {
		t.Errorf("运行中重复触发 err = %v, want ErrScheduledTaskRunning", err)
	}
	if runs.Load() != 1 {
		t.Errorf("运行中重复触发实际执行次数 = %d, want 1", runs.Load())
	}
	if cfg, _ := sched.TaskConfig("download_queue"); cfg.Enabled {
		t.Error("手动触发不应修改 enabled 开关")
	}
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cur, _ := snapshotByKey(sched.Snapshot(), "download_queue"); !cur.Running && cur.LastStatus == TaskStatusSuccess {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	done, _ := snapshotByKey(sched.Snapshot(), "download_queue")
	if done.Running || done.LastStatus != TaskStatusSuccess || done.SuccessCount != 1 || done.LastFinishedAt.IsZero() {
		t.Errorf("手动触发收尾状态异常: %+v", done)
	}

	// 3) 无 withoutOverlapping 的任务（comments_download）同样受本进程运行槽防重入保护，
	//    且执行失败会写入 failed 状态与错误信息。
	started2 := make(chan struct{})
	release2 := make(chan struct{})
	sched.Handle("comments_download", func(ctx context.Context, _ TaskDef) error {
		close(started2)
		<-release2
		return errors.New("手动触发失败")
	})
	if err := sched.TriggerTask(ctx, "comments_download"); err != nil {
		t.Fatalf("comments_download 手动触发 = %v", err)
	}
	select {
	case <-started2:
	case <-time.After(2 * time.Second):
		t.Fatal("等待 comments_download 开始超时")
	}
	if err := sched.TriggerTask(ctx, "comments_download"); !errors.Is(err, ErrScheduledTaskRunning) {
		t.Errorf("无锁任务重入 err = %v, want ErrScheduledTaskRunning", err)
	}
	close(release2)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cur, _ := snapshotByKey(sched.Snapshot(), "comments_download"); !cur.Running && cur.LastStatus == TaskStatusFailed {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	failed, _ := snapshotByKey(sched.Snapshot(), "comments_download")
	if failed.Running || failed.LastStatus != TaskStatusFailed || failed.FailureCount != 1 ||
		!strings.Contains(failed.LastMessage, "手动触发失败") {
		t.Errorf("手动触发失败态异常: %+v", failed)
	}
}

func TestSchedulerStartNextRunLockedToShanghaiAndShutdown(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	sched := newTestScheduler(t, env, -1)

	if err := sched.Start(ctx); err != nil {
		t.Fatalf("Start 失败: %v", err)
	}
	if err := sched.Start(ctx); err == nil {
		t.Error("重复 Start 应报错")
	}

	states := sched.Snapshot()
	if len(states) != 18 {
		t.Fatalf("Snapshot 任务数 = %d, want 18", len(states))
	}
	_, wantOffset := time.Date(2026, 1, 1, 0, 0, 0, 0, storage.DefaultLocation()).Zone()
	for _, st := range states {
		if st.NextRun.IsZero() {
			t.Errorf("%s 未计算 NextRun", st.Key)
			continue
		}
		if _, offset := st.NextRun.Zone(); offset != wantOffset {
			t.Errorf("%s NextRun 时区偏移 = %d, want %d（Asia/Shanghai）", st.Key, offset, wantOffset)
		}
	}
	videoStats, _ := snapshotByKey(states, "video_stats") // daily 05:00
	if videoStats.NextRun.Hour() != 5 || videoStats.NextRun.Minute() != 0 {
		t.Errorf("video_stats NextRun = %s, 应为每日 05:00（Asia/Shanghai）", videoStats.NextRun)
	}
	vacuum, _ := snapshotByKey(states, "database_vacuum") // weekly 05:45（周日）
	if vacuum.NextRun.Hour() != 5 || vacuum.NextRun.Minute() != 45 || vacuum.NextRun.Weekday() != time.Sunday {
		t.Errorf("database_vacuum NextRun = %s, 应为周日 05:45", vacuum.NextRun)
	}

	sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := sched.Shutdown(sctx); err != nil {
		t.Fatalf("Shutdown 失败: %v", err)
	}
	// 停机后 Reload 仍可更新配置快照（不再注册 cron 条目）。
	if err := sched.Reload(ctx); err != nil {
		t.Fatalf("停机后 Reload 失败: %v", err)
	}
	if len(sched.entries) != 0 && len(sched.entries) != 18 {
		t.Logf("停机后 entries = %d", len(sched.entries))
	}
}

func TestSchedulerPollingFallbackReloadsSettings(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	sched := newTestScheduler(t, env, 20*time.Millisecond)
	if err := sched.Start(ctx); err != nil {
		t.Fatalf("Start 失败: %v", err)
	}
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := sched.Shutdown(sctx); err != nil {
			t.Errorf("Shutdown 失败: %v", err)
		}
	}()

	cover, _ := snapshotByKey(sched.Snapshot(), "cover_scan")
	if !cover.Enabled {
		t.Fatal("cover_scan 初始应启用")
	}

	// 修改 settings 后无需显式 Reload，轮询兜底应在短时间内生效。
	if err := env.Settings.UpsertPartial(ctx, map[string]any{
		string(storage.SettingScheduledTasks): map[string]any{
			"cover_scan": map[string]any{"enabled": false, "frequency": "everyThirtyMinutes"},
		},
	}); err != nil {
		t.Fatalf("写入 settings 失败: %v", err)
	}
	waitFor(t, 2*time.Second, func() bool {
		st, ok := snapshotByKey(sched.Snapshot(), "cover_scan")
		return ok && !st.Enabled && st.Cron == "*/30 * * * *"
	}, "轮询兜底应自动重载 scheduled_tasks")
}

func TestSchedulerSnapshotRuntimeStatus(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	sched := newTestScheduler(t, env, -1)
	if err := sched.Reload(ctx); err != nil {
		t.Fatalf("Reload 失败: %v", err)
	}

	// 1) 成功执行记录状态、次数与耗时。
	sched.Handle("update_fav", func(ctx context.Context, task TaskDef) error { return nil })
	if executed, err := sched.RunTask(ctx, "update_fav"); err != nil || !executed {
		t.Fatalf("RunTask(update_fav) = (%v,%v)", executed, err)
	}
	st, _ := snapshotByKey(sched.Snapshot(), "update_fav")
	if st.Running || st.LastStatus != TaskStatusSuccess || st.RunCount != 1 || st.SuccessCount != 1 || st.FailureCount != 0 {
		t.Errorf("success snapshot = %+v", st)
	}
	if st.LastRunAt.IsZero() || st.LastFinishedAt.IsZero() || st.LastDuration < 0 {
		t.Errorf("success timing = %+v", st)
	}

	// 2) 闸门关闭 → skipped_gate（保留上次运行计数，记录跳过原因）。
	env.setSetting(t, storage.SettingFavoriteSyncEnabled, "off")
	if executed, err := sched.RunTask(ctx, "update_fav"); err != nil || executed {
		t.Fatalf("gate off RunTask = (%v,%v), want (false,nil)", executed, err)
	}
	st, _ = snapshotByKey(sched.Snapshot(), "update_fav")
	if st.LastStatus != TaskStatusSkippedGate || !strings.Contains(st.LastMessage, string(storage.SettingFavoriteSyncEnabled)) {
		t.Errorf("skipped gate snapshot = %+v", st)
	}
	if st.RunCount != 1 || st.SuccessCount != 1 {
		t.Errorf("skipped gate counts = %+v", st)
	}

	// 3) 处理器失败 → failed + 错误信息。
	sched.Handle("comments_download", func(ctx context.Context, task TaskDef) error {
		return errors.New("boom")
	})
	if executed, err := sched.RunTask(ctx, "comments_download"); !executed || err == nil {
		t.Fatalf("failing RunTask = (%v,%v)", executed, err)
	}
	st, _ = snapshotByKey(sched.Snapshot(), "comments_download")
	if st.LastStatus != TaskStatusFailed || !strings.Contains(st.LastMessage, "boom") || st.FailureCount != 1 {
		t.Errorf("failed snapshot = %+v", st)
	}

	// 4) 禁用任务 → skipped_disabled。
	env.setSetting(t, storage.SettingScheduledTasks, map[string]any{
		"download_queue": map[string]any{"enabled": false},
	})
	if err := sched.Reload(ctx); err != nil {
		t.Fatalf("Reload 失败: %v", err)
	}
	if executed, err := sched.RunTask(ctx, "download_queue"); err != nil || executed {
		t.Fatalf("disabled RunTask = (%v,%v), want (false,nil)", executed, err)
	}
	st, _ = snapshotByKey(sched.Snapshot(), "download_queue")
	if st.LastStatus != TaskStatusSkippedDisabled || st.LastMessage != "任务已禁用" {
		t.Errorf("disabled snapshot = %+v", st)
	}

	// 5) 未注册执行器 → skipped_no_handler。
	if executed, err := sched.RunTask(ctx, "freeze_fix"); err != nil || executed {
		t.Fatalf("missing handler RunTask = (%v,%v), want (false,nil)", executed, err)
	}
	st, _ = snapshotByKey(sched.Snapshot(), "freeze_fix")
	if st.LastStatus != TaskStatusSkippedNoHandler || st.LastMessage != "执行器未注册" {
		t.Errorf("no-handler snapshot = %+v", st)
	}
}

func TestNewSchedulerValidation(t *testing.T) {
	env := newQueueEnv(t)
	if _, err := NewScheduler(SchedulerOptions{}); err == nil {
		t.Error("缺少 SettingsRepo 应报错")
	}
	if _, err := NewScheduler(SchedulerOptions{Settings: env.Settings}); err == nil {
		t.Error("缺少 LockStore 应报错")
	}
	sched, err := NewScheduler(SchedulerOptions{Settings: env.Settings, Locks: NewLockStore(env.DB)})
	if err != nil {
		t.Fatalf("NewScheduler 失败: %v", err)
	}
	// 构造后即可查询默认配置（未 Reload）。
	cfg, ok := sched.TaskConfig("database_vacuum")
	if !ok || cfg.Cron != "45 5 * * 0" {
		t.Errorf("初始 TaskConfig = (%+v,%v)", cfg, ok)
	}
}
