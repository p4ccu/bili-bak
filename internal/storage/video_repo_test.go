package storage

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"
)

func mustCount(t *testing.T, db *sql.DB, query string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := db.QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count 查询失败 (%s): %v", query, err)
	}
	return n
}

func TestVideoRepoListFiltersAndStats(t *testing.T) {
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	repo := NewVideoRepo(m)
	ctx := context.Background()

	// 默认分页 30 + 全量 stat。
	firstPage, err := repo.ListVideos(ctx, VideoListFilter{}, 30, 0)
	if err != nil {
		t.Fatalf("ListVideos 失败: %v", err)
	}
	if len(firstPage) != 30 {
		t.Fatalf("首批返回 %d 条, want 30", len(firstPage))
	}
	stat, err := repo.VideoStats(ctx, VideoListFilter{})
	if err != nil {
		t.Fatalf("VideoStats 失败: %v", err)
	}
	if stat.Count != 200 || stat.Valid+stat.Invalid != stat.Count {
		t.Errorf("stat = %+v, want count=200 且 valid+invalid=count", stat)
	}
	if stat.Downloaded+stat.Undownloaded != stat.Count {
		t.Errorf("stat.Downloaded(%d) + stat.Undownloaded(%d) != stat.Count(%d)", stat.Downloaded, stat.Undownloaded, stat.Count)
	}
	if want := mustCount(t, m.MainRead(), `SELECT COUNT(*) FROM videos WHERE deleted_at IS NULL AND page > 0 AND (COALESCE(video_downloaded_num, 0) + COALESCE(audio_downloaded_num, 0)) >= page`); stat.Downloaded != want {
		t.Errorf("stat.Downloaded = %d, want %d（完整缓存口径）", stat.Downloaded, want)
	}
	if want := mustCount(t, m.MainRead(), `SELECT COUNT(*) FROM videos WHERE deleted_at IS NULL AND frozen = 1`); stat.Frozen != want {
		t.Errorf("stat.Frozen = %d, want %d", stat.Frozen, want)
	}

	// query：bvid 精确 / 纯数字 id / 标题 LIKE。
	cases := []struct {
		query string
		want  int64
	}{
		{"BV1iKAZzLEP7", 116164537687686},
		{"116191683151306", 116191683151306},
		{"红石装饰柱", 116187555962381},
	}
	for _, c := range cases {
		rows, err := repo.ListVideos(ctx, VideoListFilter{Query: c.query}, 30, 0)
		if err != nil {
			t.Fatalf("query %q 失败: %v", c.query, err)
		}
		if len(rows) != 1 || rows[0].ID != c.want {
			t.Errorf("query %q = %d 条 (首条 %v), want 1 条 id=%d", c.query, len(rows), rows, c.want)
		}
	}

	// status / downloaded / multi_part 过滤与 stat 同条件。
	invalidRows, err := repo.ListVideos(ctx, VideoListFilter{Status: "invalid"}, 500, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(invalidRows) == 0 {
		t.Fatal("status=invalid 应命中样本数据")
	}
	for _, r := range invalidRows {
		if r.Invalid != 1 {
			t.Errorf("status=invalid 返回了 invalid=%d 的行 %d", r.Invalid, r.ID)
		}
	}
	invStat, err := repo.VideoStats(ctx, VideoListFilter{Status: "invalid"})
	if err != nil {
		t.Fatal(err)
	}
	if invStat.Count != int64(len(invalidRows)) || invStat.Invalid != invStat.Count || invStat.Valid != 0 {
		t.Errorf("invalid stat = %+v, len=%d", invStat, len(invalidRows))
	}

	frozenStat, err := repo.VideoStats(ctx, VideoListFilter{Status: "frozen"})
	if err != nil {
		t.Fatal(err)
	}
	if want := mustCount(t, m.MainRead(), `SELECT COUNT(*) FROM videos WHERE deleted_at IS NULL AND frozen = 1`); frozenStat.Count != want {
		t.Errorf("frozen stat count = %d, want %d", frozenStat.Count, want)
	}

	dlNo, err := repo.ListVideos(ctx, VideoListFilter{Downloaded: "no"}, 500, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range dlNo {
		if r.VideoDownloadedNum != 0 {
			t.Errorf("downloaded=no 返回了 video_downloaded_num=%d 的行 %d", r.VideoDownloadedNum, r.ID)
		}
	}

	multiRows, err := repo.ListVideos(ctx, VideoListFilter{MultiPart: "yes"}, 500, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(multiRows) == 0 || len(multiRows) >= 200 {
		t.Errorf("multi_part=yes 数量异常: %d", len(multiRows))
	}

	// fav_id：正数收藏夹 / 负数订阅。
	favRows, err := repo.ListVideos(ctx, VideoListFilter{FavID: 3449158586}, 500, 0)
	if err != nil {
		t.Fatal(err)
	}
	foundFav := false
	for _, r := range favRows {
		if r.ID == 116164537687686 {
			foundFav = true
		}
	}
	if !foundFav {
		t.Errorf("fav_id=3449158586 未包含视频 116164537687686")
	}
	subRows, err := repo.ListVideos(ctx, VideoListFilter{FavID: -3}, 500, 0)
	if err != nil {
		t.Fatal(err)
	}
	foundSub := false
	for _, r := range subRows {
		if r.ID == 117795132080955 {
			foundSub = true
		}
	}
	if !foundSub {
		t.Errorf("fav_id=-3 未包含订阅 3 的视频 117795132080955")
	}

	// sort：view desc 非增；favtime desc 与 SQL 排序一致。
	sorted, err := repo.ListVideos(ctx, VideoListFilter{Sort: "view", Order: "desc"}, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i < len(sorted); i++ {
		if sorted[i-1].View < sorted[i].View {
			t.Errorf("sort=view desc 顺序错误: %d < %d", sorted[i-1].View, sorted[i].View)
		}
	}
	favSorted, err := repo.ListVideos(ctx, VideoListFilter{Sort: "favtime", Order: "desc"}, 5, 0)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := m.MainRead().QueryContext(ctx, `SELECT id FROM videos WHERE deleted_at IS NULL AND fav_time IS NOT NULL ORDER BY fav_time DESC LIMIT 5`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for i := 0; rows.Next(); i++ {
		var want int64
		if err := rows.Scan(&want); err != nil {
			t.Fatal(err)
		}
		if i >= len(favSorted) || favSorted[i].ID != want {
			t.Errorf("sort=favtime desc 第 %d 条 = %v, want id=%d", i, favSorted, want)
		}
	}

	// sort=danmaku desc：聚合值非增且首条为全局最大。
	dmSorted, err := repo.ListVideos(ctx, VideoListFilter{Sort: "danmaku", Order: "desc"}, 5, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(dmSorted) == 0 {
		t.Fatal("sort=danmaku 返回空")
	}
	var prevCount = int64(-1)
	for i, r := range dmSorted {
		var cnt int64
		if err := m.MainRead().QueryRowContext(ctx,
			`SELECT COALESCE(SUM(count),0) FROM danmaku_files WHERE video_id = ?`, r.ID).Scan(&cnt); err != nil {
			t.Fatal(err)
		}
		if prevCount >= 0 && cnt > prevCount {
			t.Errorf("sort=danmaku desc 顺序错误: %d > %d", cnt, prevCount)
		}
		prevCount = cnt
		if i == 0 {
			var maxCnt int64
			if err := m.MainRead().QueryRowContext(ctx,
				`SELECT COALESCE(MAX(cnt),0) FROM (SELECT SUM(count) cnt FROM danmaku_files GROUP BY video_id)`).Scan(&maxCnt); err != nil {
				t.Fatal(err)
			}
			if cnt != maxCnt {
				t.Errorf("sort=danmaku 首条聚合值 = %d, want 全局最大 %d", cnt, maxCnt)
			}
		}
	}

	// 分页不重叠。
	p2, err := repo.ListVideos(ctx, VideoListFilter{}, 10, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(p2) != 10 || p2[0].ID == firstPage[0].ID {
		t.Errorf("分页 offset=10 异常: len=%d first=%d", len(p2), p2[0].ID)
	}

	// 软删除行被排除（list / stat / detail / tags / progress count）。
	if _, err := m.MainWrite().ExecContext(ctx, `UPDATE videos SET deleted_at = '2026-12-26 00:00:00' WHERE id = 116191683151306`); err != nil {
		t.Fatal(err)
	}
	softRows, err := repo.ListVideos(ctx, VideoListFilter{Query: "116191683151306"}, 30, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(softRows) != 0 {
		t.Errorf("软删除视频仍出现在列表: %d 条", len(softRows))
	}
	if _, ok, err := repo.GetVideoByID(ctx, 116191683151306); err != nil || ok {
		t.Errorf("GetVideoByID 软删除 = (%v, %v), want false", ok, err)
	}
	if n, err := repo.CountVideos(ctx); err != nil || n != 199 {
		t.Errorf("CountVideos 软删除后 = (%d, %v), want 199", n, err)
	}
}

func TestVideoRepoDetailLookups(t *testing.T) {
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	repo := NewVideoRepo(m)
	ctx := context.Background()

	rec, ok, err := repo.GetVideoByID(ctx, 116164537687686)
	if err != nil || !ok {
		t.Fatalf("GetVideoByID = (%v, %v)", ok, err)
	}
	if rec.Bvid != "BV1iKAZzLEP7" || rec.Invalid != 0 || rec.Frozen != 0 || rec.Type != 2 {
		t.Errorf("VideoRecord 异常: %+v", rec)
	}
	if rec.Pubtime.Null || rec.Pubtime.Raw == "" || rec.Tags.Null || rec.Tags.Raw == "" {
		t.Errorf("pubtime/tags 读取异常: %+v / %+v", rec.Pubtime, rec.Tags)
	}
	if _, ok, _ := repo.GetVideoByID(ctx, 1); ok {
		t.Error("GetVideoByID(1) 应不存在")
	}

	parts, err := repo.ListVideoParts(ctx, 116164537687686)
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 2 {
		t.Fatalf("parts = %d, want 2", len(parts))
	}
	if parts[0].Cid != 36421501489 || parts[0].Page != 1 || !parts[0].Part.Valid || parts[0].Part.String != "淫狱团地" {
		t.Errorf("part[0] 异常: %+v", parts[0])
	}
	if !parts[0].VideoDownloadPath.Valid || !parts[0].MobileDownloadPath.Valid {
		t.Errorf("part[0] 下载路径未读到: %+v", parts[0])
	}
	if _, has, err := repo.GetAudioPart(ctx, 116164537687686); err != nil || has {
		t.Errorf("普通视频不应有 audio_part: has=%v err=%v", has, err)
	}

	cover, hasCover, err := repo.GetCover(ctx, CoverableTypeVideo, 116164537687686)
	if err != nil || !hasCover {
		t.Fatalf("GetCover = (%v, %v)", hasCover, err)
	}
	if cover.ID != 29031 || cover.PivotCoverableType != CoverableTypeVideo || cover.PivotCoverableID != 116164537687686 {
		t.Errorf("CoverRecord 异常: %+v", cover)
	}
	covers, err := repo.GetCoversByCoverableIDs(ctx, CoverableTypeVideo, []int64{116164537687686, 116187555962381})
	if err != nil || len(covers) != 2 {
		t.Errorf("GetCoversByCoverableIDs = (%d, %v), want 2", len(covers), err)
	}

	favs, err := repo.ListFavoriteListsByVideo(ctx, 116164537687686)
	if err != nil {
		t.Fatal(err)
	}
	if len(favs) != 1 || favs[0].ID != 3449158586 || favs[0].Ctime.Raw != "1739518971" {
		t.Errorf("favorites = %+v", favs)
	}

	subs, err := repo.ListSubscriptionsByVideo(ctx, 117795132080955)
	if err != nil {
		t.Fatal(err)
	}
	if len(subs) == 0 || subs[0].ID != 3 {
		t.Errorf("subscriptions = %+v", subs)
	}

	u, found, err := repo.GetUpperByMID(ctx, 9961250)
	if err != nil || !found || u.Name != "番库计划" {
		t.Errorf("GetUpperByMID = (%+v, %v, %v)", u, found, err)
	}

	n, err := repo.DanmakuCountByCids(ctx, []int64{36421501489, 36421501881})
	if err != nil || n != 131 {
		t.Errorf("DanmakuCountByCids = (%d, %v), want 131", n, err)
	}
	if _, err := m.MainWrite().ExecContext(ctx, `INSERT INTO danmaku (video_id, cid, progress, mode, color, content, created_at) VALUES (?, ?, 1000, 1, 16777215, 'legacy', '2026-01-01 00:00:00')`, 116164537687686, 36421501881); err != nil {
		t.Fatal(err)
	}
	n, err = repo.DanmakuCountByCids(ctx, []int64{36421501489, 36421501881})
	if err != nil || n != 132 {
		t.Errorf("含遗留弹幕 count = (%d, %v), want 132", n, err)
	}
	if n, err := repo.DanmakuCountByCids(ctx, nil); err != nil || n != 0 {
		t.Errorf("空 cids count = (%d, %v), want 0", n, err)
	}

	tags, found, err := repo.GetVideoTags(ctx, 116164537687686)
	if err != nil || !found || tags.Null || tags.Raw == "" {
		t.Errorf("GetVideoTags(有 tags) = (%+v, %v, %v)", tags, found, err)
	}
	nullTags, found, err := repo.GetVideoTags(ctx, 116191683151306)
	if err != nil || !found || !nullTags.Null {
		t.Errorf("GetVideoTags(NULL tags) = (%+v, %v, %v)", nullTags, found, err)
	}
	if _, found, _ := repo.GetVideoTags(ctx, 1); found {
		t.Error("GetVideoTags(不存在) 应为 found=false")
	}
}

func TestVideoRepoProgressOrderAndChunk(t *testing.T) {
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	repo := NewVideoRepo(m)
	ctx := context.Background()

	total, err := repo.CountVideos(ctx)
	if err != nil || total != 200 {
		t.Fatalf("CountVideos = (%d, %v), want 200", total, err)
	}
	all, err := repo.ListProgress(ctx, false, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 200 {
		t.Fatalf("全量 progress = %d, want 200", len(all))
	}

	// 与契约 SQL 排序逐条比对。
	wantIDs := make([]int64, 0, 200)
	rows, err := m.MainRead().QueryContext(ctx, `SELECT id FROM videos WHERE deleted_at IS NULL
		ORDER BY COALESCE(strftime('%s', fav_time), CAST(fav_time AS INTEGER), strftime('%s', created_at)) DESC`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		wantIDs = append(wantIDs, id)
	}
	for i := range wantIDs {
		if all[i].ID != wantIDs[i] {
			t.Fatalf("progress 排序第 %d 条 = %d, want %d", i, all[i].ID, wantIDs[i])
		}
	}

	slice, err := repo.ListProgress(ctx, true, 5, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(slice) != 5 {
		t.Fatalf("分块返回 %d 条, want 5", len(slice))
	}
	for i := range slice {
		if slice[i].ID != wantIDs[100+i] {
			t.Errorf("分块第 %d 条 = %d, want %d", i, slice[i].ID, wantIDs[100+i])
		}
	}

	// 有本地封面的视频应带 CoverPath。
	foundCover := false
	for _, p := range all {
		if p.ID == 116164537687686 {
			foundCover = p.CoverPath.Valid && p.CoverPath.String != ""
		}
	}
	if !foundCover {
		t.Error("progress 中 116164537687686 应带 cover path")
	}

	if _, err := m.MainWrite().ExecContext(ctx, `UPDATE videos SET deleted_at = '2026-12-26 00:00:00' WHERE id = ?`, wantIDs[0]); err != nil {
		t.Fatal(err)
	}
	if n, err := repo.CountVideos(ctx); err != nil || n != 199 {
		t.Errorf("软删除后 CountVideos = (%d, %v), want 199", n, err)
	}
}

func TestVideoRepoDeletesAndQueue(t *testing.T) {
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	repo := NewVideoRepo(m)
	fixed := time.Date(2026, 1, 1, 4, 0, 0, 0, time.UTC) // Asia/Shanghai 12:00:00
	repo.SetClock(func() time.Time { return fixed })
	ctx := context.Background()

	// ResetVideoPartDownload：清空路径/下载时间并刷新 updated_at。
	if err := repo.ResetVideoPartDownload(ctx, 21916); err != nil {
		t.Fatal(err)
	}
	var path sql.NullString
	var dlAt, updated RawTime
	if err := m.MainRead().QueryRowContext(ctx,
		`SELECT video_download_path, video_downloaded_at, updated_at FROM video_parts WHERE id = 21916`).
		Scan(&path, &dlAt, &updated); err != nil {
		t.Fatal(err)
	}
	if path.Valid || !dlAt.Null || updated.Raw != "2026-01-01 12:00:00" {
		t.Errorf("part 重置后 = path=%+v dl=%+v updated=%q", path, dlAt, updated.Raw)
	}

	// ResetVideoDownloadState：下载计数清零、下载时间 NULL、deleted_at 不变。
	if err := repo.ResetVideoDownloadState(ctx, 116164537687686); err != nil {
		t.Fatal(err)
	}
	var num int64
	var vdl, deleted, vupdated RawTime
	if err := m.MainRead().QueryRowContext(ctx,
		`SELECT video_downloaded_num, video_downloaded_at, deleted_at, updated_at FROM videos WHERE id = 116164537687686`).
		Scan(&num, &vdl, &deleted, &vupdated); err != nil {
		t.Fatal(err)
	}
	if num != 0 || !vdl.Null || !deleted.Null || vupdated.Raw != "2026-01-01 12:00:00" {
		t.Errorf("video 重置后 = num=%d vdl=%+v deleted=%+v updated=%q", num, vdl, deleted, vupdated.Raw)
	}

	// EnqueueDownload：pending/running 跳过；完成后重新 upsert 为 pending。
	partID := int64(21916)
	entry := DownloadQueueEntry{Type: "video", VideoID: 116164537687686, VideoPartID: &partID, UniqueKey: "video:21916"}
	if err := repo.EnqueueDownload(ctx, entry); err != nil {
		t.Fatal(err)
	}
	type queueRow struct {
		typ, status       string
		priority, retries int64
		partID            sql.NullInt64
		completedAt       RawTime
	}
	readQueue := func(key string) queueRow {
		t.Helper()
		var q queueRow
		if err := m.MainRead().QueryRowContext(ctx,
			`SELECT type, status, priority, retry_count, video_part_id, completed_at FROM download_queue WHERE unique_key = ?`, key).
			Scan(&q.typ, &q.status, &q.priority, &q.retries, &q.partID, &q.completedAt); err != nil {
			t.Fatalf("读取 download_queue %s 失败: %v", key, err)
		}
		return q
	}
	q := readQueue("video:21916")
	if q.typ != "video" || q.status != "pending" || q.priority != 0 || q.retries != 0 || !q.partID.Valid || q.partID.Int64 != 21916 {
		t.Errorf("enqueue 首次写入异常: %+v", q)
	}

	if _, err := m.MainWrite().ExecContext(ctx,
		`UPDATE download_queue SET status='running', priority=5 WHERE unique_key='video:21916'`); err != nil {
		t.Fatal(err)
	}
	if err := repo.EnqueueDownload(ctx, entry); err != nil {
		t.Fatal(err)
	}
	if q = readQueue("video:21916"); q.status != "running" || q.priority != 5 {
		t.Errorf("pending/running 应跳过，实际: %+v", q)
	}

	if _, err := m.MainWrite().ExecContext(ctx,
		`UPDATE download_queue SET status='completed', priority=3, retry_count=2, completed_at='2025-01-01 00:00:00' WHERE unique_key='video:21916'`); err != nil {
		t.Fatal(err)
	}
	if err := repo.EnqueueDownload(ctx, entry); err != nil {
		t.Fatal(err)
	}
	if q = readQueue("video:21916"); q.status != "pending" || q.priority != 0 || q.retries != 0 || !q.completedAt.Null {
		t.Errorf("completed 重新入队应重置为 pending: %+v", q)
	}

	if err := repo.EnqueueDownload(ctx, DownloadQueueEntry{
		Type: "audio", VideoID: 116164537687686, UniqueKey: "audio:116164537687686",
	}); err != nil {
		t.Fatal(err)
	}
	if q = readQueue("audio:116164537687686"); q.typ != "audio" || q.partID.Valid || q.status != "pending" {
		t.Errorf("audio 入队异常: %+v", q)
	}
}

func TestVideoRepoPurgeAndCommentsRouting(t *testing.T) {
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	repo := NewVideoRepo(m)
	ctx := context.Background()
	const videoID = int64(116164537687686)
	cids := []int64{36421501489, 36421501881}

	// 准备待清理数据：遗留弹幕行、audio_parts 行。
	if _, err := m.MainWrite().ExecContext(ctx,
		`INSERT INTO danmaku (video_id, cid, progress, mode, color, content, created_at) VALUES (?, ?, 100, 1, 16777215, 'legacy', '2026-01-01 00:00:00')`,
		videoID, cids[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := m.MainWrite().ExecContext(ctx,
		`INSERT INTO audio_parts (video_id, sid, duration, audio_download_path, created_at, updated_at) VALUES (?, 99901, 30, 'videos/au99901.mp3', '2026-01-01 00:00:00', '2026-01-01 00:00:00')`,
		videoID); err != nil {
		t.Fatal(err)
	}

	commentDB, err := m.CommentReadDB()
	if err != nil {
		t.Fatal(err)
	}
	if n := mustCount(t, commentDB, `SELECT COUNT(*) FROM comments WHERE video_id = ?`, videoID); n != 120 {
		t.Fatalf("清理前 comments.sqlite 行数 = %d, want 120", n)
	}
	if err := repo.DeleteCommentsByVideo(ctx, videoID); err != nil {
		t.Fatal(err)
	}
	if n := mustCount(t, commentDB, `SELECT COUNT(*) FROM comments WHERE video_id = ?`, videoID); n != 0 {
		t.Errorf("拆分激活时 comments.sqlite 未清空: %d", n)
	}
	if n := mustCount(t, commentDB, `SELECT COUNT(*) FROM comments WHERE video_id = ?`, 116187555962381); n != 120 {
		t.Errorf("其它视频评论被误删: %d", n)
	}

	if err := repo.PurgeVideoMainData(ctx, videoID, cids); err != nil {
		t.Fatal(err)
	}
	checks := []struct {
		name string
		q    string
	}{
		{"videos", `SELECT COUNT(*) FROM videos WHERE id = ?`},
		{"video_parts", `SELECT COUNT(*) FROM video_parts WHERE video_id = ?`},
		{"audio_parts", `SELECT COUNT(*) FROM audio_parts WHERE video_id = ?`},
		{"danmaku", `SELECT COUNT(*) FROM danmaku WHERE video_id = ? OR cid IN (36421501489, 36421501881)`},
		{"danmaku_files", `SELECT COUNT(*) FROM danmaku_files WHERE video_id = ? OR cid IN (36421501489, 36421501881)`},
		{"favorite_list_videos", `SELECT COUNT(*) FROM favorite_list_videos WHERE video_id = ?`},
		{"subscription_videos", `SELECT COUNT(*) FROM subscription_videos WHERE video_id = ?`},
		{"coverables", `SELECT COUNT(*) FROM coverables WHERE coverable_type = ? AND coverable_id = ?`},
	}
	for _, c := range checks {
		args := []any{videoID}
		if c.name == "coverables" {
			args = []any{CoverableTypeVideo, videoID}
		}
		if n := mustCount(t, m.MainRead(), c.q, args...); n != 0 {
			t.Errorf("%s 清理后残留 %d 行", c.name, n)
		}
	}
	if n := mustCount(t, m.MainRead(), `SELECT COUNT(*) FROM covers WHERE id = 29031`); n != 1 {
		t.Errorf("covers 本体不应删除，实际 count=%d", n)
	}
}

func TestVideoRepoDeleteCommentsFallsBackToMainDBWithoutMarker(t *testing.T) {
	env := prepareSample(t, false)
	m := openTestManager(t, env)
	if m.SplitActive() {
		t.Fatal("无标记时 SplitActive 应为 false")
	}
	repo := NewVideoRepo(m)
	ctx := context.Background()
	const videoID = int64(116191683151306)

	if _, err := m.MainWrite().ExecContext(ctx,
		`INSERT INTO comments (video_id, rpid, oid, mid, uname, avatar, content, like, root, parent, ctime, created_at, updated_at, is_top)
		 VALUES (?, 999999999, ?, 1, 'u', 'a', 'c', 0, 0, 0, '2026-01-01 00:00:00', '2026-01-01 00:00:00', '2026-01-01 00:00:00', 0)`,
		videoID, videoID); err != nil {
		t.Fatal(err)
	}
	if n := mustCount(t, m.MainRead(), `SELECT COUNT(*) FROM comments WHERE video_id = ?`, videoID); n != 1 {
		t.Fatalf("主库 comments 准备行数 = %d, want 1", n)
	}
	if err := repo.DeleteCommentsByVideo(ctx, videoID); err != nil {
		t.Fatal(err)
	}
	if n := mustCount(t, m.MainRead(), `SELECT COUNT(*) FROM comments WHERE video_id = ?`, videoID); n != 0 {
		t.Errorf("未拆分时主库 comments 未清空: %d", n)
	}
}

// 回归：multi_part=no 必须是「存在 page>1 分 P」的反集（而非旧的 page=1 判定）；
// 空 query 与旧的 `title LIKE '%%'` 等价；sort=danmaku 聚合排序与原相关子查询口径一致。
func TestVideoRepoMultiPartNoEmptyQueryAndDanmakuSort(t *testing.T) {
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	repo := NewVideoRepo(m)
	ctx := context.Background()

	total := mustCount(t, m.MainRead(), `SELECT COUNT(*) FROM videos WHERE deleted_at IS NULL`)
	yesRows, err := repo.ListVideos(ctx, VideoListFilter{MultiPart: "yes"}, 500, 0)
	if err != nil {
		t.Fatalf("multi_part=yes: %v", err)
	}
	noRows, err := repo.ListVideos(ctx, VideoListFilter{MultiPart: "no"}, 500, 0)
	if err != nil {
		t.Fatalf("multi_part=no: %v", err)
	}
	if int64(len(yesRows)+len(noRows)) != total {
		t.Errorf("multi_part yes(%d)+no(%d) 应穷尽全部 %d 条", len(yesRows), len(noRows), total)
	}
	wantNo := mustCount(t, m.MainRead(),
		`SELECT COUNT(*) FROM videos WHERE deleted_at IS NULL
		   AND NOT EXISTS (SELECT 1 FROM video_parts vp WHERE vp.video_id = videos.id AND vp.page > 1)`)
	if int64(len(noRows)) != wantNo {
		t.Errorf("multi_part=no 条数 = %d, want %d（page>1 的反集）", len(noRows), wantNo)
	}
	for _, r := range noRows {
		if n := mustCount(t, m.MainRead(),
			`SELECT COUNT(*) FROM video_parts WHERE video_id = ? AND page > 1`, r.ID); n != 0 {
			t.Errorf("multi_part=no 返回了含 page>1 分 P 的视频 %d（page>1 行数=%d）", r.ID, n)
		}
	}

	// stat 与 list 共享同一过滤条件。
	noStat, err := repo.VideoStats(ctx, VideoListFilter{MultiPart: "no"})
	if err != nil {
		t.Fatalf("VideoStats multi_part=no: %v", err)
	}
	if noStat.Count != int64(len(noRows)) {
		t.Errorf("multi_part=no stat=%d, list=%d", noStat.Count, len(noRows))
	}

	// 空 query 省略 LIKE 后仍返回全部记录（与 old `LIKE '%%'` 等价）。
	allDefault, err := repo.ListVideos(ctx, VideoListFilter{}, 500, 0)
	if err != nil {
		t.Fatalf("ListVideos 空 query: %v", err)
	}
	if int64(len(allDefault)) != total {
		t.Errorf("空 query 返回 %d 条, want %d", len(allDefault), total)
	}

	// sort=danmaku DESC 聚合值非增；ASC 时首条聚合值最小。
	desc, err := repo.ListVideos(ctx, VideoListFilter{Sort: "danmaku", Order: "desc"}, 10, 0)
	if err != nil {
		t.Fatalf("sort=danmaku desc: %v", err)
	}
	asc, err := repo.ListVideos(ctx, VideoListFilter{Sort: "danmaku", Order: "asc"}, 10, 0)
	if err != nil {
		t.Fatalf("sort=danmaku asc: %v", err)
	}
	sumFor := func(id int64) int64 {
		return mustCount(t, m.MainRead(), `SELECT COALESCE(SUM(count),0) FROM danmaku_files WHERE video_id = ?`, id)
	}
	if len(desc) == 0 || len(asc) == 0 {
		t.Fatal("sort=danmaku 返回空")
	}
	prev := int64(-1)
	for i, r := range desc {
		cnt := sumFor(r.ID)
		if prev >= 0 && cnt > prev {
			t.Errorf("sort=danmaku desc 顺序错误: %d > %d", cnt, prev)
		}
		prev = cnt
		_ = i
	}
	prev = int64(-1)
	for _, r := range asc {
		cnt := sumFor(r.ID)
		if prev >= 0 && cnt < prev {
			t.Errorf("sort=danmaku asc 顺序错误: %d < %d", cnt, prev)
		}
		prev = cnt
	}
}

// 回归：ListProgressPlaylist 的弹幕总数改用 danmaku_files 聚合 LEFT JOIN 后，
// 结果必须与逐 video_id 求和的旧口径一致。
func TestVideoRepoProgressPlaylistAggregatedDanmakuCount(t *testing.T) {
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	repo := NewVideoRepo(m)
	rows, err := repo.ListProgressPlaylist(context.Background())
	if err != nil {
		t.Fatalf("ListProgressPlaylist: %v", err)
	}
	if len(rows) == 0 {
		t.Fatal("ListProgressPlaylist 返回空")
	}
	for i, r := range rows {
		if i >= 20 {
			break
		}
		want := mustCount(t, m.MainRead(), `SELECT COALESCE(SUM(count),0) FROM danmaku_files WHERE video_id = ?`, r.ID)
		if int64(r.DanmakuCount) != want {
			t.Errorf("video %d danmaku_count = %d, want %d", r.ID, r.DanmakuCount, want)
		}
	}
}

// TestVideoRepoDownloadedUndownloadedCriteria 覆盖「已下载视频 / 未下载视频」唯一判定口径：
//   - 存在分 P（page>0）且全部分 P 已下载（video_downloaded_num + audio_downloaded_num >= page）→ downloaded；
//   - 完全未下载 / 多 P 仅部分下载 / 0 分 P 异常记录 → undownloaded；
//   - invalid / frozen 不参与判定，但状态字段保持原样；
//   - downloaded + undownloaded 恒等于 total，且 status=downloaded/undownloaded 列表筛选与统计一致。
func TestVideoRepoDownloadedUndownloadedCriteria(t *testing.T) {
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	repo := NewVideoRepo(m)
	ctx := context.Background()

	type criteriaCase struct {
		id      int64
		title   string
		page    int64
		vd      int64
		ad      int64
		invalid int64
		frozen  int64
		wantDL  int64
	}
	cases := []criteriaCase{
		{9100001, "DLCRIT 单P已下载", 1, 1, 0, 0, 0, 1},
		{9100002, "DLCRIT 单P未下载", 1, 0, 0, 0, 0, 0},
		{9100003, "DLCRIT 多P部分下载", 3, 1, 0, 0, 0, 0},
		{9100004, "DLCRIT 多P全部下载", 3, 3, 0, 0, 0, 1},
		{9100005, "DLCRIT 失效但全部下载", 2, 2, 0, 1, 0, 1},
		{9100006, "DLCRIT 冻结且未下载", 2, 0, 0, 0, 1, 0},
		{9100007, "DLCRIT 零分P异常", 0, 0, 0, 0, 0, 0},
		{9100008, "DLCRIT 音频分P合计完成", 2, 1, 1, 0, 0, 1},
	}
	bvidFor := func(id int64) string { return fmt.Sprintf("BV1DLTEST%03d", id%1000) }
	for _, c := range cases {
		if _, err := m.MainWrite().ExecContext(ctx, `INSERT INTO videos
			(id, link, title, intro, cover, bvid, pubtime, attr, invalid, frozen, cache_image, page,
			 created_at, updated_at, video_downloaded_num, duration, type, audio_downloaded_num, view)
			VALUES (?, '', ?, '', '', ?, '2026-01-01 00:00:00', 0, ?, ?, '', ?,
			 '2026-01-01 00:00:00', '2026-01-01 00:00:00', ?, 10, 2, ?, 0)`,
			c.id, c.title, bvidFor(c.id), c.invalid, c.frozen, c.page, c.vd, c.ad); err != nil {
			t.Fatalf("插入视频 %d 失败: %v", c.id, err)
		}
		for p := int64(1); p <= c.page; p++ {
			var path, dlAt any
			if p <= c.vd {
				path = fmt.Sprintf("videos/%d.part%d.mp4", c.id, 1000+p)
				dlAt = "2026-01-01 00:00:00"
			}
			if _, err := m.MainWrite().ExecContext(ctx, `INSERT INTO video_parts
				(video_id, cid, page, "from", part, duration, vid, weblink, created_at, updated_at, video_download_path, video_downloaded_at)
				VALUES (?, ?, ?, 'vupload', ?, 10, '', '', '2026-01-01 00:00:00', '2026-01-01 00:00:00', ?, ?)`,
				c.id, c.id*100+p, p, fmt.Sprintf("P%d", p), path, dlAt); err != nil {
				t.Fatalf("插入分 P %d/%d 失败: %v", c.id, p, err)
			}
		}
	}

	for _, c := range cases {
		bvid := bvidFor(c.id)
		st, err := repo.VideoStats(ctx, VideoListFilter{Query: bvid})
		if err != nil {
			t.Fatalf("VideoStats(%s) 失败: %v", bvid, err)
		}
		if st.Count != 1 || st.Downloaded != c.wantDL || st.Undownloaded != 1-c.wantDL {
			t.Errorf("case %q stat = %+v, want count=1 downloaded=%d undownloaded=%d", c.title, st, c.wantDL, 1-c.wantDL)
		}
		if st.Invalid != c.invalid || st.Frozen != c.frozen {
			t.Errorf("case %q 状态口径被影响: invalid=%d frozen=%d, want %d/%d", c.title, st.Invalid, st.Frozen, c.invalid, c.frozen)
		}

		dlRows, err := repo.ListVideos(ctx, VideoListFilter{Query: bvid, Status: "downloaded"}, 10, 0)
		if err != nil {
			t.Fatal(err)
		}
		if int64(len(dlRows)) != c.wantDL {
			t.Errorf("case %q status=downloaded rows=%d, want %d", c.title, len(dlRows), c.wantDL)
		}
		undlRows, err := repo.ListVideos(ctx, VideoListFilter{Query: bvid, Status: "undownloaded"}, 10, 0)
		if err != nil {
			t.Fatal(err)
		}
		if int64(len(undlRows)) != 1-c.wantDL {
			t.Errorf("case %q status=undownloaded rows=%d, want %d", c.title, len(undlRows), 1-c.wantDL)
		}
		if c.wantDL == 1 && len(dlRows) == 1 {
			if dlRows[0].Invalid != c.invalid || dlRows[0].Frozen != c.frozen {
				t.Errorf("case %q 列表行 invalid/frozen = %d/%d, want %d/%d", c.title, dlRows[0].Invalid, dlRows[0].Frozen, c.invalid, c.frozen)
			}
		}
	}

	// 聚合：8 条中 4 条完整下载（含失效已下载、音频分 P 合计完成），其余 4 条未下载。
	agg, err := repo.VideoStats(ctx, VideoListFilter{Query: "DLCRIT"})
	if err != nil {
		t.Fatal(err)
	}
	if agg.Count != 8 || agg.Downloaded != 4 || agg.Undownloaded != 4 || agg.Downloaded+agg.Undownloaded != agg.Count {
		t.Errorf("DLCRIT 聚合 = %+v, want count=8 downloaded=4 undownloaded=4", agg)
	}
	dlAll, err := repo.ListVideos(ctx, VideoListFilter{Query: "DLCRIT", Status: "downloaded"}, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	undlAll, err := repo.ListVideos(ctx, VideoListFilter{Query: "DLCRIT", Status: "undownloaded"}, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(dlAll)) != agg.Downloaded || int64(len(undlAll)) != agg.Undownloaded || len(dlAll)+len(undlAll) != int(agg.Count) {
		t.Errorf("列表条数与统计不一致: downloaded=%d/%d undownloaded=%d/%d total=%d", len(dlAll), agg.Downloaded, len(undlAll), agg.Undownloaded, agg.Count)
	}
	stDL, err := repo.VideoStats(ctx, VideoListFilter{Query: "DLCRIT", Status: "downloaded"})
	if err != nil {
		t.Fatal(err)
	}
	if stDL.Count != 4 || stDL.Downloaded != 4 || stDL.Undownloaded != 0 {
		t.Errorf("status=downloaded stat = %+v, want count=4 downloaded=4 undownloaded=0", stDL)
	}

	// 全库不变量与进度快照逐行 is_downloaded 一致。
	allStat, err := repo.VideoStats(ctx, VideoListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if allStat.Downloaded+allStat.Undownloaded != allStat.Count {
		t.Errorf("全库 downloaded(%d) + undownloaded(%d) != count(%d)", allStat.Downloaded, allStat.Undownloaded, allStat.Count)
	}
	progressRows, err := repo.ListProgress(ctx, false, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var rowDL, rowUndl int64
	for _, r := range progressRows {
		if r.IsDownloaded == 1 {
			rowDL++
		} else {
			rowUndl++
		}
	}
	if rowDL != allStat.Downloaded || rowUndl != allStat.Undownloaded {
		t.Errorf("ListProgress is_downloaded 汇总 = %d/%d, want %d/%d", rowDL, rowUndl, allStat.Downloaded, allStat.Undownloaded)
	}
}
