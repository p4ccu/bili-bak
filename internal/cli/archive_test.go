package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArchiveLegacyCommentsStatusGateAndLifecycle(t *testing.T) {
	// 样本主库旧表为空、评论库非空：归档硬闸门必须拒绝
	env := newCLIEnv(t)
	out := env.mustRun("app:archive-legacy-comments", "--status")
	if !strings.Contains(out, "旧评论表归档状态") {
		t.Errorf("archive --status 输出 = %q", out)
	}
	if _, err := env.run("app:archive-legacy-comments", "--execute"); err == nil || !strings.Contains(err.Error(), "归档闸门拒绝") {
		t.Errorf("行数不一致时 execute 应被闸门拒绝，得到 %v", err)
	}

	// 两侧行数一致：执行归档 → 归档 + drop → 恢复
	env2 := newCLIEnv(t)
	seedMatchedLegacyBothSides(t, env2)
	out = env2.mustRun("app:archive-legacy-comments", "--execute")
	if !strings.Contains(out, "旧评论三表已归档到") {
		t.Fatalf("archive execute 输出 = %q", out)
	}
	matches, err := filepath.Glob(filepath.Join(env2.dir, "comments-legacy-archive-*.sqlite"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("默认归档文件未生成: matches=%v err=%v", matches, err)
	}
	if !strings.Contains(out, "未指定 --drop") {
		t.Errorf("未指定 --drop 应提示旧表保持不动: %q", out)
	}

	secondArchive := filepath.Join(env2.dir, "manual-archive.sqlite")
	out = env2.mustRun("app:archive-legacy-comments", "--execute", "--drop", "--archive="+secondArchive)
	if !strings.Contains(out, "已删除主库旧表") {
		t.Errorf("archive --execute --drop 输出 = %q", out)
	}
	if _, err := os.Stat(secondArchive); err != nil {
		t.Fatalf("手动归档文件未生成: %v", err)
	}
	ctx := context.Background()
	var tables int64
	if err := env2.db.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('comments','comment_users','emotes')`).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables != 0 {
		t.Errorf("--drop 后主库旧表剩余 %d 张, want 0", tables)
	}

	// 恢复
	out = env2.mustRun("app:archive-legacy-comments", "--restore", "--from="+secondArchive)
	if !strings.Contains(out, "恢复主库旧表") {
		t.Errorf("archive restore 输出 = %q", out)
	}
	var restored int64
	if err := env2.db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM comments`).Scan(&restored); err != nil {
		t.Fatalf("恢复后查询主库 comments 失败: %v", err)
	}
	if restored != 1 {
		t.Errorf("恢复后主库 comments 行数 = %d, want 1", restored)
	}
}
