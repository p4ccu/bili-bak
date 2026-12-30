package service

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/storage"
	"github.com/p4ccu/bili-bak/internal/testfixture"
)

type svcFixture struct {
	svc        *VideoService
	db         *storage.DBManager
	storageDir string
	danmakuDir string
	dir        string
}

func TestProgressCacheSnapshotServesChunksAndRefreshes(t *testing.T) {
	fx := newSvcFixture(t, true)
	ctx := context.Background()
	cached := NewVideoService(VideoServiceDeps{
		DB:                      fx.db,
		StoragePublicPath:       fx.storageDir,
		DanmakuPath:             fx.danmakuDir,
		ProgressCache:           true,
		ProgressRefreshInterval: time.Hour,
	})
	full, err := cached.Progress(ctx, false, 0, 0)
	if err != nil {
		t.Fatalf("Progress full: %v", err)
	}
	if len(full.Data) == 0 {
		t.Fatal("进度页快照为空")
	}
	if full.Total != int64(len(full.Data)) {
		t.Fatalf("Total = %d, want %d", full.Total, len(full.Data))
	}
	chunked, err := cached.Progress(ctx, true, 1, 2)
	if err != nil {
		t.Fatalf("Progress chunk: %v", err)
	}
	if len(chunked.Data) != 2 || chunked.Data[0].ID != full.Data[1].ID || chunked.Data[1].ID != full.Data[2].ID {
		t.Fatalf("chunk data 与全量切片不一致: %+v", chunked.Data)
	}
	if !chunked.HasMore || chunked.Total != full.Total {
		t.Fatalf("chunk 元数据异常: total=%d has_more=%v", chunked.Total, chunked.HasMore)
	}
	playlist, err := cached.ProgressPlaylist(ctx)
	if err != nil || len(playlist) == 0 {
		t.Fatalf("ProgressPlaylist cache: len=%d err=%v", len(playlist), err)
	}

	firstID := full.Data[0].ID
	oldTitle := full.Data[0].Title
	if _, err := fx.db.MainWrite().ExecContext(ctx, `UPDATE videos SET title = ? WHERE id = ?`, "缓存刷新验证标题", firstID); err != nil {
		t.Fatal(err)
	}
	stale, err := cached.Progress(ctx, false, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if stale.Data[0].Title != oldTitle {
		t.Fatalf("命中缓存时应保持旧标题 %q, got %q", oldTitle, stale.Data[0].Title)
	}
	if err := cached.WarmProgressCache(ctx); err != nil {
		t.Fatalf("WarmProgressCache: %v", err)
	}
	fresh, err := cached.Progress(ctx, false, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Data[0].Title != "缓存刷新验证标题" {
		t.Fatalf("刷新后标题 = %q", fresh.Data[0].Title)
	}
}

func svcTestdata(elem ...string) string {
	return filepath.Join(append([]string{"..", "..", "testdata"}, elem...)...)
}

func svcCopyFile(t *testing.T, src, dst string) {
	t.Helper()
	// 样本库存在时直接复制；缺失时（CI 全新 clone）回落为纯合成夹具。
	testfixture.Materialize(t, src, dst)
}

func newSvcFixture(t *testing.T, withMarker bool) *svcFixture {
	t.Helper()
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "database.sqlite")
	commentsPath := filepath.Join(dir, "comments.sqlite")
	markerPath := filepath.Join(dir, "comments-db-split.json")
	svcCopyFile(t, svcTestdata("database_sample.sqlite"), mainPath)
	svcCopyFile(t, svcTestdata("comments_sample.sqlite"), commentsPath)
	svcCopyFile(t, svcTestdata("comments-db-split.json"), markerPath)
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
	svc := NewVideoService(VideoServiceDeps{
		DB:                db,
		StoragePublicPath: storageDir,
		DanmakuPath:       danmakuDir,
	})
	return &svcFixture{svc: svc, db: db, storageDir: storageDir, danmakuDir: danmakuDir, dir: dir}
}

func svcWriteFile(t *testing.T, root, rel string, data []byte) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func svcFileExists(root, rel string) bool {
	_, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
	return err == nil
}

func svcDecodeJSON(t *testing.T, data []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("JSON 解码失败: %v (%s)", err, data)
	}
	return v
}

func svcToMap(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("期望 JSON 对象, got %T (%v)", v, v)
	}
	return m
}

func svcToSlice(t *testing.T, v any) []any {
	t.Helper()
	s, ok := v.([]any)
	if !ok {
		t.Fatalf("期望 JSON 数组, got %T (%v)", v, v)
	}
	return s
}

func svcNum(t *testing.T, v any) string {
	t.Helper()
	n, ok := v.(json.Number)
	if !ok {
		t.Fatalf("期望 JSON 数字, got %T (%v)", v, v)
	}
	return n.String()
}

func svcMarshal(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal 失败: %v", err)
	}
	return data
}

func TestVideoServiceDetailSample(t *testing.T) {
	fx := newSvcFixture(t, true)
	ctx := context.Background()
	const videoID = int64(116164537687686)

	d, err := fx.svc.GetVideoDetail(ctx, videoID)
	if err != nil {
		t.Fatalf("GetVideoDetail 失败: %v", err)
	}
	loc := storage.DefaultLocation()
	if d.Pubtime.State != 1 || d.Pubtime.Value != time.Date(2026, 3, 3, 17, 37, 0, 0, loc).Unix() {
		t.Errorf("pubtime = %+v", d.Pubtime)
	}
	if d.FavTime.State != 1 || d.FavTime.Value != time.Date(2026, 3, 5, 1, 59, 25, 0, loc).Unix() {
		t.Errorf("fav_time = %+v", d.FavTime)
	}
	if d.Invalid != 0 || d.Frozen != 0 || d.Type != 2 || d.VideoDownloadedNum != 2 {
		t.Errorf("基础字段异常: %+v", d.VideoJSON)
	}
	const coverURL = "/storage/images/af0a8edc0a8197e8f720e66739ec7f721c1c9c3f.webp"
	if d.CoverInfo == nil || d.CoverInfo.ID != 29031 || d.CoverInfo.ImageURL == nil || *d.CoverInfo.ImageURL != coverURL {
		t.Errorf("cover_info = %+v", d.CoverInfo)
	}
	if d.Cover != coverURL {
		t.Errorf("cover = %q, want 本地 URL %q", d.Cover, coverURL)
	}
	if len(d.CoverImage) != 1 || d.CoverImage[0].ID != 29031 {
		t.Errorf("cover_image = %+v", d.CoverImage)
	}
	if pivot, ok := d.CoverInfo.Pivot.(coverPivotWithTimestamps); !ok || pivot.CoverableType != storage.CoverableTypeVideo || pivot.CoverableID != videoID {
		t.Errorf("cover pivot 异常: %#v", d.CoverInfo.Pivot)
	}

	if len(d.VideoParts) != 2 {
		t.Fatalf("video_parts = %d, want 2", len(d.VideoParts))
	}
	first, ok := d.VideoParts[0].(VideoPartItemJSON)
	if !ok {
		t.Fatalf("video_parts[0] 类型 = %T", d.VideoParts[0])
	}
	if first.ID != 36421501489 || first.Part != 1 || first.Title != "淫狱团地" || !first.Downloaded {
		t.Errorf("video_parts[0] = %+v", first)
	}
	wantURL := "/storage/videos/116164537687686.part36421501489.mp4"
	if first.URL == nil || *first.URL != wantURL {
		t.Errorf("video_parts[0].url = %v, want %s", first.URL, wantURL)
	}
	if first.MobileURL != nil {
		t.Errorf("无移动端文件时 mobile_url 应为 null, got %v", *first.MobileURL)
	}

	if len(d.Parts) != 2 || d.Parts[0].VideoDownloadURL == nil || *d.Parts[0].VideoDownloadURL != wantURL || d.Parts[0].MobileURL != nil {
		t.Errorf("parts 异常: %+v", d.Parts)
	}
	if d.Parts[0].VideoDownloadPath == nil || *d.Parts[0].VideoDownloadPath != "videos/116164537687686.part36421501489.mp4" {
		t.Errorf("parts[0].video_download_path = %v", d.Parts[0].VideoDownloadPath)
	}
	if !d.Parts[0].CreatedAt.Valid || d.Parts[0].DanmakuDownloadedAt.String() == "" {
		t.Errorf("parts[0] 时间字段异常: created=%+v danmaku_at=%q", d.Parts[0].CreatedAt, d.Parts[0].DanmakuDownloadedAt.String())
	}

	if d.DanmakuCount != 131 {
		t.Errorf("danmaku_count = %d, want 131", d.DanmakuCount)
	}
	if len(d.Favorite) != 1 {
		t.Fatalf("favorite = %d, want 1", len(d.Favorite))
	}
	fav := d.Favorite[0]
	if fav.ID != 3449158586 || !fav.Ctime.Valid || fav.Ctime.Time.Unix() != 1739518971 {
		t.Errorf("favorite 首项 = %+v", fav)
	}
	if fav.Pivot.VideoID != videoID || fav.Pivot.FavoriteListID != fav.ID {
		t.Errorf("favorite pivot = %+v", fav.Pivot)
	}
	if fav.CoverInfo == nil || fav.CoverInfo.ImageURL == nil || *fav.CoverInfo.ImageURL != "/storage/images/135fb13fdf6b6d694de75e0e26ca65fcccb646b9.webp" {
		t.Errorf("favorite cover_info = %+v", fav.CoverInfo)
	}
	if len(fav.CoverImage) != 1 || fav.CoverImage[0].ID != fav.CoverInfo.ID {
		t.Errorf("favorite cover_image = %+v", fav.CoverImage)
	}
	if fav.Cover != *fav.CoverInfo.ImageURL {
		t.Errorf("favorite cover 未替换为本地 URL: %q", fav.Cover)
	}
	if fp, ok := fav.CoverInfo.Pivot.(coverPivotWithTimestamps); !ok || fp.CoverableType != storage.CoverableTypeFavoriteList || fp.CoverableID != fav.ID {
		t.Errorf("favorite cover pivot = %#v", fav.CoverInfo.Pivot)
	}
	if d.Subscriptions == nil || len(d.Subscriptions) != 0 {
		t.Errorf("subscriptions 应为非 nil 空数组: %#v", d.Subscriptions)
	}
	if d.Upper == nil || d.Upper.Mid != 9961250 || d.Upper.Name != "番库计划" {
		t.Errorf("upper = %+v", d.Upper)
	}
	if d.AudioPart != nil {
		t.Errorf("audio_part 应为 null: %+v", d.AudioPart)
	}

	// Wire 类型核对：invalid/frozen 为数字，deleted_at=null，tags 为数组。
	m := svcToMap(t, svcDecodeJSON(t, svcMarshal(t, d)))
	if svcNum(t, m["invalid"]) != "0" || svcNum(t, m["frozen"]) != "0" {
		t.Errorf("invalid/frozen 应为数字 0: %v / %v", m["invalid"], m["frozen"])
	}
	if svcNum(t, m["pubtime"]) == "" || svcNum(t, m["fav_time"]) == "" {
		t.Errorf("pubtime/fav_time 应为数字")
	}
	if m["deleted_at"] != nil {
		t.Errorf("deleted_at 应为 null: %v", m["deleted_at"])
	}
	for _, key := range []string{"cover_info", "cover_image", "video_parts", "danmaku_count", "parts", "favorite", "subscriptions", "upper", "audio_part"} {
		if _, ok := m[key]; !ok {
			t.Errorf("详情缺少键 %s", key)
		}
	}
	if len(svcToSlice(t, m["tags"])) == 0 {
		t.Errorf("tags 应为非空数组: %v", m["tags"])
	}

	// mobile_download_path 对应文件存在时 mobile_url 非 null。
	rel := "videos/116164537687686.part36421501489_mobile.mp4"
	svcWriteFile(t, fx.storageDir, rel, []byte("m"))
	d2, err := fx.svc.GetVideoDetail(ctx, videoID)
	if err != nil {
		t.Fatal(err)
	}
	first2 := d2.VideoParts[0].(VideoPartItemJSON)
	if first2.MobileURL == nil || *first2.MobileURL != "/storage/"+rel {
		t.Errorf("文件存在时 mobile_url = %v, want /storage/%s", first2.MobileURL, rel)
	}
	if d2.Parts[0].MobileURL == nil || *d2.Parts[0].MobileURL != "/storage/"+rel {
		t.Errorf("parts[0].mobile_url = %v", d2.Parts[0].MobileURL)
	}
	if second, ok := d2.VideoParts[1].(VideoPartItemJSON); !ok || second.MobileURL != nil {
		t.Errorf("未创建文件的 part[1].mobile_url 应为 null: %+v", d2.VideoParts[1])
	}
}

func TestVideoDetailUpperAvatarCoverByMid(t *testing.T) {
	fx := newSvcFixture(t, true)
	ctx := context.Background()
	const videoID = int64(116164537687686)
	const upperMid = int64(9961250)

	// 模拟线上：upper 表自增 id 与 mid 不同；coverables 按 mid 关联 UP 头像。
	if _, err := fx.db.MainWrite().ExecContext(ctx,
		`INSERT INTO covers (id, type, url, filename, path, mime_type, size, width, height, created_at)
		 VALUES (990022, 'avatar', '', '9961250.webp', 'images/9961250.webp', 'image/webp', 1234, 64, 64, '2024-01-01 00:00:00')`); err != nil {
		t.Fatalf("insert cover: %v", err)
	}
	if _, err := fx.db.MainWrite().ExecContext(ctx,
		`INSERT INTO coverables (cover_id, coverable_type, coverable_id, created_at, updated_at)
		 VALUES (990022, ?, ?, '2024-01-01 00:00:00', '2024-01-01 00:00:00')`,
		storage.CoverableTypeUpper, upperMid); err != nil {
		t.Fatalf("insert coverable: %v", err)
	}

	detail, err := fx.svc.GetVideoDetail(ctx, videoID)
	if err != nil {
		t.Fatalf("GetVideoDetail: %v", err)
	}
	if detail.Upper == nil || detail.Upper.Mid != upperMid {
		t.Fatalf("detail.Upper = %+v, want mid=%d", detail.Upper, upperMid)
	}
	if detail.Upper.CoverInfo == nil || detail.Upper.CoverInfo.ImageURL == nil || *detail.Upper.CoverInfo.ImageURL != "/storage/images/9961250.webp" {
		t.Fatalf("UP 主头像 cover_info 缺失或错误: %+v", detail.Upper.CoverInfo)
	}
	if len(detail.Upper.CoverImage) != 1 {
		t.Fatalf("UP 主 cover_image 数量=%d, want 1", len(detail.Upper.CoverImage))
	}
}

func TestVideoServiceDetailSubscriptionAndAudio(t *testing.T) {
	fx := newSvcFixture(t, true)
	ctx := context.Background()

	// 订阅关系：total 为字符串，last_check_at 为 Y-m-d H:i，pivot 含 video_id/subscription_id。
	d, err := fx.svc.GetVideoDetail(ctx, 117795132080955)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Subscriptions) == 0 {
		t.Fatal("117795132080955 应关联订阅")
	}
	m := svcToMap(t, svcDecodeJSON(t, svcMarshal(t, d)))
	subs := svcToSlice(t, m["subscriptions"])
	sub := svcToMap(t, subs[0])
	if sub["type"] != "up" || sub["mid"] != "91136837" || sub["total"] != "512" {
		t.Errorf("subscription 字段异常: %v", sub)
	}
	if sub["last_check_at"] != "2026-12-25 22:20" {
		t.Errorf("last_check_at = %v, want 2026-12-25 22:20", sub["last_check_at"])
	}
	pivot := svcToMap(t, sub["pivot"])
	if svcNum(t, pivot["subscription_id"]) != "3" || svcNum(t, pivot["video_id"]) != "117795132080955" {
		t.Errorf("subscription pivot = %v", pivot)
	}

	// 音频稿件：video_parts 单元素且无 mobile_url 键；audio_part 含 URL。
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
	ad, err := fx.svc.GetVideoDetail(ctx, audioID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ad.VideoParts) != 1 {
		t.Fatalf("音频 video_parts = %d, want 1", len(ad.VideoParts))
	}
	ap, ok := ad.VideoParts[0].(AudioVideoPartItemJSON)
	if !ok {
		t.Fatalf("音频 video_parts[0] 类型 = %T", ad.VideoParts[0])
	}
	if ap.ID != 91001 || ap.Part != 1 || ap.Title != "音频测试" || !ap.Downloaded || ap.URL == nil || *ap.URL != "/storage/videos/au91001.mp3" {
		t.Errorf("音频 video_parts[0] = %+v", ap)
	}
	partMap := svcToMap(t, svcDecodeJSON(t, svcMarshal(t, ad.VideoParts[0])))
	if _, exists := partMap["mobile_url"]; exists {
		t.Errorf("音频 video_parts 不应输出 mobile_url 键: %v", partMap)
	}
	if len(ad.Parts) != 0 || ad.Parts == nil {
		t.Errorf("音频 parts 应为非 nil 空数组: %#v", ad.Parts)
	}
	if ad.AudioPart == nil || ad.AudioPart.Sid != 91001 || ad.AudioPart.AudioDownloadURL == nil || *ad.AudioPart.AudioDownloadURL != "/storage/videos/au91001.mp3" {
		t.Errorf("audio_part = %+v", ad.AudioPart)
	}
	if ad.AudioPart.AudioDownloadPath == nil || *ad.AudioPart.AudioDownloadPath != "videos/au91001.mp3" {
		t.Errorf("audio_download_path = %v", ad.AudioPart.AudioDownloadPath)
	}
	if ad.Upper != nil || ad.CoverInfo != nil || len(ad.CoverImage) != 0 {
		t.Errorf("音频无封面/UP 期望 null/[]: upper=%+v cover=%+v images=%v", ad.Upper, ad.CoverInfo, ad.CoverImage)
	}
	adMap := svcToMap(t, svcDecodeJSON(t, svcMarshal(t, ad)))
	if adMap["tags"] != nil {
		t.Errorf("tags NULL 应输出 null: %v", adMap["tags"])
	}
	if _, ok := adMap["audio_part"].(map[string]any); !ok {
		t.Errorf("audio_part 应为对象: %v", adMap["audio_part"])
	}
}

func TestVideoServiceListAndTags(t *testing.T) {
	fx := newSvcFixture(t, true)
	ctx := context.Background()

	res, err := fx.svc.ListVideos(ctx, ListVideosParams{Query: "BV1iKAZzLEP7", Page: 1, PageSize: 30, Order: "desc"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.List) != 1 || res.List[0].ID != 116164537687686 {
		t.Fatalf("list = %+v", res.List)
	}
	item := res.List[0]
	if item.CoverInfo == nil || item.CoverInfo.ImageURL == nil || *item.CoverInfo.ImageURL == "" {
		t.Errorf("列表项 cover_info 缺失: %+v", item.CoverInfo)
	}
	if len(item.CoverImage) != 1 {
		t.Errorf("列表项 cover_image = %d, want 1", len(item.CoverImage))
	}
	itemMap := svcToMap(t, svcDecodeJSON(t, svcMarshal(t, item)))
	if svcNum(t, itemMap["invalid"]) != "0" || svcNum(t, itemMap["frozen"]) != "0" {
		t.Errorf("invalid/frozen 应为数字: %v / %v", itemMap["invalid"], itemMap["frozen"])
	}
	if _, exists := itemMap["parts"]; exists {
		t.Error("列表项不应包含 parts 键")
	}
	if itemMap["cover"] != *item.CoverInfo.ImageURL {
		t.Errorf("列表项 cover 未替换为本地 URL: %v", itemMap["cover"])
	}

	empty, err := fx.svc.ListVideos(ctx, ListVideosParams{Query: "no-such-title-zzz", Page: 1, PageSize: 30, Order: "desc"})
	if err != nil {
		t.Fatal(err)
	}
	if empty.List == nil || len(empty.List) != 0 {
		t.Errorf("空结果 list 应为非 nil 空切片: %#v", empty.List)
	}
	if empty.Stat.Count != 0 || empty.Stat.Valid != 0 {
		t.Errorf("空结果 stat = %+v", empty.Stat)
	}

	found, tags, err := fx.svc.VideoTags(ctx, 116164537687686)
	if err != nil || !found {
		t.Fatalf("VideoTags = (%v, %v)", found, err)
	}
	if arr := svcToSlice(t, svcDecodeJSON(t, tags)); len(arr) == 0 {
		t.Error("tags 应非空")
	}
	found, tags, err = fx.svc.VideoTags(ctx, 116191683151306)
	if err != nil || !found {
		t.Fatalf("VideoTags(NULL) = (%v, %v)", found, err)
	}
	if string(tags) != "[]" {
		t.Errorf("NULL tags 应输出 []，got %s", tags)
	}
	if found, _, err := fx.svc.VideoTags(ctx, 1); err != nil || found {
		t.Errorf("不存在视频 tags 应 found=false: (%v, %v)", found, err)
	}
}

func TestVideoServiceProgress(t *testing.T) {
	fx := newSvcFixture(t, true)
	ctx := context.Background()

	full, err := fx.svc.Progress(ctx, false, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if full.Chunk || len(full.Data) != 200 || full.Stat.Count != 200 {
		t.Errorf("全量 progress: chunk=%v len=%d stat=%+v", full.Chunk, len(full.Data), full.Stat)
	}
	// stat.downloaded/undownloaded 使用与列表 is_downloaded 同一完整缓存口径，且二者恒互补。
	wantDL := svcCount(t, fx.db.MainRead(), `SELECT COUNT(*) FROM videos WHERE deleted_at IS NULL AND page > 0 AND (COALESCE(video_downloaded_num, 0) + COALESCE(audio_downloaded_num, 0)) >= page`)
	if full.Stat.Downloaded != wantDL || full.Stat.Undownloaded != full.Stat.Count-wantDL ||
		full.Stat.Downloaded+full.Stat.Undownloaded != full.Stat.Count {
		t.Errorf("progress stat downloaded/undownloaded = %d/%d (want %d/%d, count=%d)",
			full.Stat.Downloaded, full.Stat.Undownloaded, wantDL, full.Stat.Count-wantDL, full.Stat.Count)
	}
	var itemDL, itemUndl int64
	for _, p := range full.Data {
		switch p.IsDownloaded {
		case 1:
			itemDL++
		case 0:
			itemUndl++
		default:
			t.Errorf("progress.is_downloaded 非法值: %d (id=%d)", p.IsDownloaded, p.ID)
		}
	}
	if itemDL != full.Stat.Downloaded || itemUndl != full.Stat.Undownloaded {
		t.Errorf("progress 逐行 is_downloaded 汇总 = %d/%d, want stat %d/%d", itemDL, itemUndl, full.Stat.Downloaded, full.Stat.Undownloaded)
	}

	var nullFav, covered, target *ProgressVideoJSON
	for i := range full.Data {
		p := &full.Data[i]
		switch p.ID {
		case 116668827175002:
			nullFav = p
		case 116164537687686:
			covered = p
		}
		if p.ID == full.Data[0].ID {
			target = p
		}
	}
	if nullFav == nil || nullFav.FavTime.State != 0 {
		t.Errorf("fav_time NULL 视频应输出 null 状态: %+v", nullFav)
	}
	if covered == nil || covered.CoverImageURL == nil || !strings.HasPrefix(*covered.CoverImageURL, "/storage/images/") {
		t.Errorf("progress cover_image_url 缺失: %+v", covered)
	}
	if target == nil || target.CreatedAt.Raw == "" || target.Pubtime.State != 1 {
		t.Errorf("progress 时间字段异常: %+v", target)
	}
	m := svcToMap(t, svcDecodeJSON(t, svcMarshal(t, full.Data[0])))
	if _, ok := m["created_at"].(string); !ok {
		t.Errorf("progress.created_at 应为原始字符串: %T", m["created_at"])
	}
	if _, ok := m["cover_info"]; ok {
		t.Error("progress 元素不应包含 cover_info")
	}

	chunk, err := fx.svc.Progress(ctx, true, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if !chunk.Chunk || len(chunk.Data) != 10 || chunk.Total != 200 || !chunk.HasMore || chunk.Limit != 10 {
		t.Errorf("分块 progress: %+v", chunk)
	}
	if chunk.Data[0].ID != full.Data[0].ID {
		t.Errorf("分块首条与全量首条不一致: %d vs %d", chunk.Data[0].ID, full.Data[0].ID)
	}
	last, err := fx.svc.Progress(ctx, true, 199, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(last.Data) != 1 || last.HasMore {
		t.Errorf("末页 progress: len=%d has_more=%v", len(last.Data), last.HasMore)
	}
	out, err := fx.svc.Progress(ctx, true, 500, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Data) != 0 || out.Data == nil || out.HasMore {
		t.Errorf("越界 progress: data=%#v has_more=%v", out.Data, out.HasMore)
	}
}

func svcCount(t *testing.T, db interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}, query string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := db.QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count 查询失败 (%s): %v", query, err)
	}
	return n
}

func TestVideoServiceDeleteNonPermanentAndRequeue(t *testing.T) {
	fx := newSvcFixture(t, true)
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
		svcWriteFile(t, fx.storageDir, b, []byte("v"))
		svcWriteFile(t, fx.storageDir, b+".hash", []byte("h"))
	}
	mobileFiles := []string{
		"videos/116164537687686.part36421501489_mobile.mp4",
		"videos/116164537687686.part36421501881_mobile.mp4",
	}
	for _, m := range mobileFiles {
		svcWriteFile(t, fx.storageDir, m, []byte("m"))
	}
	svcWriteFile(t, fx.storageDir, "images/keep.webp", []byte("k"))

	deleted, err := fx.svc.DeleteVideos(ctx, []int64{videoID}, false, true)
	if err != nil {
		t.Fatalf("DeleteVideos 失败: %v", err)
	}
	if len(deleted) != 1 || deleted[0] != videoID {
		t.Errorf("deleted = %v, want [%d]", deleted, videoID)
	}

	for _, b := range partBases {
		if svcFileExists(fx.storageDir, b) || svcFileExists(fx.storageDir, b+".hash") {
			t.Errorf("非永久删除后视频/哈希文件仍存在: %s", b)
		}
	}
	for _, m := range mobileFiles {
		if !svcFileExists(fx.storageDir, m) {
			t.Errorf("非永久删除不应删除移动端文件: %s", m)
		}
	}
	if !svcFileExists(fx.storageDir, "images/keep.webp") {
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
		t.Errorf("非永久删除后 video 状态异常: num=%d dl=%+v deleted=%+v", dlNum, dlAt, deletedAt)
	}

	parts, err := fx.db.MainRead().QueryContext(ctx,
		`SELECT video_download_path, video_downloaded_at, mobile_download_path FROM video_parts WHERE video_id = ? ORDER BY id`, videoID)
	if err != nil {
		t.Fatal(err)
	}
	defer parts.Close()
	for parts.Next() {
		var path, mobile storage.RawTime
		var dl storage.RawTime
		if err := parts.Scan(&path, &dl, &mobile); err != nil {
			t.Fatal(err)
		}
		if !path.Null || !dl.Null {
			t.Errorf("part 下载状态未清空: path=%+v dl=%+v", path, dl)
		}
		if mobile.Null || mobile.Raw == "" {
			t.Errorf("mobile_download_path 不应清空: %+v", mobile)
		}
	}

	if n := svcCount(t, fx.db.MainRead(), `SELECT COUNT(*) FROM download_queue WHERE video_id = ? AND type='video' AND status='pending' AND priority=0 AND retry_count=0`, videoID); n != 2 {
		t.Errorf("requeue 视频入队行数 = %d, want 2", n)
	}
	for _, key := range []string{"video:21916", "video:21917"} {
		if n := svcCount(t, fx.db.MainRead(), `SELECT COUNT(*) FROM download_queue WHERE unique_key = ? AND video_id = ?`, key, videoID); n != 1 {
			t.Errorf("缺少 download_queue 行 %s", key)
		}
	}

	// 再次 requeue：已有 pending/running 行时跳过（仍为 2 行）。
	if _, err := fx.svc.DeleteVideos(ctx, []int64{videoID}, false, true); err != nil {
		t.Fatal(err)
	}
	if n := svcCount(t, fx.db.MainRead(), `SELECT COUNT(*) FROM download_queue WHERE video_id = ?`, videoID); n != 2 {
		t.Errorf("重复 requeue 后行数 = %d, want 2", n)
	}

	// 音频稿件：删音频文件 + 重置 audio_parts + 入队 audio:{video_id}。
	const audioID = int64(990000000000002)
	if _, err := fx.db.MainWrite().ExecContext(ctx, `INSERT INTO videos
		(id, link, title, intro, cover, bvid, pubtime, attr, invalid, frozen, cache_image, page,
		 video_downloaded_num, duration, type, audio_downloaded_num, view)
		VALUES (?, 'l', '音频删除', '', 'c', 'BVaudio2', '2026-01-01 00:00:00', 0, 0, 0, '', 1, 0, 60, 12, 1, 0)`, audioID); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.db.MainWrite().ExecContext(ctx, `INSERT INTO audio_parts
		(video_id, sid, duration, audio_downloaded_at, audio_download_path, created_at, updated_at)
		VALUES (?, 91002, 60, '2026-01-02 09:00:00', 'videos/au91002.mp3', '2026-01-01 00:00:00', '2026-01-01 00:00:00')`, audioID); err != nil {
		t.Fatal(err)
	}
	svcWriteFile(t, fx.storageDir, "videos/au91002.mp3", []byte("a"))
	if _, err := fx.svc.DeleteVideos(ctx, []int64{audioID}, false, true); err != nil {
		t.Fatal(err)
	}
	if svcFileExists(fx.storageDir, "videos/au91002.mp3") {
		t.Error("音频文件未被删除")
	}
	if n := svcCount(t, fx.db.MainRead(), `SELECT COUNT(*) FROM audio_parts WHERE video_id = ? AND audio_download_path IS NULL AND audio_downloaded_at IS NULL`, audioID); n != 1 {
		t.Errorf("audio_parts 未重置: %d", n)
	}
	if n := svcCount(t, fx.db.MainRead(), `SELECT COUNT(*) FROM download_queue WHERE unique_key = ? AND type='audio' AND video_part_id IS NULL AND status='pending'`, "audio:990000000000002"); n != 1 {
		t.Errorf("audio 入队行缺失: %d", n)
	}
}

func TestVideoServiceDeletePermanentPurgesEverything(t *testing.T) {
	fx := newSvcFixture(t, true)
	ctx := context.Background()
	ids := []int64{116164537687686, 116187555962381}
	cids := []int64{36421501489, 36421501881, 36542482438, 36560701871}

	// 准备磁盘文件：分 P/哈希/移动端/音频/弹幕/无关保留文件。
	for _, rel := range []string{
		"videos/116164537687686.mp4",
		"videos/116164537687686.part1.mp4",
		"videos/116164537687686.part36421501489.mp4",
		"videos/116187555962381.part1.mp4",
		"videos/116187555962381.part36542482438.mp4",
	} {
		svcWriteFile(t, fx.storageDir, rel, []byte("v"))
		svcWriteFile(t, fx.storageDir, rel+".hash", []byte("h"))
	}
	svcWriteFile(t, fx.storageDir, "videos/au99901.mp3", []byte("a"))
	mobileFile := "videos/116164537687686.part36421501489_mobile.mp4"
	svcWriteFile(t, fx.storageDir, mobileFile, []byte("m"))
	svcWriteFile(t, fx.storageDir, "images/keep.webp", []byte("k"))
	if err := os.MkdirAll(fx.danmakuDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, cid := range cids {
		if err := os.WriteFile(filepath.Join(fx.danmakuDir, strconv.FormatInt(cid, 10)+".json.gz"), []byte("gz"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// 额外关联数据：遗留弹幕、音频。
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
	if n := svcCount(t, commentDB, `SELECT COUNT(*) FROM comments WHERE video_id = ?`, ids[0]); n != 120 {
		t.Fatalf("删除前 comments.sqlite 有 %d 条, want 120", n)
	}

	deleted, err := fx.svc.DeleteVideos(ctx, ids, true, false)
	if err != nil {
		t.Fatalf("永久删除失败: %v", err)
	}
	if len(deleted) != 2 {
		t.Fatalf("deleted = %v, want 两视频", deleted)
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
		{"subscription_videos", `SELECT COUNT(*) FROM subscription_videos WHERE video_id IN (?, ?)`, []any{ids[0], ids[1]}, 0},
		{"coverables", `SELECT COUNT(*) FROM coverables WHERE coverable_type = ? AND coverable_id IN (?, ?)`, []any{storage.CoverableTypeVideo, ids[0], ids[1]}, 0},
		{"covers 本体保留", `SELECT COUNT(*) FROM covers WHERE id IN (29031, 29257)`, nil, 2},
		{"其它视频评论保留", `SELECT COUNT(*) FROM comments WHERE video_id = 116228408475668`, nil, 18},
	} {
		db := fx.db.MainRead()
		if strings.Contains(q.name, "评论") {
			db = commentDB
		}
		if got := svcCount(t, db, q.sql, q.args...); got != q.want {
			t.Errorf("%s = %d, want %d", q.name, got, q.want)
		}
	}
	if n := svcCount(t, commentDB, `SELECT COUNT(*) FROM comments WHERE video_id IN (?, ?)`, ids[0], ids[1]); n != 0 {
		t.Errorf("拆分库 comments 未清空: %d", n)
	}

	for _, cid := range cids {
		if svcFileExists(fx.danmakuDir, strconvCid(cid)+".json.gz") {
			t.Errorf("弹幕文件未删除: %d", cid)
		}
	}
	for _, rel := range []string{
		"videos/116164537687686.mp4", "videos/116164537687686.mp4.hash",
		"videos/116164537687686.part1.mp4", "videos/116164537687686.part36421501489.mp4",
		"videos/116187555962381.part1.mp4", "videos/116187555962381.part36542482438.mp4",
		"videos/au99901.mp3",
	} {
		if svcFileExists(fx.storageDir, rel) {
			t.Errorf("永久删除后文件仍存在: %s", rel)
		}
	}
	if !svcFileExists(fx.storageDir, mobileFile) {
		t.Error("_mobile.mp4 遗留文件不应被删除")
	}
	if !svcFileExists(fx.storageDir, "images/keep.webp") {
		t.Error("无关文件被误删")
	}

	if _, err := fx.svc.GetVideoDetail(ctx, ids[0]); err != ErrVideoNotFound {
		t.Errorf("永久删除后 GetVideoDetail err = %v, want ErrVideoNotFound", err)
	}
	if found, _, err := fx.svc.VideoTags(ctx, ids[0]); err != nil || found {
		t.Errorf("永久删除后 VideoTags = (%v, %v), want false", found, err)
	}

	// 已软删除视频不会被处理：返回空 deleted_ids。
	if _, err := fx.db.MainWrite().ExecContext(ctx,
		`UPDATE videos SET deleted_at = '2026-12-26 00:00:00' WHERE id = 116228408475668`); err != nil {
		t.Fatal(err)
	}
	if del, err := fx.svc.DeleteVideos(ctx, []int64{116228408475668}, true, false); err != nil || len(del) != 0 {
		t.Errorf("软删除视频不应被删除: del=%v err=%v", del, err)
	}
}

func strconvCid(cid int64) string {
	return strconv.FormatInt(cid, 10)
}
