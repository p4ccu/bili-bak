package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/p4ccu/bili-bak/internal/service"
	"github.com/p4ccu/bili-bak/internal/storage"
)

type favSubTestEnv struct {
	t           *testing.T
	db          *storage.DBManager
	svc         *service.FavSubService
	handler     http.Handler
	storageRoot string
	dbPath      string
}

type favSubFakeFetcher struct {
	info  *service.FavoriteFolderInfo
	err   error
	calls []string
}

func (f *favSubFakeFetcher) GetFavoriteFolderInfo(_ context.Context, mediaID string) (*service.FavoriteFolderInfo, error) {
	f.calls = append(f.calls, mediaID)
	return f.info, f.err
}

type favSubFakeResolver struct {
	target string
	err    error
	calls  []string
}

func (r *favSubFakeResolver) Resolve(_ context.Context, rawURL string) (string, error) {
	r.calls = append(r.calls, rawURL)
	return r.target, r.err
}

func favSubCopyFile(t *testing.T, src, dst string) {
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
		t.Fatalf("复制样本文件失败 %s: %v", src, err)
	}
	if err := out.Close(); err != nil {
		t.Fatalf("关闭临时文件失败 %s: %v", dst, err)
	}
}

func newFavSubTestEnv(t *testing.T, readOnly bool, mutate func(*service.FavSubServiceDeps)) *favSubTestEnv {
	t.Helper()
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "database.sqlite")
	commentsPath := filepath.Join(dir, "comments.sqlite")
	markerPath := filepath.Join(dir, "comments-db-split.json")
	favSubCopyFile(t, filepath.Join("..", "..", "testdata", "database_sample.sqlite"), mainPath)
	favSubCopyFile(t, filepath.Join("..", "..", "testdata", "comments_sample.sqlite"), commentsPath)
	favSubCopyFile(t, filepath.Join("..", "..", "testdata", "comments-db-split.json"), markerPath)
	storageRoot := filepath.Join(dir, "public")
	if err := os.MkdirAll(filepath.Join(storageRoot, "images"), 0o755); err != nil {
		t.Fatalf("创建临时 storage/images 失败: %v", err)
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
	if err := db.EnsureOperationalTables(context.Background()); err != nil {
		t.Fatalf("EnsureOperationalTables 失败: %v", err)
	}
	deps := service.FavSubServiceDeps{
		DB:                db,
		StoragePublicRoot: storageRoot,
		BasePath:          "",
	}
	if mutate != nil {
		mutate(&deps)
	}
	svc, err := service.NewFavSubService(deps)
	if err != nil {
		t.Fatalf("NewFavSubService 失败: %v", err)
	}
	r := chi.NewRouter()
	NewFavSubHandler(FavSubHandlerDeps{Service: svc, SettingReadOnly: readOnly}).RegisterRoutes(r)
	return &favSubTestEnv{
		t:           t,
		db:          db,
		svc:         svc,
		handler:     r,
		storageRoot: storageRoot,
		dbPath:      mainPath,
	}
}

func favSubRequest(t *testing.T, h http.Handler, method, target, contentType, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func favSubDecode(t *testing.T, rec *httptest.ResponseRecorder) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(rec.Body.Bytes()))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("响应不是合法 JSON: %v; body=%q", err, rec.Body.String())
	}
	return v
}

func favSubDecodeObject(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	v := favSubDecode(t, rec)
	obj, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("响应不是 JSON 对象: %T body=%s", v, rec.Body.String())
	}
	return obj
}

func favSubDecodeArray(t *testing.T, rec *httptest.ResponseRecorder) []any {
	t.Helper()
	v := favSubDecode(t, rec)
	arr, ok := v.([]any)
	if !ok {
		t.Fatalf("响应不是 JSON 数组: %T body=%s", v, rec.Body.String())
	}
	return arr
}

func favSubRequireKeys(t *testing.T, label string, obj map[string]any, want ...string) {
	t.Helper()
	wantSet := make(map[string]struct{}, len(want))
	for _, k := range want {
		wantSet[k] = struct{}{}
		if _, ok := obj[k]; !ok {
			t.Errorf("%s: 缺少键 %q (got=%v)", label, k, favSubKeys(obj))
		}
	}
	for k := range obj {
		if _, ok := wantSet[k]; !ok {
			t.Errorf("%s: 出现契约外键 %q", label, k)
		}
	}
}

func favSubKeys(obj map[string]any) []string {
	out := make([]string, 0, len(obj))
	for k := range obj {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func favSubString(t *testing.T, label string, v any) string {
	t.Helper()
	s, ok := v.(string)
	if !ok {
		t.Errorf("%s: 期望 string，实际 %T (%v)", label, v, v)
		return ""
	}
	return s
}

func favSubInt(t *testing.T, label string, v any) int64 {
	t.Helper()
	num, ok := v.(json.Number)
	if !ok {
		t.Errorf("%s: 期望 number，实际 %T (%v)", label, v, v)
		return 0
	}
	n, err := strconv.ParseInt(num.String(), 10, 64)
	if err != nil {
		t.Errorf("%s: 期望整数，实际 %q", label, num.String())
		return 0
	}
	return n
}

func favSubNull(t *testing.T, label string, v any) {
	t.Helper()
	if v != nil {
		t.Errorf("%s: 期望 null，实际 %T (%v)", label, v, v)
	}
}

func favSubArray(t *testing.T, label string, v any) []any {
	t.Helper()
	arr, ok := v.([]any)
	if !ok {
		t.Errorf("%s: 期望数组，实际 %T (%v)", label, v, v)
		return nil
	}
	return arr
}

func favSubMap(t *testing.T, label string, v any) map[string]any {
	t.Helper()
	obj, ok := v.(map[string]any)
	if !ok {
		t.Errorf("%s: 期望对象，实际 %T (%v)", label, v, v)
		return map[string]any{}
	}
	return obj
}

func favSubMustTimeUnix(t *testing.T, label, local string) int64 {
	t.Helper()
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := time.ParseInLocation("2006-01-02 15:04:05", local, loc)
	if err != nil {
		t.Fatalf("%s: 解析时间 %q 失败: %v", label, local, err)
	}
	return parsed.Unix()
}

func favSubFindByID(t *testing.T, items []any, wantID int64) map[string]any {
	t.Helper()
	for _, item := range items {
		obj := favSubMap(t, "list item", item)
		id, ok := obj["id"].(json.Number)
		if !ok {
			continue
		}
		n, err := strconv.ParseInt(id.String(), 10, 64)
		if err == nil && n == wantID {
			return obj
		}
	}
	t.Fatalf("列表中未找到 id=%d", wantID)
	return nil
}

var (
	favListItemKeys = []string{
		"id", "type", "title", "description", "cover", "media_count",
		"created_at", "updated_at", "ctime", "mtime", "cover_info", "sort_order",
	}
	favoriteDetailKeys = []string{
		"id", "type", "title", "description", "cover", "media_count",
		"created_at", "updated_at", "fid", "mid", "videos",
	}
	subscriptionDetailKeys = []string{
		"id", "type", "title", "description", "cover", "media_count",
		"created_at", "updated_at", "subscription_type", "mid", "season_id",
		"status", "last_check_at", "videos",
	}
	favoriteVideoKeys = []string{
		"id", "title", "cover", "pubtime", "fav_time", "frozen", "page",
		"video_downloaded_num", "audio_downloaded_num", "bvid", "duration",
		"invalid", "view", "cover_info", "pivot", "cover_image",
	}
	subscriptionVideoKeys = []string{
		"id", "title", "cover", "pubtime", "frozen", "page",
		"video_downloaded_num", "audio_downloaded_num", "bvid", "duration",
		"invalid", "view", "cover_info", "pivot", "cover_image",
	}
	lightweightVideoKeys = []string{
		"id", "title", "bvid", "pubtime", "fav_time", "page",
		"video_downloaded_num", "audio_downloaded_num", "frozen", "invalid",
		"cover", "created_at", "duration", "view", "upper_id", "upper_name",
		"danmaku_count", "cover_image_url",
	}
	subscriptionModelKeys = []string{
		"id", "type", "mid", "list_id", "name", "url", "cover", "description",
		"total", "status", "last_check_at", "created_at", "updated_at",
		"cache_image", "media_id", "sort_order", "cover_info", "cover_image",
	}
	coverKeys = []string{
		"id", "type", "url", "filename", "path", "mime_type", "size",
		"width", "height", "created_at", "image_url", "pivot",
	}
	coverPivotKeys = []string{"coverable_type", "coverable_id", "cover_id", "created_at", "updated_at"}
)

func TestFavListFallsBackToLatestVideoCoverWhenFavoriteHasNoCover(t *testing.T) {
	env := newFavSubTestEnv(t, false, nil)
	const favID int64 = 124416686
	var latestVideoID int64
	if err := env.db.MainRead().QueryRow(
		`SELECT v.id FROM favorite_list_videos flv JOIN videos v ON v.id = flv.video_id
		 WHERE flv.favorite_list_id = ? AND v.deleted_at IS NULL
		 ORDER BY COALESCE(strftime('%s', v.fav_time), CAST(v.fav_time AS INTEGER), strftime('%s', v.created_at)) DESC, v.created_at DESC, v.id DESC
		 LIMIT 1`, favID).Scan(&latestVideoID); err != nil {
		t.Fatalf("读取收藏夹最新视频失败: %v", err)
	}
	const latestCover = "https://example.com/latest-video-cover.jpg"
	if _, err := env.db.MainWrite().Exec(`UPDATE videos SET cover = ?, fav_time = '2099-01-01 00:00:00' WHERE id = ?`, latestCover, latestVideoID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.db.MainWrite().Exec(`UPDATE favorite_lists SET cover = '' WHERE id = ?`, favID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.db.MainWrite().Exec(`DELETE FROM coverables WHERE coverable_type = 'favorite_list' AND coverable_id = ?`, favID); err != nil {
		t.Fatal(err)
	}
	rec := favSubRequest(t, env.handler, http.MethodGet, "/api/fav", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/fav = %d %s", rec.Code, rec.Body.String())
	}
	items := favSubDecodeArray(t, rec)
	item := favSubFindByID(t, items, favID)
	if got := favSubString(t, "cover", item["cover"]); got != latestCover {
		t.Fatalf("收藏夹无封面时 cover = %q, want 最新视频封面 %q", got, latestCover)
	}
}

func TestFavSubGetFavListAndDetail(t *testing.T) {
	env := newFavSubTestEnv(t, false, nil)

	rec := favSubRequest(t, env.handler, http.MethodGet, "/api/fav", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/fav = %d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("GET /api/fav Content-Type = %q", ct)
	}
	items := favSubDecodeArray(t, rec)
	if len(items) != 66 {
		t.Fatalf("GET /api/fav 长度 = %d, want 66 (43 收藏夹 + 23 订阅)", len(items))
	}
	// 校验排序：sort_order asc，相同则 abs(id) desc。
	prevSort := int64(-1 << 62)
	prevAbs := int64(1 << 62)
	for i, item := range items {
		obj := favSubMap(t, "list item", item)
		favSubRequireKeys(t, "GET /api/fav item", obj, favListItemKeys...)
		id := favSubInt(t, "list item id", obj["id"])
		so := favSubInt(t, "list item sort_order", obj["sort_order"])
		absID := id
		if absID < 0 {
			absID = -absID
		}
		if so < prevSort || (so == prevSort && absID > prevAbs) {
			t.Fatalf("排序错误 index=%d: sort_order=%d abs(id)=%d 违反 sort_order asc, abs(id) desc", i, so, absID)
		}
		prevSort, prevAbs = so, absID
	}

	favItem := favSubFindByID(t, items, 124416686)
	if got := favSubString(t, "title", favItem["title"]); got != "默认收藏夹" {
		t.Errorf("收藏夹 title = %q", got)
	}
	if got := favSubString(t, "type", favItem["type"]); got != "favorite" {
		t.Errorf("收藏夹 type = %q", got)
	}
	if got := favSubString(t, "description", favItem["description"]); got != "" {
		t.Errorf("收藏夹 description = %q, want \"\"", got)
	}
	if got := favSubString(t, "cover", favItem["cover"]); got != "/storage/images/85a846eca6c7e9deafc02eb9c1460459776f1d93.webp" {
		t.Errorf("收藏夹 cover = %q", got)
	}
	if got := favSubInt(t, "media_count", favItem["media_count"]); got != 3250 {
		t.Errorf("收藏夹 media_count = %d", got)
	}
	if got := favSubInt(t, "ctime", favItem["ctime"]); got != 1497395874 {
		t.Errorf("收藏夹 ctime = %d", got)
	}
	if got := favSubInt(t, "mtime", favItem["mtime"]); got != 1557635493 {
		t.Errorf("收藏夹 mtime = %d", got)
	}
	if _, ok := favItem["created_at"].(json.Number); !ok {
		t.Errorf("收藏夹 created_at 应为 Unix 秒数字: %T", favItem["created_at"])
	}
	favSubNull(t, "收藏夹 cover_info", favItem["cover_info"])

	subItem := favSubFindByID(t, items, -3)
	if got := favSubString(t, "type", subItem["type"]); got != "subscription" {
		t.Errorf("订阅 type = %q", got)
	}
	if got := favSubString(t, "title", subItem["title"]); got != "花兮_honoka" {
		t.Errorf("订阅 title = %q", got)
	}
	if got := favSubInt(t, "media_count", subItem["media_count"]); got != 512 {
		t.Errorf("订阅 media_count = %d (intval(total))", got)
	}
	if got := favSubString(t, "cover", subItem["cover"]); !strings.HasPrefix(got, "https://") {
		t.Errorf("无本地封面时订阅 cover 应为原始 URL, got %q", got)
	}
	favSubNull(t, "订阅 cover_info", subItem["cover_info"])
}

func TestFavSubFavoriteAndSubscriptionDetail(t *testing.T) {
	env := newFavSubTestEnv(t, false, nil)

	rec := favSubRequest(t, env.handler, http.MethodGet, "/api/fav/124416686", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/fav/124416686 = %d", rec.Code)
	}
	detail := favSubDecodeObject(t, rec)
	favSubRequireKeys(t, "fav detail", detail, favoriteDetailKeys...)
	if got := favSubString(t, "cover", detail["cover"]); !strings.HasPrefix(got, "http://") {
		t.Errorf("收藏夹详情顶层 cover 应为原始远程 URL, got %q", got)
	}
	favSubNull(t, "fid", detail["fid"])
	favSubNull(t, "mid", detail["mid"])
	videos := favSubArray(t, "fav detail videos", detail["videos"])
	if len(videos) != 6 {
		t.Fatalf("收藏夹 124416686 视频数 = %d, want 6", len(videos))
	}
	var targetVideo map[string]any
	for _, v := range videos {
		obj := favSubMap(t, "fav video", v)
		favSubRequireKeys(t, "favorite video", obj, favoriteVideoKeys...)
		if favSubInt(t, "video id", obj["id"]) == 117822764089433 {
			targetVideo = obj
		}
	}
	if targetVideo == nil {
		t.Fatal("收藏夹详情未找到视频 117822764089433")
	}
	if got := favSubInt(t, "pubtime", targetVideo["pubtime"]); got != favSubMustTimeUnix(t, "pubtime", "2026-12-21 14:00:07") {
		t.Errorf("pubtime = %d", got)
	}
	if got := favSubInt(t, "fav_time", targetVideo["fav_time"]); got != favSubMustTimeUnix(t, "fav_time", "2026-12-24 17:15:16") {
		t.Errorf("fav_time = %d", got)
	}
	if got := favSubInt(t, "frozen", targetVideo["frozen"]); got != 0 {
		t.Errorf("frozen = %d", got)
	}
	if got := favSubInt(t, "invalid", targetVideo["invalid"]); got != 0 {
		t.Errorf("invalid = %d", got)
	}
	if got := favSubString(t, "video cover", targetVideo["cover"]); got != "/storage/images/e4a0c9fca6b169db826cf64e6491ebb59f9279cd.webp" {
		t.Errorf("内嵌视频 cover 应为本地 URL, got %q", got)
	}
	coverInfo := favSubMap(t, "cover_info", targetVideo["cover_info"])
	favSubRequireKeys(t, "cover_info", coverInfo, coverKeys...)
	if got := favSubString(t, "cover_info.image_url", coverInfo["image_url"]); got != "/storage/images/e4a0c9fca6b169db826cf64e6491ebb59f9279cd.webp" {
		t.Errorf("cover_info.image_url = %q", got)
	}
	pivot := favSubMap(t, "cover pivot", coverInfo["pivot"])
	favSubRequireKeys(t, "cover pivot", pivot, coverPivotKeys...)
	if got := favSubString(t, "cover pivot type", pivot["coverable_type"]); got != storage.CoverableTypeVideo {
		t.Errorf("coverable_type = %q, want %q", got, storage.CoverableTypeVideo)
	}
	if got := favSubInt(t, "cover pivot id", pivot["coverable_id"]); got != 117822764089433 {
		t.Errorf("coverable_id = %d", got)
	}
	if got := len(favSubArray(t, "cover_image", targetVideo["cover_image"])); got != 1 {
		t.Errorf("cover_image 长度 = %d, want 1", got)
	}
	videoPivot := favSubMap(t, "video pivot", targetVideo["pivot"])
	favSubRequireKeys(t, "favorite video pivot", videoPivot, "favorite_list_id", "video_id")
	if got := favSubInt(t, "video pivot favorite_list_id", videoPivot["favorite_list_id"]); got != 124416686 {
		t.Errorf("pivot.favorite_list_id = %d", got)
	}
}

func TestFavSubFavoriteSubscriptionDetailAndMissing(t *testing.T) {
	env := newFavSubTestEnv(t, false, nil)

	rec := favSubRequest(t, env.handler, http.MethodGet, "/api/fav/-3", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/fav/-3 = %d", rec.Code)
	}
	subDetail := favSubDecodeObject(t, rec)
	favSubRequireKeys(t, "sub detail", subDetail, subscriptionDetailKeys...)
	if got := favSubInt(t, "sub detail id", subDetail["id"]); got != -3 {
		t.Errorf("订阅详情 id = %d, want -3", got)
	}
	if got := favSubString(t, "subscription_type", subDetail["subscription_type"]); got != "up" {
		t.Errorf("subscription_type = %q", got)
	}
	if got := favSubString(t, "mid", subDetail["mid"]); got != "91136837" {
		t.Errorf("mid = %q, want string \"91136837\"", got)
	}
	favSubNull(t, "season_id", subDetail["season_id"])
	if got := favSubInt(t, "last_check_at", subDetail["last_check_at"]); got != favSubMustTimeUnix(t, "last_check_at", "2026-12-25 22:20:19") {
		t.Errorf("last_check_at = %d", got)
	}
	subVideos := favSubArray(t, "sub detail videos", subDetail["videos"])
	if len(subVideos) != 9 {
		t.Fatalf("订阅 3 视频数 = %d, want 9", len(subVideos))
	}
	prevPub := int64(1 << 62)
	for _, v := range subVideos {
		obj := favSubMap(t, "subscription video", v)
		favSubRequireKeys(t, "subscription video", obj, subscriptionVideoKeys...)
		if _, exists := obj["fav_time"]; exists {
			t.Error("订阅详情内嵌视频不应包含 fav_time")
		}
		pub := favSubInt(t, "video pubtime", obj["pubtime"])
		if pub > prevPub {
			t.Errorf("订阅详情 videos 未按 pubtime desc 排序: %d > %d", pub, prevPub)
		}
		prevPub = pub
		vp := favSubMap(t, "sub video pivot", obj["pivot"])
		favSubRequireKeys(t, "subscription video pivot", vp, "subscription_id", "video_id")
		if got := favSubInt(t, "pivot subscription_id", vp["subscription_id"]); got != 3 {
			t.Errorf("pivot.subscription_id = %d", got)
		}
	}

	for _, target := range []string{"/api/fav/987654321", "/api/fav/-999999", "/api/fav/0", "/api/fav/not-a-number"} {
		rec = favSubRequest(t, env.handler, http.MethodGet, target, "", "")
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", target, rec.Code)
		}
		if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
			t.Errorf("GET %s body = %q, want []", target, got)
		}
	}
}

func TestFavSubFavVideosLightweight(t *testing.T) {
	env := newFavSubTestEnv(t, false, nil)

	rec := favSubRequest(t, env.handler, http.MethodGet, "/api/fav/124416686/videos", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/fav/124416686/videos = %d", rec.Code)
	}
	videos := favSubDecodeArray(t, rec)
	if len(videos) != 6 {
		t.Fatalf("轻量视频数 = %d, want 6", len(videos))
	}
	var target map[string]any
	prevKey := int64(1 << 62)
	for _, v := range videos {
		obj := favSubMap(t, "lightweight video", v)
		favSubRequireKeys(t, "lightweight video", obj, lightweightVideoKeys...)
		id := favSubInt(t, "id", obj["id"])
		if id == 117822764089433 {
			target = obj
		}
		key := favSubInt(t, "fav_time", obj["fav_time"])
		if key > prevKey {
			t.Errorf("轻量收藏夹视频未按 fav_time 表达式 desc 排序: %d > %d", key, prevKey)
		}
		prevKey = key
	}
	if target == nil {
		t.Fatal("未找到视频 117822764089433")
	}
	if got := favSubString(t, "bvid", target["bvid"]); got != "BV1RJSFzAEc1" {
		t.Errorf("bvid = %q", got)
	}
	if got := favSubInt(t, "pubtime", target["pubtime"]); got != favSubMustTimeUnix(t, "pubtime", "2026-12-21 14:00:07") {
		t.Errorf("pubtime = %d", got)
	}
	if got := favSubInt(t, "fav_time", target["fav_time"]); got != favSubMustTimeUnix(t, "fav_time", "2026-12-24 17:15:16") {
		t.Errorf("fav_time = %d", got)
	}
	if got := favSubString(t, "created_at", target["created_at"]); got != "2026-12-24 17:20:04" {
		t.Errorf("created_at = %q, want 原始 DB 字符串", got)
	}
	if got := favSubString(t, "cover", target["cover"]); !strings.HasPrefix(got, "http://") {
		t.Errorf("轻量 cover 应为原始远程 URL, got %q", got)
	}
	if got := favSubString(t, "cover_image_url", target["cover_image_url"]); got != "/storage/images/e4a0c9fca6b169db826cf64e6491ebb59f9279cd.webp" {
		t.Errorf("cover_image_url = %q", got)
	}
	if got := favSubInt(t, "danmaku_count", target["danmaku_count"]); got != 106 {
		t.Errorf("danmaku_count = %d, want 106", got)
	}
	if got := favSubInt(t, "upper_id", target["upper_id"]); got != 3546984065534716 {
		t.Errorf("upper_id = %d", got)
	}
	if got := favSubString(t, "upper_name", target["upper_name"]); got != "兜里有糖99" {
		t.Errorf("upper_name = %q", got)
	}

	rec = favSubRequest(t, env.handler, http.MethodGet, "/api/fav/-3/videos", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/fav/-3/videos = %d", rec.Code)
	}
	subVideos := favSubDecodeArray(t, rec)
	if len(subVideos) != 9 {
		t.Fatalf("订阅轻量视频数 = %d, want 9", len(subVideos))
	}
	prevPub := int64(1 << 62)
	for _, v := range subVideos {
		obj := favSubMap(t, "sub lightweight video", v)
		favSubRequireKeys(t, "sub lightweight video", obj, lightweightVideoKeys...)
		pub := favSubInt(t, "pubtime", obj["pubtime"])
		if pub > prevPub {
			t.Errorf("订阅轻量视频未按 pubtime desc 排序: %d > %d", pub, prevPub)
		}
		prevPub = pub
	}

	for _, targetPath := range []string{"/api/fav/0/videos", "/api/fav/999999/videos"} {
		rec = favSubRequest(t, env.handler, http.MethodGet, targetPath, "", "")
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", targetPath, rec.Code)
		}
		if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
			t.Errorf("GET %s body = %q, want []", targetPath, got)
		}
	}
}

func favSubWriteSolidPNG(t *testing.T, path string, c color.NRGBA, w, h int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建图片目录失败: %v", err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("创建 PNG 失败: %v", err)
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		t.Fatalf("编码 PNG 失败: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("关闭 PNG 失败: %v", err)
	}
}

func favSubInsertSubscriptionCover(t *testing.T, env *favSubTestEnv, subID int64, filename, coverPath string) int64 {
	t.Helper()
	res, err := env.db.MainWrite().Exec(
		`INSERT INTO covers (type, url, filename, path, mime_type, size, width, height, created_at)
		 VALUES ('subscription', ?, ?, ?, 'image/png', 10, 1, 1, '2026-01-01 00:00:00')`,
		"https://remote/"+filename, filename, coverPath)
	if err != nil {
		t.Fatalf("插入 covers 失败: %v", err)
	}
	coverID, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.db.MainWrite().Exec(
		`INSERT INTO coverables (cover_id, coverable_type, coverable_id, created_at, updated_at)
		 VALUES (?, ?, ?, '2026-01-01 00:00:00', '2026-01-01 00:00:00')`,
		coverID, storage.CoverableTypeSubscription, subID); err != nil {
		t.Fatalf("插入 coverables 失败: %v", err)
	}
	return coverID
}

var subscriptionListKeys = append(append([]string{}, subscriptionModelKeys...), "dominant_color")

func TestFavSubSubscriptionListAndShow(t *testing.T) {
	env := newFavSubTestEnv(t, false, nil)
	favSubWriteSolidPNG(t, filepath.Join(env.storageRoot, "images", "up.png"), color.NRGBA{R: 0x21, G: 0x43, B: 0x65, A: 0xff}, 4, 4)
	favSubInsertSubscriptionCover(t, env, 3, "up.png", "images/up.png")
	favSubWriteSolidPNG(t, filepath.Join(env.storageRoot, "images", "seasons.png"), color.NRGBA{R: 0xAA, G: 0xBB, B: 0xCC, A: 0xff}, 4, 4)
	favSubInsertSubscriptionCover(t, env, 1, "seasons.png", "images/seasons.png")
	favSubInsertSubscriptionCover(t, env, 5, "missing.png", "images/missing.png")

	rec := favSubRequest(t, env.handler, http.MethodGet, "/api/subscription", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/subscription = %d body=%s", rec.Code, rec.Body.String())
	}
	items := favSubDecodeArray(t, rec)
	if len(items) != 23 {
		t.Fatalf("GET /api/subscription 长度 = %d, want 23", len(items))
	}
	for _, item := range items {
		obj := favSubMap(t, "subscription item", item)
		favSubRequireKeys(t, "GET /api/subscription item", obj, subscriptionListKeys...)
		if _, ok := obj["total"].(string); !ok {
			t.Errorf("subscription.total 必须是 JSON 字符串，got %T (%v)", obj["total"], obj["total"])
		}
		if obj["last_check_at"] != nil {
			lca := favSubString(t, "last_check_at", obj["last_check_at"])
			if len(lca) != 16 || lca[4] != '-' || lca[10] != ' ' {
				t.Errorf("last_check_at 格式应为 Y-m-d H:i，got %q", lca)
			}
		}
		if created := favSubString(t, "created_at", obj["created_at"]); created == "" || !strings.HasSuffix(created, "Z") {
			t.Errorf("created_at 应为 UTC ISO 字符串，got %q", created)
		}
		_ = favSubArray(t, "cover_image", obj["cover_image"])
	}

	sub3 := favSubFindByID(t, items, 3)
	if got := favSubString(t, "name", sub3["name"]); got != "花兮_honoka" {
		t.Errorf("sub3 name = %q", got)
	}
	if got := favSubString(t, "total", sub3["total"]); got != "512" {
		t.Errorf("sub3 total = %q, want string \"512\"", got)
	}
	if got := favSubInt(t, "status", sub3["status"]); got != 1 {
		t.Errorf("sub3 status = %d", got)
	}
	if got := favSubString(t, "last_check_at", sub3["last_check_at"]); got != "2026-12-25 22:20" {
		t.Errorf("sub3 last_check_at = %q, want 2026-12-25 22:20", got)
	}
	if got := favSubString(t, "cover", sub3["cover"]); got != "/storage/images/up.png" {
		t.Errorf("sub3 cover = %q, want 本地 URL", got)
	}
	coverInfo3 := favSubMap(t, "sub3 cover_info", sub3["cover_info"])
	favSubRequireKeys(t, "sub3 cover_info", coverInfo3, coverKeys...)
	if got := favSubString(t, "sub3 cover_info.image_url", coverInfo3["image_url"]); got != "/storage/images/up.png" {
		t.Errorf("sub3 image_url = %q", got)
	}
	cp3 := favSubMap(t, "sub3 cover pivot", coverInfo3["pivot"])
	if got := favSubString(t, "sub3 cover pivot type", cp3["coverable_type"]); got != storage.CoverableTypeSubscription {
		t.Errorf("sub3 coverable_type = %q", got)
	}
	if got := len(favSubArray(t, "sub3 cover_image", sub3["cover_image"])); got != 1 {
		t.Errorf("sub3 cover_image 长度 = %d", got)
	}
	if got := favSubString(t, "sub3 dominant_color", sub3["dominant_color"]); got != "#214365" {
		t.Errorf("sub3 dominant_color = %q, want #214365", got)
	}

	sub1 := favSubFindByID(t, items, 1)
	if got := favSubString(t, "sub1 type", sub1["type"]); got != "seasons" {
		t.Errorf("sub1 type = %q", got)
	}
	if got := favSubString(t, "sub1 cover", sub1["cover"]); got != "/storage/images/seasons.png" {
		t.Errorf("sub1 cover = %q", got)
	}
	favSubNull(t, "非 up 订阅 dominant_color", sub1["dominant_color"])

	sub5 := favSubFindByID(t, items, 5)
	if got := favSubString(t, "sub5 cover", sub5["cover"]); got != "/storage/images/missing.png" {
		t.Errorf("sub5 cover = %q", got)
	}
	favSubNull(t, "封面文件缺失 dominant_color", sub5["dominant_color"])
}

func TestFavSubSubscriptionDetailEndpoint(t *testing.T) {
	env := newFavSubTestEnv(t, false, nil)

	rec := favSubRequest(t, env.handler, http.MethodGet, "/api/subscription/3", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/subscription/3 = %d body=%s", rec.Code, rec.Body.String())
	}
	obj := favSubDecodeObject(t, rec)
	wantKeys := append(append([]string{}, subscriptionModelKeys...), "videos")
	favSubRequireKeys(t, "GET /api/subscription/3", obj, wantKeys...)
	if _, has := obj["dominant_color"]; has {
		t.Error("订阅详情不应包含 dominant_color")
	}
	if got := favSubString(t, "total", obj["total"]); got != "512" {
		t.Errorf("total = %q, want string", got)
	}
	if got := favSubString(t, "last_check_at", obj["last_check_at"]); got != "2026-12-25 22:20" {
		t.Errorf("last_check_at = %q", got)
	}
	videos := favSubArray(t, "videos", obj["videos"])
	if len(videos) != 9 {
		t.Fatalf("订阅 3 videos 长度 = %d, want 9", len(videos))
	}
	prevPub := int64(1 << 62)
	for _, v := range videos {
		vid := favSubMap(t, "subscription detail video", v)
		favSubRequireKeys(t, "subscription detail video", vid, subscriptionVideoKeys...)
		pub := favSubInt(t, "pubtime", vid["pubtime"])
		if pub > prevPub {
			t.Errorf("GET /api/subscription/3 videos 未按 pubtime desc 排序")
		}
		prevPub = pub
		if _, exists := vid["fav_time"]; exists {
			t.Error("订阅详情视频不应包含 fav_time")
		}
	}

	// 无视频的订阅：videos 必须是 [] 而不是 null。
	rec = favSubRequest(t, env.handler, http.MethodGet, "/api/subscription/1", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/subscription/1 = %d", rec.Code)
	}
	obj1 := favSubDecodeObject(t, rec)
	videos1, ok := obj1["videos"].([]any)
	if !ok {
		t.Fatalf("订阅 1 videos 类型 = %T, want []", obj1["videos"])
	}
	if len(videos1) != 0 {
		t.Errorf("订阅 1 videos 长度 = %d, want 0", len(videos1))
	}

	for _, target := range []string{"/api/subscription/999999", "/api/subscription/abc"} {
		rec = favSubRequest(t, env.handler, http.MethodGet, target, "", "")
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", target, rec.Code)
		}
		body := favSubDecodeObject(t, rec)
		if got := favSubString(t, "message", body["message"]); got != "Subscription not found" {
			t.Errorf("GET %s message = %q", target, got)
		}
	}
}

func TestFavSubSubscriptionCoverBasePath(t *testing.T) {
	env := newFavSubTestEnv(t, false, func(deps *service.FavSubServiceDeps) {
		deps.BasePath = "/mybili"
	})
	favSubWriteSolidPNG(t, filepath.Join(env.storageRoot, "images", "up.png"), color.NRGBA{R: 0x21, G: 0x43, B: 0x65, A: 0xff}, 2, 2)
	favSubInsertSubscriptionCover(t, env, 3, "up.png", "images/up.png")

	rec := favSubRequest(t, env.handler, http.MethodGet, "/api/subscription/3", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/subscription/3 = %d", rec.Code)
	}
	obj := favSubDecodeObject(t, rec)
	if got := favSubString(t, "cover", obj["cover"]); got != "/mybili/storage/images/up.png" {
		t.Errorf("cover = %q, want 带 base 前缀本地 URL", got)
	}
	coverInfo := favSubMap(t, "cover_info", obj["cover_info"])
	if got := favSubString(t, "cover_info.image_url", coverInfo["image_url"]); got != "/mybili/storage/images/up.png" {
		t.Errorf("image_url = %q", got)
	}
}

func TestFavSubFavVideosLightweightExcludesSoftDeleted(t *testing.T) {
	env := newFavSubTestEnv(t, false, nil)
	// 在临时副本中软删除视频 117822764089433，确认轻量列表与详情均排除。
	if _, err := env.db.MainWrite().Exec(
		`UPDATE videos SET deleted_at = '2026-12-25 00:00:00' WHERE id = 117822764089433`); err != nil {
		t.Fatal(err)
	}
	rec := favSubRequest(t, env.handler, http.MethodGet, "/api/fav/124416686/videos", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET lightweight = %d", rec.Code)
	}
	videos := favSubDecodeArray(t, rec)
	if len(videos) != 5 {
		t.Fatalf("软删后轻量视频数 = %d, want 5", len(videos))
	}
	for _, v := range videos {
		if favSubInt(t, "id", favSubMap(t, "v", v)["id"]) == 117822764089433 {
			t.Error("软删除视频不应出现在轻量列表")
		}
	}
	rec = favSubRequest(t, env.handler, http.MethodGet, "/api/fav/124416686", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET detail = %d", rec.Code)
	}
	detail := favSubDecodeObject(t, rec)
	if got := len(favSubArray(t, "videos", detail["videos"])); got != 5 {
		t.Errorf("软删后详情视频数 = %d, want 5", got)
	}
}

func favSubQueryInt(t *testing.T, db *sql.DB, query string, args ...any) int64 {
	t.Helper()
	var v int64
	if err := db.QueryRow(query, args...).Scan(&v); err != nil {
		t.Fatalf("查询 %q 失败: %v", query, err)
	}
	return v
}

func favSubQueryString(t *testing.T, db *sql.DB, query string, args ...any) string {
	t.Helper()
	var v sql.NullString
	if err := db.QueryRow(query, args...).Scan(&v); err != nil {
		t.Fatalf("查询 %q 失败: %v", query, err)
	}
	return v.String
}

func TestFavSubReorder(t *testing.T) {
	env := newFavSubTestEnv(t, false, nil)
	rec := favSubRequest(t, env.handler, http.MethodPost, "/api/fav/reorder", "application/json",
		`{"ids":[124416686,-3,3981816386,"0"]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/fav/reorder = %d body=%s", rec.Code, rec.Body.String())
	}
	body := favSubDecodeObject(t, rec)
	favSubRequireKeys(t, "reorder response", body, "code", "message")
	if got := favSubInt(t, "code", body["code"]); got != 0 {
		t.Errorf("code = %d, want 0", got)
	}
	if got := favSubString(t, "message", body["message"]); got != "success" {
		t.Errorf("message = %q, want success", got)
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT sort_order FROM favorite_lists WHERE id=?`, 124416686); got != 0 {
		t.Errorf("favorite 124416686 sort_order = %d, want 0", got)
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT sort_order FROM subscriptions WHERE id=?`, 3); got != 1 {
		t.Errorf("subscription 3 sort_order = %d, want 1", got)
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT sort_order FROM favorite_lists WHERE id=?`, 3981816386); got != 2 {
		t.Errorf("favorite 3981816386 sort_order = %d, want 2", got)
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT sort_order FROM favorite_lists WHERE id=?`, 2531829086); got != 2 {
		t.Errorf("未出现在 ids 中的收藏夹 sort_order 不应变化, got %d", got)
	}

	// ids 缺失/非数组/非法 JSON：静默成功且不改动数据。
	for _, payload := range []string{"", "{}", `{"ids":"oops"}`, `{"ids":null}`, `{`} {
		rec = favSubRequest(t, env.handler, http.MethodPost, "/api/fav/reorder", "application/json", payload)
		if rec.Code != http.StatusOK {
			t.Errorf("POST reorder payload=%q status = %d, want 200", payload, rec.Code)
			continue
		}
		body = favSubDecodeObject(t, rec)
		if favSubInt(t, "code", body["code"]) != 0 {
			t.Errorf("payload=%q code != 0", payload)
		}
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT sort_order FROM favorite_lists WHERE id=?`, 124416686); got != 0 {
		t.Errorf("无效 ids 后 sort_order 被改动: %d", got)
	}

	// reorder 不受 setting_read_only 限制。
	ro := newFavSubTestEnv(t, true, nil)
	rec = favSubRequest(t, ro.handler, http.MethodPost, "/api/fav/reorder", "text/plain;charset=UTF-8",
		`{"ids":[2531829086]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("只读环境下 POST reorder = %d, want 200", rec.Code)
	}
	if got := favSubQueryInt(t, ro.db.MainRead(), `SELECT sort_order FROM favorite_lists WHERE id=?`, 2531829086); got != 0 {
		t.Errorf("只读环境 reorder 未生效: sort_order=%d", got)
	}
}

func favSubLatestJobPayload(t *testing.T, db *sql.DB) map[string]any {
	t.Helper()
	var payload string
	if err := db.QueryRow(`SELECT payload FROM go_jobs WHERE job_type='update_subscription' ORDER BY id DESC LIMIT 1`).Scan(&payload); err != nil {
		t.Fatalf("读取最新 update_subscription 任务失败: %v", err)
	}
	dec := json.NewDecoder(strings.NewReader(payload))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil {
		t.Fatalf("解析 go_jobs payload 失败: %v", err)
	}
	return obj
}

func TestFavSubCreateSubscription(t *testing.T) {
	fetcher := &favSubFakeFetcher{info: &service.FavoriteFolderInfo{Mid: "999", Title: "Folder", Cover: "http://remote/f.jpg"}}
	resolver := &favSubFakeResolver{target: "https://space.bilibili.com/2/favlist?fid=54321"}
	env := newFavSubTestEnv(t, false, func(deps *service.FavSubServiceDeps) {
		deps.FavoriteFolderFetcher = fetcher
		deps.ShortURLResolver = resolver
	})
	textPlain := "text/plain;charset=UTF-8"

	// 1) up 类型（text/plain 裸 JSON body 兼容）。
	rec := favSubRequest(t, env.handler, http.MethodPost, "/api/subscription", textPlain,
		`{"type":"up","url":"https://space.bilibili.com/123456"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST subscription(up) = %d body=%s", rec.Code, rec.Body.String())
	}
	body := favSubDecodeObject(t, rec)
	favSubRequireKeys(t, "create response", body, "message")
	if got := favSubString(t, "message", body["message"]); got != "Subscription added successfully" {
		t.Errorf("message = %q", got)
	}
	upID := favSubQueryInt(t, env.db.MainRead(), `SELECT id FROM subscriptions WHERE mid='123456' AND type='up'`)
	if upID == 0 {
		t.Fatal("未创建 up 订阅")
	}
	if got := favSubQueryString(t, env.db.MainRead(), `SELECT url FROM subscriptions WHERE id=?`, upID); got != "https://space.bilibili.com/123456" {
		t.Errorf("up url = %q", got)
	}
	if got := favSubQueryString(t, env.db.MainRead(), `SELECT total FROM subscriptions WHERE id=?`, upID); got != "0" {
		t.Errorf("新订阅 total 默认 = %q, want \"0\"", got)
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT status FROM subscriptions WHERE id=?`, upID); got != 1 {
		t.Errorf("新订阅 status 默认 = %d, want 1", got)
	}
	if got := favSubQueryString(t, env.db.MainRead(), `SELECT queue FROM go_jobs WHERE job_type='update_subscription' ORDER BY id DESC LIMIT 1`); got != "default" {
		t.Errorf("job queue = %q, want default", got)
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT max_attempts FROM go_jobs WHERE job_type='update_subscription' ORDER BY id DESC LIMIT 1`); got != 3 {
		t.Errorf("job max_attempts = %d, want 3", got)
	}
	payload := favSubLatestJobPayload(t, env.db.MainRead())
	if got := favSubInt(t, "payload.subscription_id", payload["subscription_id"]); got != upID {
		t.Errorf("payload.subscription_id = %d, want %d", got, upID)
	}
	if pullAll, ok := payload["pull_all"].(bool); !ok || !pullAll {
		t.Errorf("payload.pull_all = %v, want true", payload["pull_all"])
	}

	// 重复创建复用同一行并再次入队。
	rec = favSubRequest(t, env.handler, http.MethodPost, "/api/subscription", textPlain,
		`{"type":"up","url":"https://space.bilibili.com/123456"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("重复 POST subscription(up) = %d", rec.Code)
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT COUNT(*) FROM subscriptions WHERE mid='123456' AND type='up'`); got != 1 {
		t.Errorf("重复 up 订阅行数 = %d, want 1", got)
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT COUNT(*) FROM go_jobs WHERE job_type='update_subscription'`); got != 2 {
		t.Errorf("update_subscription 任务数 = %d, want 2", got)
	}

	// 2) seasons 已存在（id=1）复用，不新增行。
	rec = favSubRequest(t, env.handler, http.MethodPost, "/api/subscription", textPlain,
		`{"type":"seasons","url":"https://space.bilibili.com/7810173/lists/4290942"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST seasons 已有 = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT COUNT(*) FROM subscriptions WHERE mid='7810173' AND list_id='4290942'`); got != 1 {
		t.Errorf("seasons 复用行数 = %d, want 1", got)
	}
	payload = favSubLatestJobPayload(t, env.db.MainRead())
	if got := favSubInt(t, "seasons payload id", payload["subscription_id"]); got != 1 {
		t.Errorf("seasons 复用 subscription_id = %d, want 1", got)
	}

	// 新 seasons / series / 未知 type（落入 up 分支）创建。
	rec = favSubRequest(t, env.handler, http.MethodPost, "/api/subscription", textPlain,
		`{"type":"seasons","url":"https://space.bilibili.com/7810173/lists/909090"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST new seasons = %d", rec.Code)
	}
	if got := favSubQueryString(t, env.db.MainRead(), `SELECT list_id FROM subscriptions WHERE mid='7810173' AND list_id='909090'`); got != "909090" {
		t.Errorf("新 seasons list_id = %q", got)
	}
	rec = favSubRequest(t, env.handler, http.MethodPost, "/api/subscription", textPlain,
		`{"type":"series","url":"https://space.bilibili.com/555/lists/888"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST series = %d", rec.Code)
	}
	if got := favSubQueryString(t, env.db.MainRead(), `SELECT type FROM subscriptions WHERE mid='555' AND list_id='888'`); got != "series" {
		t.Errorf("series type = %q", got)
	}
	rec = favSubRequest(t, env.handler, http.MethodPost, "/api/subscription", textPlain,
		`{"type":"unknown","url":"https://space.bilibili.com/55555"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST unknown type = %d", rec.Code)
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT COUNT(*) FROM subscriptions WHERE mid='55555' AND type='up'`); got != 1 {
		t.Errorf("未知 type 应落入 up 分支: count=%d", got)
	}
}

func TestFavSubCreateSubscriptionFavorite(t *testing.T) {
	fetcher := &favSubFakeFetcher{info: &service.FavoriteFolderInfo{Mid: "999", Title: "Folder", Cover: "http://remote/f.jpg"}}
	resolver := &favSubFakeResolver{target: "https://space.bilibili.com/2/favlist?fid=54321"}
	env := newFavSubTestEnv(t, false, func(deps *service.FavSubServiceDeps) {
		deps.FavoriteFolderFetcher = fetcher
		deps.ShortURLResolver = resolver
	})
	textPlain := "text/plain;charset=UTF-8"

	rec := favSubRequest(t, env.handler, http.MethodPost, "/api/subscription", textPlain,
		`{"type":"favorite","url":"https://space.bilibili.com/1/favlist?fid=12345"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST favorite = %d body=%s", rec.Code, rec.Body.String())
	}
	favID := favSubQueryInt(t, env.db.MainRead(), `SELECT id FROM subscriptions WHERE media_id='12345'`)
	if favID == 0 {
		t.Fatal("未创建 favorite 订阅")
	}
	if got := favSubQueryString(t, env.db.MainRead(), `SELECT mid FROM subscriptions WHERE id=?`, favID); got != "999" {
		t.Errorf("favorite mid = %q", got)
	}
	if got := favSubQueryString(t, env.db.MainRead(), `SELECT name FROM subscriptions WHERE id=?`, favID); got != "Folder" {
		t.Errorf("favorite name = %q", got)
	}
	if got := favSubQueryString(t, env.db.MainRead(), `SELECT cover FROM subscriptions WHERE id=?`, favID); got != "http://remote/f.jpg" {
		t.Errorf("favorite cover = %q", got)
	}
	if len(fetcher.calls) != 1 || fetcher.calls[0] != "12345" {
		t.Errorf("fetcher calls = %v", fetcher.calls)
	}

	// 同一 media_id 复用（不新增行），url 更新为本次传入值。
	rec = favSubRequest(t, env.handler, http.MethodPost, "/api/subscription", textPlain,
		`{"type":"favorite","url":"https://space.bilibili.com/1/favlist?fid=12345&x=1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("重复 POST favorite = %d", rec.Code)
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT COUNT(*) FROM subscriptions WHERE media_id='12345'`); got != 1 {
		t.Errorf("重复 favorite 行数 = %d, want 1", got)
	}
	if got := favSubQueryString(t, env.db.MainRead(), `SELECT url FROM subscriptions WHERE id=?`, favID); got != "https://space.bilibili.com/1/favlist?fid=12345&x=1" {
		t.Errorf("favorite 复用后 url = %q", got)
	}

	// /ml 形式与纯数字 media_id。
	rec = favSubRequest(t, env.handler, http.MethodPost, "/api/subscription", textPlain,
		`{"type":"favorite","url":"https://space.bilibili.com/1/ml777"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST favorite /ml = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT COUNT(*) FROM subscriptions WHERE media_id='777'`); got != 1 {
		t.Errorf("/ml media_id 777 count = %d", got)
	}
	rec = favSubRequest(t, env.handler, http.MethodPost, "/api/subscription", textPlain,
		`{"type":"favorite","url":"888"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST favorite 纯数字 = %d", rec.Code)
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT COUNT(*) FROM subscriptions WHERE media_id='888'`); got != 1 {
		t.Errorf("纯数字 media_id 888 count = %d", got)
	}

	// b23.tv 短链先展开再解析 fid；存储 url 仍为原始短链。
	rec = favSubRequest(t, env.handler, http.MethodPost, "/api/subscription", textPlain,
		`{"type":"favorite","url":"https://b23.tv/abc"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST favorite 短链 = %d body=%s", rec.Code, rec.Body.String())
	}
	if len(resolver.calls) != 1 || resolver.calls[0] != "https://b23.tv/abc" {
		t.Errorf("resolver calls = %v", resolver.calls)
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT COUNT(*) FROM subscriptions WHERE media_id='54321' AND url='https://b23.tv/abc'`); got != 1 {
		t.Errorf("短链展开后订阅行数 = %d, want 1", got)
	}
}

func TestFavSubCreateSubscriptionErrorsAndReadOnly(t *testing.T) {
	fetcher := &favSubFakeFetcher{info: &service.FavoriteFolderInfo{Mid: "999", Title: "Folder", Cover: "http://remote/f.jpg"}}
	env := newFavSubTestEnv(t, false, func(deps *service.FavSubServiceDeps) {
		deps.FavoriteFolderFetcher = fetcher
	})
	textPlain := "text/plain;charset=UTF-8"

	callsBefore := len(fetcher.calls)
	rec := favSubRequest(t, env.handler, http.MethodPost, "/api/subscription", textPlain,
		`{"type":"favorite","url":"https://example.com/nope"}`)
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("invalid favorite url status = %d, want 500", rec.Code)
	}
	if got := favSubString(t, "invalid favorite message", favSubDecodeObject(t, rec)["message"]); got != "invalid favorite url or id" {
		t.Errorf("invalid favorite message = %q", got)
	}
	if len(fetcher.calls) != callsBefore {
		t.Error("非法 favorite url 不应调用 fetcher")
	}

	cases := []struct {
		payload string
		msg     string
	}{
		{`{"type":"up","url":"not-a-url"}`, "invalid up url"},
		{`{"type":"seasons","url":"https://space.bilibili.com/1"}`, "invalid seasons url"},
		{`{"type":"series","url":"https://space.bilibili.com/1"}`, "invalid series url"},
	}
	for _, tc := range cases {
		rec = favSubRequest(t, env.handler, http.MethodPost, "/api/subscription", textPlain, tc.payload)
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("POST %s status = %d, want 500", tc.payload, rec.Code)
		}
		if got := favSubString(t, "error message", favSubDecodeObject(t, rec)["message"]); got != tc.msg {
			t.Errorf("POST %s message = %q, want %q", tc.payload, got, tc.msg)
		}
	}
	rec = favSubRequest(t, env.handler, http.MethodPost, "/api/subscription", textPlain, ``)
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("空 body POST 订阅 status = %d, want 500", rec.Code)
	}

	nilFetcher := &favSubFakeFetcher{info: nil}
	envNil := newFavSubTestEnv(t, false, func(deps *service.FavSubServiceDeps) {
		deps.FavoriteFolderFetcher = nilFetcher
	})
	rec = favSubRequest(t, envNil.handler, http.MethodPost, "/api/subscription", textPlain,
		`{"type":"favorite","url":"999"}`)
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("fetcher 返回 nil status = %d, want 500", rec.Code)
	}
	if got := favSubString(t, "fetcher nil message", favSubDecodeObject(t, rec)["message"]); got != "无法获取收藏夹信息，请确认ID正确且公开" {
		t.Errorf("fetcher nil message = %q", got)
	}

	envNoFetcher := newFavSubTestEnv(t, false, nil)
	rec = favSubRequest(t, envNoFetcher.handler, http.MethodPost, "/api/subscription", textPlain,
		`{"type":"favorite","url":"999"}`)
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("未配置 fetcher status = %d, want 500", rec.Code)
	}
	if got := favSubString(t, "unconfigured fetcher message", favSubDecodeObject(t, rec)["message"]); !strings.Contains(got, "未配置") {
		t.Errorf("未配置 fetcher message = %q", got)
	}

	ro := newFavSubTestEnv(t, true, func(deps *service.FavSubServiceDeps) {
		deps.FavoriteFolderFetcher = fetcher
	})
	rec = favSubRequest(t, ro.handler, http.MethodPost, "/api/subscription", textPlain,
		`{"type":"up","url":"https://space.bilibili.com/123456"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("只读 POST 订阅 status = %d, want 403", rec.Code)
	}
	if got := favSubQueryInt(t, ro.db.MainRead(), `SELECT COUNT(*) FROM subscriptions WHERE mid='123456'`); got != 0 {
		t.Errorf("只读环境不应创建订阅: count=%d", got)
	}
	if got := favSubQueryInt(t, ro.db.MainRead(), `SELECT COUNT(*) FROM go_jobs WHERE job_type='update_subscription'`); got != 0 {
		t.Errorf("只读环境不应入队: %d", got)
	}
}

func TestFavSubSubscriptionUpdate(t *testing.T) {
	env := newFavSubTestEnv(t, false, nil)
	textPlain := "text/plain;charset=UTF-8"
	origUpdatedAt := favSubQueryString(t, env.db.MainRead(), `SELECT updated_at FROM subscriptions WHERE id=3`)

	// PUT {status:0}（text/plain 裸 JSON）→ 返回 Subscription 模型（无 videos / dominant_color）。
	rec := favSubRequest(t, env.handler, http.MethodPut, "/api/subscription/3", textPlain, `{"status":0}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/subscription/3 = %d body=%s", rec.Code, rec.Body.String())
	}
	obj := favSubDecodeObject(t, rec)
	favSubRequireKeys(t, "PUT response", obj, subscriptionModelKeys...)
	if got := favSubInt(t, "status", obj["status"]); got != 0 {
		t.Errorf("status = %d, want 0", got)
	}
	if got := favSubString(t, "total", obj["total"]); got != "512" {
		t.Errorf("total = %q, want string", got)
	}
	if got := favSubString(t, "last_check_at", obj["last_check_at"]); got != "2026-12-25 22:20" {
		t.Errorf("last_check_at = %q", got)
	}
	favSubNull(t, "cover_info", obj["cover_info"])
	if got := len(favSubArray(t, "cover_image", obj["cover_image"])); got != 0 {
		t.Errorf("cover_image 长度 = %d, want 0", got)
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT status FROM subscriptions WHERE id=3`); got != 0 {
		t.Errorf("DB status = %d, want 0", got)
	}
	if got := favSubQueryString(t, env.db.MainRead(), `SELECT updated_at FROM subscriptions WHERE id=3`); got == origUpdatedAt {
		t.Errorf("更新后 updated_at 未刷新: %q", got)
	}

	// PATCH：文本/数字/varchar 转字符串 + last_check_at cast 输出 Y-m-d H:i。
	rec = favSubRequest(t, env.handler, http.MethodPatch, "/api/subscription/3", textPlain,
		`{"name":"改名","total":12,"last_check_at":"2026-01-02 03:04:05"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/subscription/3 = %d body=%s", rec.Code, rec.Body.String())
	}
	obj = favSubDecodeObject(t, rec)
	if got := favSubString(t, "name", obj["name"]); got != "改名" {
		t.Errorf("name = %q", got)
	}
	if got := favSubString(t, "total", obj["total"]); got != "12" {
		t.Errorf("total = %q, want string \"12\"", got)
	}
	if got := favSubString(t, "last_check_at", obj["last_check_at"]); got != "2026-01-02 03:04" {
		t.Errorf("last_check_at = %q, want 2026-01-02 03:04", got)
	}
	if got := favSubQueryString(t, env.db.MainRead(), `SELECT CAST(last_check_at AS TEXT) FROM subscriptions WHERE id=3`); got != "2026-01-02 03:04:05" {
		t.Errorf("DB last_check_at = %q", got)
	}
	if got := favSubQueryString(t, env.db.MainRead(), `SELECT total FROM subscriptions WHERE id=3`); got != "12" {
		t.Errorf("DB total = %q, want \"12\"", got)
	}

	// media_id 可置 null 也可写字符串。
	rec = favSubRequest(t, env.handler, http.MethodPut, "/api/subscription/3", textPlain, `{"media_id":"123"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT media_id = %d", rec.Code)
	}
	if got := favSubString(t, "media_id", favSubDecodeObject(t, rec)["media_id"]); got != "123" {
		t.Errorf("media_id = %q", got)
	}
	rec = favSubRequest(t, env.handler, http.MethodPut, "/api/subscription/3", textPlain, `{"media_id":null}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT media_id null = %d", rec.Code)
	}
	favSubNull(t, "media_id", favSubDecodeObject(t, rec)["media_id"])

	// 空 body → 返回当前模型。
	rec = favSubRequest(t, env.handler, http.MethodPut, "/api/subscription/3", textPlain, ``)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT empty body = %d", rec.Code)
	}
	if got := favSubString(t, "name", favSubDecodeObject(t, rec)["name"]); got != "改名" {
		t.Errorf("empty body 后 name = %q", got)
	}
}

func TestFavSubSubscriptionUpdateIgnoredAndErrors(t *testing.T) {
	env := newFavSubTestEnv(t, false, nil)
	textPlain := "text/plain;charset=UTF-8"

	// 非 $fillable 字段（list_id/sort_order/cache_image/id/created_at）与 schema 外 season_id 静默忽略。
	querySnapshot := func() []string {
		return []string{
			favSubQueryString(t, env.db.MainRead(), `SELECT COALESCE(list_id,'__NULL__') FROM subscriptions WHERE id=3`),
			favSubQueryString(t, env.db.MainRead(), `SELECT CAST(sort_order AS TEXT) FROM subscriptions WHERE id=3`),
			favSubQueryString(t, env.db.MainRead(), `SELECT cache_image FROM subscriptions WHERE id=3`),
			favSubQueryString(t, env.db.MainRead(), `SELECT created_at FROM subscriptions WHERE id=3`),
			favSubQueryString(t, env.db.MainRead(), `SELECT updated_at FROM subscriptions WHERE id=3`),
		}
	}
	before := querySnapshot()
	rec := favSubRequest(t, env.handler, http.MethodPut, "/api/subscription/3", textPlain,
		`{"list_id":"changed","sort_order":99,"cache_image":"c","season_id":123,"id":999,"created_at":"2000-01-01 00:00:00","unknown":"x"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT ignored fields = %d body=%s", rec.Code, rec.Body.String())
	}
	after := querySnapshot()
	for i := range before {
		if before[i] != after[i] {
			t.Errorf("非 fillable 字段列 %d 被修改: before=%q after=%q", i, before[i], after[i])
		}
	}

	// 非法字段类型 / 非法时间 → 500。
	for _, payload := range []string{`{"status":"abc"}`, `{"type":null}`, `{"last_check_at":"not-a-time"}`} {
		rec = favSubRequest(t, env.handler, http.MethodPut, "/api/subscription/3", textPlain, payload)
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("非法字段 %s status = %d, want 500", payload, rec.Code)
		}
	}

	// 不存在 → 404。
	for _, method := range []string{http.MethodPut, http.MethodPatch} {
		rec = favSubRequest(t, env.handler, method, "/api/subscription/999999", textPlain, `{"status":0}`)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s 不存在订阅 status = %d, want 404", method, rec.Code)
		}
		if got := favSubString(t, "404 message", favSubDecodeObject(t, rec)["message"]); got != "Subscription not found" {
			t.Errorf("404 message = %q", got)
		}
	}

	// setting_read_only → 403 且 DB 不变。
	ro := newFavSubTestEnv(t, true, nil)
	rec = favSubRequest(t, ro.handler, http.MethodPut, "/api/subscription/3", textPlain, `{"status":0}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("只读 PUT status = %d, want 403", rec.Code)
	}
	if got := favSubQueryInt(t, ro.db.MainRead(), `SELECT status FROM subscriptions WHERE id=3`); got != 1 {
		t.Errorf("只读环境 DB status 被修改: %d", got)
	}
}

func favSubWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建目录失败 %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写入文件失败 %s: %v", path, err)
	}
}

func favSubFileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestFavSubDeleteSubscription(t *testing.T) {
	env := newFavSubTestEnv(t, false, nil)
	const favVideoID = int64(117822764089433)
	const sharedVideoID = int64(117801087927507)
	const orphanVideoID = int64(117795132080955)
	const orphanCID = int64(44498488799)

	// 场景构造：117822764089433 被收藏夹引用（即使加入订阅 3 也应保留）；
	// 117801087927507 关联到另一个订阅 900（也应保留）；其余 8 个孤儿视频应永久删除。
	if _, err := env.db.MainWrite().Exec(
		`INSERT INTO subscriptions (type, mid, name, url, cover, description, total, status, cache_image, sort_order, created_at, updated_at)
		 VALUES ('up','900','Other','https://space.bilibili.com/900','','','0',1,0,0,'2026-01-01 00:00:00','2026-01-01 00:00:00')`); err != nil {
		t.Fatalf("插入测试订阅失败: %v", err)
	}
	otherSubID := favSubQueryInt(t, env.db.MainRead(), `SELECT id FROM subscriptions WHERE mid='900' AND type='up'`)
	sharedBvid := favSubQueryString(t, env.db.MainRead(), `SELECT bvid FROM videos WHERE id=?`, sharedVideoID)
	if _, err := env.db.MainWrite().Exec(
		`INSERT INTO subscription_videos (subscription_id, video_id, bvid, created_at, updated_at)
		 VALUES (?, ?, ?, '2026-01-01 00:00:00', '2026-01-01 00:00:00')`, otherSubID, sharedVideoID, sharedBvid); err != nil {
		t.Fatalf("插入 sharedVideo 关联失败: %v", err)
	}
	favBvid := favSubQueryString(t, env.db.MainRead(), `SELECT bvid FROM videos WHERE id=?`, favVideoID)
	if _, err := env.db.MainWrite().Exec(
		`INSERT INTO subscription_videos (subscription_id, video_id, bvid, created_at, updated_at)
		 VALUES (3, ?, ?, '2026-01-01 00:00:00', '2026-01-01 00:00:00')`, favVideoID, favBvid); err != nil {
		t.Fatalf("插入 favVideo 关联失败: %v", err)
	}

	// 订阅 3 封面绑定（删除后应解除绑定但不删除 covers 本体）。
	favSubInsertSubscriptionCover(t, env, 3, "sub3.png", "images/sub3.png")
	coversBefore := favSubQueryInt(t, env.db.MainRead(), `SELECT COUNT(*) FROM covers`)

	// 孤儿视频的文件（含 _mobile.mp4 不应删除）。
	files := []string{
		filepath.Join(env.storageRoot, "videos", strconv.FormatInt(orphanVideoID, 10)+".mp4"),
		filepath.Join(env.storageRoot, "videos", strconv.FormatInt(orphanVideoID, 10)+".mp4.hash"),
		filepath.Join(env.storageRoot, "videos", strconv.FormatInt(orphanVideoID, 10)+".part1.mp4"),
		filepath.Join(env.storageRoot, "videos", strconv.FormatInt(orphanVideoID, 10)+".part1.mp4.hash"),
		filepath.Join(env.storageRoot, "videos", strconv.FormatInt(orphanVideoID, 10)+".part44498488799.mp4"),
		filepath.Join(env.storageRoot, "videos", strconv.FormatInt(orphanVideoID, 10)+".part44498488799.mp4.hash"),
	}
	for _, f := range files {
		favSubWriteFile(t, f, "video")
	}
	mobileFile := filepath.Join(env.storageRoot, "videos", strconv.FormatInt(orphanVideoID, 10)+".part44498488799_mobile.mp4")
	favSubWriteFile(t, mobileFile, "mobile")
	danmakuFile := filepath.Join(env.storageRoot, "danmaku", strconv.FormatInt(orphanCID, 10)+".json.gz")
	favSubWriteFile(t, danmakuFile, "gz")

	// 孤儿视频在评论库（拆库激活）中的评论行。
	cdb, err := env.db.CommentWriteDB()
	if err != nil {
		t.Fatalf("CommentWriteDB 失败: %v", err)
	}
	if _, err := cdb.Exec(
		`INSERT INTO comments (video_id, rpid, oid, mid, uname, avatar, content, "like", root, parent, ctime, created_at, updated_at, pictures, emotes, is_top)
		 VALUES (?, 991234567890, ?, 1, '', '', 'x', 0, 0, 0, '2026-01-01 00:00:00', '2026-01-01 00:00:00', '2026-01-01 00:00:00', '[]', '[]', 0)`,
		orphanVideoID, orphanVideoID); err != nil {
		t.Fatalf("插入评论失败: %v", err)
	}

	// 计算应被永久删除的孤儿视频集合（无收藏夹引用且仅当前订阅引用）。
	rows, err := env.db.MainRead().Query(`SELECT sv.video_id,
		(SELECT COUNT(*) FROM favorite_list_videos f WHERE f.video_id = sv.video_id),
		(SELECT COUNT(*) FROM subscription_videos s WHERE s.video_id = sv.video_id)
		FROM subscription_videos sv WHERE sv.subscription_id = 3`)
	if err != nil {
		t.Fatal(err)
	}
	var orphanIDs []int64
	for rows.Next() {
		var vid, favRefs, subRefs int64
		if err := rows.Scan(&vid, &favRefs, &subRefs); err != nil {
			t.Fatal(err)
		}
		if favRefs == 0 && subRefs == 1 {
			orphanIDs = append(orphanIDs, vid)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	_ = rows.Close()
	if len(orphanIDs) != 8 {
		t.Fatalf("样本孤儿视频数 = %d, want 8", len(orphanIDs))
	}
	foundOrphan := false
	for _, id := range orphanIDs {
		if id == orphanVideoID {
			foundOrphan = true
		}
	}
	if !foundOrphan {
		t.Fatal("孤儿视频集合缺少 117795132080955")
	}

	rec := favSubRequest(t, env.handler, http.MethodDelete, "/api/subscription/3", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/subscription/3 = %d body=%s", rec.Code, rec.Body.String())
	}
	body := favSubDecodeObject(t, rec)
	favSubRequireKeys(t, "delete response", body, "message")
	if got := favSubString(t, "delete message", body["message"]); got != "Subscription deleted successfully" {
		t.Errorf("delete message = %q", got)
	}

	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT COUNT(*) FROM subscriptions WHERE id=3`); got != 0 {
		t.Errorf("订阅 3 未删除")
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT COUNT(*) FROM subscription_videos WHERE subscription_id=3`); got != 0 {
		t.Errorf("订阅 3 的 subscription_videos 未清理: %d", got)
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT COUNT(*) FROM subscriptions WHERE id=?`, otherSubID); got != 1 {
		t.Errorf("其他订阅被误删")
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT COUNT(*) FROM videos WHERE id IN (?,?)`, favVideoID, sharedVideoID); got != 2 {
		t.Errorf("被收藏夹/其他订阅引用的视频不应被删除: %d", got)
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT COUNT(*) FROM favorite_list_videos WHERE video_id=?`, favVideoID); got == 0 {
		t.Errorf("收藏夹关联被误删")
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT COUNT(*) FROM subscription_videos WHERE subscription_id=? AND video_id=?`, otherSubID, sharedVideoID); got != 1 {
		t.Errorf("其他订阅关联被误删")
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT COUNT(*) FROM coverables WHERE coverable_type=? AND coverable_id=3`, storage.CoverableTypeSubscription); got != 0 {
		t.Errorf("订阅封面关联未解除")
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT COUNT(*) FROM covers`); got != coversBefore {
		t.Errorf("covers 本体不应被删除: before=%d after=%d", coversBefore, got)
	}

	// 孤儿视频及其关联/文件/评论被永久清理。
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(orphanIDs)), ",")
	orphanArgs := make([]any, len(orphanIDs))
	for i, id := range orphanIDs {
		orphanArgs[i] = id
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT COUNT(*) FROM videos WHERE id IN (`+placeholders+`)`, orphanArgs...); got != 0 {
		t.Errorf("孤儿 videos 未删除: %d", got)
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT COUNT(*) FROM video_parts WHERE video_id IN (`+placeholders+`)`, orphanArgs...); got != 0 {
		t.Errorf("孤儿 video_parts 未清理: %d", got)
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT COUNT(*) FROM danmaku_files WHERE video_id IN (`+placeholders+`)`, orphanArgs...); got != 0 {
		t.Errorf("孤儿 danmaku_files 未清理: %d", got)
	}
	if got := favSubQueryInt(t, env.db.MainRead(), `SELECT COUNT(*) FROM coverables WHERE coverable_type=? AND coverable_id IN (`+placeholders+`)`,
		append([]any{storage.CoverableTypeVideo}, orphanArgs...)...); got != 0 {
		t.Errorf("孤儿视频封面绑定未清理: %d", got)
	}
	commentCount := 0
	if err := cdb.QueryRow(`SELECT COUNT(*) FROM comments WHERE video_id = ?`, orphanVideoID).Scan(&commentCount); err != nil {
		t.Fatal(err)
	}
	if commentCount != 0 {
		t.Errorf("孤儿视频评论未清理: %d", commentCount)
	}
	for _, f := range files {
		if favSubFileExists(f) {
			t.Errorf("孤儿视频文件未删除: %s", f)
		}
	}
	if !favSubFileExists(mobileFile) {
		t.Error("_mobile.mp4 不应被删除")
	}
	if favSubFileExists(danmakuFile) {
		t.Error("孤儿弹幕文件未删除")
	}

	// 404：不存在/非数字。
	for _, target := range []string{"/api/subscription/999999", "/api/subscription/abc"} {
		rec = favSubRequest(t, env.handler, http.MethodDelete, target, "", "")
		if rec.Code != http.StatusNotFound {
			t.Errorf("DELETE %s = %d, want 404", target, rec.Code)
		}
		if got := favSubString(t, "delete 404 message", favSubDecodeObject(t, rec)["message"]); got != "Subscription not found" {
			t.Errorf("DELETE %s message = %q", target, got)
		}
	}

	// setting_read_only → 403，订阅不被删除。
	ro := newFavSubTestEnv(t, true, nil)
	rec = favSubRequest(t, ro.handler, http.MethodDelete, "/api/subscription/3", "", "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("只读 DELETE status = %d, want 403", rec.Code)
	}
	if got := favSubQueryInt(t, ro.db.MainRead(), `SELECT COUNT(*) FROM subscriptions WHERE id=3`); got != 1 {
		t.Errorf("只读环境订阅被删除")
	}
}

func TestFavSubEmptyListsReturnEmptyArray(t *testing.T) {
	env := newFavSubTestEnv(t, false, nil)
	if _, err := env.db.MainWrite().Exec(`DELETE FROM favorite_list_videos; DELETE FROM subscription_videos; DELETE FROM favorite_lists; DELETE FROM subscriptions`); err != nil {
		t.Fatalf("清空临时样本表失败: %v", err)
	}
	for _, target := range []string{"/api/fav", "/api/subscription", "/api/fav/-1", "/api/fav/1/videos"} {
		rec := favSubRequest(t, env.handler, http.MethodGet, target, "", "")
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", target, rec.Code)
		}
		if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
			t.Errorf("GET %s body = %q, want []（非 null）", target, got)
		}
	}
	rec := favSubRequest(t, env.handler, http.MethodGet, "/api/subscription/1", "", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("清空后 GET /api/subscription/1 = %d, want 404", rec.Code)
	}
}
