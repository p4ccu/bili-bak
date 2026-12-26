package cli_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/p4ccu/bili-bak/internal/storage"
)

func TestAuthSecretCommandsAndLegacy(t *testing.T) {
	env := newCLIEnv(t)
	ctx := context.Background()

	// password-login：轮换 / 查看 / 手动设置
	out := env.mustRun("app:password-login", "--rotate")
	if !strings.Contains(out, "已轮换密码登录访问密码") {
		t.Errorf("password-login --rotate 输出 = %q", out)
	}
	if fi, err := os.Stat(env.cfg.PasswordLoginFile); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("密码文件权限 err=%v mode=%v", err, fi)
	}
	env.mustRun("app:password-login", "--set=my-password-123")
	if got, _ := os.ReadFile(env.cfg.PasswordLoginFile); strings.TrimSpace(string(got)) != "my-password-123" {
		t.Errorf("设置后密码文件内容 = %q", string(got))
	}
	if out := env.mustRun("app:password-login"); !strings.Contains(out, "my-password-123") {
		t.Errorf("password-login 查看输出 = %q", out)
	}

	// sso-local-password：轮换 / 查看
	env.mustRun("app:sso-local-password", "--rotate")
	if fi, err := os.Stat(env.cfg.LocalPasswordFile); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("本地登录密码文件权限 err=%v mode=%v", err, fi)
	}
	if out := env.mustRun("app:sso-local-password"); !strings.Contains(out, "?local=true") {
		t.Errorf("sso-local-password 输出 = %q", out)
	}

	// api-key：默认生成 / 轮换 / 设置
	out = env.mustRun("app:api-key")
	if !strings.Contains(out, env.cfg.APIKeyFile) {
		t.Errorf("api-key 输出未包含文件路径: %q", out)
	}
	if fi, err := os.Stat(env.cfg.APIKeyFile); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("API Key 文件权限 err=%v mode=%v", err, fi)
	}
	env.mustRun("app:api-key", "--rotate")
	env.mustRun("app:api-key", "--set=0123456789abcdef")
	if got, _ := os.ReadFile(env.cfg.APIKeyFile); strings.TrimSpace(string(got)) != "0123456789abcdef" {
		t.Errorf("API Key 设置后内容 = %q", string(got))
	}

	// stats:send：关闭开关时跳过
	settings := storage.NewSettingsRepo(env.db)
	if err := settings.UpsertPartial(ctx, map[string]any{"usage_analytics_enabled": "off"}); err != nil {
		t.Fatal(err)
	}
	if out := env.mustRun("stats:send"); !strings.Contains(out, "跳过") {
		t.Errorf("stats:send 关闭时输出 = %q", out)
	}

	// Legacy：scheduled-rate-limit:status 与 upgrade-redis-to-sqlite
	if out := env.mustRun("scheduled-rate-limit:status", "--list"); !strings.Contains(out, "go_locks") {
		t.Errorf("scheduled-rate-limit:status --list 输出 = %q", out)
	}
	if _, err := env.db.MainWrite().Exec(
		`INSERT INTO go_locks (key, owner, expires_at, acquired_at) VALUES ('schedule:test', 'o', 0, '2025-01-01 00:00:00')`); err != nil {
		t.Fatal(err)
	}
	env.mustRun("scheduled-rate-limit:status", "--reset=schedule:test")
	if got := env.count(`SELECT COUNT(*) FROM go_locks WHERE key = 'schedule:test'`); got != 0 {
		t.Errorf("reset 后 go_locks 行数 = %d, want 0", got)
	}
	if out := env.mustRun("app:upgrade-redis-to-sqlite"); !strings.Contains(out, "无需执行") {
		t.Errorf("upgrade-redis-to-sqlite 输出 = %q", out)
	}
}
