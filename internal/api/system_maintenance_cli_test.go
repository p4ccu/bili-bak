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

// TestMaintenanceRunCommandNumericParams 回归生产故障：
// LogView.vue 直接回传 metadata 里的 JSON 数字 favId，服务端曾把 float64 写成
// "1.24416686e+08" 传给 --fav，导致 run_cli_command 任务失败。
func TestMaintenanceRunCommandNumericParams(t *testing.T) {
	env := newSysTestEnv(t, nil)

	cases := []struct {
		name    string
		body    string
		want    []string
		notWant []string
	}{
		{
			name:    "favId 为 JSON 数字且 page1=true",
			body:    `{"command":"sync-target","type":"fav","favId":124416686,"page1":true}`,
			want:    []string{"--fav-videos", "--fav=124416686", "--fav-page=1"},
			notWant: []string{"e+08", "1.24416686"},
		},
		{
			name:    "favId 为大整数且 page1=false",
			body:    `{"command":"sync-target","type":"fav","favId":953972086,"page1":false}`,
			want:    []string{"--fav=953972086"},
			notWant: []string{"e+08", "--fav-page"},
		},
		{
			name: "favId 为科学计数法字面量（原样透传，CLI 宽松解析）",
			body: `{"command":"sync-target","type":"fav","favId":1.24416686e+08}`,
			want: []string{"--fav=1.24416686e+08"},
		},
		{
			name:    "page1 为数字 1（布尔容错）",
			body:    `{"command":"sync-target","type":"fav","favId":"124416686","page1":1}`,
			want:    []string{"--fav=124416686", "--fav-page=1"},
			notWant: []string{"e+08"},
		},
		{
			name:    "type 非 fav 走订阅分支（忽略 favId）",
			body:    `{"command":"sync-target","type":"sub","favId":124416686}`,
			want:    []string{"--subscriptions"},
			notWant: []string{"--fav=", "--fav-videos"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := env.request(http.MethodPost, "/api/system/maintenance/run-command", "application/json", tc.body)
			if rec.Code != http.StatusOK || rec.JSON(t)["success"] != true {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
			}
			var raw string
			if err := env.db.MainRead().QueryRow(
				`SELECT payload FROM go_jobs WHERE job_type = 'run_cli_command' ORDER BY id DESC LIMIT 1`).Scan(&raw); err != nil {
				t.Fatalf("未写入 run_cli_command 任务: %v", err)
			}
			for _, want := range tc.want {
				if !strings.Contains(raw, want) {
					t.Errorf("payload 缺少 %s: %s", want, raw)
				}
			}
			for _, bad := range tc.notWant {
				if strings.Contains(raw, bad) {
					t.Errorf("payload 不应包含 %s: %s", bad, raw)
				}
			}
		})
	}
}

// TestMaintenanceRunCommandInvalidJSON 保持既有错误外壳：非法 JSON → 500 {success:false,message}。
func TestMaintenanceRunCommandInvalidJSON(t *testing.T) {
	env := newSysTestEnv(t, nil)
	rec := env.request(http.MethodPost, "/api/system/maintenance/run-command", "application/json", `{bad`)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body)
	}
	if rec.JSON(t)["success"] != false || !strings.HasPrefix(rec.JSON(t)["message"].(string), "执行失败: ") {
		t.Fatalf("body = %s", rec.Body)
	}
}

// TestMaintenanceRunCommandExpandedTools 覆盖运维工具箱新增常用命令的参数透传与白名单。
func TestMaintenanceRunCommandExpandedTools(t *testing.T) {
	env := newSysTestEnv(t, nil)

	queuedCases := []struct {
		name string
		body string
		want []string
	}{
		{
			name: "sync-target 订阅指定 ID + 全量拉取",
			body: `{"command":"sync-target","type":"sub","subId":42,"pullAll":true}`,
			want: []string{"app:sync-media", "--subscriptions", "--subscription=42", "--pull-all"},
		},
		{
			name: "sync-all-subs 全量拉取",
			body: `{"command":"sync-all-subs","pullAll":true}`,
			want: []string{"app:sync-media", "--subscriptions", "--pull-all"},
		},
		{
			name: "scan-cover 指定 ID",
			body: `{"command":"scan-cover","target":"video","id":"12345"}`,
			want: []string{"app:scan-cover-image", "--target=video", "--id=12345"},
		},
		{
			name: "scan-video-file",
			body: `{"command":"scan-video-file"}`,
			want: []string{"app:scan-video-file"},
		},
		{
			name: "sync-mobile-videos",
			body: `{"command":"sync-mobile-videos"}`,
			want: []string{"app:sync-mobile-videos"},
		},
		{
			name: "optimize-images",
			body: `{"command":"optimize-images"}`,
			want: []string{"app:optimize-images"},
		},
		{
			name: "fix-freeze-status",
			body: `{"command":"fix-freeze-status"}`,
			want: []string{"app:fix-freeze-status"},
		},
		{
			name: "process-download-queue",
			body: `{"command":"process-download-queue"}`,
			want: []string{"app:process-download-queue"},
		},
		{
			name: "update-no-parts 指定 ID + force",
			body: `{"command":"update-no-parts","id":9988,"force":true}`,
			want: []string{"app:update-no-parts-valid-video", "--id=9988", "--force"},
		},
	}
	for _, tc := range queuedCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := env.request(http.MethodPost, "/api/system/maintenance/run-command", "application/json", tc.body)
			if rec.Code != http.StatusOK || rec.JSON(t)["success"] != true {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
			}
			var raw string
			if err := env.db.MainRead().QueryRow(
				`SELECT payload FROM go_jobs WHERE job_type = 'run_cli_command' ORDER BY id DESC LIMIT 1`).Scan(&raw); err != nil {
				t.Fatalf("未写入 run_cli_command 任务: %v", err)
			}
			for _, want := range tc.want {
				if !strings.Contains(raw, want) {
					t.Errorf("payload 缺少 %s: %s", want, raw)
				}
			}
		})
	}

	// 白名单校验：非法 ID 在入队前拒绝。
	rec := env.request(http.MethodPost, "/api/system/maintenance/run-command", "application/json",
		`{"command":"scan-cover","target":"video","id":"abc"}`)
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.JSON(t)["message"].(string), "非法的扫描目标 ID") {
		t.Errorf("scan-cover 非法 id = %d %s", rec.Code, rec.Body)
	}
	rec = env.request(http.MethodPost, "/api/system/maintenance/run-command", "application/json",
		`{"command":"sync-target","type":"sub","subId":"bad"}`)
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.JSON(t)["message"].(string), "非法的订阅 ID") {
		t.Errorf("sync-target 非法 subId = %d %s", rec.Code, rec.Body)
	}

	// 同步执行类命令：仅验证可执行（不修改业务数据/不返回未知命令）。
	rec = env.request(http.MethodPost, "/api/system/maintenance/run-command", "application/json",
		`{"command":"download-diagnose"}`)
	if rec.Code != http.StatusOK || rec.JSON(t)["success"] != true {
		t.Errorf("download-diagnose = %d %s", rec.Code, rec.Body)
	}
}
