// Package testfixture 为测试提供确定性的纯合成 SQLite 样本库。
//
// 当仓库内 testdata/ 下的样本库存在时（本地开发环境），测试沿用既有样本复制逻辑；
// 当样本库缺失时（例如 GitHub Actions 全新 clone，*.sqlite 被 .gitignore 排除），
// 本包会按 docs/refactor/schema_database.sql 与 schema_comments.sql 建表，
// 并写入 100% 虚构、不含任何真实数据的确定性数据，供各包测试按需复制到 t.TempDir()。
package testfixture

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	_ "modernc.org/sqlite"
)

// 样本文件名（与 testdata/ 下约定保持一致）。
const (
	MainSampleName     = "database_sample.sqlite"
	CommentsSampleName = "comments_sample.sqlite"
	MarkerSampleName   = "comments-db-split.json"
)

// TB 是 *testing.T 的最小接口，避免在非测试包中引入 testing 依赖。
type TB interface {
	Helper()
	Fatalf(format string, args ...any)
}

// Materialize 在 src 存在时复制既有样本文件到 dst；缺失时回落为纯合成夹具。
// src 的文件名必须为 MainSampleName / CommentsSampleName / MarkerSampleName 之一。
func Materialize(t TB, src, dst string) {
	t.Helper()
	if info, err := os.Stat(src); err == nil && !info.IsDir() {
		if err := copyFile(src, dst); err != nil {
			t.Fatalf("复制样本文件 %s 失败: %v", src, err)
		}
		return
	}
	if err := materializeFixture(filepath.Base(src), dst); err != nil {
		t.Fatalf("生成合成测试夹具 %s 失败: %v", src, err)
	}
}

var (
	buildOnce sync.Once
	buildDir  string
	buildErr  error
)

func materializeFixture(name, dst string) error {
	buildOnce.Do(func() {
		buildDir, buildErr = buildTemplates()
	})
	if buildErr != nil {
		return buildErr
	}
	var src string
	switch name {
	case MainSampleName:
		src = filepath.Join(buildDir, MainSampleName)
	case CommentsSampleName:
		src = filepath.Join(buildDir, CommentsSampleName)
	case MarkerSampleName:
		src = filepath.Join(buildDir, MarkerSampleName)
	default:
		return fmt.Errorf("未知的样本文件名 %q", name)
	}
	return copyFile(src, dst)
}

func buildTemplates() (string, error) {
	root, err := locateRepoRoot()
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "bili-bak-testfixture-*")
	if err != nil {
		return "", fmt.Errorf("创建夹具临时目录失败: %w", err)
	}
	mainPath := filepath.Join(dir, MainSampleName)
	commentsPath := filepath.Join(dir, CommentsSampleName)
	markerPath := filepath.Join(dir, MarkerSampleName)

	if err := buildMainDB(mainPath, filepath.Join(root, "docs", "refactor", "schema_database.sql")); err != nil {
		return "", err
	}
	if err := buildCommentsDB(commentsPath, filepath.Join(root, "docs", "refactor", "schema_comments.sql")); err != nil {
		return "", err
	}
	if err := writeMarker(markerPath, mainPath, commentsPath); err != nil {
		return "", err
	}
	return dir, nil
}

// locateRepoRoot 从当前工作目录向上查找包含 go.mod 的仓库根目录。
func locateRepoRoot() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("读取工作目录失败: %w", err)
	}
	dir := wd
	for i := 0; i < 12; i++ {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", fmt.Errorf("未能从 %s 向上找到仓库根目录（go.mod）", wd)
}

// createSchemaDB 在 path 处创建仅含 schema 的空 SQLite 库（跳过 sqlite 内部表）。
func createSchemaDB(path, schemaPath string) (*sql.DB, error) {
	data, err := os.ReadFile(schemaPath)
	if err != nil {
		return nil, fmt.Errorf("读取 schema %s 失败: %w", schemaPath, err)
	}
	if err := removeIfExists(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		return nil, fmt.Errorf("打开临时夹具库失败: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA journal_mode=DELETE`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("设置夹具日志模式失败: %w", err)
	}
	if _, err := db.Exec(`PRAGMA foreign_keys=OFF`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("关闭夹具外键失败: %w", err)
	}
	for _, rawLine := range strings.Split(string(data), "\n") {
		stmt := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rawLine), ";"))
		if stmt == "" {
			continue
		}
		lower := strings.ToLower(stmt)
		if strings.HasPrefix(lower, "create table sqlite_sequence") ||
			strings.HasPrefix(lower, "create table sqlite_stat1") {
			continue
		}
		if _, err := db.Exec(stmt); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("执行 schema 语句失败: %w (SQL: %s)", err, stmt)
		}
	}
	return db, nil
}

func removeIfExists(path string) error {
	for _, p := range []string{path, path + "-wal", path + "-shm", path + "-journal"} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("删除旧文件 %s 失败: %w", p, err)
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// writeMarker 生成与样本库配套的 comments-db-split.json 拆分标记。
func writeMarker(path, mainPath, commentsPath string) error {
	marker := map[string]any{
		"created_at": "2026-01-01 00:00:00",
		"source":     mainPath,
		"target":     commentsPath,
		"tables": map[string]int{
			"comments":      0,
			"comment_users": 0,
			"emotes":        0,
		},
		"copied": map[string]int{
			"comments":      syntheticCommentCount,
			"comment_users": syntheticCommentUserCount,
			"emotes":        syntheticEmoteCount,
		},
	}
	data, err := json.MarshalIndent(marker, "", "    ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o644)
}

// execAll 在单个事务内执行批量写入，出错时回滚。
func execAll(db *sql.DB, fn func(tx *sql.Tx) error) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("开启夹具写入事务失败: %w", err)
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交夹具写入事务失败: %w", err)
	}
	return nil
}

func mustExec(tx *sql.Tx, query string, args ...any) error {
	if _, err := tx.Exec(query, args...); err != nil {
		return fmt.Errorf("执行写入失败: %w (SQL: %s)", err, query)
	}
	return nil
}
