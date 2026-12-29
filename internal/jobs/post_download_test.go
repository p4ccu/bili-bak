package jobs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/bilibili"
	"github.com/p4ccu/bili-bak/internal/media"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

func TestSchedulePostDownloadFollowUps(t *testing.T) {
	ctx := context.Background()
	db, _ := newTestDB(t, false)
	deps := testDeps(t, db, t.TempDir(), nil, nil)
	deps.Settings = storage.NewSettingsRepo(db)
	st := newJobStore(db)
	nowTime := time.Date(2026, 12, 28, 12, 0, 0, 0, storage.DefaultLocation())
	now := st.nowLocalAt(nowTime)

	// 订阅视频
	const subVideoID int64 = 991001
	const plainVideoID int64 = 991002
	for _, vid := range []int64{subVideoID, plainVideoID} {
		if _, err := st.saveVideo(ctx, vid, map[string]any{
			"title": "延迟刷新测试", "bvid": "BV1POSTTEST" + string(rune('0'+vid%10)), "cover": "http://example.com/c.jpg",
		}, now); err != nil {
			t.Fatalf("saveVideo %d: %v", vid, err)
		}
	}
	if _, err := db.MainWrite().ExecContext(ctx,
		`INSERT INTO subscriptions (id, type, mid, name, total, status, created_at, updated_at)
		 VALUES (991000, 'up', '12345', '测试订阅', '1', 1, ?, ?)`, now, now); err != nil {
		t.Fatalf("insert subscription: %v", err)
	}
	if _, err := db.MainWrite().ExecContext(ctx,
		`INSERT INTO subscription_videos (subscription_id, video_id, bvid, created_at, updated_at)
		 VALUES (991000, ?, 'BV1POSTTEST1', ?, ?)`, subVideoID, now, now); err != nil {
		t.Fatalf("insert subscription_videos: %v", err)
	}
	if err := st.upsertVideoPart(ctx, subVideoID, bilibili.VideoPart{Cid: 9910011, Page: 1, Part: "P1", Duration: 10}, now); err != nil {
		t.Fatalf("upsertVideoPart: %v", err)
	}
	var pid int64
	if err := db.MainRead().QueryRowContext(ctx, `SELECT id FROM video_parts WHERE video_id = ? AND cid = 9910011`, subVideoID).Scan(&pid); err != nil {
		t.Fatalf("read part: %v", err)
	}

	deps.schedulePostDownloadFollowUps(ctx, subVideoID, pid, nowTime)
	// 重复调用应被 unique_key 去重
	deps.schedulePostDownloadFollowUps(ctx, subVideoID, pid, nowTime)

	expect := func(jobType, keyPart string, delay time.Duration) {
		t.Helper()
		var count int
		var queueName, runAt, uniqueKey, payload string
		if err := db.MainRead().QueryRowContext(ctx,
			`SELECT COUNT(*), COALESCE(MIN(queue),''), COALESCE(MIN(run_at),''), COALESCE(MIN(unique_key),''), COALESCE(MIN(payload),'')
			 FROM go_jobs WHERE job_type = ?`, jobType).Scan(&count, &queueName, &runAt, &uniqueKey, &payload); err != nil {
			t.Fatalf("query %s: %v", jobType, err)
		}
		if count != 1 {
			t.Fatalf("%s jobs = %d, want 1（去重后）", jobType, count)
		}
		wantRunAt := storage.FormatJobTime(nowTime.Add(delay))
		if runAt != wantRunAt {
			t.Errorf("%s run_at = %q, want %q", jobType, runAt, wantRunAt)
		}
		if !strings.Contains(uniqueKey, keyPart) {
			t.Errorf("%s unique_key = %q, want contains %q", jobType, uniqueKey, keyPart)
		}
		if strings.TrimSpace(payload) == "" {
			t.Errorf("%s payload 为空", jobType)
		}
		_ = queueName
	}
	expect(queue.JobPullVideoInfo, ":post_download:", 2*time.Hour)
	expect(queue.JobDownloadComments, ":sub_after_download:", time.Hour)
	expect(queue.JobDownloadDanmaku, ":sub_after_download:", time.Hour)

	// 非订阅视频只安排 2h 后的播放量刷新
	deps.schedulePostDownloadFollowUps(ctx, plainVideoID, 0, nowTime)
	var plainPull int
	if err := db.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM go_jobs WHERE job_type = ? AND payload LIKE ?`,
		queue.JobPullVideoInfo, `%"video_id":991002%`).Scan(&plainPull); err != nil {
		t.Fatal(err)
	}
	if plainPull != 1 {
		t.Fatalf("非订阅视频 pull_video_info jobs = %d, want 1", plainPull)
	}
	var plainComments, plainDanmaku int
	_ = db.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM go_jobs WHERE job_type = ? AND payload LIKE ?`,
		queue.JobDownloadComments, `%"video_id":991002%`).Scan(&plainComments)
	_ = db.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM go_jobs WHERE job_type = ? AND payload LIKE ?`,
		queue.JobDownloadDanmaku, `%"video_id":991002%`).Scan(&plainDanmaku)
	if plainComments != 0 || plainDanmaku != 0 {
		t.Errorf("非订阅视频不应额外抓评论/弹幕: comments=%d danmaku=%d", plainComments, plainDanmaku)
	}
}

func TestSummarizeDownloadErrorExtractsErrorLine(t *testing.T) {
	raw := "[download]  1.0% of 20MiB\r[download]  50.0%\rERROR: unable to download video data: HTTP Error 424: Failed Dependency\r\n"
	err := &media.DownloadError{Kind: media.DownloadKindVideo, ExitCode: 1, Output: raw}
	got := summarizeDownloadError(err)
	if !strings.Contains(got, "HTTP Error 424") {
		t.Fatalf("summarizeDownloadError = %q, want 包含 HTTP Error 424", got)
	}
	if strings.Contains(got, "50.0%") {
		t.Fatalf("应剔除进度日志: %q", got)
	}
	if !shouldCleanupBrokenPartials(got) {
		t.Fatal("HTTP 424 应触发损坏分片清理")
	}
}

func TestRequeueLongDownloadOnContextEnd(t *testing.T) {
	ctx := context.Background()
	db, _ := newTestDB(t, false)
	deps := testDeps(t, db, t.TempDir(), nil, nil)
	deps.DownloadQueue = queue.NewDownloadQueueCoordinator(db)
	coord := deps.DownloadQueue
	id, _, err := coord.Enqueue(ctx, queue.DownloadQueueRequest{VideoID: 1, VideoPartID: 91})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := coord.MarkRunning(ctx, id); err != nil || !ok {
		t.Fatalf("MarkRunning = (%v,%v)", ok, err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if !deps.requeueLongDownloadOnContextEnd(canceled, id, errors.New("yt-dlp interrupted")) {
		t.Fatal("上下文取消时应归还下载槽位")
	}
	task, err := coord.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != queue.DownloadQueuePending || task.RetryCount != 0 {
		t.Fatalf("长任务中断后状态异常: status=%s retry=%d", task.Status, task.RetryCount)
	}
}

func TestCleanupBrokenPartialsRemovesOnlyPartFiles(t *testing.T) {
	dir := t.TempDir()
	media := filepath.Join(dir, "508539944.part495648238.mp4")
	partFile := media + ".f30120.mp4.part"
	otherPart := filepath.Join(dir, "other.mp4.part")
	if err := os.WriteFile(partFile, []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(media+".part", []byte("partial2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(otherPart, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	cleanupBrokenPartials(media)
	if _, err := os.Stat(partFile); !os.IsNotExist(err) {
		t.Fatalf("分片 .part 未删除: %v", err)
	}
	if _, err := os.Stat(media + ".part"); !os.IsNotExist(err) {
		t.Fatalf("终极 .part 未删除: %v", err)
	}
	if _, err := os.Stat(otherPart); err != nil {
		t.Fatalf("不应删除其他任务 .part: %v", err)
	}
}
