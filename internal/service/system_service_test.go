package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/config"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

type sysSvcFixture struct {
	db          *storage.DBManager
	cfg         *config.Config
	storageRoot string
	publicPath  string
	now         time.Time
	baseDeps    SystemServiceDeps
}

func newSysSvcFixture(t *testing.T, split bool) *sysSvcFixture {
	t.Helper()
	env := prepareServiceSample(t, split)
	db, err := storage.NewDBManager(storage.DBConfig{
		MainPath: env.mainPath, CommentsPath: env.commentsPath, MarkerPath: env.markerPath,
	})
	if err != nil {
		t.Fatalf("NewDBManager: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.EnsureOperationalTables(context.Background()); err != nil {
		t.Fatalf("EnsureOperationalTables: %v", err)
	}
	storageRoot := filepath.Join(env.dir, "storage")
	appPath := filepath.Join(storageRoot, "app")
	publicPath := filepath.Join(appPath, "public")
	for _, dir := range []string{"videos", "images", "danmaku", "medias", "comments", "avatars", "emotes"} {
		if err := os.MkdirAll(filepath.Join(publicPath, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(storageRoot, "logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, storage.DefaultLocation())
	cfg := &config.Config{
		AppVersion: "9.9.9", AppTimezone: "Asia/Shanghai",
		StorageAppPath: appPath, StoragePublicPath: publicPath,
		DanmakuPath: filepath.Join(publicPath, "danmaku"), HumanReadableDir: filepath.Join(publicPath, "medias"),
		DBPath: env.mainPath, CommentsDBPath: env.commentsPath, CommentsDBMarker: env.markerPath,
	}
	f := &sysSvcFixture{db: db, cfg: cfg, storageRoot: storageRoot, publicPath: publicPath, now: now}
	f.baseDeps = SystemServiceDeps{
		DB: db, Config: cfg, Now: func() time.Time { return now },
		StorageRoot: storageRoot, StoragePublic: publicPath,
		Context: context.Background(),
		DirSizeFunc: func(_ context.Context, dir string) (int64, error) {
			if strings.HasSuffix(dir, string(filepath.Separator)+"videos") {
				return 1024, nil
			}
			return 2048, nil
		},
	}
	return f
}

func (f *sysSvcFixture) service(alter func(*SystemServiceDeps)) *SystemService {
	deps := f.baseDeps
	if alter != nil {
		alter(&deps)
	}
	return NewSystemService(deps)
}

// 回归：/api/system/info 统计缓存 —— 内存 TTL + stale-while-revalidate + 写操作失效（冷却防抖）
// + 冷启动优先采用 go_cache 旧值（不阻塞请求、不同步重算）。
func TestSystemServiceStatsCacheTTLInvalidationAndCooldown(t *testing.T) {
	f := newSysSvcFixture(t, true)
	ctx := context.Background()

	var clockMu sync.Mutex
	clock := f.now
	nowFn := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return clock
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		clock = clock.Add(d)
		clockMu.Unlock()
	}
	newSvc := func() *SystemService {
		return f.service(func(d *SystemServiceDeps) {
			d.Now = nowFn
			d.StatsCacheTTL = 2 * time.Second
			d.StatsCooldown = 1 * time.Second
		})
	}
	svc := newSvc()

	insertFav := func(id int64) {
		if _, err := f.db.MainWrite().ExecContext(ctx,
			`INSERT INTO favorite_lists (id, title, cover, ctime, mtime, media_count, cache_image, created_at, updated_at, sort_order)
			 VALUES (?, 'cache-test', '', '2024-01-01 00:00:00', '2024-01-01 00:00:00', 0, '', '2024-01-01 00:00:00', '2024-01-01 00:00:00', 0)`,
			id); err != nil {
			t.Fatalf("insert favorite_list %d: %v", id, err)
		}
	}
	favoritesOf := func(s *SystemService) int64 {
		t.Helper()
		info, err := s.GetSystemInfo(ctx)
		if err != nil {
			t.Fatalf("GetSystemInfo: %v", err)
		}
		return info.DatabaseUsage.FavoriteLists
	}
	waitFavorites := func(s *SystemService, want int64, what string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			got := favoritesOf(s)
			if got == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: favorites=%d, want %d（异步刷新未生效）", what, got, want)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	// 1) 冷启动：内存与 go_cache 均为空 → 同步计算一次 → 43。
	if got := favoritesOf(svc); got != 43 {
		t.Fatalf("冷启动 favorite_lists = %d, want 43", got)
	}
	// 2) 内存 TTL 内新增数据：命中缓存，不触发刷新 → 仍为 43。
	insertFav(990201)
	if got := favoritesOf(svc); got != 43 {
		t.Fatalf("TTL 内应命中内存缓存（43），got %d", got)
	}
	// 3) 超过内存 TTL：stale-while-revalidate —— 本次仍返回旧值 43，后台异步刷新到 44。
	advance(2*time.Second + time.Millisecond)
	if got := favoritesOf(svc); got != 43 {
		t.Fatalf("过期瞬间应返回旧值（stale-while-revalidate），got %d want 43", got)
	}
	waitFavorites(svc, 44, "内存 TTL 过期后的异步刷新")
	// 4) 写操作失效 + 冷却：刚刷新过（< 冷却窗口），失效后读取不得立即触发重算。
	insertFav(990202)
	queue.InvalidateSystemStats()
	if got := favoritesOf(svc); got != 44 {
		t.Fatalf("冷却期内不应重算，got %d want 44", got)
	}
	if got := favoritesOf(svc); got != 44 {
		t.Fatalf("冷却期内重复读取不应重算，got %d want 44", got)
	}
	// 5) 冷却窗口结束后：再次读取触发异步刷新 → 45。
	advance(1*time.Second + time.Millisecond)
	waitFavorites(svc, 45, "冷却结束后的异步刷新")
	// 6) 冷启动优先采用 go_cache（即使其 TTL 已过期）：新实例先返回旧值 45，而不是同步重算成 46。
	insertFav(990203)
	advance(400 * time.Second)
	svc2 := newSvc()
	if got := favoritesOf(svc2); got != 45 {
		t.Fatalf("冷启动应采用 go_cache 旧值 45（避免同步 COUNT(*)），got %d", got)
	}
}

func TestSystemServiceGetSystemInfoAggregatesCachesAndRefreshes(t *testing.T) {
	f := newSysSvcFixture(t, true)
	ctx := context.Background()
	now := f.now
	var mu sync.Mutex
	dirCalls := 0
	dirSize := func(_ context.Context, dir string) (int64, error) {
		mu.Lock()
		dirCalls++
		mu.Unlock()
		if strings.HasSuffix(dir, "videos") {
			return 1024, nil
		}
		return 2048, nil
	}
	svc := f.service(func(d *SystemServiceDeps) {
		d.Now = func() time.Time { return now }
		d.DirSizeFunc = dirSize
	})

	info, err := svc.GetSystemInfo(ctx)
	if err != nil {
		t.Fatalf("GetSystemInfo: %v", err)
	}
	if info.AppVersion != "9.9.9" || info.Timezone != "Asia/Shanghai" || info.TimeNow != "2026-01-02 03:04:05" {
		t.Fatalf("system info header = %+v", info)
	}
	if info.DatabaseVersion == "" {
		t.Fatal("database_version 为空")
	}
	if info.DatabaseUsage.FavoriteLists != 43 || info.DatabaseUsage.Videos != 200 ||
		info.DatabaseUsage.VideoParts != 255 || info.DatabaseUsage.Danmaku != 21849 ||
		info.DatabaseUsage.Comments != 11808 || info.DatabaseUsage.Emotes != 3000 {
		t.Fatalf("database_usage = %+v", info.DatabaseUsage)
	}
	if info.DatabaseUsage.DbSize == "" {
		t.Fatal("db_size 为空")
	}
	if info.MediaUsage.VideosSize != "0 B" || info.MediaUsage.ImagesSize != "0 B" {
		t.Fatalf("cold media_usage = %+v", info.MediaUsage)
	}
	if err := svc.WaitBackgroundScan(ctx); err != nil {
		t.Fatalf("WaitBackgroundScan: %v", err)
	}
	info, err = svc.GetSystemInfo(ctx)
	if err != nil {
		t.Fatalf("GetSystemInfo warm: %v", err)
	}
	if info.MediaUsage.VideosSize != "1 KB" || info.MediaUsage.ImagesSize != "2 KB" {
		t.Fatalf("warm media_usage = %+v", info.MediaUsage)
	}
	mu.Lock()
	callsBefore := dirCalls
	mu.Unlock()
	if callsBefore != 2 {
		t.Fatalf("单次后台扫盘应访问 2 个目录，calls=%d", callsBefore)
	}
	if _, err := svc.GetSystemInfo(ctx); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if dirCalls != callsBefore {
		t.Fatalf("缓存命中后不应重新扫盘: dirCalls=%d want %d", dirCalls, callsBefore)
	}
	mu.Unlock()

	if _, err := f.db.MainWrite().ExecContext(ctx,
		`INSERT INTO favorite_lists (id, title, cover, ctime, mtime, media_count, cache_image, created_at, updated_at, sort_order)
		 VALUES (990101, '新增收藏夹', '', '2024-01-01 00:00:00', '2024-01-01 00:00:00', 0, '', '2024-01-01 00:00:00', '2024-01-01 00:00:00', 0)`); err != nil {
		t.Fatal(err)
	}
	stale, err := svc.GetSystemInfo(ctx)
	if err != nil || stale.DatabaseUsage.FavoriteLists != 43 {
		t.Fatalf("缓存未命中预期旧值: %+v err=%v", stale.DatabaseUsage, err)
	}
	if err := svc.CalcSystemStats(ctx); err != nil {
		t.Fatalf("CalcSystemStats: %v", err)
	}
	if err := svc.WaitBackgroundScan(ctx); err != nil {
		t.Fatalf("WaitBackgroundScan after CalcSystemStats: %v", err)
	}
	fresh, err := svc.GetSystemInfo(ctx)
	if err != nil || fresh.DatabaseUsage.FavoriteLists != 44 {
		t.Fatalf("CalcSystemStats 后 favorite_lists=%d err=%v, want 44", fresh.DatabaseUsage.FavoriteLists, err)
	}
	if _, err := f.db.MainWrite().ExecContext(ctx, `DELETE FROM go_cache WHERE key='stat_videos'`); err != nil {
		t.Fatal(err)
	}
	recalc, err := svc.GetSystemInfo(ctx)
	if err != nil || recalc.DatabaseUsage.Videos != 200 || recalc.DatabaseUsage.FavoriteLists != 44 {
		t.Fatalf("单项缓存缺失应重算: %+v err=%v", recalc.DatabaseUsage, err)
	}
	var cacheRows int
	if err := f.db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM go_cache WHERE key LIKE 'stat_%'`).Scan(&cacheRows); err != nil || cacheRows < 7 {
		t.Fatalf("统计缓存回填行数=%d err=%v, want >=7", cacheRows, err)
	}
}

func TestSystemServiceMediaScanSingleFlightAndErrors(t *testing.T) {
	f := newSysSvcFixture(t, false)
	ctx := context.Background()
	var calls atomic.Int32
	started := make(chan string, 4)
	release := make(chan struct{})
	dirSize := func(c context.Context, dir string) (int64, error) {
		calls.Add(1)
		select {
		case started <- dir:
		default:
		}
		select {
		case <-release:
		case <-c.Done():
			return 0, c.Err()
		}
		if strings.HasSuffix(dir, "videos") {
			return 4096, nil
		}
		return 8192, nil
	}
	svc := f.service(func(d *SystemServiceDeps) { d.DirSizeFunc = dirSize })

	const workers = 16
	var wg sync.WaitGroup
	startAt := make(chan struct{})
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startAt
			_, err := svc.GetSystemInfo(ctx)
			errs <- err
		}()
	}
	close(startAt)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("并发 GetSystemInfo: %v", err)
		}
	}
	select {
	case dir := <-started:
		if !strings.HasSuffix(dir, "videos") {
			t.Fatalf("首次后台扫描目录=%q, want videos", dir)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("冷缓存请求未触发后台扫盘")
	}
	// 后台扫盘已进入 hook 并阻塞在 release 上：此刻断言仅进入一次是确定性的（CAS 防重入）。
	if got := calls.Load(); got != 1 {
		t.Fatalf("并发冷缓存请求触发扫盘次数=%d, want 1（防重入）", got)
	}
	close(release)
	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := svc.WaitBackgroundScan(waitCtx); err != nil {
		t.Fatalf("WaitBackgroundScan: %v", err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("单次后台扫描应访问 videos/images 两目录，calls=%d", got)
	}
	info, err := svc.GetSystemInfo(ctx)
	if err != nil || info.MediaUsage.VideosSize != "4 KB" || info.MediaUsage.ImagesSize != "8 KB" {
		t.Fatalf("扫盘后 media_usage=%+v err=%v", info.MediaUsage, err)
	}

	// RefreshMediaSizes 错误传播：任一目录失败立即返回且不忽略。
	for _, failDir := range []string{"videos", "images"} {
		errSvc := f.service(func(d *SystemServiceDeps) {
			d.DirSizeFunc = func(_ context.Context, dir string) (int64, error) {
				if strings.HasSuffix(dir, failDir) {
					return 0, errors.New("dir size " + failDir + " failed")
				}
				return 1, nil
			}
		})
		if err := errSvc.RefreshMediaSizes(ctx); err == nil || !strings.Contains(err.Error(), failDir) {
			t.Fatalf("failDir=%s RefreshMediaSizes err=%v", failDir, err)
		}
	}

	// WaitBackgroundScan 受 ctx 限制（后台扫盘被阻塞时超时返回）。
	if _, err := f.db.MainWrite().ExecContext(ctx, `DELETE FROM go_cache WHERE key IN ('stat_videos_size','stat_images_size')`); err != nil {
		t.Fatal(err)
	}
	blockCtx, blockCancel := context.WithCancel(context.Background())
	defer blockCancel()
	blockSvc := f.service(func(d *SystemServiceDeps) {
		d.Context = blockCtx
		d.DirSizeFunc = func(c context.Context, dir string) (int64, error) {
			<-c.Done()
			return 0, c.Err()
		}
	})
	if _, err := blockSvc.GetSystemInfo(ctx); err != nil {
		t.Fatalf("GetSystemInfo blocked scan: %v", err)
	}
	shortCtx, shortCancel := context.WithTimeout(ctx, 10*time.Millisecond)
	defer shortCancel()
	if err := blockSvc.WaitBackgroundScan(shortCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("WaitBackgroundScan 阻塞时应超时，得到 %v", err)
	}
	blockCancel()
	waitCtx2, waitCancel2 := context.WithTimeout(ctx, 5*time.Second)
	defer waitCancel2()
	if err := blockSvc.WaitBackgroundScan(waitCtx2); err != nil {
		t.Fatalf("取消后 WaitBackgroundScan: %v", err)
	}
}

func TestSystemServiceDualAndSingleDBStatisticsConsistency(t *testing.T) {
	ctx := context.Background()
	dual := newSysSvcFixture(t, true)
	single := newSysSvcFixture(t, false)
	dualSvc := dual.service(nil)
	singleSvc := single.service(nil)
	dualInfo, err := dualSvc.GetSystemInfo(ctx)
	if err != nil {
		t.Fatalf("dual GetSystemInfo: %v", err)
	}
	singleInfo, err := singleSvc.GetSystemInfo(ctx)
	if err != nil {
		t.Fatalf("single GetSystemInfo: %v", err)
	}
	if err := dualSvc.WaitBackgroundScan(ctx); err != nil {
		t.Fatal(err)
	}
	if err := singleSvc.WaitBackgroundScan(ctx); err != nil {
		t.Fatal(err)
	}
	if dualInfo.DatabaseUsage.FavoriteLists != singleInfo.DatabaseUsage.FavoriteLists ||
		dualInfo.DatabaseUsage.Videos != singleInfo.DatabaseUsage.Videos ||
		dualInfo.DatabaseUsage.VideoParts != singleInfo.DatabaseUsage.VideoParts ||
		dualInfo.DatabaseUsage.Danmaku != singleInfo.DatabaseUsage.Danmaku {
		t.Fatalf("双库/单库主库统计不一致: dual=%+v single=%+v", dualInfo.DatabaseUsage, singleInfo.DatabaseUsage)
	}
	if dualInfo.DatabaseUsage.Comments != 11808 || dualInfo.DatabaseUsage.Emotes != 3000 {
		t.Fatalf("双库评论统计 = %+v", dualInfo.DatabaseUsage)
	}
	if singleInfo.DatabaseUsage.Comments != 0 || singleInfo.DatabaseUsage.Emotes != 0 {
		t.Fatalf("单库（主库旧表为空）评论统计 = %+v", singleInfo.DatabaseUsage)
	}
	var dualComments, singleComments int64
	if err := dual.db.MainRead().QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM go_cache WHERE key='stat_comments'`).Scan(&dualComments); err != nil {
		t.Fatal(err)
	}
	if err := single.db.MainRead().QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM go_cache WHERE key='stat_comments'`).Scan(&singleComments); err != nil {
		t.Fatal(err)
	}
	if dualComments != 11808 || singleComments != 0 {
		t.Fatalf("缓存 stat_comments dual=%d single=%d", dualComments, singleComments)
	}
}

func TestSystemServiceSettingsCookieScheduledAndHelpers(t *testing.T) {
	f := newSysSvcFixture(t, false)
	ctx := context.Background()
	svc := f.service(nil)

	presets, err := svc.GetSettings(ctx)
	if err != nil || len(presets) != 23 {
		t.Fatalf("GetSettings len=%d err=%v, want 23", len(presets), err)
	}
	if _, err := svc.GetSettings(ctx); err != nil {
		t.Fatal(err)
	}
	if err := svc.SaveSettings(ctx, map[string]any{
		"video_download_enabled": "off",
		"name_exclude":           map[string]any{"type": "contains", "contains": "广告", "regex": ""},
	}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	var rawSwitch string
	if err := f.db.MainRead().QueryRowContext(ctx, `SELECT value FROM settings WHERE name='video_download_enabled'`).Scan(&rawSwitch); err != nil || rawSwitch != `"off"` {
		t.Fatalf("设置标量必须 JSON 编码，raw=%q err=%v", rawSwitch, err)
	}
	if got, ok, err := svc.GetSettingString(ctx, storage.SettingVideoDownloadEnabled); err != nil || !ok || got != "off" {
		t.Fatalf("GetSettingString = (%q,%v,%v)", got, ok, err)
	}
	if _, ok, err := svc.GetSettingString(ctx, storage.SettingNameExclude); err != nil || ok {
		t.Fatalf("对象设置 GetString 应返回 ok=false: ok=%v err=%v", ok, err)
	}
	after, err := svc.GetSettings(ctx)
	if err != nil || after["video_download_enabled"] != "off" {
		t.Fatalf("SaveSettings 未生效: %v err=%v", after["video_download_enabled"], err)
	}
	ne, _ := after["name_exclude"].(map[string]any)
	if ne["type"] != "contains" || ne["contains"] != "广告" {
		t.Fatalf("name_exclude 未持久化: %#v", after["name_exclude"])
	}

	// cookies_content 二层 JSON 字符串编解码。
	cookieText := "# Netscape HTTP Cookie File\n.example.com\tTRUE\t/\tFALSE\t0\tSESSDATA\tabc\n"
	if err := svc.SaveCookieContent(ctx, cookieText); err != nil {
		t.Fatalf("SaveCookieContent: %v", err)
	}
	var rawCookie string
	if err := f.db.MainRead().QueryRowContext(ctx, `SELECT value FROM settings WHERE name='cookies_content'`).Scan(&rawCookie); err != nil {
		t.Fatal(err)
	}
	wantRaw, _ := json.Marshal(cookieText)
	if rawCookie != string(wantRaw) || !strings.HasPrefix(rawCookie, `"`) {
		t.Fatalf("cookies_content 必须 JSON 字符串存储: raw=%q", rawCookie)
	}
	if got, ok, err := svc.CookieContent(ctx); err != nil || !ok || got != cookieText {
		t.Fatalf("CookieContent = (%q,%v,%v)", got, ok, err)
	}
	if exists, err := svc.CookieExists(ctx); err != nil || !exists {
		t.Fatalf("CookieExists = (%v,%v), want true", exists, err)
	}
	if err := svc.SaveCookieContent(ctx, "  "); err != nil {
		t.Fatal(err)
	}
	if exists, err := svc.CookieExists(ctx); err != nil || exists {
		t.Fatalf("空白 cookie 应 CookieExists=false: (%v,%v)", exists, err)
	}

	// EnqueueUpdateFavList 入队默认队列 update_fav_list（tries=3）。
	if _, err := f.db.MainWrite().ExecContext(ctx, `DELETE FROM go_jobs`); err != nil {
		t.Fatal(err)
	}
	if err := svc.EnqueueUpdateFavList(ctx); err != nil {
		t.Fatalf("EnqueueUpdateFavList: %v", err)
	}
	var queueName, jobType string
	var maxAttempts int
	if err := f.db.MainRead().QueryRowContext(ctx,
		`SELECT queue, job_type, max_attempts FROM go_jobs ORDER BY id DESC LIMIT 1`).Scan(&queueName, &jobType, &maxAttempts); err != nil {
		t.Fatal(err)
	}
	if queueName != "default" || jobType != "update_fav_list" || maxAttempts != 3 {
		t.Fatalf("update_fav_list job queue=%q type=%q max=%d", queueName, jobType, maxAttempts)
	}

	// 18 项定时任务：默认值 + 合法覆盖 + 非法值回落。
	sched, err := svc.GetScheduledTasks(ctx)
	if err != nil || len(sched.Tasks) != 18 || len(sched.Frequencies) != 7 {
		t.Fatalf("GetScheduledTasks tasks=%d freqs=%d err=%v", len(sched.Tasks), len(sched.Frequencies), err)
	}
	byKey := map[string]ScheduledTaskJSON{}
	for _, task := range sched.Tasks {
		byKey[task.Key] = task
	}
	if v := byKey["database_vacuum"]; v.Default.Frequency != "weekly" || v.Default.Time != "05:45" || v.Current.Frequency != "weekly" || !v.Current.Enabled {
		t.Fatalf("database_vacuum default = %+v", v)
	}
	if err := svc.SaveSettings(ctx, map[string]any{
		string(storage.SettingScheduledTasks): map[string]any{
			"comments_download": map[string]any{"enabled": false, "frequency": "hourly", "time": "03:15"},
			"video_stats":       map[string]any{"enabled": "0", "frequency": "bogus", "time": "99:99"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	sched, err = svc.GetScheduledTasks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range sched.Tasks {
		byKey[task.Key] = task
	}
	if v := byKey["comments_download"]; v.Current.Enabled || v.Current.Frequency != "hourly" || v.Current.Time != "03:15" {
		t.Fatalf("comments_download override = %+v", v.Current)
	}
	if v := byKey["video_stats"]; v.Current.Enabled || v.Current.Frequency != "daily" || v.Current.Time != "05:00" {
		t.Fatalf("video_stats 非法覆盖应回落默认: %+v", v.Current)
	}
	if !byKey["update_fav"].Current.Enabled || byKey["update_fav"].Current.Time != "00:00" {
		t.Fatalf("update_fav 缺省时间应为 00:00: %+v", byKey["update_fav"].Current)
	}
}

func TestSystemServiceHelpersMeasureDirSizeAndConstructorDefaults(t *testing.T) {
	bytesCases := map[int64]string{
		-1: "0 B", 0: "0 B", 1: "1 B", 1023: "1023 B", 1024: "1 KB", 1536: "1.5 KB",
		1024 * 1024: "1 MB", 1024*1024*1024 + 512*1024: "1 GB", 1024 * 1024 * 1024 * 1024: "1 TB",
	}
	for in, want := range bytesCases {
		if got := formatSystemBytes(in); got != want {
			t.Errorf("formatSystemBytes(%d) = %q, want %q", in, got, want)
		}
	}
	truthyCases := []struct {
		in   any
		want bool
	}{
		{nil, false}, {true, true}, {false, false}, {"", false}, {"0", false}, {"1", true},
		{"off", true}, {float64(0), false}, {float64(1), true}, {int(0), false}, {int(1), true},
		{int64(0), false}, {int64(1), true}, {[]any{}, false}, {[]any{1}, true},
		{map[string]any{}, false}, {map[string]any{"a": 1}, true}, {struct{}{}, true},
	}
	for _, tc := range truthyCases {
		if got := phpTruthyValue(tc.in); got != tc.want {
			t.Errorf("phpTruthyValue(%#v) = %v, want %v", tc.in, got, tc.want)
		}
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.bin"), make([]byte, 100), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "b.bin"), make([]byte, 250), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if got, err := measureDirSize(ctx, dir); err != nil || got != 350 {
		t.Fatalf("measureDirSize = (%d,%v), want (350,nil)", got, err)
	}
	if got, err := measureDirSize(ctx, filepath.Join(dir, "missing")); err != nil || got != 0 {
		t.Fatalf("missing dir measureDirSize = (%d,%v), want (0,nil)", got, err)
	}
	if got, err := measureDirSize(ctx, filepath.Join(dir, "a.bin")); err != nil || got != 0 {
		t.Fatalf("file path measureDirSize = (%d,%v), want (0,nil)", got, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := measureDirSize(canceled, dir); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled measureDirSize err=%v, want context.Canceled", err)
	}

	empty := NewSystemService(SystemServiceDeps{})
	if empty.Settings() != nil || empty.Logger() != nil {
		t.Fatalf("empty service Settings/Logger = %v/%v", empty.Settings(), empty.Logger())
	}
	if _, err := empty.GetSettings(ctx); err == nil {
		t.Error("Settings 未初始化时 GetSettings 应报错")
	}
	if err := empty.SaveSettings(ctx, map[string]any{"x": "y"}); err == nil {
		t.Error("Settings 未初始化时 SaveSettings 应报错")
	}
	if _, _, err := empty.GetSettingString(ctx, storage.SettingVideoDownloadEnabled); err == nil {
		t.Error("Settings 未初始化时 GetSettingString 应报错")
	}
	if _, err := empty.GetSystemInfo(ctx); err == nil {
		t.Error("SystemRepo 未初始化时 GetSystemInfo 应报错")
	}
	if _, _, err := empty.CookieContent(ctx); err == nil {
		t.Error("Settings 未初始化时 CookieContent 应报错")
	}
	if _, err := empty.CookieExists(ctx); err == nil {
		t.Error("Settings 未初始化时 CookieExists 应报错")
	}
	if err := empty.SaveCookieContent(ctx, "x"); err == nil {
		t.Error("Settings 未初始化时 SaveCookieContent 应报错")
	}
	if err := empty.EnqueueUpdateFavList(ctx); err == nil {
		t.Error("SystemRepo 未初始化时 EnqueueUpdateFavList 应报错")
	}
	if sched, err := empty.GetScheduledTasks(ctx); err != nil || len(sched.Tasks) != 18 {
		t.Fatalf("GetScheduledTasks(nil settings) = tasks:%d err:%v, want 18/nil", len(sched.Tasks), err)
	}
	derived := NewSystemService(SystemServiceDeps{Config: &config.Config{StorageAppPath: "/tmp/example-app/storage/app"}})
	if derived.storageRoot != "/tmp/example-app/storage" || derived.storagePub != "/tmp/example-app/storage/app/public" {
		t.Fatalf("derived paths root=%q pub=%q", derived.storageRoot, derived.storagePub)
	}
	fromPublic := NewSystemService(SystemServiceDeps{Config: &config.Config{StoragePublicPath: "/srv/app/storage/app/public"}})
	if fromPublic.storageRoot != "/srv/app/storage" || fromPublic.storagePub != "/srv/app/storage/app/public" {
		t.Fatalf("from public paths root=%q pub=%q", fromPublic.storageRoot, fromPublic.storagePub)
	}
}

func TestScheduledTasksCronSupport(t *testing.T) {
	f := newSysSvcFixture(t, false)
	ctx := context.Background()
	svc := f.service(nil)
	byKey := map[string]ScheduledTaskJSON{}
	load := func() {
		sched, err := svc.GetScheduledTasks(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, task := range sched.Tasks {
			byKey[task.Key] = task
		}
	}
	load()
	if v := byKey["database_vacuum"]; v.Default.Frequency != "weekly" || v.Default.Time != "05:45" ||
		v.Default.Cron != "45 5 * * 0" || v.Current.Frequency != "weekly" || v.Current.Time != "05:45" || v.Current.Cron != "45 5 * * 0" {
		t.Fatalf("database_vacuum 默认/当前 cron 异常: %+v", v)
	}
	if v := byKey["comments_download"]; v.Default.Cron != "0 3 * * *" || v.Current.Cron != "0 3 * * *" {
		t.Fatalf("comments_download 默认 cron 异常: %+v", v)
	}

	if err := svc.SaveSettings(ctx, map[string]any{
		string(storage.SettingScheduledTasks): map[string]any{
			"comments_download": map[string]any{"enabled": false, "frequency": "hourly", "time": "03:15"},
			"cover_scan":        map[string]any{"enabled": true, "cron": "*/5 2 * * 1-5"},
			"video_stats":       map[string]any{"enabled": true, "cron": "not-valid"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	load()
	if v := byKey["comments_download"]; v.Current.Enabled || v.Current.Frequency != "hourly" || v.Current.Time != "03:15" || v.Current.Cron != "0 * * * *" {
		t.Fatalf("comments_download 旧预设映射异常: %+v", v.Current)
	}
	if v := byKey["cover_scan"]; v.Current.Cron != "*/5 2 * * 1-5" || v.Current.Frequency != "" || v.Current.Time != "" {
		t.Fatalf("cover_scan 自定义 cron 异常: %+v", v.Current)
	}
	// 非法 cron 回落任务默认（daily 05:00）。
	if v := byKey["video_stats"]; v.Current.Cron != "0 5 * * *" || v.Current.Frequency != "daily" || v.Current.Time != "05:00" {
		t.Fatalf("video_stats 非法 cron 应回落默认: %+v", v.Current)
	}
}
