package cli_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/p4ccu/bili-bak/internal/jobs"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/service"
)

func TestMaintenanceRunCommandUsesCLIRegistry(t *testing.T) {
	env := newCLIEnv(t)
	ctx := context.Background()
	svc := service.NewSystemService(service.SystemServiceDeps{
		DB: env.db, Config: env.cfg, Logger: env.log, CLIRegistry: env.reg, StoragePublic: env.public,
	})

	// 白名单：未知命令
	if err := svc.RunMaintenanceCommand(ctx, map[string]any{"command": "nope"}); !errors.Is(err, service.ErrUnknownCommand) {
		t.Errorf("未知命令 err = %v, want ErrUnknownCommand", err)
	}
	// clear-queue 参数白名单
	if err := svc.RunMaintenanceCommand(ctx, map[string]any{"command": "clear-queue", "queue": "bad name"}); err == nil || !strings.Contains(err.Error(), "安全警告") {
		t.Errorf("非法 queue err = %v, want 安全警告", err)
	}
	// scan-cover 目标校验
	if err := svc.RunMaintenanceCommand(ctx, map[string]any{"command": "scan-cover", "target": "bogus"}); err == nil || !strings.Contains(err.Error(), "非法的扫描目标") {
		t.Errorf("非法 target err = %v", err)
	}

	// 长耗时命令：写入 go_jobs run_cli_command（真实 CLI 子命令 + 参数）
	env.clearJobs()
	if err := svc.RunMaintenanceCommand(ctx, map[string]any{"command": "sync-fav-list"}); err != nil {
		t.Fatalf("sync-fav-list 失败: %v", err)
	}
	p := env.lastJobPayload("run_cli_command")
	if p["command"] != "app:sync-media" {
		t.Errorf("run_cli_command payload.command = %v", p["command"])
	}
	args, _ := p["args"].([]any)
	if len(args) != 1 || args[0] != "--fav-list" {
		t.Errorf("run_cli_command payload.args = %v, want [--fav-list]", p["args"])
	}

	env.clearJobs()
	if err := svc.RunMaintenanceCommand(ctx, map[string]any{
		"command": "sync-target", "type": "fav", "favId": "124416686", "page1": true,
	}); err != nil {
		t.Fatalf("sync-target 失败: %v", err)
	}
	p = env.lastJobPayload("run_cli_command")
	args, _ = p["args"].([]any)
	wantArgs := []string{"--fav-videos", "--fav=124416686", "--fav-page=1"}
	if len(args) != len(wantArgs) {
		t.Errorf("sync-target args = %v, want %v", args, wantArgs)
	} else {
		for i := range wantArgs {
			if args[i] != wantArgs[i] {
				t.Errorf("sync-target args[%d] = %v, want %s", i, args[i], wantArgs[i])
			}
		}
	}

	// 短维护命令：同步真实调用 CLI（calculate-system-stats 写 go_cache）
	if err := svc.RunMaintenanceCommand(ctx, map[string]any{"command": "calc-stats"}); err != nil {
		t.Fatalf("calc-stats 失败: %v", err)
	}
	if got := env.text(`SELECT value FROM go_cache WHERE key = 'stat_favorite_lists'`); got != "43" {
		t.Errorf("calc-stats 后 stat_favorite_lists = %q, want 43", got)
	}

	// clear-queue all → queue_flush 任务
	env.clearJobs()
	if err := svc.RunMaintenanceCommand(ctx, map[string]any{"command": "clear-queue", "queue": "all"}); err != nil {
		t.Fatalf("clear-queue all 失败: %v", err)
	}
	if got := env.count(`SELECT COUNT(*) FROM go_jobs WHERE job_type = 'queue_flush'`); got != 1 {
		t.Errorf("queue_flush 任务数 = %d, want 1", got)
	}
}

func TestRunCLICommandAsyncJobHandler(t *testing.T) {
	env := newCLIEnv(t)
	pool, err := queue.NewPool(env.db, queue.NewRegistry(), queue.PoolOptions{Logger: env.log})
	if err != nil {
		t.Fatal(err)
	}
	deps := jobs.NewDeps(env.db, env.cfg, env.log)
	deps.CommandRunner = func(ctx context.Context, command string, args []string, out io.Writer) error {
		return env.reg.Run(ctx, command, args, out)
	}
	if err := jobs.RegisterAll(pool, deps); err != nil {
		t.Fatal(err)
	}
	handler, ok := pool.Registry().Handler(queue.JobRunCLICommand)
	if !ok {
		t.Fatal("run_cli_command 处理器未注册")
	}
	payload, _ := json.Marshal(map[string]any{
		"command": "app:calculate-system-stats", "args": []string{},
	})
	if err := handler(context.Background(), &queue.Job{
		Type: queue.JobRunCLICommand, Payload: payload,
	}); err != nil {
		t.Fatalf("执行 run_cli_command 失败: %v", err)
	}
	if got := env.text(`SELECT value FROM go_cache WHERE key = 'stat_favorite_lists'`); got != "43" {
		t.Errorf("异步 CLI 命令后 stat_favorite_lists = %q, want 43", got)
	}
	found := false
	for _, e := range env.log.Snapshot() {
		if strings.Contains(e.Message, "[CLI app:calculate-system-stats]") &&
			strings.Contains(e.Message, "系统统计缓存已刷新") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("logger 环形缓冲未实时记录 CLI 输出（SSE 无法观察）")
	}
}

// TestRunMaintenanceSyncTargetNumericFavID 回归生产故障：
// LogView.vue 的收藏夹下拉把 metadata 里的 id（JSON 数字）原样回传，
// 服务端曾把 float64(124416686) 格式化成 "1.24416686e+08" 传给 --fav，导致任务失败。
func TestRunMaintenanceSyncTargetNumericFavID(t *testing.T) {
	env := newCLIEnv(t)
	ctx := context.Background()
	svc := service.NewSystemService(service.SystemServiceDeps{
		DB: env.db, Config: env.cfg, Logger: env.log, CLIRegistry: env.reg, StoragePublic: env.public,
	})

	cases := []struct {
		name     string
		favID    any
		page1    any
		wantFav  string
		wantPage bool
	}{
		{"float64", float64(124416686), true, "--fav=124416686", true},
		{"json-number", json.Number("953972086"), json.Number("1"), "--fav=953972086", true},
		{"json-number-scientific", json.Number("1.24416686e+08"), false, "--fav=1.24416686e+08", false},
		{"string", "124416686", float64(0), "--fav=124416686", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env.clearJobs()
			if err := svc.RunMaintenanceCommand(ctx, map[string]any{
				"command": "sync-target", "type": "fav", "favId": tc.favID, "page1": tc.page1,
			}); err != nil {
				t.Fatalf("RunMaintenanceCommand 失败: %v", err)
			}
			p := env.lastJobPayload("run_cli_command")
			args, _ := p["args"].([]any)
			got := make([]string, 0, len(args))
			for _, a := range args {
				if s, ok := a.(string); ok {
					got = append(got, s)
				}
			}
			joined := strings.Join(got, " ")
			if !strings.Contains(joined, tc.wantFav) {
				t.Errorf("args = %v, 缺少 %s", got, tc.wantFav)
			}
			if strings.Contains(joined, "e+08") && !strings.Contains(tc.wantFav, "e+08") {
				t.Errorf("args 出现科学计数法: %v", got)
			}
			hasPage := strings.Contains(joined, "--fav-page=1")
			if hasPage != tc.wantPage {
				t.Errorf("args = %v, --fav-page=1 存在=%v, want %v", got, hasPage, tc.wantPage)
			}
		})
	}
}

// TestSyncMediaAcceptsScientificNotationFav 验证 CLI 也能直接吃科学计数法整数（兼容历史/手工调用）。
func TestSyncMediaAcceptsScientificNotationFav(t *testing.T) {
	env := newCLIEnv(t)
	out := env.mustRun("app:sync-media", "--fav-videos", "--fav=1.24416686e+08", "--fav-page=1")
	if !strings.Contains(out, "已派发收藏视频同步任务 1 个") {
		t.Fatalf("输出异常: %s", out)
	}
	payload := env.text(`SELECT payload FROM go_jobs WHERE job_type = 'update_fav_videos' ORDER BY id DESC LIMIT 1`)
	if !strings.Contains(payload, `"fav":124416686`) || !strings.Contains(payload, `"page":1`) {
		t.Fatalf("update_fav_videos payload = %s", payload)
	}
}

// TestRunCLICommandJobAcceptsScientificFav 端到端：run_cli_command 任务携带历史坏参数也能跑通。
func TestRunCLICommandJobAcceptsScientificFav(t *testing.T) {
	env := newCLIEnv(t)
	pool, err := queue.NewPool(env.db, queue.NewRegistry(), queue.PoolOptions{Logger: env.log})
	if err != nil {
		t.Fatal(err)
	}
	deps := jobs.NewDeps(env.db, env.cfg, env.log)
	deps.CommandRunner = func(ctx context.Context, command string, args []string, out io.Writer) error {
		return env.reg.Run(ctx, command, args, out)
	}
	if err := jobs.RegisterAll(pool, deps); err != nil {
		t.Fatal(err)
	}
	handler, ok := pool.Registry().Handler(queue.JobRunCLICommand)
	if !ok {
		t.Fatal("run_cli_command 处理器未注册")
	}
	payload, _ := json.Marshal(map[string]any{
		"command": "app:sync-media",
		"args":    []string{"--fav-videos", "--fav=1.24416686e+08", "--fav-page=1"},
	})
	if err := handler(context.Background(), &queue.Job{
		Type: queue.JobRunCLICommand, Payload: payload,
	}); err != nil {
		t.Fatalf("run_cli_command 执行失败: %v", err)
	}
	got := env.text(`SELECT payload FROM go_jobs WHERE job_type = 'update_fav_videos' ORDER BY id DESC LIMIT 1`)
	if !strings.Contains(got, `"fav":124416686`) {
		t.Fatalf("update_fav_videos payload = %s", got)
	}
}
