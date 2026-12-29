package jobs

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/bilibili"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

func TestAdaptiveCommentLimitAndStatHelpers(t *testing.T) {
	cases := []struct {
		view, reply int64
		want        int
	}{
		{0, 0, 20}, {9, 0, 21}, {10, 0, 22}, {1_000_000_000_000, 0, 44},
		{1_000_000_000_000_000_000, 1_000_000_000_000_000_000, 96},
		{1000, 100, 32}, {100, 10, 27},
	}
	for _, tc := range cases {
		if got := adaptiveCommentLimit(tc.view, tc.reply); got != tc.want {
			t.Errorf("adaptiveCommentLimit(%d,%d)=%d want %d", tc.view, tc.reply, got, tc.want)
		}
	}
	if v := infoStatView(nil); v != 0 {
		t.Fatal("infoStatView(nil) != 0")
	}
	if v := infoStatReply(nil); v != 0 {
		t.Fatal("infoStatReply(nil) != 0")
	}
	info := &bilibili.VideoInfo{Stat: &bilibili.VideoStat{View: 123, Reply: 45}}
	if infoStatView(info) != 123 || infoStatReply(info) != 45 {
		t.Fatal("infoStatView/Reply 统计读取异常")
	}
	if infoStatView(&bilibili.VideoInfo{}) != 0 || infoStatReply(&bilibili.VideoInfo{}) != 0 {
		t.Fatal("Stat=nil 应返回 0")
	}
}

func commentJobInsertVideo(t *testing.T, db *storage.DBManager, id int64, bvid string, commentsUpdated any) {
	t.Helper()
	ctx := context.Background()
	var err error
	if commentsUpdated == nil {
		_, err = db.MainWrite().ExecContext(ctx,
			`INSERT INTO videos (id, link, title, intro, cover, bvid, pubtime, attr, invalid, frozen, cache_image, page,
				created_at, updated_at, video_downloaded_num, duration, type, audio_downloaded_num, view, comments_updated_at)
			 VALUES (?, 'link', '评论手动刷新测试', '', '', ?, '2024-01-01 00:00:00', 0, 0, 0, '', 1,
				'2024-01-01 00:00:00', '2025-01-02 03:04:05', 0, 100, 2, 0, 0, NULL)`, id, bvid)
	} else {
		_, err = db.MainWrite().ExecContext(ctx,
			`INSERT INTO videos (id, link, title, intro, cover, bvid, pubtime, attr, invalid, frozen, cache_image, page,
				created_at, updated_at, video_downloaded_num, duration, type, audio_downloaded_num, view, comments_updated_at)
			 VALUES (?, 'link', '评论手动刷新测试', '', '', ?, '2024-01-01 00:00:00', 0, 0, 0, '', 1,
				'2024-01-01 00:00:00', '2025-01-02 03:04:05', 0, 100, 2, 0, 0, ?)`, id, bvid, commentsUpdated)
	}
	if err != nil {
		t.Fatalf("insert video %d: %v", id, err)
	}
}

func TestDownloadCommentsManualRefreshDoesNotPolluteScheduledFields(t *testing.T) {
	db, _ := newTestDB(t, true)
	clearMainTables(t, db)
	ctx := context.Background()
	commentWrite, err := db.CommentWriteDB()
	if err != nil {
		t.Fatalf("CommentWriteDB: %v", err)
	}
	for _, table := range []string{"comments", "comment_users", "emotes"} {
		if _, err := commentWrite.ExecContext(ctx, `DELETE FROM `+table); err != nil {
			t.Fatalf("clear comment table %s: %v", table, err)
		}
	}
	commentJobInsertVideo(t, db, 930001, "BV1CMT930001", "2025-01-01 00:00:00")
	commentJobInsertVideo(t, db, 930002, "BV1CMT930002", nil)
	commentJobInsertVideo(t, db, 930003, "BV1CMT930003", "2025-03-04 05:06:07")

	var viewCalls, replyCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/x/web-interface/nav":
			_, _ = w.Write([]byte(wbiNavJSON()))
		case "/x/web-interface/view":
			viewCalls.Add(1)
			bvid := r.URL.Query().Get("bvid")
			aid := int64(930001)
			if bvid == "BV1CMT930002" {
				aid = 930002
			}
			_, _ = fmt.Fprintf(w, `{"code":0,"data":{"aid":%d,"bvid":%q,"videos":1,"title":"评论测试","pic":"","pubdate":1700000000,"desc":"","state":0,"duration":100,"owner":{"mid":1,"name":"u","face":""},"stat":{"view":1000,"reply":20},"pages":[{"cid":1,"page":1,"part":"P1","duration":100}]}}`, aid, bvid)
		case "/x/v2/reply/wbi/main":
			replyCalls.Add(1)
			oid := r.URL.Query().Get("oid")
			if oid == "" {
				oid = "930001"
			}
			rpid := int64(930011)
			if oid == "930002" {
				rpid = 930012
			}
			_, _ = fmt.Fprintf(w, `{"code":0,"data":{"replies":[{"rpid":%d,"oid":%s,"mid":77,"root":0,"parent":0,"like":3,"ctime":1700000000,"rcount":0,"member":{"uname":"user77","avatar":""},"content":{"message":"manual-refresh-comment-%s","pictures":[],"emote":{}}}],"cursor":{"is_end":true,"next":0},"all_count":1}}`, rpid, oid, oid)
		default:
			_, _ = w.Write([]byte(`{"code":0,"data":{}}`))
		}
	}))
	defer srv.Close()

	base := time.Date(2026, 1, 2, 3, 4, 5, 0, storage.DefaultLocation())
	client := newTestClient(t, srv, nil)
	deps := testDeps(t, db, t.TempDir(), client, nil)
	deps.Settings = storage.NewSettingsRepo(db)
	deps.Now = func() time.Time { return base }
	d := deps.normalize(nil)
	if err := deps.Settings.UpsertPartial(ctx, map[string]any{string(storage.SettingDownloadCommentsEnabled): "on"}); err != nil {
		t.Fatal(err)
	}
	job := func(videoID int64) *queue.Job {
		return &queue.Job{Type: queue.JobDownloadComments,
			Payload: []byte(fmt.Sprintf(`{"video_id":%d,"limit":1,"sleep":0}`, videoID))}
	}

	if err := d.handleDownloadComments(ctx, job(930001)); err != nil {
		t.Fatalf("handleDownloadComments 930001: %v", err)
	}
	if viewCalls.Load() != 1 || replyCalls.Load() != 1 {
		t.Fatalf("upstream view/reply calls=%d/%d want 1/1", viewCalls.Load(), replyCalls.Load())
	}
	commentRead, err := db.CommentReadDB()
	if err != nil {
		t.Fatal(err)
	}
	var content string
	var videoID int64
	if err := commentRead.QueryRowContext(ctx, `SELECT content, video_id FROM comments WHERE rpid=930011`).Scan(&content, &videoID); err != nil {
		t.Fatalf("查询拆分库 comments 失败: %v", err)
	}
	if content != "manual-refresh-comment-930001" || videoID != 930001 {
		t.Fatalf("comment content=%q video_id=%d", content, videoID)
	}
	var uname string
	if err := commentRead.QueryRowContext(ctx, `SELECT uname FROM comment_users WHERE mid=77`).Scan(&uname); err != nil || uname != "user77" {
		t.Fatalf("comment_users uname=%q err=%v", uname, err)
	}
	var unchanged int
	if err := db.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM videos WHERE id=930001 AND comments_updated_at='2025-01-01 00:00:00' AND updated_at='2025-01-02 03:04:05'`).Scan(&unchanged); err != nil || unchanged != 1 {
		t.Fatalf("手动评论刷新不应修改 comments_updated_at/updated_at: unchanged=%d err=%v", unchanged, err)
	}

	if err := d.handleDownloadComments(ctx, job(930002)); err != nil {
		t.Fatalf("handleDownloadComments 930002: %v", err)
	}
	if err := db.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM videos WHERE id=930002 AND comments_updated_at IS NULL AND updated_at='2025-01-02 03:04:05'`).Scan(&unchanged); err != nil || unchanged != 1 {
		t.Fatalf("NULL comments_updated_at 不应被手动刷新写入: unchanged=%d err=%v", unchanged, err)
	}
	if err := commentRead.QueryRowContext(ctx, `SELECT content FROM comments WHERE rpid=930012`).Scan(&content); err != nil || content != "manual-refresh-comment-930002" {
		t.Fatalf("第二条评论写入异常: %q err=%v", content, err)
	}

	if err := deps.Settings.UpsertPartial(ctx, map[string]any{string(storage.SettingDownloadCommentsEnabled): "off"}); err != nil {
		t.Fatal(err)
	}
	beforeViews, beforeReplies := viewCalls.Load(), replyCalls.Load()
	if err := d.handleDownloadComments(ctx, job(930003)); err != nil {
		t.Fatalf("disabled handleDownloadComments: %v", err)
	}
	if viewCalls.Load() != beforeViews || replyCalls.Load() != beforeReplies {
		t.Fatalf("评论下载关闭时不应访问上游: views=%d/%d replies=%d/%d", viewCalls.Load(), beforeViews, replyCalls.Load(), beforeReplies)
	}
	if err := db.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM videos WHERE id=930003 AND comments_updated_at='2025-03-04 05:06:07'`).Scan(&unchanged); err != nil || unchanged != 1 {
		t.Fatalf("禁用刷新不应修改 comments_updated_at: unchanged=%d err=%v", unchanged, err)
	}
	var commentCount int
	if err := commentRead.QueryRowContext(ctx, `SELECT COUNT(*) FROM comments WHERE video_id=930003`).Scan(&commentCount); err != nil || commentCount != 0 {
		t.Fatalf("禁用时不应写入评论: count=%d err=%v", commentCount, err)
	}
	// 缺失视频直接忽略，不访问上游。
	if err := d.handleDownloadComments(ctx, job(999999)); err != nil {
		t.Fatalf("missing video handler err=%v", err)
	}
}
