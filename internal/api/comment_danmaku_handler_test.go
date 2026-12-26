package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/p4ccu/bili-bak/internal/config"
	"github.com/p4ccu/bili-bak/internal/storage"
)

const (
	cdTestVideoID     = "116164537687686"
	cdTestHeavyRoot   = "292298474913"
	cdTestSecondVideo = "116253456863705"
	cdTestCommentsUpd = "116231126453314"
	cdTestDanmakuCID  = "36421501489"
	cdTestHeavyCPID   = 292298474913
)

// cdTestNow 是注入给 handler 服务的固定时钟（UTC 04:00 = Asia/Shanghai 12:00:00）。
var cdTestNow = time.Date(2026, 12, 26, 4, 0, 0, 0, time.UTC)

type commentDanmakuFixture struct {
	router      http.Handler
	db          *storage.DBManager
	mainPath    string
	danmakuPath string
}

func cdCopySample(t *testing.T, src, dst string) {
	t.Helper()
	in, err := os.Open(src)
	if err != nil {
		t.Fatalf("打开样本文件失败 %s: %v", src, err)
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatalf("创建临时文件失败 %s: %v", dst, err)
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		t.Fatalf("复制样本文件失败: %v", err)
	}
	if err := out.Close(); err != nil {
		t.Fatalf("关闭临时文件失败: %v", err)
	}
}

// newCommentDanmakuFixture 复制 testdata 样本到 t.TempDir()，建立幂等运维表（go_jobs）并装配路由。
func newCommentDanmakuFixture(t *testing.T, withMarker bool) commentDanmakuFixture {
	t.Helper()
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "database.sqlite")
	commentsPath := filepath.Join(dir, "comments.sqlite")
	markerPath := filepath.Join(dir, "comments-db-split.json")
	danmakuPath := filepath.Join(dir, "danmaku")

	cdCopySample(t, filepath.Join("..", "..", "testdata", "database_sample.sqlite"), mainPath)
	cdCopySample(t, filepath.Join("..", "..", "testdata", "comments_sample.sqlite"), commentsPath)
	cdCopySample(t, filepath.Join("..", "..", "testdata", "comments-db-split.json"), markerPath)
	if !withMarker {
		if err := os.Remove(markerPath); err != nil {
			t.Fatalf("移除临时标记失败: %v", err)
		}
	}
	if err := os.MkdirAll(danmakuPath, 0o755); err != nil {
		t.Fatalf("创建弹幕目录失败: %v", err)
	}

	db, err := storage.NewDBManager(storage.DBConfig{
		MainPath:     mainPath,
		CommentsPath: commentsPath,
		MarkerPath:   markerPath,
	})
	if err != nil {
		t.Fatalf("NewDBManager: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.EnsureOperationalTables(context.Background()); err != nil {
		t.Fatalf("EnsureOperationalTables: %v", err)
	}

	cfg := &config.Config{DanmakuPath: danmakuPath}
	handler := NewCommentDanmakuHandler(CommentDanmakuDeps{
		DB:     db,
		Config: cfg,
		Now:    func() time.Time { return cdTestNow },
	})
	r := chi.NewRouter()
	handler.Register(r)
	return commentDanmakuFixture{router: r, db: db, mainPath: mainPath, danmakuPath: danmakuPath}
}

func (f commentDanmakuFixture) do(method, target string, mutate func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	if mutate != nil {
		mutate(req)
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

func cdDecodeJSON(t *testing.T, rec *httptest.ResponseRecorder, dst any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
		t.Fatalf("解析响应 JSON 失败: %v; body=%s", err, rec.Body.String())
	}
}

func cdWriteGzip(t *testing.T, path string, content []byte) {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(content); err != nil {
		t.Fatalf("写 gzip 失败: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("关闭 gzip 失败: %v", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("写弹幕文件失败: %v", err)
	}
}

type cdPaginator struct {
	CurrentPage  int                          `json:"current_page"`
	Data         []map[string]json.RawMessage `json:"data"`
	FirstPageURL string                       `json:"first_page_url"`
	From         *int                         `json:"from"`
	LastPage     int                          `json:"last_page"`
	LastPageURL  string                       `json:"last_page_url"`
	Links        []PageLink                   `json:"links"`
	NextPageURL  *string                      `json:"next_page_url"`
	Path         string                       `json:"path"`
	PerPage      int                          `json:"per_page"`
	PrevPageURL  *string                      `json:"prev_page_url"`
	To           *int                         `json:"to"`
	Total        int                          `json:"total"`
}

type cdJobRow struct {
	Queue       string
	JobType     string
	Payload     string
	Status      string
	Attempts    int
	MaxAttempts int
	RunAt       string
	CreatedAt   string
}

func cdLoadJobs(t *testing.T, db *storage.DBManager) []cdJobRow {
	t.Helper()
	rows, err := db.MainRead().Query(`SELECT queue, job_type, payload, status, attempts, max_attempts, run_at, created_at FROM go_jobs ORDER BY id`)
	if err != nil {
		t.Fatalf("查询 go_jobs 失败: %v", err)
	}
	defer rows.Close()
	out := make([]cdJobRow, 0)
	for rows.Next() {
		var j cdJobRow
		if err := rows.Scan(&j.Queue, &j.JobType, &j.Payload, &j.Status, &j.Attempts, &j.MaxAttempts, &j.RunAt, &j.CreatedAt); err != nil {
			t.Fatalf("扫描 go_jobs 失败: %v", err)
		}
		out = append(out, j)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("遍历 go_jobs 失败: %v", err)
	}
	return out
}

func cdAssertPaginatorKeys(t *testing.T, raw []byte) map[string]json.RawMessage {
	t.Helper()
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatalf("分页响应不是 JSON 对象: %v", err)
	}
	got := make([]string, 0, len(top))
	for k := range top {
		got = append(got, k)
	}
	sort.Strings(got)
	want := append([]string(nil), paginatorExpectedKeys...)
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("分页顶层键 = %v\nwant %v", got, want)
	}
	return top
}

func cdFindRPID(t *testing.T, data []map[string]json.RawMessage, rpid int64) map[string]json.RawMessage {
	t.Helper()
	for _, item := range data {
		var got int64
		if err := json.Unmarshal(item["rpid"], &got); err != nil {
			t.Fatalf("解析 rpid 失败: %v", err)
		}
		if got == rpid {
			return item
		}
	}
	t.Fatalf("响应 data 中未找到 rpid=%d", rpid)
	return nil
}

func cdRawString(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("解析字符串失败: %v (%s)", err, raw)
	}
	return s
}

func TestCommentDanmakuVideoCommentsEndpoint(t *testing.T) {
	f := newCommentDanmakuFixture(t, true)

	rec := f.do(http.MethodGet, "/api/videos/"+cdTestVideoID+"/comments", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET comments 状态码 = %d, body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	cdAssertPaginatorKeys(t, rec.Body.Bytes())

	var page cdPaginator
	cdDecodeJSON(t, rec, &page)
	if page.Total != 69 || page.PerPage != 20 || page.CurrentPage != 1 || page.LastPage != 4 {
		t.Errorf("分页基础字段 = total:%d per_page:%d current:%d last:%d, want 69/20/1/4", page.Total, page.PerPage, page.CurrentPage, page.LastPage)
	}
	if page.From == nil || *page.From != 1 || page.To == nil || *page.To != 20 {
		t.Errorf("from/to = %v/%v, want 1/20", page.From, page.To)
	}
	if page.Path != "http://example.com/api/videos/"+cdTestVideoID+"/comments" {
		t.Errorf("path = %q", page.Path)
	}
	if page.FirstPageURL != page.Path+"?page=1" || page.LastPageURL != page.Path+"?page=4" {
		t.Errorf("first/last URL = %q / %q", page.FirstPageURL, page.LastPageURL)
	}
	if page.NextPageURL == nil || *page.NextPageURL != page.Path+"?page=2" {
		t.Errorf("next_page_url = %v", page.NextPageURL)
	}
	if page.PrevPageURL != nil {
		t.Errorf("首页 prev_page_url 应为 null: %v", *page.PrevPageURL)
	}
	if len(page.Links) < 3 || page.Links[0].Label != "&laquo; Previous" || page.Links[len(page.Links)-1].Label != "Next &raquo;" {
		t.Errorf("links = %+v", page.Links)
	}
	if len(page.Data) != 20 {
		t.Fatalf("data 条数 = %d, want 20", len(page.Data))
	}
	// 无回复的主评论：replies 必须是非 nil 空数组 []、replies_count 为 0。
	noReply := cdFindRPID(t, page.Data, 294317313344)
	if string(noReply["replies"]) != "[]" {
		t.Errorf("无回复主评论 replies 应为 []: %s", noReply["replies"])
	}
	if string(noReply["replies_count"]) != "0" {
		t.Errorf("无回复主评论 replies_count 应为 0: %s", noReply["replies_count"])
	}

	// 置顶评论字段类型与回填。
	top := page.Data[0]
	if string(top["is_top"]) != "true" {
		t.Errorf("is_top 必须为 bool true: %s", top["is_top"])
	}
	ctime := cdRawString(t, top["ctime"])
	if !strings.HasPrefix(ctime, "2026-03-03T09:38:06") || !strings.HasSuffix(ctime, "Z") {
		t.Errorf("ctime UTC ISO = %q, want 2026-03-03T09:38:06...Z", ctime)
	}
	if av := cdRawString(t, top["avatar"]); av != "http://example.com/storage/avatars/dc5b59d1cdaa09b77afc3e14fc42170c.webp" {
		t.Errorf("avatar = %q（根部署应为绝对地址）", av)
	}
	if un := cdRawString(t, top["uname"]); un != "番库计划" {
		t.Errorf("uname 回填 = %q", un)
	}
	var cu struct {
		Mid    int64  `json:"mid"`
		Uname  string `json:"uname"`
		Avatar string `json:"avatar"`
	}
	if err := json.Unmarshal(top["comment_user"], &cu); err != nil {
		t.Fatalf("comment_user 解析失败: %v", err)
	}
	if cu.Mid != 9961250 || cu.Uname != "番库计划" || cu.Avatar != "/storage/avatars/dc5b59d1cdaa09b77afc3e14fc42170c.webp" {
		t.Errorf("comment_user = %+v（avatar 应保持相对路径）", cu)
	}
	if string(top["pictures"]) != "[]" {
		t.Errorf("空 pictures 应为 []: %s", top["pictures"])
	}
	if string(top["emotes"]) != "[]" {
		t.Errorf("空 emotes 应为 []（不是 {} 或 null）: %s", top["emotes"])
	}

	// 热评：replies_count=16、replies 最多 5 条、子项无 replies/replies_count。
	heavy := cdFindRPID(t, page.Data, cdTestHeavyCPID)
	var repliesCount int
	if err := json.Unmarshal(heavy["replies_count"], &repliesCount); err != nil || repliesCount != 16 {
		t.Errorf("replies_count = %s, want 16", heavy["replies_count"])
	}
	var replies []map[string]json.RawMessage
	if err := json.Unmarshal(heavy["replies"], &replies); err != nil {
		t.Fatalf("replies 解析失败: %v", err)
	}
	if len(replies) != 5 {
		t.Fatalf("replies 预览条数 = %d, want 5", len(replies))
	}
	wantLikes := []int64{140, 61, 47, 46, 21}
	for i, want := range wantLikes {
		var like int64
		_ = json.Unmarshal(replies[i]["like"], &like)
		if like != want {
			t.Errorf("replies[%d].like = %d, want %d", i, like, want)
		}
		if _, has := replies[i]["replies"]; has {
			t.Errorf("子评论不应含 replies 键")
		}
		if _, has := replies[i]["replies_count"]; has {
			t.Errorf("子评论不应含 replies_count 键")
		}
		if _, has := replies[i]["comment_user"]; !has {
			t.Errorf("子评论应含 comment_user 键")
		}
	}

	// 列表表情展开（[doge] 非 webp 保持原文件双路径）。
	doge := cdFindRPID(t, page.Data, 292025036817)
	var dogeEmotes map[string]struct {
		Webp string `json:"webp"`
		Raw  string `json:"raw"`
	}
	if err := json.Unmarshal(doge["emotes"], &dogeEmotes); err != nil {
		t.Fatalf("[doge] emotes 解析失败: %v (%s)", err, doge["emotes"])
	}
	wantDoge := "http://example.com/storage/emotes/4e1b92b575a6457c000d44ed9c6dfdad.png"
	if got := dogeEmotes["[doge]"]; got.Webp != wantDoge || got.Raw != wantDoge {
		t.Errorf("[doge] 双路径 = %+v, want %s", got, wantDoge)
	}

	// 第二页分页 URL 与 from/to。
	recPage2 := f.do(http.MethodGet, "/api/videos/"+cdTestVideoID+"/comments?page=2&per_page=20", nil)
	var page2 cdPaginator
	cdDecodeJSON(t, recPage2, &page2)
	if page2.CurrentPage != 2 || page2.From == nil || *page2.From != 21 || page2.To == nil || *page2.To != 40 {
		t.Errorf("第二页分页 = %+v", page2)
	}
	if page2.PrevPageURL == nil || *page2.PrevPageURL != page.Path+"?page=1" {
		t.Errorf("第二页 prev_page_url = %v", page2.PrevPageURL)
	}
	// 嵌套 replies 里非 webp 表情（[tv_点赞] gif）保持原文件双路径。
	legacy := cdFindRPID(t, page.Data, 292019747089)
	var legacyEmotes map[string]struct {
		Webp string `json:"webp"`
		Raw  string `json:"raw"`
	}
	if err := json.Unmarshal(legacy["emotes"], &legacyEmotes); err != nil {
		t.Fatalf("旧版映射 emotes 解析失败: %v", err)
	}
	smile := legacyEmotes["[笑哭]"]
	if smile.Webp != "http://example.com/storage/emotes/2196ed2de7f2df772bdd4119c1a68f8c.webp" ||
		smile.Raw != "http://example.com/storage/emotes/2196ed2de7f2df772bdd4119c1a68f8c.png" {
		t.Errorf("[笑哭] 旧版映射双路径 = %+v", smile)
	}
}

func TestCommentDanmakuVideoCommentsEdgeCases(t *testing.T) {
	f := newCommentDanmakuFixture(t, true)

	// 不存在的视频：HTTP 200 空分页（不是 404）。
	rec := f.do(http.MethodGet, "/api/videos/999999/comments", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("空分页状态码 = %d, want 200", rec.Code)
	}
	topRaw := cdAssertPaginatorKeys(t, rec.Body.Bytes())
	if string(topRaw["data"]) != "[]" {
		t.Errorf("空分页 data 必须为 []: %s", topRaw["data"])
	}
	var page cdPaginator
	cdDecodeJSON(t, rec, &page)
	if page.Total != 0 || page.LastPage != 1 || len(page.Data) != 0 {
		t.Errorf("空分页字段 = %+v", page)
	}
	if page.From != nil || page.To != nil || page.NextPageURL != nil || page.PrevPageURL != nil {
		t.Errorf("空分页 from/to/next/prev 应为 null")
	}
	if len(page.Links) != 3 || page.Links[0].URL != nil || page.Links[1].Label != "1" || !page.Links[1].Active || page.Links[2].URL != nil {
		t.Errorf("空分页 links = %+v", page.Links)
	}
	if page.FirstPageURL != "http://example.com/api/videos/999999/comments?page=1" {
		t.Errorf("first_page_url = %q", page.FirstPageURL)
	}

	// per_page=0 → 回落模型默认 15。
	recZero := f.do(http.MethodGet, "/api/videos/"+cdTestVideoID+"/comments?per_page=0", nil)
	var zero cdPaginator
	cdDecodeJSON(t, recZero, &zero)
	if recZero.Code != http.StatusOK || zero.PerPage != 15 || len(zero.Data) != 15 {
		t.Errorf("per_page=0 → %d, per_page=%d len=%d, want 200/15/15", recZero.Code, zero.PerPage, len(zero.Data))
	}

	// per_page 非数字/负数 → HTTP 500 {"message":"Server Error"}。
	for _, bad := range []string{"abc", "-1"} {
		recBad := f.do(http.MethodGet, "/api/videos/"+cdTestVideoID+"/comments?per_page="+bad, nil)
		if recBad.Code != http.StatusInternalServerError {
			t.Errorf("per_page=%s 状态码 = %d, want 500", bad, recBad.Code)
		}
		var errBody map[string]string
		if err := json.Unmarshal(recBad.Body.Bytes(), &errBody); err != nil || errBody["message"] != "Server Error" {
			t.Errorf("per_page=%s 错误体 = %s", bad, recBad.Body.String())
		}
	}

	// page 非法回落 1。
	recBadPage := f.do(http.MethodGet, "/api/videos/"+cdTestVideoID+"/comments?page=abc&per_page=5", nil)
	var badPage cdPaginator
	cdDecodeJSON(t, recBadPage, &badPage)
	if badPage.CurrentPage != 1 || badPage.PerPage != 5 || len(badPage.Data) != 5 {
		t.Errorf("page=abc 回落 = current:%d per_page:%d len:%d", badPage.CurrentPage, badPage.PerPage, len(badPage.Data))
	}

	// 拆分标记缺失 → 评论三表回落主库空表 → 空分页（验证 CommentReadDB 路由）。
	fNoMarker := newCommentDanmakuFixture(t, false)
	recNoMarker := fNoMarker.do(http.MethodGet, "/api/videos/"+cdTestVideoID+"/comments", nil)
	var noMarker cdPaginator
	cdDecodeJSON(t, recNoMarker, &noMarker)
	if recNoMarker.Code != http.StatusOK || noMarker.Total != 0 || len(noMarker.Data) != 0 {
		t.Errorf("未拆分时评论分页 = %d total=%d len=%d（应回落主库空表）", recNoMarker.Code, noMarker.Total, len(noMarker.Data))
	}
}

func TestCommentDanmakuRepliesEndpoint(t *testing.T) {
	f := newCommentDanmakuFixture(t, true)

	rec := f.do(http.MethodGet, "/api/comments/"+cdTestHeavyRoot+"/replies", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET replies 状态码 = %d, body=%s", rec.Code, rec.Body.String())
	}
	cdAssertPaginatorKeys(t, rec.Body.Bytes())
	var page cdPaginator
	cdDecodeJSON(t, rec, &page)
	if page.Total != 16 || page.PerPage != 10 || page.CurrentPage != 1 || page.LastPage != 2 {
		t.Errorf("楼中楼分页 = total:%d per_page:%d current:%d last:%d, want 16/10/1/2", page.Total, page.PerPage, page.CurrentPage, page.LastPage)
	}
	if len(page.Data) != 10 {
		t.Fatalf("楼中楼首页条数 = %d, want 10", len(page.Data))
	}
	if page.Path != "http://example.com/api/comments/"+cdTestHeavyRoot+"/replies" {
		t.Errorf("path = %q", page.Path)
	}
	if page.NextPageURL == nil || *page.NextPageURL != page.Path+"?page=2" {
		t.Errorf("next_page_url = %v（不应携带 per_page）", page.NextPageURL)
	}
	if page.PrevPageURL != nil {
		t.Errorf("首页 prev_page_url 应为 null")
	}
	prevLike := int64(1 << 62)
	for _, item := range page.Data {
		var like int64
		if err := json.Unmarshal(item["like"], &like); err != nil {
			t.Fatalf("like 解析失败: %v", err)
		}
		if like > prevLike {
			t.Errorf("楼中楼未按 like DESC 排序: %d > %d", like, prevLike)
		}
		prevLike = like
		if _, has := item["replies_count"]; has {
			t.Errorf("/replies 分页项不应含 replies_count（%s）", item["rpid"])
		}
		if _, has := item["replies"]; has {
			t.Errorf("/replies 分页项不应含 replies（%s）", item["rpid"])
		}
		if _, has := item["comment_user"]; !has {
			t.Errorf("/replies 分页项应含 comment_user")
		}
		var root int64
		_ = json.Unmarshal(item["root"], &root)
		if root != cdTestHeavyCPID {
			t.Errorf("子评论 root = %d, want %d", root, cdTestHeavyCPID)
		}
	}
	var firstLike int64
	_ = json.Unmarshal(page.Data[0]["like"], &firstLike)
	if firstLike != 140 {
		t.Errorf("楼中楼首条 like = %d, want 140", firstLike)
	}

	// 第二页：6 条，from 11 / to 16，next 为 null。
	recPage2 := f.do(http.MethodGet, "/api/comments/"+cdTestHeavyRoot+"/replies?page=2&per_page=10", nil)
	var page2 cdPaginator
	cdDecodeJSON(t, recPage2, &page2)
	if len(page2.Data) != 6 || page2.From == nil || *page2.From != 11 || page2.To == nil || *page2.To != 16 {
		t.Errorf("楼中楼第二页 = len:%d from:%v to:%v", len(page2.Data), page2.From, page2.To)
	}
	if page2.NextPageURL != nil {
		t.Errorf("末页 next_page_url 应为 null")
	}
	if page2.PrevPageURL == nil || *page2.PrevPageURL != page.Path+"?page=1" {
		t.Errorf("第二页 prev_page_url = %v", page2.PrevPageURL)
	}

	// per_page=5 → next_page_url 仍只带 ?page=2（不保留 per_page）。
	recPer5 := f.do(http.MethodGet, "/api/comments/"+cdTestHeavyRoot+"/replies?per_page=5", nil)
	var per5 cdPaginator
	cdDecodeJSON(t, recPer5, &per5)
	if per5.PerPage != 5 || len(per5.Data) != 5 || per5.LastPage != 4 {
		t.Errorf("per_page=5 分页 = per_page:%d len:%d last:%d", per5.PerPage, len(per5.Data), per5.LastPage)
	}
	if per5.NextPageURL == nil || *per5.NextPageURL != page.Path+"?page=2" {
		t.Errorf("next_page_url 不应保留 per_page: %v", per5.NextPageURL)
	}

	// per_page=0 → 15 条。
	recZero := f.do(http.MethodGet, "/api/comments/"+cdTestHeavyRoot+"/replies?per_page=0", nil)
	var zero cdPaginator
	cdDecodeJSON(t, recZero, &zero)
	if zero.PerPage != 15 || len(zero.Data) != 15 {
		t.Errorf("per_page=0 → per_page:%d len:%d, want 15/15", zero.PerPage, len(zero.Data))
	}

	// 不存在的 rootId / 非数字：HTTP 200 空分页。
	for _, rootID := range []string{"999999999", "not-a-number"} {
		recEmpty := f.do(http.MethodGet, "/api/comments/"+rootID+"/replies", nil)
		if recEmpty.Code != http.StatusOK {
			t.Errorf("rootId=%s 状态码 = %d, want 200", rootID, recEmpty.Code)
		}
		var empty cdPaginator
		cdDecodeJSON(t, recEmpty, &empty)
		if empty.Total != 0 || len(empty.Data) != 0 || empty.LastPage != 1 {
			t.Errorf("rootId=%s 空分页 = total:%d len:%d last:%d", rootID, empty.Total, len(empty.Data), empty.LastPage)
		}
	}

	// per_page 非法 → 500。
	recBad := f.do(http.MethodGet, "/api/comments/"+cdTestHeavyRoot+"/replies?per_page=-5", nil)
	if recBad.Code != http.StatusInternalServerError {
		t.Errorf("per_page=-5 状态码 = %d, want 500", recBad.Code)
	}
}

func cdMD5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

func cdDanmakuETag(t *testing.T, cid string, count int64, updatedAt string, legacyCount int64) string {
	t.Helper()
	ts := int64(0)
	if updatedAt != "" {
		parsed, err := time.ParseInLocation("2006-01-02 15:04:05", updatedAt, storage.DefaultLocation())
		if err != nil {
			t.Fatalf("解析 updated_at 失败: %v", err)
		}
		ts = parsed.Unix()
	}
	return cdMD5Hex(fmt.Sprintf("%s|%d|%d|%d", cid, count, ts, legacyCount))
}

func TestCommentDanmakuDanmakuEndpoint(t *testing.T) {
	f := newCommentDanmakuFixture(t, true)
	ctx := context.Background()

	// 准备 gzip 弹幕文件 + 两条 legacy 行（id=20 覆盖文件同 id，id=30 为新增）。
	fileContent := `[{"id":10,"progress":1000,"mode":1,"color":16777215,"content":"文件A"},` +
		`{"id":20,"progress":2500,"mode":5,"color":255,"content":"文件B"}]`
	cdWriteGzip(t, filepath.Join(f.danmakuPath, cdTestDanmakuCID+".json.gz"), []byte(fileContent))
	if _, err := f.db.MainWrite().ExecContext(ctx,
		`INSERT INTO danmaku (id, video_id, cid, progress, mode, color, content, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		20, 116164537687686, 36421501489, 3000, 4, 16711680, "遗留覆盖B", "2026-12-26 00:00:00"); err != nil {
		t.Fatalf("插入遗留弹幕失败: %v", err)
	}
	if _, err := f.db.MainWrite().ExecContext(ctx,
		`INSERT INTO danmaku (id, video_id, cid, progress, mode, color, content, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		30, 116164537687686, 36421501489, 4000, 1, nil, "遗留C", "2026-12-26 00:00:00"); err != nil {
		t.Fatalf("插入遗留弹幕失败: %v", err)
	}

	wantETag := cdDanmakuETag(t, cdTestDanmakuCID, 131, "2026-12-22 05:07:59", 2)

	rec := f.do(http.MethodGet, "/api/danmaku?id="+cdTestDanmakuCID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/danmaku 状态码 = %d, body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("ETag"); got != `"`+wantETag+`"` {
		t.Errorf("ETag = %q, want %q", got, `"`+wantETag+`"`)
	}
	if got := rec.Header().Get("Cache-Control"); got != "max-age=60, public" {
		t.Errorf("Cache-Control = %q, want max-age=60, public", got)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}

	var top map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &top); err != nil {
		t.Fatalf("响应不是 JSON 对象: %v", err)
	}
	if len(top) != 2 || top["code"] == nil || top["data"] == nil {
		t.Errorf("成功响应应仅含 code/data 两键: %s", rec.Body.String())
	}
	var code int
	_ = json.Unmarshal(top["code"], &code)
	if code != 0 {
		t.Errorf("code = %d, want 0", code)
	}

	var data []map[string]json.RawMessage
	if err := json.Unmarshal(top["data"], &data); err != nil {
		t.Fatalf("data 解析失败: %v", err)
	}
	if len(data) != 3 {
		t.Fatalf("data 条数 = %d, want 3（文件优先 + legacy 合并去重）", len(data))
	}
	for i, item := range data {
		if len(item) != 6 {
			t.Errorf("data[%d] 键数 = %d, want 6 键: %v", i, len(item), item)
		}
		for _, key := range []string{"text", "time", "mode", "color", "border", "style"} {
			if _, ok := item[key]; !ok {
				t.Errorf("data[%d] 缺少 %s 键", i, key)
			}
		}
		if string(item["style"]) != "{}" {
			t.Errorf("data[%d].style = %s, want {}（不能是 [] 或 null）", i, item["style"])
		}
		if string(item["border"]) != "false" {
			t.Errorf("data[%d].border = %s, want false", i, item["border"])
		}
	}

	var first struct {
		Text   string  `json:"text"`
		Time   float64 `json:"time"`
		Mode   int     `json:"mode"`
		Color  string  `json:"color"`
		Border bool    `json:"border"`
	}
	_ = json.Unmarshal(data[0]["text"], &first.Text)
	_ = json.Unmarshal(data[0]["time"], &first.Time)
	_ = json.Unmarshal(data[0]["mode"], &first.Mode)
	_ = json.Unmarshal(data[0]["color"], &first.Color)
	_ = json.Unmarshal(data[0]["border"], &first.Border)
	if first.Text != "文件A" || first.Time != 1 || first.Mode != 0 || first.Color != "#FFFFFF" || first.Border {
		t.Errorf("data[0] = %+v", first)
	}
	var secondText, secondColor string
	var secondMode int
	_ = json.Unmarshal(data[1]["text"], &secondText)
	_ = json.Unmarshal(data[1]["mode"], &secondMode)
	_ = json.Unmarshal(data[1]["color"], &secondColor)
	if secondText != "遗留覆盖B" || secondMode != 2 || secondColor != "#FF0000" {
		t.Errorf("data[1] = text:%q mode:%d color:%q（同 id legacy 覆盖文件值）", secondText, secondMode, secondColor)
	}

	// If-None-Match 严格相等 → 304 无 body，仍带 ETag/Cache-Control。
	rec304 := f.do(http.MethodGet, "/api/danmaku?id="+cdTestDanmakuCID, func(req *http.Request) {
		req.Header.Set("If-None-Match", `"`+wantETag+`"`)
	})
	if rec304.Code != http.StatusNotModified {
		t.Errorf("If-None-Match 命中状态码 = %d, want 304", rec304.Code)
	}
	if rec304.Body.Len() != 0 {
		t.Errorf("304 应无响应体, got %q", rec304.Body.String())
	}
	if rec304.Header().Get("ETag") != `"`+wantETag+`"` || rec304.Header().Get("Cache-Control") != "max-age=60, public" {
		t.Errorf("304 响应头 ETag=%q Cache-Control=%q", rec304.Header().Get("ETag"), rec304.Header().Get("Cache-Control"))
	}

	// 弱 ETag / 不匹配值 → 200。
	for _, inm := range []string{`W/"` + wantETag + `"`, `"other"`} {
		rec200 := f.do(http.MethodGet, "/api/danmaku?id="+cdTestDanmakuCID, func(req *http.Request) {
			req.Header.Set("If-None-Match", inm)
		})
		if rec200.Code != http.StatusOK {
			t.Errorf("If-None-Match=%q 状态码 = %d, want 200", inm, rec200.Code)
		}
	}

	// 新增 legacy 行 → legacyCount 变化 → ETag 变化。
	if _, err := f.db.MainWrite().ExecContext(ctx,
		`INSERT INTO danmaku (id, video_id, cid, progress, mode, color, content, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		40, 116164537687686, 36421501489, 5000, 1, 16777215, "遗留D", "2026-12-26 00:00:00"); err != nil {
		t.Fatalf("插入遗留弹幕失败: %v", err)
	}
	recChanged := f.do(http.MethodGet, "/api/danmaku?id="+cdTestDanmakuCID, func(req *http.Request) {
		req.Header.Set("If-None-Match", `"`+wantETag+`"`)
	})
	if recChanged.Code != http.StatusOK {
		t.Errorf("ETag 变化后应返回 200, got %d", recChanged.Code)
	}
	wantChanged := cdDanmakuETag(t, cdTestDanmakuCID, 131, "2026-12-22 05:07:59", 3)
	if got := recChanged.Header().Get("ETag"); got != `"`+wantChanged+`"` {
		t.Errorf("变化后 ETag = %q, want %q", got, `"`+wantChanged+`"`)
	}
	var changedData struct {
		Data []json.RawMessage `json:"data"`
	}
	cdDecodeJSON(t, recChanged, &changedData)
	if len(changedData.Data) != 4 {
		t.Errorf("新增 legacy 行后条数 = %d, want 4", len(changedData.Data))
	}
}

func TestCommentDanmakuDanmakuEndpointEdgeCases(t *testing.T) {
	f := newCommentDanmakuFixture(t, true)

	// 缺 id / id="" / id=0 → HTTP 200 code=1，且不带 ETag/Cache-Control。
	for _, target := range []string{"/api/danmaku", "/api/danmaku?id=", "/api/danmaku?id=0"} {
		rec := f.do(http.MethodGet, target, nil)
		if rec.Code != http.StatusOK {
			t.Errorf("%s 状态码 = %d, want 200", target, rec.Code)
		}
		var body struct {
			Code    int               `json:"code"`
			Message string            `json:"message"`
			Data    []json.RawMessage `json:"data"`
		}
		cdDecodeJSON(t, rec, &body)
		if body.Code != 1 || body.Message != "CID 参数不能为空" || body.Data == nil || len(body.Data) != 0 {
			t.Errorf("%s 响应 = %+v", target, body)
		}
		if rec.Header().Get("ETag") != "" || rec.Header().Get("Cache-Control") != "" {
			t.Errorf("%s 缺 id 分支不应带 ETag/Cache-Control: %q/%q", target, rec.Header().Get("ETag"), rec.Header().Get("Cache-Control"))
		}
	}

	// 未知 cid → HTTP 200 code=0 data=[]，ETag = md5("{cid}|0|0|0")。
	recUnknown := f.do(http.MethodGet, "/api/danmaku?id=424242", nil)
	if recUnknown.Code != http.StatusOK {
		t.Errorf("未知 cid 状态码 = %d", recUnknown.Code)
	}
	if got, want := recUnknown.Header().Get("ETag"), `"`+cdDanmakuETag(t, "424242", 0, "", 0)+`"`; got != want {
		t.Errorf("未知 cid ETag = %q, want %q", got, want)
	}
	var unknown struct {
		Code int                     `json:"code"`
		Data []struct{ Text string } `json:"data"`
	}
	cdDecodeJSON(t, recUnknown, &unknown)
	if unknown.Code != 0 || len(unknown.Data) != 0 {
		t.Errorf("未知 cid 响应 = %+v", unknown)
	}
	if cc := recUnknown.Header().Get("Cache-Control"); cc != "max-age=60, public" {
		t.Errorf("未知 cid Cache-Control = %q", cc)
	}

	// 非数字 cid → 不报错，空结果 + ETag。
	recAlpha := f.do(http.MethodGet, "/api/danmaku?id=abc", nil)
	if recAlpha.Code != http.StatusOK {
		t.Errorf("非数字 cid 状态码 = %d", recAlpha.Code)
	}
	if got, want := recAlpha.Header().Get("ETag"), `"`+cdDanmakuETag(t, "abc", 0, "", 0)+`"`; got != want {
		t.Errorf("非数字 cid ETag = %q, want %q", got, want)
	}
}

// cdInsertAudioAndNoPartsVideos 在测试库副本中补一条音频稿件与一条无分 P 普通稿件。
func cdInsertAudioAndNoPartsVideos(t *testing.T, f commentDanmakuFixture) {
	t.Helper()
	ctx := context.Background()
	insert := func(id int64, bvid string, typ int64) {
		if _, err := f.db.MainWrite().ExecContext(ctx,
			`INSERT INTO videos (id, link, title, intro, cover, bvid, pubtime, cache_image, type)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, "https://example.invalid/video/"+bvid, "测试稿件", "", "", bvid, "2026-01-01 00:00:00", "", typ); err != nil {
			t.Fatalf("插入测试视频失败: %v", err)
		}
	}
	insert(424242, "BVaudioTest", 12)
	insert(424243, "BVnoParts", 2)
}

func cdDecodeCodeMessage(t *testing.T, rec *httptest.ResponseRecorder) (int, string) {
	t.Helper()
	var body struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	cdDecodeJSON(t, rec, &body)
	return body.Code, body.Message
}

func cdDecodePayload(t *testing.T, payload string) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(payload), &m); err != nil {
		t.Fatalf("解析 payload 失败: %v (%s)", err, payload)
	}
	return m
}

func TestCommentDanmakuUpdateDanmakuEndpoint(t *testing.T) {
	f := newCommentDanmakuFixture(t, true)
	wantNow := storage.FormatJobTime(cdTestNow)
	if wantNow != "2026-12-26 12:00:00" {
		t.Fatalf("固定时钟本地时间 = %q, want 2026-12-26 12:00:00", wantNow)
	}

	rec := f.do(http.MethodPost, "/api/videos/"+cdTestSecondVideo+"/update-danmaku", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST update-danmaku 状态码 = %d, want 200", rec.Code)
	}
	code, msg := cdDecodeCodeMessage(t, rec)
	if code != 0 || msg != "弹幕更新任务已优先插队执行" {
		t.Errorf("update-danmaku 响应 = code:%d message:%q", code, msg)
	}

	jobs := cdLoadJobs(t, f.db)
	if len(jobs) != 2 {
		t.Fatalf("go_jobs 任务数 = %d, want 2（每个分 P 一条）", len(jobs))
	}
	wantParts := map[int64]bool{22344: false, 22345: false}
	for _, job := range jobs {
		if job.Queue != "fast" || job.JobType != "download_danmaku" {
			t.Errorf("job = queue:%s job_type:%s, want fast/download_danmaku", job.Queue, job.JobType)
		}
		if job.Status != "pending" || job.Attempts != 0 || job.MaxAttempts != 3 {
			t.Errorf("job 状态 = status:%s attempts:%d max_attempts:%d, want pending/0/3", job.Status, job.Attempts, job.MaxAttempts)
		}
		if job.RunAt != wantNow || job.CreatedAt != wantNow {
			t.Errorf("job run_at=%q created_at=%q, want %q（立即执行）", job.RunAt, job.CreatedAt, wantNow)
		}
		payload := cdDecodePayload(t, job.Payload)
		var partID int64
		if err := json.Unmarshal(payload["video_part_id"], &partID); err != nil {
			t.Fatalf("payload video_part_id 解析失败: %v", err)
		}
		if _, ok := wantParts[partID]; !ok {
			t.Errorf("payload video_part_id = %d，不在预期分 P 集合", partID)
		}
		wantParts[partID] = true
		if _, has := payload["delay_seconds"]; has {
			t.Errorf("update-danmaku 不应带 delay_seconds: %s", job.Payload)
		}
	}
	for id, seen := range wantParts {
		if !seen {
			t.Errorf("分 P %d 未入队", id)
		}
	}

	// 视频不存在 → HTTP 200 code=404。
	rec404 := f.do(http.MethodPost, "/api/videos/999999/update-danmaku", nil)
	if rec404.Code != http.StatusOK {
		t.Errorf("不存在视频状态码 = %d, want 200", rec404.Code)
	}
	code404, msg404 := cdDecodeCodeMessage(t, rec404)
	if code404 != 404 || msg404 != "Video not found" {
		t.Errorf("不存在视频响应 = code:%d message:%q", code404, msg404)
	}
	if len(cdLoadJobs(t, f.db)) != 2 {
		t.Errorf("不存在视频不应入队")
	}

	// 只读开关不拦截 update-danmaku。
	t.Setenv("BILIBILI_SETTING_READ_ONLY", "true")
	recRO := f.do(http.MethodPost, "/api/videos/"+cdTestSecondVideo+"/update-danmaku", nil)
	codeRO, _ := cdDecodeCodeMessage(t, recRO)
	if codeRO != 0 {
		t.Errorf("只读开关下 update-danmaku 仍应成功, got code=%d", codeRO)
	}
	if len(cdLoadJobs(t, f.db)) != 4 {
		t.Errorf("只读开关下 update-danmaku 仍应入队（当前 %d 条）", len(cdLoadJobs(t, f.db)))
	}
}

func cdVideoCommentsUpdatedAt(t *testing.T, f commentDanmakuFixture, videoID int64) storage.RawTime {
	t.Helper()
	var raw storage.RawTime
	if err := f.db.MainRead().QueryRow(`SELECT comments_updated_at FROM videos WHERE id = ?`, videoID).Scan(&raw); err != nil {
		t.Fatalf("读取 comments_updated_at 失败: %v", err)
	}
	return raw
}

func TestCommentDanmakuUpdateCommentsAndStatsEndpoints(t *testing.T) {
	f := newCommentDanmakuFixture(t, true)
	wantNow := storage.FormatJobTime(cdTestNow)

	before := cdVideoCommentsUpdatedAt(t, f, 116231126453314)
	if before.Null || before.Raw != "2026-03-16 03:00:06" {
		t.Fatalf("样本 comments_updated_at 前置值 = %+v", before)
	}

	// ---- update-comments ----
	rec := f.do(http.MethodPost, "/api/videos/"+cdTestCommentsUpd+"/update-comments", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST update-comments 状态码 = %d, want 200", rec.Code)
	}
	code, msg := cdDecodeCodeMessage(t, rec)
	if code != 0 || msg != "评论更新任务已优先插队执行" {
		t.Errorf("update-comments 响应 = code:%d message:%q", code, msg)
	}
	// 红线：DownloadCommentsAction 不更新 videos.comments_updated_at。
	after := cdVideoCommentsUpdatedAt(t, f, 116231126453314)
	if after != before {
		t.Errorf("update-comments 不应修改 comments_updated_at: before=%+v after=%+v", before, after)
	}

	jobs := cdLoadJobs(t, f.db)
	if len(jobs) != 1 {
		t.Fatalf("go_jobs 任务数 = %d, want 1", len(jobs))
	}
	job := jobs[0]
	if job.Queue != "fast" || job.JobType != "download_comments" || job.Status != "pending" || job.MaxAttempts != 3 {
		t.Errorf("download_comments job = queue:%s job_type:%s status:%s max:%d", job.Queue, job.JobType, job.Status, job.MaxAttempts)
	}
	if job.RunAt != wantNow || job.CreatedAt != wantNow {
		t.Errorf("job run_at=%q created_at=%q, want %q", job.RunAt, job.CreatedAt, wantNow)
	}
	payload := cdDecodePayload(t, job.Payload)
	var videoID int64
	if err := json.Unmarshal(payload["video_id"], &videoID); err != nil || videoID != 116231126453314 {
		t.Errorf("payload video_id = %s, want 116231126453314", payload["video_id"])
	}
	limitRaw, hasLimit := payload["limit"]
	if !hasLimit || string(limitRaw) != "null" {
		t.Errorf("payload limit 必须存在且为 null: %s", job.Payload)
	}
	var sleep int
	_ = json.Unmarshal(payload["sleep"], &sleep)
	if sleep != 3 {
		t.Errorf("payload sleep = %d, want 3", sleep)
	}
	if qn := cdRawString(t, payload["queue_name"]); qn != "fast" {
		t.Errorf("payload queue_name = %q, want fast", qn)
	}

	// comments_updated_at 为 NULL 的视频保持 NULL（样本 116191683151306）。
	recNull := f.do(http.MethodPost, "/api/videos/116191683151306/update-comments", nil)
	if code, _ := cdDecodeCodeMessage(t, recNull); code != 0 {
		t.Errorf("update-comments(NULL 视频) code = %d", code)
	}
	if got := cdVideoCommentsUpdatedAt(t, f, 116191683151306); !got.Null {
		t.Errorf("comments_updated_at 应保持 NULL: %+v", got)
	}

	rec404 := f.do(http.MethodPost, "/api/videos/999999/update-comments", nil)
	if c, m := cdDecodeCodeMessage(t, rec404); c != 404 || m != "Video not found" {
		t.Errorf("update-comments 不存在视频 = code:%d message:%q", c, m)
	}

	// ---- update-stats ----
	recStats := f.do(http.MethodPost, "/api/videos/"+cdTestVideoID+"/update-stats", nil)
	if recStats.Code != http.StatusOK {
		t.Fatalf("POST update-stats 状态码 = %d, want 200", recStats.Code)
	}
	if c, m := cdDecodeCodeMessage(t, recStats); c != 0 || m != "数据更新任务已优先插队执行" {
		t.Errorf("update-stats 响应 = code:%d message:%q", c, m)
	}
	jobs = cdLoadJobs(t, f.db)
	if len(jobs) != 3 {
		t.Fatalf("go_jobs 任务数 = %d, want 3", len(jobs))
	}
	statsJob := jobs[2]
	if statsJob.Queue != "fast" || statsJob.JobType != "pull_video_info" || statsJob.MaxAttempts != 3 {
		t.Errorf("pull_video_info job = queue:%s job_type:%s max:%d", statsJob.Queue, statsJob.JobType, statsJob.MaxAttempts)
	}
	statsPayload := cdDecodePayload(t, statsJob.Payload)
	if bvid := cdRawString(t, statsPayload["bvid"]); bvid != "BV1iKAZzLEP7" {
		t.Errorf("payload bvid = %q, want BV1iKAZzLEP7", bvid)
	}

	recStats404 := f.do(http.MethodPost, "/api/videos/999999/update-stats", nil)
	if c, m := cdDecodeCodeMessage(t, recStats404); c != 404 || m != "Video not found" {
		t.Errorf("update-stats 不存在视频 = code:%d message:%q", c, m)
	}

	// 只读开关不拦截 update-comments / update-stats。
	t.Setenv("BILIBILI_SETTING_READ_ONLY", "true")
	recROComments := f.do(http.MethodPost, "/api/videos/"+cdTestCommentsUpd+"/update-comments", nil)
	if c, _ := cdDecodeCodeMessage(t, recROComments); c != 0 {
		t.Errorf("只读开关下 update-comments 仍应成功, got code=%d", c)
	}
	recROStats := f.do(http.MethodPost, "/api/videos/"+cdTestVideoID+"/update-stats", nil)
	if c, _ := cdDecodeCodeMessage(t, recROStats); c != 0 {
		t.Errorf("只读开关下 update-stats 仍应成功, got code=%d", c)
	}
}

func cdDecodeRefresh(t *testing.T, rec *httptest.ResponseRecorder) (code int, message string, partsQueued int) {
	t.Helper()
	var body struct {
		Code        int    `json:"code"`
		Message     string `json:"message"`
		PartsQueued int    `json:"parts_queued"`
	}
	cdDecodeJSON(t, rec, &body)
	return body.Code, body.Message, body.PartsQueued
}

func TestCommentDanmakuRefreshEndpoint(t *testing.T) {
	f := newCommentDanmakuFixture(t, true)
	cdInsertAudioAndNoPartsVideos(t, f)
	wantNow := storage.FormatJobTime(cdTestNow) // 2026-12-26 12:00:00
	wantDelayed := storage.FormatJobTime(cdTestNow.Add(time.Minute))

	rec := f.do(http.MethodPost, "/api/videos/"+cdTestVideoID+"/danmaku/refresh", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST refresh 状态码 = %d, body=%s", rec.Code, rec.Body.String())
	}
	code, msg, queued := cdDecodeRefresh(t, rec)
	if code != 0 || msg != "弹幕更新任务已加入队列" || queued != 2 {
		t.Errorf("refresh 响应 = code:%d message:%q parts_queued:%d", code, msg, queued)
	}

	jobs := cdLoadJobs(t, f.db)
	if len(jobs) != 2 {
		t.Fatalf("go_jobs 任务数 = %d, want 2", len(jobs))
	}
	if jobs[0].Queue != "slow" || jobs[0].JobType != "download_danmaku" || jobs[0].MaxAttempts != 3 {
		t.Errorf("P1 job = queue:%s job_type:%s max:%d", jobs[0].Queue, jobs[0].JobType, jobs[0].MaxAttempts)
	}
	if jobs[0].RunAt != wantNow {
		t.Errorf("P1 run_at = %q, want %q（第一个分 P 无延迟）", jobs[0].RunAt, wantNow)
	}
	p1 := cdDecodePayload(t, jobs[0].Payload)
	var p1Part int64
	_ = json.Unmarshal(p1["video_part_id"], &p1Part)
	if p1Part != 21916 {
		t.Errorf("P1 video_part_id = %d, want 21916（按 page 升序）", p1Part)
	}
	if _, has := p1["delay_seconds"]; has {
		t.Errorf("第一个分 P 不应带 delay_seconds: %s", jobs[0].Payload)
	}

	if jobs[1].Queue != "slow" || jobs[1].RunAt != wantDelayed {
		t.Errorf("P2 run_at = %q, want %q（延迟 1 分钟）", jobs[1].RunAt, wantDelayed)
	}
	p2 := cdDecodePayload(t, jobs[1].Payload)
	var p2Part, p2Delay int64
	_ = json.Unmarshal(p2["video_part_id"], &p2Part)
	_ = json.Unmarshal(p2["delay_seconds"], &p2Delay)
	if p2Part != 21917 || p2Delay != 60 {
		t.Errorf("P2 = video_part_id:%d delay_seconds:%d, want 21917/60", p2Part, p2Delay)
	}

	// 音频稿件（type=12）→ HTTP 200 code=1。
	recAudio := f.do(http.MethodPost, "/api/videos/424242/danmaku/refresh", nil)
	if recAudio.Code != http.StatusOK {
		t.Errorf("音频稿件状态码 = %d, want 200", recAudio.Code)
	}
	if c, m, q := cdDecodeRefresh(t, recAudio); c != 1 || m != "音频稿件不支持分 P 弹幕同步" || q != 0 {
		t.Errorf("音频稿件响应 = code:%d message:%q parts_queued:%d", c, m, q)
	}

	// 普通视频但无分 P → HTTP 200 code=1。
	recNoParts := f.do(http.MethodPost, "/api/videos/424243/danmaku/refresh", nil)
	if c, m, q := cdDecodeRefresh(t, recNoParts); c != 1 || m != "暂无可更新的分 P" || q != 0 {
		t.Errorf("无分 P 响应 = code:%d message:%q parts_queued:%d", c, m, q)
	}
	if len(cdLoadJobs(t, f.db)) != 2 {
		t.Errorf("音频/无分 P 不应入队")
	}

	// 视频不存在 → HTTP 404 {"message":""}。
	rec404 := f.do(http.MethodPost, "/api/videos/999999/danmaku/refresh", nil)
	if rec404.Code != http.StatusNotFound {
		t.Errorf("不存在视频状态码 = %d, want 404", rec404.Code)
	}
	var msgBody map[string]string
	if err := json.Unmarshal(rec404.Body.Bytes(), &msgBody); err != nil || msgBody["message"] != "" {
		t.Errorf("404 响应体 = %s", rec404.Body.String())
	}
	if ct := rec404.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("404 Content-Type = %q", ct)
	}

	// 非数字 id → HTTP 500（PHP int 类型强转 TypeError）。
	rec500 := f.do(http.MethodPost, "/api/videos/abc/danmaku/refresh", nil)
	if rec500.Code != http.StatusInternalServerError {
		t.Errorf("非数字 id 状态码 = %d, want 500", rec500.Code)
	}
	var errBody map[string]string
	if err := json.Unmarshal(rec500.Body.Bytes(), &errBody); err != nil || errBody["message"] != "Server Error" {
		t.Errorf("非数字 id 响应体 = %s", rec500.Body.String())
	}

	// 只读开关开启 → 403 {"message":""}，且不检查视频是否存在（优先于 404）。
	t.Setenv("BILIBILI_SETTING_READ_ONLY", "true")
	rec403 := f.do(http.MethodPost, "/api/videos/999999/danmaku/refresh", nil)
	if rec403.Code != http.StatusForbidden {
		t.Errorf("只读开关状态码 = %d, want 403", rec403.Code)
	}
	var forbidden map[string]string
	if err := json.Unmarshal(rec403.Body.Bytes(), &forbidden); err != nil || forbidden["message"] != "" {
		t.Errorf("403 响应体 = %s", rec403.Body.String())
	}
	if len(cdLoadJobs(t, f.db)) != 2 {
		t.Errorf("只读开关命中时不应入队")
	}
}

func TestCommentDanmakuRegisterRoutesGlobalDeps(t *testing.T) {
	// 未注入依赖时：路由存在但返回 500 {"message":"Server Error"}（不 panic）。
	SetCommentDanmakuDeps(CommentDanmakuDeps{})
	rMissing := chi.NewRouter()
	RegisterCommentDanmakuRoutes(rMissing)
	recMissing := httptest.NewRecorder()
	rMissing.ServeHTTP(recMissing, httptest.NewRequest(http.MethodGet, "/api/videos/"+cdTestVideoID+"/comments", nil))
	if recMissing.Code != http.StatusInternalServerError {
		t.Errorf("未注入依赖时状态码 = %d, want 500", recMissing.Code)
	}
	var missingBody map[string]string
	if err := json.Unmarshal(recMissing.Body.Bytes(), &missingBody); err != nil || missingBody["message"] != "Server Error" {
		t.Errorf("未注入依赖响应体 = %s", recMissing.Body.String())
	}

	// 通过 SetCommentDanmakuDeps + RegisterCommentDanmakuRoutes 挂载（同时支持 /api 前缀与裸路径）。
	env := newCommentDanmakuFixture(t, true)
	t.Cleanup(func() { SetCommentDanmakuDeps(CommentDanmakuDeps{}) })
	SetCommentDanmakuDeps(CommentDanmakuDeps{
		DB:     env.db,
		Config: &config.Config{DanmakuPath: env.danmakuPath},
		Now:    func() time.Time { return cdTestNow },
	})
	r := chi.NewRouter()
	RegisterCommentDanmakuRoutes(r)

	for _, path := range []string{"/api/videos/" + cdTestVideoID + "/comments", "/videos/" + cdTestVideoID + "/comments"} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s 状态码 = %d, want 200", path, rec.Code)
			continue
		}
		var page cdPaginator
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Errorf("GET %s 响应解析失败: %v", path, err)
			continue
		}
		if page.Total != 69 || len(page.Data) != 20 {
			t.Errorf("GET %s 分页 = total:%d len:%d, want 69/20", path, page.Total, len(page.Data))
		}
	}

	// 7 条路由均已注册：Danmaku 缺 id 返回固定壳。
	for _, path := range []string{"/api/danmaku", "/danmaku"} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s 状态码 = %d, want 200", path, rec.Code)
			continue
		}
		var body struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Code != 1 {
			t.Errorf("GET %s 响应 = %s", path, rec.Body.String())
		}
	}

	// POST 路由（update-stats）通过全局依赖也可用。
	recPost := httptest.NewRecorder()
	r.ServeHTTP(recPost, httptest.NewRequest(http.MethodPost, "/api/videos/"+cdTestVideoID+"/update-stats", nil))
	if code, _ := cdDecodeCodeMessage(t, recPost); code != 0 {
		t.Errorf("UPDATE-STATS 通过全局依赖挂载 code = %d, want 0", code)
	}
}
