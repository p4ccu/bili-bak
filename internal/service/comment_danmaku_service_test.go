package service

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/storage"
)

// serviceSampleEnv 是服务层测试所需的样本数据库副本（严禁修改 testdata 原样本）。
type serviceSampleEnv struct {
	dir          string
	mainPath     string
	commentsPath string
	markerPath   string
	danmakuPath  string
}

func serviceTestdataPath(elem ...string) string {
	parts := append([]string{"..", "..", "testdata"}, elem...)
	return filepath.Join(parts...)
}

func copyFileTo(t *testing.T, src, dst string) {
	t.Helper()
	in, err := os.Open(src)
	if err != nil {
		t.Fatalf("打开样本文件失败 %s: %v", src, err)
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatalf("创建目标文件失败 %s: %v", dst, err)
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		t.Fatalf("复制样本文件失败: %v", err)
	}
	if err := out.Close(); err != nil {
		t.Fatalf("关闭目标文件失败: %v", err)
	}
}

func prepareServiceSample(t *testing.T, withMarker bool) serviceSampleEnv {
	t.Helper()
	dir := t.TempDir()
	env := serviceSampleEnv{
		dir:          dir,
		mainPath:     filepath.Join(dir, "database.sqlite"),
		commentsPath: filepath.Join(dir, "comments.sqlite"),
		markerPath:   filepath.Join(dir, "comments-db-split.json"),
		danmakuPath:  filepath.Join(dir, "danmaku"),
	}
	copyFileTo(t, serviceTestdataPath("database_sample.sqlite"), env.mainPath)
	copyFileTo(t, serviceTestdataPath("comments_sample.sqlite"), env.commentsPath)
	copyFileTo(t, serviceTestdataPath("comments-db-split.json"), env.markerPath)
	if !withMarker {
		if err := os.Remove(env.markerPath); err != nil {
			t.Fatalf("移除临时标记失败: %v", err)
		}
	}
	if err := os.MkdirAll(env.danmakuPath, 0o755); err != nil {
		t.Fatalf("创建临时弹幕目录失败: %v", err)
	}
	return env
}

func openService(t *testing.T, env serviceSampleEnv, now time.Time) (*CommentDanmakuService, *storage.DBManager) {
	t.Helper()
	db, err := storage.NewDBManager(storage.DBConfig{
		MainPath:     env.mainPath,
		CommentsPath: env.commentsPath,
		MarkerPath:   env.markerPath,
	})
	if err != nil {
		t.Fatalf("NewDBManager: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	svc := NewCommentDanmakuService(CommentDanmakuOptions{
		DB:          db,
		DanmakuPath: env.danmakuPath,
		Now:         func() time.Time { return now },
	})
	return svc, db
}

func writeGzipFile(t *testing.T, path string, content []byte) {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf) // 默认压缩级别 6（与写入端一致）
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

func TestToEmoteDualPaths(t *testing.T) {
	cases := []struct {
		filename string
		wantWebp string
		wantRaw  string
	}{
		{"doge.webp", "/storage/emotes/doge.webp", "/storage/emotes/doge.webp"},
		{"abc.gif", "/storage/emotes/abc.gif", "/storage/emotes/abc.gif"},
		{"abc.png", "/storage/emotes/abc.png", "/storage/emotes/abc.png"},
		{"", "", ""},
	}
	for _, tc := range cases {
		got := toEmoteDualPaths(tc.filename)
		if got.Webp != tc.wantWebp || got.Raw != tc.wantRaw {
			t.Errorf("toEmoteDualPaths(%q) = %+v, want webp=%q raw=%q", tc.filename, got, tc.wantWebp, tc.wantRaw)
		}
	}
}

func TestEmoteResolverPrimeAndExpandWithSampleData(t *testing.T) {
	ctx := context.Background()
	env := prepareServiceSample(t, true)
	svc, _ := openService(t, env, time.Now())

	resolver := newEmoteResolver(svc.repo)
	keys := []string{"[doge]", "[tv_点赞]", "[不存在]", "[doge]"}
	if err := resolver.prime(ctx, keys); err != nil {
		t.Fatalf("prime: %v", err)
	}
	expanded := resolver.expandPrimed(keys)
	if len(expanded) != 2 {
		t.Fatalf("可解析表情数 = %d, want 2: %+v", len(expanded), expanded)
	}
	if p := expanded["[doge]"]; p.Webp != "/storage/emotes/4e1b92b575a6457c000d44ed9c6dfdad.png" || p.Raw != p.Webp {
		t.Errorf("[doge] 双路径 = %+v（非 .webp 保持原文件）", p)
	}
	if p := expanded["[tv_点赞]"]; p.Webp != "/storage/emotes/ff6a281836f9e3f466792ff34d196402.gif" || p.Raw != p.Webp {
		t.Errorf("[tv_点赞] 双路径 = %+v（gif 保持原文件）", p)
	}
	if _, ok := expanded["[不存在]"]; ok {
		t.Error("不可解析 key 不应出现在结果中")
	}

	// 未拆分时 emotes 走主库空表 → 全部不可解析。
	envNoMarker := prepareServiceSample(t, false)
	svc2, _ := openService(t, envNoMarker, time.Now())
	resolver2 := newEmoteResolver(svc2.repo)
	if err := resolver2.prime(ctx, []string{"[doge]"}); err != nil {
		t.Fatalf("未拆分 prime: %v", err)
	}
	if got := resolver2.expandPrimed([]string{"[doge]"}); len(got) != 0 {
		t.Errorf("未拆分时应查不到表情: %+v", got)
	}
}

func TestMergeDanmakuItemsDedupeAndDefaults(t *testing.T) {
	fileItems := []any{
		map[string]any{"id": float64(1), "progress": float64(1000), "mode": float64(1), "color": float64(16777215), "content": "file-a"},
		map[string]any{"progress": float64(2000), "mode": float64(5), "content": "no-id"},
		map[string]any{"id": float64(2), "progress": float64(3000), "content": "file-b"}, // mode/color 缺省
		// 同指纹（content|progress|mode）→ 后出现覆盖先出现（颜色不在指纹内）。
		map[string]any{"content": "no-id", "progress": float64(2000), "mode": float64(5), "color": float64(255)},
		"not-a-map",
	}
	legacy := []storage.LegacyDanmakuRow{
		{ID: 1, Progress: 1500, Mode: 4, Content: "legacy-overrides"}, // color NULL → 默认色
		{ID: 3, Progress: 4000, Mode: 1, Color: nullInt(255), Content: "legacy-new"},
	}
	merged := MergeDanmakuItems(fileItems, legacy)
	if len(merged) != 4 {
		t.Fatalf("合并后条数 = %d, want 4: %+v", len(merged), merged)
	}
	// 顺序：i:1（文件位置，遗留值覆盖）、s:指纹、i:2、i:3。
	if merged[0].idKey != "i:1" || merged[0].content != "legacy-overrides" || merged[0].progress != 1500 || merged[0].mode != 4 || merged[0].color != defaultDanmakuColor {
		t.Errorf("首条 = %+v（同 id 遗留行应覆盖文件值并保留首次位置）", merged[0])
	}
	if !strings.HasPrefix(merged[1].idKey, "s:") || merged[1].content != "no-id" || merged[1].color != 255 {
		t.Errorf("第二条应为内容指纹去重项且后出现覆盖: %+v", merged[1])
	}
	if merged[2].idKey != "i:2" || merged[2].mode != 1 || merged[2].color != defaultDanmakuColor {
		t.Errorf("缺省 mode/color 归一化错误: %+v（mode 默认 1，color 默认 16777215）", merged[2])
	}
	if merged[3].idKey != "i:3" || merged[3].color != 255 {
		t.Errorf("遗留新条目 = %+v", merged[3])
	}
	// 仅文件时同指纹去重 → 3 条（1、指纹、2）。
	if got := len(MergeDanmakuItems(fileItems, nil)); got != 3 {
		t.Errorf("仅文件去重后条数 = %d, want 3", got)
	}
}

func TestConvertDanmakuSixKeysAndTypes(t *testing.T) {
	items := MergeDanmakuItems([]any{
		map[string]any{"id": float64(1), "progress": float64(45811), "mode": float64(1), "color": float64(16777215), "content": "第一条弹幕"},
		map[string]any{"id": float64(2), "progress": float64(0), "mode": float64(5), "color": float64(255), "content": "顶部"},
		map[string]any{"id": float64(3), "progress": float64(1234), "mode": float64(4), "color": float64(16777215), "content": "底部"},
		map[string]any{"id": float64(4), "progress": float64(500), "mode": float64(6), "color": float64(16777215), "content": "高级降级"},
		map[string]any{"id": float64(5), "progress": float64(500), "mode": float64(1), "color": float64(0x1234567), "content": `["1","2","3","4","高级文本","6"]`},
		map[string]any{"id": float64(6), "progress": float64(500), "mode": float64(1), "color": float64(16777215), "content": `[not-json`},
		map[string]any{"id": float64(7), "progress": float64(500), "mode": float64(1), "color": float64(16777215), "content": `["a","b","c","d"]`},
	}, nil)
	got := ConvertDanmaku(items)
	if len(got) != 7 {
		t.Fatalf("转换条数 = %d, want 7", len(got))
	}

	raw, err := json.Marshal(got[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"text":"第一条弹幕","time":45.811,"mode":0,"color":"#FFFFFF","border":false,"style":{}}` {
		t.Errorf("转换后 JSON = %s", raw)
	}
	if got[1].Mode != 1 || got[1].Color != "#0000FF" || got[1].Time != 0 {
		t.Errorf("mode=5 顶部映射 = %+v", got[1])
	}
	if got[2].Mode != 2 || got[2].Time != 1.234 {
		t.Errorf("mode=4 底部映射 = %+v", got[2])
	}
	if got[3].Mode != 0 {
		t.Errorf("mode=6 应降级滚动 0, got %d", got[3].Mode)
	}
	if got[4].Color != "#1234567" {
		t.Errorf("超 6 位十六进制颜色应保留全量: %q", got[4].Color)
	}
	if got[4].Text != "高级文本" {
		t.Errorf("高级弹幕应取索引 4 文本: %q", got[4].Text)
	}
	if got[5].Text != `[not-json` {
		t.Errorf("非法 JSON 内容应原样返回: %q", got[5].Text)
	}
	if got[6].Text != `["a","b","c","d"]` {
		t.Errorf("无索引 4 的 JSON 数组应原样返回: %q", got[6].Text)
	}
	// style 必须是 {} 而不是 [] 或 null。
	rawArr, _ := json.Marshal(got)
	if !strings.Contains(string(rawArr), `"style":{}`) {
		t.Errorf("style 必须为 {}: %s", rawArr[:120])
	}
	if strings.Contains(string(rawArr), `"style":[]`) || strings.Contains(string(rawArr), `"style":null`) {
		t.Errorf("style 不得为 [] 或 null: %s", rawArr[:120])
	}
}

func TestDanmakuETagComposition(t *testing.T) {
	updated := storage.FlexTime{Time: time.Date(2026, 12, 22, 5, 7, 59, 0, storage.DefaultLocation()), Valid: true}
	meta := storage.DanmakuFileMeta{Exists: true, Count: 131, UpdatedAt: updated}

	sum := md5.Sum([]byte(fmt.Sprintf("36421501489|131|%d|0", updated.Time.Unix())))
	want := hex.EncodeToString(sum[:])
	if got := DanmakuETag("36421501489", meta, 0); got != want {
		t.Errorf("ETag = %s, want %s", got, want)
	}

	// 无索引且无遗留行 → md5("{cid}|0|0|0")。
	emptySum := md5.Sum([]byte("abc|0|0|0"))
	emptyWant := hex.EncodeToString(emptySum[:])
	if got := DanmakuETag("abc", storage.DanmakuFileMeta{}, 0); got != emptyWant {
		t.Errorf("空元数据 ETag = %s, want %s", got, emptyWant)
	}
	// legacyCount 变化 → ETag 变化。
	if DanmakuETag("36421501489", meta, 1) == want {
		t.Error("legacyCount 变化时 ETag 应变化")
	}
}

func TestParseDanmakuJSONEdgeCases(t *testing.T) {
	if items, ok := parseDanmakuJSON([]byte(`[{"id":1},{"id":2}]`)); !ok || len(items) != 2 {
		t.Errorf("数组解析 = %d ok=%v", len(items), ok)
	}
	if items, ok := parseDanmakuJSON([]byte(`{"a":{"id":1},"b":{"id":2}}`)); !ok || len(items) != 2 {
		t.Errorf("对象应取值并保持顺序 = %d ok=%v", len(items), ok)
	}
	if items, ok := parseDanmakuJSON([]byte(`[]`)); !ok || len(items) != 0 {
		t.Errorf("空数组 = %d ok=%v", len(items), ok)
	}
	if _, ok := parseDanmakuJSON([]byte(`123`)); ok {
		t.Error("标量 JSON 应视为损坏")
	}
	if _, ok := parseDanmakuJSON([]byte(`[1,2`)); ok {
		t.Error("截断 JSON 应视为损坏")
	}
	if _, ok := parseDanmakuJSON([]byte(`[1] trailing`)); ok {
		t.Error("尾随内容应视为损坏")
	}
}

func nullInt(v int64) sql.NullInt64 {
	return sql.NullInt64{Int64: v, Valid: true}
}

func TestGetConvertedDanmakuFilePriorityLegacyFallbackAndETag(t *testing.T) {
	ctx := context.Background()
	env := prepareServiceSample(t, true)
	svc, db := openService(t, env, time.Now())
	const cid = "36421501489"

	fileContent := `[{"id":10,"progress":1000,"mode":1,"color":16777215,"content":"文件A"},` +
		`{"id":20,"progress":2500,"mode":5,"color":255,"content":"文件B"}]`
	writeGzipFile(t, filepath.Join(env.danmakuPath, cid+".json.gz"), []byte(fileContent))

	// 遗留行：id=20 与文件同 id（应覆盖文件值）；id=30 为新增；color NULL 走默认色。
	if _, err := db.MainWrite().ExecContext(ctx,
		`INSERT INTO danmaku (id, video_id, cid, progress, mode, color, content, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		20, 116164537687686, 36421501489, 3000, 4, 16711680, "遗留覆盖B", "2026-12-26 00:00:00"); err != nil {
		t.Fatalf("插入遗留弹幕失败: %v", err)
	}
	if _, err := db.MainWrite().ExecContext(ctx,
		`INSERT INTO danmaku (id, video_id, cid, progress, mode, color, content, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		30, 116164537687686, 36421501489, 4000, 1, nil, "遗留C", "2026-12-26 00:00:00"); err != nil {
		t.Fatalf("插入遗留弹幕失败: %v", err)
	}

	data, etag, err := svc.GetConvertedDanmaku(ctx, cid)
	if err != nil {
		t.Fatalf("GetConvertedDanmaku: %v", err)
	}
	if len(data) != 3 {
		t.Fatalf("合并后条数 = %d, want 3: %+v", len(data), data)
	}
	wantTexts := []string{"文件A", "遗留覆盖B", "遗留C"}
	for i, want := range wantTexts {
		if data[i].Text != want {
			t.Errorf("data[%d].text = %q, want %q", i, data[i].Text, want)
		}
	}
	if data[0].Time != 1 || data[0].Mode != 0 || data[0].Color != "#FFFFFF" {
		t.Errorf("文件条目转换 = %+v", data[0])
	}
	// 同 id 遗留行覆盖文件值，位置沿用文件顺序。
	if data[1].Time != 3 || data[1].Mode != 2 || data[1].Color != "#FF0000" {
		t.Errorf("同 id 遗留覆盖项 = %+v", data[1])
	}
	if data[2].Time != 4 || data[2].Color != "#FFFFFF" {
		t.Errorf("遗留新条目 = %+v（color NULL 应回落 #FFFFFF）", data[2])
	}

	// ETag 由（cid, danmaku_files.count, updated_at.timestamp, legacyCount）组成。
	meta, err := svc.repo.GetDanmakuFileMeta(ctx, cid)
	if err != nil {
		t.Fatal(err)
	}
	legacyCount, err := svc.repo.CountLegacyDanmaku(ctx, cid)
	if err != nil {
		t.Fatal(err)
	}
	if legacyCount != 2 {
		t.Fatalf("legacyCount = %d, want 2", legacyCount)
	}
	if want := DanmakuETag(cid, meta, legacyCount); etag != want || len(etag) != 32 {
		t.Errorf("etag = %q, want %q", etag, want)
	}

	// 文件损坏（非 gzip 非 JSON）→ 仅剩遗留行，不报错。
	if err := os.WriteFile(filepath.Join(env.danmakuPath, cid+".json.gz"), []byte("not-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	corrupted, _, err := svc.GetConvertedDanmaku(ctx, cid)
	if err != nil {
		t.Fatalf("损坏文件不应返回错误: %v", err)
	}
	if len(corrupted) != 2 || corrupted[0].Text != "遗留覆盖B" || corrupted[1].Text != "遗留C" {
		t.Errorf("损坏文件兜底结果 = %+v", corrupted)
	}

	// 明文 JSON 文件（非 gzip）也应兼容读取。
	plain := `[{"id":77,"progress":500,"mode":1,"color":16777215,"content":"明文"}]`
	if err := os.WriteFile(filepath.Join(env.danmakuPath, cid+".json.gz"), []byte(plain), 0o644); err != nil {
		t.Fatal(err)
	}
	plainData, _, err := svc.GetConvertedDanmaku(ctx, cid)
	if err != nil || len(plainData) != 3 || plainData[0].Text != "明文" {
		t.Errorf("明文 JSON 兼容读取 = %+v err=%v", plainData, err)
	}

	// 目录穿越形态 cid：文件按缺失处理，DB 查询仍原样执行（无匹配 → 空数据）。
	traversal, _, err := svc.GetConvertedDanmaku(ctx, "../database")
	if err != nil {
		t.Fatalf("非法 cid 不应报错: %v", err)
	}
	if len(traversal) != 0 {
		t.Errorf("非法 cid 应返回空数据: %+v", traversal)
	}
}

func findMainComment(t *testing.T, items []MainComment, rpid int64) MainComment {
	t.Helper()
	for _, item := range items {
		if item.RPID == rpid {
			return item
		}
	}
	t.Fatalf("未找到主评论 rpid=%d", rpid)
	return MainComment{}
}

func TestListVideoCommentsSampleSerialization(t *testing.T) {
	ctx := context.Background()
	env := prepareServiceSample(t, true)
	svc, _ := openService(t, env, time.Now())
	asset := AssetContext{Root: "http://localhost"}

	page, err := svc.ListVideoComments(ctx, "116164537687686", 1, 20, asset)
	if err != nil {
		t.Fatalf("ListVideoComments: %v", err)
	}
	if page.Total != 69 || len(page.Items) != 20 {
		t.Fatalf("分页 total=%d len=%d, want 69/20", page.Total, len(page.Items))
	}

	// 置顶主评论：is_top bool、uname/avatar 回填、comment_user.avatar 保持相对路径。
	top := page.Items[0]
	if top.RPID != 291963128961 || !top.IsTop || top.Like != 729 {
		t.Errorf("置顶评论 = rpid:%d is_top:%v like:%d", top.RPID, top.IsTop, top.Like)
	}
	if top.Uname != "番库计划" || top.Avatar != "http://localhost/storage/avatars/dc5b59d1cdaa09b77afc3e14fc42170c.webp" {
		t.Errorf("置顶评论回填 = uname:%q avatar:%q", top.Uname, top.Avatar)
	}
	if top.CommentUser == nil || top.CommentUser.Uname != "番库计划" || top.CommentUser.Avatar != "/storage/avatars/dc5b59d1cdaa09b77afc3e14fc42170c.webp" {
		t.Errorf("comment_user = %+v（avatar 应保持数据库原样）", top.CommentUser)
	}
	if !strings.HasPrefix(top.Avatar, "http://localhost/storage/") {
		t.Errorf("顶层 avatar 应转绝对地址: %q", top.Avatar)
	}
	ctimeJSON, err := json.Marshal(top.Ctime)
	if err != nil {
		t.Fatal(err)
	}
	if string(ctimeJSON) != `"2026-03-03T09:38:06.000000Z"` {
		t.Errorf("ctime UTC ISO = %s, want 2026-03-03T09:38:06.000000Z（Asia/Shanghai 17:38:06）", ctimeJSON)
	}
	if top.RepliesCount != 1 || len(top.Replies) != 1 {
		t.Errorf("置顶评论 replies_count=%d replies=%d, want 1/1", top.RepliesCount, len(top.Replies))
	}
	if top.Replies[0].Uname != "番库计划" {
		t.Errorf("子评论 uname 回填 = %q", top.Replies[0].Uname)
	}
	if empty, _ := json.Marshal(top.Pictures); string(empty) != "[]" {
		t.Errorf("空 pictures 应输出 []: %s", empty)
	}
	if empty, _ := json.Marshal(top.Emotes); string(empty) != "[]" {
		t.Errorf("空 emotes 应输出 []（不是 {}）: %s", empty)
	}

	// 楼中楼预览：最多 5 条、按 like DESC、replies_count 统计全部。
	heavy := findMainComment(t, page.Items, 292298474913)
	if heavy.RepliesCount != 16 {
		t.Errorf("热评 replies_count = %d, want 16", heavy.RepliesCount)
	}
	if len(heavy.Replies) != 5 {
		t.Fatalf("热评预览条数 = %d, want 5", len(heavy.Replies))
	}
	wantLikes := []int64{140, 61, 47, 46, 21}
	for i, want := range wantLikes {
		if heavy.Replies[i].Like != want {
			t.Errorf("预览[%d].like = %d, want %d", i, heavy.Replies[i].Like, want)
		}
		if heavy.Replies[i].Root != 292298474913 {
			t.Errorf("预览[%d].root = %d", i, heavy.Replies[i].Root)
		}
	}

	// 表情 key 列表展开（[doge] → .png 非 webp 保持原文件双路径 + asset()）。
	dogeComment := findMainComment(t, page.Items, 292025036817)
	emotes, ok := dogeComment.Emotes.(map[string]any)
	if !ok || len(emotes) != 1 {
		t.Fatalf("列表表情展开 = %T %+v", dogeComment.Emotes, dogeComment.Emotes)
	}
	doge, ok := emotes["[doge]"].(map[string]any)
	if !ok {
		t.Fatalf("[doge] 双路径 = %T", emotes["[doge]"])
	}
	wantDoge := "http://localhost/storage/emotes/4e1b92b575a6457c000d44ed9c6dfdad.png"
	if doge["webp"] != wantDoge || doge["raw"] != wantDoge {
		t.Errorf("[doge] 路径 = %+v, want webp=raw=%s", doge, wantDoge)
	}

	// 旧版映射 + 行内非空 uname 不覆盖 + 图片双路径转换。
	legacyComment := findMainComment(t, page.Items, 292019747089)
	if legacyComment.Uname != "无尽者-塔拉辛_" {
		t.Errorf("行内非空 uname 不应被覆盖: %q", legacyComment.Uname)
	}
	if legacyComment.CommentUser == nil || legacyComment.CommentUser.Uname != "妙妙博物馆馆长塔拉辛" {
		t.Errorf("comment_user 应为独立用户信息: %+v", legacyComment.CommentUser)
	}
	legacyEmotes, ok := legacyComment.Emotes.(map[string]any)
	if !ok {
		t.Fatalf("旧版映射应为对象: %T", legacyComment.Emotes)
	}
	smile, ok := legacyEmotes["[笑哭]"].(map[string]any)
	if !ok || smile["webp"] != "http://localhost/storage/emotes/2196ed2de7f2df772bdd4119c1a68f8c.webp" ||
		smile["raw"] != "http://localhost/storage/emotes/2196ed2de7f2df772bdd4119c1a68f8c.png" {
		t.Errorf("旧版映射表情路径 = %+v", legacyEmotes["[笑哭]"])
	}

	picComment := findMainComment(t, page.Items, 292032458193)
	if len(picComment.Pictures) != 1 {
		t.Fatalf("pictures 条数 = %d, want 1", len(picComment.Pictures))
	}
	pic, ok := picComment.Pictures[0].(map[string]any)
	if !ok {
		t.Fatalf("pictures[0] 类型 = %T", picComment.Pictures[0])
	}
	if pic["webp"] != "http://localhost/storage/comments/42916c01df23a5a7a0d13bea51b28604.webp" ||
		pic["raw"] != "http://localhost/storage/comments/42916c01df23a5a7a0d13bea51b28604.jpg" {
		t.Errorf("pictures 双路径 = %+v", pic)
	}
	zhihuComment := findMainComment(t, page.Items, 292032458193)
	if em, ok := zhihuComment.Emotes.(map[string]any); !ok || len(em) != 1 {
		t.Errorf("[藏狐] 应展开为对象: %+v", zhihuComment.Emotes)
	}

	// 子路径部署：/storage/ 转 {base}/storage/... 根相对地址。
	subPage, err := svc.ListVideoComments(ctx, "116164537687686", 1, 20, AssetContext{Root: "http://localhost", BasePath: "/mybili"})
	if err != nil {
		t.Fatalf("子路径 ListVideoComments: %v", err)
	}
	subTop := subPage.Items[0]
	if subTop.Avatar != "/mybili/storage/avatars/dc5b59d1cdaa09b77afc3e14fc42170c.webp" {
		t.Errorf("子路径 avatar = %q", subTop.Avatar)
	}
	if subTop.CommentUser == nil || subTop.CommentUser.Avatar != "/storage/avatars/dc5b59d1cdaa09b77afc3e14fc42170c.webp" {
		t.Errorf("子路径 comment_user.avatar 仍应保持数据库原样: %+v", subTop.CommentUser)
	}

	// 全部表情解析不到 → 输出 []（JSON array）。
	unresolvedPage, err := svc.ListVideoComments(ctx, "117795870344449", 1, 200, asset)
	if err != nil {
		t.Fatalf("ListVideoComments(117795870344449): %v", err)
	}
	unresolved := findMainComment(t, unresolvedPage.Items, 327214647632)
	raw, _ := json.Marshal(unresolved.Emotes)
	if string(raw) != "[]" {
		t.Errorf("全部表情不可解析时应输出 []: %s", raw)
	}
}

// 回归：表情解析缓存挂在服务实例上跨请求复用（带 TTL）：缓存期内不再回查 emotes 表，
// TTL 过期后重新查库并反映数据库变化。
func TestEmoteResolverProcessCacheAndTTL(t *testing.T) {
	env := prepareServiceSample(t, true)
	svc, db := openService(t, env, time.Now())
	ctx := context.Background()

	resolver := svc.emoteResolverFor()
	if resolver != svc.emotes {
		t.Fatal("emoteResolverFor 应返回服务实例上的进程级缓存")
	}
	const text = "[doge]"
	if err := resolver.prime(ctx, []string{text}); err != nil {
		t.Fatalf("prime: %v", err)
	}
	got := resolver.expandPrimed([]string{text})
	if got[text].Raw != "/storage/emotes/4e1b92b575a6457c000d44ed9c6dfdad.png" {
		t.Fatalf("首次解析 = %+v", got)
	}

	// 删除 emotes 行：缓存有效期内仍返回旧值（证明没有再回查 DB）。
	writeDB, err := db.CommentWriteDB()
	if err != nil {
		t.Fatalf("CommentWriteDB: %v", err)
	}
	if _, err := writeDB.ExecContext(ctx, `DELETE FROM emotes WHERE text = ?`, text); err != nil {
		t.Fatalf("delete emote: %v", err)
	}
	if err := resolver.prime(ctx, []string{text}); err != nil {
		t.Fatalf("prime(cached): %v", err)
	}
	if got := resolver.expandPrimed([]string{text}); got[text].Raw == "" {
		t.Fatal("缓存有效期内应命中旧值（不应回查 DB）")
	}

	// 强制过期：应重新查库并反映 emotes 已删除（负缓存为 nil）。
	resolver.mu.Lock()
	resolver.expiresAt = time.Now().Add(-time.Second)
	resolver.mu.Unlock()
	if err := resolver.prime(ctx, []string{text}); err != nil {
		t.Fatalf("prime(expired): %v", err)
	}
	if _, ok := resolver.expandPrimed([]string{text})[text]; ok {
		t.Error("TTL 过期后应重新查库并反映 emotes 已删除")
	}
}
