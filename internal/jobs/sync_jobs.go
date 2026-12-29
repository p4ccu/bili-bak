package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/bilibili"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

func (d *Deps) handleUpdateFavList(ctx context.Context, _ *queue.Job) error {
	if d.Bilibili == nil {
		return errors.New("jobs: Bilibili 客户端未初始化")
	}
	folders, err := d.Bilibili.GetCreatedFavLists(ctx)
	if err != nil {
		if bilibili.IsCookieExpired(err) {
			d.triggerCookieExpired(ctx)
		}
		return err
	}
	st := newJobStore(d.DB)
	now := st.nowLocalAt(d.now())
	for _, f := range folders {
		var oldCover sql.NullString
		var covered int
		_ = d.DB.MainRead().QueryRowContext(ctx, `SELECT cover FROM favorite_lists WHERE id = ?`, f.ID).Scan(&oldCover)
		_ = d.DB.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM coverables WHERE coverable_type = ? AND coverable_id = ?`, storage.CoverableTypeFavoriteList, f.ID).Scan(&covered)
		if err := st.upsertFavoriteList(ctx, f, now); err != nil {
			return err
		}
		if covered == 0 && f.Cover != "" && (!oldCover.Valid || oldCover.String != f.Cover) {
			_, _ = d.enqueue(ctx, queue.EnqueueRequest{
				Queue: queue.QueueDefault, JobType: queue.JobDownloadCoverImage,
				Payload: downloadCoverPayload{URL: f.Cover, Type: "favorite", ModelType: "favorite", ModelID: f.ID},
			})
		}
	}
	return nil
}

func (d *Deps) handleUpdateFavVideos(ctx context.Context, job *queue.Job) error {
	if d.Bilibili == nil {
		return errors.New("jobs: Bilibili 客户端未初始化")
	}
	params, err := decodePayloadMap(job)
	if err != nil {
		return err
	}
	favID := payloadInt64(params, "fav", "fav_id", "favorite_list_id")
	page := int(payloadInt64(params, "page", "fav_page"))
	if favID <= 0 {
		rows, err := d.DB.MainRead().QueryContext(ctx, `SELECT id FROM favorite_lists ORDER BY sort_order ASC, id DESC`)
		if err != nil {
			return err
		}
		ids := make([]int64, 0)
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		_ = rows.Close()
		for _, id := range ids {
			if err := d.syncFavoriteVideos(ctx, id, page); err != nil {
				return err
			}
		}
		return nil
	}
	return d.syncFavoriteVideos(ctx, favID, page)
}

func (d *Deps) syncFavoriteVideos(ctx context.Context, favID int64, page int) error {
	st := newJobStore(d.DB)
	nowTime := d.now()
	now := st.nowLocalAt(nowTime)
	resp, err := d.Bilibili.GetFavResourceList(ctx, favID, page)
	if err != nil {
		if bilibili.IsCookieExpired(err) {
			d.triggerCookieExpired(ctx)
		}
		return err
	}
	if resp == nil {
		return nil
	}
	if len(resp.Medias) == 0 {
		if page <= 1 {
			var mediaCount int64
			_ = d.DB.MainRead().QueryRowContext(ctx, `SELECT media_count FROM favorite_lists WHERE id = ?`, favID).Scan(&mediaCount)
			if mediaCount == 0 {
				_, _ = d.DB.MainWrite().ExecContext(ctx, `DELETE FROM favorite_list_videos WHERE favorite_list_id = ?`, favID)
			}
		}
		return nil
	}
	remoteIDs := make(map[int64]struct{}, len(resp.Medias))
	for _, media := range resp.Medias {
		if media.ID == 0 {
			continue
		}
		remoteIDs[media.ID] = struct{}{}
		if err := d.syncFavoriteVideoItem(ctx, st, favID, media, nowTime, now); err != nil {
			return err
		}
	}
	// page<=0 表示完整抓取全部页；page>0 时按 fav_synced_pages 跟踪，仅在所有页完成后清理。
	if page <= 0 {
		d.detachFavoriteRemoved(ctx, favID, remoteIDs)
		return nil
	}
	d.trackFavoriteSyncPage(ctx, favID, page, remoteIDs)
	return nil
}

func (d *Deps) detachFavoriteRemoved(ctx context.Context, favID int64, remoteIDs map[int64]struct{}) {
	rows, err := d.DB.MainRead().QueryContext(ctx, `SELECT video_id FROM favorite_list_videos WHERE favorite_list_id = ?`, favID)
	if err != nil {
		return
	}
	localIDs := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err == nil {
			localIDs = append(localIDs, id)
		}
	}
	if err := rows.Err(); err != nil {
		d.logWarn("jobs: 读取收藏夹视频失败", "error", err)
	}
	_ = rows.Close()
	for _, id := range localIDs {
		if _, ok := remoteIDs[id]; ok {
			continue
		}
		_, _ = d.DB.MainWrite().ExecContext(ctx, `DELETE FROM favorite_list_videos WHERE favorite_list_id = ? AND video_id = ?`, favID, id)
	}
}

func (d *Deps) trackFavoriteSyncPage(ctx context.Context, favID int64, page int, pageRemoteIDs map[int64]struct{}) {
	if d.Cache == nil {
		return
	}
	pagesKey := fmt.Sprintf("fav_synced_pages:%d", favID)
	saveKey := fmt.Sprintf("favorite_video_saving:%d", favID)
	pages := make([]int, 0)
	if ok, _ := d.Cache.GetJSON(ctx, pagesKey, &pages); !ok {
		pages = make([]int, 0)
	}
	seenPage := false
	for _, p := range pages {
		if p == page {
			seenPage = true
			break
		}
	}
	if !seenPage {
		pages = append(pages, page)
	}
	_ = d.Cache.SetJSON(ctx, pagesKey, pages, 24*time.Hour)
	merged := make([]int64, 0)
	if ok, _ := d.Cache.GetJSON(ctx, saveKey, &merged); !ok {
		merged = make([]int64, 0)
	}
	seen := make(map[int64]struct{}, len(merged)+len(pageRemoteIDs))
	for _, id := range merged {
		seen[id] = struct{}{}
	}
	for id := range pageRemoteIDs {
		if _, ok := seen[id]; !ok {
			merged = append(merged, id)
			seen[id] = struct{}{}
		}
	}
	_ = d.Cache.SetJSON(ctx, saveKey, merged, 24*time.Hour)
	var mediaCount int64
	_ = d.DB.MainRead().QueryRowContext(ctx, `SELECT media_count FROM favorite_lists WHERE id = ?`, favID).Scan(&mediaCount)
	expected := int((mediaCount + 39) / 40)
	if expected < 1 {
		expected = 1
	}
	if len(pages) < expected {
		return
	}
	remote := make(map[int64]struct{}, len(merged))
	for _, id := range merged {
		remote[id] = struct{}{}
	}
	d.detachFavoriteRemoved(ctx, favID, remote)
	_ = d.Cache.Delete(ctx, pagesKey)
	_ = d.Cache.Delete(ctx, saveKey)
}

func (d *Deps) syncFavoriteVideoItem(ctx context.Context, st *jobStore, favID int64, media bilibili.FavMedia, nowTime time.Time, now string) error {
	remoteInvalid := media.Attr > 0 || media.Title == "已失效视频"
	existing, exists, err := st.getVideoState(ctx, media.ID)
	if err != nil {
		return err
	}
	if exists {
		if !existing.DeletedAt.Null {
			return nil
		}
		if existing.Invalid > 0 && remoteInvalid {
			return nil
		}
		if (existing.VideoDownloadedNum > 0 || existing.AudioDownloadedNum > 0) && remoteInvalid {
			return nil
		}
	}
	frozen := 0
	if exists && remoteInvalid && (existing.VideoDownloadedNum > 0 || existing.AudioDownloadedNum > 0) {
		frozen = 1
	}
	title, cover, intro := media.Title, media.Cover, media.Intro
	if frozen == 1 && exists {
		title, cover, intro = existing.Title, existing.Cover, existing.Intro
	}
	if strings.TrimSpace(cover) == "" && exists {
		cover = existing.Cover
	}
	bvid := media.BVid
	if bvid == "" {
		bvid = media.BvID
	}
	// 分 P 数量变化（旧版 VideoPartUpdate 监听器负责刷新分 P 并触发下载/弹幕）
	pageChanged := exists && media.Page > 0 && int64(media.Page) != existing.Page
	invalid := 0
	if remoteInvalid {
		invalid = 1
	}
	pubtime := formatUnixLocal(media.Pubtime)
	if pubtime == "" {
		if exists && strings.TrimSpace(rawString(existing.Pubtime)) != "" {
			pubtime = rawString(existing.Pubtime)
		} else {
			pubtime = now
		}
	}
	pageNum := int64(media.Page)
	if pageNum <= 0 && exists {
		pageNum = existing.Page
	}
	if pageNum <= 0 {
		pageNum = 1
	}
	typ := int64(media.Type)
	if typ <= 0 {
		if exists && existing.Type > 0 {
			typ = existing.Type
		} else {
			typ = 2
		}
	}
	var favTime any
	if media.FavTime > 0 {
		favTime = formatUnixLocal(media.FavTime)
	} else if exists {
		favTime = rawString(existing.FavTime)
	}
	var upperID any
	if media.Upper != nil && media.Upper.Mid > 0 {
		upperID = media.Upper.Mid
	} else if exists && existing.UpperID.Valid {
		upperID = existing.UpperID.Int64
	}
	fields := map[string]any{
		"link": media.Link, "title": title, "intro": intro, "cover": cover, "bvid": bvid,
		"pubtime": pubtime, "duration": media.Duration, "attr": media.Attr,
		"invalid": invalid, "frozen": frozen, "page": pageNum, "fav_time": favTime,
		"upper_id": upperID, "type": typ,
	}
	hasView := media.CntInfo != nil
	var view int64
	if hasView {
		view = media.CntInfo.Play
	}
	var existingView int64
	if exists {
		existingView = existing.View
	}
	applyVideoViewField(fields, hasView, view, exists, existingView)
	created, err := st.saveVideo(ctx, media.ID, fields, now)
	if err != nil {
		return err
	}
	if invalid == 0 && cover != "" {
		d.enqueueVideoCoverIfNeeded(ctx, media.ID, cover)
	}
	pivotTime := formatUnixLocal(media.FavTime)
	if pivotTime == "" {
		pivotTime = now
	}
	if err := st.attachFavoriteVideo(ctx, favID, media.ID, pivotTime); err != nil {
		return err
	}
	if media.Upper != nil && media.Upper.Mid > 0 {
		if err := st.upsertUpper(ctx, media.Upper.Mid, media.Upper.Name, media.Upper.Face, now); err != nil {
			return err
		}
		if strings.TrimSpace(media.Upper.Face) != "" && !d.upperAvatarCovered(ctx, media.Upper.Mid) {
			_, _ = d.enqueue(ctx, queue.EnqueueRequest{
				Queue: queue.QueueDefault, JobType: queue.JobDownloadCoverImage,
				Payload: downloadCoverPayload{URL: media.Upper.Face, Type: "avatar", ModelType: "upper", ModelID: media.Upper.Mid},
			})
		}
	}
	if created && invalid == 0 {
		_, _ = d.enqueue(ctx, queue.EnqueueRequest{
			Queue: queue.QueueComments, JobType: queue.JobDownloadComments,
			Payload: downloadCommentsPayload{VideoID: media.ID, Limit: nil, Sleep: 3, QueueName: queue.QueueComments},
		})
	}
	// 新视频 / 分 P 数变化：拉取分 P（随后由 enqueuePartFollowUps 入队下载与弹幕）。
	// 旧版由 VideoUpdated → VideoPartUpdate 监听器完成；收藏夹同步此前从未派发，导致无分 P、永不下载。
	if invalid == 0 && (created || pageChanged) {
		d.enqueuePullVideoInfo(ctx, bvid, media.ID)
	}
	return nil
}

func (d *Deps) handleFixInvalidFavVideos(ctx context.Context, job *queue.Job) error {
	if d.Bilibili == nil {
		return errors.New("jobs: Bilibili 客户端未初始化")
	}
	params, err := decodePayloadMap(job)
	if err != nil {
		return err
	}
	favID := payloadInt64(params, "fav", "fav_id", "favorite_list_id")
	page := int(payloadInt64(params, "page", "fav_page"))
	if page <= 0 {
		// 限制为单页；旧版 SyncMedia 按页派发 Job，单 Job 拉全部页会并发打爆 fav/resource/list。
		page = 1
	}
	st := newJobStore(d.DB)
	now := st.nowLocalAt(d.now())
	process := func(id int64) error {
		resp, err := d.Bilibili.GetFavResourceList(ctx, id, page)
		if err != nil {
			return err
		}
		if resp == nil {
			return nil
		}
		for _, media := range resp.Medias {
			if media.ID == 0 || media.Attr > 0 || media.Title == "已失效视频" {
				continue
			}
			if strings.Contains(media.Cover, "be27fd62c99036dce67efface486fb0a88ffed06") {
				continue
			}
			existing, exists, err := st.getVideoState(ctx, media.ID)
			if err != nil || !exists || !existing.DeletedAt.Null {
				continue
			}
			cover := media.Cover
			if cover == "" {
				cover = existing.Cover
			}
			if _, err := st.saveVideo(ctx, media.ID, map[string]any{
				"title": media.Title, "cover": cover, "invalid": 0,
			}, now); err != nil {
				return err
			}
			if cover != "" {
				d.enqueueVideoCoverIfNeeded(ctx, media.ID, cover)
			}
		}
		return nil
	}
	if favID > 0 {
		return process(favID)
	}
	rows, err := d.DB.MainRead().QueryContext(ctx, `SELECT id FROM favorite_lists ORDER BY sort_order ASC, id DESC`)
	if err != nil {
		return err
	}
	ids := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	for _, id := range ids {
		if err := process(id); err != nil {
			return err
		}
	}
	return nil
}

func (d *Deps) handlePullVideoInfo(ctx context.Context, job *queue.Job) error {
	if d.Bilibili == nil {
		return errors.New("jobs: Bilibili 客户端未初始化")
	}
	params, err := decodePayloadMap(job)
	if err != nil {
		return err
	}
	bvid := payloadString(params, "bvid")
	videoID := payloadInt64(params, "video_id", "id")
	st := newJobStore(d.DB)
	var existing *videoState
	if videoID > 0 {
		existing, _, err = st.getVideoState(ctx, videoID)
		if err != nil {
			return err
		}
		if bvid == "" && existing != nil {
			bvid = existing.Bvid
		}
	}
	if bvid == "" {
		return nil
	}
	if existing == nil {
		existing, _, err = st.getVideoStateByBVID(ctx, bvid)
		if err != nil {
			return err
		}
	}
	info, err := d.Bilibili.GetVideoInfo(ctx, bvid)
	if err != nil {
		if bilibili.IsVideoStatusError(err) || bilibili.IsAPIErrorCode(err, -404) || bilibili.IsAPIErrorCode(err, -403) || bilibili.IsAPIErrorCode(err, 62002) || bilibili.IsAPIErrorCode(err, 62004) || bilibili.IsAPIErrorCode(err, 62012) {
			return d.markVideoInvalid(ctx, st, existing)
		}
		if bilibili.IsCookieExpired(err) {
			d.triggerCookieExpired(ctx)
		}
		return err
	}
	if info == nil {
		return nil
	}
	nowTime := d.now()
	now := st.nowLocalAt(nowTime)
	id := info.Aid
	if id == 0 && existing != nil {
		id = existing.ID
	}
	if id == 0 {
		return errors.New("jobs: pull_video_info 响应缺少 aid")
	}
	invalid := int64(0)
	if info.State != 0 {
		invalid = 1
	}
	var statView int64
	if info.Stat != nil {
		statView = info.Stat.View
	}
	pageCount := int64(info.Videos)
	if pageCount <= 0 {
		pageCount = int64(len(info.Pages))
	}
	if pageCount <= 0 && existing != nil {
		pageCount = existing.Page
	}
	if pageCount <= 0 {
		pageCount = 1
	}
	var upperID any
	if info.Owner != nil && info.Owner.Mid > 0 {
		upperID = info.Owner.Mid
	} else if existing != nil && existing.UpperID.Valid {
		upperID = existing.UpperID.Int64
	}
	link := ""
	if existing != nil {
		link = existing.Link
	}
	if link == "" && info.Bvid != "" {
		link = "https://www.bilibili.com/video/" + info.Bvid
	}
	pubtime := formatUnixLocal(info.Pubdate)
	if pubtime == "" {
		pubtime = now
	}
	cover := info.Pic
	if strings.TrimSpace(cover) == "" && existing != nil {
		cover = existing.Cover
	}
	fields := map[string]any{
		"link": link, "title": info.Title, "intro": info.Desc, "cover": cover, "bvid": info.Bvid,
		"pubtime": pubtime, "duration": info.Duration, "invalid": invalid, "frozen": 0,
		"page": pageCount, "upper_id": upperID,
	}
	hasView := info.Stat != nil
	var existingView int64
	if existing != nil {
		existingView = existing.View
	}
	applyVideoViewField(fields, hasView, statView, existing != nil, existingView)
	if _, err := st.saveVideo(ctx, id, fields, now); err != nil {
		return err
	}
	if info.Owner != nil && info.Owner.Mid > 0 {
		if err := st.upsertUpper(ctx, info.Owner.Mid, info.Owner.Name, info.Owner.Face, now); err != nil {
			return err
		}
		if strings.TrimSpace(info.Owner.Face) != "" {
			var covered int
			_ = d.DB.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM coverables WHERE coverable_type = ? AND coverable_id = ?`, storage.CoverableTypeUpper, info.Owner.Mid).Scan(&covered)
			if covered == 0 {
				_, _ = d.enqueue(ctx, queue.EnqueueRequest{
					Queue: queue.QueueDefault, JobType: queue.JobDownloadCoverImage,
					Payload: downloadCoverPayload{URL: info.Owner.Face, Type: "avatar", ModelType: "upper", ModelID: info.Owner.Mid},
				})
			}
		}
	}
	parts := info.Pages
	if len(parts) == 0 {
		parts, _ = d.Bilibili.GetVideoParts(ctx, bvid)
	}
	for _, part := range parts {
		if err := st.upsertVideoPart(ctx, id, part, now); err != nil {
			return err
		}
	}
	// 分 P 创建/更新后按旧版 VideoPartUpdated 语义入队下载检查与弹幕抓取
	if invalid == 0 {
		d.enqueuePartFollowUps(ctx, id, parts, nowTime)
	}
	if invalid == 0 && cover != "" {
		d.enqueueVideoCoverIfNeeded(ctx, id, cover)
	}
	return nil
}

func (d *Deps) markVideoInvalid(ctx context.Context, st *jobStore, existing *videoState) error {
	if existing == nil {
		return nil
	}
	frozenNew := int64(0)
	if existing.VideoDownloadedNum > 0 || existing.AudioDownloadedNum > 0 {
		frozenNew = 1
	}
	now := st.nowLocalAt(d.now())
	if _, err := st.saveVideo(ctx, existing.ID, map[string]any{
		"invalid": 1, "frozen": frozenNew,
	}, now); err != nil {
		return err
	}
	if existing.Frozen == 0 && frozenNew == 1 {
		if d.Notifier != nil {
			_, _ = d.Notifier.EnqueueVideoFrozen(ctx, existing.ID)
		}
	}
	return nil
}

func (d *Deps) handleUpdateSubscription(ctx context.Context, job *queue.Job) error {
	if d.Bilibili == nil {
		return errors.New("jobs: Bilibili 客户端未初始化")
	}
	params, err := decodePayloadMap(job)
	if err != nil {
		return err
	}
	subID := payloadInt64(params, "subscription_id", "id")
	pullAll := payloadBool(params, "pull_all", "pullAll")
	st := newJobStore(d.DB)
	sub, err := d.loadSubscription(ctx, subID)
	if err != nil {
		return err
	}
	if sub == nil {
		return nil
	}
	if d.Locks != nil {
		lock, ok, err := d.Locks.Acquire(ctx, queue.SubscriptionLockKey(subID), 20*time.Minute)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		defer func() { _, _ = lock.Release(context.WithoutCancel(ctx)) }()
	}
	nowTime := d.now()
	now := st.nowLocalAt(nowTime)
	switch sub.Type {
	case "up":
		if err := d.syncUpSubscription(ctx, st, sub, pullAll, now); err != nil {
			return err
		}
	case "favorite":
		if err := d.syncFavoriteSubscription(ctx, st, sub, pullAll, now); err != nil {
			return err
		}
	case "seasons", "series":
		if err := d.syncSeasonsOrSeriesSubscription(ctx, st, sub, pullAll, now); err != nil {
			return err
		}
	default:
		return nil
	}
	_, err = d.DB.MainWrite().ExecContext(ctx, `UPDATE subscriptions SET last_check_at = ?, updated_at = ? WHERE id = ?`, now, now, sub.ID)
	return err
}

type subscriptionState struct {
	ID          int64
	Type        string
	Mid         string
	ListID      sql.NullString
	Name        string
	Cover       string
	Description string
	Total       string
	MediaID     sql.NullString
}

func (d *Deps) loadSubscription(ctx context.Context, id int64) (*subscriptionState, error) {
	var s subscriptionState
	err := d.DB.MainRead().QueryRowContext(ctx,
		`SELECT id, type, mid, list_id, name, cover, description, total, media_id FROM subscriptions WHERE id = ?`, id).Scan(
		&s.ID, &s.Type, &s.Mid, &s.ListID, &s.Name, &s.Cover, &s.Description, &s.Total, &s.MediaID,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func parseIDString(s string) int64 {
	s = strings.TrimSpace(s)
	var n int64
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			break
		}
		n = n*10 + int64(s[i]-'0')
	}
	return n
}

func (d *Deps) enqueuePullVideoInfo(ctx context.Context, bvid string, videoID int64) {
	if strings.TrimSpace(bvid) == "" && videoID <= 0 {
		return
	}
	if strings.TrimSpace(bvid) != "" {
		_, _ = d.enqueue(ctx, queue.EnqueueRequest{
			Queue: queue.QueueDefault, JobType: queue.JobPullVideoInfo,
			Payload: pullVideoInfoPayload{BVID: bvid}, UniqueKey: "pull_video_info:bvid:" + bvid,
		})
		return
	}
	_, _ = d.enqueue(ctx, queue.EnqueueRequest{
		Queue: queue.QueueDefault, JobType: queue.JobPullVideoInfo,
		Payload: pullVideoInfoPayload{VideoID: videoID}, UniqueKey: "pull_video_info:video:" + strconv.FormatInt(videoID, 10),
	})
}

func (d *Deps) syncUpSubscription(ctx context.Context, st *jobStore, sub *subscriptionState, pullAll bool, now string) error {
	mid := parseIDString(sub.Mid)
	if mid <= 0 {
		return nil
	}
	card, err := d.Bilibili.GetUpperCard(ctx, mid)
	if err == nil && card != nil {
		_, _ = d.DB.MainWrite().ExecContext(ctx,
			`UPDATE subscriptions SET name = ?, cover = ?, description = ?, updated_at = ? WHERE id = ?`,
			card.Name, card.Face, card.Sign, now, sub.ID)
		_ = st.upsertUpper(ctx, mid, card.Name, card.Face, now)
	}
	offsetAid := int64(0)
	loaded := 0
	for {
		var page *bilibili.UpVideoCursorPage
		var lastErr error
		for attempt := 0; attempt < 3; attempt++ {
			page, lastErr = d.Bilibili.GetUpVideos(ctx, mid, offsetAid)
			if lastErr == nil {
				break
			}
			if bilibili.IsRiskControl(lastErr) || bilibili.IsCircuitOpen(lastErr) || bilibili.IsCookieExpired(lastErr) {
				if bilibili.IsCookieExpired(lastErr) {
					d.triggerCookieExpired(ctx)
				}
				return lastErr
			}
			if attempt < 2 {
				delay := time.Duration(1<<attempt) * time.Second
				if err := sleepContext(ctx, delay); err != nil {
					return err
				}
			}
		}
		if lastErr != nil {
			return lastErr
		}
		if page == nil || len(page.List) == 0 {
			break
		}
		for _, item := range page.List {
			id := item.Aid
			if id == 0 {
				id = parseIDString(item.Param)
			}
			if id == 0 {
				continue
			}
			existing, exists, err := st.getVideoState(ctx, id)
			if err != nil {
				return err
			}
			pub := formatUnixLocal(item.Pubdate)
			if pub == "" {
				pub = formatUnixLocal(item.PubTime)
			}
			if pub == "" {
				pub = formatUnixLocal(item.Ctime)
			}
			if pub == "" {
				pub = now
			}
			cover := item.Pic
			if cover == "" {
				cover = item.Cover
			}
			if strings.TrimSpace(cover) == "" && exists {
				cover = existing.Cover
			}
			hasView := item.Stat != nil
			var view int64
			if hasView {
				view = item.Stat.View
			}
			var existingView int64
			if exists {
				existingView = existing.View
			}
			fields := map[string]any{
				"link": "https://www.bilibili.com/video/" + item.BVid, "title": item.Title,
				"cover": cover, "bvid": item.BVid, "pubtime": pub, "duration": item.Duration,
				"upper_id": mid, "type": 2,
			}
			applyVideoViewField(fields, hasView, view, exists, existingView)
			if exists && !existing.DeletedAt.Null {
				fields["deleted_at"] = nil
			}
			if _, err := st.saveVideo(ctx, id, fields, now); err != nil {
				return err
			}
			if cover != "" {
				d.enqueueVideoCoverIfNeeded(ctx, id, cover)
			}
			if err := st.upsertSubscriptionVideo(ctx, sub.ID, id, item.BVid, now); err != nil {
				return err
			}
			if !exists {
				d.enqueuePullVideoInfo(ctx, item.BVid, id)
			}
		}
		loaded += len(page.List)
		if !pullAll || !page.HasNext || page.LastAid == nil {
			break
		}
		offsetAid = *page.LastAid
	}
	total := sub.Total
	if pullAll {
		total = fmt.Sprintf("%d", loaded)
	} else {
		var count int64
		_ = d.DB.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM subscription_videos WHERE subscription_id = ?`, sub.ID).Scan(&count)
		total = fmt.Sprintf("%d", count)
	}
	_, _ = d.DB.MainWrite().ExecContext(ctx, `UPDATE subscriptions SET total = ?, updated_at = ? WHERE id = ?`, total, now, sub.ID)
	return nil
}

func (d *Deps) syncFavoriteSubscription(ctx context.Context, st *jobStore, sub *subscriptionState, pullAll bool, now string) error {
	mediaID := parseIDString(sub.MediaID.String)
	if mediaID <= 0 {
		return nil
	}
	loaded := 0
	for page := 1; ; page++ {
		resp, err := d.Bilibili.GetFavResourceList(ctx, mediaID, page)
		if err != nil {
			return err
		}
		if resp == nil || len(resp.Medias) == 0 {
			break
		}
		for _, item := range resp.Medias {
			if item.ID == 0 {
				continue
			}
			existing, exists, err := st.getVideoState(ctx, item.ID)
			if err != nil {
				return err
			}
			pub := formatUnixLocal(item.Pubtime)
			if pub == "" {
				pub = now
			}
			cover := item.Cover
			if strings.TrimSpace(cover) == "" && exists {
				cover = existing.Cover
			}
			hasView := item.CntInfo != nil
			var view int64
			if hasView {
				view = item.CntInfo.Play
			}
			var existingView int64
			if exists {
				existingView = existing.View
			}
			var upperID any
			if item.Upper != nil && item.Upper.Mid > 0 {
				upperID = item.Upper.Mid
				_ = st.upsertUpper(ctx, item.Upper.Mid, item.Upper.Name, item.Upper.Face, now)
			}
			bvid := item.BVid
			if bvid == "" {
				bvid = item.BvID
			}
			fields := map[string]any{
				"link": item.Link, "title": item.Title, "intro": item.Intro, "cover": cover,
				"bvid": bvid, "pubtime": pub, "duration": item.Duration,
				"upper_id": upperID,
			}
			applyVideoViewField(fields, hasView, view, exists, existingView)
			if exists && !existing.DeletedAt.Null {
				fields["deleted_at"] = nil
			}
			if _, err := st.saveVideo(ctx, item.ID, fields, now); err != nil {
				return err
			}
			if cover != "" {
				d.enqueueVideoCoverIfNeeded(ctx, item.ID, cover)
			}
			if err := st.upsertSubscriptionVideo(ctx, sub.ID, item.ID, bvid, now); err != nil {
				return err
			}
			if !exists {
				d.enqueuePullVideoInfo(ctx, bvid, item.ID)
			}
		}
		loaded += len(resp.Medias)
		if !pullAll {
			break
		}
		if len(resp.Medias) < 20 {
			break
		}
		if err := sleepContext(ctx, time.Second); err != nil {
			return err
		}
	}
	total := sub.Total
	if pullAll {
		total = fmt.Sprintf("%d", loaded)
		_, _ = d.DB.MainWrite().ExecContext(ctx, `UPDATE subscriptions SET total = ?, updated_at = ? WHERE id = ?`, total, now, sub.ID)
	}
	return nil
}

func (d *Deps) syncSeasonsOrSeriesSubscription(ctx context.Context, st *jobStore, sub *subscriptionState, pullAll bool, now string) error {
	mid := parseIDString(sub.Mid)
	listID := parseIDString(sub.ListID.String)
	if mid <= 0 || listID <= 0 {
		return nil
	}
	if sub.Type == "series" {
		meta, err := d.Bilibili.GetSeriesMeta(ctx, listID)
		if err != nil && bilibili.IsAPIErrorCode(err, -404) {
			d.logWarn("jobs: 系列订阅不存在或为空，跳过", "subscription_id", sub.ID, "name", sub.Name, "mid", mid, "series_id", listID, "error", err)
			return nil
		}
		if err == nil && meta != nil {
			name := meta.Name
			if name == "" {
				name = meta.Title
			}
			_, _ = d.DB.MainWrite().ExecContext(ctx,
				`UPDATE subscriptions SET name = ?, description = ?, cover = ?, total = ?, updated_at = ? WHERE id = ?`,
				name, meta.Description, meta.Cover, fmt.Sprintf("%d", meta.Total), now, sub.ID)
		}
	}
	loaded := 0
	for page := 1; ; page++ {
		var archives []bilibili.ArchiveVideo
		if sub.Type == "seasons" {
			resp, err := d.Bilibili.GetSeasonsList(ctx, mid, listID, page)
			if err != nil {
				if bilibili.IsAPIErrorCode(err, -404) {
					if page == 1 {
						d.logWarn("jobs: 合集订阅不存在或为空，跳过", "subscription_id", sub.ID, "name", sub.Name, "mid", mid, "season_id", listID, "error", err)
					}
					break
				}
				if bilibili.IsCookieExpired(err) {
					d.triggerCookieExpired(ctx)
				}
				return err
			}
			if resp == nil || len(resp.Archives) == 0 {
				break
			}
			archives = resp.Archives
			if resp.Meta != nil {
				_, _ = d.DB.MainWrite().ExecContext(ctx,
					`UPDATE subscriptions SET name = ?, description = ?, cover = ?, total = ?, updated_at = ? WHERE id = ?`,
					resp.Meta.Name, resp.Meta.Description, resp.Meta.Cover, fmt.Sprintf("%d", resp.Meta.Total), now, sub.ID)
			}
		} else {
			resp, err := d.Bilibili.GetSeriesList(ctx, mid, listID, page)
			if err != nil {
				if bilibili.IsAPIErrorCode(err, -404) {
					if page == 1 {
						d.logWarn("jobs: 系列订阅不存在或为空，跳过", "subscription_id", sub.ID, "name", sub.Name, "mid", mid, "series_id", listID, "error", err)
					}
					break
				}
				if bilibili.IsCookieExpired(err) {
					d.triggerCookieExpired(ctx)
				}
				return err
			}
			if resp == nil || len(resp.Archives) == 0 {
				break
			}
			archives = resp.Archives
		}
		for _, item := range archives {
			if item.Aid == 0 {
				continue
			}
			existing, exists, err := st.getVideoState(ctx, item.Aid)
			if err != nil {
				return err
			}
			cover := item.Pic
			if cover == "" {
				cover = item.Cover
			}
			if strings.TrimSpace(cover) == "" && exists {
				cover = existing.Cover
			}
			pub := formatUnixLocal(item.Pubdate)
			if pub == "" {
				pub = formatUnixLocal(item.Ctime)
			}
			if pub == "" {
				pub = now
			}
			hasView := item.Stat != nil
			var view int64
			if hasView {
				view = item.Stat.View
			}
			var existingView int64
			if exists {
				existingView = existing.View
			}
			fields := map[string]any{
				"link": "https://www.bilibili.com/video/" + item.BVid, "title": item.Title,
				"intro": item.Description, "cover": cover, "bvid": item.BVid, "pubtime": pub,
				"duration": item.Duration, "upper_id": mid, "type": 2,
			}
			applyVideoViewField(fields, hasView, view, exists, existingView)
			if _, err := st.saveVideo(ctx, item.Aid, fields, now); err != nil {
				return err
			}
			if cover != "" {
				d.enqueueVideoCoverIfNeeded(ctx, item.Aid, cover)
			}
			if err := st.upsertSubscriptionVideo(ctx, sub.ID, item.Aid, item.BVid, now); err != nil {
				return err
			}
			if !exists {
				d.enqueuePullVideoInfo(ctx, item.BVid, item.Aid)
			}
		}
		loaded += len(archives)
		if !pullAll {
			break
		}
		total := parseIDString(sub.Total)
		if total > 0 && int64(loaded) >= total {
			break
		}
	}
	if sub.Type == "seasons" && loaded > 0 && sub.Cover == "" {
		// cover 可来自首条 archive.pic（由上面 fields 逻辑保存时未回写订阅封面）
	}
	return nil
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

var _ = storage.CoverableTypeVideo
