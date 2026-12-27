package api

import (
	"net/http"
	"runtime"
	"strings"
	"testing"
)

// TestSystemInfoGoRuntimeFields 校验 /api/system/info 已提供 Go 运行时信息（关于页面展示用），
// 同时保留旧版字段避免破坏既有调用方。
func TestSystemInfoGoRuntimeFields(t *testing.T) {
	env := newSysTestEnv(t, nil)
	rec := env.request(http.MethodGet, "/api/system/info", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("system/info = %d %s", rec.Code, rec.Body)
	}
	body := rec.JSON(t)
	if body["go_version"] != runtime.Version() {
		t.Errorf("go_version = %v, want %s", body["go_version"], runtime.Version())
	}
	if body["go_os"] != runtime.GOOS || body["go_arch"] != runtime.GOARCH {
		t.Errorf("go_os/go_arch = %v/%v, want %s/%s", body["go_os"], body["go_arch"], runtime.GOOS, runtime.GOARCH)
	}
	if cpu, _ := body["num_cpu"].(float64); cpu <= 0 {
		t.Errorf("num_cpu = %v, want > 0", body["num_cpu"])
	}
	if gm, _ := body["gomaxprocs"].(float64); gm <= 0 {
		t.Errorf("gomaxprocs = %v, want > 0", body["gomaxprocs"])
	}
	if s, _ := body["database_version"].(string); s == "" || !strings.Contains(s, ".") {
		t.Errorf("database_version = %v, want 非空版本号（SQLite 版本）", body["database_version"])
	}
	// 兼容字段仍在（旧前端 / 外部调用方）
	for _, legacy := range []string{"php_version", "php_sapi", "php_cli_version", "laravel_version"} {
		if _, ok := body[legacy]; !ok {
			t.Errorf("兼容字段 %s 缺失", legacy)
		}
	}
}
