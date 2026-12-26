package storage

import (
	"context"
	"fmt"
)

// 仅限 Go 自有的运维表 DDL（红线 7）：严禁触碰存量 26+3 张业务表。
// go_jobs 结构来自 docs/refactor/rules/04_jobs_cron_ops.md §1.4；
// go_cache / go_locks 为去掉 Redis 后的进程级并发/缓存持久化替代。
var operationalDDL = []string{
	`CREATE TABLE IF NOT EXISTS go_jobs (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		queue TEXT NOT NULL,
		job_type TEXT NOT NULL,
		payload TEXT NOT NULL,
		unique_key TEXT,
		status TEXT NOT NULL DEFAULT 'pending',
		attempts INTEGER NOT NULL DEFAULT 0,
		max_attempts INTEGER NOT NULL DEFAULT 1,
		run_at TEXT NOT NULL,
		locked_at TEXT,
		last_error TEXT,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_go_jobs_pick ON go_jobs(status, queue, run_at, id)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_go_jobs_unique_active ON go_jobs(unique_key)
		WHERE unique_key IS NOT NULL AND status IN ('pending','running')`,
	`CREATE TABLE IF NOT EXISTS go_cache (
		key TEXT PRIMARY KEY,
		value BLOB NOT NULL,
		expires_at INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_go_cache_expires_at ON go_cache(expires_at)`,
	`CREATE TABLE IF NOT EXISTS go_locks (
		key TEXT PRIMARY KEY,
		owner TEXT NOT NULL,
		expires_at INTEGER NOT NULL DEFAULT 0,
		acquired_at TEXT NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_go_locks_expires_at ON go_locks(expires_at)`,
}

// EnsureOperationalTables 在主库显式幂等创建 go_jobs / go_cache / go_locks 三张 Go 自有表。
// 不执行任何 AutoMigrate/ALTER/DROP，不触碰既有业务表；可重复调用。
func (m *DBManager) EnsureOperationalTables(ctx context.Context) error {
	tx, err := m.mainWrite.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("storage: 开启运维建表事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, stmt := range operationalDDL {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("storage: 初始化 Go 运维表失败: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("storage: 提交运维建表事务失败: %w", err)
	}
	return nil
}
