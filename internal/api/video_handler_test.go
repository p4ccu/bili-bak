package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/p4ccu/bili-bak/internal/service"
	"github.com/p4ccu/bili-bak/internal/storage"
	"github.com/p4ccu/bili-bak/internal/testfixture"
)

type videoAPIFixture struct {
	handler    http.Handler
	svc        *service.VideoService
	db         *storage.DBManager
	storageDir string
	danmakuDir string
	dir        string
}

func apiTestdata(elem ...string) string {
	return filepath.Join(append([]string{"..", "..", "testdata"}, elem...)...)
}

func apiCopyFile(t *testing.T, src, dst string) {
	t.Helper()
	// 样本库存在时直接复制；缺失时（CI 全新 clone）回落为纯合成夹具。
	testfixture.Materialize(t, src, dst)
}

func TestVideoHandlerProgressPlaylistOrderedByDownloadedAt(t *testing.T) {
	fx := newVideoAPIFixture(t, true, false)

	// 显式设定三个已下载视频的下载时间，以及一个“时间更新但未下载”的干扰项。
	updates := []string{
		`UPDATE videos SET video_downloaded_num = 1, audio_downloaded_num = 0, video_downloaded_at = '2031-01-01 00:00:00' WHERE id = 116164537687686`,
		`UPDATE videos SET video_downloaded_num = 1, audio_downloaded_num = 0, video_downloaded_at = '2031-01-03 00:00:00' WHERE id = 116228408475668`,
		`UPDATE videos SET video_downloaded_num = 1, audio_downloaded_num = 0, video_downloaded_at = '2031-01-02 00:00:00' WHERE id = 116187555962381`,
		`UPDATE videos SET video_downloaded_num = 0, audio_downloaded_num = 0, video_downloaded_at = '2031-01-04 00:00:00' WHERE id = 116191683151306`,
	}
	for _, q := range updates {
		if _, err := fx.db.MainWrite().ExecContext(context.Background(), q); err != nil {
			t.Fatalf("准备样本失败: %v", err)
		}
	}

	rec := doRequest(fx.handler, http.MethodGet, "/api/progress/playlist", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/progress/playlist = %d %s", rec.Code, rec.Body.String())
	}
	list := apiSlice(t, apiDecode(t, rec.Body.Bytes()))
	if len(list) == 0 {
		t.Fatal("进度连播清单为空")
	}
	gotOrder := make([]string, 0, 3)
	for i := 0; i < len(list) && len(gotOrder) < 3; i++ {
		item := apiMap(t, list[i])
		id := apiNum(t, item["id"])
		gotOrder = append(gotOrder, id)
		if id == "116191683151306" {
			t.Error("未下载视频不应进入进度连播清单")
		}
		for _, key := range []string{"id", "title", "bvid", "cover", "cover_image_url", "upper_name", "duration", "view", "danmaku_count"} {
			if _, ok := item[key]; !ok {
				t.Errorf("进度连播清单元素缺少键 %s", key)
			}
		}
	}
	wantOrder := []string{"116228408475668", "116187555962381", "116164537687686"}
	if strings.Join(gotOrder, ",") != strings.Join(wantOrder, ",") {
		t.Errorf("进度连播清单排序 = %v, want 最新下载顺序 %v", gotOrder, wantOrder)
	}
}

func newVideoAPIFixture(t *testing.T, withMarker, readOnly bool) *videoAPIFixture {
	t.Helper()
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "database.sqlite")
	commentsPath := filepath.Join(dir, "comments.sqlite")
	markerPath := filepath.Join(dir, "comments-db-split.json")
	apiCopyFile(t, apiTestdata("database_sample.sqlite"), mainPath)
	apiCopyFile(t, apiTestdata("comments_sample.sqlite"), commentsPath)
	apiCopyFile(t, apiTestdata("comments-db-split.json"), markerPath)
	if !withMarker {
		if err := os.Remove(markerPath); err != nil {
			t.Fatalf("移除标记失败: %v", err)
		}
	}
	db, err := storage.NewDBManager(storage.DBConfig{
		MainPath:     mainPath,
		CommentsPath: commentsPath,
		MarkerPath:   markerPath,
	})
	if err != nil {
		t.Fatalf("NewDBManager 失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	storageDir := t.TempDir()
	danmakuDir := filepath.Join(t.TempDir(), "danmaku")
	svc := service.NewVideoService(service.VideoServiceDeps{
		DB:                db,
		StoragePublicPath: storageDir,
		DanmakuPath:       danmakuDir,
		ReadOnly:          readOnly,
	})
	r := chi.NewRouter()
	NewVideoHandler(svc).Register(r)
	return &videoAPIFixture{
		handler: r, svc: svc, db: db,
		storageDir: storageDir, danmakuDir: danmakuDir, dir: dir,
	}
}

func apiRequest(t *testing.T, h http.Handler, method, target, body, contentType string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, rdr)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func apiDecode(t *testing.T, data []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("JSON 解码失败: %v (%s)", err, data)
	}
	return v
}

func apiMap(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("期望 JSON 对象, got %T (%v)", v, v)
	}
	return m
}

func apiSlice(t *testing.T, v any) []any {
	t.Helper()
	s, ok := v.([]any)
	if !ok {
		t.Fatalf("期望 JSON 数组, got %T (%v)", v, v)
	}
	return s
}

func apiNum(t *testing.T, v any) string {
	t.Helper()
	n, ok := v.(json.Number)
	if !ok {
		t.Fatalf("期望 JSON 数字, got %T (%v)", v, v)
	}
	return n.String()
}

func apiWriteFile(t *testing.T, root, rel string, data []byte) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func apiFileExists(root, rel string) bool {
	_, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
	return err == nil
}

func TestVideoHandlerListFiltersAndValidation(t *testing.T) {
	fx := newVideoAPIFixture(t, true, false)

	rec := doRequest(fx.handler, http.MethodGet, "/api/videos?status=valid&page=1&order=desc", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/videos = %d %s", rec.Code, rec.Body.String())
	}
	body := apiMap(t, apiDecode(t, rec.Body.Bytes()))
	stat := apiMap(t, body["stat"])
	for _, k := range []string{"count", "downloaded", "invalid", "valid", "frozen", "undownloaded"} {
		apiNum(t, stat[k])
	}
	list := apiSlice(t, body["list"])
	if len(list) != 30 {
		t.Fatalf("默认 page_size=30 返回 %d 条", len(list))
	}
	first := apiMap(t, list[0])
	for _, k := range []string{
		"id", "link", "title", "intro", "cover", "bvid", "pubtime", "attr", "invalid", "frozen",
		"cache_image", "page", "fav_time", "created_at", "updated_at", "video_downloaded_at",
		"video_downloaded_num", "duration", "upper_id", "deleted_at", "comments_updated_at",
		"type", "audio_downloaded_num", "tags", "view", "cover_info", "cover_image",
	} {
		if _, ok := first[k]; !ok {
			t.Errorf("列表项缺少键 %s", k)
		}
	}
	if _, exists := first["parts"]; exists {
		t.Error("列表项不应包含 parts 键")
	}
	apiNum(t, first["invalid"])
	apiNum(t, first["frozen"])
	apiNum(t, first["pubtime"])
	apiSlice(t, first["cover_image"])

	// query：bvid / id / title LIKE（含中文 URL 编码）。
	qCases := []struct {
		target string
		want   string
	}{
		{"/api/videos?query=BV1iKAZzLEP7", "116164537687686"},
		{"/api/videos?query=116191683151306", "116191683151306"},
		{"/api/videos?query=" + url.QueryEscape("红石装饰柱"), "116187555962381"},
	}
	for _, c := range qCases {
		r := doRequest(fx.handler, http.MethodGet, c.target, nil)
		if r.Code != http.StatusOK {
			t.Errorf("GET %s = %d", c.target, r.Code)
			continue
		}
		m := apiMap(t, apiDecode(t, r.Body.Bytes()))
		l := apiSlice(t, m["list"])
		if len(l) != 1 || apiNum(t, apiMap(t, l[0])["id"]) != c.want {
			t.Errorf("GET %s 命中 %d 条 (首条 %v), want id=%s", c.target, len(l), l, c.want)
		}
	}

	// status=invalid 全部 invalid=1，stat 与过滤一致。
	r := doRequest(fx.handler, http.MethodGet, "/api/videos?status=invalid&page_size=100", nil)
	m := apiMap(t, apiDecode(t, r.Body.Bytes()))
	invList := apiSlice(t, m["list"])
	if len(invList) == 0 {
		t.Fatal("status=invalid 应命中样本")
	}
	for _, it := range invList {
		if apiNum(t, apiMap(t, it)["invalid"]) != "1" {
			t.Errorf("status=invalid 返回 invalid!=1: %v", it)
		}
	}
	invStat := apiMap(t, m["stat"])
	if apiNum(t, invStat["invalid"]) != apiNum(t, invStat["count"]) {
		t.Errorf("invalid stat = %v", invStat)
	}

	// downloaded=yes / multi_part=yes / fav_id 正负。
	r = doRequest(fx.handler, http.MethodGet, "/api/videos?downloaded=yes", nil)
	for _, it := range apiSlice(t, apiMap(t, apiDecode(t, r.Body.Bytes()))["list"]) {
		if apiNum(t, apiMap(t, it)["video_downloaded_num"]) == "0" {
			t.Errorf("downloaded=yes 返回未下载视频: %v", it)
		}
	}
	favList := apiSlice(t, apiMap(t, apiDecode(t, doRequest(fx.handler, http.MethodGet, "/api/videos?fav_id=3449158586", nil).Body.Bytes()))["list"])
	foundFav := false
	for _, it := range favList {
		if apiNum(t, apiMap(t, it)["id"]) == "116164537687686" {
			foundFav = true
		}
	}
	if !foundFav {
		t.Error("fav_id=3449158586 未包含 116164537687686")
	}
	subList := apiSlice(t, apiMap(t, apiDecode(t, doRequest(fx.handler, http.MethodGet, "/api/videos?fav_id=-3", nil).Body.Bytes()))["list"])
	foundSub := false
	for _, it := range subList {
		if apiNum(t, apiMap(t, it)["id"]) == "117795132080955" {
			foundSub = true
		}
	}
	if !foundSub {
		t.Error("fav_id=-3 未包含 117795132080955")
	}

	// sort=view&order=desc 非增。
	r = doRequest(fx.handler, http.MethodGet, "/api/videos?sort=view&order=desc", nil)
	if r.Code != http.StatusOK {
		t.Fatalf("sort=view = %d", r.Code)
	}
	views := make([]int64, 0)
	for _, it := range apiSlice(t, apiMap(t, apiDecode(t, r.Body.Bytes()))["list"]) {
		n, _ := strconv.ParseInt(apiNum(t, apiMap(t, it)["view"]), 10, 64)
		views = append(views, n)
	}
	for i := 1; i < len(views); i++ {
		if views[i-1] < views[i] {
			t.Errorf("sort=view desc 顺序错误: %d < %d", views[i-1], views[i])
		}
	}

	// 422 校验。
	validationCases := []struct {
		target  string
		message string
		field   string
	}{
		{"/api/videos?sort=bogus", "The selected sort is invalid.", "sort"},
		{"/api/videos?sort=view&order=bogus", "The selected order is invalid.", "order"},
		{"/api/videos?page=0", "The page field must be at least 1.", "page"},
		{"/api/videos?page=abc", "The page field must be an integer.", "page"},
		{"/api/videos?page_size=0", "The page size field must be at least 1.", "page_size"},
		{"/api/videos?fav_id=abc", "The fav id field must be an integer.", "fav_id"},
	}
	for _, c := range validationCases {
		rr := doRequest(fx.handler, http.MethodGet, c.target, nil)
		if rr.Code != http.StatusUnprocessableEntity {
			t.Errorf("GET %s = %d, want 422", c.target, rr.Code)
			continue
		}
		mm := apiMap(t, apiDecode(t, rr.Body.Bytes()))
		if mm["message"] != c.message {
			t.Errorf("GET %s message = %v, want %q", c.target, mm["message"], c.message)
		}
		errs := apiMap(t, mm["errors"])
		if _, ok := errs[c.field]; !ok {
			t.Errorf("GET %s errors 缺少字段 %s: %v", c.target, c.field, errs)
		}
	}

	// 无匹配：list 为 [] 不是 null。
	r = doRequest(fx.handler, http.MethodGet, "/api/videos?query=zzz-no-match-zzz", nil)
	if r.Code != http.StatusOK {
		t.Fatalf("空结果 = %d", r.Code)
	}
	if !strings.Contains(r.Body.String(), `"list":[]`) {
		t.Errorf("空结果 list 应为 []: %s", r.Body.String())
	}

	// 软删除排除。
	if _, err := fx.db.MainWrite().ExecContext(context.Background(),
		`UPDATE videos SET deleted_at='2026-12-26 00:00:00' WHERE id=116191683151306`); err != nil {
		t.Fatal(err)
	}
	r = doRequest(fx.handler, http.MethodGet, "/api/videos?query=116191683151306", nil)
	if len(apiSlice(t, apiMap(t, apiDecode(t, r.Body.Bytes()))["list"])) != 0 {
		t.Error("软删除视频不应出现在列表")
	}
}

func TestVideoHandlerShowDetail(t *testing.T) {
	fx := newVideoAPIFixture(t, true, false)

	rec := doRequest(fx.handler, http.MethodGet, "/api/videos/116164537687686", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET detail = %d %s", rec.Code, rec.Body.String())
	}
	raw := rec.Body.String()
	if !strings.Contains(raw, `"cover_info":{`) || !strings.Contains(raw, `"cover_image":[`) {
		t.Errorf("响应缺少 cover_info/cover_image 双键: %s", raw[:min(len(raw), 400)])
	}
	m := apiMap(t, apiDecode(t, rec.Body.Bytes()))
	if apiNum(t, m["invalid"]) != "0" || apiNum(t, m["frozen"]) != "0" {
		t.Errorf("invalid/frozen 应为数字 0: %v / %v", m["invalid"], m["frozen"])
	}
	if apiNum(t, m["pubtime"]) == "" || apiNum(t, m["fav_time"]) == "" {
		t.Error("pubtime/fav_time 应为 Unix 秒数字")
	}
	if m["deleted_at"] != nil {
		t.Errorf("deleted_at 应为 null: %v", m["deleted_at"])
	}
	coverInfo := apiMap(t, m["cover_info"])
	if coverInfo["image_url"] != m["cover"] {
		t.Errorf("cover 未替换为本地 URL: cover=%v image_url=%v", m["cover"], coverInfo["image_url"])
	}
	if len(apiSlice(t, m["cover_image"])) != 1 {
		t.Errorf("cover_image 应为 1 元素数组: %v", m["cover_image"])
	}

	vp := apiSlice(t, m["video_parts"])
	if len(vp) != 2 {
		t.Fatalf("video_parts = %d, want 2", len(vp))
	}
	first := apiMap(t, vp[0])
	if apiNum(t, first["id"]) != "36421501489" || apiNum(t, first["part"]) != "1" || first["title"] != "淫狱团地" {
		t.Errorf("video_parts[0] = %v", first)
	}
	if first["url"] != "/storage/videos/116164537687686.part36421501489.mp4" {
		t.Errorf("video_parts[0].url = %v", first["url"])
	}
	if first["mobile_url"] != nil || first["downloaded"] != true {
		t.Errorf("video_parts[0] mobile/downloaded = %v / %v", first["mobile_url"], first["downloaded"])
	}
	second := apiMap(t, vp[1])
	if apiNum(t, second["id"]) != "36421501881" {
		t.Errorf("video_parts[1].id = %v", second["id"])
	}

	if len(apiSlice(t, m["parts"])) != 2 {
		t.Errorf("parts 长度 = %d", len(apiSlice(t, m["parts"])))
	}
	if apiNum(t, m["danmaku_count"]) != "131" {
		t.Errorf("danmaku_count = %v, want 131", m["danmaku_count"])
	}
	if len(apiSlice(t, m["favorite"])) != 1 {
		t.Errorf("favorite 长度 = %d", len(apiSlice(t, m["favorite"])))
	}
	if len(apiSlice(t, m["subscriptions"])) != 0 {
		t.Errorf("subscriptions 应为空数组: %v", m["subscriptions"])
	}
	upper := apiMap(t, m["upper"])
	if apiNum(t, upper["mid"]) != "9961250" || upper["name"] != "番库计划" {
		t.Errorf("upper = %v", upper)
	}
	if m["audio_part"] != nil {
		t.Errorf("audio_part 应为 null: %v", m["audio_part"])
	}

	// mobile 文件存在时 mobile_url 非 null（video_parts 与 parts 均生效）。
	mobileRel := "videos/116164537687686.part36421501489_mobile.mp4"
	apiWriteFile(t, fx.storageDir, mobileRel, []byte("m"))
	rec2 := doRequest(fx.handler, http.MethodGet, "/api/videos/116164537687686", nil)
	m2 := apiMap(t, apiDecode(t, rec2.Body.Bytes()))
	vp2 := apiSlice(t, m2["video_parts"])
	if apiMap(t, vp2[0])["mobile_url"] != "/storage/"+mobileRel {
		t.Errorf("video_parts[0].mobile_url = %v", apiMap(t, vp2[0])["mobile_url"])
	}
	if apiMap(t, vp2[1])["mobile_url"] != nil {
		t.Errorf("未建文件的 video_parts[1].mobile_url 应为 null: %v", apiMap(t, vp2[1])["mobile_url"])
	}
	parts2 := apiSlice(t, m2["parts"])
	if apiMap(t, parts2[0])["mobile_url"] != "/storage/"+mobileRel || apiMap(t, parts2[0])["video_download_url"] != "/storage/videos/116164537687686.part36421501489.mp4" {
		t.Errorf("parts[0] 派生 URL 异常: %v", parts2[0])
	}

	// 404：缺失/已软删；响应体为 Laravel APP_DEBUG=false 形态。
	rec404 := doRequest(fx.handler, http.MethodGet, "/api/videos/1", nil)
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("GET 缺失视频 = %d, want 404", rec404.Code)
	}
	if rec404.Body.String() != "{\n    \"message\": \"\"\n}" {
		t.Errorf("404 body = %q", rec404.Body.String())
	}
	if ct := rec404.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("404 Content-Type = %q", ct)
	}
	if _, err := fx.db.MainWrite().ExecContext(context.Background(),
		`UPDATE videos SET deleted_at='2026-12-26 00:00:00' WHERE id=116191683151306`); err != nil {
		t.Fatal(err)
	}
	if rec := doRequest(fx.handler, http.MethodGet, "/api/videos/116191683151306", nil); rec.Code != http.StatusNotFound {
		t.Errorf("已软删视频详情 = %d, want 404", rec.Code)
	}

	// 非数字 id → 500 Server Error（对齐 PHP TypeError）。
	rec500 := doRequest(fx.handler, http.MethodGet, "/api/videos/abc", nil)
	if rec500.Code != http.StatusInternalServerError {
		t.Errorf("GET /api/videos/abc = %d, want 500", rec500.Code)
	}
	if apiMap(t, apiDecode(t, rec500.Body.Bytes()))["message"] != "Server Error" {
		t.Errorf("500 body = %s", rec500.Body.String())
	}
}

func TestVideoHandlerAudioDetail(t *testing.T) {
	fx := newVideoAPIFixture(t, true, false)
	ctx := context.Background()
	const audioID = int64(990000000000001)
	if _, err := fx.db.MainWrite().ExecContext(ctx, `INSERT INTO videos
		(id, link, title, intro, cover, bvid, pubtime, attr, invalid, frozen, cache_image, page,
		 video_downloaded_num, duration, type, audio_downloaded_num, view)
		VALUES (?, 'l', '音频测试', '', 'https://cover', 'BVaudio', '2026-01-01 00:00:00', 0, 0, 0, '', 1, 0, 60, 12, 1, 0)`, audioID); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.db.MainWrite().ExecContext(ctx, `INSERT INTO audio_parts
		(video_id, sid, duration, audio_downloaded_at, audio_download_path, created_at, updated_at)
		VALUES (?, 91001, 60, '2026-01-02 09:00:00', 'videos/au91001.mp3', '2026-01-01 00:00:00', '2026-01-01 00:00:00')`, audioID); err != nil {
		t.Fatal(err)
	}

	rec := doRequest(fx.handler, http.MethodGet, "/api/videos/990000000000001", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET 音频详情 = %d %s", rec.Code, rec.Body.String())
	}
	m := apiMap(t, apiDecode(t, rec.Body.Bytes()))
	vp := apiSlice(t, m["video_parts"])
	if len(vp) != 1 {
		t.Fatalf("音频 video_parts = %d, want 1", len(vp))
	}
	part := apiMap(t, vp[0])
	if _, exists := part["mobile_url"]; exists {
		t.Errorf("音频 video_parts 不应含 mobile_url 键: %v", part)
	}
	if apiNum(t, part["id"]) != "91001" || apiNum(t, part["part"]) != "1" || part["title"] != "音频测试" || part["url"] != "/storage/videos/au91001.mp3" || part["downloaded"] != true {
		t.Errorf("音频 video_parts[0] = %v", part)
	}
	if len(apiSlice(t, m["parts"])) != 0 {
		t.Errorf("音频 parts 应为 []: %v", m["parts"])
	}
	ap := apiMap(t, m["audio_part"])
	if apiNum(t, ap["sid"]) != "91001" || ap["audio_download_url"] != "/storage/videos/au91001.mp3" {
		t.Errorf("audio_part = %v", ap)
	}
	if m["upper"] != nil || m["cover_info"] != nil || len(apiSlice(t, m["cover_image"])) != 0 {
		t.Errorf("音频无封面/UP 期望 null/[]: upper=%v cover=%v images=%v", m["upper"], m["cover_info"], m["cover_image"])
	}
}

func TestVideoHandlerTags(t *testing.T) {
	fx := newVideoAPIFixture(t, true, false)

	rec := doRequest(fx.handler, http.MethodGet, "/api/videos/116164537687686/tags", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET tags = %d", rec.Code)
	}
	m := apiMap(t, apiDecode(t, rec.Body.Bytes()))
	if apiNum(t, m["code"]) != "0" {
		t.Errorf("code = %v", m["code"])
	}
	if tags := apiSlice(t, m["data"]); len(tags) == 0 {
		t.Error("tags 不应为空")
	}

	rec = doRequest(fx.handler, http.MethodGet, "/api/videos/116191683151306/tags", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET NULL tags = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"data":[]`) {
		t.Errorf("tags NULL 应输出 []: %s", rec.Body.String())
	}

	for _, target := range []string{"/api/videos/999999999/tags", "/api/videos/abc/tags"} {
		r := doRequest(fx.handler, http.MethodGet, target, nil)
		if r.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", target, r.Code)
			continue
		}
		mm := apiMap(t, apiDecode(t, r.Body.Bytes()))
		if apiNum(t, mm["code"]) != "404" || mm["message"] != "Video not found" {
			t.Errorf("GET %s body = %v", target, mm)
		}
		if _, hasData := mm["data"]; hasData {
			t.Errorf("GET %s 404 分支不应含 data 键: %v", target, mm)
		}
	}
}

func TestVideoHandlerProgress(t *testing.T) {
	fx := newVideoAPIFixture(t, true, false)

	rec := doRequest(fx.handler, http.MethodGet, "/api/progress", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/progress = %d %s", rec.Code, rec.Body.String())
	}
	m := apiMap(t, apiDecode(t, rec.Body.Bytes()))
	if len(m) != 2 {
		t.Errorf("全量模式应仅含 data/stat 两键: %v", m)
	}
	for _, k := range []string{"offset", "limit", "total", "has_more"} {
		if _, exists := m[k]; exists {
			t.Errorf("全量模式不应包含键 %s", k)
		}
	}
	data := apiSlice(t, m["data"])
	if len(data) != 200 {
		t.Fatalf("全量 data = %d, want 200", len(data))
	}
	if apiNum(t, apiMap(t, m["stat"])["count"]) != "200" {
		t.Errorf("stat.count = %v", apiMap(t, m["stat"])["count"])
	}
	statMap := apiMap(t, m["stat"])
	statDL, _ := strconv.ParseInt(apiNum(t, statMap["downloaded"]), 10, 64)
	statUndl, _ := strconv.ParseInt(apiNum(t, statMap["undownloaded"]), 10, 64)
	if apiNum(t, statMap["count"]) != fmt.Sprint(statDL+statUndl) {
		t.Errorf("progress stat downloaded(%v)+undownloaded(%v) != count(%v)", statDL, statUndl, statMap["count"])
	}
	first := apiMap(t, data[0])
	for _, k := range []string{
		"id", "title", "bvid", "pubtime", "fav_time", "page", "video_downloaded_num",
		"audio_downloaded_num", "frozen", "invalid", "cover", "created_at", "duration", "view", "cover_image_url",
		"is_downloaded",
	} {
		if _, ok := first[k]; !ok {
			t.Errorf("progress 元素缺少键 %s", k)
		}
	}
	var itemDL, itemUndl int64
	for _, it := range data {
		item := apiMap(t, it)
		v := apiNum(t, item["is_downloaded"])
		switch v {
		case "1":
			itemDL++
		case "0":
			itemUndl++
		default:
			t.Errorf("progress.is_downloaded 非法: %v", item["is_downloaded"])
		}
	}
	if itemDL != statDL || itemUndl != statUndl {
		t.Errorf("progress 逐行 is_downloaded 汇总 = %d/%d, want stat %d/%d", itemDL, itemUndl, statDL, statUndl)
	}
	if _, ok := first["cover_info"]; ok {
		t.Error("progress 元素不应包含 cover_info")
	}
	apiNum(t, first["invalid"])
	apiNum(t, first["frozen"])
	apiNum(t, first["pubtime"])
	if _, ok := first["created_at"].(string); !ok {
		t.Errorf("created_at 应为原始字符串: %T", first["created_at"])
	}

	var nullFavFound, coverFound bool
	for _, it := range data {
		item := apiMap(t, it)
		switch apiNum(t, item["id"]) {
		case "116668827175002":
			nullFavFound = true
			if item["fav_time"] != nil {
				t.Errorf("fav_time NULL 应输出 null: %v", item["fav_time"])
			}
		case "116164537687686":
			if s, ok := item["cover_image_url"].(string); ok && strings.HasPrefix(s, "/storage/images/") {
				coverFound = true
			}
		}
	}
	if !nullFavFound || !coverFound {
		t.Errorf("progress 样本断言失败: nullFav=%v cover=%v", nullFavFound, coverFound)
	}

	// 分块模式。
	rec = doRequest(fx.handler, http.MethodGet, "/api/progress?offset=0&limit=1", nil)
	m = apiMap(t, apiDecode(t, rec.Body.Bytes()))
	if apiNum(t, m["offset"]) != "0" || apiNum(t, m["limit"]) != "1" || apiNum(t, m["total"]) != "200" || m["has_more"] != true {
		t.Errorf("分块响应 = %v", m)
	}
	chunkData := apiSlice(t, m["data"])
	if len(chunkData) != 1 || apiNum(t, apiMap(t, chunkData[0])["id"]) != apiNum(t, first["id"]) {
		t.Errorf("分块首条 = %v, want id %v", chunkData, first["id"])
	}

	rec = doRequest(fx.handler, http.MethodGet, "/api/progress?offset=199&limit=1", nil)
	m = apiMap(t, apiDecode(t, rec.Body.Bytes()))
	if m["has_more"] != false || len(apiSlice(t, m["data"])) != 1 {
		t.Errorf("末页响应 = %v", m)
	}

	rec = doRequest(fx.handler, http.MethodGet, "/api/progress?limit=99999", nil)
	m = apiMap(t, apiDecode(t, rec.Body.Bytes()))
	if apiNum(t, m["limit"]) != "5000" || m["has_more"] != false || len(apiSlice(t, m["data"])) != 200 {
		t.Errorf("limit 夹紧响应 = limit %v has_more %v len %d", m["limit"], m["has_more"], len(apiSlice(t, m["data"])))
	}
	for _, target := range []string{"/api/progress?limit=0", "/api/progress?limit=-3", "/api/progress?limit=abc"} {
		r := doRequest(fx.handler, http.MethodGet, target, nil)
		mm := apiMap(t, apiDecode(t, r.Body.Bytes()))
		if apiNum(t, mm["limit"]) != "1" {
			t.Errorf("GET %s limit = %v, want 1", target, mm["limit"])
		}
	}
	rec = doRequest(fx.handler, http.MethodGet, "/api/progress?limit=", nil)
	m = apiMap(t, apiDecode(t, rec.Body.Bytes()))
	if _, exists := m["has_more"]; exists {
		t.Error("limit 为空应走全量模式")
	}

	rec = doRequest(fx.handler, http.MethodGet, "/api/progress?offset=500&limit=10", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"data":[]`) {
		t.Errorf("offset 越界响应 = %d %s", rec.Code, rec.Body.String())
	}
	m = apiMap(t, apiDecode(t, rec.Body.Bytes()))
	if m["has_more"] != false || apiNum(t, m["total"]) != "200" {
		t.Errorf("offset 越界 has_more/total = %v / %v", m["has_more"], m["total"])
	}

	// 软删视频不计入 total/data。
	if _, err := fx.db.MainWrite().ExecContext(context.Background(),
		`UPDATE videos SET deleted_at='2026-12-26 00:00:00' WHERE id=116164537687686`); err != nil {
		t.Fatal(err)
	}
	rec = doRequest(fx.handler, http.MethodGet, "/api/progress?limit=1", nil)
	m = apiMap(t, apiDecode(t, rec.Body.Bytes()))
	if apiNum(t, m["total"]) != "199" {
		t.Errorf("软删后 total = %v, want 199", m["total"])
	}

	// 历史纯数字 fav_time 按 strtotime 语义输出 false。
	if _, err := fx.db.MainWrite().ExecContext(context.Background(),
		`UPDATE videos SET fav_time='1750000000' WHERE id=116668827175002`); err != nil {
		t.Fatal(err)
	}
	rec = doRequest(fx.handler, http.MethodGet, "/api/progress", nil)
	m = apiMap(t, apiDecode(t, rec.Body.Bytes()))
	falseFav := false
	for _, it := range apiSlice(t, m["data"]) {
		item := apiMap(t, it)
		if apiNum(t, item["id"]) == "116668827175002" {
			if b, ok := item["fav_time"].(bool); ok && !b {
				falseFav = true
			}
		}
	}
	if !falseFav {
		t.Error("历史纯数字 fav_time 应输出 JSON false")
	}
}

func TestVideoHandlerDownloadedStatusFilters(t *testing.T) {
	fx := newVideoAPIFixture(t, true, false)
	fetch := func(query string) (map[string]any, []any) {
		rec := doRequest(fx.handler, http.MethodGet, "/api/videos?"+query, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/videos?%s = %d %s", query, rec.Code, rec.Body.String())
		}
		body := apiMap(t, apiDecode(t, rec.Body.Bytes()))
		return apiMap(t, body["stat"]), apiSlice(t, body["list"])
	}
	// 完整缓存口径：status=downloaded / undownloaded 与 stat 同条件且互斥。
	dlStat, dlList := fetch("status=downloaded&page_size=500")
	undlStat, undlList := fetch("status=undownloaded&page_size=500")
	dlCount, _ := strconv.ParseInt(apiNum(t, dlStat["count"]), 10, 64)
	dlDownloaded, _ := strconv.ParseInt(apiNum(t, dlStat["downloaded"]), 10, 64)
	if dlCount <= 0 || dlDownloaded != dlCount || int64(len(dlList)) != dlCount {
		t.Errorf("status=downloaded stat=%v len=%d", dlStat, len(dlList))
	}
	undCount, _ := strconv.ParseInt(apiNum(t, undlStat["count"]), 10, 64)
	undUndownloaded, _ := strconv.ParseInt(apiNum(t, undlStat["undownloaded"]), 10, 64)
	if undCount <= 0 || undUndownloaded != undCount || int64(len(undlList)) != undCount {
		t.Errorf("status=undownloaded stat=%v len=%d", undlStat, len(undlList))
	}
	allStat, _ := fetch("page_size=1")
	allCount, _ := strconv.ParseInt(apiNum(t, allStat["count"]), 10, 64)
	allDownloaded, _ := strconv.ParseInt(apiNum(t, allStat["downloaded"]), 10, 64)
	allUndownloaded, _ := strconv.ParseInt(apiNum(t, allStat["undownloaded"]), 10, 64)
	if allDownloaded+allUndownloaded != allCount || dlCount != allDownloaded || undCount != allUndownloaded {
		t.Errorf("downloaded(%d)+undownloaded(%d) != count(%d) 或与筛选结果不一致", allDownloaded, allUndownloaded, allCount)
	}
	// 逐行校验 status=downloaded 列表均满足完整缓存谓词；undownloaded 列表均不满足。
	for _, it := range dlList {
		m := apiMap(t, it)
		page, _ := strconv.ParseInt(apiNum(t, m["page"]), 10, 64)
		vd, _ := strconv.ParseInt(apiNum(t, m["video_downloaded_num"]), 10, 64)
		ad, _ := strconv.ParseInt(apiNum(t, m["audio_downloaded_num"]), 10, 64)
		if !(page > 0 && vd+ad >= page) {
			t.Errorf("status=downloaded 命中未完整下载视频: id=%v page=%d vd=%d ad=%d", m["id"], page, vd, ad)
		}
	}
	for _, it := range undlList {
		m := apiMap(t, it)
		page, _ := strconv.ParseInt(apiNum(t, m["page"]), 10, 64)
		vd, _ := strconv.ParseInt(apiNum(t, m["video_downloaded_num"]), 10, 64)
		ad, _ := strconv.ParseInt(apiNum(t, m["audio_downloaded_num"]), 10, 64)
		if page > 0 && vd+ad >= page {
			t.Errorf("status=undownloaded 命中已完整下载视频: id=%v page=%d vd=%d ad=%d", m["id"], page, vd, ad)
		}
	}
	// 旧参数向后兼容：downloaded=yes/no 仍可用（保持原有 video_downloaded_num > 0 / = 0 语义）。
	if yesStat, _ := fetch("downloaded=yes&page_size=1"); apiNum(t, yesStat["count"]) == "" {
		t.Error("downloaded=yes 旧参数应保持可用")
	}
	if noStat, _ := fetch("downloaded=no&page_size=1"); apiNum(t, noStat["count"]) == "" {
		t.Error("downloaded=no 旧参数应保持可用")
	}
}

func TestRegisterVideoRoutesLazyInit(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "database.sqlite")
	commentsPath := filepath.Join(dir, "comments.sqlite")
	markerPath := filepath.Join(dir, "comments-db-split.json")
	apiCopyFile(t, apiTestdata("database_sample.sqlite"), mainPath)
	apiCopyFile(t, apiTestdata("comments_sample.sqlite"), commentsPath)
	apiCopyFile(t, apiTestdata("comments-db-split.json"), markerPath)

	t.Setenv("DB_DATABASE", mainPath)
	t.Setenv("COMMENTS_DB_DATABASE", commentsPath)
	t.Setenv("COMMENTS_DB_MARKER", markerPath)
	t.Setenv("STORAGE_PUBLIC_PATH", t.TempDir())
	t.Setenv("DANMAKU_PATH", filepath.Join(t.TempDir(), "danmaku"))
	t.Setenv("BILIBILI_SETTING_READ_ONLY", "false")
	t.Setenv("SSO_ENABLED", "false")
	t.Setenv("PASSWORD_LOGIN_ENABLED", "false")
	t.Setenv("APP_TIMEZONE", "Asia/Shanghai")

	r := chi.NewRouter()
	RegisterVideoRoutes(r)
	rec := doRequest(r, http.MethodGet, "/api/progress?limit=1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("RegisterVideoRoutes 懒初始化 GET = %d %s", rec.Code, rec.Body.String())
	}
	m := apiMap(t, apiDecode(t, rec.Body.Bytes()))
	if apiNum(t, apiMap(t, m["stat"])["count"]) != "200" {
		t.Errorf("stat.count = %v", apiMap(t, m["stat"])["count"])
	}
}

func apiCount(t *testing.T, db *sql.DB, query string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := db.QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count 查询失败 (%s): %v", query, err)
	}
	return n
}

func TestVideoHandlerDeleteNonPermanentAndValidation(t *testing.T) {
	fx := newVideoAPIFixture(t, true, false)
	ctx := context.Background()
	const videoID = int64(116164537687686)

	partBases := []string{
		"videos/116164537687686.mp4",
		"videos/116164537687686.part1.mp4",
		"videos/116164537687686.part2.mp4",
		"videos/116164537687686.part36421501489.mp4",
		"videos/116164537687686.part36421501881.mp4",
	}
	for _, b := range partBases {
		apiWriteFile(t, fx.storageDir, b, []byte("v"))
		apiWriteFile(t, fx.storageDir, b+".hash", []byte("h"))
	}
	mobileFiles := []string{
		"videos/116164537687686.part36421501489_mobile.mp4",
		"videos/116164537687686.part36421501881_mobile.mp4",
	}
	for _, m := range mobileFiles {
		apiWriteFile(t, fx.storageDir, m, []byte("m"))
	}
	apiWriteFile(t, fx.storageDir, "images/keep.webp", []byte("k"))

	// Content-Type: text/plain 的裸 JSON body 也必须可解析。
	rec := apiRequest(t, fx.handler, http.MethodDelete, "/api/videos/116164537687686",
		`{"extend_ids":[],"permanent":false,"requeue":true}`, "text/plain;charset=UTF-8")
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE non-permanent = %d %s", rec.Code, rec.Body.String())
	}
	m := apiMap(t, apiDecode(t, rec.Body.Bytes()))
	if apiNum(t, m["code"]) != "0" || m["message"] != "Video deleted successfully" {
		t.Errorf("DELETE 响应 = %v", m)
	}
	delIDs := apiSlice(t, m["deleted_ids"])
	if len(delIDs) != 1 || apiNum(t, delIDs[0]) != "116164537687686" {
		t.Errorf("deleted_ids = %v", delIDs)
	}

	for _, b := range partBases {
		if apiFileExists(fx.storageDir, b) || apiFileExists(fx.storageDir, b+".hash") {
			t.Errorf("非永久删除后视频/哈希文件仍存在: %s", b)
		}
	}
	for _, mf := range mobileFiles {
		if !apiFileExists(fx.storageDir, mf) {
			t.Errorf("非永久删除不应删除 _mobile.mp4: %s", mf)
		}
	}
	if !apiFileExists(fx.storageDir, "images/keep.webp") {
		t.Error("无关文件被误删")
	}

	var dlNum int64
	var dlAt, deletedAt storage.RawTime
	if err := fx.db.MainRead().QueryRowContext(ctx,
		`SELECT video_downloaded_num, video_downloaded_at, deleted_at FROM videos WHERE id = ?`, videoID).
		Scan(&dlNum, &dlAt, &deletedAt); err != nil {
		t.Fatal(err)
	}
	if dlNum != 0 || !dlAt.Null || !deletedAt.Null {
		t.Errorf("非永久删除后视频状态 = num=%d dl=%+v deleted=%+v", dlNum, dlAt, deletedAt)
	}
	if n := apiCount(t, fx.db.MainRead(), `SELECT COUNT(*) FROM video_parts WHERE video_id = ? AND video_download_path IS NULL AND video_downloaded_at IS NULL AND mobile_download_path IS NOT NULL`, videoID); n != 2 {
		t.Errorf("part 状态重置异常: n=%d", n)
	}
	if n := apiCount(t, fx.db.MainRead(), `SELECT COUNT(*) FROM download_queue WHERE video_id = ? AND type='video' AND status='pending' AND priority=0 AND retry_count=0`, videoID); n != 2 {
		t.Errorf("requeue 入队行数 = %d, want 2", n)
	}

	// Body 校验失败 → 422。
	validationCases := []struct {
		body    string
		message string
		field   string
	}{
		{`{"permanent":"abc"}`, "The permanent field must be true or false.", "permanent"},
		{`{"requeue":2}`, "The requeue field must be true or false.", "requeue"},
		{`{"extend_ids":"x"}`, "The extend ids field must be an array.", "extend_ids"},
		{`{"extend_ids":[1,"x"]}`, "The extend ids.1 field must be an integer.", "extend_ids.1"},
	}
	for _, c := range validationCases {
		r := apiRequest(t, fx.handler, http.MethodDelete, "/api/videos/116164537687686", c.body, "application/json")
		if r.Code != http.StatusUnprocessableEntity {
			t.Errorf("DELETE %s = %d, want 422", c.body, r.Code)
			continue
		}
		mm := apiMap(t, apiDecode(t, r.Body.Bytes()))
		if mm["message"] != c.message {
			t.Errorf("DELETE %s message = %v, want %q", c.body, mm["message"], c.message)
		}
		if _, ok := apiMap(t, mm["errors"])[c.field]; !ok {
			t.Errorf("DELETE %s errors 缺少 %s: %v", c.body, c.field, mm["errors"])
		}
	}
	r := apiRequest(t, fx.handler, http.MethodDelete, "/api/videos/116164537687686", "{", "application/json")
	if r.Code != http.StatusUnprocessableEntity {
		t.Errorf("非法 JSON body = %d, want 422", r.Code)
	}

	// 不存在 ID → HTTP 200 code 1（无 deleted_ids 键）。
	r = apiRequest(t, fx.handler, http.MethodDelete, "/api/videos/999999999999", `{"permanent":false}`, "application/json")
	if r.Code != http.StatusOK {
		t.Fatalf("DELETE 不存在 = %d, want 200", r.Code)
	}
	mm := apiMap(t, apiDecode(t, r.Body.Bytes()))
	if apiNum(t, mm["code"]) != "1" || mm["message"] != "Video deletion failed" {
		t.Errorf("DELETE 不存在响应 = %v", mm)
	}
	if _, has := mm["deleted_ids"]; has {
		t.Errorf("失败响应不应含 deleted_ids: %v", mm)
	}

	// 空 body：permanent 默认 true（硬删）。
	r = apiRequest(t, fx.handler, http.MethodDelete, "/api/videos/116187555962381", "", "")
	if r.Code != http.StatusOK {
		t.Fatalf("DELETE 默认 permanent = %d %s", r.Code, r.Body.String())
	}
	mm = apiMap(t, apiDecode(t, r.Body.Bytes()))
	if apiNum(t, mm["code"]) != "0" {
		t.Errorf("默认 permanent 删除响应 = %v", mm)
	}
	if n := apiCount(t, fx.db.MainRead(), `SELECT COUNT(*) FROM videos WHERE id = 116187555962381`); n != 0 {
		t.Errorf("默认 permanent=true 未硬删: videos=%d", n)
	}
}

func TestVideoHandlerDeletePermanentBatchWithComments(t *testing.T) {
	fx := newVideoAPIFixture(t, true, false)
	ctx := context.Background()
	ids := []int64{116164537687686, 116187555962381}
	cids := []int64{36421501489, 36421501881, 36542482438, 36560701871}

	for _, rel := range []string{
		"videos/116164537687686.mp4",
		"videos/116164537687686.part1.mp4",
		"videos/116164537687686.part36421501489.mp4",
		"videos/116187555962381.part36542482438.mp4",
	} {
		apiWriteFile(t, fx.storageDir, rel, []byte("v"))
		apiWriteFile(t, fx.storageDir, rel+".hash", []byte("h"))
	}
	apiWriteFile(t, fx.storageDir, "videos/au99901.mp3", []byte("a"))
	mobileFile := "videos/116164537687686.part36421501489_mobile.mp4"
	apiWriteFile(t, fx.storageDir, mobileFile, []byte("m"))
	apiWriteFile(t, fx.storageDir, "images/keep.webp", []byte("k"))
	if err := os.MkdirAll(fx.danmakuDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, cid := range cids {
		if err := os.WriteFile(filepath.Join(fx.danmakuDir, strconv.FormatInt(cid, 10)+".json.gz"), []byte("gz"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := fx.db.MainWrite().ExecContext(ctx,
		`INSERT INTO danmaku (video_id, cid, progress, mode, color, content, created_at) VALUES (?, ?, 100, 1, 16777215, 'legacy', '2026-01-01 00:00:00')`,
		ids[0], cids[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.db.MainWrite().ExecContext(ctx,
		`INSERT INTO audio_parts (video_id, sid, duration, audio_download_path, created_at, updated_at) VALUES (?, 99901, 30, 'videos/au99901.mp3', '2026-01-01 00:00:00', '2026-01-01 00:00:00')`,
		ids[0]); err != nil {
		t.Fatal(err)
	}

	commentDB, err := fx.db.CommentReadDB()
	if err != nil {
		t.Fatal(err)
	}
	if n := apiCount(t, commentDB, `SELECT COUNT(*) FROM comments WHERE video_id = ?`, ids[0]); n != 120 {
		t.Fatalf("删除前 comments = %d, want 120", n)
	}

	rec := apiRequest(t, fx.handler, http.MethodDelete, "/api/videos/116164537687686",
		`{"extend_ids":[116187555962381],"permanent":true,"requeue":false}`, "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE permanent = %d %s", rec.Code, rec.Body.String())
	}
	m := apiMap(t, apiDecode(t, rec.Body.Bytes()))
	if apiNum(t, m["code"]) != "0" || m["message"] != "Video deleted successfully" {
		t.Errorf("DELETE permanent 响应 = %v", m)
	}
	delIDs := apiSlice(t, m["deleted_ids"])
	if len(delIDs) != 2 {
		t.Errorf("deleted_ids = %v, want 2 个", delIDs)
	}
	seen := map[string]bool{}
	for _, id := range delIDs {
		seen[apiNum(t, id)] = true
	}
	if !seen["116164537687686"] || !seen["116187555962381"] {
		t.Errorf("deleted_ids 内容异常: %v", delIDs)
	}

	for _, q := range []struct {
		name string
		sql  string
		args []any
		want int64
	}{
		{"videos", `SELECT COUNT(*) FROM videos WHERE id IN (?, ?)`, []any{ids[0], ids[1]}, 0},
		{"video_parts", `SELECT COUNT(*) FROM video_parts WHERE video_id IN (?, ?)`, []any{ids[0], ids[1]}, 0},
		{"audio_parts", `SELECT COUNT(*) FROM audio_parts WHERE video_id IN (?, ?)`, []any{ids[0], ids[1]}, 0},
		{"danmaku", `SELECT COUNT(*) FROM danmaku WHERE video_id IN (?, ?)`, []any{ids[0], ids[1]}, 0},
		{"danmaku_files", `SELECT COUNT(*) FROM danmaku_files WHERE video_id IN (?, ?)`, []any{ids[0], ids[1]}, 0},
		{"favorite_list_videos", `SELECT COUNT(*) FROM favorite_list_videos WHERE video_id IN (?, ?)`, []any{ids[0], ids[1]}, 0},
		{"coverables", `SELECT COUNT(*) FROM coverables WHERE coverable_type = ? AND coverable_id IN (?, ?)`, []any{storage.CoverableTypeVideo, ids[0], ids[1]}, 0},
		{"covers 本体保留", `SELECT COUNT(*) FROM covers WHERE id IN (29031, 29257)`, nil, 2},
		{"其它视频评论保留", `SELECT COUNT(*) FROM comments WHERE video_id = 116228408475668`, nil, 18},
	} {
		db := fx.db.MainRead()
		if strings.Contains(q.name, "评论") {
			db = commentDB
		}
		if got := apiCount(t, db, q.sql, q.args...); got != q.want {
			t.Errorf("%s = %d, want %d", q.name, got, q.want)
		}
	}
	if n := apiCount(t, commentDB, `SELECT COUNT(*) FROM comments WHERE video_id IN (?, ?)`, ids[0], ids[1]); n != 0 {
		t.Errorf("comments.sqlite 未清空: %d", n)
	}

	for _, cid := range cids {
		if apiFileExists(fx.danmakuDir, strconv.FormatInt(cid, 10)+".json.gz") {
			t.Errorf("弹幕文件未删除: %d", cid)
		}
	}
	for _, rel := range []string{
		"videos/116164537687686.mp4", "videos/116164537687686.part36421501489.mp4",
		"videos/116187555962381.part36542482438.mp4", "videos/au99901.mp3",
	} {
		if apiFileExists(fx.storageDir, rel) {
			t.Errorf("永久删除后文件仍存在: %s", rel)
		}
	}
	if !apiFileExists(fx.storageDir, mobileFile) {
		t.Error("_mobile.mp4 不应被删除")
	}
	if !apiFileExists(fx.storageDir, "images/keep.webp") {
		t.Error("无关文件被误删")
	}

	if r := doRequest(fx.handler, http.MethodGet, "/api/videos/116164537687686", nil); r.Code != http.StatusNotFound {
		t.Errorf("永久删除后详情 = %d, want 404", r.Code)
	}
	if r := doRequest(fx.handler, http.MethodGet, "/api/videos/116164537687686/tags", nil); !strings.Contains(r.Body.String(), `"code":404`) {
		t.Errorf("永久删除后 tags = %s", r.Body.String())
	}
}

func TestVideoHandlerDeleteReadOnlyForbidden(t *testing.T) {
	fx := newVideoAPIFixture(t, true, true)
	rec := apiRequest(t, fx.handler, http.MethodDelete, "/api/videos/116164537687686", `{"permanent":false}`, "application/json")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("只读模式 DELETE = %d, want 403", rec.Code)
	}
	if rec.Body.String() != "{\n    \"message\": \"\"\n}" {
		t.Errorf("403 body = %q", rec.Body.String())
	}
	if r := doRequest(fx.handler, http.MethodGet, "/api/videos/116164537687686", nil); r.Code != http.StatusOK {
		t.Errorf("只读模式详情 = %d, want 200", r.Code)
	}
	if n := apiCount(t, fx.db.MainRead(), `SELECT COUNT(*) FROM videos WHERE id = 116164537687686`); n != 1 {
		t.Errorf("403 后视频被删除: %d", n)
	}
}
