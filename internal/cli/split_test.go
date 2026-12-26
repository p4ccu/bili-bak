package cli_test

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"
)

func seedMainLegacyRow(t *testing.T, env *cliEnv) int64 {
	t.Helper()
	var videoID int64
	if err := env.db.MainRead().QueryRow(`SELECT id FROM videos LIMIT 1`).Scan(&videoID); err != nil {
		t.Fatalf("读取样本视频 id 失败: %v", err)
	}
	main := env.db.MainWrite()
	if _, err := main.Exec(`INSERT INTO comments (video_id, rpid, oid, mid, uname, avatar, content, ctime, created_at, updated_at)
		VALUES (?, 900001, 1, 900001, 'u', '', 'hello', '2025-01-01 00:00:00', '2025-01-01 00:00:00', '2025-01-01 00:00:00')`, videoID); err != nil {
		t.Fatalf("插入主库旧 comments 失败: %v", err)
	}
	if _, err := main.Exec(`INSERT INTO comment_users (mid, uname, avatar, updated_at) VALUES (900001, 'u', '', '2025-01-01 00:00:00')`); err != nil {
		t.Fatalf("插入主库旧 comment_users 失败: %v", err)
	}
	if _, err := main.Exec(`INSERT INTO emotes (url_hash, filename, text, created_at, updated_at)
		VALUES ('hash900001', 'f.webp', '[x]', '2025-01-01 00:00:00', '2025-01-01 00:00:00')`); err != nil {
		t.Fatalf("插入主库旧 emotes 失败: %v", err)
	}
	return videoID
}

func seedMatchedLegacyBothSides(t *testing.T, env *cliEnv) {
	t.Helper()
	ctx := context.Background()
	videoID := seedMainLegacyRow(t, env)
	cw, err := env.db.CommentWriteDB()
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{`DELETE FROM comments`, `DELETE FROM comment_users`, `DELETE FROM emotes`} {
		if _, err := cw.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("清空评论库失败 %s: %v", stmt, err)
		}
	}
	if _, err := cw.ExecContext(ctx, `INSERT INTO comments (video_id, rpid, oid, mid, uname, avatar, content, ctime, created_at, updated_at)
		VALUES (?, 900001, 1, 900001, 'u', '', 'hello', '2025-01-01 00:00:00', '2025-01-01 00:00:00', '2025-01-01 00:00:00')`, videoID); err != nil {
		t.Fatal(err)
	}
	if _, err := cw.ExecContext(ctx, `INSERT INTO comment_users (mid, uname, avatar, updated_at) VALUES (900001, 'u', '', '2025-01-01 00:00:00')`); err != nil {
		t.Fatal(err)
	}
	if _, err := cw.ExecContext(ctx, `INSERT INTO emotes (url_hash, filename, text, created_at, updated_at)
		VALUES ('hash900001', 'f.webp', '[x]', '2025-01-01 00:00:00', '2025-01-01 00:00:00')`); err != nil {
		t.Fatal(err)
	}
}

func TestSplitCommentsDBStatusAndRollback(t *testing.T) {
	// --status 只读
	env := newCLIEnv(t)
	out := env.mustRun("app:split-comments-db", "--status")
	if !strings.Contains(out, "评论分库状态") || !strings.Contains(out, "11808") {
		t.Errorf("split --status 输出 = %q", out)
	}

	// --rollback 正常：仅删标记，不删 comments.sqlite
	env2 := newCLIEnv(t)
	out = env2.mustRun("app:split-comments-db", "--rollback")
	if !strings.Contains(out, "已回滚评论分库路由") {
		t.Errorf("rollback 输出 = %q", out)
	}
	if _, err := os.Stat(env2.mark); !os.IsNotExist(err) {
		t.Errorf("rollback 后标记仍存在: %v", err)
	}
	if _, err := os.Stat(env2.commPath); err != nil {
		t.Errorf("rollback 不应删除 comments.sqlite: %v", err)
	}

	// --rollback 防呆：主库旧表缺失默认拒绝，--force 强制
	env3 := newCLIEnv(t)
	for _, table := range []string{"comments", "comment_users", "emotes"} {
		if _, err := env3.db.MainWrite().Exec(`DROP TABLE ` + table); err != nil {
			t.Fatalf("DROP %s 失败: %v", table, err)
		}
	}
	if _, err := env3.run("app:split-comments-db", "--rollback"); err == nil || !strings.Contains(err.Error(), "拒绝回滚") {
		t.Errorf("旧表缺失时 rollback 应拒绝，得到 %v", err)
	}
	env3.mustRun("app:split-comments-db", "--rollback", "--force")
}

func TestSplitCommentsDBExecute(t *testing.T) {
	env := newCLIEnv(t)
	ctx := context.Background()
	// 清理前序状态：删除标记与目标库，仅保留主库旧表数据。
	for _, p := range []string{env.mark, env.commPath, env.commPath + "-wal", env.commPath + "-shm"} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			t.Fatalf("清理 %s 失败: %v", p, err)
		}
	}
	if _, err := env.db.RefreshSplitState(); err != nil {
		t.Fatal(err)
	}
	seedMainLegacyRow(t, env)

	out := env.mustRun("app:split-comments-db", "--execute", "--chunk=100")
	if !strings.Contains(out, "评论分库拆分完成并写入标记") {
		t.Errorf("execute 输出 = %q", out)
	}
	if fi, err := os.Stat(env.mark); err != nil || fi.Size() == 0 {
		t.Fatalf("execute 后标记文件缺失/为空: err=%v", err)
	}
	if _, err := env.db.RefreshSplitState(); err != nil {
		t.Fatal(err)
	}
	commentRead, err := env.db.CommentReadDB()
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"comments", "comment_users", "emotes"} {
		var n int64
		if err := commentRead.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&n); err != nil {
			t.Fatalf("目标库 %s 查询失败: %v", table, err)
		}
		if n != 1 {
			t.Errorf("目标库 %s 行数 = %d, want 1", table, n)
		}
	}
	var ddl sql.NullString
	if err := commentRead.QueryRowContext(ctx,
		`SELECT sql FROM sqlite_master WHERE type='table' AND name='comments'`).Scan(&ddl); err != nil {
		t.Fatal(err)
	}
	upper := strings.ToUpper(ddl.String)
	if strings.Contains(upper, "FOREIGN KEY") || strings.Contains(upper, "REFERENCES") {
		t.Errorf("拆分副本 comments DDL 未剥离外键: %s", ddl.String)
	}
}
