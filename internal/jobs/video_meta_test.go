package jobs

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

func TestApplyVideoViewField(t *testing.T) {
	cases := []struct {
		name         string
		hasSource    bool
		view         int64
		exists       bool
		existingView int64
		wantSet      bool
		want         int64
	}{
		{name: "无上游统计不写入", hasSource: false, view: 0, exists: true, existingView: 100, wantSet: false},
		{name: "上游为零且已有正数时保留", hasSource: true, view: 0, exists: true, existingView: 100, wantSet: false},
		{name: "上游为正数时更新", hasSource: true, view: 200, exists: true, existingView: 100, wantSet: true, want: 200},
		{name: "新视频零播放可写入", hasSource: true, view: 0, exists: false, wantSet: true, want: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fields := map[string]any{}
			applyVideoViewField(fields, tc.hasSource, tc.view, tc.exists, tc.existingView)
			v, ok := fields["view"]
			if ok != tc.wantSet {
				t.Fatalf("view 写入 = %v(%v), want set=%v", ok, v, tc.wantSet)
			}
			if tc.wantSet && v.(int64) != tc.want {
				t.Fatalf("view = %v, want %d", v, tc.want)
			}
		})
	}
}

func TestSyncUpSubscriptionPreservesViewAndEnqueuesCover(t *testing.T) {
	cursorResp := `{"code":0,"data":{"has_next":false,"item":[
		{"aid":990301,"bvid":"BV1OLDMETA001","title":"旧视频","pic":"http://example.com/old.jpg","duration":60,"pubdate":1700000000,"stat":{"view":0}},
		{"aid":990302,"bvid":"BV1NEWMETA002","title":"新视频","pic":"http://example.com/new.jpg","duration":60,"pubdate":1700000000,"stat":{"view":321}}
	]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/x/web-interface/card":
			_, _ = w.Write([]byte(`{"code":0,"data":null}`))
		case "/x/v2/space/archive/cursor":
			_, _ = w.Write([]byte(cursorResp))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	db, _ := newTestDB(t, false)
	deps := testDeps(t, db, t.TempDir(), newTestClient(t, srv, nil), nil)
	st := newJobStore(db)
	nowTime := time.Now()
	now := st.nowLocalAt(nowTime)

	if _, err := db.MainWrite().ExecContext(ctx,
		`INSERT INTO subscriptions (id, type, mid, name, total, status, created_at, updated_at) VALUES (?, 'up', ?, ?, '0', 1, ?, ?)`,
		990300, "12345", "UP测试", now, now); err != nil {
		t.Fatalf("insert subscription: %v", err)
	}
	if _, err := st.saveVideo(ctx, 990301, map[string]any{
		"title": "旧视频", "cover": "http://example.com/old.jpg", "bvid": "BV1OLDMETA001", "view": int64(12345),
	}, now); err != nil {
		t.Fatalf("save existing video: %v", err)
	}
	sub := &subscriptionState{ID: 990300, Type: "up", Mid: "12345", Name: "UP测试", Total: "0"}
	if err := deps.syncUpSubscription(ctx, st, sub, false, now); err != nil {
		t.Fatalf("syncUpSubscription: %v", err)
	}

	var oldView int64
	var oldCover string
	if err := db.MainRead().QueryRowContext(ctx, `SELECT view, cover FROM videos WHERE id = 990301`).Scan(&oldView, &oldCover); err != nil {
		t.Fatal(err)
	}
	if oldView != 12345 {
		t.Errorf("已有视频 view = %d, want 12345（上游零统计不得清零）", oldView)
	}
	if oldCover != "http://example.com/old.jpg" {
		t.Errorf("已有视频 cover = %q, want 保留原值", oldCover)
	}
	var newView int64
	if err := db.MainRead().QueryRowContext(ctx, `SELECT view FROM videos WHERE id = 990302`).Scan(&newView); err != nil {
		t.Fatal(err)
	}
	if newView != 321 {
		t.Errorf("新视频 view = %d, want 321", newView)
	}
	for _, id := range []int64{990301, 990302} {
		var n int
		if err := db.MainRead().QueryRowContext(ctx,
			`SELECT COUNT(*) FROM go_jobs WHERE job_type = ? AND payload LIKE ?`,
			queue.JobDownloadCoverImage, `%"model_id":`+strconv.FormatInt(id, 10)+`}`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Errorf("video %d download_cover_image jobs = %d, want 1", id, n)
		}
	}
	var pullJobs int
	if err := db.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM go_jobs WHERE job_type = ? AND payload LIKE ?`,
		queue.JobPullVideoInfo, `%BV1NEWMETA002%`).Scan(&pullJobs); err != nil {
		t.Fatal(err)
	}
	if pullJobs != 1 {
		t.Errorf("新视频 pull_video_info jobs = %d, want 1", pullJobs)
	}

	// 第二次同步：待处理封面任务按 unique_key 去重；已有播放量保持 12345。
	if err := deps.syncUpSubscription(ctx, st, sub, false, now); err != nil {
		t.Fatalf("second syncUpSubscription: %v", err)
	}
	var allView int64
	_ = db.MainRead().QueryRowContext(ctx, `SELECT view FROM videos WHERE id = 990301`).Scan(&allView)
	if allView != 12345 {
		t.Errorf("二次同步后 view = %d, want 12345", allView)
	}
	var coverJobs int
	_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM go_jobs WHERE job_type = ?`, queue.JobDownloadCoverImage).Scan(&coverJobs)
	if coverJobs != 2 {
		t.Errorf("二次同步后 download_cover_image jobs = %d, want 2（unique_key 去重）", coverJobs)
	}
}

func TestPullVideoInfoPreservesCoverAndViewThenEnqueuesCover(t *testing.T) {
	mu := &sync.Mutex{}
	infoResp := `{"code":0,"data":{"aid":990401,"bvid":"BV1PULLMETA01","videos":1,"title":"旧标题","pic":"http://example.com/pull.jpg","pubdate":1700000000,"desc":"d","state":0,"duration":60,"owner":{"mid":12345,"name":"UP","face":"http://example.com/face.jpg"},"stat":{"view":0},"pages":[{"cid":9904011,"page":1,"from":"vupload","part":"P1","duration":60}]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/x/web-interface/view" {
			mu.Lock()
			resp := infoResp
			mu.Unlock()
			_, _ = w.Write([]byte(resp))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	ctx := context.Background()
	db, _ := newTestDB(t, false)
	rawDeps := testDeps(t, db, t.TempDir(), newTestClient(t, srv, nil), nil)
	deps := *rawDeps.normalize(nil)
	st := newJobStore(db)
	now := st.nowLocalAt(time.Now())
	if _, err := st.saveVideo(ctx, 990401, map[string]any{
		"title": "旧标题", "cover": "http://example.com/pull.jpg", "bvid": "BV1PULLMETA01", "view": int64(777),
	}, now); err != nil {
		t.Fatalf("save video: %v", err)
	}
	if err := deps.handlePullVideoInfo(ctx, &queue.Job{Payload: []byte(`{"bvid":"BV1PULLMETA01"}`)}); err != nil {
		t.Fatalf("handlePullVideoInfo: %v", err)
	}
	var view int64
	var cover string
	if err := db.MainRead().QueryRowContext(ctx, `SELECT view, cover FROM videos WHERE id = 990401`).Scan(&view, &cover); err != nil {
		t.Fatal(err)
	}
	if view != 777 {
		t.Errorf("view = %d, want 777（上游 view=0 不得覆盖）", view)
	}
	if cover != "http://example.com/pull.jpg" {
		t.Errorf("cover = %q, want 保留原值", cover)
	}
	var coverJobs int
	if err := db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM go_jobs WHERE job_type = ? AND payload LIKE ?`,
		queue.JobDownloadCoverImage, `%"model_id":990401}`).Scan(&coverJobs); err != nil {
		t.Fatal(err)
	}
	if coverJobs != 1 {
		t.Errorf("同 URL 但缺少本地封面时 download_cover_image jobs = %d, want 1", coverJobs)
	}

	// 上游未返回 pic 且统计缺失时：不覆盖已有封面/播放量。
	mu.Lock()
	infoResp = strings.Replace(infoResp, `"stat":{"view":0}`, `"stat":null`, 1)
	infoResp = strings.Replace(infoResp, `"pic":"http://example.com/pull.jpg"`, `"pic":""`, 1)
	mu.Unlock()
	if err := deps.handlePullVideoInfo(ctx, &queue.Job{Payload: []byte(`{"bvid":"BV1PULLMETA01"}`)}); err != nil {
		t.Fatalf("second handlePullVideoInfo: %v", err)
	}
	_ = db.MainRead().QueryRowContext(ctx, `SELECT view, cover FROM videos WHERE id = 990401`).Scan(&view, &cover)
	if view != 777 || cover != "http://example.com/pull.jpg" {
		t.Errorf("after empty upstream: view=%d cover=%q, want 777/%q", view, cover, "http://example.com/pull.jpg")
	}
}

// 回归：订阅封面（UP 头像）变化时同步刷新本地封面；URL 未变时不重复派发。
func TestSyncUpSubscriptionRefreshesChangedUpperCover(t *testing.T) {
	var mu sync.Mutex
	face := "http://example.com/face-old.jpg"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/x/web-interface/card":
			mu.Lock()
			f := face
			mu.Unlock()
			_, _ = w.Write([]byte(`{"code":0,"data":{"card":{"mid":12345,"name":"UP测试","face":"` + f + `","sign":"s"}}}`))
		case "/x/v2/space/archive/cursor":
			_, _ = w.Write([]byte(`{"code":0,"data":{"has_next":false,"item":[]}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	db, _ := newTestDB(t, false)
	clearMainTables(t, db)
	deps := testDeps(t, db, t.TempDir(), newTestClient(t, srv, nil), nil)
	d := deps.normalize(nil)
	st := newJobStore(db)
	now := st.nowLocalAt(time.Now())
	if _, err := db.MainWrite().ExecContext(ctx,
		`INSERT INTO subscriptions (id, type, mid, name, total, status, created_at, updated_at) VALUES (?, 'up', ?, ?, '0', 1, ?, ?)`,
		990600, "12345", "UP测试", now, now); err != nil {
		t.Fatalf("insert subscription: %v", err)
	}
	// 已有本地封面：covers.url 为旧头像 URL。
	if _, err := db.MainWrite().ExecContext(ctx,
		`INSERT INTO covers (id, type, url, filename, path, mime_type, size, width, height, created_at)
		 VALUES (990600, 'subscription', 'http://example.com/face-old.jpg', 'face-old.webp', 'images/face-old.webp', 'image/webp', 1, 1, 1, '2024-01-01 00:00:00')`); err != nil {
		t.Fatalf("insert cover: %v", err)
	}
	if _, err := db.MainWrite().ExecContext(ctx,
		`INSERT INTO coverables (id, cover_id, coverable_type, coverable_id, created_at, updated_at)
		 VALUES (990600, 990600, ?, 990600, '2024-01-01 00:00:00', '2024-01-01 00:00:00')`,
		storage.CoverableTypeSubscription); err != nil {
		t.Fatalf("insert coverable: %v", err)
	}
	coverJobs := func() int {
		t.Helper()
		var n int
		if err := db.MainRead().QueryRowContext(ctx,
			`SELECT COUNT(*) FROM go_jobs WHERE job_type = ? AND payload LIKE ?`,
			queue.JobDownloadCoverImage, `%"model_type":"subscription"%`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	sub := &subscriptionState{ID: 990600, Type: "up", Mid: "12345", Name: "UP测试", Total: "0"}
	if err := d.syncUpSubscription(ctx, st, sub, false, now); err != nil {
		t.Fatalf("syncUpSubscription: %v", err)
	}
	if got := coverJobs(); got != 0 {
		t.Errorf("UP 头像未变不应派发 download_cover_image: %d, want 0", got)
	}
	mu.Lock()
	face = "http://example.com/face-new.jpg"
	mu.Unlock()
	if err := d.syncUpSubscription(ctx, st, sub, false, now); err != nil {
		t.Fatalf("syncUpSubscription(头像变化): %v", err)
	}
	if got := coverJobs(); got != 1 {
		t.Errorf("UP 头像变化应派发 download_cover_image: %d, want 1", got)
	}
	var payload string
	if err := db.MainRead().QueryRowContext(ctx,
		`SELECT payload FROM go_jobs WHERE job_type = ? AND payload LIKE ?`,
		queue.JobDownloadCoverImage, `%"model_type":"subscription"%`).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(payload, `"url":"http://example.com/face-new.jpg"`) ||
		!strings.Contains(payload, `"type":"subscription"`) {
		t.Errorf("subscription cover payload = %s", payload)
	}
}
