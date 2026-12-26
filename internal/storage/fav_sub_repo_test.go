package storage

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestFavSubRepoReadsFromSample(t *testing.T) {
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	repo := NewFavSubRepo(m)
	ctx := context.Background()

	favs, err := repo.ListFavoriteLists(ctx)
	if err != nil {
		t.Fatalf("ListFavoriteLists 失败: %v", err)
	}
	if len(favs) != 43 {
		t.Fatalf("ListFavoriteLists 长度 = %d, want 43", len(favs))
	}
	if favs[0].ID != 124416686 || favs[0].SortOrder != 0 {
		t.Errorf("首个收藏夹 = id:%d sort:%d, want 124416686/0", favs[0].ID, favs[0].SortOrder)
	}
	for i := 1; i < len(favs); i++ {
		prev, cur := favs[i-1], favs[i]
		if cur.SortOrder < prev.SortOrder || (cur.SortOrder == prev.SortOrder && cur.ID > prev.ID) {
			t.Fatalf("ListFavoriteLists 排序错误 index=%d: %+v -> %+v", i, prev, cur)
		}
	}

	subs, err := repo.ListSubscriptions(ctx)
	if err != nil {
		t.Fatalf("ListSubscriptions 失败: %v", err)
	}
	if len(subs) != 23 {
		t.Fatalf("ListSubscriptions 长度 = %d, want 23", len(subs))
	}
	var sub3 *SubscriptionRow
	for i := range subs {
		if subs[i].ID == 3 {
			sub3 = &subs[i]
		}
	}
	if sub3 == nil {
		t.Fatal("未找到订阅 3")
	}
	if sub3.Type != "up" || sub3.Mid != "91136837" || sub3.Total != "512" || sub3.Status != 1 {
		t.Errorf("订阅 3 字段异常: %+v", *sub3)
	}

	fav, err := repo.GetFavoriteList(ctx, 124416686)
	if err != nil || fav == nil || fav.Title != "默认收藏夹" {
		t.Fatalf("GetFavoriteList = %+v, err=%v", fav, err)
	}
	if missing, err := repo.GetFavoriteList(ctx, 0); err != nil || missing != nil {
		t.Errorf("GetFavoriteList(0) = %+v, err=%v, want nil,nil", missing, err)
	}
	if got, err := repo.GetSubscription(ctx, 3); err != nil || got == nil || got.Name != "花兮_honoka" {
		t.Errorf("GetSubscription(3) = %+v, err=%v", got, err)
	}

	covers, err := repo.ListCoversByCoverable(ctx, CoverableTypeFavoriteList, []int64{124416686, 291885386})
	if err != nil {
		t.Fatalf("ListCoversByCoverable 失败: %v", err)
	}
	if len(covers[124416686]) != 1 || covers[124416686][0].Path != "images/85a846eca6c7e9deafc02eb9c1460459776f1d93.webp" {
		t.Errorf("收藏夹 124416686 cover = %+v", covers[124416686])
	}
	if covers[124416686][0].CoverableType != CoverableTypeFavoriteList || covers[124416686][0].CoverableID != 124416686 {
		t.Errorf("coverables pivot 异常: %+v", covers[124416686][0])
	}
	empty, err := repo.ListCoversByCoverable(ctx, CoverableTypeFavoriteList, nil)
	if err != nil || len(empty) != 0 {
		t.Errorf("空 ids 应返回空 map: %v err=%v", empty, err)
	}
}

func TestFavSubRepoReadsVideoLists(t *testing.T) {
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	repo := NewFavSubRepo(m)
	ctx := context.Background()

	favVideos, err := repo.ListFavoriteVideos(ctx, 124416686)
	if err != nil {
		t.Fatalf("ListFavoriteVideos 失败: %v", err)
	}
	if len(favVideos) != 6 {
		t.Fatalf("收藏夹 124416686 视频数 = %d, want 6", len(favVideos))
	}
	if favVideos[0].ID != 117822764089433 {
		t.Errorf("收藏夹详情首视频 = %d, want 117822764089433 (fav_time desc)", favVideos[0].ID)
	}
	for i := 1; i < len(favVideos); i++ {
		if favVideos[i].FavTime.Valid && favVideos[i-1].FavTime.Valid &&
			favVideos[i].FavTime.Time.After(favVideos[i-1].FavTime.Time) {
			t.Errorf("ListFavoriteVideos 未按 fav_time desc 排序")
		}
	}

	lightFav, err := repo.ListFavoriteVideosLightweight(ctx, 124416686)
	if err != nil {
		t.Fatalf("ListFavoriteVideosLightweight 失败: %v", err)
	}
	if len(lightFav) != 6 {
		t.Fatalf("轻量收藏夹视频数 = %d, want 6", len(lightFav))
	}
	if lightFav[0].ID != 117822764089433 {
		t.Errorf("轻量收藏夹首视频 = %d, want 117822764089433", lightFav[0].ID)
	}
	if !lightFav[0].CoverPath.Valid || lightFav[0].CoverPath.String == "" || lightFav[0].DanmakuCount != 106 {
		t.Errorf("轻量行聚合字段异常: %+v", lightFav[0])
	}

	subVideos, err := repo.ListSubscriptionVideos(ctx, 3, false)
	if err != nil {
		t.Fatalf("ListSubscriptionVideos 失败: %v", err)
	}
	if len(subVideos) != 9 {
		t.Fatalf("订阅 3 视频数 = %d, want 9", len(subVideos))
	}
	for i := 1; i < len(subVideos); i++ {
		if subVideos[i].Pubtime.Valid && subVideos[i-1].Pubtime.Valid &&
			subVideos[i].Pubtime.Time.After(subVideos[i-1].Pubtime.Time) {
			t.Errorf("ListSubscriptionVideos 未按 pubtime desc 排序")
		}
	}
	lightSub, err := repo.ListSubscriptionVideosLightweight(ctx, 3)
	if err != nil {
		t.Fatalf("ListSubscriptionVideosLightweight 失败: %v", err)
	}
	if len(lightSub) != 9 {
		t.Fatalf("订阅轻量视频数 = %d, want 9", len(lightSub))
	}
}

func TestFavSubRepoWrites(t *testing.T) {
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	ctx := context.Background()
	if err := m.EnsureOperationalTables(ctx); err != nil {
		t.Fatal(err)
	}
	prevLoc := DefaultLocation()
	SetDefaultLocation(mustLocation("Asia/Shanghai"))
	t.Cleanup(func() { SetDefaultLocation(prevLoc) })

	repo := NewFavSubRepo(m)
	fixed := time.Date(2026, 2, 3, 4, 5, 6, 0, DefaultLocation())
	repo.SetClock(func() time.Time { return fixed })

	if err := repo.Reorder(ctx, []int64{124416686, -3, 3981816386, 0}); err != nil {
		t.Fatalf("Reorder 失败: %v", err)
	}
	checks := []struct {
		query string
		arg   int64
		want  int
	}{
		{`SELECT sort_order FROM favorite_lists WHERE id = ?`, 124416686, 0},
		{`SELECT sort_order FROM subscriptions WHERE id = ?`, 3, 1},
		{`SELECT sort_order FROM favorite_lists WHERE id = ?`, 3981816386, 2},
	}
	for _, c := range checks {
		var got int
		if err := m.MainRead().QueryRowContext(ctx, c.query, c.arg).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("排序结果 %q(%d) = %d, want %d", c.query, c.arg, got, c.want)
		}
	}

	if _, err := repo.CreateSubscription(ctx, map[string]any{"type": "up", "mid": "1", "url": "u", "season_id": 1}); err == nil {
		t.Error("写入 schema 外列 season_id 应返回错误")
	}
	id, err := repo.CreateSubscription(ctx, map[string]any{"type": "up", "mid": "123", "url": "https://space.bilibili.com/123"})
	if err != nil || id <= 0 {
		t.Fatalf("CreateSubscription = %d, err=%v", id, err)
	}
	row, err := repo.GetSubscription(ctx, id)
	if err != nil || row == nil {
		t.Fatalf("读取新订阅失败: %+v err=%v", row, err)
	}
	if row.Status != 1 || row.Total != "0" || row.CreatedAt.Time.Format("2006-01-02 15:04:05") != "2026-02-03 04:05:06" {
		t.Errorf("新订阅默认值/时间异常: %+v", *row)
	}
	if found, err := repo.FindSubscriptionByMidType(ctx, "123", "up"); err != nil || found == nil || found.ID != id {
		t.Errorf("FindSubscriptionByMidType = %+v err=%v", found, err)
	}

	if err := repo.UpdateSubscriptionColumns(ctx, id, map[string]any{"season_id": 1}); err == nil {
		t.Error("更新 schema 外列应返回错误")
	}
	if err := repo.UpdateSubscriptionColumns(ctx, id, map[string]any{}); err != nil {
		t.Errorf("空更新应为 no-op: %v", err)
	}
	if err := repo.UpdateSubscriptionColumns(ctx, id, map[string]any{
		"name":          "新名字",
		"last_check_at": "2026-02-04 01:02:03",
	}); err != nil {
		t.Fatalf("UpdateSubscriptionColumns 失败: %v", err)
	}
	row, _ = repo.GetSubscription(ctx, id)
	if row == nil || row.Name != "新名字" {
		t.Errorf("更新后订阅 = %+v", row)
	}
	if row != nil && row.LastCheckAt.Time.Format("2006-01-02 15:04:05") != "2026-02-04 01:02:03" {
		t.Errorf("last_check_at = %v", row.LastCheckAt.Time)
	}

	if err := repo.EnqueueJob(ctx, "default", "update_subscription",
		map[string]any{"subscription_id": id, "pull_all": true}, 3); err != nil {
		t.Fatalf("EnqueueJob 失败: %v", err)
	}
	var queue, jobType, payload, status, runAt string
	var maxAttempts int
	err = m.MainRead().QueryRowContext(ctx,
		`SELECT queue, job_type, payload, status, max_attempts, run_at FROM go_jobs WHERE job_type='update_subscription' ORDER BY id DESC LIMIT 1`).
		Scan(&queue, &jobType, &payload, &status, &maxAttempts, &runAt)
	if err != nil {
		t.Fatalf("读取 go_jobs 失败: %v", err)
	}
	if queue != "default" || jobType != "update_subscription" || status != "pending" || maxAttempts != 3 {
		t.Errorf("go_jobs 字段异常: queue=%q type=%q status=%q max=%d", queue, jobType, status, maxAttempts)
	}
	if runAt != "2026-02-03 04:05:06" {
		t.Errorf("run_at = %q", runAt)
	}
	var payloadObj map[string]any
	if err := json.Unmarshal([]byte(payload), &payloadObj); err != nil {
		t.Fatalf("payload 非合法 JSON: %v", err)
	}
	if payloadObj["pull_all"] != true {
		t.Errorf("payload = %s", payload)
	}

	// DeleteSubscriptionRecord：清理 subscription_videos/coverables(订阅)/subscriptions 行，不删 covers 本体。
	if _, err := m.MainWrite().ExecContext(ctx,
		`INSERT INTO subscription_videos (subscription_id, video_id, bvid, created_at, updated_at)
		 VALUES (?, 117795132080955, 'BV1', '2026-01-01 00:00:00', '2026-01-01 00:00:00')`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := m.MainWrite().ExecContext(ctx,
		`INSERT INTO coverables (cover_id, coverable_type, coverable_id, created_at, updated_at)
		 VALUES (3, ?, ?, '2026-01-01 00:00:00', '2026-01-01 00:00:00')`, CoverableTypeSubscription, id); err != nil {
		t.Fatal(err)
	}
	coversBefore := 0
	if err := m.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM covers`).Scan(&coversBefore); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteSubscriptionRecord(ctx, id); err != nil {
		t.Fatalf("DeleteSubscriptionRecord 失败: %v", err)
	}
	var count int
	if err := m.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM subscriptions WHERE id = ?`, id).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Errorf("subscriptions 行未删除: %d", count)
	}
	if err := m.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM subscription_videos WHERE subscription_id = ?`, id).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Errorf("subscription_videos 未清理: %d", count)
	}
	if err := m.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM coverables WHERE coverable_type = ? AND coverable_id = ?`,
		CoverableTypeSubscription, id).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Errorf("coverables 未清理: %d", count)
	}
	var coversAfter int
	if err := m.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM covers`).Scan(&coversAfter); err != nil {
		t.Fatal(err)
	}
	if coversAfter != coversBefore {
		t.Errorf("covers 本体被误删: before=%d after=%d", coversBefore, coversAfter)
	}
}
