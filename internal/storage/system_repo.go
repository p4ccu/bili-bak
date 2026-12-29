package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SystemCounts 是 GET /api/system/info 的数据库用量指标（按主库/评论库路由分别统计）。
type SystemCounts struct {
	FavoriteLists int64
	Videos        int64
	VideoParts    int64
	Danmaku       int64
	Comments      int64
	Emotes        int64
}

// OptionItem 是维护工具箱下拉项（收藏夹/订阅）。
type OptionItem struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// SystemRepo 聚合系统信息、运维工具箱与 Go 自有表（go_cache/go_jobs）访问。
type SystemRepo struct {
	db  *DBManager
	now func() time.Time

	// version 是 SQLite 版本的进程级一次性缓存（成功读取后永久复用）。
	versionMu sync.RWMutex
	version   string
}

// NewSystemRepo 构造系统仓库。
func NewSystemRepo(db *DBManager) *SystemRepo {
	return &SystemRepo{db: db, now: time.Now}
}

// SetClock 注入时钟（测试用）。
func (r *SystemRepo) SetClock(now func() time.Time) {
	if now != nil {
		r.now = now
	}
}

func (r *SystemRepo) nowUnix() int64 { return r.now().Unix() }

// Counts 统计主库业务表与评论库三表（comments/emotes 经 CommentReadDB 路由，无跨库子查询）。
func (r *SystemRepo) Counts(ctx context.Context) (SystemCounts, error) {
	var c SystemCounts
	queries := []struct {
		dst   *int64
		query string
	}{
		{&c.FavoriteLists, `SELECT COUNT(*) FROM favorite_lists`},
		{&c.Videos, `SELECT COUNT(*) FROM videos WHERE deleted_at IS NULL`},
		{&c.VideoParts, `SELECT COUNT(*) FROM video_parts`},
		{&c.Danmaku, `SELECT COUNT(*) FROM danmaku`},
	}
	for _, q := range queries {
		if err := r.db.mainRead.QueryRowContext(ctx, q.query).Scan(q.dst); err != nil {
			return SystemCounts{}, fmt.Errorf("storage: 统计系统指标失败: %w", err)
		}
	}
	var fileDanmaku sql.NullInt64
	if err := r.db.mainRead.QueryRowContext(ctx, `SELECT COALESCE(SUM(count), 0) FROM danmaku_files`).Scan(&fileDanmaku); err != nil {
		return SystemCounts{}, fmt.Errorf("storage: 统计弹幕文件指标失败: %w", err)
	}
	c.Danmaku += fileDanmaku.Int64

	commentDB, err := r.db.CommentReadDB()
	if err != nil {
		return SystemCounts{}, err
	}
	if err := commentDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM comments`).Scan(&c.Comments); err != nil {
		return SystemCounts{}, fmt.Errorf("storage: 统计评论数失败: %w", err)
	}
	if err := commentDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM emotes`).Scan(&c.Emotes); err != nil {
		return SystemCounts{}, fmt.Errorf("storage: 统计表情数失败: %w", err)
	}
	return c, nil
}

// SQLiteVersion 返回主库 SQLite 版本；成功读取后进程级缓存，后续调用不再查库。
func (r *SystemRepo) SQLiteVersion(ctx context.Context) (string, error) {
	r.versionMu.RLock()
	if cached := r.version; cached != "" {
		r.versionMu.RUnlock()
		return cached, nil
	}
	r.versionMu.RUnlock()

	var v string
	if err := r.db.mainRead.QueryRowContext(ctx, `SELECT sqlite_version()`).Scan(&v); err != nil {
		return "", fmt.Errorf("storage: 读取 SQLite 版本失败: %w", err)
	}
	if v != "" {
		r.versionMu.Lock()
		r.version = v
		r.versionMu.Unlock()
	}
	return v, nil
}

// LiveDatabaseSize 返回数据库实际占用字节数：主库 + 评论库文件大小之和
// （与定时任务 calculateSystemStats 的口径一致）；两个文件都不可访问时
// 回退为主库页数统计（PRAGMA page_count * page_size）。
func (r *SystemRepo) LiveDatabaseSize(ctx context.Context) (int64, bool) {
	mainPath, commentsPath, _ := r.db.Paths()
	var total int64
	found := false
	for _, p := range []string{mainPath, commentsPath} {
		if strings.TrimSpace(p) == "" {
			continue
		}
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			total += info.Size()
			found = true
		}
	}
	if found {
		return total, true
	}
	var pages, pageSize int64
	if err := r.db.mainRead.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&pages); err == nil {
		if err := r.db.mainRead.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&pageSize); err == nil {
			return pages * pageSize, true
		}
	}
	return 0, false
}

// ListFavoriteOptions 读取维护工具箱收藏夹下拉数据。
func (r *SystemRepo) ListFavoriteOptions(ctx context.Context) ([]OptionItem, error) {
	rows, err := r.db.mainRead.QueryContext(ctx, `SELECT id, title FROM favorite_lists`)
	if err != nil {
		return nil, fmt.Errorf("storage: 读取收藏夹列表失败: %w", err)
	}
	defer rows.Close()
	out := make([]OptionItem, 0)
	for rows.Next() {
		var id int64
		var title sql.NullString
		if err := rows.Scan(&id, &title); err != nil {
			return nil, fmt.Errorf("storage: 扫描收藏夹失败: %w", err)
		}
		name := strings.TrimSpace(title.String)
		if name == "" {
			name = "Unknown"
		}
		out = append(out, OptionItem{ID: id, Name: name})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历收藏夹失败: %w", err)
	}
	return out, nil
}

// ListSubscriptionOptions 读取维护工具箱订阅下拉数据。
func (r *SystemRepo) ListSubscriptionOptions(ctx context.Context) ([]OptionItem, error) {
	rows, err := r.db.mainRead.QueryContext(ctx, `SELECT id, name FROM subscriptions`)
	if err != nil {
		return nil, fmt.Errorf("storage: 读取订阅列表失败: %w", err)
	}
	defer rows.Close()
	out := make([]OptionItem, 0)
	for rows.Next() {
		var id int64
		var name sql.NullString
		if err := rows.Scan(&id, &name); err != nil {
			return nil, fmt.Errorf("storage: 扫描订阅失败: %w", err)
		}
		n := strings.TrimSpace(name.String)
		if n == "" {
			n = "Unknown"
		}
		out = append(out, OptionItem{ID: id, Name: n})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历订阅失败: %w", err)
	}
	return out, nil
}

// QueueStatItem 是队列积压构成项。
type QueueStatItem struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

// GoJobQueueStats 统计指定队列 pending 的 go_jobs 任务（按 job_type 分组，替代原 Redis LLEN/LRANGE）。
func (r *SystemRepo) GoJobQueueStats(ctx context.Context, queue string) (total int64, sampled int64, items []QueueStatItem, err error) {
	rows, err := r.db.mainRead.QueryContext(ctx,
		`SELECT job_type, COUNT(*) FROM go_jobs WHERE queue = ? AND status = 'pending' GROUP BY job_type`,
		queue)
	if err != nil {
		return 0, 0, nil, fmt.Errorf("storage: 统计 go_jobs 队列失败: %w", err)
	}
	defer rows.Close()
	items = make([]QueueStatItem, 0)
	for rows.Next() {
		var name string
		var count int64
		if scanErr := rows.Scan(&name, &count); scanErr != nil {
			return 0, 0, nil, fmt.Errorf("storage: 扫描 go_jobs 队列失败: %w", scanErr)
		}
		items = append(items, QueueStatItem{Name: name, Count: count})
		total += count
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return 0, 0, nil, fmt.Errorf("storage: 遍历 go_jobs 队列失败: %w", rowsErr)
	}
	sampled = total
	if sampled > 500 {
		sampled = 500
	}
	return total, sampled, items, nil
}

// ReadCacheInt64 读取 go_cache 中的整数值（不存在/非法/过期返回 ok=false）。
func (r *SystemRepo) ReadCacheInt64(ctx context.Context, key string) (int64, bool, error) {
	var value []byte
	var expiresAt int64
	err := r.db.mainRead.QueryRowContext(ctx,
		`SELECT value, expires_at FROM go_cache WHERE key = ?`, key).Scan(&value, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("storage: 读取 go_cache %s 失败: %w", key, err)
	}
	if expiresAt > 0 && expiresAt <= r.nowUnix() {
		return 0, false, nil
	}
	n, parseErr := strconv.ParseInt(strings.TrimSpace(string(value)), 10, 64)
	if parseErr != nil {
		return 0, false, nil
	}
	return n, true, nil
}

// WriteCacheInt64 写入 go_cache 整数值（无过期时间）。
func (r *SystemRepo) WriteCacheInt64(ctx context.Context, key string, value int64) error {
	return r.WriteCacheInt64WithTTL(ctx, key, value, 0)
}

// WriteCacheInt64WithTTL 写入 go_cache 整数值并设置过期时间（ttl<=0 表示永不过期）。
func (r *SystemRepo) WriteCacheInt64WithTTL(ctx context.Context, key string, value int64, ttl time.Duration) error {
	now := r.now()
	var expiresAt int64
	if ttl > 0 {
		expiresAt = now.Add(ttl).Unix()
	}
	ts := now.In(DefaultLocation()).Format("2006-01-02 15:04:05")
	_, err := r.db.mainWrite.ExecContext(ctx,
		`INSERT INTO go_cache (key, value, expires_at, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, expires_at = excluded.expires_at, updated_at = excluded.updated_at`,
		key, []byte(strconv.FormatInt(value, 10)), expiresAt, ts, ts)
	if err != nil {
		return fmt.Errorf("storage: 写入 go_cache %s 失败: %w", key, err)
	}
	return nil
}

// ReadCacheInt64Batch 批量读取 go_cache 整数项（单条 IN 查询；已过期条目按缺失处理）。
func (r *SystemRepo) ReadCacheInt64Batch(ctx context.Context, keys []string) (map[string]int64, error) {
	return r.readCacheIntEntries(ctx, keys, false)
}

// ReadCacheInt64AnyBatch 批量读取 go_cache 整数项（忽略过期时间，供冷启动先展示旧值，
// 避免为了取一个陈旧统计而同步执行大表 COUNT(*)）。
func (r *SystemRepo) ReadCacheInt64AnyBatch(ctx context.Context, keys []string) (map[string]int64, error) {
	return r.readCacheIntEntries(ctx, keys, true)
}

func (r *SystemRepo) readCacheIntEntries(ctx context.Context, keys []string, ignoreExpiry bool) (map[string]int64, error) {
	out := make(map[string]int64, len(keys))
	uniq := dedupeStrings(keys)
	if len(uniq) == 0 {
		return out, nil
	}
	args := make([]any, len(uniq))
	for i, k := range uniq {
		args[i] = k
	}
	rows, err := r.db.mainRead.QueryContext(ctx,
		`SELECT key, value, expires_at FROM go_cache WHERE key IN (`+sqlPlaceholders(len(uniq))+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("storage: 批量读取 go_cache 失败: %w", err)
	}
	defer rows.Close()
	now := r.nowUnix()
	for rows.Next() {
		var key string
		var value []byte
		var expiresAt int64
		if err := rows.Scan(&key, &value, &expiresAt); err != nil {
			return nil, fmt.Errorf("storage: 扫描 go_cache 行失败: %w", err)
		}
		if !ignoreExpiry && expiresAt > 0 && expiresAt <= now {
			continue
		}
		n, parseErr := strconv.ParseInt(strings.TrimSpace(string(value)), 10, 64)
		if parseErr != nil {
			continue
		}
		out[key] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历 go_cache 失败: %w", err)
	}
	return out, nil
}

// WriteCacheInt64BatchWithTTL 在单个写事务内批量 upsert go_cache 整数项（统一 TTL）。
func (r *SystemRepo) WriteCacheInt64BatchWithTTL(ctx context.Context, values map[string]int64, ttl time.Duration) error {
	if len(values) == 0 {
		return nil
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	now := r.now()
	var expiresAt int64
	if ttl > 0 {
		expiresAt = now.Add(ttl).Unix()
	}
	ts := now.In(DefaultLocation()).Format("2006-01-02 15:04:05")

	tx, err := r.db.mainWrite.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("storage: 开启 go_cache 批量写事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, key := range keys {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO go_cache (key, value, expires_at, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?)
			 ON CONFLICT(key) DO UPDATE SET value = excluded.value, expires_at = excluded.expires_at, updated_at = excluded.updated_at`,
			key, []byte(strconv.FormatInt(values[key], 10)), expiresAt, ts, ts); err != nil {
			return fmt.Errorf("storage: 批量写入 go_cache %s 失败: %w", key, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("storage: 提交 go_cache 批量写事务失败: %w", err)
	}
	return nil
}

// PurgeFinishedGoJobs 分批删除已结束（done/cancelled）且 updated_at 早于 before 的 go_jobs 行，
// 返回删除总数。用于长跑场景避免 go_jobs 无限增长（/api/download-queue/tasks 4s 轮询）。
// 每批先读 id 再在单个写事务内按 id 删除（SQLite 未开启 DELETE..LIMIT 编译项）。
func (r *SystemRepo) PurgeFinishedGoJobs(ctx context.Context, before time.Time, batch int) (int64, error) {
	if batch <= 0 {
		batch = 1000
	}
	cutoff := before.In(DefaultLocation()).Format(JobTimeFormat)
	var total int64
	for {
		rows, err := r.db.mainRead.QueryContext(ctx,
			`SELECT id FROM go_jobs WHERE status IN ('done','cancelled') AND updated_at < ? ORDER BY id ASC LIMIT ?`,
			cutoff, batch)
		if err != nil {
			return total, fmt.Errorf("storage: 查询待清理 go_jobs 失败: %w", err)
		}
		ids := make([]int64, 0, batch)
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return total, fmt.Errorf("storage: 扫描待清理 go_jobs 失败: %w", err)
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return total, fmt.Errorf("storage: 遍历待清理 go_jobs 失败: %w", err)
		}
		_ = rows.Close()
		if len(ids) == 0 {
			return total, nil
		}
		args := make([]any, len(ids))
		for i, id := range ids {
			args[i] = id
		}
		tx, err := r.db.mainWrite.BeginTx(ctx, nil)
		if err != nil {
			return total, fmt.Errorf("storage: 开启 go_jobs 清理事务失败: %w", err)
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM go_jobs WHERE id IN (`+sqlPlaceholders(len(ids))+`)`, args...); err != nil {
			_ = tx.Rollback()
			return total, fmt.Errorf("storage: 清理 go_jobs 失败: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return total, fmt.Errorf("storage: 提交 go_jobs 清理事务失败: %w", err)
		}
		total += int64(len(ids))
		if len(ids) < batch {
			return total, nil
		}
	}
}

// EnqueueJob 写入一条 go_jobs pending 任务。
func (r *SystemRepo) EnqueueJob(ctx context.Context, queue, jobType string, payload any, maxAttempts int) error {
	if strings.TrimSpace(queue) == "" || strings.TrimSpace(jobType) == "" {
		return errors.New("storage: go_jobs 的 queue 与 job_type 不能为空")
	}
	encoded := []byte("{}")
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("storage: 编码 go_jobs payload 失败: %w", err)
		}
		encoded = b
	}
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	ts := r.now().In(DefaultLocation()).Format(JobTimeFormat)
	_, err := r.db.mainWrite.ExecContext(ctx,
		`INSERT INTO go_jobs
			(queue, job_type, payload, unique_key, status, attempts, max_attempts, run_at, locked_at, last_error, created_at, updated_at)
		 VALUES (?, ?, ?, NULL, 'pending', 0, ?, ?, NULL, NULL, ?, ?)`,
		queue, jobType, string(encoded), maxAttempts, ts, ts, ts)
	if err != nil {
		return fmt.Errorf("storage: 写入 go_jobs 失败: %w", err)
	}
	return nil
}
