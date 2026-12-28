package jobs

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/bilibili"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

func countJobs(t *testing.T, db *storage.DBManager, jobType string) int {
	t.Helper()
	var n int
	if err := db.MainRead().QueryRow(`SELECT COUNT(*) FROM go_jobs WHERE job_type = ?`, jobType).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", jobType, err)
	}
	return n
}

// TestEnqueuePartFollowUps 复刻旧版 VideoPartUpdated 事件副作用：
// 新分 P 自动入队下载检查与弹幕抓取；已下载/近期抓过弹幕的分 P 不重复派发；unique_key 去重。
func TestEnqueuePartFollowUps(t *testing.T) {
	ctx := context.Background()
	db, _ := newTestDB(t, false)
	deps := testDeps(t, db, t.TempDir(), nil, nil)
	deps.Settings = storage.NewSettingsRepo(db)
	st := newJobStore(db)
	nowTime := time.Now()
	now := st.nowLocalAt(nowTime)
	loc := storage.DefaultLocation()

	const vid = int64(990001)
	if _, err := st.saveVideo(ctx, vid, map[string]any{"title": "关注分P", "bvid": "BV1FOLLOWTEST"}, now); err != nil {
		t.Fatalf("saveVideo: %v", err)
	}
	parts := []bilibili.VideoPart{
		{Cid: 910001, Page: 1, Part: "P1", Duration: 10},
		{Cid: 910002, Page: 2, Part: "P2", Duration: 10},
		{Cid: 910003, Page: 3, Part: "P3", Duration: 10},
	}
	for _, p := range parts {
		if err := st.upsertVideoPart(ctx, vid, p, now); err != nil {
			t.Fatalf("upsertVideoPart: %v", err)
		}
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.MainWrite().ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("exec %q: %v", q, err)
		}
	}
	recent := nowTime.Add(-time.Hour).In(loc).Format("2006-01-02 15:04:05")
	old := nowTime.Add(-8 * 24 * time.Hour).In(loc).Format("2006-01-02 15:04:05")
	// P2：已下载 + 1 小时前抓过弹幕 → 什么都不应派发
	exec(`UPDATE video_parts SET video_download_path = 'videos/x.mp4', danmaku_downloaded_at = ? WHERE video_id = ? AND cid = 910002`, recent, vid)
	// P3：未下载 + 8 天前的弹幕 → 既要下载检查也要刷新弹幕
	exec(`UPDATE video_parts SET danmaku_downloaded_at = ? WHERE video_id = ? AND cid = 910003`, old, vid)

	deps.enqueuePartFollowUps(ctx, vid, parts, nowTime)

	if got := countJobs(t, db, queue.JobScanVideoLocalFile); got != 2 {
		t.Errorf("scan_video_local_file = %d, want 2（P1/P3 未下载）", got)
	}
	if got := countJobs(t, db, queue.JobDownloadDanmaku); got != 2 {
		t.Errorf("download_danmaku = %d, want 2（P1 未抓、P3 超过 7 天）", got)
	}
	rows, err := db.MainRead().QueryContext(ctx,
		`SELECT job_type, COALESCE(unique_key,''), payload FROM go_jobs
		 WHERE job_type IN (?, ?) ORDER BY job_type, unique_key`, queue.JobScanVideoLocalFile, queue.JobDownloadDanmaku)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var jobType, key, payload string
		if err := rows.Scan(&jobType, &key, &payload); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(key, jobType+":") {
			t.Errorf("unique_key = %q, want 前缀 %s:", key, jobType)
		}
		if jobType == queue.JobScanVideoLocalFile && !strings.Contains(payload, `"download":true`) {
			t.Errorf("scan payload = %s, want download=true", payload)
		}
	}
	rows.Close()
	// P2 的 part id 不应出现
	var p2ID int64
	if err := db.MainRead().QueryRowContext(ctx, `SELECT id FROM video_parts WHERE video_id = ? AND cid = 910002`, vid).Scan(&p2ID); err != nil {
		t.Fatal(err)
	}
	var p2Jobs int
	_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM go_jobs WHERE job_type IN (?, ?) AND unique_key LIKE ?`,
		queue.JobScanVideoLocalFile, queue.JobDownloadDanmaku, "%:"+fmt.Sprint(p2ID)).Scan(&p2Jobs)
	if p2Jobs != 0 {
		t.Errorf("已下载且近期抓过弹幕的 P2 不应派发任务，实际 %d", p2Jobs)
	}

	// 幂等：重复调用不新增
	deps.enqueuePartFollowUps(ctx, vid, parts, nowTime)
	if got := countJobs(t, db, queue.JobScanVideoLocalFile); got != 2 {
		t.Errorf("重复调用后 scan_video_local_file = %d, want 2（unique_key 去重）", got)
	}
	if got := countJobs(t, db, queue.JobDownloadDanmaku); got != 2 {
		t.Errorf("重复调用后 download_danmaku = %d, want 2", got)
	}

	// 关闭弹幕开关后，新分 P 只派发下载检查
	if err := deps.Settings.UpsertPartial(ctx, map[string]any{
		string(storage.SettingDanmakuDownloadEnabled): "off",
	}); err != nil {
		t.Fatal(err)
	}
	p4 := bilibili.VideoPart{Cid: 910004, Page: 4, Part: "P4", Duration: 10}
	if err := st.upsertVideoPart(ctx, vid, p4, now); err != nil {
		t.Fatal(err)
	}
	deps.enqueuePartFollowUps(ctx, vid, append(parts, p4), nowTime)
	if got := countJobs(t, db, queue.JobScanVideoLocalFile); got != 3 {
		t.Errorf("新增 P4 后 scan_video_local_file = %d, want 3", got)
	}
	if got := countJobs(t, db, queue.JobDownloadDanmaku); got != 2 {
		t.Errorf("danmaku 关闭时不应新增弹幕任务，实际 %d", got)
	}
}

// TestSyncFavoriteVideoItemTriggersPartSync 收藏夹同步新视频/分P数变化时必须派发 pull_video_info
// （旧版由 VideoUpdated → VideoPartUpdate 监听器完成），并修复 UP 头像重复派发。
// TestUpdateNoPartsValidVideoBackfillsExistingParts 验证存量补偿：
// 已有分 P 但 video_download_path 为空且无活动下载任务的视频会被补派 scan/download_danmaku，
// 且 24h 缓存避免重复入队。
func TestUpdateNoPartsValidVideoBackfillsExistingParts(t *testing.T) {
	ctx := context.Background()
	db, _ := newTestDB(t, false)
	clearMainTables(t, db)
	deps := testDeps(t, db, t.TempDir(), nil, nil)
	d := deps.normalize(nil)
	st := newJobStore(db)
	now := st.nowLocalAt(time.Now())
	const vid = int64(990101)
	if _, err := st.saveVideo(ctx, vid, map[string]any{"title": "存量分P测试", "bvid": "BV1BACKFILL"}, now); err != nil {
		t.Fatalf("saveVideo: %v", err)
	}
	if err := st.upsertVideoPart(ctx, vid, bilibili.VideoPart{Cid: 990102, Page: 1, Part: "P1", Duration: 10}, now); err != nil {
		t.Fatalf("upsertVideoPart: %v", err)
	}
	if err := d.updateNoPartsValidVideo(ctx, vid, true); err != nil {
		t.Fatalf("updateNoPartsValidVideo: %v", err)
	}
	if got := countJobs(t, db, queue.JobScanVideoLocalFile); got != 1 {
		t.Fatalf("scan_video_local_file=%d want 1", got)
	}
	if got := countJobs(t, db, queue.JobDownloadDanmaku); got != 1 {
		t.Fatalf("download_danmaku=%d want 1", got)
	}
	// 非 force 模式命中 24h 缓存，不重复派发
	if err := d.updateNoPartsValidVideo(ctx, vid, false); err != nil {
		t.Fatalf("updateNoPartsValidVideo cached: %v", err)
	}
	if got := countJobs(t, db, queue.JobScanVideoLocalFile); got != 1 {
		t.Fatalf("缓存保护失效: scan_video_local_file=%d want 1", got)
	}
}

func TestSyncFavoriteVideoItemTriggersPartSync(t *testing.T) {
	ctx := context.Background()
	db, _ := newTestDB(t, false)
	raw := testDeps(t, db, t.TempDir(), nil, nil)
	raw.Settings = storage.NewSettingsRepo(db)
	deps := raw.normalize(nil)
	st := newJobStore(db)
	var favID int64
	if err := db.MainRead().QueryRowContext(ctx, `SELECT id FROM favorite_lists ORDER BY id LIMIT 1`).Scan(&favID); err != nil {
		t.Fatalf("读取样本收藏夹失败: %v", err)
	}
	nowTime := time.Now()
	now := st.nowLocalAt(nowTime)
	media := bilibili.FavMedia{
		ID: 991001, Title: "新收藏视频", BVid: "BV1NEW991001", Page: 1, Duration: 60,
		Link: "bilibili://video/991001", Pubtime: nowTime.Unix(), FavTime: nowTime.Unix(),
	}
	if err := deps.syncFavoriteVideoItem(ctx, st, favID, media, nowTime, now); err != nil {
		t.Fatalf("syncFavoriteVideoItem: %v", err)
	}
	if got := countJobs(t, db, queue.JobPullVideoInfo); got != 1 {
		t.Errorf("新视频 pull_video_info = %d, want 1", got)
	}
	if got := countJobs(t, db, queue.JobDownloadComments); got != 1 {
		t.Errorf("新视频 download_comments = %d, want 1", got)
	}
	var payload string
	if err := db.MainRead().QueryRowContext(ctx,
		`SELECT payload FROM go_jobs WHERE job_type = ? ORDER BY id DESC LIMIT 1`, queue.JobPullVideoInfo).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(payload, "BV1NEW991001") {
		t.Errorf("pull_video_info payload = %s, want bvid BV1NEW991001", payload)
	}

	// 第二次同步同一视频（未创建、分P未变）：不再重复派发
	if err := deps.syncFavoriteVideoItem(ctx, st, favID, media, nowTime, now); err != nil {
		t.Fatal(err)
	}
	if got := countJobs(t, db, queue.JobPullVideoInfo); got != 1 {
		t.Errorf("重复同步 pull_video_info = %d, want 1", got)
	}
	if got := countJobs(t, db, queue.JobDownloadComments); got != 1 {
		t.Errorf("重复同步 download_comments = %d, want 1", got)
	}

	// 分P 数变化 → 重新拉取分P；但同一视频已有 pending 的 pull_video_info 时 unique_key 去重，
	// 不重复堆积相同视频的拉取任务。
	media.Page = 2
	if err := deps.syncFavoriteVideoItem(ctx, st, favID, media, nowTime, now); err != nil {
		t.Fatal(err)
	}
	if got := countJobs(t, db, queue.JobPullVideoInfo); got != 1 {
		t.Errorf("分P 变化后已有 pending 的同视频 pull_video_info = %d, want 1（unique_key 去重）", got)
	}

	// UP 头像：已有 coverables 时不再重复派发
	var coverID int64
	if err := db.MainRead().QueryRowContext(ctx, `SELECT id FROM covers LIMIT 1`).Scan(&coverID); err != nil {
		t.Fatalf("读取样本封面失败: %v", err)
	}
	upper := &bilibili.UserInfo{Mid: 424242, Name: "测试UP", Face: "https://example.com/face.jpg"}
	mediaUpper := bilibili.FavMedia{
		ID: 991002, Title: "带UP视频A", BVid: "BV1NEW991002", Page: 1, Duration: 30,
		Link: "bilibili://video/991002", Pubtime: nowTime.Unix(), FavTime: nowTime.Unix(), Upper: upper,
	}
	if err := deps.syncFavoriteVideoItem(ctx, st, favID, mediaUpper, nowTime, now); err != nil {
		t.Fatal(err)
	}
	coverJobs := countJobs(t, db, queue.JobDownloadCoverImage)
	if coverJobs != 1 {
		t.Fatalf("首次 UP 头像 download_cover_image = %d, want 1", coverJobs)
	}
	if _, err := db.MainWrite().ExecContext(ctx,
		`INSERT INTO coverables (cover_id, coverable_type, coverable_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		coverID, storage.CoverableTypeUpper, upper.Mid, now, now); err != nil {
		t.Fatalf("插入 coverables: %v", err)
	}
	mediaUpper2 := mediaUpper
	mediaUpper2.ID = 991003
	mediaUpper2.BVid = "BV1NEW991003"
	if err := deps.syncFavoriteVideoItem(ctx, st, favID, mediaUpper2, nowTime, now); err != nil {
		t.Fatal(err)
	}
	if got := countJobs(t, db, queue.JobDownloadCoverImage); got != coverJobs {
		t.Errorf("已有 UP 头像封面时重复派发 download_cover_image: %d -> %d", coverJobs, got)
	}
}

// TestPullVideoInfoEnqueuesFollowUps：pull_video_info 建分P后必须自动入队下载检查与弹幕下载。
func TestPullVideoInfoEnqueuesFollowUps(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/x/web-interface/view" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"aid":992001,"bvid":"BV1PULL992001","videos":2,"title":"拉取分P测试","pic":"","pubdate":1700000000,"desc":"d","state":0,"duration":30,"owner":{"mid":1,"name":"u","face":""},"stat":{"view":1,"reply":2},"pages":[` +
			`{"cid":950001,"page":1,"from":"vupload","part":"P1","duration":10},` +
			`{"cid":950002,"page":2,"from":"vupload","part":"P2","duration":20}]}}`))
	}))
	defer srv.Close()
	ctx := context.Background()
	db, _ := newTestDB(t, false)
	raw := testDeps(t, db, t.TempDir(), newTestClient(t, srv, nil), nil)
	raw.Settings = storage.NewSettingsRepo(db)
	deps := raw.normalize(nil)

	if err := deps.handlePullVideoInfo(ctx, &queue.Job{Payload: []byte(`{"bvid":"BV1PULL992001"}`)}); err != nil {
		t.Fatalf("handlePullVideoInfo: %v", err)
	}
	var parts int
	if err := db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM video_parts WHERE video_id = 992001`).Scan(&parts); err != nil {
		t.Fatal(err)
	}
	if parts != 2 {
		t.Fatalf("video_parts = %d, want 2", parts)
	}
	if got := countJobs(t, db, queue.JobScanVideoLocalFile); got != 2 {
		t.Errorf("scan_video_local_file = %d, want 2", got)
	}
	if got := countJobs(t, db, queue.JobDownloadDanmaku); got != 2 {
		t.Errorf("download_danmaku = %d, want 2", got)
	}
}

// TestUpdateNoPartsValidVideoEnqueuesFollowUps：每小时补建分P后也要触发下载与弹幕（旧版无分P视频的兜底链路）。
func TestUpdateNoPartsValidVideoEnqueuesFollowUps(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/x/web-interface/view" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"aid":992002,"bvid":"BV1NOPARTS992002","videos":6,"title":"无分P兜底","pic":"","pubdate":1700000000,"desc":"d","state":0,"duration":60,"owner":{"mid":1,"name":"u","face":""},"stat":{"view":1,"reply":2},"pages":[` +
			`{"cid":950101,"page":1,"from":"vupload","part":"P1","duration":10},` +
			`{"cid":950102,"page":2,"from":"vupload","part":"P2","duration":20}]}}`))
	}))
	defer srv.Close()
	ctx := context.Background()
	db, _ := newTestDB(t, false)
	raw := testDeps(t, db, t.TempDir(), newTestClient(t, srv, nil), nil)
	raw.Settings = storage.NewSettingsRepo(db)
	deps := raw.normalize(nil)
	st := newJobStore(db)
	if _, err := st.saveVideo(ctx, 992002, map[string]any{
		"title": "无分P兜底", "bvid": "BV1NOPARTS992002", "page": 1, "invalid": 0, "frozen": 0, "video_downloaded_num": 0,
	}, st.nowLocal()); err != nil {
		t.Fatalf("saveVideo: %v", err)
	}
	if err := deps.updateNoPartsValidVideo(ctx, 992002, true); err != nil {
		t.Fatalf("updateNoPartsValidVideo: %v", err)
	}
	var parts int
	if err := db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM video_parts WHERE video_id = 992002`).Scan(&parts); err != nil {
		t.Fatal(err)
	}
	if parts != 2 {
		t.Fatalf("补建 video_parts = %d, want 2", parts)
	}
	if got := countJobs(t, db, queue.JobScanVideoLocalFile); got != 2 {
		t.Errorf("scan_video_local_file = %d, want 2", got)
	}
	if got := countJobs(t, db, queue.JobDownloadDanmaku); got != 2 {
		t.Errorf("download_danmaku = %d, want 2", got)
	}
}
