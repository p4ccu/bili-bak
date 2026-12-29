package jobs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/bilibili"
	"github.com/p4ccu/bili-bak/internal/media"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

type dlTestRunner struct {
	mu    sync.Mutex
	calls int
	seen  []media.CommandSpec
	fn    func(ctx context.Context, spec media.CommandSpec) (media.ProcessResult, error)
}

func (r *dlTestRunner) Run(ctx context.Context, spec media.CommandSpec) (media.ProcessResult, error) {
	r.mu.Lock()
	r.calls++
	fn := r.fn
	r.seen = append(r.seen, spec)
	r.mu.Unlock()
	if fn != nil {
		return fn(ctx, spec)
	}
	return media.ProcessResult{ExitCode: 0, Output: "ok"}, nil
}

func (r *dlTestRunner) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

func dlSavePathArg(args []string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-o" {
			return args[i+1]
		}
	}
	return ""
}

type dlJobFixture struct {
	db         *storage.DBManager
	d          *Deps
	qc         *queue.DownloadQueueCoordinator
	settings   *storage.SettingsRepo
	publicRoot string
	base       time.Time
	videoID    int64
	partID     int64
	cid        int64
	st         *jobStore
}

func newDLJobFixture(t *testing.T, title string, r media.ProcessRunner) *dlJobFixture {
	t.Helper()
	db, _ := newTestDB(t, false)
	clearMainTables(t, db)
	dir := t.TempDir()
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, storage.DefaultLocation())
	deps := testDeps(t, db, dir, nil, r)
	deps.Now = func() time.Time { return base }
	qc := queue.NewDownloadQueueCoordinator(db)
	qc.SetClock(func() time.Time { return base })
	deps.DownloadQueue = qc
	settings := storage.NewSettingsRepo(db)
	deps.Settings = settings
	ctx := context.Background()
	if err := settings.UpsertPartial(ctx, map[string]any{
		string(storage.SettingVideoDownloadEnabled):          "on",
		string(storage.SettingNameExclude):                   map[string]any{"type": "off", "contains": "", "regex": ""},
		string(storage.SettingSizeExclude):                   map[string]any{"type": "off", "custom_size": 0},
		string(storage.SettingDurationVideoExclude):          map[string]any{"type": "off", "custom_duration": 0},
		string(storage.SettingDurationVideoPartExclude):      map[string]any{"type": "off", "custom_duration": 0},
		string(storage.SettingFavTimeExclude):                map[string]any{"type": "off", "custom_date": ""},
		string(storage.SettingFavExclude):                    map[string]any{"enabled": false, "selected": []any{}},
		string(storage.SettingMultiPartitionDownloadEnabled): "on",
	}); err != nil {
		t.Fatalf("reset filter settings: %v", err)
	}
	st := newJobStore(db)
	now := st.nowLocalAt(base)
	const videoID, cid = int64(960001), int64(960002)
	if _, err := st.saveVideo(ctx, videoID, map[string]any{
		"title": title, "bvid": "BV1DL960001", "duration": 120, "cover": "", "intro": "",
	}, now); err != nil {
		t.Fatalf("saveVideo: %v", err)
	}
	if err := st.upsertVideoPart(ctx, videoID, bilibili.VideoPart{Cid: cid, Page: 1, Part: "P1", Duration: 120}, now); err != nil {
		t.Fatalf("upsertVideoPart: %v", err)
	}
	var partID int64
	if err := db.MainRead().QueryRowContext(ctx, `SELECT id FROM video_parts WHERE video_id=? AND cid=?`, videoID, cid).Scan(&partID); err != nil {
		t.Fatalf("query part id: %v", err)
	}
	return &dlJobFixture{
		db: db, d: deps.normalize(nil), qc: qc, settings: settings,
		publicRoot: deps.StoragePublic, base: base, videoID: videoID, partID: partID, cid: cid, st: st,
	}
}

func (f *dlJobFixture) enqueueVideo(t *testing.T, partID int64) int64 {
	t.Helper()
	dqID, _, err := f.qc.Enqueue(context.Background(), queue.DownloadQueueRequest{
		Type: queue.DownloadQueueTypeVideo, VideoID: f.videoID, VideoPartID: partID,
	})
	if err != nil {
		t.Fatalf("enqueue download_queue: %v", err)
	}
	return dqID
}

func (f *dlJobFixture) videoJob(partID, dqID int64) *queue.Job {
	return &queue.Job{Type: queue.JobDownloadVideo, Payload: []byte(fmt.Sprintf(
		`{"video_part_id":%d,"download_queue_id":%d}`, partID, dqID))}
}

func (f *dlJobFixture) videoAbs(cid int64) string {
	rel := media.VideoPartRelativePath(f.videoID, cid)
	return media.AbsoluteFromRelative(f.publicRoot, rel)
}

func TestDownloadVideoExecutionFilterSkipAndMissingTargets(t *testing.T) {
	runner := &dlTestRunner{}
	f := newDLJobFixture(t, "广告测试视频", runner)
	ctx := context.Background()
	if err := f.settings.UpsertPartial(ctx, map[string]any{
		string(storage.SettingNameExclude): map[string]any{"type": "contains", "contains": "广告", "regex": ""},
	}); err != nil {
		t.Fatal(err)
	}
	dqID := f.enqueueVideo(t, f.partID)
	if err := f.d.handleDownloadVideo(ctx, f.videoJob(f.partID, dqID)); err != nil {
		t.Fatalf("handleDownloadVideo: %v", err)
	}
	if runner.count() != 0 {
		t.Fatalf("过滤命中不应调用 yt-dlp, calls=%d", runner.count())
	}
	task, err := f.qc.Get(ctx, dqID)
	if err != nil || task.Status != queue.DownloadQueueDone {
		t.Fatalf("过滤命中后队列状态=%q err=%v, want done", task.Status, err)
	}
	var downloadedAt any
	if err := f.db.MainRead().QueryRowContext(ctx, `SELECT video_downloaded_at FROM video_parts WHERE id=?`, f.partID).Scan(&downloadedAt); err != nil {
		t.Fatal(err)
	}
	if downloadedAt != nil {
		t.Fatalf("过滤命中不应标记 downloaded_at: %v", downloadedAt)
	}

	missingID := f.enqueueVideo(t, 888881)
	if err := f.d.handleDownloadVideo(ctx, f.videoJob(888881, missingID)); err != nil {
		t.Fatalf("missing part handler err=%v", err)
	}
	task, _ = f.qc.Get(ctx, missingID)
	if task.Status != queue.DownloadQueueFailed || !strings.Contains(task.ErrorMsg, "VideoPart not found") {
		t.Fatalf("missing part task = %+v", task)
	}

	if _, err := f.db.MainWrite().ExecContext(ctx, `UPDATE videos SET invalid=1 WHERE id=?`, f.videoID); err != nil {
		t.Fatal(err)
	}
	if err := f.st.upsertVideoPart(ctx, f.videoID, bilibili.VideoPart{Cid: 960011, Page: 2, Part: "P2", Duration: 120}, f.st.nowLocalAt(f.base)); err != nil {
		t.Fatal(err)
	}
	var invalidPartID int64
	if err := f.db.MainRead().QueryRowContext(ctx, `SELECT id FROM video_parts WHERE video_id=? AND cid=?`, f.videoID, 960011).Scan(&invalidPartID); err != nil {
		t.Fatal(err)
	}
	invalidDQ := f.enqueueVideo(t, invalidPartID)
	if err := f.d.handleDownloadVideo(ctx, f.videoJob(invalidPartID, invalidDQ)); err != nil {
		t.Fatal(err)
	}
	task, _ = f.qc.Get(ctx, invalidDQ)
	if task.Status != queue.DownloadQueueFailed || !strings.Contains(task.ErrorMsg, "video invalid") {
		t.Fatalf("invalid video task = %+v", task)
	}
}

func TestDownloadVideoHashSidecarSkipAndMissingHashRedownload(t *testing.T) {
	runner := &dlTestRunner{}
	f := newDLJobFixture(t, "哈希判定测试", runner)
	ctx := context.Background()

	abs := f.videoAbs(f.cid)
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte("existing-video"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeSHA256Sidecar(abs); err != nil {
		t.Fatal(err)
	}
	dqID := f.enqueueVideo(t, f.partID)
	if err := f.d.handleDownloadVideo(ctx, f.videoJob(f.partID, dqID)); err != nil {
		t.Fatalf("handle existing: %v", err)
	}
	if runner.count() != 0 {
		t.Fatalf("有效文件+hash 不应重新下载, calls=%d", runner.count())
	}
	var downloadedPath string
	var downloadedNum int64
	if err := f.db.MainRead().QueryRowContext(ctx, `SELECT video_download_path FROM video_parts WHERE id=?`, f.partID).Scan(&downloadedPath); err != nil {
		t.Fatal(err)
	}
	if downloadedPath != media.VideoPartRelativePath(f.videoID, f.cid) {
		t.Fatalf("video_download_path=%q", downloadedPath)
	}
	if err := f.db.MainRead().QueryRowContext(ctx, `SELECT video_downloaded_num FROM videos WHERE id=?`, f.videoID).Scan(&downloadedNum); err != nil || downloadedNum != 1 {
		t.Fatalf("video_downloaded_num=%d err=%v, want 1", downloadedNum, err)
	}
	task, _ := f.qc.Get(ctx, dqID)
	if task.Status != queue.DownloadQueueDone {
		t.Fatalf("existing file task status=%q", task.Status)
	}

	const newCid = int64(960003)
	if err := f.st.upsertVideoPart(ctx, f.videoID, bilibili.VideoPart{Cid: newCid, Page: 2, Part: "P2", Duration: 120}, f.st.nowLocalAt(f.base)); err != nil {
		t.Fatal(err)
	}
	var newPartID int64
	if err := f.db.MainRead().QueryRowContext(ctx, `SELECT id FROM video_parts WHERE video_id=? AND cid=?`, f.videoID, newCid).Scan(&newPartID); err != nil {
		t.Fatal(err)
	}
	newAbs := f.videoAbs(newCid)
	if err := os.WriteFile(newAbs, []byte("stale-without-hash"), 0o644); err != nil {
		t.Fatal(err)
	}
	runner.fn = func(_ context.Context, spec media.CommandSpec) (media.ProcessResult, error) {
		savePath := dlSavePathArg(spec.Args)
		if savePath == "" {
			t.Fatalf("yt-dlp args 缺少 -o: %v", spec.Args)
		}
		if err := os.MkdirAll(filepath.Dir(savePath), 0o755); err != nil {
			return media.ProcessResult{}, err
		}
		if err := os.WriteFile(savePath, []byte("fresh-downloaded-video"), 0o644); err != nil {
			return media.ProcessResult{}, err
		}
		return media.ProcessResult{ExitCode: 0, Output: "ok"}, nil
	}
	newDQ := f.enqueueVideo(t, newPartID)
	if err := f.d.handleDownloadVideo(ctx, f.videoJob(newPartID, newDQ)); err != nil {
		t.Fatalf("handle missing hash: %v", err)
	}
	if runner.count() != 1 {
		t.Fatalf("缺 .hash 应触发下载, calls=%d", runner.count())
	}
	if data, err := os.ReadFile(newAbs); err != nil || string(data) != "fresh-downloaded-video" {
		t.Fatalf("下载结果文件异常: %q err=%v", data, err)
	}
	if fi, err := os.Stat(newAbs + media.HashFileSuffix); err != nil || fi.Size() == 0 {
		t.Fatalf("成功下载后应写入 .hash 侧车: fi=%v err=%v", fi, err)
	}
	task, _ = f.qc.Get(ctx, newDQ)
	if task.Status != queue.DownloadQueueDone {
		t.Fatalf("redownload task status=%q", task.Status)
	}
}

func TestDownloadVideoFailureRetryAndPartialCleanup(t *testing.T) {
	runner := &dlTestRunner{}
	f := newDLJobFixture(t, "下载失败重试测试", runner)
	ctx := context.Background()
	dqID := f.enqueueVideo(t, f.partID)
	savePath := f.videoAbs(f.cid)
	unrelated := filepath.Join(filepath.Dir(savePath), "other-video.part")
	call := 0
	runner.fn = func(_ context.Context, spec media.CommandSpec) (media.ProcessResult, error) {
		call++
		sp := dlSavePathArg(spec.Args)
		if err := os.MkdirAll(filepath.Dir(sp), 0o755); err != nil {
			return media.ProcessResult{}, err
		}
		if err := os.WriteFile(sp+".part", []byte("partial"), 0o644); err != nil {
			return media.ProcessResult{}, err
		}
		if err := os.WriteFile(sp+".temp.part", []byte("partial2"), 0o644); err != nil {
			return media.ProcessResult{}, err
		}
		if err := os.WriteFile(unrelated, []byte("keep"), 0o644); err != nil {
			return media.ProcessResult{}, err
		}
		switch call {
		case 1:
			return media.ProcessResult{ExitCode: 1, Output: "[download] 10%\nERROR: HTTP Error 416: Requested Range Not Satisfiable\n"}, nil
		case 2:
			return media.ProcessResult{ExitCode: 1, Output: "ERROR: network timeout\n"}, nil
		default:
			return media.ProcessResult{ExitCode: 1, Output: "ERROR: final failure\n"}, nil
		}
	}

	// 第 1 次：HTTP 416 触发损坏分片清理，队列进入 retry 1 pending。
	if err := f.d.handleDownloadVideo(ctx, f.videoJob(f.partID, dqID)); err != nil {
		t.Fatalf("first failure handler err=%v", err)
	}
	task, _ := f.qc.Get(ctx, dqID)
	if task.Status != queue.DownloadQueuePending || task.RetryCount != 1 ||
		!strings.HasPrefix(task.ErrorMsg, "[retry 1]") || !strings.Contains(task.ErrorMsg, "HTTP Error 416") {
		t.Fatalf("第 1 次失败后 task = %+v", task)
	}
	for _, cleaned := range []string{savePath + ".part", savePath + ".temp.part"} {
		if _, err := os.Stat(cleaned); !os.IsNotExist(err) {
			t.Fatalf("416 后应清理分片 %s, err=%v", cleaned, err)
		}
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatalf("不应删除无关任务分片: %v", err)
	}

	// 第 2 次：普通网络错误不清理 .part，保留断点续传；队列 retry 2 pending。
	if err := f.d.handleDownloadVideo(ctx, f.videoJob(f.partID, dqID)); err != nil {
		t.Fatalf("second failure handler err=%v", err)
	}
	task, _ = f.qc.Get(ctx, dqID)
	if task.Status != queue.DownloadQueuePending || task.RetryCount != 2 ||
		!strings.HasPrefix(task.ErrorMsg, "[retry 2]") || !strings.Contains(task.ErrorMsg, "network timeout") {
		t.Fatalf("第 2 次失败后 task = %+v", task)
	}
	if _, err := os.Stat(savePath + ".part"); err != nil {
		t.Fatalf("普通错误应保留 .part 续传: %v", err)
	}

	// 第 3 次：达到 MAX_RETRIES=3 → failed，保留最后错误原文。
	if err := f.d.handleDownloadVideo(ctx, f.videoJob(f.partID, dqID)); err != nil {
		t.Fatalf("third failure handler err=%v", err)
	}
	task, _ = f.qc.Get(ctx, dqID)
	if task.Status != queue.DownloadQueueFailed || task.RetryCount != 3 ||
		!strings.Contains(task.ErrorMsg, "final failure") || strings.HasPrefix(task.ErrorMsg, "[retry") || task.CompletedAt.IsZero() {
		t.Fatalf("第 3 次失败后 task = %+v", task)
	}
	if runner.count() != 3 {
		t.Fatalf("runner calls=%d want 3", runner.count())
	}
	if shouldCleanupBrokenPartials("HTTP Error 424: Failed Dependency") == false ||
		shouldCleanupBrokenPartials("普通错误") == true {
		t.Fatal("shouldCleanupBrokenPartials 判定异常")
	}
}

func TestProcessDownloadQueueConcurrencySlotsMissingPartAndRollback(t *testing.T) {
	ctx := context.Background()
	f := newDLJobFixture(t, "队列并发测试", &dlTestRunner{})
	if _, err := f.db.MainWrite().ExecContext(ctx, `DELETE FROM go_jobs`); err != nil {
		t.Fatal(err)
	}
	partIDs := []int64{f.partID}
	for i := 2; i <= 12; i++ {
		cid := int64(961000 + i)
		if err := f.st.upsertVideoPart(ctx, f.videoID, bilibili.VideoPart{
			Cid: cid, Page: i, Part: fmt.Sprintf("P%d", i), Duration: 120,
		}, f.st.nowLocalAt(f.base)); err != nil {
			t.Fatalf("seed part %d: %v", i, err)
		}
		var pid int64
		if err := f.db.MainRead().QueryRowContext(ctx, `SELECT id FROM video_parts WHERE video_id=? AND cid=?`, f.videoID, cid).Scan(&pid); err != nil {
			t.Fatal(err)
		}
		partIDs = append(partIDs, pid)
	}
	for _, pid := range partIDs {
		f.enqueueVideo(t, pid)
	}
	if err := f.d.processDownloadQueue(ctx); err != nil {
		t.Fatalf("processDownloadQueue: %v", err)
	}
	running, err := f.qc.RunningCount(ctx)
	if err != nil || running != 10 {
		t.Fatalf("running=%d err=%v, want 10（并发槽位）", running, err)
	}
	var pendingCount, runningCount int
	if err := f.db.MainRead().QueryRowContext(ctx, `SELECT
		SUM(CASE WHEN status='pending' THEN 1 ELSE 0 END),
		SUM(CASE WHEN status='running' THEN 1 ELSE 0 END) FROM download_queue`).Scan(&pendingCount, &runningCount); err != nil {
		t.Fatal(err)
	}
	if pendingCount != 2 || runningCount != 10 {
		t.Fatalf("download_queue pending=%d running=%d, want 2/10", pendingCount, runningCount)
	}
	var jobCount int
	if err := f.db.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM go_jobs WHERE job_type = ? AND status = 'pending'`, queue.JobDownloadVideo).Scan(&jobCount); err != nil {
		t.Fatal(err)
	}
	if jobCount != 10 {
		t.Fatalf("download_video jobs=%d want 10", jobCount)
	}

	// 缺失 video_part → failed；缺失 audio_part → failed。
	f2 := newDLJobFixture(t, "队列缺失引用测试", &dlTestRunner{})
	missingDQ := f2.enqueueVideo(t, 888889)
	if err := f2.d.processDownloadQueue(ctx); err != nil {
		t.Fatalf("process missing video part: %v", err)
	}
	task, _ := f2.qc.Get(ctx, missingDQ)
	if task.Status != queue.DownloadQueueFailed || !strings.Contains(task.ErrorMsg, "VideoPart not found") {
		t.Fatalf("missing video part task = %+v", task)
	}
	audioDQ, _, err := f2.qc.Enqueue(ctx, queue.DownloadQueueRequest{
		Type: queue.DownloadQueueTypeAudio, VideoID: f2.videoID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f2.d.processDownloadQueue(ctx); err != nil {
		t.Fatalf("process missing audio part: %v", err)
	}
	task, _ = f2.qc.Get(ctx, audioDQ)
	if task.Status != queue.DownloadQueueFailed || !strings.Contains(task.ErrorMsg, "AudioPart not found") {
		t.Fatalf("missing audio part task = %+v", task)
	}

	// 入队异常回滚：MarkRunning 后 enqueue 返回错误必须归还 pending。
	f3 := newDLJobFixture(t, "入队异常回滚", &dlTestRunner{})
	rbDQ := f3.enqueueVideo(t, f3.partID)
	brokenDB, _ := newTestDB(t, false)
	_ = brokenDB.Close()
	brokenPool, err := queue.NewPool(brokenDB, queue.NewRegistry(), queue.PoolOptions{Logger: testLogger()})
	if err != nil {
		t.Fatalf("NewPool broken: %v", err)
	}
	f3.d.Queue = brokenPool
	if err := f3.d.processDownloadQueue(ctx); err == nil {
		t.Fatal("入队失败 processDownloadQueue 应返回错误")
	}
	task, _ = f3.qc.Get(ctx, rbDQ)
	if task.Status != queue.DownloadQueuePending || task.RetryCount != 0 {
		t.Fatalf("入队失败后任务应回滚 pending/retry=0: %+v", task)
	}
	if running, _ := f3.qc.RunningCount(ctx); running != 0 {
		t.Fatalf("回滚后 running=%d want 0", running)
	}
	var rolledJobs int
	if err := f3.db.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM go_jobs WHERE job_type = ?`, queue.JobDownloadVideo).Scan(&rolledJobs); err != nil || rolledJobs != 0 {
		t.Fatalf("回滚后不应残留 download_video job: count=%d err=%v", rolledJobs, err)
	}
}

// 回归：视频不可访问（UP 主设为仅自己可见等，B 站 62012 → yt-dlp 抛 KeyError('bvid')）
// 属于永久性失败：直接把 download_queue 标记 failed（不进入重试），给出可读中文原因，
// 并保留 yt-dlp 原始错误行便于排查。
func TestDownloadVideoInaccessibleErrorFailsImmediately(t *testing.T) {
	const output = "ERROR: 17MU2zPEcg: An extractor error has occurred. (caused by KeyError('bvid')); " +
		"please report this issue on https://github.com/yt-dlp/yt-dlp/issues?q= , filling out the " +
		"appropriate issue template. Confirm you are on the latest version using yt-dlp -U\n"
	runner := &dlTestRunner{fn: func(_ context.Context, _ media.CommandSpec) (media.ProcessResult, error) {
		return media.ProcessResult{ExitCode: 1, Output: output}, nil
	}}
	f := newDLJobFixture(t, "【直播回放】仅自己可见", runner)
	ctx := context.Background()
	dqID := f.enqueueVideo(t, f.partID)
	if err := f.d.handleDownloadVideo(ctx, f.videoJob(f.partID, dqID)); err != nil {
		t.Fatalf("handleDownloadVideo: %v", err)
	}
	task, err := f.qc.Get(ctx, dqID)
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != queue.DownloadQueueFailed {
		t.Fatalf("status=%q, want failed（不可访问错误不应进入重试）", task.Status)
	}
	if task.RetryCount != 0 {
		t.Errorf("RetryCount=%d, want 0", task.RetryCount)
	}
	if !strings.Contains(task.ErrorMsg, "视频不可访问") || !strings.Contains(task.ErrorMsg, "KeyError('bvid')") {
		t.Errorf("ErrorMsg=%q, want 含可读原因并保留 yt-dlp 原始错误行", task.ErrorMsg)
	}
	if task.CompletedAt.IsZero() {
		t.Error("failed 应写入 completed_at")
	}
	if runner.count() != 1 {
		t.Errorf("runner calls=%d, want 1", runner.count())
	}
}
