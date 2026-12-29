package testfixture

import (
	"database/sql"
	"fmt"
)

// seedVideoParts 写入 255 条分 P，返回 special 视频到其首分 P cid 的映射。
func seedVideoParts(tx *sql.Tx, mv *mainVideos) (map[int64]int64, error) {
	seeds := specialPartSeeds()
	for i, vid := range []int64{vFav2, vFav3, vFav4, vFav5, vFav6} {
		cid := int64(51000000002) + int64(i)
		seeds = append(seeds, partSeed{
			int64(60101 + i), vid, cid, 1, "合成收藏分P", 60,
			"2026-12-24 17:20:04", "2026-12-24 17:20:04", "", "", "", "",
		})
	}
	for i, vid := range []int64{vSub3B, vSub3C, vSub3D, vSub3E, vSub3F, vSub3G, vSub3H} {
		cid := int64(51000000010) + int64(i)
		seeds = append(seeds, partSeed{
			int64(60110 + i), vid, cid, 1, "合成订阅分P", 40,
			"2026-12-17 18:20:18", "2026-12-17 18:20:18", "", "", "", "",
		})
	}
	seeds = append(seeds,
		partSeed{60120, vShared, 51000000020, 1, "合成共享分P", 45, "2026-12-17 18:20:18", "2026-12-17 18:20:18", "", "", "", ""},
		partSeed{60121, vUnresolved, 51000000021, 1, "合成表情分P", 30, "2026-12-16 18:20:00", "2026-12-16 18:20:00", "", "", "", ""},
	)
	for i := 0; len(seeds) < syntheticVideoPartCount && i < len(mv.filler); i++ {
		vid := mv.filler[i]
		for page := int64(1); page <= 2 && len(seeds) < syntheticVideoPartCount; page++ {
			idx := int64(len(seeds))
			seeds = append(seeds, partSeed{
				id: int64(61000) + idx, videoID: vid, cid: int64(62000000000) + idx, page: page,
				part: fmt.Sprintf("P%d", page), duration: int64(20 + idx%60),
				createdAt: "2025-06-01 00:00:00", updatedAt: "2025-06-01 00:00:00",
			})
		}
	}
	if len(seeds) != syntheticVideoPartCount {
		return nil, fmt.Errorf("video_parts 夹具行数 = %d, want %d", len(seeds), syntheticVideoPartCount)
	}
	cids := make(map[int64]int64, len(seeds))
	for _, s := range seeds {
		var danmakuAt, videoDownloaded any
		if s.danmakuAt != "" {
			danmakuAt = s.danmakuAt
		}
		if s.videoDownloaded != "" {
			videoDownloaded = s.videoDownloaded
		}
		if err := mustExec(tx, `INSERT INTO video_parts
			(id, video_id, cid, page, "from", part, duration, vid, weblink, width, height, rotate,
			 first_frame, created_at, updated_at, danmaku_downloaded_at, video_download_path,
			 video_downloaded_at, mobile_download_path)
			VALUES (?, ?, ?, ?, 'vupload', ?, ?, '', '', 0, 0, 0, '', ?, ?, ?, ?, ?, ?)`,
			s.id, s.videoID, s.cid, s.page, s.part, s.duration, s.createdAt, s.updatedAt,
			danmakuAt, nullableText(s.videoPath), videoDownloaded, nullableText(s.mobilePath)); err != nil {
			return nil, err
		}
		cids[s.videoID] = s.cid
	}
	return cids, nil
}

func nullableText(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// seedCoversAndCoverables 为 200 个视频与 40 个收藏夹写入合成封面与关联。
func seedCoversAndCoverables(tx *sql.Tx, mv *mainVideos) error {
	type coverSeed struct {
		id      int64
		typ     string
		path    string
		coverBy string
		modelID int64
	}
	special := map[int64]struct {
		coverID int64
		path    string
	}{
		vDemo:     {29031, "images/af0a8edc0a8197e8f720e66739ec7f721c1c9c3f.webp"},
		vRedstone: {29257, "images/6b9f4ec575f624362de55d302637e4090d7cce5f.webp"},
		vFavTop:   {29002, "images/e4a0c9fca6b169db826cf64e6491ebb59f9279cd.webp"},
	}
	var covers []coverSeed
	for i, vid := range mv.filler {
		covers = append(covers, coverSeed{int64(41000 + i), "video", fmt.Sprintf("images/syn-video-%d.webp", vid), coverableVideo, vid})
	}
	// 特殊视频使用固定封面 ID/路径（测试断言）。
	for _, vid := range []int64{vDemo, vRedstone, vFavTop} {
		s := special[vid]
		covers = append(covers, coverSeed{s.coverID, "video", s.path, coverableVideo, vid})
	}
	// 其余特殊视频（非 filler / 非固定 3 个）按固定顺序使用合成 ID（保证夹具确定性）。
	synthCoverID := int64(42000)
	for _, s := range append(specialVideoSeeds(), sub3VideoSeeds()...) {
		if _, ok := special[s.id]; ok {
			continue
		}
		covers = append(covers, coverSeed{synthCoverID, "video", fmt.Sprintf("images/syn-video-%d.webp", s.id), coverableVideo, s.id})
		synthCoverID++
	}
	favs := favoriteSeeds()
	favSpecial := map[int64]struct {
		coverID int64
		path    string
	}{
		favDefault: {29000, "images/85a846eca6c7e9deafc02eb9c1460459776f1d93.webp"},
		favAnime2:  {29001, "images/135fb13fdf6b6d694de75e0e26ca65fcccb646b9.webp"},
	}
	favCoverID := int64(43000)
	for i, f := range favs {
		if i >= 40 {
			break // 仅前 40 个收藏夹挂封面（coverables 共 240 行）
		}
		if s, ok := favSpecial[f.id]; ok {
			covers = append(covers, coverSeed{s.coverID, "favorite", s.path, coverableFavoriteList, f.id})
			continue
		}
		covers = append(covers, coverSeed{favCoverID, "favorite", fmt.Sprintf("images/syn-fav-%d.webp", f.id), coverableFavoriteList, f.id})
		favCoverID++
	}
	if len(covers) != syntheticCoverCount {
		return fmt.Errorf("covers 夹具行数 = %d, want %d", len(covers), syntheticCoverCount)
	}
	for _, c := range covers {
		filename := c.path
		if idx := len("images/"); len(filename) > idx {
			filename = filename[idx:]
		}
		if err := mustExec(tx, `INSERT INTO covers (id, type, url, filename, path, mime_type, size, width, height, created_at)
			VALUES (?, ?, ?, ?, ?, 'image/webp', 1024, 640, 360, '2026-01-01 00:00:00')`,
			c.id, c.typ, fmt.Sprintf("http://example.invalid/img/%s", filename), filename, c.path); err != nil {
			return err
		}
		if err := mustExec(tx, `INSERT INTO coverables (cover_id, coverable_type, coverable_id, created_at, updated_at)
			VALUES (?, ?, ?, '2026-01-01 00:00:00', '2026-01-01 00:00:00')`,
			c.id, c.coverBy, c.modelID); err != nil {
			return err
		}
	}
	return nil
}

// seedFavoriteVideoLinks 写入 89 条 favorite_list_videos（124416686 固定 6 条）。
func seedFavoriteVideoLinks(tx *sql.Tx, mv *mainVideos) error {
	type link struct {
		favID   int64
		videoID int64
		ts      string
	}
	links := []link{
		{favDefault, vFavTop, "2026-12-24 17:15:16"},
		{favDefault, vFav2, "2026-12-24 02:51:31"},
		{favDefault, vFav3, "2026-12-23 11:59:34"},
		{favDefault, vFav4, "2026-12-22 19:32:07"},
		{favDefault, vFav5, "2026-11-04 11:54:08"},
		{favDefault, vFav6, "2026-09-15 20:25:24"},
		{favAnime2, vDemo, "2026-03-05 01:59:25"},
		{favCourse, vRedstone, "2026-03-09 10:25:12"},
	}
	favs := favoriteSeeds()
	used := make(map[[2]int64]bool, len(links))
	for _, l := range links {
		used[[2]int64{l.favID, l.videoID}] = true
	}
	idx := 0
	for _, f := range favs {
		if f.id == favDefault {
			continue // 124416686 必须恰好 6 条
		}
		for _, vid := range mv.filler {
			if len(links) >= syntheticFavoriteLinks {
				break
			}
			key := [2]int64{f.id, vid}
			if used[key] {
				continue
			}
			used[key] = true
			links = append(links, link{f.id, vid, "2026-06-01 00:00:00"})
			idx++
			if idx%3 == 0 {
				break
			}
		}
		if len(links) >= syntheticFavoriteLinks {
			break
		}
	}
	if len(links) != syntheticFavoriteLinks {
		return fmt.Errorf("favorite_list_videos 夹具行数 = %d, want %d", len(links), syntheticFavoriteLinks)
	}
	for _, l := range links {
		if err := mustExec(tx, `INSERT INTO favorite_list_videos (favorite_list_id, video_id, created_at, updated_at)
			VALUES (?, ?, ?, ?)`, l.favID, l.videoID, l.ts, l.ts); err != nil {
			return err
		}
	}
	return nil
}

// seedSubscriptionVideoLinks 写入 96 条 subscription_videos（订阅 3 固定 9 条）。
func seedSubscriptionVideoLinks(tx *sql.Tx, mv *mainVideos) error {
	type link struct {
		subID   int64
		videoID int64
		bvid    string
	}
	bvidByID := func(id int64) string {
		return fmt.Sprintf("BV1SYN%013d", id%10000000000000)
	}
	sub3Videos := []int64{vSub3, vShared, vSub3B, vSub3C, vSub3D, vSub3E, vSub3F, vSub3G, vSub3H}
	links := make([]link, 0, syntheticSubscriptionLinks)
	used := make(map[[2]int64]bool, syntheticSubscriptionLinks)
	for _, vid := range sub3Videos {
		links = append(links, link{subTarget, vid, bvidByID(vid)})
		used[[2]int64{subTarget, vid}] = true
	}
	for id := int64(1); len(links) < syntheticSubscriptionLinks; id++ {
		if id == subTarget || id == 1 {
			continue // 订阅 3 固定 9 条；订阅 1 必须为空（测试断言 videos=[]）
		}
		for i, vid := range mv.filler {
			if len(links) >= syntheticSubscriptionLinks {
				break
			}
			if (i+int(id))%4 != 0 {
				continue
			}
			key := [2]int64{id, vid}
			if used[key] {
				continue
			}
			used[key] = true
			links = append(links, link{id, vid, bvidByID(vid)})
		}
		if id > syntheticSubscriptionCount {
			break
		}
	}
	if len(links) != syntheticSubscriptionLinks {
		return fmt.Errorf("subscription_videos 夹具行数 = %d, want %d", len(links), syntheticSubscriptionLinks)
	}
	for _, l := range links {
		if err := mustExec(tx, `INSERT INTO subscription_videos (subscription_id, video_id, bvid, created_at, updated_at)
			VALUES (?, ?, ?, '2026-12-01 00:00:00', '2026-12-01 00:00:00')`, l.subID, l.videoID, l.bvid); err != nil {
			return err
		}
	}
	return nil
}

// seedDanmakuFiles 写入 249 条 danmaku_files，聚合 count 恰为 21849。
func seedDanmakuFiles(tx *sql.Tx, mv *mainVideos, cids map[int64]int64) error {
	type fileSeed struct {
		cid       int64
		videoID   int64
		count     int64
		path      string
		updatedAt string
	}
	favCID := cids[vFavTop]
	if favCID == 0 {
		favCID = 51000000001
	}
	files := []fileSeed{
		{36421501489, vDemo, 131, "danmaku/36421501489.json.gz", "2026-12-22 05:07:59"},
		{36421501881, vDemo, 0, "danmaku/36421501881.json.gz", "2026-12-22 05:08:00"},
		{favCID, vFavTop, 106, fmt.Sprintf("danmaku/%d.json.gz", favCID), "2026-12-24 18:00:00"},
		{44498488799, vSub3, 3, "danmaku/44498488799.json.gz", "2026-12-23 17:11:22"},
	}
	rest := syntheticDanmakuFileCount - len(files)
	remaining := int64(syntheticDanmakuTotal - 131 - 106 - 3) // 21609
	base := remaining / int64(rest)
	extra := int(remaining % int64(rest))
	for i := 0; i < rest; i++ {
		count := base
		if i < extra {
			count++
		}
		cid := int64(52000000001) + int64(i)
		files = append(files, fileSeed{
			cid: cid, videoID: mv.filler[i%len(mv.filler)], count: count,
			path: fmt.Sprintf("danmaku/%d.json.gz", cid), updatedAt: "2026-12-20 00:00:00",
		})
	}
	if len(files) != syntheticDanmakuFileCount {
		return fmt.Errorf("danmaku_files 夹具行数 = %d, want %d", len(files), syntheticDanmakuFileCount)
	}
	var sum int64
	for _, f := range files {
		sum += f.count
		if err := mustExec(tx, `INSERT INTO danmaku_files (cid, video_id, count, path, updated_at) VALUES (?, ?, ?, ?, ?)`,
			f.cid, f.videoID, f.count, f.path, f.updatedAt); err != nil {
			return err
		}
	}
	if sum != syntheticDanmakuTotal {
		return fmt.Errorf("danmaku_files count 合计 = %d, want %d", sum, syntheticDanmakuTotal)
	}
	return nil
}

// seedDownloadQueue 写入 104 条合成下载队列记录（含 2 条 failed，供统计断言）。
func seedDownloadQueue(tx *sql.Tx, mv *mainVideos) error {
	all := append(append([]int64{}, mv.filler...), vDemo, vRedstone, vFavTop)
	for i := 0; i < syntheticDownloadQueueRows; i++ {
		status := "done"
		var errMsg, completedAt any
		if i < 2 {
			status = "failed"
			errMsg = "合成失败"
		} else {
			completedAt = "2026-12-01 00:00:00"
		}
		vid := all[i%len(all)]
		if err := mustExec(tx, `INSERT INTO download_queue
			(type, video_id, video_part_id, status, priority, error_msg, scheduled_at, completed_at,
			 created_at, updated_at, unique_key, retry_count)
			VALUES ('video', ?, NULL, ?, ?, ?, '2026-12-01 00:00:00', ?, '2026-12-01 00:00:00', '2026-12-01 00:00:00', ?, 0)`,
			vid, status, i%10, errMsg, completedAt, fmt.Sprintf("fixture:%s:%03d", status, i)); err != nil {
			return err
		}
	}
	return nil
}
