package storage

import (
	"context"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testdataPath(elem ...string) string {
	parts := append([]string{"..", "..", "testdata"}, elem...)
	return filepath.Join(parts...)
}

func copyFileForTest(t *testing.T, src, dst string) {
	t.Helper()
	in, err := os.Open(src)
	if err != nil {
		t.Fatalf("打开样本文件失败 %s: %v", src, err)
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatalf("创建临时文件失败 %s: %v", dst, err)
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		t.Fatalf("复制样本文件失败 %s: %v", src, err)
	}
	if err := out.Close(); err != nil {
		t.Fatalf("关闭临时文件失败 %s: %v", dst, err)
	}
}

type sampleEnv struct {
	dir          string
	mainPath     string
	commentsPath string
	markerPath   string
}

// prepareSample 把 testdata 样本复制到 t.TempDir()（严禁修改原样本）。
func prepareSample(t *testing.T, withMarker bool) sampleEnv {
	t.Helper()
	dir := t.TempDir()
	env := sampleEnv{
		dir:          dir,
		mainPath:     filepath.Join(dir, "database.sqlite"),
		commentsPath: filepath.Join(dir, "comments.sqlite"),
		markerPath:   filepath.Join(dir, "comments-db-split.json"),
	}
	copyFileForTest(t, testdataPath("database_sample.sqlite"), env.mainPath)
	copyFileForTest(t, testdataPath("comments_sample.sqlite"), env.commentsPath)
	copyFileForTest(t, testdataPath("comments-db-split.json"), env.markerPath)
	if !withMarker {
		if err := os.Remove(env.markerPath); err != nil {
			t.Fatalf("移除临时标记失败: %v", err)
		}
	}
	return env
}

func openTestManager(t *testing.T, env sampleEnv) *DBManager {
	t.Helper()
	m, err := NewDBManager(DBConfig{
		MainPath:     env.mainPath,
		CommentsPath: env.commentsPath,
		MarkerPath:   env.markerPath,
	})
	if err != nil {
		t.Fatalf("NewDBManager 失败: %v", err)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func dbMainFile(t *testing.T, db *sql.DB) string {
	t.Helper()
	rows, err := db.Query(`PRAGMA database_list`)
	if err != nil {
		t.Fatalf("PRAGMA database_list 失败: %v", err)
	}
	defer rows.Close()
	var file string
	for rows.Next() {
		var seq int
		var name, f string
		if err := rows.Scan(&seq, &name, &f); err != nil {
			t.Fatalf("扫描 database_list 失败: %v", err)
		}
		if name == "main" {
			file = f
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("遍历 database_list 失败: %v", err)
	}
	if file == "" {
		t.Fatal("database_list 未返回 main 文件路径")
	}
	return file
}

type pragmaValues struct {
	foreignKeys int
	journalMode string
	busyTimeout int
	synchronous int
	cacheSize   int
	queryOnly   int
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func readPragmas(t *testing.T, q queryer) pragmaValues {
	t.Helper()
	ctx := context.Background()
	var p pragmaValues
	checks := []struct {
		sql  string
		dest any
	}{
		{"PRAGMA foreign_keys", &p.foreignKeys},
		{"PRAGMA journal_mode", &p.journalMode},
		{"PRAGMA busy_timeout", &p.busyTimeout},
		{"PRAGMA synchronous", &p.synchronous},
		{"PRAGMA cache_size", &p.cacheSize},
		{"PRAGMA query_only", &p.queryOnly},
	}
	for _, c := range checks {
		if err := q.QueryRowContext(ctx, c.sql).Scan(c.dest); err != nil {
			t.Fatalf("%s 查询失败: %v", c.sql, err)
		}
	}
	return p
}

// assertPragmas 校验写连接池：WAL + NORMAL + busy_timeout + foreign_keys + cache_size，且非只读。
func assertPragmas(t *testing.T, label string, q queryer, wantFK, wantCache int) {
	t.Helper()
	p := readPragmas(t, q)
	if p.foreignKeys != wantFK {
		t.Errorf("%s: PRAGMA foreign_keys = %d, want %d", label, p.foreignKeys, wantFK)
	}
	if strings.ToLower(p.journalMode) != "wal" {
		t.Errorf("%s: PRAGMA journal_mode = %q, want wal", label, p.journalMode)
	}
	if p.busyTimeout != 5000 {
		t.Errorf("%s: PRAGMA busy_timeout = %d, want 5000", label, p.busyTimeout)
	}
	if p.synchronous != 1 {
		t.Errorf("%s: PRAGMA synchronous = %d, want 1 (NORMAL)", label, p.synchronous)
	}
	if p.cacheSize != wantCache {
		t.Errorf("%s: PRAGMA cache_size = %d, want %d", label, p.cacheSize, wantCache)
	}
	if p.queryOnly != 0 {
		t.Errorf("%s: PRAGMA query_only = %d, want 0", label, p.queryOnly)
	}
}

// assertReadPragmas 校验只读连接池：query_only=1、busy_timeout/foreign_keys/cache_size 生效，
// journal_mode 仍为库级 WAL（由写连接设置，读连接不重复下发写语义 PRAGMA）。
func assertReadPragmas(t *testing.T, label string, q queryer, wantFK, wantCache int) {
	t.Helper()
	p := readPragmas(t, q)
	if p.foreignKeys != wantFK {
		t.Errorf("%s: PRAGMA foreign_keys = %d, want %d", label, p.foreignKeys, wantFK)
	}
	if strings.ToLower(p.journalMode) != "wal" {
		t.Errorf("%s: PRAGMA journal_mode = %q, want wal（库级属性）", label, p.journalMode)
	}
	if p.busyTimeout != 5000 {
		t.Errorf("%s: PRAGMA busy_timeout = %d, want 5000", label, p.busyTimeout)
	}
	if p.cacheSize != wantCache {
		t.Errorf("%s: PRAGMA cache_size = %d, want %d", label, p.cacheSize, wantCache)
	}
	if p.queryOnly != 1 {
		t.Errorf("%s: PRAGMA query_only = %d, want 1（只读连接池兜底）", label, p.queryOnly)
	}
}
