package queue

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/p4ccu/bili-bak/internal/storage"
)

// systemStatsGen 是系统统计缓存（stat_* 键）的失效世代：
// 写操作（永久删除视频、评论下载完成）递增该值，读取方（service.SystemService 内存缓存）
// 据此判断需要重算统计；systemStatsPublishGen 仅在「全量重算并写回 go_cache」后递增，
// 读取方据此直接采用 go_cache 新值而不必再执行一次大表 COUNT(*)。
// 采用进程级原子计数，避免 queue/jobs/service 之间为通知而生出反向依赖。
var (
	systemStatsGen        atomic.Uint64
	systemStatsPublishGen atomic.Uint64
)

// InvalidateSystemStats 通知所有持有系统统计内存缓存的读取方：统计已发生变化。
// 仅递增世代，不直接触发大表 COUNT(*)；刷新时机由读取方按冷却窗口决定。
func InvalidateSystemStats() { systemStatsGen.Add(1) }

// MarkSystemStatsPublished 在定时任务/CLI 全量重算并写回 go_cache 后调用：
// 读取方据此采用 go_cache 中的新值（免于重复 COUNT(*)）。
func MarkSystemStatsPublished() {
	systemStatsPublishGen.Add(1)
	systemStatsGen.Add(1)
}

// SystemStatsGeneration 返回当前系统统计缓存失效世代。
func SystemStatsGeneration() uint64 { return systemStatsGen.Load() }

// SystemStatsPublishGeneration 返回最近一次「全量重算并发布」的世代。
func SystemStatsPublishGeneration() uint64 { return systemStatsPublishGen.Load() }

// go_cache 缓存 key 常量（沿用 Phase 2 与旧版 Redis key 命名，规则 04 §1.4）。
const (
	// 系统统计（app:calculate-system-stats 全量写入、模型事件增量）
	CacheKeyStatFavoriteLists = "stat_favorite_lists"
	CacheKeyStatVideos        = "stat_videos"
	CacheKeyStatVideoParts    = "stat_video_parts"
	CacheKeyStatDanmaku       = "stat_danmaku"
	CacheKeyStatComments      = "stat_comments"
	CacheKeyStatEmotes        = "stat_emotes"
	CacheKeyStatDBSize        = "stat_db_size"
	CacheKeyStatVideosSize    = "stat_videos_size"
	CacheKeyStatImagesSize    = "stat_images_size"

	// 其他缓存用途
	CacheKeyVideoListV2           = "video_list:v2"
	CacheKeyBilibiliSuspend       = "bilibili:suspend"
	CacheKeyCookieExpiredNotified = "cookie:expired:notification:sent"
	CacheKeySSOOIDCEndpoints      = "sso.oidc.endpoints"

	CachePrefixDanmakuConv        = "danmaku:conv:"
	CachePrefixFavVideos          = "fav_videos:"
	CachePrefixSubVideos          = "sub_videos:"
	CachePrefixUpdateNoPartsValid = "update-no-parts-valid-video:"
)

// cacheExpiryNone 表示永不过期（go_cache.expires_at = 0）。
const cacheExpiryNone int64 = 0

// CacheStore 基于主库 go_cache 表实现键值缓存（替代 Redis Cache::get/put/increment/setex）。
//   - value 为原始字节；整数缓存以十进制文本存储（与 Phase 2 WriteCacheInt64 兼容）；
//   - expires_at 为 Unix 秒，0 表示永不过期；过期条目读取时视为不存在；
//   - Increment 在单写连接事务内原子完成（等价 Redis INCRBY）。
type CacheStore struct {
	db  *storage.DBManager
	now func() time.Time
}

// NewCacheStore 构造缓存仓库。
func NewCacheStore(db *storage.DBManager) *CacheStore {
	return &CacheStore{db: db, now: time.Now}
}

// SetClock 注入时钟（测试用）。
func (c *CacheStore) SetClock(now func() time.Time) {
	if now != nil {
		c.now = now
	}
}

func (c *CacheStore) expiryUnix(ttl time.Duration) int64 {
	if ttl <= 0 {
		return cacheExpiryNone
	}
	return c.now().Add(ttl).Unix()
}

func (c *CacheStore) isExpired(expiresAt int64) bool {
	return expiresAt > cacheExpiryNone && expiresAt <= c.now().Unix()
}

func (c *CacheStore) loadEntry(ctx context.Context, key string) (value []byte, expiresAt int64, exists bool, err error) {
	var raw []byte
	err = c.db.MainRead().QueryRowContext(ctx,
		`SELECT value, expires_at FROM go_cache WHERE key = ?`, key).Scan(&raw, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, false, nil
	}
	if err != nil {
		return nil, 0, false, fmt.Errorf("queue: 读取 go_cache %s 失败: %w", key, err)
	}
	if c.isExpired(expiresAt) {
		return nil, expiresAt, false, nil
	}
	return raw, expiresAt, true, nil
}

// Get 读取缓存原始字节（不存在/已过期返回 ok=false）。
func (c *CacheStore) Get(ctx context.Context, key string) ([]byte, bool, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, false, errors.New("queue: 缓存 key 不能为空")
	}
	value, _, exists, err := c.loadEntry(ctx, key)
	if err != nil || !exists {
		return nil, false, err
	}
	return append([]byte(nil), value...), true, nil
}

// GetString 读取字符串缓存。
func (c *CacheStore) GetString(ctx context.Context, key string) (string, bool, error) {
	value, ok, err := c.Get(ctx, key)
	if err != nil || !ok {
		return "", false, err
	}
	return string(value), true, nil
}

// GetInt64 读取整数缓存（不存在/非法整数返回 ok=false）。
func (c *CacheStore) GetInt64(ctx context.Context, key string) (int64, bool, error) {
	value, ok, err := c.Get(ctx, key)
	if err != nil || !ok {
		return 0, false, err
	}
	n, parseErr := strconv.ParseInt(strings.TrimSpace(string(value)), 10, 64)
	if parseErr != nil {
		return 0, false, nil
	}
	return n, true, nil
}

// GetJSON 读取 JSON 缓存并解码到 dest（不存在/已过期返回 ok=false）。
func (c *CacheStore) GetJSON(ctx context.Context, key string, dest any) (bool, error) {
	value, ok, err := c.Get(ctx, key)
	if err != nil || !ok {
		return false, err
	}
	if err := json.Unmarshal(value, dest); err != nil {
		return false, fmt.Errorf("queue: 解析 go_cache %s JSON 失败: %w", key, err)
	}
	return true, nil
}

// Set 写入缓存原始字节（ttl<=0 表示永不过期）。
func (c *CacheStore) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return errors.New("queue: 缓存 key 不能为空")
	}
	ts := storage.FormatJobTime(c.now())
	_, err := c.db.MainWrite().ExecContext(ctx,
		`INSERT INTO go_cache (key, value, expires_at, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET
			value = excluded.value,
			expires_at = excluded.expires_at,
			updated_at = excluded.updated_at`,
		key, value, c.expiryUnix(ttl), ts, ts)
	if err != nil {
		return fmt.Errorf("queue: 写入 go_cache %s 失败: %w", key, err)
	}
	return nil
}

// SetString 写入字符串缓存。
func (c *CacheStore) SetString(ctx context.Context, key, value string, ttl time.Duration) error {
	return c.Set(ctx, key, []byte(value), ttl)
}

// SetInt64 写入整数缓存（十进制文本存储，与 Phase 2 兼容）。
func (c *CacheStore) SetInt64(ctx context.Context, key string, value int64, ttl time.Duration) error {
	return c.Set(ctx, key, []byte(strconv.FormatInt(value, 10)), ttl)
}

// SetJSON 序列化并写入 JSON 缓存。
func (c *CacheStore) SetJSON(ctx context.Context, key string, value any, ttl time.Duration) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("queue: 编码 go_cache %s JSON 失败: %w", key, err)
	}
	return c.Set(ctx, key, encoded, ttl)
}

// SetNX 仅当 key 不存在（或已过期）时写入，返回是否写入成功。
// 等价 Redis SET key value EX ttl NX（用于 cookie:expired:notification:sent 24h 去重）。
func (c *CacheStore) SetNX(ctx context.Context, key string, value []byte, ttl time.Duration) (bool, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return false, errors.New("queue: 缓存 key 不能为空")
	}
	tx, err := c.db.MainWrite().BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("queue: 开启 go_cache 事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var expiresAt int64
	err = tx.QueryRowContext(ctx, `SELECT expires_at FROM go_cache WHERE key = ?`, key).Scan(&expiresAt)
	switch {
	case err == nil:
		if !c.isExpired(expiresAt) {
			return false, nil
		}
	case errors.Is(err, sql.ErrNoRows):
		// 不存在：走写入
	default:
		return false, fmt.Errorf("queue: 查询 go_cache %s 失败: %w", key, err)
	}

	ts := storage.FormatJobTime(c.now())
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO go_cache (key, value, expires_at, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET
			value = excluded.value,
			expires_at = excluded.expires_at,
			updated_at = excluded.updated_at`,
		key, value, c.expiryUnix(ttl), ts, ts); err != nil {
		return false, fmt.Errorf("queue: 写入 go_cache %s 失败: %w", key, err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("queue: 提交 go_cache 事务失败: %w", err)
	}
	return true, nil
}

// Increment 原子累加整数缓存（delta 可为负），返回累加后的值：
//   - key 不存在或已过期 → 从 0 起算，并使用传入 ttl；
//   - key 存在且未过期 → 累加并保留原 expires_at（等价 Redis INCRBY 不改 TTL）。
func (c *CacheStore) Increment(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return 0, errors.New("queue: 缓存 key 不能为空")
	}
	tx, err := c.db.MainWrite().BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("queue: 开启 go_cache 事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var (
		raw       []byte
		expiresAt int64
		exists    bool
	)
	err = tx.QueryRowContext(ctx, `SELECT value, expires_at FROM go_cache WHERE key = ?`, key).Scan(&raw, &expiresAt)
	switch {
	case err == nil:
		exists = true
	case errors.Is(err, sql.ErrNoRows):
		exists = false
	default:
		return 0, fmt.Errorf("queue: 查询 go_cache %s 失败: %w", key, err)
	}

	ts := storage.FormatJobTime(c.now())
	newValue := delta
	nextExpiry := c.expiryUnix(ttl)
	if exists && !c.isExpired(expiresAt) {
		current, parseErr := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
		if parseErr != nil {
			current = 0
		}
		newValue = current + delta
		nextExpiry = expiresAt
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO go_cache (key, value, expires_at, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET
			value = excluded.value,
			expires_at = excluded.expires_at,
			updated_at = excluded.updated_at`,
		key, []byte(strconv.FormatInt(newValue, 10)), nextExpiry, ts, ts); err != nil {
		return 0, fmt.Errorf("queue: 写入 go_cache %s 失败: %w", key, err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("queue: 提交 go_cache 事务失败: %w", err)
	}
	return newValue, nil
}

// Delete 删除缓存键（不存在不报错）。
func (c *CacheStore) Delete(ctx context.Context, key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return errors.New("queue: 缓存 key 不能为空")
	}
	if _, err := c.db.MainWrite().ExecContext(ctx, `DELETE FROM go_cache WHERE key = ?`, key); err != nil {
		return fmt.Errorf("queue: 删除 go_cache %s 失败: %w", key, err)
	}
	return nil
}

// Has 判断未过期的缓存键是否存在。
func (c *CacheStore) Has(ctx context.Context, key string) (bool, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return false, errors.New("queue: 缓存 key 不能为空")
	}
	_, _, exists, err := c.loadEntry(ctx, key)
	if err != nil {
		return false, err
	}
	return exists, nil
}

// PurgeExpired 删除已过期的缓存条目，返回删除条数（运维清理用）。
func (c *CacheStore) PurgeExpired(ctx context.Context) (int64, error) {
	res, err := c.db.MainWrite().ExecContext(ctx,
		`DELETE FROM go_cache WHERE expires_at > 0 AND expires_at <= ?`, c.now().Unix())
	if err != nil {
		return 0, fmt.Errorf("queue: 清理过期 go_cache 失败: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return n, nil
}
