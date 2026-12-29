package queue

import (
	"context"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/storage"
)

func TestCacheSetGetTTLAndExpiry(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	cache := NewCacheStore(env.DB)
	clock := newFakeClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	cache.SetClock(clock.Now)

	if err := cache.SetString(ctx, CacheKeyVideoListV2, `{"v":1}`, time.Hour); err != nil {
		t.Fatalf("SetString 失败: %v", err)
	}
	got, ok, err := cache.GetString(ctx, CacheKeyVideoListV2)
	if err != nil || !ok || got != `{"v":1}` {
		t.Fatalf("GetString = (%q,%v,%v), want ({\"v\":1},true,nil)", got, ok, err)
	}
	if has, err := cache.Has(ctx, CacheKeyVideoListV2); err != nil || !has {
		t.Errorf("Has = %v (err=%v), want true", has, err)
	}

	// 过期前仍可读。
	clock.Advance(59 * time.Minute)
	if _, ok, _ := cache.GetString(ctx, CacheKeyVideoListV2); !ok {
		t.Error("TTL 内应可读")
	}
	// 到期后视为不存在。
	clock.Advance(2 * time.Minute)
	if v, ok, err := cache.GetString(ctx, CacheKeyVideoListV2); err != nil || ok || v != "" {
		t.Errorf("过期后 GetString = (%q,%v,%v), want 空/false/nil", v, ok, err)
	}
	if has, _ := cache.Has(ctx, CacheKeyVideoListV2); has {
		t.Error("过期后 Has 应为 false")
	}

	// 无 TTL（0）永不过期。
	if err := cache.SetString(ctx, "forever", "x", 0); err != nil {
		t.Fatalf("SetString 无 TTL 失败: %v", err)
	}
	clock.Advance(365 * 24 * time.Hour)
	if v, ok, _ := cache.GetString(ctx, "forever"); !ok || v != "x" {
		t.Errorf("无 TTL 键应永不过期: %q %v", v, ok)
	}
}

func TestCacheInt64CompatWithPhase2SystemRepo(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	cache := NewCacheStore(env.DB)
	clock := newFakeClock(time.Now())
	cache.SetClock(clock.Now)

	if err := cache.SetInt64(ctx, CacheKeyStatVideosSize, 2048, time.Hour); err != nil {
		t.Fatalf("SetInt64 失败: %v", err)
	}
	// Phase 2 的 SystemRepo 必须能读到同一份数据（十进制文本 value + expires_at）。
	sysRepo := storage.NewSystemRepo(env.DB)
	got, ok, err := sysRepo.ReadCacheInt64(ctx, CacheKeyStatVideosSize)
	if err != nil || !ok || got != 2048 {
		t.Fatalf("SystemRepo.ReadCacheInt64 = (%d,%v,%v), want (2048,true,nil)", got, ok, err)
	}
	// 反之，Phase 2 写入的缓存值也应被 CacheStore 读到。
	if err := sysRepo.WriteCacheInt64(ctx, CacheKeyStatImagesSize, 4096); err != nil {
		t.Fatalf("SystemRepo.WriteCacheInt64 失败: %v", err)
	}
	gotN, ok, err := cache.GetInt64(ctx, CacheKeyStatImagesSize)
	if err != nil || !ok || gotN != 4096 {
		t.Errorf("CacheStore.GetInt64 = (%d,%v,%v), want (4096,true,nil)", gotN, ok, err)
	}

	// 非整数内容 GetInt64 返回 ok=false。
	if err := cache.SetString(ctx, "weird", "abc", 0); err != nil {
		t.Fatalf("SetString 失败: %v", err)
	}
	if _, ok, err := cache.GetInt64(ctx, "weird"); err != nil || ok {
		t.Errorf("非法整数内容 GetInt64 应为 ok=false: ok=%v err=%v", ok, err)
	}
}

func TestCacheIncrement(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	cache := NewCacheStore(env.DB)
	clock := newFakeClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	cache.SetClock(clock.Now)

	// 不存在时从 0 起算并使用传入 TTL。
	got, err := cache.Increment(ctx, CacheKeyStatVideosSize, 1024, time.Hour)
	if err != nil || got != 1024 {
		t.Fatalf("Increment(缺失) = (%d,%v), want (1024,nil)", got, err)
	}
	var expiresAt int64
	if err := env.DB.MainRead().QueryRow(`SELECT expires_at FROM go_cache WHERE key = ?`, CacheKeyStatVideosSize).Scan(&expiresAt); err != nil {
		t.Fatalf("读取 expires_at 失败: %v", err)
	}
	wantExpiry := clock.Now().Add(time.Hour).Unix()
	if expiresAt != wantExpiry {
		t.Errorf("expires_at = %d, want %d", expiresAt, wantExpiry)
	}

	// 已存在时累加并保留原 TTL（即使传入不同 ttl）。
	clock.Advance(30 * time.Minute)
	got, err = cache.Increment(ctx, CacheKeyStatVideosSize, 512, 10*time.Minute)
	if err != nil || got != 1536 {
		t.Fatalf("Increment(累加) = (%d,%v), want (1536,nil)", got, err)
	}
	if err := env.DB.MainRead().QueryRow(`SELECT expires_at FROM go_cache WHERE key = ?`, CacheKeyStatVideosSize).Scan(&expiresAt); err != nil {
		t.Fatalf("读取 expires_at 失败: %v", err)
	}
	if expiresAt != wantExpiry {
		t.Errorf("累加后 expires_at = %d, want 原值 %d", expiresAt, wantExpiry)
	}

	// 负增量。
	got, err = cache.Increment(ctx, CacheKeyStatVideosSize, -536, 0)
	if err != nil || got != 1000 {
		t.Fatalf("Increment(负增量) = (%d,%v), want (1000,nil)", got, err)
	}

	// 过期后重新从 0 起算并使用新 TTL。
	clock.Advance(2 * time.Hour)
	got, err = cache.Increment(ctx, CacheKeyStatVideosSize, 7, 5*time.Minute)
	if err != nil || got != 7 {
		t.Fatalf("Increment(过期重置) = (%d,%v), want (7,nil)", got, err)
	}
	if err := env.DB.MainRead().QueryRow(`SELECT expires_at FROM go_cache WHERE key = ?`, CacheKeyStatVideosSize).Scan(&expiresAt); err != nil {
		t.Fatalf("读取 expires_at 失败: %v", err)
	}
	if expiresAt != clock.Now().Add(5*time.Minute).Unix() {
		t.Errorf("过期重置后 expires_at = %d, want %d", expiresAt, clock.Now().Add(5*time.Minute).Unix())
	}

	if _, err := cache.Increment(ctx, "", 1, 0); err == nil {
		t.Error("空 key 应报错")
	}
}

func TestCacheSetNXAndPurgeExpired(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	cache := NewCacheStore(env.DB)
	clock := newFakeClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	cache.SetClock(clock.Now)

	// 首次写入成功（cookie 过期通知 24h 去重）。
	ok, err := cache.SetNX(ctx, CacheKeyCookieExpiredNotified, []byte("1"), 24*time.Hour)
	if err != nil || !ok {
		t.Fatalf("SetNX 首次 = (%v,%v), want (true,nil)", ok, err)
	}
	ok, err = cache.SetNX(ctx, CacheKeyCookieExpiredNotified, []byte("1"), 24*time.Hour)
	if err != nil || ok {
		t.Fatalf("SetNX 重复 = (%v,%v), want (false,nil)", ok, err)
	}
	clock.Advance(25 * time.Hour)
	ok, err = cache.SetNX(ctx, CacheKeyCookieExpiredNotified, []byte("1"), 24*time.Hour)
	if err != nil || !ok {
		t.Fatalf("SetNX 过期后可重入 = (%v,%v), want (true,nil)", ok, err)
	}

	// PurgeExpired 只删除过期条目。
	if err := cache.SetString(ctx, "short", "x", 10*time.Minute); err != nil {
		t.Fatalf("SetString 失败: %v", err)
	}
	if err := cache.SetString(ctx, "keep", "y", 0); err != nil {
		t.Fatalf("SetString 无 TTL 失败: %v", err)
	}
	clock.Advance(time.Hour)
	removed, err := cache.PurgeExpired(ctx)
	if err != nil {
		t.Fatalf("PurgeExpired 失败: %v", err)
	}
	if removed < 1 {
		t.Errorf("PurgeExpired 删除数 = %d, want >=1", removed)
	}
	if has, _ := cache.Has(ctx, "short"); has {
		t.Error("过期短 TTL 键应被清理")
	}
	if has, _ := cache.Has(ctx, "keep"); !has {
		t.Error("无 TTL 键不应被清理")
	}
	if has, _ := cache.Has(ctx, CacheKeyCookieExpiredNotified); !has {
		t.Error("24h 键此时仍在 TTL 内，不应被清理")
	}
}

func TestCacheJSONAndDelete(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	cache := NewCacheStore(env.DB)

	type sample struct {
		ETag  string `json:"etag"`
		Count int    `json:"count"`
	}
	if err := cache.SetJSON(ctx, CachePrefixDanmakuConv+"1", sample{ETag: "abc", Count: 3}, time.Hour); err != nil {
		t.Fatalf("SetJSON 失败: %v", err)
	}
	var got sample
	ok, err := cache.GetJSON(ctx, CachePrefixDanmakuConv+"1", &got)
	if err != nil || !ok || got.ETag != "abc" || got.Count != 3 {
		t.Fatalf("GetJSON = (%+v,%v,%v)", got, ok, err)
	}
	if ok, err := cache.GetJSON(ctx, "missing", &got); err != nil || ok {
		t.Errorf("缺失键 GetJSON = (%v,%v), want (false,nil)", ok, err)
	}

	if err := cache.Delete(ctx, CachePrefixDanmakuConv+"1"); err != nil {
		t.Fatalf("Delete 失败: %v", err)
	}
	if has, _ := cache.Has(ctx, CachePrefixDanmakuConv+"1"); has {
		t.Error("Delete 后不应存在")
	}
	if err := cache.Delete(ctx, CachePrefixDanmakuConv+"1"); err != nil {
		t.Errorf("Delete 不存在的键不应报错: %v", err)
	}

	// 参数校验。
	if err := cache.Set(ctx, "", []byte("x"), 0); err == nil {
		t.Error("Set 空 key 应报错")
	}
	if _, _, err := cache.Get(ctx, ""); err == nil {
		t.Error("Get 空 key 应报错")
	}
	if _, err := cache.SetNX(ctx, " ", []byte("x"), 0); err == nil {
		t.Error("SetNX 空 key 应报错")
	}
	if err := cache.Delete(ctx, ""); err == nil {
		t.Error("Delete 空 key 应报错")
	}
	if _, err := cache.Has(ctx, ""); err == nil {
		t.Error("Has 空 key 应报错")
	}
}

// 回归：系统统计缓存失效世代单调递增（写操作通知读取方，仅原子计数不再触发大表 COUNT）。
func TestInvalidateSystemStatsBumpsGeneration(t *testing.T) {
	before := SystemStatsGeneration()
	InvalidateSystemStats()
	InvalidateSystemStats()
	after := SystemStatsGeneration()
	if after < before+2 {
		t.Fatalf("SystemStatsGeneration = %d, want >= %d", after, before+2)
	}
}
