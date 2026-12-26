package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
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

// SQLiteVersion 返回主库 SQLite 版本。
func (r *SystemRepo) SQLiteVersion(ctx context.Context) (string, error) {
	var v string
	if err := r.db.mainRead.QueryRowContext(ctx, `SELECT sqlite_version()`).Scan(&v); err != nil {
		return "", fmt.Errorf("storage: 读取 SQLite 版本失败: %w", err)
	}
	return v, nil
}

// LiveDatabaseSize 实时计算主库大小（PRAGMA page_count * page_size），失败回退文件字节数。
func (r *SystemRepo) LiveDatabaseSize(ctx context.Context) (int64, bool) {
	var pages, pageSize int64
	if err := r.db.mainRead.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&pages); err == nil {
		if err := r.db.mainRead.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&pageSize); err == nil {
			return pages * pageSize, true
		}
	}
	mainPath, _, _ := r.db.Paths()
	if info, err := os.Stat(mainPath); err == nil {
		return info.Size(), true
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
