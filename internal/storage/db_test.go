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
	"time"
)

func TestMainAndCommentPragmasOnEveryConnection(t *testing.T) {
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	ctx := context.Background()

	assertPragmas(t, "main-write", m.MainWrite(), 1, -8000)
	assertReadPragmas(t, "main-read", m.MainRead(), 1, -8000)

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
		if p.foreignKeys != 1 || strings.ToLower(p.journalMode) != "wal" || p.busyTimeout != 5000 || p.queryOnly != 1 {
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
	assertReadPragmas(t, "comment-read", cr, 0, -4000)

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
			if strings.ToLower(p.journalMode) != "wal" || p.busyTimeout != 5000 || p.queryOnly != 1 {
				t.Errorf("评论库连接 PRAGMA 不一致: %+v", p)
			}
		}(conn)
	}
	wg.Wait()
	for _, c := range commentConns {
		_ = c.Close()
	}
}

// 回归：只读连接池（query_only=1）必须拒绝写入，避免任何误用静默改库。
func TestReadPoolsRejectWrites(t *testing.T) {
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	ctx := context.Background()
	if _, err := m.MainRead().ExecContext(ctx,
		`UPDATE settings SET value = '"x"' WHERE name = 'site_name'`); err == nil {
		t.Error("主库读连接池执行写语句应失败（query_only）")
	}
	cr, err := m.CommentReadDB()
	if err != nil {
		t.Fatalf("CommentReadDB: %v", err)
	}
	if _, err := cr.ExecContext(ctx, `DELETE FROM comments WHERE id = -1`); err == nil {
		t.Error("评论库读连接池执行写语句应失败（query_only）")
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

// legacyAdditiveIndexNames 是经专项豁免的 additive 索引名（见 operational.go legacyAdditiveIndexes）。
var legacyAdditiveIndexNames = []string{
	"idx_video_parts_video_id_page",
	"idx_favorite_list_videos_video_id",
	"idx_subscription_videos_video_id",
}

func schemaSnapshotWithoutGoTables(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.Query(`SELECT type || ':' || name || ':' || COALESCE(sql,'') FROM sqlite_master
		WHERE name NOT LIKE '%go\_%' ESCAPE '\'
		  AND name NOT IN ('idx_video_parts_video_id_page','idx_favorite_list_videos_video_id','idx_subscription_videos_video_id')
		ORDER BY type, name`)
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
		t.Fatalf("既有业务表结构被改动（红线 7：除 3 条豁免 additive 索引外不得有任何差异）:\nbefore=%v\nafter=%v", before, after)
	}
	// 3 条豁免 additive 索引必须已创建（仅索引，不改表/列定义）。
	for _, name := range legacyAdditiveIndexNames {
		var got string
		err := m.MainWrite().QueryRowContext(ctx,
			`SELECT name FROM sqlite_master WHERE type='index' AND name=?`, name).Scan(&got)
		if err != nil || got != name {
			t.Errorf("豁免索引 %s 未创建: %v", name, err)
		}
	}
	// 索引创建不得改动既有数据行数。
	if n := mustCount(t, m.MainRead(), `SELECT COUNT(*) FROM videos`); n != 200 {
		t.Errorf("videos 行数 = %d, want 200", n)
	}
	if n := mustCount(t, m.MainRead(), `SELECT COUNT(*) FROM video_parts`); n != 255 {
		t.Errorf("video_parts 行数 = %d, want 255", n)
	}

	for _, name := range []string{"go_jobs", "go_cache", "go_locks"} {
		var got string
		err := m.MainWrite().QueryRowContext(ctx,
			`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&got)
		if err != nil || got != name {
			t.Errorf("运维表 %s 未创建: %v", name, err)
		}
	}
	for _, name := range []string{"idx_go_jobs_pick", "idx_go_jobs_unique_active", "idx_go_jobs_type_status", "idx_go_cache_expires_at", "idx_go_locks_expires_at"} {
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

// 回归：3 条豁免 additive 索引必须真的被查询计划使用（含 DDL 之前已建立的读连接——
// SQLite 连接会缓存 schema，EnsureOperationalTables 提交后需丢弃读池空闲连接）。
func TestLegacyAdditiveIndexesUsedByPlanner(t *testing.T) {
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	ctx := context.Background()
	// 模拟构造阶段读连接已建立（ping 会创建 1 条读连接）。
	var n int
	if err := m.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM video_parts`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if err := m.EnsureOperationalTables(ctx); err != nil {
		t.Fatalf("EnsureOperationalTables: %v", err)
	}
	cases := []struct {
		name string
		q    string
		args []any
		want string
	}{
		{"ListVideoParts", `SELECT id, cid, page FROM video_parts WHERE video_id = ?`, []any{int64(200)}, "idx_video_parts_video_id_page"},
		{"multi_part yes", `SELECT id FROM videos WHERE videos.deleted_at IS NULL AND EXISTS (SELECT 1 FROM video_parts vp WHERE vp.video_id = videos.id AND vp.page > 1) LIMIT 30`, nil, "idx_video_parts_video_id_page"},
		{"multi_part no", `SELECT id FROM videos WHERE videos.deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM video_parts vp WHERE vp.video_id = videos.id AND vp.page > 1) LIMIT 30`, nil, "idx_video_parts_video_id_page"},
		{"fav lists by video", `SELECT f.id FROM favorite_lists f JOIN favorite_list_videos flv ON flv.favorite_list_id = f.id WHERE flv.video_id = ?`, []any{int64(116164537687686)}, "idx_favorite_list_videos_video_id"},
		{"subs by video", `SELECT s.id FROM subscriptions s JOIN subscription_videos sv ON sv.subscription_id = s.id WHERE sv.video_id = ?`, []any{int64(116164537687686)}, "idx_subscription_videos_video_id"},
	}
	for _, tc := range cases {
		rows, err := m.MainRead().QueryContext(ctx, "EXPLAIN QUERY PLAN "+tc.q, tc.args...)
		if err != nil {
			t.Fatalf("%s: EXPLAIN 失败: %v", tc.name, err)
		}
		var details []string
		for rows.Next() {
			var a, b, c int
			var detail string
			if err := rows.Scan(&a, &b, &c, &detail); err != nil {
				_ = rows.Close()
				t.Fatal(err)
			}
			details = append(details, detail)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			t.Fatal(err)
		}
		_ = rows.Close()
		found := false
		for _, d := range details {
			if strings.Contains(d, tc.want) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s 未使用索引 %s，计划=%v", tc.name, tc.want, details)
		}
	}
}

// 复核：refreshMainReadPoolSchema 只能回收空闲连接（SetMaxIdleConns），
// 绝不能关闭正在执行中的活跃读连接（防止高并发下出现 "sql: database is closed"）。
func TestRefreshMainReadPoolSchemaDoesNotCloseInFlightReaders(t *testing.T) {
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	ctx := context.Background()
	poolBefore := m.MainRead()
	if err := m.EnsureOperationalTables(ctx); err != nil {
		t.Fatalf("EnsureOperationalTables: %v", err)
	}
	if m.MainRead() != poolBefore {
		t.Fatal("refreshMainReadPoolSchema 不应替换 *sql.DB 连接池实例")
	}

	// 1) 钉住一条活跃读连接（等价于正在执行的长查询/大结果集读取）。
	pinned, err := m.MainRead().Conn(ctx)
	if err != nil {
		t.Fatalf("获取活跃读连接失败: %v", err)
	}
	defer func() { _ = pinned.Close() }()

	// 2) 并发读者持续查询，同时反复触发空闲连接回收。
	stop := make(chan struct{})
	var wg sync.WaitGroup
	errCh := make(chan error, 16)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				var n int
				if err := m.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM videos`).Scan(&n); err != nil {
					select {
					case errCh <- err:
					default:
					}
					return
				}
			}
		}()
	}
	for i := 0; i < 20; i++ {
		m.refreshMainReadPoolSchema()
		time.Sleep(time.Millisecond)
	}

	// 3) 活跃连接必须仍然可用（未被回收关闭）。
	var one int
	if err := pinned.QueryRowContext(ctx, `SELECT 1`).Scan(&one); err != nil {
		t.Errorf("活跃读连接在刷新 schema 期间被关闭: %v", err)
	}
	close(stop)
	wg.Wait()
	select {
	case err := <-errCh:
		t.Fatalf("并发读在刷新期间失败: %v", err)
	default:
	}
	if st := m.MainRead().Stats(); st.MaxIdleClosed == 0 {
		t.Errorf("预期空闲连接被回收（MaxIdleClosed > 0），stats=%+v", st)
	}
	if st := m.MainRead().Stats(); st.MaxLifetimeClosed != 0 {
		t.Errorf("不应关闭长生命周期连接，stats=%+v", st)
	}
}
