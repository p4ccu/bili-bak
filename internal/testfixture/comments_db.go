package testfixture

import (
	"database/sql"
	"fmt"
)

const (
	syntheticCommentCount     = 11808
	syntheticCommentUserCount = 9008
	syntheticEmoteCount       = 3000
)

// buildCommentsDB 生成确定性的纯合成评论库（comments.sqlite）。
func buildCommentsDB(path, schemaPath string) error {
	db, err := createSchemaDB(path, schemaPath)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := execAll(db, func(tx *sql.Tx) error {
		if err := seedEmotes(tx); err != nil {
			return err
		}
		if err := seedCommentUsers(tx); err != nil {
			return err
		}
		return seedComments(tx)
	}); err != nil {
		return fmt.Errorf("写入评论库合成夹具失败: %w", err)
	}
	return nil
}

func seedEmotes(tx *sql.Tx) error {
	type emote struct {
		id       int64
		hash     string
		filename string
		text     string
	}
	emotes := []emote{
		{4, "4e1b92b575a6457c000d44ed9c6dfdad", "4e1b92b575a6457c000d44ed9c6dfdad.png", "[doge]"},
		{8, "2196ed2de7f2df772bdd4119c1a68f8c", "2196ed2de7f2df772bdd4119c1a68f8c.png", "[笑哭]"},
		{21, "a8cf0993280b80720e6699c7616e0003", "a8cf0993280b80720e6699c7616e0003.png", "[藏狐]"},
		{163, "ff6a281836f9e3f466792ff34d196402", "ff6a281836f9e3f466792ff34d196402.gif", "[tv_点赞]"},
	}
	usedIDs := map[int64]bool{4: true, 8: true, 21: true, 163: true}
	for i := 0; len(emotes) < syntheticEmoteCount; i++ {
		id := int64(1000 + i)
		if usedIDs[id] {
			continue
		}
		usedIDs[id] = true
		hash := fmt.Sprintf("f%031x", i+1)
		emotes = append(emotes, emote{id, hash, hash + ".png", fmt.Sprintf("[合成表情%04d]", i+1)})
	}
	for _, e := range emotes {
		if err := mustExec(tx, `INSERT INTO emotes (id, url_hash, filename, text, created_at, updated_at)
			VALUES (?, ?, ?, ?, '2026-01-01 00:00:00', '2026-01-01 00:00:00')`,
			e.id, e.hash, e.filename, e.text); err != nil {
			return err
		}
	}
	if len(emotes) != syntheticEmoteCount {
		return fmt.Errorf("emotes 夹具行数 = %d, want %d", len(emotes), syntheticEmoteCount)
	}
	return nil
}

const (
	midOwner       int64 = 9961250
	midLegacy      int64 = 28774590
	midHeavy       int64 = 21166955
	fillerMidBase  int64 = 800000000000000
	fillerMidCount int   = syntheticCommentUserCount - 3
)

func fillerMid(idx int) int64 {
	if idx < 0 {
		idx = -idx
	}
	return fillerMidBase + int64(idx%fillerMidCount)
}

func seedCommentUsers(tx *sql.Tx) error {
	type user struct {
		mid    int64
		uname  string
		avatar string
	}
	users := []user{
		{midOwner, "番库计划", "/storage/avatars/dc5b59d1cdaa09b77afc3e14fc42170c.webp"},
		{midLegacy, "妙妙博物馆馆长塔拉辛", "/storage/avatars/28774590.webp"},
		{midHeavy, "合成用户21166955", "/storage/avatars/21166955.webp"},
	}
	for i := 0; i < fillerMidCount; i++ {
		mid := int64(fillerMidBase) + int64(i)
		users = append(users, user{mid, fmt.Sprintf("合成用户%05d", i+1), fmt.Sprintf("/storage/avatars/synthetic-%05d.webp", i+1)})
	}
	for _, u := range users {
		if err := mustExec(tx, `INSERT INTO comment_users (mid, uname, avatar, updated_at)
			VALUES (?, ?, ?, '2026-12-01 00:00:00')`, u.mid, u.uname, u.avatar); err != nil {
			return err
		}
	}
	if len(users) != syntheticCommentUserCount {
		return fmt.Errorf("comment_users 夹具行数 = %d, want %d", len(users), syntheticCommentUserCount)
	}
	return nil
}

type commentInserter struct {
	stmt     *sql.Stmt
	count    int
	nextRPID int64
	serial   int
}

func (c *commentInserter) add(videoID, rpid, mid int64, uname, avatar, content string,
	like, root, parent int64, ctime, created, updated, pictures, emotes string, isTop int64) error {
	if _, err := c.stmt.Exec(videoID, rpid, videoID, mid, uname, avatar, content, like, root, parent,
		ctime, created, updated, pictures, emotes, isTop); err != nil {
		return fmt.Errorf("插入合成评论失败 (rpid=%d): %w", rpid, err)
	}
	c.count++
	return nil
}

// filler 生成一条确定性合成评论并返回其 rpid。
func (c *commentInserter) filler(videoID, mid, like, root, parent int64) (int64, error) {
	rpid := c.nextRPID
	c.nextRPID++
	c.serial++
	ts := fmt.Sprintf("2026-02-%02d %02d:%02d:%02d",
		(c.serial%28)+1, c.serial%24, (c.serial/60)%60, c.serial%60)
	if err := c.add(videoID, rpid, mid, "", "", fmt.Sprintf("合成评论%d", c.serial),
		like, root, parent, ts, ts, ts, "[]", "[]", 0); err != nil {
		return 0, err
	}
	return rpid, nil
}

// addVideoBlock 为视频写入 roots 条顶层评论与 replies 条楼中楼回复。
func (c *commentInserter) addVideoBlock(videoID int64, roots, replies int) error {
	if roots <= 0 {
		return nil
	}
	rootIDs := make([]int64, 0, roots)
	for i := 0; i < roots; i++ {
		rpid, err := c.filler(videoID, fillerMid(i), int64(roots-i), 0, 0)
		if err != nil {
			return err
		}
		rootIDs = append(rootIDs, rpid)
	}
	for i := 0; i < replies; i++ {
		root := rootIDs[i%len(rootIDs)]
		if _, err := c.filler(videoID, fillerMid(i+1), int64(i), root, root); err != nil {
			return err
		}
	}
	return nil
}

func seedComments(tx *sql.Tx) error {
	stmt, err := tx.Prepare(`INSERT INTO comments
		(video_id, rpid, oid, mid, uname, avatar, content, "like", root, parent,
		 ctime, created_at, updated_at, pictures, emotes, is_top)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	c := &commentInserter{stmt: stmt, nextRPID: 700000000001}

	if err := seedDemoVideoComments(c); err != nil {
		return err
	}
	blocks := []struct {
		videoID int64
		roots   int
		replies int
	}{
		{vRedstone, 60, 60},
		{vComments, 11, 7},
		{vFavTop, 60, 60},
		{vSub3, 67, 6},
	}
	for _, b := range blocks {
		if err := c.addVideoBlock(b.videoID, b.roots, b.replies); err != nil {
			return err
		}
	}
	// 117795870344449 的特殊表情评论（未知表情 → 输出 []）+ 40 条填充评论。
	if err := c.add(vUnresolved, 327214647632, fillerMid(7), "", "", "合成表情评论[合成未知表情]",
		1, 0, 0, "2026-12-16 20:05:31", "2026-12-17 03:45:04", "2026-12-17 03:45:04",
		"[]", `["[合成未知表情]"]`, 0); err != nil {
		return err
	}
	if err := c.addVideoBlock(vUnresolved, 39, 1); err != nil {
		return err
	}
	// 其余 11316 条评论分摊到 100 个填充视频。
	const remainingComments = syntheticCommentCount - 120 - 120 - 18 - 41 - 73 - 120
	base, extra := remainingComments/100, remainingComments%100
	for i := 0; i < 100; i++ {
		n := base
		if i < extra {
			n++
		}
		roots := (n + 1) / 2
		if err := c.addVideoBlock(int64(118000000000001)+int64(i), roots, n-roots); err != nil {
			return err
		}
	}
	if c.count != syntheticCommentCount {
		return fmt.Errorf("comments 夹具行数 = %d, want %d", c.count, syntheticCommentCount)
	}
	return nil
}

func seedDemoVideoComments(c *commentInserter) error {
	const vid = vDemo
	const (
		legacyEmotesJSON = `{"[笑哭]":{"webp":"/storage/emotes/2196ed2de7f2df772bdd4119c1a68f8c.webp","raw":"/storage/emotes/2196ed2de7f2df772bdd4119c1a68f8c.png"}}`
		picturesJSON     = `[{"webp":"/storage/comments/42916c01df23a5a7a0d13bea51b28604.webp","raw":"/storage/comments/42916c01df23a5a7a0d13bea51b28604.jpg"}]`
	)
	// 置顶主评论 + 1 条回复（uname/avatar 行内为空，由 comment_users 回填）。
	if err := c.add(vid, 291963128961, midOwner, "", "", "合成置顶评论", 729, 0, 0,
		"2026-03-03 17:38:06", "2026-03-05 02:03:41", "2026-10-24 22:03:08", "[]", "[]", 1); err != nil {
		return err
	}
	if err := c.add(vid, 291963128962, midOwner, "", "", "合成置顶回复", 5, 291963128961, 291963128961,
		"2026-03-03 18:00:00", "2026-03-05 02:03:41", "2026-10-24 22:03:08", "[]", "[]", 0); err != nil {
		return err
	}
	// 热评（16 条楼中楼，预览前 5 条 like = 140/61/47/46/21）。
	const heavy = int64(292298474913)
	if err := c.add(vid, heavy, midHeavy, "", "", "合成热评", 659, 0, 0,
		"2026-03-07 00:05:23", "2026-03-07 03:48:42", "2026-10-24 22:03:36", "[]", "[]", 0); err != nil {
		return err
	}
	heavyReplyLikes := []int64{140, 61, 47, 46, 21, 20, 19, 18, 17, 16, 15, 14, 13, 12, 11, 10}
	for i, like := range heavyReplyLikes {
		if err := c.add(vid, heavy+int64(i+1), midHeavy, "", "", fmt.Sprintf("合成热评回复%d", i+1),
			like, heavy, heavy, "2026-03-07 01:00:00", "2026-03-07 03:48:42",
			"2026-10-24 22:03:36", "[]", "[]", 0); err != nil {
			return err
		}
	}
	// 旧版表情映射 + 行内非空 uname（不覆盖行内值）。
	if err := c.add(vid, 292019747089, midLegacy, "无尽者-塔拉辛_", "/storage/avatars/28774590.webp",
		"合成旧版表情评论", 317, 0, 0, "2026-03-04 04:26:49", "2026-03-05 02:03:41",
		"2026-04-06 23:02:25", "[]", legacyEmotesJSON, 0); err != nil {
		return err
	}
	// 新版表情 key 列表（[doge]）。
	if err := c.add(vid, 292025036817, fillerMid(2), "", "", "合成表情评论[doge]", 475, 0, 0,
		"2026-03-04 08:14:12", "2026-03-05 02:03:41", "2026-10-24 22:03:20", "[]", `["[doge]"]`, 0); err != nil {
		return err
	}
	// 图片双路径 + 表情展开。
	if err := c.add(vid, 292032458193, fillerMid(3), "", "", "合成图片评论[藏狐]", 273, 0, 0,
		"2026-03-04 10:17:12", "2026-03-05 02:03:41", "2026-10-24 22:03:33", picturesJSON, `["[藏狐]"]`, 0); err != nil {
		return err
	}
	// 无回复的主评论。
	if err := c.add(vid, 294317313344, fillerMid(4), "", "", "合成无回复评论", 391, 0, 0,
		"2026-03-03 20:16:32", "2026-03-05 02:03:41", "2026-10-24 22:03:24", "[]", "[]", 0); err != nil {
		return err
	}
	// 3 条楼中楼的普通主评论。
	const root2 = int64(294380176304)
	if err := c.add(vid, root2, fillerMid(5), "", "", "合成普通楼主", 199, 0, 0,
		"2026-03-04 11:47:55", "2026-03-05 02:03:41", "2026-10-24 22:03:24", "[]", "[]", 0); err != nil {
		return err
	}
	for i, like := range []int64{30, 20, 10} {
		if err := c.add(vid, root2+int64(i+1), fillerMid(6+i), "", "", fmt.Sprintf("合成楼中楼%d", i+1),
			like, root2, root2, "2026-03-04 12:00:00", "2026-03-05 02:03:41",
			"2026-10-24 22:03:24", "[]", "[]", 0); err != nil {
			return err
		}
	}
	// 其余 62 条主评论（like 62..1）+ 31 条楼中楼回复，使该视频共 69 主评论 / 120 条评论。
	rootIDs := make([]int64, 0, 62)
	for i := 0; i < 62; i++ {
		rpid, err := c.filler(vid, fillerMid(10+i), int64(62-i), 0, 0)
		if err != nil {
			return err
		}
		rootIDs = append(rootIDs, rpid)
	}
	for i := 0; i < 31; i++ {
		root := rootIDs[i]
		if _, err := c.filler(vid, fillerMid(80+i), int64(i), root, root); err != nil {
			return err
		}
	}
	return nil
}
