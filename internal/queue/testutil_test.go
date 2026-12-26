package queue

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/storage"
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

type queueEnv struct {
	Dir      string
	MainPath string
	DB       *storage.DBManager
	Settings *storage.SettingsRepo
}

// newQueueEnv 把 testdata/database_sample.sqlite 复制到 t.TempDir()（严禁修改样本库），
// 打开主库连接池并幂等创建 go_jobs/go_cache/go_locks 运维表。
func newQueueEnv(t *testing.T) *queueEnv {
	t.Helper()
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "database.sqlite")
	copyFileForTest(t, testdataPath("database_sample.sqlite"), mainPath)

	db, err := storage.NewDBManager(storage.DBConfig{MainPath: mainPath})
	if err != nil {
		t.Fatalf("NewDBManager 失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.EnsureOperationalTables(context.Background()); err != nil {
		t.Fatalf("EnsureOperationalTables 失败: %v", err)
	}
	return &queueEnv{
		Dir:      dir,
		MainPath: mainPath,
		DB:       db,
		Settings: storage.NewSettingsRepo(db),
	}
}

// setSetting 写入一个 settings 键（强制 JSON 编码由 SettingsRepo 保证）。
func (e *queueEnv) setSetting(t *testing.T, key storage.SettingKey, value any) {
	t.Helper()
	if err := e.Settings.UpsertPartial(context.Background(), map[string]any{string(key): value}); err != nil {
		t.Fatalf("写入 setting %s 失败: %v", key, err)
	}
}

// fakeClock 是可手动推进的测试时钟（并发安全）。
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock(t time.Time) *fakeClock { return &fakeClock{t: t} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// waitFor 轮询等待条件成立，超时则失败（用于异步 Worker 断言）。
func waitFor(t *testing.T, timeout time.Duration, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待超时（%s）: %s", timeout, msg)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// countJobs 统计指定队列/状态（空串表示不过滤）的 go_jobs 行数。
func countJobs(t *testing.T, env *queueEnv, queueName, status string) int64 {
	t.Helper()
	query := `SELECT COUNT(*) FROM go_jobs WHERE 1=1`
	var args []any
	if queueName != "" {
		query += " AND queue = ?"
		args = append(args, queueName)
	}
	if status != "" {
		query += " AND status = ?"
		args = append(args, status)
	}
	var count int64
	if err := env.DB.MainRead().QueryRow(query, args...).Scan(&count); err != nil {
		t.Fatalf("统计 go_jobs 失败: %v", err)
	}
	return count
}
