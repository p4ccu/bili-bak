package cli_test

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/p4ccu/bili-bak/internal/cli"
	"github.com/p4ccu/bili-bak/internal/config"
	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/storage"
)

type cliEnv struct {
	t        *testing.T
	dir      string
	cfg      *config.Config
	db       *storage.DBManager
	log      *logger.Logger
	reg      *cli.Registry
	mainPath string
	commPath string
	mark     string
	public   string
}

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", src, err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		t.Fatalf("写入 %s 失败: %v", dst, err)
	}
}

func newCLIEnv(t *testing.T) *cliEnv {
	t.Helper()
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "database.sqlite")
	commPath := filepath.Join(dir, "comments.sqlite")
	mark := filepath.Join(dir, "comments-db-split.json")
	copyFile(t, filepath.Join("..", "..", "testdata", "database_sample.sqlite"), mainPath)
	copyFile(t, filepath.Join("..", "..", "testdata", "comments_sample.sqlite"), commPath)
	copyFile(t, filepath.Join("..", "..", "testdata", "comments-db-split.json"), mark)

	appPath := filepath.Join(dir, "storage", "app")
	public := filepath.Join(appPath, "public")
	for _, sub := range []string{"videos", "images", "danmaku", "medias"} {
		if err := os.MkdirAll(filepath.Join(public, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// 不要覆盖具体文件名，仅放少量样本文件用于媒体统计。
	if err := os.WriteFile(filepath.Join(public, "videos", "sample.mp4"), make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(public, "images", "sample.webp"), make([]byte, 2048), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{
		Port: "0", AppKey: "test-app-key", AppTimezone: "Asia/Shanghai", AppVersion: "1.0.0",
		DBPath: mainPath, CommentsDBPath: commPath, CommentsDBMarker: mark,
		StorageAppPath: appPath, StoragePublicPath: public,
		DanmakuPath: filepath.Join(public, "danmaku"), HumanReadableDir: filepath.Join(public, "medias"),
		PasswordLoginFile: filepath.Join(dir, "password-login.txt"),
		LocalPasswordFile: filepath.Join(dir, "sso-local-password.txt"),
		APIKeyFile:        filepath.Join(dir, "api-key.txt"),
	}
	db, err := storage.NewDBManager(storage.DBConfig{MainPath: mainPath, CommentsPath: commPath, MarkerPath: mark})
	if err != nil {
		t.Fatalf("NewDBManager: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.EnsureOperationalTables(context.Background()); err != nil {
		t.Fatalf("EnsureOperationalTables: %v", err)
	}
	log := logger.New(io.Discard, slog.LevelInfo)
	reg := cli.NewRegistry(cli.Deps{DB: db, Config: cfg, Logger: log})
	return &cliEnv{t: t, dir: dir, cfg: cfg, db: db, log: log, reg: reg,
		mainPath: mainPath, commPath: commPath, mark: mark, public: public}
}

func (e *cliEnv) run(args ...string) (string, error) {
	e.t.Helper()
	var buf bytes.Buffer
	err := e.reg.Execute(context.Background(), args, &buf)
	return buf.String(), err
}

func (e *cliEnv) mustRun(args ...string) string {
	e.t.Helper()
	out, err := e.run(args...)
	if err != nil {
		e.t.Fatalf("执行 %v 失败: %v (out=%s)", args, err, out)
	}
	return out
}

func (e *cliEnv) count(query string, args ...any) int64 {
	e.t.Helper()
	var n int64
	if err := e.db.MainRead().QueryRow(query, args...).Scan(&n); err != nil {
		e.t.Fatalf("query %q: %v", query, err)
	}
	return n
}

func (e *cliEnv) text(query string, args ...any) string {
	e.t.Helper()
	var s sql.NullString
	if err := e.db.MainRead().QueryRow(query, args...).Scan(&s); err != nil {
		e.t.Fatalf("query %q: %v", query, err)
	}
	return s.String
}

func (e *cliEnv) clearJobs() {
	e.t.Helper()
	if _, err := e.db.MainWrite().Exec(`DELETE FROM go_jobs`); err != nil {
		e.t.Fatalf("清空 go_jobs 失败: %v", err)
	}
}
