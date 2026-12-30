package api

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/service"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// newManualRunRouter 构造仅挂载系统工具路由（含真实 Scheduler）的测试路由器。
func newManualRunRouter(t *testing.T, env *sysTestEnv) (*chi.Mux, *queue.Scheduler, *service.SystemService) {
	t.Helper()
	sched, err := queue.NewScheduler(queue.SchedulerOptions{
		Settings:     storage.NewSettingsRepo(env.db),
		Locks:        queue.NewLockStore(env.db),
		Logger:       env.logger,
		PollInterval: -1,
	})
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}
	sys := service.NewSystemService(service.SystemServiceDeps{
		DB: env.db, Config: env.cfg, Logger: env.logger,
	})
	h := NewSystemToolsHandler(SystemToolsDeps{
		DB: env.db, Config: env.cfg, Logger: env.logger, SystemService: sys, Scheduler: sched,
	})
	r := chi.NewRouter()
	h.Register(r)
	return r, sched, sys
}

func TestScheduledTaskManualRunEndpoint(t *testing.T) {
	env := newSysTestEnv(t, nil)
	r, sched, sys := newManualRunRouter(t, env)
	ctx := context.Background()

	// 将 download_queue 置为定时关闭（模拟“定时关闭”状态）。
	if err := storage.NewSettingsRepo(env.db).UpsertPartial(ctx, map[string]any{
		string(storage.SettingScheduledTasks): map[string]any{
			"download_queue": map[string]any{"enabled": false},
		},
	}); err != nil {
		t.Fatalf("写入 scheduled_tasks 失败: %v", err)
	}
	if err := sched.Reload(ctx); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	started := make(chan struct{})
	release := make(chan struct{})
	var runs atomic.Int64
	sched.Handle("download_queue", func(ctx context.Context, _ queue.TaskDef) error {
		runs.Add(1)
		close(started)
		<-release
		return nil
	})

	post := func(key string) *httptestResponse {
		return doSysRequest(t, r, http.MethodPost, "/api/system/scheduled-tasks/"+key+"/run", "", "")
	}

	// 1) 合法 key（定时关闭）→ 200 且立即进入运行态。
	rec := post("download_queue")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST run = %d %s, want 200", rec.Code, string(rec.Body))
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("等待任务开始超时")
	}
	states := sched.Snapshot()
	var runningState *queue.TaskState
	for i := range states {
		if states[i].Key == "download_queue" {
			runningState = &states[i]
		}
	}
	if runningState == nil || !runningState.Running || runningState.LastStatus != queue.TaskStatusRunning {
		t.Fatalf("运行态未同步写入: %+v", runningState)
	}

	// 2) 运行中重复触发 → 409 防重入，不重复拉起。
	rec = post("download_queue")
	if rec.Code != http.StatusConflict {
		t.Fatalf("重复触发 = %d %s, want 409", rec.Code, string(rec.Body))
	}
	body := rec.JSON(t)
	if body["success"] != false || body["running"] != true {
		t.Errorf("重复触发响应 = %v", body)
	}
	if runs.Load() != 1 {
		t.Errorf("重复触发执行次数 = %d, want 1", runs.Load())
	}

	// 3) 定时启用开关保持不变。
	res, err := sys.GetScheduledTasks(ctx)
	if err != nil {
		t.Fatalf("GetScheduledTasks: %v", err)
	}
	for _, task := range res.Tasks {
		if task.Key == "download_queue" && task.Current.Enabled {
			t.Error("手动触发不应把 enabled 改回 true")
		}
	}

	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		done := false
		for _, st := range sched.Snapshot() {
			if st.Key == "download_queue" && !st.Running && st.LastStatus == queue.TaskStatusSuccess {
				done = true
			}
		}
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// 4) 非法 key → 404。
	rec = post("not_a_real_task")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("非法 key = %d %s, want 404", rec.Code, string(rec.Body))
	}
	if rec.JSON(t)["success"] != false {
		t.Error("非法 key 应返回 success=false")
	}

	// 5) 通过真实 Router 路径（含 /api 前缀）验证路由已注册：未注入 scheduler 时返回 503。
	rec = env.request(http.MethodPost, "/api/system/scheduled-tasks/download_queue/run", "", "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("未注入 scheduler = %d %s, want 503", rec.Code, string(rec.Body))
	}
}
