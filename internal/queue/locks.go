package queue

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/p4ccu/bili-bak/internal/storage"
)

// 锁 key 常量与构造器：沿用旧版 Redis key 命名（规则 04 §1.4「Redis 依赖替换」），
// 统一落到主库 go_locks 表（key/owner/expires_at/acquired_at）。
const (
	LockPrefixSchedule         = "schedule:"            // 调度器 withoutOverlapping
	LockPrefixTranscode        = "locking:transcode:"   // 原 Redis 锁 locking:transcode:{cid} TTL 3600s
	LockPrefixDanmaku          = "danmaku_downloading:" // 原 Redis 锁 danmaku_downloading:{cid} 8h
	LockPrefixSubscription     = "subscription:lock:"   // 原 Redis 锁 subscription:lock:* 1200s
	LockPrefixJobDuplicate     = "job_duplicate_check:" // 原 Legacy 限流重复检查
	LockKeyProcessDownloadQ    = "process_download_queue:trigger"
	LockKeyRebuildVideosCache  = "video_list:rebuild_scheduled"
	LockKeyFavoriteVideoSaving = "favorite_video_saving"
	LockKeyUpdateAllVideosCn   = "locking:update_all_videos_cache"
)

// ScheduleLockKey 返回定时任务 withoutOverlapping 的锁 key（等价 Laravel schedule 事件锁）。
func ScheduleLockKey(taskKey string) string {
	return LockPrefixSchedule + strings.TrimSpace(taskKey)
}

// TranscodeLockKey 返回转码互斥锁 key（等价 Redis locking:transcode:{cid}，TTL 3600s）。
func TranscodeLockKey(cid int64) string {
	return LockPrefixTranscode + strconv.FormatInt(cid, 10)
}

// DanmakuLockKey 返回弹幕下载互斥锁 key（等价 Redis danmaku_downloading:{cid}，TTL 8h）。
func DanmakuLockKey(cid int64) string {
	return LockPrefixDanmaku + strconv.FormatInt(cid, 10)
}

// SubscriptionLockKey 返回订阅更新互斥锁 key（等价 Redis subscription:lock:*，TTL 1200s）。
func SubscriptionLockKey(subscriptionID int64) string {
	return LockPrefixSubscription + strconv.FormatInt(subscriptionID, 10)
}

// Lock 是一次成功获取的租约锁句柄。
type Lock struct {
	store     *LockStore
	Key       string
	Owner     string
	expiresAt time.Time
}

// ExpiresAt 返回当前租约到期时间。
func (l *Lock) ExpiresAt() time.Time {
	if l == nil {
		return time.Time{}
	}
	return l.expiresAt
}

// Renew 续期（仅持有者可续期）；返回是否续期成功（锁已被接管/释放时为 false）。
func (l *Lock) Renew(ctx context.Context, ttl time.Duration) (bool, error) {
	if l == nil || l.store == nil {
		return false, errors.New("queue: 锁句柄无效")
	}
	ok, err := l.store.Renew(ctx, l.Key, l.Owner, ttl)
	if err != nil || !ok {
		return ok, err
	}
	l.expiresAt = l.store.now().Add(ttl)
	return true, nil
}

// Release 释放锁（仅持有者可释放）；返回是否释放成功。
func (l *Lock) Release(ctx context.Context) (bool, error) {
	if l == nil || l.store == nil {
		return false, errors.New("queue: 锁句柄无效")
	}
	return l.store.Release(ctx, l.Key, l.Owner)
}

// LockStore 基于主库 go_locks 表实现租约锁（替代 Redis Cache::lock / withoutOverlapping）。
//   - Acquire：不存在或已过期（expires_at <= now）则写入新 owner 并返回 true；
//   - Renew/Release 必须匹配 owner（防止过期接管后原持有者误删）；
//   - expires_at 为 0 视为已过期（锁必须带 TTL）。
type LockStore struct {
	db         *storage.DBManager
	now        func() time.Time
	instanceID string
	seq        atomic.Uint64
}

// NewLockStore 构造租约锁仓库。
func NewLockStore(db *storage.DBManager) *LockStore {
	return &LockStore{db: db, now: time.Now, instanceID: newInstanceID()}
}

func newInstanceID() string {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return hex.EncodeToString(buf[:])
	}
	return strconv.FormatInt(time.Now().UnixNano(), 16)
}

// SetClock 注入时钟（测试用）。
func (s *LockStore) SetClock(now func() time.Time) {
	if now != nil {
		s.now = now
	}
}

func (s *LockStore) ownerToken() string {
	n := s.seq.Add(1)
	return fmt.Sprintf("%s-%d-%d", s.instanceID, os.Getpid(), n)
}

// Acquire 尝试获取租约锁（非阻塞）。返回 (锁句柄, 是否获取成功, error)。
// 已被未过期持有者占用时返回 (nil, false, nil)。
func (s *LockStore) Acquire(ctx context.Context, key string, ttl time.Duration) (*Lock, bool, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, false, errors.New("queue: 锁 key 不能为空")
	}
	if ttl <= 0 {
		return nil, false, errors.New("queue: 锁 TTL 必须大于 0")
	}
	now := s.now()
	nowUnix := now.Unix()
	expiresAt := now.Add(ttl).Unix()
	owner := s.ownerToken()

	res, err := s.db.MainWrite().ExecContext(ctx,
		`INSERT INTO go_locks (key, owner, expires_at, acquired_at)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET
			owner = excluded.owner,
			expires_at = excluded.expires_at,
			acquired_at = excluded.acquired_at
		 WHERE go_locks.expires_at <= ?`,
		key, owner, expiresAt, storage.FormatJobTime(now), nowUnix)
	if err != nil {
		return nil, false, fmt.Errorf("queue: 获取锁 %s 失败: %w", key, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, false, err
	}
	if affected == 0 {
		return nil, false, nil
	}
	return &Lock{store: s, Key: key, Owner: owner, expiresAt: now.Add(ttl)}, true, nil
}

// Renew 续期指定 owner 持有的锁；owner 不匹配或锁已过期被接管时返回 false。
func (s *LockStore) Renew(ctx context.Context, key, owner string, ttl time.Duration) (bool, error) {
	key = strings.TrimSpace(key)
	if key == "" || strings.TrimSpace(owner) == "" {
		return false, errors.New("queue: 锁 key 与 owner 不能为空")
	}
	if ttl <= 0 {
		return false, errors.New("queue: 锁 TTL 必须大于 0")
	}
	now := s.now()
	res, err := s.db.MainWrite().ExecContext(ctx,
		`UPDATE go_locks SET expires_at = ? WHERE key = ? AND owner = ? AND expires_at > ?`,
		now.Add(ttl).Unix(), key, owner, now.Unix())
	if err != nil {
		return false, fmt.Errorf("queue: 续期锁 %s 失败: %w", key, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// Release 释放指定 owner 持有的锁；owner 不匹配返回 false（不会误删他人锁）。
func (s *LockStore) Release(ctx context.Context, key, owner string) (bool, error) {
	key = strings.TrimSpace(key)
	if key == "" || strings.TrimSpace(owner) == "" {
		return false, errors.New("queue: 锁 key 与 owner 不能为空")
	}
	res, err := s.db.MainWrite().ExecContext(ctx,
		`DELETE FROM go_locks WHERE key = ? AND owner = ?`, key, owner)
	if err != nil {
		return false, fmt.Errorf("queue: 释放锁 %s 失败: %w", key, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// IsHeld 判断锁是否被未过期的持有者占用。
func (s *LockStore) IsHeld(ctx context.Context, key string) (bool, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return false, errors.New("queue: 锁 key 不能为空")
	}
	var expiresAt int64
	err := s.db.MainRead().QueryRowContext(ctx, `SELECT expires_at FROM go_locks WHERE key = ?`, key).Scan(&expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("queue: 查询锁 %s 失败: %w", key, err)
	}
	return expiresAt > s.now().Unix(), nil
}

// RunExclusive 尝试持锁执行 fn：未获取到锁时跳过并返回 (false, nil)；执行后自动释放锁。
// 用于 withoutOverlapping / 防并发触发（如 process_download_queue:trigger）。
func (s *LockStore) RunExclusive(ctx context.Context, key string, ttl time.Duration, fn func(context.Context) error) (bool, error) {
	lock, ok, err := s.Acquire(ctx, key, ttl)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	runCtx := ctx
	if runCtx == nil {
		runCtx = context.Background()
	}
	defer func() {
		_, _ = lock.Release(context.WithoutCancel(runCtx))
	}()
	if err := fn(runCtx); err != nil {
		return true, err
	}
	return true, nil
}
