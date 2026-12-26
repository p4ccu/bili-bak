package api

import (
	"net/http"
	"strings"
	"testing"
)

// TestMaintenanceRunCommandUsesCLIRegistry 验证 Web 维护工具箱已真实调用 internal/cli.Registry：
// 短命令同步执行（见既有 calc-stats 测试），长命令写入 go_jobs run_cli_command（携带 CLI 子命令与参数）。
func TestMaintenanceRunCommandUsesCLIRegistry(t *testing.T) {
	env := newSysTestEnv(t, nil)

	rec := env.request(http.MethodPost, "/api/system/maintenance/run-command", "application/json",
		`{"command":"sync-fav-list"}`)
	if rec.Code != http.StatusOK || rec.JSON(t)["success"] != true {
		t.Fatalf("sync-fav-list = %d %s", rec.Code, rec.Body)
	}
	var raw string
	if err := env.db.MainRead().QueryRow(
		`SELECT payload FROM go_jobs WHERE job_type = 'run_cli_command' ORDER BY id DESC LIMIT 1`).Scan(&raw); err != nil {
		t.Fatalf("未写入 run_cli_command 任务: %v", err)
	}
	if !strings.Contains(raw, `"app:sync-media"`) || !strings.Contains(raw, `"--fav-list"`) {
		t.Errorf("run_cli_command payload = %s", raw)
	}

	rec = env.request(http.MethodPost, "/api/system/maintenance/run-command", "application/json",
		`{"command":"sync-target","type":"fav","favId":"124416686","page1":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("sync-target = %d %s", rec.Code, rec.Body)
	}
	if err := env.db.MainRead().QueryRow(
		`SELECT payload FROM go_jobs WHERE job_type = 'run_cli_command' ORDER BY id DESC LIMIT 1`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--fav-videos", "--fav=124416686", "--fav-page=1"} {
		if !strings.Contains(raw, want) {
			t.Errorf("sync-target payload 缺少 %s: %s", want, raw)
		}
	}

	// 参数白名单校验：非法扫描目标在入队前被拒绝（HTTP 500 执行失败）
	rec = env.request(http.MethodPost, "/api/system/maintenance/run-command", "application/json",
		`{"command":"scan-cover","target":"bogus"}`)
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.JSON(t)["message"].(string), "非法的扫描目标") {
		t.Errorf("scan-cover bogus = %d %s", rec.Code, rec.Body)
	}

	// 未知命令仍返回 400 未知命令
	rec = env.request(http.MethodPost, "/api/system/maintenance/run-command", "application/json",
		`{"command":"no-such"}`)
	if rec.Code != http.StatusBadRequest || rec.JSON(t)["message"] != "未知命令" {
		t.Errorf("unknown = %d %s", rec.Code, rec.Body)
	}
}
