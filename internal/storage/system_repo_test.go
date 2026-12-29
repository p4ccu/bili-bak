package storage

import (
	"context"
	"os"
	"testing"
	"time"
)

func systemTestRepo(t *testing.T, split bool) (*SystemRepo, *DBManager) {
	t.Helper()
	env := prepareSample(t, split)
	db := openTestManager(t, env)
	if err := db.EnsureOperationalTables(context.Background()); err != nil {
		t.Fatalf("EnsureOperationalTables: %v", err)
	}
	return NewSystemRepo(db), db
}

func TestSystemRepoCountsDualAndSingleDBRouting(t *testing.T) {
	ctx := context.Background()
	const (
		wantFavs    = int64(43)
		wantVideos  = int64(200)
		wantParts   = int64(255)
		wantDanmaku = int64(21849)
	)
	// 双库：评论/表情来自 comments.sqlite，主库遗留旧表不参与统计。
	repo, db := systemTestRepo(t, true)
	counts, err := repo.Counts(ctx)
	if err != nil {
		t.Fatalf("dual Counts: %v", err)
	}
	if counts.FavoriteLists != wantFavs || counts.Videos != wantVideos || counts.VideoParts != wantParts || counts.Danmaku != wantDanmaku {
		t.Fatalf("dual main counts = %+v", counts)
	}
	if counts.Comments != 11808 || counts.Emotes != 3000 {
		t.Fatalf("dual comment counts = %d/%d, want 11808/3000", counts.Comments, counts.Emotes)
	}
	// 主库旧评论表写入异常数据，不应影响拆分激活后的统计。
	if _, err := db.MainWrite().ExecContext(ctx,
		`INSERT INTO comments (video_id, rpid, oid, mid, uname, avatar, content, like, root, parent, ctime, created_at, updated_at, is_top)
		 VALUES (116164537687686, 990000001, 1, 1, 'legacy', '', 'legacy comment', 0, 0, 0, '2024-01-01 00:00:00', '2024-01-01 00:00:00', '2024-01-01 00:00:00', 0)`); err != nil {
		t.Fatalf("insert main legacy comment: %v", err)
	}
	if _, err := db.MainWrite().ExecContext(ctx,
		`INSERT INTO emotes (url_hash, filename, text, created_at, updated_at) VALUES ('legacy-hash', 'legacy.webp', '[legacy]', '2024-01-01 00:00:00', '2024-01-01 00:00:00')`); err != nil {
		t.Fatalf("insert main legacy emote: %v", err)
	}
	counts, err = repo.Counts(ctx)
	if err != nil {
		t.Fatalf("dual Counts after legacy inserts: %v", err)
	}
	if counts.Comments != 11808 || counts.Emotes != 3000 {
		t.Fatalf("拆分激活后不应读取主库旧评论/表情: %+v", counts)
	}

	// 单库：无 marker 时评论/表情回落主库；旧表新增行应被统计到。
	singleRepo, singleDB := systemTestRepo(t, false)
	if _, err := singleDB.MainWrite().ExecContext(ctx,
		`INSERT INTO comments (video_id, rpid, oid, mid, uname, avatar, content, like, root, parent, ctime, created_at, updated_at, is_top)
		 VALUES (116164537687686, 990000001, 1, 1, 'single', '', 'single comment', 0, 0, 0, '2024-01-01 00:00:00', '2024-01-01 00:00:00', '2024-01-01 00:00:00', 0)`); err != nil {
		t.Fatalf("insert single comment: %v", err)
	}
	if _, err := singleDB.MainWrite().ExecContext(ctx,
		`INSERT INTO emotes (url_hash, filename, text, created_at, updated_at) VALUES ('single-hash', 'single.webp', '[single]', '2024-01-01 00:00:00', '2024-01-01 00:00:00')`); err != nil {
		t.Fatalf("insert single emote: %v", err)
	}
	// 软删视频不计入 videos（软删逻辑与 PHP SoftDeletes 一致）。
	if _, err := singleDB.MainWrite().ExecContext(ctx,
		`INSERT INTO videos (id, link, title, intro, cover, bvid, pubtime, attr, invalid, frozen, cache_image, page,
			created_at, updated_at, video_downloaded_num, duration, type, audio_downloaded_num, view, deleted_at)
		 VALUES (990000002, 'l', 'deleted', '', '', 'BV1DELETED', '2024-01-01 00:00:00', 0, 0, 0, '', 1,
			'2024-01-01 00:00:00', '2024-01-01 00:00:00', 0, 1, 2, 0, 0, '2024-01-02 00:00:00')`); err != nil {
		t.Fatalf("insert deleted video: %v", err)
	}
	single, err := singleRepo.Counts(ctx)
	if err != nil {
		t.Fatalf("single Counts: %v", err)
	}
	if single.FavoriteLists != wantFavs || single.Videos != wantVideos || single.VideoParts != wantParts || single.Danmaku != wantDanmaku {
		t.Fatalf("single main counts = %+v", single)
	}
	if single.Comments != 1 || single.Emotes != 1 {
		t.Fatalf("单库应统计主库旧评论/表情: %+v", single)
	}
}

func TestSystemRepoSqliteVersionAndLiveDatabaseSize(t *testing.T) {
	repo, _ := systemTestRepo(t, false)
	ctx := context.Background()
	version, err := repo.SQLiteVersion(ctx)
	if err != nil || version == "" {
		t.Fatalf("SQLiteVersion = (%q,%v), want 非空", version, err)
	}
	// 进程级一次性缓存：已缓存后即使 ctx 取消也不再查库（仍返回同一版本）。
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	cachedVersion, err := repo.SQLiteVersion(canceled)
	if err != nil || cachedVersion != version {
		t.Fatalf("SQLiteVersion(cached) = (%q,%v), want (%q,nil)", cachedVersion, err, version)
	}
	size, ok := repo.LiveDatabaseSize(ctx)
	if !ok || size <= 0 {
		t.Fatalf("LiveDatabaseSize = (%d,%v), want >0/true", size, ok)
	}
}

// 回归：stat_db_size 必须按 main + comments 实际文件大小之和计算（与定时任务 calculateSystemStats 口径一致）。
func TestSystemRepoLiveDatabaseSizeSumsMainAndComments(t *testing.T) {
	env := prepareSample(t, true)
	db := openTestManager(t, env)
	repo := NewSystemRepo(db)

	mainInfo, err := os.Stat(env.mainPath)
	if err != nil {
		t.Fatalf("stat main: %v", err)
	}
	commentsInfo, err := os.Stat(env.commentsPath)
	if err != nil {
		t.Fatalf("stat comments: %v", err)
	}
	size, ok := repo.LiveDatabaseSize(context.Background())
	if !ok {
		t.Fatal("LiveDatabaseSize ok=false")
	}
	if want := mainInfo.Size() + commentsInfo.Size(); size != want {
		t.Fatalf("LiveDatabaseSize = %d, want %d（main+comments 文件大小之和）", size, want)
	}
}

// 回归：go_cache 批量读写（单事务 + 统一 TTL），并区分「尊重过期」与「忽略过期」两种读取语义。
func TestSystemRepoBatchCacheReadWriteAndTTL(t *testing.T) {
	repo, db := systemTestRepo(t, false)
	ctx := context.Background()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, DefaultLocation())
	repo.SetClock(func() time.Time { return now })

	if err := repo.WriteCacheInt64BatchWithTTL(ctx, nil, time.Minute); err != nil {
		t.Fatalf("空 map 批量写应无操作: %v", err)
	}
	if err := repo.WriteCacheInt64BatchWithTTL(ctx, map[string]int64{"a": 1, "b": 2, "c": 3}, 10*time.Second); err != nil {
		t.Fatalf("WriteCacheInt64BatchWithTTL: %v", err)
	}
	var expiresAt int64
	if err := db.MainRead().QueryRowContext(ctx, `SELECT expires_at FROM go_cache WHERE key='a'`).Scan(&expiresAt); err != nil {
		t.Fatalf("读取 expires_at 失败: %v", err)
	}
	if want := now.Add(10 * time.Second).Unix(); expiresAt != want {
		t.Fatalf("批量写 expires_at = %d, want %d", expiresAt, want)
	}

	got, err := repo.ReadCacheInt64Batch(ctx, []string{"a", "b", "c", "missing", "a"})
	if err != nil {
		t.Fatalf("ReadCacheInt64Batch: %v", err)
	}
	if len(got) != 3 || got["a"] != 1 || got["b"] != 2 || got["c"] != 3 {
		t.Fatalf("批量读结果 = %+v, want a=1 b=2 c=3", got)
	}
	if _, ok := got["missing"]; ok {
		t.Error("不存在的 key 不应出现在结果中")
	}

	// 过期后：ReadCacheInt64Batch 视为缺失；ReadCacheInt64AnyBatch 仍返回旧值（冷启动展示用）。
	now = now.Add(11 * time.Second)
	fresh, err := repo.ReadCacheInt64Batch(ctx, []string{"a", "b"})
	if err != nil {
		t.Fatalf("ReadCacheInt64Batch(expired): %v", err)
	}
	if len(fresh) != 0 {
		t.Fatalf("过期后批量读应返回空, got %+v", fresh)
	}
	anyValues, err := repo.ReadCacheInt64AnyBatch(ctx, []string{"a", "b"})
	if err != nil {
		t.Fatalf("ReadCacheInt64AnyBatch: %v", err)
	}
	if anyValues["a"] != 1 || anyValues["b"] != 2 {
		t.Fatalf("忽略过期的批量读 = %+v, want a=1 b=2", anyValues)
	}

	// ttl<=0 → expires_at=0（永不过期），且能覆盖已有值。
	if err := repo.WriteCacheInt64BatchWithTTL(ctx, map[string]int64{"a": 42}, 0); err != nil {
		t.Fatalf("WriteCacheInt64BatchWithTTL(ttl=0): %v", err)
	}
	if err := db.MainRead().QueryRowContext(ctx, `SELECT expires_at FROM go_cache WHERE key='a'`).Scan(&expiresAt); err != nil {
		t.Fatal(err)
	}
	if expiresAt != 0 {
		t.Fatalf("ttl<=0 时 expires_at = %d, want 0", expiresAt)
	}
	if v, ok, err := repo.ReadCacheInt64(ctx, "a"); err != nil || !ok || v != 42 {
		t.Fatalf("覆盖后 ReadCacheInt64(a) = (%d,%v,%v), want 42", v, ok, err)
	}
}

func TestSystemRepoOptionsQueueStatsAndCacheTTL(t *testing.T) {
	repo, db := systemTestRepo(t, false)
	ctx := context.Background()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, DefaultLocation())
	repo.SetClock(func() time.Time { return now })

	// 收藏夹/订阅下拉：空白名称回落 Unknown。
	if _, err := db.MainWrite().ExecContext(ctx,
		`INSERT INTO favorite_lists (id, title, cover, ctime, mtime, media_count, cache_image, created_at, updated_at, sort_order)
		 VALUES (990001, '   ', '', '2024-01-01 00:00:00', '2024-01-01 00:00:00', 0, '', '2024-01-01 00:00:00', '2024-01-01 00:00:00', 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.MainWrite().ExecContext(ctx,
		`INSERT INTO subscriptions (id, type, mid, name, url, cover, description, total, status, created_at, updated_at, cache_image, sort_order)
		 VALUES (990002, 'up', '1', '  ', '', '', '', '0', 1, '2024-01-01 00:00:00', '2024-01-01 00:00:00', '', 0)`); err != nil {
		t.Fatal(err)
	}
	favs, err := repo.ListFavoriteOptions(ctx)
	if err != nil || len(favs) != 44 {
		t.Fatalf("ListFavoriteOptions len=%d err=%v, want 44", len(favs), err)
	}
	foundUnknownFav := false
	for _, f := range favs {
		if f.ID == 990001 && f.Name == "Unknown" {
			foundUnknownFav = true
		}
	}
	if !foundUnknownFav {
		t.Fatalf("空白收藏夹标题应回落 Unknown: %+v", favs[:3])
	}
	subs, err := repo.ListSubscriptionOptions(ctx)
	if err != nil || len(subs) != 24 {
		t.Fatalf("ListSubscriptionOptions len=%d err=%v, want 24", len(subs), err)
	}
	foundUnknownSub := false
	for _, s := range subs {
		if s.ID == 990002 && s.Name == "Unknown" {
			foundUnknownSub = true
		}
	}
	if !foundUnknownSub {
		t.Fatalf("空白订阅名称应回落 Unknown: %+v", subs[:3])
	}
}

func TestSystemRepoQueueStatsAndCache(t *testing.T) {
	repo, db := systemTestRepo(t, false)
	ctx := context.Background()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, DefaultLocation())
	repo.SetClock(func() time.Time { return now })

	if _, err := db.MainWrite().ExecContext(ctx, `DELETE FROM go_jobs`); err != nil {
		t.Fatal(err)
	}
	if err := repo.EnqueueJob(ctx, "default", "job_a", map[string]any{"x": 1}, 2); err != nil {
		t.Fatalf("EnqueueJob: %v", err)
	}
	if err := repo.EnqueueJob(ctx, "default", "job_b", nil, 0); err != nil {
		t.Fatalf("EnqueueJob nil payload: %v", err)
	}
	tx, err := db.MainWrite().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 500; i++ {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO go_jobs (queue, job_type, payload, unique_key, status, attempts, max_attempts, run_at, created_at, updated_at)
			 VALUES ('default', 'job_a', '{}', NULL, 'pending', 0, 1, '2026-01-02 03:00:00', '2026-01-02 03:00:00', '2026-01-02 03:00:00')`); err != nil {
			_ = tx.Rollback()
			t.Fatal(err)
		}
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO go_jobs (queue, job_type, payload, unique_key, status, attempts, max_attempts, run_at, created_at, updated_at)
		 VALUES ('default', 'job_b', '{}', NULL, 'running', 0, 1, '2026-01-02 03:00:00', '2026-01-02 03:00:00', '2026-01-02 03:00:00')`); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	total, sampled, items, err := repo.GoJobQueueStats(ctx, "default")
	if err != nil {
		t.Fatalf("GoJobQueueStats: %v", err)
	}
	if total != 502 || sampled != 500 {
		t.Fatalf("total=%d sampled=%d, want 502/500", total, sampled)
	}
	byName := map[string]int64{}
	for _, it := range items {
		byName[it.Name] = it.Count
	}
	if byName["job_a"] != 501 || byName["job_b"] != 1 {
		t.Fatalf("queue items = %+v, want job_a=501 job_b=1", items)
	}

	if err := repo.EnqueueJob(ctx, "", "job_a", nil, 1); err == nil {
		t.Fatal("空 queue 应报错")
	}
	if err := repo.EnqueueJob(ctx, "default", "", nil, 1); err == nil {
		t.Fatal("空 job_type 应报错")
	}
	if err := repo.EnqueueJob(ctx, "default", "bad", make(chan int), 1); err == nil {
		t.Fatal("不可 JSON 编码 payload 应报错")
	}
	if err := repo.EnqueueJob(ctx, "default", "job_nil", nil, -1); err != nil {
		t.Fatalf("EnqueueJob maxAttempts<1: %v", err)
	}
	var payload, status, runAt string
	var maxAttempts int
	if err := db.MainRead().QueryRowContext(ctx,
		`SELECT payload, status, max_attempts, run_at FROM go_jobs WHERE job_type='job_nil' ORDER BY id DESC LIMIT 1`).
		Scan(&payload, &status, &maxAttempts, &runAt); err != nil {
		t.Fatal(err)
	}
	if payload != "{}" || status != "pending" || maxAttempts != 1 || runAt == "" {
		t.Fatalf("job_nil row payload=%q status=%q max=%d run_at=%q", payload, status, maxAttempts, runAt)
	}
	var firstPayload string
	if err := db.MainRead().QueryRowContext(ctx,
		`SELECT payload FROM go_jobs WHERE job_type='job_a' ORDER BY id ASC LIMIT 1`).Scan(&firstPayload); err != nil {
		t.Fatal(err)
	}
	if firstPayload != `{"x":1}` {
		t.Fatalf("job_a payload=%q want {\"x\":1}", firstPayload)
	}
}

func TestSystemRepoCacheInt64TTLAndInvalid(t *testing.T) {
	repo, db := systemTestRepo(t, false)
	ctx := context.Background()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, DefaultLocation())
	repo.SetClock(func() time.Time { return now })
	if _, ok, err := repo.ReadCacheInt64(ctx, "missing"); err != nil || ok {
		t.Fatalf("ReadCacheInt64 missing ok=%v err=%v", ok, err)
	}
	if err := repo.WriteCacheInt64(ctx, "plain", -42); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := repo.ReadCacheInt64(ctx, "plain"); err != nil || !ok || v != -42 {
		t.Fatalf("ReadCacheInt64 plain=(%d,%v,%v)", v, ok, err)
	}
	if err := repo.WriteCacheInt64WithTTL(ctx, "ttl", 99, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := repo.ReadCacheInt64(ctx, "ttl"); err != nil || !ok || v != 99 {
		t.Fatalf("ReadCacheInt64 ttl before expiry=(%d,%v,%v)", v, ok, err)
	}
	now = now.Add(11 * time.Second)
	if v, ok, err := repo.ReadCacheInt64(ctx, "ttl"); err != nil || ok || v != 0 {
		t.Fatalf("ReadCacheInt64 ttl after expiry=(%d,%v,%v), want (0,false,nil)", v, ok, err)
	}
	if _, err := db.MainWrite().ExecContext(ctx,
		`INSERT INTO go_cache (key, value, expires_at, created_at, updated_at) VALUES ('bad', 'not-int', 0, '', '')`); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := repo.ReadCacheInt64(ctx, "bad"); err != nil || ok || v != 0 {
		t.Fatalf("非法 cache 值应返回 ok=false: (%d,%v,%v)", v, ok, err)
	}
}

// 回归：go_jobs 保留期清理只删除「已结束(done/cancelled) 且 updated_at 早于截止点」的任务，
// 保留 pending/running/failed 与近期结束的行；小 batch 走完分批循环。
func TestSystemRepoPurgeFinishedGoJobs(t *testing.T) {
	repo, db := systemTestRepo(t, false)
	ctx := context.Background()
	now := time.Date(2026, 2, 1, 0, 0, 0, 0, DefaultLocation())
	repo.SetClock(func() time.Time { return now })
	if _, err := db.MainWrite().ExecContext(ctx, `DELETE FROM go_jobs`); err != nil {
		t.Fatal(err)
	}
	insert := func(status, updated string) {
		t.Helper()
		if _, err := db.MainWrite().ExecContext(ctx,
			`INSERT INTO go_jobs (queue, job_type, payload, unique_key, status, attempts, max_attempts, run_at, created_at, updated_at)
			 VALUES ('default','demo','{}',NULL,?,0,1,?,?,?)`, status, updated, updated, updated); err != nil {
			t.Fatalf("insert go_jobs(%s,%s): %v", status, updated, err)
		}
	}
	insert("done", "2026-01-01 00:00:00")      // 过期 → 删除
	insert("cancelled", "2026-01-10 00:00:00") // 过期 → 删除
	insert("done", "2026-01-31 00:00:00")      // 近期 → 保留
	insert("pending", "2026-01-01 00:00:00")   // 未结束 → 保留
	insert("running", "2026-01-01 00:00:00")   // 未结束 → 保留
	insert("failed", "2026-01-01 00:00:00")    // failed 由 queue_flush 处理 → 保留

	n, err := repo.PurgeFinishedGoJobs(ctx, now.Add(-7*24*time.Hour), 1)
	if err != nil {
		t.Fatalf("PurgeFinishedGoJobs: %v", err)
	}
	if n != 2 {
		t.Fatalf("删除行数 = %d, want 2", n)
	}
	remaining := mustCount(t, db.MainRead(), `SELECT COUNT(*) FROM go_jobs`)
	if remaining != 4 {
		t.Fatalf("剩余行数 = %d, want 4", remaining)
	}
	if got := mustCount(t, db.MainRead(), `SELECT COUNT(*) FROM go_jobs WHERE status='done'`); got != 1 {
		t.Errorf("近期 done 应保留 1 行, got %d", got)
	}

	// 再次清理应为幂等（无更多可删）。
	n, err = repo.PurgeFinishedGoJobs(ctx, now.Add(-7*24*time.Hour), 100)
	if err != nil || n != 0 {
		t.Fatalf("重复清理 = (%d,%v), want (0,nil)", n, err)
	}
}
