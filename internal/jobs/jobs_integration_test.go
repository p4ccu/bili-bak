package jobs

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/bilibili"
	"github.com/p4ccu/bili-bak/internal/config"
	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/media"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

func copyTestFile(t *testing.T, src, dst string) {
	t.Helper()
	in, err := os.Open(src)
	if err != nil {
		t.Fatalf("open %s: %v", src, err)
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
}

func newTestDB(t *testing.T, split bool) (*storage.DBManager, string) {
	t.Helper()
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "database.sqlite")
	commentsPath := filepath.Join(dir, "comments.sqlite")
	markerPath := filepath.Join(dir, "comments-db-split.json")
	copyTestFile(t, filepath.Join("..", "..", "testdata", "database_sample.sqlite"), mainPath)
	if split {
		copyTestFile(t, filepath.Join("..", "..", "testdata", "comments_sample.sqlite"), commentsPath)
		copyTestFile(t, filepath.Join("..", "..", "testdata", "comments-db-split.json"), markerPath)
	}
	db, err := storage.NewDBManager(storage.DBConfig{MainPath: mainPath, CommentsPath: commentsPath, MarkerPath: markerPath})
	if err != nil {
		t.Fatalf("NewDBManager: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.EnsureOperationalTables(context.Background()); err != nil {
		t.Fatalf("EnsureOperationalTables: %v", err)
	}
	return db, dir
}

func testLogger() *logger.Logger {
	return logger.New(io.Discard, 0)
}

func testConfig(publicRoot string) *config.Config {
	return &config.Config{
		StoragePublicPath: publicRoot,
		StorageAppPath:    filepath.Dir(publicRoot),
		DanmakuPath:       filepath.Join(publicRoot, "danmaku"),
		HumanReadableDir:  filepath.Join(publicRoot, "medias"),
		AppTimezone:       "Asia/Shanghai",
	}
}

func newTestClient(t *testing.T, srv *httptest.Server, breaker *bilibili.CircuitBreaker) *bilibili.Client {
	t.Helper()
	cookie := ".bilibili.com\tTRUE\t/\tFALSE\t2000000000\tDedeUserID\t12345\n"
	cfg := bilibili.Config{
		APIHost: srv.URL, AppAPIHost: srv.URL, WebHost: srv.URL,
		CookieProvider: bilibili.StaticCookieProvider(cookie),
		HTTPClient:     srv.Client(),
		LimiterCfg:     &bilibili.LimiterConfig{RequestsPerSecond: 1000, Burst: 100, Jitter: 0},
		Breaker:        breaker,
		Sleep:          func(ctx context.Context, d time.Duration) error { return nil },
		MaxAttempts:    1,
	}
	return bilibili.NewClient(cfg)
}

func testDeps(t *testing.T, db *storage.DBManager, dir string, client *bilibili.Client, runner media.ProcessRunner) Deps {
	t.Helper()
	publicRoot := filepath.Join(dir, "storage", "app", "public")
	_ = os.MkdirAll(filepath.Join(publicRoot, "videos"), 0o755)
	_ = os.MkdirAll(filepath.Join(publicRoot, "images"), 0o755)
	_ = os.MkdirAll(filepath.Join(publicRoot, "danmaku"), 0o755)
	_ = os.MkdirAll(filepath.Join(publicRoot, "medias"), 0o755)
	return Deps{
		DB: db, Config: testConfig(publicRoot), Logger: testLogger(), Bilibili: client,
		Runners: runner, StoragePublic: publicRoot,
		StorageApp: filepath.Dir(publicRoot), DanmakuPath: filepath.Join(publicRoot, "danmaku"),
		HumanReadableDir: filepath.Join(publicRoot, "medias"),
	}
}

type fakeRunner struct {
	mu    sync.Mutex
	write bool
	runs  int
}

func (r *fakeRunner) Run(ctx context.Context, spec media.CommandSpec) (media.ProcessResult, error) {
	r.mu.Lock()
	r.runs++
	write := r.write
	r.mu.Unlock()
	if write {
		for i := 0; i+1 < len(spec.Args); i++ {
			if spec.Args[i] == "-o" {
				path := spec.Args[i+1]
				_ = os.MkdirAll(filepath.Dir(path), 0o755)
				_ = os.WriteFile(path, []byte("fake-video-bytes"), 0o644)
			}
		}
	}
	return media.ProcessResult{ExitCode: 0, Output: "ok"}, nil
}

func TestRegisterAllAndScheduler(t *testing.T) {
	db, _ := newTestDB(t, false)
	dir := t.TempDir()
	deps := testDeps(t, db, dir, nil, nil)
	reg := queue.NewRegistry()
	pool, err := queue.NewPool(db, reg, queue.PoolOptions{Logger: testLogger()})
	if err != nil {
		t.Fatal(err)
	}
	sched, err := queue.NewScheduler(queue.SchedulerOptions{Settings: storage.NewSettingsRepo(db), Locks: queue.NewLockStore(db), Logger: testLogger()})
	if err != nil {
		t.Fatal(err)
	}
	deps.Scheduler = sched
	RegisterAll(pool, deps)
	for _, jt := range append(queue.AllJobTypes(), queue.OpsJobTypes()...) {
		if _, ok := reg.Handler(jt); !ok {
			t.Fatalf("handler not registered: %s", jt)
		}
	}
	handlers := sched.Handlers()
	if len(handlers) != 18 {
		t.Fatalf("scheduler handlers = %d, want 18 (%v)", len(handlers), handlers)
	}
	for _, def := range queue.ScheduledTasks {
		found := false
		for _, h := range handlers {
			if h == def.Key {
				found = true
			}
		}
		if !found {
			t.Fatalf("scheduler missing %s", def.Key)
		}
	}
}

func TestSyncFilterDownloadQueueFlow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/x/v3/fav/folder/created/list":
			_, _ = w.Write([]byte(`{"code":0,"data":{"count":1,"has_more":false,"list":[{"id":910001,"fid":910001,"mid":12345,"title":"测试收藏夹","cover":"http://example.com/c.jpg","media_count":1,"ctime":1700000000,"mtime":1700000100}]}}`))
		case "/x/v3/fav/resource/list":
			_, _ = w.Write([]byte(`{"code":0,"data":{"has_more":false,"medias":[{"id":910002,"type":2,"title":"过滤器测试视频","cover":"http://example.com/v.jpg","intro":"intro","page":1,"duration":120,"upper":{"mid":12345,"name":"UP","face":"http://example.com/face.jpg"},"attr":0,"cnt_info":{"play":10},"link":"bilibili://video/910002","pubtime":1700000000,"fav_time":1700000200,"bvid":"BV1TEST910002"}]}}`))
		case "/x/web-interface/view":
			_, _ = w.Write([]byte(`{"code":0,"data":{"aid":910002,"bvid":"BV1TEST910002","videos":1,"title":"过滤器测试视频","pic":"http://example.com/v.jpg","pubdate":1700000000,"desc":"intro","state":0,"duration":120,"owner":{"mid":12345,"name":"UP","face":"http://example.com/face.jpg"},"stat":{"view":10,"reply":2},"pages":[{"cid":910022,"page":1,"from":"vupload","part":"P1","duration":120,"dimension":{"width":1920,"height":1080,"rotate":0}}]}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	db, _ := newTestDB(t, false)
	dir := t.TempDir()
	client := newTestClient(t, srv, nil)
	runner := &fakeRunner{write: true}
	deps := testDeps(t, db, dir, client, runner)
	pool, err := queue.NewPool(db, queue.NewRegistry(), queue.PoolOptions{Logger: testLogger()})
	if err != nil {
		t.Fatal(err)
	}
	RegisterAll(pool, deps)
	ctx := context.Background()
	reg := pool.Registry()

	// 收藏夹同步
	h, _ := reg.Handler(queue.JobUpdateFavList)
	if err := h(ctx, &queue.Job{Type: queue.JobUpdateFavList, Payload: []byte(`{}`)}); err != nil {
		t.Fatalf("update_fav_list: %v", err)
	}
	var title string
	if err := db.MainRead().QueryRowContext(ctx, `SELECT title FROM favorite_lists WHERE id = 910001`).Scan(&title); err != nil || title != "测试收藏夹" {
		t.Fatalf("favorite list not synced: %q err=%v", title, err)
	}
	// 同步一页视频
	h, _ = reg.Handler(queue.JobUpdateFavVideos)
	if err := h(ctx, &queue.Job{Type: queue.JobUpdateFavVideos, Payload: []byte(`{"fav":910001,"page":1}`)}); err != nil {
		t.Fatalf("update_fav_videos: %v", err)
	}
	var bvid string
	if err := db.MainRead().QueryRowContext(ctx, `SELECT bvid FROM videos WHERE id = 910002`).Scan(&bvid); err != nil || bvid != "BV1TEST910002" {
		t.Fatalf("video not synced: %q err=%v", bvid, err)
	}
	var pivot int
	if err := db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM favorite_list_videos WHERE favorite_list_id=910001 AND video_id=910002`).Scan(&pivot); err != nil || pivot != 1 {
		t.Fatalf("pivot missing: %d err=%v", pivot, err)
	}
	// 拉取分 P
	h, _ = reg.Handler(queue.JobPullVideoInfo)
	if err := h(ctx, &queue.Job{Type: queue.JobPullVideoInfo, Payload: []byte(`{"bvid":"BV1TEST910002"}`)}); err != nil {
		t.Fatalf("pull_video_info: %v", err)
	}
	var partID int64
	if err := db.MainRead().QueryRowContext(ctx, `SELECT id FROM video_parts WHERE video_id=910002 AND cid=910022`).Scan(&partID); err != nil {
		t.Fatalf("part not synced: %v", err)
	}

	// 入队前过滤：name_exclude 命中则不写 download_queue
	settings := storage.NewSettingsRepo(db)
	if err := settings.UpsertPartial(ctx, map[string]any{
		string(storage.SettingNameExclude): map[string]any{"type": "contains", "contains": "过滤器", "regex": ""},
	}); err != nil {
		t.Fatal(err)
	}
	h, _ = reg.Handler(queue.JobScanVideoLocalFile)
	if err := h(ctx, &queue.Job{Type: queue.JobScanVideoLocalFile, Payload: []byte(fmt.Sprintf(`{"video_part_id":%d,"download":true}`, partID))}); err != nil {
		t.Fatalf("scan filtered: %v", err)
	}
	var cnt int
	_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM download_queue WHERE video_part_id=?`, partID).Scan(&cnt)
	if cnt != 0 {
		t.Fatalf("filtered video was enqueued: %d", cnt)
	}
	// 关闭 name_exclude 后成功入队：duration 120min 修复也验证（120s 不应被 120min 过滤）
	if err := settings.UpsertPartial(ctx, map[string]any{
		string(storage.SettingNameExclude):          map[string]any{"type": "off", "contains": "", "regex": ""},
		string(storage.SettingDurationVideoExclude): map[string]any{"type": "120min", "custom_duration": 0},
	}); err != nil {
		t.Fatal(err)
	}
	if err := h(ctx, &queue.Job{Type: queue.JobScanVideoLocalFile, Payload: []byte(fmt.Sprintf(`{"video_part_id":%d,"download":true}`, partID))}); err != nil {
		t.Fatalf("scan enqueue: %v", err)
	}
	var dqID int64
	var dqStatus string
	if err := db.MainRead().QueryRowContext(ctx, `SELECT id, status FROM download_queue WHERE video_part_id=?`, partID).Scan(&dqID, &dqStatus); err != nil || dqStatus != "pending" {
		t.Fatalf("download_queue pending missing: id=%d status=%q err=%v", dqID, dqStatus, err)
	}
	// ProcessDownloadQueue 分发 download_video
	h, _ = reg.Handler(queue.JobTriggerProcessDownloadQueue)
	if err := h(ctx, &queue.Job{Type: queue.JobTriggerProcessDownloadQueue, Payload: []byte(`{}`)}); err != nil {
		t.Fatalf("process queue: %v", err)
	}
	_ = db.MainRead().QueryRowContext(ctx, `SELECT status FROM download_queue WHERE id=?`, dqID).Scan(&dqStatus)
	if dqStatus != "running" {
		t.Fatalf("download_queue status=%q want running", dqStatus)
	}
	var jobID int64
	var jobPayload string
	if err := db.MainRead().QueryRowContext(ctx, `SELECT id, payload FROM go_jobs WHERE job_type=? ORDER BY id DESC LIMIT 1`, queue.JobDownloadVideo).Scan(&jobID, &jobPayload); err != nil {
		t.Fatalf("download_video job missing: %v", err)
	}
	// 执行 DownloadVideoJob（fake yt-dlp 写文件）
	h, _ = reg.Handler(queue.JobDownloadVideo)
	if err := h(ctx, &queue.Job{ID: jobID, Type: queue.JobDownloadVideo, Payload: []byte(jobPayload)}); err != nil {
		t.Fatalf("download_video: %v", err)
	}
	_ = db.MainRead().QueryRowContext(ctx, `SELECT status FROM download_queue WHERE id=?`, dqID).Scan(&dqStatus)
	if dqStatus != "done" {
		t.Fatalf("download_queue status=%q want done", dqStatus)
	}
	var relPath string
	if err := db.MainRead().QueryRowContext(ctx, `SELECT video_download_path FROM video_parts WHERE id=?`, partID).Scan(&relPath); err != nil || relPath != "videos/910002.part910022.mp4" {
		t.Fatalf("video_download_path=%q err=%v", relPath, err)
	}
	abs := filepath.Join(deps.StoragePublic, relPath)
	if _, err := os.Stat(abs); err != nil {
		t.Fatalf("downloaded file missing: %v", err)
	}
	if _, err := os.Stat(abs + ".hash"); err != nil {
		t.Fatalf("hash sidecar missing: %v", err)
	}
	if runner.runs == 0 {
		t.Fatal("yt-dlp fake runner not called")
	}
	// 新下载完成自动入队移动端转码任务（iOS 播放副本）
	var transcodeJobs int
	if err := db.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM go_jobs WHERE job_type = ? AND payload LIKE ?`,
		queue.JobTranscodeVideo, fmt.Sprintf(`%%"video_part_id":%d%%`, partID)).Scan(&transcodeJobs); err != nil || transcodeJobs != 1 {
		t.Fatalf("新下载分 P 应自动入队 transcode_video: count=%d err=%v", transcodeJobs, err)
	}
}

func wbiNavJSON() string {
	return `{"code":0,"data":{"isLogin":true,"mid":12345,"uname":"u","wbi_img":{"img_url":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`
}

func appendVarint(dst []byte, v uint64) []byte {
	var buf [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(buf[:], v)
	return append(dst, buf[:n]...)
}

func appendFieldVarint(dst []byte, field int, v uint64) []byte {
	dst = appendVarint(dst, uint64(field<<3|0))
	return appendVarint(dst, v)
}

func appendFieldBytes(dst []byte, field int, b []byte) []byte {
	dst = appendVarint(dst, uint64(field<<3|2))
	dst = appendVarint(dst, uint64(len(b)))
	return append(dst, b...)
}

func oneDanmakuProtobuf() []byte {
	elem := make([]byte, 0)
	elem = appendFieldVarint(elem, 1, 42)       // id
	elem = appendFieldVarint(elem, 2, 1200)     // progress
	elem = appendFieldVarint(elem, 3, 1)        // mode
	elem = appendFieldVarint(elem, 5, 16777215) // color
	elem = appendFieldBytes(elem, 7, []byte("hello danmaku"))
	return appendFieldBytes(nil, 1, elem)
}

func TestCommentsDanmakuAndManualUpdateTimestamp(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/web-interface/nav":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(wbiNavJSON()))
		case "/x/web-interface/view":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"data":{"aid":920002,"bvid":"BV1TEST920002","videos":1,"title":"评论弹幕测试","pic":"","pubdate":1700000000,"desc":"","state":0,"duration":100,"owner":{"mid":1,"name":"u","face":""},"stat":{"view":1000,"reply":20},"pages":[{"cid":920022,"page":1,"from":"vupload","part":"P1","duration":100}]}}`))
		case "/x/v2/reply/wbi/main":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"data":{"replies":[{"rpid":920003,"oid":920002,"mid":77,"root":0,"parent":0,"like":3,"ctime":1700000000,"rcount":0,"member":{"uname":"user77","avatar":""},"content":{"message":"hello comment","pictures":[],"emote":{}}}],"cursor":{"is_end":true,"next":0},"all_count":1}}`))
		case "/x/v2/dm/wbi/web/seg.so":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(oneDanmakuProtobuf())
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	db, _ := newTestDB(t, true)
	dir := t.TempDir()
	client := newTestClient(t, srv, nil)
	deps := testDeps(t, db, dir, client, nil)
	ctx := context.Background()
	// 插入视频与分 P + legacy danmaku
	_, err := db.MainWrite().ExecContext(ctx, `INSERT INTO videos (id, link, title, intro, cover, bvid, pubtime, attr, invalid, frozen, cache_image, page, created_at, updated_at, video_downloaded_num, duration, type, audio_downloaded_num, view, comments_updated_at)
		VALUES (920002, 'l', '评论弹幕测试', '', '', 'BV1TEST920002', '2024-01-01 00:00:00', 0, 0, 0, '', 1, '2024-01-01 00:00:00', '2024-01-01 00:00:00', 0, 100, 2, 0, 0, '2025-01-01 00:00:00')`)
	if err != nil {
		t.Fatal(err)
	}
	res, err := db.MainWrite().ExecContext(ctx, `INSERT INTO video_parts (video_id, cid, page, "from", part, duration, vid, weblink, width, height, rotate, first_frame, created_at, updated_at) VALUES (920002, 920022, 1, 'vupload', 'P1', 100, '', '', 0, 0, 0, '', '2024-01-01 00:00:00', '2024-01-01 00:00:00')`)
	if err != nil {
		t.Fatal(err)
	}
	partID, _ := res.LastInsertId()
	if _, err := db.MainWrite().ExecContext(ctx, `INSERT INTO danmaku (cid, video_id, progress, mode, color, content, created_at) VALUES (920022, 920002, 100, 1, 16777215, 'legacy', '2024-01-01 00:00:00')`); err != nil {
		t.Fatalf("insert legacy danmaku: %v", err)
	}

	pool, _ := queue.NewPool(db, queue.NewRegistry(), queue.PoolOptions{Logger: testLogger()})
	RegisterAll(pool, deps)
	reg := pool.Registry()
	h, _ := reg.Handler(queue.JobDownloadComments)
	if err := h(ctx, &queue.Job{Type: queue.JobDownloadComments, Payload: []byte(`{"video_id":920002,"limit":5,"sleep":0,"queue_name":"fast"}`)}); err != nil {
		t.Fatalf("download_comments: %v", err)
	}
	commentDB, err := db.CommentReadDB()
	if err != nil {
		t.Fatal(err)
	}
	var content string
	if err := commentDB.QueryRowContext(ctx, `SELECT content FROM comments WHERE rpid=920003`).Scan(&content); err != nil || content != "hello comment" {
		t.Fatalf("comment not written to comment DB: %q err=%v", content, err)
	}
	var uname string
	if err := commentDB.QueryRowContext(ctx, `SELECT uname FROM comment_users WHERE mid=77`).Scan(&uname); err != nil || uname != "user77" {
		t.Fatalf("comment user not written: %q err=%v", uname, err)
	}
	assertCommentTimestampUnchanged := func(stage string) {
		var unchanged int
		if err := db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM videos WHERE id=920002 AND comments_updated_at='2025-01-01 00:00:00'`).Scan(&unchanged); err != nil || unchanged != 1 {
			t.Fatalf("%s changed comments_updated_at (unchanged=%d err=%v)", stage, unchanged, err)
		}
	}
	assertCommentTimestampUnchanged("download_comments")

	h, _ = reg.Handler(queue.JobDownloadDanmaku)
	if err := h(ctx, &queue.Job{Type: queue.JobDownloadDanmaku, Payload: []byte(fmt.Sprintf(`{"video_part_id":%d}`, partID))}); err != nil {
		t.Fatalf("download_danmaku: %v", err)
	}
	filePath := filepath.Join(deps.DanmakuPath, "920022.json.gz")
	raw, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("danmaku file missing: %v", err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	unzipped, _ := io.ReadAll(zr)
	_ = zr.Close()
	if !strings.Contains(string(unzipped), "hello danmaku") || !strings.Contains(string(unzipped), "legacy") {
		t.Fatalf("danmaku file merged content unexpected: %s", unzipped)
	}
	var count int64
	var dbPath string
	if err := db.MainRead().QueryRowContext(ctx, `SELECT count, path FROM danmaku_files WHERE cid=920022`).Scan(&count, &dbPath); err != nil || count != 2 || dbPath != "danmaku/920022.json.gz" {
		t.Fatalf("danmaku_files count=%d path=%q err=%v", count, dbPath, err)
	}
	var legacyCount int
	_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM danmaku WHERE cid=920022`).Scan(&legacyCount)
	if legacyCount != 0 {
		t.Fatalf("legacy danmaku not cleaned: %d", legacyCount)
	}
	var dlAt sqlNullString
	if err := db.MainRead().QueryRowContext(ctx, `SELECT danmaku_downloaded_at FROM video_parts WHERE id=?`, partID).Scan(&dlAt); err != nil || !dlAt.Valid || dlAt.String == "" {
		t.Fatalf("danmaku_downloaded_at not set: %+v err=%v", dlAt, err)
	}
	assertCommentTimestampUnchanged("download_danmaku")
}

type sqlNullString struct {
	String string
	Valid  bool
}

func (n *sqlNullString) Scan(v any) error {
	if v == nil {
		n.String, n.Valid = "", false
		return nil
	}
	switch x := v.(type) {
	case string:
		n.String, n.Valid = x, true
	case []byte:
		n.String, n.Valid = string(x), true
	case time.Time:
		n.String, n.Valid = x.In(storage.DefaultLocation()).Format("2006-01-02 15:04:05"), true
	default:
		if b, ok := v.(interface{ String() string }); ok {
			n.String, n.Valid = b.String(), true
		}
	}
	return nil
}

func TestFrozenNotificationAnd412Breaker(t *testing.T) {
	var mode atomic.Int32
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if mode.Load() == 412 {
			w.WriteHeader(http.StatusPreconditionFailed)
			_, _ = w.Write([]byte(`{"code":-412,"message":"risk"}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":-404,"message":"nothing"}`))
	}))
	defer srv.Close()
	db, _ := newTestDB(t, false)
	dir := t.TempDir()
	breaker := bilibili.NewCircuitBreaker(bilibili.BreakerConfig{BaseCooldown: time.Hour, MaxCooldown: time.Hour})
	client := newTestClient(t, srv, breaker)
	deps := testDeps(t, db, dir, client, nil)
	pool, _ := queue.NewPool(db, queue.NewRegistry(), queue.PoolOptions{Logger: testLogger()})
	RegisterAll(pool, deps)
	reg := pool.Registry()
	ctx := context.Background()
	_, err := db.MainWrite().ExecContext(ctx, `INSERT INTO videos (id, link, title, intro, cover, bvid, pubtime, attr, invalid, frozen, cache_image, page, created_at, updated_at, video_downloaded_num, duration, type, audio_downloaded_num, view)
		VALUES (930002, 'l', 'frozen test', '', '', 'BV1FROZEN930002', '2024-01-01 00:00:00', 0, 0, 0, '', 1, '2024-01-01 00:00:00', '2024-01-01 00:00:00', 1, 100, 2, 0, 0)`)
	if err != nil {
		t.Fatal(err)
	}
	h, _ := reg.Handler(queue.JobPullVideoInfo)
	if err := h(ctx, &queue.Job{Type: queue.JobPullVideoInfo, Payload: []byte(`{"bvid":"BV1FROZEN930002"}`)}); err != nil {
		t.Fatalf("pull 404: %v", err)
	}
	var invalid, frozen int
	if err := db.MainRead().QueryRowContext(ctx, `SELECT invalid, frozen FROM videos WHERE id=930002`).Scan(&invalid, &frozen); err != nil || invalid != 1 || frozen != 1 {
		t.Fatalf("invalid=%d frozen=%d err=%v", invalid, frozen, err)
	}
	var n int
	if err := db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM go_jobs WHERE job_type=?`, queue.JobNotifyVideoFrozen).Scan(&n); err != nil || n != 1 {
		t.Fatalf("notify_video_frozen jobs=%d err=%v", n, err)
	}
	// 412 熔断：第一次失败返回 error 且打开 breaker，第二次不再请求上游
	mode.Store(412)
	before := calls.Load()
	h, _ = reg.Handler(queue.JobUpdateFavList)
	if err := h(ctx, &queue.Job{Type: queue.JobUpdateFavList, Payload: []byte(`{}`)}); err == nil {
		t.Fatal("expected 412 error")
	}
	if !breaker.Open() {
		t.Fatal("breaker should be open after 412")
	}
	afterFirst := calls.Load()
	if afterFirst <= before {
		t.Fatal("expected upstream call on 412")
	}
	if err := h(ctx, &queue.Job{Type: queue.JobUpdateFavList, Payload: []byte(`{}`)}); err == nil {
		t.Fatal("expected circuit open error")
	}
	if calls.Load() != afterFirst {
		t.Fatal("breaker open but upstream was still called")
	}
}

var _ = json.Marshal

func clearMainTables(t *testing.T, db *storage.DBManager) {
	t.Helper()
	if _, err := db.MainWrite().Exec(`PRAGMA foreign_keys=OFF`); err != nil {
		t.Fatal(err)
	}
	tables := []string{
		"download_queue", "favorite_list_videos", "subscription_videos", "video_parts", "audio_parts",
		"coverables", "danmaku", "danmaku_files", "videos", "favorite_lists", "subscriptions", "upper", "go_jobs", "go_locks", "go_cache",
	}
	for _, table := range tables {
		if _, err := db.MainWrite().Exec(`DELETE FROM ` + table); err != nil {
			t.Fatalf("delete %s: %v", table, err)
		}
	}
	if _, err := db.MainWrite().Exec(`PRAGMA foreign_keys=ON`); err != nil {
		t.Fatal(err)
	}
}

func TestSchedulerCommentsDownloadDefaults(t *testing.T) {
	db, _ := newTestDB(t, true)
	clearMainTables(t, db)
	ctx := context.Background()
	_, err := db.MainWrite().ExecContext(ctx, `INSERT INTO videos (id, link, title, intro, cover, bvid, pubtime, attr, invalid, frozen, cache_image, page, created_at, updated_at, video_downloaded_num, duration, type, audio_downloaded_num, view, comments_updated_at)
		VALUES (940002, 'l', 'scheduler comments', '', '', 'BV1SCHED940002', '2024-01-01 00:00:00', 0, 0, 0, '', 1, '2024-01-01 00:00:00', '2024-01-01 00:00:00', 0, 100, 2, 0, 0, NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = db.MainWrite().ExecContext(ctx, `DELETE FROM settings WHERE name = 'comment_download_config'`)
	dir := t.TempDir()
	settings := storage.NewSettingsRepo(db)
	deps := testDeps(t, db, dir, nil, nil)
	settingsRepo := storage.NewSettingsRepo(db)
	sched, err := queue.NewScheduler(queue.SchedulerOptions{Settings: settingsRepo, Locks: queue.NewLockStore(db), Logger: testLogger()})
	if err != nil {
		t.Fatal(err)
	}
	if err := WireScheduler(sched, deps); err != nil {
		t.Fatal(err)
	}
	executed, err := sched.RunTask(ctx, "comments_download")
	if err != nil || !executed {
		t.Fatalf("RunTask comments_download: executed=%v err=%v", executed, err)
	}
	var payload string
	if err := db.MainRead().QueryRowContext(ctx, `SELECT payload FROM go_jobs WHERE job_type = ? ORDER BY id DESC LIMIT 1`, queue.JobDownloadComments).Scan(&payload); err != nil {
		t.Fatalf("download_comments job missing: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(payload), &parsed); err != nil {
		t.Fatal(err)
	}
	if n, _ := anyInt64(parsed["limit"]); n != 20 {
		t.Fatalf("default polling limit=%v want 20 (payload=%s)", parsed["limit"], payload)
	}
	if parsed["queue_name"] != queue.QueueCommentsBatch || parsed["sleep"] != float64(0) {
		t.Fatalf("unexpected polling payload: %s", payload)
	}
	var updated int
	if err := db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM videos WHERE id=940002 AND comments_updated_at IS NOT NULL`).Scan(&updated); err != nil || updated != 1 {
		t.Fatalf("polling schedule did not update comments_updated_at: %d err=%v", updated, err)
	}
	// 显式 incremental=0 → null（自适应）
	_, _ = db.MainWrite().ExecContext(ctx, `DELETE FROM go_jobs`)
	_, _ = db.MainWrite().ExecContext(ctx, `UPDATE videos SET comments_updated_at = NULL WHERE id = 940002`)
	if err := settings.UpsertPartial(ctx, map[string]any{
		"comment_download_config": map[string]any{"auto_update": true, "percent": 3, "incremental": 0},
	}); err != nil {
		t.Fatal(err)
	}
	executed, err = sched.RunTask(ctx, "comments_download")
	if err != nil || !executed {
		t.Fatalf("RunTask comments_download(0): executed=%v err=%v", executed, err)
	}
	if err := db.MainRead().QueryRowContext(ctx, `SELECT payload FROM go_jobs WHERE job_type = ? ORDER BY id DESC LIMIT 1`, queue.JobDownloadComments).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	parsed = nil
	if err := json.Unmarshal([]byte(payload), &parsed); err != nil {
		t.Fatal(err)
	}
	if v, exists := parsed["limit"]; !exists || v != nil {
		t.Fatalf("incremental=0 limit=%v exists=%v want null (payload=%s)", v, exists, payload)
	}
	// update_fav_videos 04:00 让位全量：不产生任务
	_, _ = db.MainWrite().ExecContext(ctx, `DELETE FROM go_jobs`)
	fixed := time.Date(2026, 12, 26, 4, 30, 0, 0, storage.DefaultLocation())
	deps2 := deps
	deps2.Now = func() time.Time { return fixed }
	if err := WireScheduler(sched, deps2); err != nil {
		t.Fatal(err)
	}
	if _, err := sched.RunTask(ctx, "update_fav_videos"); err != nil {
		t.Fatal(err)
	}
	var cnt int
	_ = db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM go_jobs WHERE job_type = ?`, queue.JobUpdateFavVideos).Scan(&cnt)
	if cnt != 0 {
		t.Fatalf("update_fav_videos at 04:xx enqueued %d jobs, want 0", cnt)
	}
}

func TestDownloadCoverImageJob(t *testing.T) {
	pngBytes, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer srv.Close()
	db, _ := newTestDB(t, false)
	dir := t.TempDir()
	client := newTestClient(t, srv, nil)
	runner := &fakeRunner{}
	deps := testDeps(t, db, dir, client, runner)
	pool, _ := queue.NewPool(db, queue.NewRegistry(), queue.PoolOptions{Logger: testLogger()})
	if err := RegisterAll(pool, deps); err != nil {
		t.Fatal(err)
	}
	h, _ := pool.Registry().Handler(queue.JobDownloadCoverImage)
	payload := fmt.Sprintf(`{"url":"%s/cover.png","type":"video","model_type":"video","model_id":950002}`, srv.URL)
	if err := h(context.Background(), &queue.Job{Type: queue.JobDownloadCoverImage, Payload: []byte(payload)}); err != nil {
		t.Fatalf("download_cover_image: %v", err)
	}
	var coverID int64
	var path, mime string
	if err := db.MainRead().QueryRowContext(context.Background(), `SELECT c.id, c.path, c.mime_type FROM covers c JOIN coverables cab ON cab.cover_id=c.id WHERE cab.coverable_type=? AND cab.coverable_id=950002`, storage.CoverableTypeVideo).Scan(&coverID, &path, &mime); err != nil {
		t.Fatalf("cover/pivot missing: %v", err)
	}
	if path != "images/cover.png" || mime != "image/png" {
		t.Fatalf("cover path=%q mime=%q", path, mime)
	}
	if _, err := os.Stat(filepath.Join(deps.StoragePublic, path)); err != nil {
		t.Fatalf("cover file missing: %v", err)
	}
	var rebuild int
	if err := db.MainRead().QueryRowContext(context.Background(), `SELECT COUNT(*) FROM go_jobs WHERE job_type=?`, queue.JobRebuildVideosCache).Scan(&rebuild); err != nil || rebuild != 1 {
		t.Fatalf("rebuild job=%d err=%v", rebuild, err)
	}
}

func TestAllScheduledHandlersExecute(t *testing.T) {
	db, _ := newTestDB(t, false)
	dir := t.TempDir()
	deps := testDeps(t, db, dir, nil, nil)
	settings := storage.NewSettingsRepo(db)
	sched, err := queue.NewScheduler(queue.SchedulerOptions{Settings: settings, Locks: queue.NewLockStore(db), Logger: testLogger()})
	if err != nil {
		t.Fatal(err)
	}
	if err := WireScheduler(sched, deps); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, def := range queue.ScheduledTasks {
		if _, err := sched.RunTask(ctx, def.Key); err != nil {
			t.Fatalf("scheduler task %s failed: %v", def.Key, err)
		}
	}
}
