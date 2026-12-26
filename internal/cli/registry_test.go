package cli_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/p4ccu/bili-bak/internal/cli"
)

var expectedCommands = []string{
	"app:sync-media",
	"app:process-download-queue",
	"app:download-all-comments",
	"app:danmaku-download",
	"app:download-tags",
	"app:update-video-stats",
	"app:transcode-all",
	"app:make-human-readable-names",
	"app:scan-cover-image",
	"app:scan-video-file",
	"app:sync-mobile-videos",
	"app:optimize-images",
	"app:fix-freeze-status",
	"app:update-no-parts-valid-video",
	"app:download-diagnose",
	"app:calculate-system-stats",
	"app:database-maintenance",
	"app:split-comments-db",
	"app:archive-legacy-comments",
	"app:comments-backfill-users",
	"app:comments-reclaim-space",
	"app:cleanup-orphan-data",
	"app:danmaku-migrate-to-files",
	"app:password-login",
	"app:sso-local-password",
	"app:api-key",
	"stats:send",
	"scheduled-rate-limit:status",
	"app:upgrade-redis-to-sqlite",
}

func TestRegistryRegistersAll29Commands(t *testing.T) {
	reg := cli.NewRegistry(cli.Deps{})
	names := reg.Names()
	if len(names) != 29 {
		t.Fatalf("注册子命令数 = %d, want 29: %v", len(names), names)
	}
	set := make(map[string]bool, len(names))
	for _, n := range names {
		set[n] = true
	}
	for _, want := range expectedCommands {
		if !set[want] {
			t.Errorf("缺少子命令 %s", want)
		}
		if !reg.Has(want) {
			t.Errorf("Has(%s) = false", want)
		}
	}
	// 短别名可用
	if !reg.Has("sync-media") || !reg.Has("transcode-all") {
		t.Error("短别名（sync-media / transcode-all）未注册")
	}

	var help bytes.Buffer
	if err := reg.Execute(context.Background(), []string{"--help"}, &help); err != nil {
		t.Fatalf("--help 失败: %v", err)
	}
	for _, want := range expectedCommands {
		if !strings.Contains(help.String(), want) {
			t.Errorf("--help 输出缺少 %s", want)
		}
	}
	if !strings.Contains(help.String(), "共 29 条") {
		t.Errorf("--help 未包含 29 条统计: %s", help.String())
	}
	var list bytes.Buffer
	if err := reg.Execute(context.Background(), []string{"list"}, &list); err != nil {
		t.Fatalf("list 失败: %v", err)
	}
	if strings.Count(strings.TrimSpace(list.String()), "\n")+1 != 29 {
		t.Errorf("list 输出行数 = %d, want 29", strings.Count(strings.TrimSpace(list.String()), "\n")+1)
	}
}

func TestUnknownCommandAndAllHelpParse(t *testing.T) {
	env := newCLIEnv(t)
	if _, err := env.run("no-such-command"); err == nil {
		t.Fatal("未知子命令应返回错误")
	}
	if _, err := env.run("--help"); err != nil {
		t.Fatalf("help 失败: %v", err)
	}
	for _, name := range expectedCommands {
		var buf bytes.Buffer
		if err := env.reg.Run(context.Background(), name, []string{"--help"}, &buf); err != nil {
			t.Errorf("%s --help 返回错误: %v", name, err)
		}
		if !strings.Contains(buf.String(), "Usage of") {
			t.Errorf("%s --help 未打印用法: %q", name, buf.String())
		}
	}
}

func TestArgumentValidation(t *testing.T) {
	env := newCLIEnv(t)
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"sync-media 无动作", []string{"app:sync-media"}, "至少需要一个动作参数"},
		{"scan-cover 缺 target", []string{"app:scan-cover-image"}, "必须指定 --target"},
		{"scan-cover 非法 target", []string{"app:scan-cover-image", "--target=bogus"}, "非法的 --target"},
		{"database-maintenance 无动作", []string{"app:database-maintenance"}, "至少需要"},
		{"transcode-all 非法 hwaccel", []string{"app:transcode-all", "--hwaccel=bad"}, "非法的 --hwaccel"},
		{"split-comments-db 无动作", []string{"app:split-comments-db"}, "必须指定"},
		{"split-comments-db 多动作", []string{"app:split-comments-db", "--status", "--rollback"}, "只能选择一个"},
		{"archive-legacy-comments 无动作", []string{"app:archive-legacy-comments"}, "必须指定"},
		{"archive --drop 无 execute", []string{"app:archive-legacy-comments", "--drop"}, "--drop 必须与 --execute"},
		{"password-login 短密码", []string{"app:password-login", "--set=short"}, "至少 8 位"},
		{"api-key 短密钥", []string{"app:api-key", "--set=too-short"}, "至少 16 位"},
		{"api-key 同时 set/rotate", []string{"app:api-key", "--set=0123456789abcdef", "--rotate"}, "不能同时使用"},
		{"process-download-queue 多余位置参数", []string{"app:process-download-queue", "extra"}, "位置参数"},
		{"danmaku-download 非法 video_id", []string{"app:danmaku-download", "abc"}, "正整数"},
	}
	for _, tc := range cases {
		out, err := env.run(tc.args...)
		if err == nil {
			t.Errorf("%s: 期望错误，却成功（out=%s）", tc.name, out)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want contains %q", tc.name, err, tc.want)
		}
	}
}
