package storage

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestMainAndCommentPragmasOnEveryConnection(t *testing.T) {
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	ctx := context.Background()

	assertPragmas(t, "main-write", m.MainWrite(), 1, -8000)
	assertPragmas(t, "main-read", m.MainRead(), 1, -8000)

	// 持满读池连接（MaxOpenConns=6），验证每个新建连接都带 PRAGMA。
	const conns = readPoolMaxOpenConns
	got := make(chan pragmaValues, conns)
	pinned := make([]*sql.Conn, conns)
	var wg sync.WaitGroup
	for i := 0; i < conns; i++ {
		conn, err := m.MainRead().Conn(ctx)
		if err != nil {
			t.Fatalf("获取主库读连接失败: %v", err)
		}
		pinned[i] = conn
		wg.Add(1)
		go func(c *sql.Conn) {
			defer wg.Done()
			got <- readPragmas(t, c)
		}(conn)
	}
	wg.Wait()
	close(got)
	for p := range got {
		if p.foreignKeys != 1 || strings.ToLower(p.journalMode) != "wal" || p.busyTimeout != 5000 || p.synchronous != 1 {
			t.Errorf("主库读池某连接 PRAGMA 不一致: %+v", p)
		}
	}
	for _, c := range pinned {
		_ = c.Close()
	}

	cw, err := m.CommentWriteDB()
	if err != nil {
		t.Fatalf("CommentWriteDB 失败: %v", err)
	}
	cr, err := m.CommentReadDB()
	if err != nil {
		t.Fatalf("CommentReadDB 失败: %v", err)
	}
	assertPragmas(t, "comment-write", cw, 0, -4000)
	assertPragmas(t, "comment-read", cr, 0, -4000)

	commentConns := make([]*sql.Conn, conns)
	for i := 0; i < conns; i++ {
		conn, err := cr.Conn(ctx)
		if err != nil {
			t.Fatalf("获取评论库读连接失败: %v", err)
		}
		commentConns[i] = conn
		wg.Add(1)
		go func(c *sql.Conn) {
			defer wg.Done()
			p := readPragmas(t, c)
			if p.foreignKeys != 0 {
				t.Errorf("评论库连接 foreign_keys = %d, want 0", p.foreignKeys)
			}
			if strings.ToLower(p.journalMode) != "wal" || p.busyTimeout != 5000 || p.synchronous != 1 {
				t.Errorf("评论库连接 PRAGMA 不一致: %+v", p)
			}
		}(conn)
	}
	wg.Wait()
	for _, c := range commentConns {
		_ = c.Close()
	}
}

func TestDBManagerSplitRoutingByMarkerExistence(t *testing.T) {
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	ctx := context.Background()

	if !m.SplitActive() {
		t.Fatal("标记文件存在时 SplitActive() 必须为 true")
	}
	mainPath, commentsPath, _ := m.Paths()
	if mainPath != env.mainPath || commentsPath != env.commentsPath {
		t.Fatalf("Paths() = %s, %s；want %s, %s", mainPath, commentsPath, env.mainPath, env.commentsPath)
	}

	cw, err := m.CommentWriteDB()
	if err != nil {
		t.Fatal(err)
	}
	cr, err := m.CommentReadDB()
	if err != nil {
		t.Fatal(err)
	}
	if cw == m.MainWrite() || cr == m.MainRead() {
		t.Fatal("拆分激活时 Comment*DB 不应返回主库连接池")
	}
	if got := dbMainFile(t, cw); filepath.Clean(got) != filepath.Clean(env.commentsPath) {
		t.Errorf("CommentWriteDB 文件 = %s, want %s", got, env.commentsPath)
	}
	if got := dbMainFile(t, cr); filepath.Clean(got) != filepath.Clean(env.commentsPath) {
		t.Errorf("CommentReadDB 文件 = %s, want %s", got, env.commentsPath)
	}
	if got := dbMainFile(t, m.MainWrite()); filepath.Clean(got) != filepath.Clean(env.mainPath) {
		t.Errorf("MainWrite 文件 = %s, want %s", got, env.mainPath)
	}

	var count int
	if err := cw.QueryRowContext(ctx, `SELECT COUNT(*) FROM comments`).Scan(&count); err != nil {
		t.Fatalf("查询评论库 comments 失败: %v", err)
	}
	if count != 11808 {
		t.Errorf("评论库 comments 行数 = %d, want 11808", count)
	}
	if err := m.MainWrite().QueryRowContext(ctx, `SELECT COUNT(*) FROM comments`).Scan(&count); err != nil {
		t.Fatalf("查询主库旧表 comments 失败: %v", err)
	}
	if count != 0 {
		t.Errorf("主库旧 comments 表行数 = %d, want 0（样本）", count)
	}

	// 删除标记 → 仅存在性判定失效 → 回落主库同名表；不删除评论库文件。
	if err := os.Remove(env.markerPath); err != nil {
		t.Fatal(err)
	}
	active, err := m.RefreshSplitState()
	if err != nil || active {
		t.Fatalf("删除标记后 RefreshSplitState() = %v, %v; want false, nil", active, err)
	}
	mw, err := m.CommentWriteDB()
	if err != nil {
		t.Fatal(err)
	}
	mr, err := m.CommentReadDB()
	if err != nil {
		t.Fatal(err)
	}
	if mw != m.MainWrite() || mr != m.MainRead() {
		t.Error("标记缺失时 CommentWriteDB/CommentReadDB 必须回落主库读写池")
	}
	if err := mw.QueryRowContext(ctx, `SELECT COUNT(*) FROM comments`).Scan(&count); err != nil {
		t.Fatalf("查询主库 comments 失败: %v", err)
	}
	if count != 0 {
		t.Errorf("回落后主库 comments 行数 = %d, want 0", count)
	}
	if _, err := os.Stat(env.commentsPath); err != nil {
		t.Errorf("回滚不得删除 comments.sqlite: %v", err)
	}

	// 重建标记（写入非法 JSON 内容）→ 只按存在性激活，不解析内容。
	if err := os.WriteFile(env.markerPath, []byte("not-a-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	active, err = m.RefreshSplitState()
	if err != nil || !active {
		t.Fatalf("重建标记（非法 JSON）后 RefreshSplitState() = %v, %v; want true, nil", active, err)
	}
	cw2, err := m.CommentWriteDB()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Clean(dbMainFile(t, cw2)) != filepath.Clean(env.commentsPath) {
		t.Error("重建标记后评论读写应重新指向 comments.sqlite")
	}
}

func TestDBManagerWithoutMarkerUsesMainDB(t *testing.T) {
	env := prepareSample(t, false)
	m := openTestManager(t, env)

	if m.SplitActive() {
		t.Fatal("无标记文件时 SplitActive() 必须为 false")
	}
	cw, err := m.CommentWriteDB()
	if err != nil {
		t.Fatal(err)
	}
	cr, err := m.CommentReadDB()
	if err != nil {
		t.Fatal(err)
	}
	if cw != m.MainWrite() || cr != m.MainRead() {
		t.Error("未拆分时 Comment*DB 必须返回主库读写池")
	}
}

func TestDBManagerDoesNotCreateMissingDatabases(t *testing.T) {
	dir := t.TempDir()
	missingMain := filepath.Join(dir, "missing.sqlite")
	if _, err := NewDBManager(DBConfig{MainPath: missingMain}); err == nil {
		t.Fatal("主库缺失时应返回错误")
	}
	if _, err := os.Stat(missingMain); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("不得隐式创建空主库文件: %v", err)
	}

	env := prepareSample(t, true)
	if err := os.Remove(env.commentsPath); err != nil {
		t.Fatal(err)
	}
	m := openTestManager(t, env) // 懒加载，构造阶段不打开评论库
	if _, err := m.CommentReadDB(); err == nil {
		t.Fatal("标记存在但评论库缺失时应返回错误")
	}
	if _, err := os.Stat(env.commentsPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("不得隐式创建空评论库文件: %v", err)
	}
}

func schemaSnapshotWithoutGoTables(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.Query(`SELECT type || ':' || name || ':' || COALESCE(sql,'') FROM sqlite_master
		WHERE name NOT LIKE '%go\_%' ESCAPE '\' ORDER BY type, name`)
	if err != nil {
		t.Fatalf("读取 sqlite_master 失败: %v", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestEnsureOperationalTablesIsIdempotentAndTouchesNoLegacyTables(t *testing.T) {
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	ctx := context.Background()

	before := schemaSnapshotWithoutGoTables(t, m.MainWrite())
	if err := m.EnsureOperationalTables(ctx); err != nil {
		t.Fatalf("EnsureOperationalTables 失败: %v", err)
	}
	if err := m.EnsureOperationalTables(ctx); err != nil {
		t.Fatalf("EnsureOperationalTables 第二次（幂等）失败: %v", err)
	}
	after := schemaSnapshotWithoutGoTables(t, m.MainWrite())
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("既有业务表 schema 被改动（红线 7）:\nbefore=%v\nafter=%v", before, after)
	}

	for _, name := range []string{"go_jobs", "go_cache", "go_locks"} {
		var got string
		err := m.MainWrite().QueryRowContext(ctx,
			`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&got)
		if err != nil || got != name {
			t.Errorf("运维表 %s 未创建: %v", name, err)
		}
	}
	for _, name := range []string{"idx_go_jobs_pick", "idx_go_jobs_unique_active", "idx_go_cache_expires_at", "idx_go_locks_expires_at"} {
		var got string
		err := m.MainWrite().QueryRowContext(ctx,
			`SELECT name FROM sqlite_master WHERE type='index' AND name=?`, name).Scan(&got)
		if err != nil || got != name {
			t.Errorf("运维索引 %s 未创建: %v", name, err)
		}
	}

	// 唯一活跃索引语义：pending/running 下 unique_key 唯一；done 后可复用。
	insert := `INSERT INTO go_jobs (queue, job_type, payload, unique_key, status, run_at, created_at, updated_at)
		VALUES ('default', 'demo', '{}', 'k1', ?, '2026-01-01 00:00:00', '2026-01-01 00:00:00', '2026-01-01 00:00:00')`
	if _, err := m.MainWrite().ExecContext(ctx, insert, "pending"); err != nil {
		t.Fatalf("插入 go_jobs 失败: %v", err)
	}
	if _, err := m.MainWrite().ExecContext(ctx, insert, "pending"); err == nil {
		t.Error("unique_key 在 pending 状态下重复插入应被唯一索引拒绝")
	}
	if _, err := m.MainWrite().ExecContext(ctx, `UPDATE go_jobs SET status='done' WHERE unique_key='k1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := m.MainWrite().ExecContext(ctx, insert, "pending"); err != nil {
		t.Errorf("done 状态后 unique_key 应可复用: %v", err)
	}
}
