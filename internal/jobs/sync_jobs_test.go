package jobs

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/bilibili"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

func syncSeedFavList(t *testing.T, db *storage.DBManager, id int64, title string, sortOrder int) {
	t.Helper()
	if _, err := db.MainWrite().ExecContext(context.Background(),
		`INSERT INTO favorite_lists (id, title, cover, ctime, mtime, media_count, cache_image, created_at, updated_at, sort_order)
		 VALUES (?, ?, '', '2024-01-01 00:00:00', '2024-01-01 00:00:00', 1, '', '2024-01-01 00:00:00', '2024-01-01 00:00:00', ?)`,
		id, title, sortOrder); err != nil {
		t.Fatalf("insert favorite_list %d: %v", id, err)
	}
}

func syncSeedExistingFavVideo(t *testing.T, db *storage.DBManager, favID, videoID int64) {
	t.Helper()
	ctx := context.Background()
	if _, err := db.MainWrite().ExecContext(ctx,
		`INSERT INTO videos (id, link, title, intro, cover, bvid, pubtime, attr, invalid, frozen, cache_image, page,
			created_at, updated_at, video_downloaded_num, duration, type, audio_downloaded_num, view)
		 VALUES (?, 'link', '本地已有视频', '', 'cover', 'BV1LOCAL', '2024-01-01 00:00:00', 0, 0, 0, '', 1,
			'2024-01-01 00:00:00', '2024-01-01 00:00:00', 0, 120, 2, 0, 0)`, videoID); err != nil {
		t.Fatalf("insert existing video: %v", err)
	}
	if _, err := db.MainWrite().ExecContext(ctx,
		`INSERT INTO favorite_list_videos (favorite_list_id, video_id, created_at, updated_at)
		 VALUES (?, ?, '2024-01-01 00:00:00', '2024-01-01 00:00:00')`, favID, videoID); err != nil {
		t.Fatalf("insert existing pivot: %v", err)
	}
}

func syncFavJSON(mediaID int64, title, bvid string) string {
	return fmt.Sprintf(`{"code":0,"data":{"has_more":false,"medias":[{"id":%d,"type":2,"title":%q,"cover":"http://example.com/c.jpg","intro":"intro","page":1,"duration":120,"bvid":%q,"pubtime":1700000000,"fav_time":1700000200,"attr":0,"cnt_info":{"play":5}}]}}`,
		mediaID, title, bvid)
}

func TestSyncFavVideos412MidwayBackoffAndStateRecovery(t *testing.T) {
	db, _ := newTestDB(t, false)
	clearMainTables(t, db)
	ctx := context.Background()
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, storage.DefaultLocation())
	const (
		fav1 = int64(920101)
		fav2 = int64(920102)
		fav3 = int64(920103)
	)
	syncSeedFavList(t, db, fav1, "收藏夹一", 1)
	syncSeedFavList(t, db, fav2, "收藏夹二", 2)
	syncSeedFavList(t, db, fav3, "收藏夹三", 3)
	syncSeedExistingFavVideo(t, db, fav2, 920201)

	var phase, calls, failures atomic.Int32
	phase.Store(1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		mediaID := r.URL.Query().Get("media_id")
		w.Header().Set("Content-Type", "application/json")
		if phase.Load() == 1 {
			switch mediaID {
			case strconv.FormatInt(fav1, 10):
				_, _ = w.Write([]byte(syncFavJSON(92010101, "收藏1视频", "BV1SYNC1")))
			case strconv.FormatInt(fav2, 10):
				failures.Add(1)
				w.WriteHeader(http.StatusPreconditionFailed)
				_, _ = w.Write([]byte(`{"code":-412,"message":"blocked"}`))
			case strconv.FormatInt(fav3, 10):
				_, _ = w.Write([]byte(syncFavJSON(92010301, "收藏3视频", "BV1SYNC3")))
			}
			return
		}
		switch mediaID {
		case strconv.FormatInt(fav1, 10):
			_, _ = w.Write([]byte(syncFavJSON(92010101, "收藏1视频", "BV1SYNC1")))
		case strconv.FormatInt(fav2, 10):
			_, _ = w.Write([]byte(syncFavJSON(92010201, "收藏2视频", "BV1SYNC2")))
		case strconv.FormatInt(fav3, 10):
			_, _ = w.Write([]byte(syncFavJSON(92010301, "收藏3视频", "BV1SYNC3")))
		}
	}))
	defer srv.Close()

	cache := queue.NewCacheStore(db)
	log := newCaptureLogger()
	hook := NewRiskControlHook(RiskControlHookOptions{
		DB: db, Cache: cache, Now: func() time.Time { return base }, Logger: log,
		Enqueue: func(ctx context.Context, req queue.EnqueueRequest) (queue.EnqueueResult, error) {
			return queue.NewJobStore(db).Enqueue(ctx, req)
		},
	})
	breaker := bilibili.NewCircuitBreaker(bilibili.BreakerConfig{
		BaseCooldown: 2 * time.Hour, MaxCooldown: 2 * time.Hour,
		Now: func() time.Time { return base }, OnTrip: hook,
	})
	client := newTestClient(t, srv, breaker)
	deps := testDeps(t, db, t.TempDir(), client, nil)
	deps.Cache = cache
	deps.Settings = storage.NewSettingsRepo(db)
	deps.Logger = log
	deps.Now = func() time.Time { return base }
	d := deps.normalize(nil)

	job := &queue.Job{Type: queue.JobUpdateFavVideos, Payload: []byte(`{}`)}
	err := d.handleUpdateFavVideos(ctx, job)
	if err == nil || !bilibili.IsRiskControl(err) {
		t.Fatalf("中途 412 应返回 RiskControlError，got %T %v", err, err)
	}
	if !breaker.Open() {
		t.Fatal("412 后熔断器应打开")
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("412 中断后不应继续请求后续收藏夹, calls=%d want 2", got)
	}
	if failures.Load() != 1 {
		t.Fatalf("fav2 412 次数=%d want 1", failures.Load())
	}
	val, ok, err := cache.GetString(ctx, queue.CacheKeyBilibiliSuspend)
	if err != nil || !ok || val != strconv.FormatInt(base.Add(2*time.Hour).Unix(), 10) {
		t.Fatalf("suspend 缓存=%q ok=%v err=%v", val, ok, err)
	}
	var resumeJobs int
	if err := db.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM go_jobs WHERE job_type=? AND status='pending'`, queue.JobBilibiliSuspendResume).Scan(&resumeJobs); err != nil || resumeJobs != 1 {
		t.Fatalf("恢复任务 count=%d err=%v, want 1", resumeJobs, err)
	}
	if len(log.Snapshot()) == 0 {
		t.Fatal("412 中断未产生任何日志")
	}
	var fav1Videos, fav2Videos, fav3Videos int
	_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM favorite_list_videos WHERE favorite_list_id=?`, fav1).Scan(&fav1Videos)
	_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM favorite_list_videos WHERE favorite_list_id=?`, fav2).Scan(&fav2Videos)
	_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM favorite_list_videos WHERE favorite_list_id=?`, fav3).Scan(&fav3Videos)
	if fav1Videos != 1 || fav2Videos != 1 || fav3Videos != 0 {
		t.Fatalf("412 中断前状态异常: pivots fav1=%d fav2=%d fav3=%d, want 1/1/0", fav1Videos, fav2Videos, fav3Videos)
	}

	// 恢复：熔断解除、上游恢复正常，再次同步补齐全部收藏夹且保持数据一致。
	phase.Store(2)
	breaker.Reset()
	if err := cache.Delete(ctx, queue.CacheKeyBilibiliSuspend); err != nil {
		t.Fatal(err)
	}
	client2 := newTestClient(t, srv, nil)
	deps2 := testDeps(t, db, t.TempDir(), client2, nil)
	deps2.Cache = cache
	deps2.Settings = storage.NewSettingsRepo(db)
	deps2.Logger = log
	deps2.Now = func() time.Time { return base }
	d2 := deps2.normalize(nil)
	if err := d2.handleUpdateFavVideos(ctx, job); err != nil {
		t.Fatalf("恢复后同步失败: %v", err)
	}
	if got := calls.Load(); got != 5 {
		t.Fatalf("恢复后应再请求 3 个收藏夹，total calls=%d want 5", got)
	}
	_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM favorite_list_videos WHERE favorite_list_id=?`, fav1).Scan(&fav1Videos)
	_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM favorite_list_videos WHERE favorite_list_id=?`, fav2).Scan(&fav2Videos)
	_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM favorite_list_videos WHERE favorite_list_id=?`, fav3).Scan(&fav3Videos)
	if fav1Videos != 1 || fav2Videos != 1 || fav3Videos != 1 {
		t.Fatalf("恢复后 pivots fav1=%d fav2=%d fav3=%d, want 1/1/1", fav1Videos, fav2Videos, fav3Videos)
	}
	for _, vid := range []int64{92010101, 92010201, 92010301} {
		var count int
		if err := db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM videos WHERE id=?`, vid).Scan(&count); err != nil || count != 1 {
			t.Fatalf("恢复后视频 %d count=%d err=%v", vid, count, err)
		}
	}
}

// 回归：收藏夹封面需随远端封面变化定期刷新（update_fav 每 10 分钟执行）。
// 读取侧存在本地封面时优先返回本地文件，因此当 covers.url 与远端封面 URL 不同时
// 必须重新派发 download_cover_image；URL 未变或无变化时不得重复派发。
func TestUpdateFavListRefreshesChangedFavoriteCover(t *testing.T) {
	const (
		newURL  = "https://i0.hdslb.com/bfs/archive/new-cover.jpg"
		sameURL = "https://i0.hdslb.com/bfs/archive/same-cover.jpg"
	)
	folders := []struct {
		id    int64
		title string
		cover string
	}{
		{931001, "封面变化收藏夹", newURL},
		{931002, "封面未变收藏夹", sameURL},
		{931003, "首次下载收藏夹", newURL},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/x/v3/fav/folder/created/list":
			var sb strings.Builder
			sb.WriteString(`{"code":0,"data":{"count":3,"has_more":false,"list":[`)
			for i, f := range folders {
				if i > 0 {
					sb.WriteString(",")
				}
				fmt.Fprintf(&sb,
					`{"id":%d,"fid":%d,"mid":12345,"title":%q,"cover":%q,"media_count":2,"ctime":1700000000,"mtime":1700000100}`,
					f.id, f.id, f.title, f.cover)
			}
			sb.WriteString(`]}}`)
			_, _ = w.Write([]byte(sb.String()))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	db, _ := newTestDB(t, false)
	clearMainTables(t, db)
	// 931001：已绑定旧本地封面（URL 不同）→ 需要重新下载；
	// 931002：已绑定本地封面且 URL 相同 → 不重复下载；931003：无本地封面 → 首次下载。
	if _, err := db.MainWrite().ExecContext(ctx,
		`INSERT INTO covers (id, type, url, filename, path, mime_type, size, width, height, created_at)
		 VALUES (931001, 'favorite', ?, 'old-cover.webp', 'images/old-cover.webp', 'image/webp', 1, 1, 1, '2024-01-01 00:00:00'),
		        (931002, 'favorite', ?, 'same-cover.webp', 'images/same-cover.webp', 'image/webp', 1, 1, 1, '2024-01-01 00:00:00')`,
		"https://i0.hdslb.com/bfs/archive/old-cover.jpg", sameURL); err != nil {
		t.Fatalf("insert covers: %v", err)
	}
	if _, err := db.MainWrite().ExecContext(ctx,
		`INSERT INTO coverables (id, cover_id, coverable_type, coverable_id, created_at, updated_at)
		 VALUES (931001, 931001, ?, 931001, '2024-01-01 00:00:00', '2024-01-01 00:00:00'),
		        (931002, 931002, ?, 931002, '2024-01-01 00:00:00', '2024-01-01 00:00:00')`,
		storage.CoverableTypeFavoriteList, storage.CoverableTypeFavoriteList); err != nil {
		t.Fatalf("insert coverables: %v", err)
	}
	for _, f := range folders {
		syncSeedFavList(t, db, f.id, f.title, 0)
	}

	deps := testDeps(t, db, t.TempDir(), newTestClient(t, srv, nil), nil)
	d := deps.normalize(nil)
	if err := d.handleUpdateFavList(ctx, &queue.Job{}); err != nil {
		t.Fatalf("handleUpdateFavList: %v", err)
	}

	for _, f := range folders {
		var cover string
		if err := db.MainRead().QueryRowContext(ctx, `SELECT cover FROM favorite_lists WHERE id = ?`, f.id).Scan(&cover); err != nil {
			t.Fatal(err)
		}
		if cover != f.cover {
			t.Errorf("favorite %d cover = %q, want %q", f.id, cover, f.cover)
		}
	}
	coverJobs := func(id int64) int {
		t.Helper()
		var n int
		if err := db.MainRead().QueryRowContext(ctx,
			`SELECT COUNT(*) FROM go_jobs WHERE job_type = ? AND payload LIKE ?`,
			queue.JobDownloadCoverImage, fmt.Sprintf(`%%"model_id":%d}`, id)).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if got := coverJobs(931001); got != 1 {
		t.Errorf("封面 URL 变化应重新派发 download_cover_image: %d, want 1", got)
	}
	if got := coverJobs(931002); got != 0 {
		t.Errorf("封面 URL 未变不应派发 download_cover_image: %d, want 0", got)
	}
	if got := coverJobs(931003); got != 1 {
		t.Errorf("首次封面应派发 download_cover_image: %d, want 1", got)
	}
	var payload string
	if err := db.MainRead().QueryRowContext(ctx,
		`SELECT payload FROM go_jobs WHERE job_type = ? AND payload LIKE ?`,
		queue.JobDownloadCoverImage, `%"model_id":931001}`).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(payload, `"url":"`+newURL+`"`) ||
		!strings.Contains(payload, `"type":"favorite"`) ||
		!strings.Contains(payload, `"model_type":"favorite"`) {
		t.Errorf("cover payload = %s", payload)
	}

	// 二次同步：远端封面未变，且待处理任务按 unique_key 去重，不应新增任务行。
	if err := d.handleUpdateFavList(ctx, &queue.Job{}); err != nil {
		t.Fatalf("二次 handleUpdateFavList: %v", err)
	}
	if got := coverJobs(931001); got != 1 {
		t.Errorf("二次同步后封面变化项任务数 = %d, want 1（unique_key 去重）", got)
	}
	if got := coverJobs(931003); got != 1 {
		t.Errorf("二次同步后首次项任务数 = %d, want 1（unique_key 去重）", got)
	}
}
