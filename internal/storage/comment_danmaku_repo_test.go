package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

const (
	sampleCommentVideoID = "116164537687686"
	sampleHeavyCPID      = "292298474913"
)

func TestCommentRepoRoutesViaCommentReadDB(t *testing.T) {
	ctx := context.Background()

	// 拆分标记存在 → 查询 comments.sqlite 样本数据。
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	// sample 主库的旧三表为空：若误走主库连接会得到 0 条。
	if _, err := m.MainRead().ExecContext(ctx, `SELECT COUNT(*) FROM comments`); err != nil {
		t.Fatalf("主库 comments 旧表应存在: %v", err)
	}
	repo := NewCommentDanmakuRepo(m)

	total, err := repo.CountMainComments(ctx, sampleCommentVideoID)
	if err != nil {
		t.Fatalf("CountMainComments: %v", err)
	}
	if total != 69 {
		t.Errorf("主评论总数 = %d, want 69（评论库样本）", total)
	}
	rows, err := repo.ListMainComments(ctx, sampleCommentVideoID, 20, 0)
	if err != nil {
		t.Fatalf("ListMainComments: %v", err)
	}
	if len(rows) != 20 {
		t.Fatalf("主评论首页条数 = %d, want 20", len(rows))
	}
	if rows[0].RPID != 291963128961 || rows[0].IsTop != 1 {
		t.Errorf("首页首条应为置顶评论: rpid=%d is_top=%d", rows[0].RPID, rows[0].IsTop)
	}
	users, err := repo.ListCommentUsers(ctx, []int64{9961250})
	if err != nil {
		t.Fatalf("ListCommentUsers: %v", err)
	}
	if u, ok := users[9961250]; !ok || u.Uname != "番库计划" {
		t.Errorf("comment_users[9961250] = %+v, want 番库计划", u)
	}

	// 拆分标记不存在 → 回落主库同名空表（不报错、返回 0 条）。
	envNoMarker := prepareSample(t, false)
	m2 := openTestManager(t, envNoMarker)
	repo2 := NewCommentDanmakuRepo(m2)
	total2, err := repo2.CountMainComments(ctx, sampleCommentVideoID)
	if err != nil {
		t.Fatalf("未拆分时 CountMainComments: %v", err)
	}
	if total2 != 0 {
		t.Errorf("未拆分时主库 comments 应为空, got %d", total2)
	}
	rows2, err := repo2.ListMainComments(ctx, sampleCommentVideoID, 20, 0)
	if err != nil || len(rows2) != 0 {
		t.Errorf("未拆分时 ListMainComments = %d 条 err=%v, want 0 条", len(rows2), err)
	}
}

func TestCommentRepoRepliesCountsAndPreview(t *testing.T) {
	ctx := context.Background()
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	repo := NewCommentDanmakuRepo(m)

	// 楼中楼分页：root = ? ORDER BY like DESC（无 video_id 条件）。
	total, err := repo.CountRepliesByRoot(ctx, sampleHeavyCPID)
	if err != nil {
		t.Fatalf("CountRepliesByRoot: %v", err)
	}
	if total != 16 {
		t.Errorf("楼中楼总数 = %d, want 16", total)
	}
	firstPage, err := repo.ListRepliesByRootPage(ctx, sampleHeavyCPID, 10, 0)
	if err != nil {
		t.Fatalf("ListRepliesByRootPage: %v", err)
	}
	if len(firstPage) != 10 {
		t.Fatalf("楼中楼首页条数 = %d, want 10", len(firstPage))
	}
	for i := 1; i < len(firstPage); i++ {
		if firstPage[i-1].Like < firstPage[i].Like {
			t.Errorf("楼中楼未按 like DESC 排序: %d < %d", firstPage[i-1].Like, firstPage[i].Like)
		}
	}
	if firstPage[0].Like != 140 {
		t.Errorf("楼中楼首条 like = %d, want 140", firstPage[0].Like)
	}
	secondPage, err := repo.ListRepliesByRootPage(ctx, sampleHeavyCPID, 10, 10)
	if err != nil || len(secondPage) != 6 {
		t.Errorf("楼中楼第二页 = %d 条 err=%v, want 6", len(secondPage), err)
	}
	// 非数字 rootId：无匹配返回 0 / 空（不报错、不 404）。
	if n, err := repo.CountRepliesByRoot(ctx, "not-a-number"); err != nil || n != 0 {
		t.Errorf("非数字 rootId 计数 = %d err=%v, want 0", n, err)
	}
	if rows, err := repo.ListRepliesByRootPage(ctx, "not-a-number", 10, 0); err != nil || len(rows) != 0 {
		t.Errorf("非数字 rootId 列表 = %d 条 err=%v, want 0", len(rows), err)
	}

	// 批量 replies_count + 前 5 条预览。
	roots := []int64{291963128961, 292298474913, 294380176304}
	counts, err := repo.ReplyCountsByRoot(ctx, roots)
	if err != nil {
		t.Fatalf("ReplyCountsByRoot: %v", err)
	}
	if counts[292298474913] != 16 {
		t.Errorf("replies_count[292298474913] = %d, want 16", counts[292298474913])
	}
	if counts[294380176304] != 3 {
		t.Errorf("replies_count[294380176304] = %d, want 3", counts[294380176304])
	}
	preview, err := repo.TopRepliesByRoots(ctx, roots, 5)
	if err != nil {
		t.Fatalf("TopRepliesByRoots: %v", err)
	}
	if got := len(preview[292298474913]); got != 5 {
		t.Fatalf("热评预览条数 = %d, want 5", got)
	}
	for i := 1; i < 5; i++ {
		if preview[292298474913][i-1].Like < preview[292298474913][i].Like {
			t.Errorf("预览未按 like DESC 排序")
		}
	}
	if preview[292298474913][0].Like != 140 {
		t.Errorf("预览首条 like = %d, want 140", preview[292298474913][0].Like)
	}
	if got := len(preview[294380176304]); got != 3 {
		t.Errorf("回复数不足 5 时应返回全部 3 条, got %d", got)
	}
	if got := len(preview[291963128961]); got != 1 {
		t.Errorf("单回复预览条数 = %d, want 1", got)
	}
	for _, reply := range preview[292298474913] {
		if reply.Root != 292298474913 {
			t.Errorf("预览回复 root = %d, want 292298474913", reply.Root)
		}
	}
}

func TestCommentRepoEmoteLookup(t *testing.T) {
	ctx := context.Background()
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	repo := NewCommentDanmakuRepo(m)

	rows, err := repo.ListEmotesByTexts(ctx, []string{"[doge]", "[tv_点赞]", "[不存在]", "[doge]"})
	if err != nil {
		t.Fatalf("ListEmotesByTexts: %v", err)
	}
	found := make(map[string]string, len(rows))
	for _, row := range rows {
		found[row.Text] = row.Filename
	}
	if found["[doge]"] != "4e1b92b575a6457c000d44ed9c6dfdad.png" {
		t.Errorf("[doge] filename = %q", found["[doge]"])
	}
	if found["[tv_点赞]"] != "ff6a281836f9e3f466792ff34d196402.gif" {
		t.Errorf("[tv_点赞] filename = %q", found["[tv_点赞]"])
	}
	if _, ok := found["[不存在]"]; ok {
		t.Error("不存在的表情 key 不应返回行")
	}
	if rows, err := repo.ListEmotesByTexts(ctx, nil); err != nil || len(rows) != 0 {
		t.Errorf("空 keys 应返回空结果: %d err=%v", len(rows), err)
	}
}

func TestDanmakuRepoMetaLegacyAndVideoQueries(t *testing.T) {
	ctx := context.Background()
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	repo := NewCommentDanmakuRepo(m)

	// danmaku_files（始终主库）：样本 cid=36421501489 有索引行（count=131）。
	meta, err := repo.GetDanmakuFileMeta(ctx, "36421501489")
	if err != nil {
		t.Fatalf("GetDanmakuFileMeta: %v", err)
	}
	if !meta.Exists || meta.Count != 131 {
		t.Errorf("danmaku_files 元数据 = %+v, want exists count=131", meta)
	}
	if !meta.UpdatedAt.Valid || meta.UpdatedAt.Time.Unix() <= 0 {
		t.Errorf("danmaku_files.updated_at 应可解析: %+v", meta.UpdatedAt)
	}
	missing, err := repo.GetDanmakuFileMeta(ctx, "999999999999")
	if err != nil || missing.Exists {
		t.Errorf("未知 cid 元数据应不存在: %+v err=%v", missing, err)
	}

	// danmaku 遗留表样本为空；写入一行后能读回。
	n, err := repo.CountLegacyDanmaku(ctx, "36421501489")
	if err != nil || n != 0 {
		t.Fatalf("样本 danmaku 遗留行数 = %d err=%v, want 0", n, err)
	}
	if _, err := m.MainWrite().ExecContext(ctx,
		`INSERT INTO danmaku (video_id, cid, progress, mode, color, content, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		116164537687686, 36421501489, 45811, 5, 255, "第一条弹幕", "2026-12-26 00:00:00"); err != nil {
		t.Fatalf("插入 danmaku 遗留行失败: %v", err)
	}
	legacy, err := repo.ListLegacyDanmaku(ctx, "36421501489")
	if err != nil {
		t.Fatalf("ListLegacyDanmaku: %v", err)
	}
	if len(legacy) != 1 || legacy[0].Progress != 45811 || legacy[0].Mode != 5 || legacy[0].Content != "第一条弹幕" {
		t.Errorf("legacy rows = %+v", legacy)
	}
	if !legacy[0].Color.Valid || legacy[0].Color.Int64 != 255 {
		t.Errorf("legacy color = %+v, want 255", legacy[0].Color)
	}
	if n, err := repo.CountLegacyDanmaku(ctx, "36421501489"); err != nil || n != 1 {
		t.Errorf("遗留行计数 = %d err=%v, want 1", n, err)
	}

	// 视频与分 P（主库）。
	video, err := repo.FindVideo(ctx, "116164537687686")
	if err != nil || video == nil {
		t.Fatalf("FindVideo: %+v err=%v", video, err)
	}
	if video.BVID != "BV1iKAZzLEP7" || video.Type != 2 {
		t.Errorf("video = %+v", video)
	}
	if notFound, err := repo.FindVideo(ctx, "1"); err != nil || notFound != nil {
		t.Errorf("不存在视频应返回 nil: %+v err=%v", notFound, err)
	}
	// 软删除视频不可见。
	if _, err := m.MainWrite().ExecContext(ctx,
		`UPDATE videos SET deleted_at = ? WHERE id = ?`, "2026-12-26 00:00:00", 116187555962381); err != nil {
		t.Fatalf("软删除样本视频失败: %v", err)
	}
	if softDeleted, err := repo.FindVideo(ctx, "116187555962381"); err != nil || softDeleted != nil {
		t.Errorf("软删除视频应不可见: %+v err=%v", softDeleted, err)
	}

	parts, err := repo.ListVideoParts(ctx, video.ID, true)
	if err != nil {
		t.Fatalf("ListVideoParts: %v", err)
	}
	if len(parts) != 2 || parts[0].ID != 21916 || parts[1].ID != 21917 {
		t.Errorf("按 page 排序的分 P = %+v", parts)
	}
	if parts[0].CID != 36421501489 || parts[0].Page != 1 {
		t.Errorf("分 P 字段 = %+v", parts[0])
	}
	if got, err := repo.ListVideoParts(ctx, 1, false); err != nil || len(got) != 0 {
		t.Errorf("无分 P 视频 = %d 条 err=%v", len(got), err)
	}
}

func TestEnqueueJobWritesGoJobsRow(t *testing.T) {
	ctx := context.Background()
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	repo := NewCommentDanmakuRepo(m)

	// 未建 go_jobs 表 → 明确报错（不隐式建表）。
	if _, err := repo.EnqueueJob(ctx, GoJob{Queue: "fast", JobType: "download_danmaku", Payload: map[string]any{"video_part_id": 1}}); err == nil {
		t.Error("go_jobs 表缺失时 EnqueueJob 应返回错误")
	}

	if err := m.EnsureOperationalTables(ctx); err != nil {
		t.Fatalf("EnsureOperationalTables: %v", err)
	}
	now := time.Date(2026, 12, 26, 4, 0, 0, 0, time.UTC)
	id, err := repo.EnqueueJob(ctx, GoJob{
		Queue:       "slow",
		JobType:     "download_danmaku",
		Payload:     map[string]any{"video_part_id": 21917, "delay_seconds": 60},
		MaxAttempts: 3,
		RunAt:       now.Add(time.Minute),
		Now:         now,
	})
	if err != nil {
		t.Fatalf("EnqueueJob: %v", err)
	}
	if id <= 0 {
		t.Fatalf("自增 id = %d", id)
	}

	var queue, jobType, payload, status, runAt, createdAt, updatedAt string
	var maxAttempts, attempts int
	err = m.MainRead().QueryRowContext(ctx,
		`SELECT queue, job_type, payload, status, attempts, max_attempts, run_at, created_at, updated_at FROM go_jobs WHERE id = ?`, id).
		Scan(&queue, &jobType, &payload, &status, &attempts, &maxAttempts, &runAt, &createdAt, &updatedAt)
	if err != nil {
		t.Fatalf("读取 go_jobs 行失败: %v", err)
	}
	if queue != "slow" || jobType != "download_danmaku" || status != "pending" {
		t.Errorf("go_jobs 行 = queue:%s job_type:%s status:%s", queue, jobType, status)
	}
	if attempts != 0 || maxAttempts != 3 {
		t.Errorf("attempts=%d max_attempts=%d, want 0/3", attempts, maxAttempts)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(payload), &decoded); err != nil {
		t.Fatalf("payload 不是合法 JSON: %s", payload)
	}
	if decoded["video_part_id"] != float64(21917) || decoded["delay_seconds"] != float64(60) {
		t.Errorf("payload = %v", decoded)
	}
	wantNow := FormatJobTime(now)
	wantRunAt := FormatJobTime(now.Add(time.Minute))
	if createdAt != wantNow || updatedAt != wantNow {
		t.Errorf("created_at=%q updated_at=%q, want %q", createdAt, updatedAt, wantNow)
	}
	if runAt != wantRunAt {
		t.Errorf("run_at=%q, want %q", runAt, wantRunAt)
	}
	var uniqueKey, lockedAt, lastError sql.NullString
	if err := m.MainRead().QueryRowContext(ctx,
		`SELECT unique_key, locked_at, last_error FROM go_jobs WHERE id = ?`, id).Scan(&uniqueKey, &lockedAt, &lastError); err != nil {
		t.Fatal(err)
	}
	if uniqueKey.Valid || lockedAt.Valid || lastError.Valid {
		t.Errorf("unique_key/locked_at/last_error 应为 NULL: %+v/%+v/%+v", uniqueKey, lockedAt, lastError)
	}

	// 入参校验：空 queue / job_type 拒绝。
	if _, err := repo.EnqueueJob(ctx, GoJob{Queue: "", JobType: "x"}); err == nil {
		t.Error("空 queue 应返回错误")
	}
	if _, err := repo.EnqueueJob(ctx, GoJob{Queue: "fast", JobType: ""}); err == nil {
		t.Error("空 job_type 应返回错误")
	}
}

func TestFormatJobTimeUsesDefaultLocation(t *testing.T) {
	utc := time.Date(2026, 12, 26, 4, 0, 0, 0, time.UTC)
	want := "2026-12-26 12:00:00" // Asia/Shanghai = UTC+8
	if got := FormatJobTime(utc); got != want {
		t.Errorf("FormatJobTime(UTC 04:00) = %q, want %q", got, want)
	}
}

// 回归：TopRepliesByRoots 改为逐 root 索引区间 + LIMIT 后，同 like 下的稳定次序
// 必须与原窗口函数 ROW_NUMBER() OVER (PARTITION BY root ORDER BY "like" DESC) 完全一致。
func TestTopRepliesByRootsMatchesWindowOrderOnTies(t *testing.T) {
	ctx := context.Background()
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	repo := NewCommentDanmakuRepo(m)
	writeDB, err := m.CommentWriteDB()
	if err != nil {
		t.Fatalf("CommentWriteDB: %v", err)
	}

	const root int64 = 990000123
	likes := []int64{0, 0, 1, 1, 1, 2, 2, 2, 3}
	for i, like := range likes {
		if _, err := writeDB.ExecContext(ctx,
			`INSERT INTO comments (video_id, rpid, oid, mid, uname, avatar, content, "like", root, parent,
				ctime, created_at, updated_at, pictures, emotes, is_top)
			 VALUES (1, ?, 1, 1, 'tie-user', 'a.png', ?, ?, ?, 0,
				'2024-01-01 00:00:00', '2024-01-01 00:00:00', '2024-01-01 00:00:00', NULL, NULL, 0)`,
			900000000+i, fmt.Sprintf("tie-%d", i), like, root); err != nil {
			t.Fatalf("插入回复 %d 失败: %v", i, err)
		}
	}

	const perRoot = 5
	preview, err := repo.TopRepliesByRoots(ctx, []int64{root}, perRoot)
	if err != nil {
		t.Fatalf("TopRepliesByRoots: %v", err)
	}
	got := preview[root]
	if len(got) != perRoot {
		t.Fatalf("预览条数 = %d, want %d", len(got), perRoot)
	}

	readDB, err := m.CommentReadDB()
	if err != nil {
		t.Fatalf("CommentReadDB: %v", err)
	}
	rows, err := readDB.QueryContext(ctx,
		`SELECT id FROM (SELECT id, ROW_NUMBER() OVER (PARTITION BY root ORDER BY "like" DESC) AS rn
		   FROM comments WHERE root IN (?)) WHERE rn <= ? ORDER BY rn`, root, perRoot)
	if err != nil {
		t.Fatalf("窗口函数参考查询失败: %v", err)
	}
	defer rows.Close()
	var wantIDs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("扫描窗口参考结果失败: %v", err)
		}
		wantIDs = append(wantIDs, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("遍历窗口参考结果失败: %v", err)
	}
	if len(wantIDs) != len(got) {
		t.Fatalf("参考条数 = %d, want %d", len(wantIDs), len(got))
	}
	for i := range wantIDs {
		if got[i].ID != wantIDs[i] {
			t.Errorf("第 %d 条 id = %d, want %d（同 like 稳定次序应与窗口函数一致）", i, got[i].ID, wantIDs[i])
		}
	}
}
