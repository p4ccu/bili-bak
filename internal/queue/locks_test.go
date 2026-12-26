package queue

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestLockAcquireMutexAndRelease(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	store := NewLockStore(env.DB)
	clock := newFakeClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	store.SetClock(clock.Now)

	lock, ok, err := store.Acquire(ctx, "locking:transcode:123", 30*time.Second)
	if err != nil || !ok {
		t.Fatalf("首次 Acquire 失败: ok=%v err=%v", ok, err)
	}
	if lock.Key != "locking:transcode:123" || lock.Owner == "" {
		t.Errorf("锁句柄异常: %+v", lock)
	}
	if !lock.ExpiresAt().Equal(clock.Now().Add(30 * time.Second)) {
		t.Errorf("ExpiresAt = %s, want %s", lock.ExpiresAt(), clock.Now().Add(30*time.Second))
	}

	// 第二个持锁者必须失败（互斥）。
	lock2, ok, err := store.Acquire(ctx, "locking:transcode:123", 30*time.Second)
	if err != nil {
		t.Fatalf("二次 Acquire 错误: %v", err)
	}
	if ok || lock2 != nil {
		t.Fatalf("锁未释放前不应再次获取成功: %+v", lock2)
	}
	if held, err := store.IsHeld(ctx, "locking:transcode:123"); err != nil || !held {
		t.Errorf("IsHeld = %v (err=%v), want true", held, err)
	}

	// 释放后可以重新获取。
	released, err := lock.Release(ctx)
	if err != nil || !released {
		t.Fatalf("Release 失败: released=%v err=%v", released, err)
	}
	again, ok, err := store.Acquire(ctx, "locking:transcode:123", 30*time.Second)
	if err != nil || !ok {
		t.Fatalf("释放后 Acquire 应成功: ok=%v err=%v", ok, err)
	}
	if again.Owner == lock.Owner {
		t.Error("每次获取应生成新的 owner token")
	}
	if held, err := store.IsHeld(ctx, "locking:transcode:123"); err != nil || !held {
		t.Errorf("IsHeld = %v (err=%v), want true", held, err)
	}
}

func TestLockExpiredTakeover(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	store := NewLockStore(env.DB)
	clock := newFakeClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	store.SetClock(clock.Now)

	first, ok, err := store.Acquire(ctx, "danmaku_downloading:456", 10*time.Second)
	if err != nil || !ok {
		t.Fatalf("首次 Acquire 失败: ok=%v err=%v", ok, err)
	}

	// 未到期前不可接管。
	clock.Advance(9 * time.Second)
	if _, ok, _ := store.Acquire(ctx, "danmaku_downloading:456", 10*time.Second); ok {
		t.Fatal("未到期不应被接管")
	}

	// 到期后可被接管（过期自动接管）。
	clock.Advance(2 * time.Second)
	second, ok, err := store.Acquire(ctx, "danmaku_downloading:456", 10*time.Second)
	if err != nil || !ok {
		t.Fatalf("过期后 Acquire 应成功: ok=%v err=%v", ok, err)
	}
	if second.Owner == first.Owner {
		t.Error("接管后 owner 必须变化")
	}

	// 原持有者不能续期或释放新持有者的锁。
	if renewed, err := first.Renew(ctx, 10*time.Second); err != nil || renewed {
		t.Errorf("被接管后原持有者 Renew = %v (err=%v), want false", renewed, err)
	}
	if released, err := first.Release(ctx); err != nil || released {
		t.Errorf("被接管后原持有者 Release = %v (err=%v), want false", released, err)
	}
	if held, err := store.IsHeld(ctx, "danmaku_downloading:456"); err != nil || !held {
		t.Errorf("IsHeld = %v (err=%v), want true（新持有者仍持锁）", held, err)
	}
	if released, err := second.Release(ctx); err != nil || !released {
		t.Errorf("新持有者 Release = %v (err=%v), want true", released, err)
	}
}

func TestLockRenewExtendsExpiry(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	store := NewLockStore(env.DB)
	clock := newFakeClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	store.SetClock(clock.Now)

	lock, ok, err := store.Acquire(ctx, "subscription:lock:9", 10*time.Second)
	if err != nil || !ok {
		t.Fatalf("Acquire 失败: ok=%v err=%v", ok, err)
	}
	clock.Advance(8 * time.Second)
	renewed, err := lock.Renew(ctx, 20*time.Second)
	if err != nil || !renewed {
		t.Fatalf("Renew 失败: renewed=%v err=%v", renewed, err)
	}
	if !lock.ExpiresAt().Equal(clock.Now().Add(20 * time.Second)) {
		t.Errorf("续期后 ExpiresAt = %s, want %s", lock.ExpiresAt(), clock.Now().Add(20*time.Second))
	}
	// 原 10s 到期点已过，但续期后仍应持锁。
	clock.Advance(12 * time.Second)
	if held, err := store.IsHeld(ctx, "subscription:lock:9"); err != nil || !held {
		t.Errorf("续期后 IsHeld = %v (err=%v), want true", held, err)
	}
	// 直接以错误 owner 调用 Renew/Release 均失败。
	if ok, err := store.Renew(ctx, "subscription:lock:9", "intruder", time.Minute); err != nil || ok {
		t.Errorf("错误 owner Renew = %v (err=%v), want false", ok, err)
	}
	if ok, err := store.Release(ctx, "subscription:lock:9", "intruder"); err != nil || ok {
		t.Errorf("错误 owner Release = %v (err=%v), want false", ok, err)
	}
}

func TestLockValidationAndRunExclusive(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	store := NewLockStore(env.DB)

	if _, _, err := store.Acquire(ctx, "  ", time.Second); err == nil {
		t.Error("空 key 应报错")
	}
	if _, _, err := store.Acquire(ctx, "k", 0); err == nil {
		t.Error("ttl<=0 应报错")
	}
	if _, err := store.Renew(ctx, "k", "o", 0); err == nil {
		t.Error("Renew ttl<=0 应报错")
	}
	if _, err := store.Release(ctx, "", ""); err == nil {
		t.Error("Release 空参数应报错")
	}
	if _, err := store.IsHeld(ctx, ""); err == nil {
		t.Error("IsHeld 空 key 应报错")
	}

	ran := 0
	ok, err := store.RunExclusive(ctx, "process_download_queue:trigger", 5*time.Second, func(ctx context.Context) error {
		ran++
		return nil
	})
	if err != nil || !ok {
		t.Fatalf("RunExclusive 首次应执行: ok=%v err=%v", ok, err)
	}
	if ran != 1 {
		t.Errorf("执行次数 = %d, want 1", ran)
	}
	// 执行结束后自动释放，可再次执行（fn 返回的错误原样返回）。
	ok, err = store.RunExclusive(ctx, "process_download_queue:trigger", 5*time.Second, func(ctx context.Context) error {
		ran++
		return errors.New("boom")
	})
	if !ok || err == nil || err.Error() != "boom" {
		t.Fatalf("RunExclusive 再次执行 = (ok=%v,err=%v), want (true,boom)", ok, err)
	}
	if ran != 2 {
		t.Errorf("执行次数 = %d, want 2", ran)
	}

	// 外部持锁时 RunExclusive 跳过（不执行 fn）。
	lock, ok, err := store.Acquire(ctx, "video_list:rebuild_scheduled", 5*time.Second)
	if err != nil || !ok {
		t.Fatalf("外部持锁失败: %v", err)
	}
	defer func() { _, _ = lock.Release(ctx) }()
	skippedRan := false
	ok, err = store.RunExclusive(ctx, "video_list:rebuild_scheduled", 5*time.Second, func(ctx context.Context) error {
		skippedRan = true
		return nil
	})
	if err != nil || ok || skippedRan {
		t.Errorf("持锁期间 RunExclusive 应跳过: ok=%v err=%v ran=%v", ok, err, skippedRan)
	}
}

func TestLockKeyBuilders(t *testing.T) {
	cases := []struct {
		got  string
		want string
	}{
		{ScheduleLockKey("database_vacuum"), "schedule:database_vacuum"},
		{ScheduleLockKey(" update_fav "), "schedule:update_fav"},
		{TranscodeLockKey(101), "locking:transcode:101"},
		{DanmakuLockKey(202), "danmaku_downloading:202"},
		{SubscriptionLockKey(303), "subscription:lock:303"},
		{LockKeyProcessDownloadQ, "process_download_queue:trigger"},
		{LockKeyRebuildVideosCache, "video_list:rebuild_scheduled"},
		{LockKeyFavoriteVideoSaving, "favorite_video_saving"},
		{LockKeyUpdateAllVideosCn, "locking:update_all_videos_cache"},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("锁 key = %q, want %q", tc.got, tc.want)
		}
	}
}
