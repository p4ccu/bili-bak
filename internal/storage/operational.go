package storage

import (
	"context"
	"errors"
	"fmt"
	"strings"

	sqlite "modernc.org/sqlite"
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
	`CREATE INDEX IF NOT EXISTS idx_go_jobs_type_status ON go_jobs(job_type, status, id)`,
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

// legacyAdditiveIndexes 是经专项豁免的幂等 additive 兼容索引：
//   - 仅新增索引，绝不 ALTER/DROP/重建表，也不改动任何列定义，对旧 PHP mybili 完全向后兼容；
//   - 只在主库写连接（MainWrite）的初始化路径执行，读连接池（query_only）永不触发；
//   - 只读库/只读介质上创建失败会被忽略，不阻塞启动。
//
// 用途：ListVideoParts(video_id) 与 multi_part 判定（page>1）、按 video_id 的反查关联表。
var legacyAdditiveIndexes = []string{
	`CREATE INDEX IF NOT EXISTS idx_video_parts_video_id_page ON video_parts(video_id, page)`,
	`CREATE INDEX IF NOT EXISTS idx_favorite_list_videos_video_id ON favorite_list_videos(video_id)`,
	`CREATE INDEX IF NOT EXISTS idx_subscription_videos_video_id ON subscription_videos(video_id)`,
}

// isSQLiteReadOnlyError 判断错误是否来自只读库（SQLITE_READONLY 主码 8）。
func isSQLiteReadOnlyError(err error) bool {
	if err == nil {
		return false
	}
	var se *sqlite.Error
	if errors.As(err, &se) {
		return se.Code()&0xff == 8 // SQLITE_READONLY
	}
	return strings.Contains(strings.ToLower(err.Error()), "readonly")
}

// EnsureOperationalTables 在主库显式幂等创建 go_jobs / go_cache / go_locks 三张 Go 自有表，
// 并（在非只读库上）幂等创建 3 条经豁免的 additive 兼容索引。
// 不执行任何 AutoMigrate/ALTER/DROP，不改动既有业务表结构；可重复调用。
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
	for _, stmt := range legacyAdditiveIndexes {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			if isSQLiteReadOnlyError(err) {
				// 只读库/只读介质：跳过建索引（不影响启动与既有功能）。
				continue
			}
			return fmt.Errorf("storage: 初始化兼容索引失败: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("storage: 提交运维建表事务失败: %w", err)
	}
	// SQLite 连接会缓存 schema：DDL 之前已建立的读连接不会自动使用新建索引（实测仍为全表扫描）。
	// 丢弃主库读池的空闲连接，使后续查询新建连接并加载最新 schema（启动阶段无活跃读事务）。
	m.refreshMainReadPoolSchema()
	return nil
}

// refreshMainReadPoolSchema 丢弃主库读池所有空闲连接（通过临时把 MaxIdleConns 设为 0 触发），
// 用于 DDL 之后让读连接重新加载 schema。
func (m *DBManager) refreshMainReadPoolSchema() {
	if m == nil || m.mainRead == nil {
		return
	}
	m.mainRead.SetMaxIdleConns(0)
	m.mainRead.SetMaxIdleConns(readPoolMaxOpenConns)
}
