package testfixture

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// 合成主库样本的关键规模（与 docs/refactor 契约和测试断言保持一致）。
const (
	syntheticVideoCount        = 200
	syntheticVideoPartCount    = 255
	syntheticFavoriteListCount = 43
	syntheticSubscriptionCount = 23
	syntheticCoverCount        = 240 // 200 视频封面 + 40 收藏夹封面
	syntheticCoverableCount    = 240
	syntheticUpperCount        = 90
	syntheticDanmakuFileCount  = 249
	syntheticDanmakuTotal      = 21849
	syntheticDownloadQueueRows = 104
	syntheticFavoriteLinks     = 89
	syntheticSubscriptionLinks = 96
	syntheticSettingCount      = 23
	syntheticMigrationCount    = 50
)

// 测试断言引用的特殊视频 ID（均为测试常量 ID，数据内容 100% 虚构）。
const (
	vDemo        int64 = 116164537687686
	vRedstone    int64 = 116187555962381
	vInvalid     int64 = 116191683151306
	vComments    int64 = 116228408475668
	vNullFav     int64 = 116668827175002
	vSub3        int64 = 117795132080955
	vCommentsUpd int64 = 116231126453314
	vSecond      int64 = 116253456863705
	vTranscode   int64 = 117547215097912
	vFavTop      int64 = 117822764089433
	vShared      int64 = 117801087927507
	vUnresolved  int64 = 117795870344449
	vFav2        int64 = 117824324374627
	vFav3        int64 = 117833283409514
	vFav4        int64 = 117823468733905
	vFav5        int64 = 117547064168920
	vFav6        int64 = 117209321967962
	vSub3B       int64 = 117806523745663
	vSub3C       int64 = 117812160956113
	vSub3D       int64 = 117817932317857
	vSub3E       int64 = 117823787501359
	vSub3F       int64 = 117829055545715
	vSub3G       int64 = 117834592028080
	vSub3H       int64 = 117846604646609
)

const (
	coverableVideo        = `App\Models\Video`
	coverableFavoriteList = `App\Models\FavoriteList`
)

// 关键收藏夹/订阅 ID（测试断言引用）。
const (
	favDefault int64 = 124416686
	favCourse  int64 = 953972086
	favAnime2  int64 = 3449158586
	favPartSix int64 = 3981816386
	favOxygen  int64 = 291885386
	subTarget  int64 = 3
)

const syntheticTagsJSON = `[{"tag_id":1,"tag_name":"合成标签","tag_type":"old_channel","jump_url":""}]`

type videoSeed struct {
	id                int64
	title             string
	bvid              string
	pubtime           string
	favTime           string
	favTimeNull       bool
	createdAt         string
	updatedAt         string
	downloadedAt      string
	downloadedAtNull  bool
	downloadedNum     int64
	duration          int64
	page              int64
	view              int64
	invalid           int64
	frozen            int64
	upperID           int64
	commentsUpdatedAt string
	commentsNull      bool
	tags              string
	tagsNull          bool
}

// buildMainDB 生成确定性的纯合成主库（database_sample.sqlite）。
func buildMainDB(path, schemaPath string) error {
	db, err := createSchemaDB(path, schemaPath)
	if err != nil {
		return err
	}
	defer db.Close()

	if err := execAll(db, func(tx *sql.Tx) error {
		if err := seedMigrations(tx); err != nil {
			return err
		}
		if err := seedSettings(tx); err != nil {
			return err
		}
		uppers, err := seedUppers(tx)
		if err != nil {
			return err
		}
		videos, err := seedVideos(tx, uppers)
		if err != nil {
			return err
		}
		if err := seedFavoriteLists(tx); err != nil {
			return err
		}
		if err := seedSubscriptions(tx); err != nil {
			return err
		}
		if err := seedCoversAndCoverables(tx, videos); err != nil {
			return err
		}
		parts, err := seedVideoParts(tx, videos)
		if err != nil {
			return err
		}
		if err := seedFavoriteVideoLinks(tx, videos); err != nil {
			return err
		}
		if err := seedSubscriptionVideoLinks(tx, videos); err != nil {
			return err
		}
		if err := seedDanmakuFiles(tx, videos, parts); err != nil {
			return err
		}
		return seedDownloadQueue(tx, videos)
	}); err != nil {
		return fmt.Errorf("写入主库合成夹具失败: %w", err)
	}
	return nil
}

func seedMigrations(tx *sql.Tx) error {
	for i := 1; i <= syntheticMigrationCount; i++ {
		if err := mustExec(tx,
			`INSERT INTO migrations (id, migration, batch) VALUES (?, ?, 1)`,
			i, fmt.Sprintf("2024_01_01_000000_synthetic_migration_%02d", i)); err != nil {
			return err
		}
	}
	return nil
}

// defaultScheduledTasks 是 18 个调度任务的合成默认配置（与契约字段一致，不涉真实凭据）。
const defaultScheduledTasks = `{
  "update_fav": {"enabled": true, "frequency": "everyTenMinutes", "time": "00:00"},
  "update_fav_videos": {"enabled": true, "frequency": "everyTenMinutes", "time": "00:00"},
  "update_fav_videos_all": {"enabled": true, "frequency": "daily", "time": "04:00"},
  "fix_invalid_fav_videos": {"enabled": true, "frequency": "daily", "time": "04:00"},
  "comments_download": {"enabled": true, "frequency": "daily", "time": "03:00"},
  "video_stats": {"enabled": true, "frequency": "daily", "time": "05:00"},
  "update_subscription": {"enabled": true, "frequency": "everyTenMinutes", "time": "00:00"},
  "download_queue": {"enabled": true, "frequency": "everyMinute", "time": "00:00"},
  "human_readable_names": {"enabled": true, "frequency": "daily", "time": "06:00"},
  "cover_scan": {"enabled": true, "frequency": "hourly", "time": "00:00"},
  "no_parts_valid": {"enabled": true, "frequency": "hourly", "time": "00:00"},
  "freeze_fix": {"enabled": true, "frequency": "daily", "time": "00:00"},
  "system_stats": {"enabled": true, "frequency": "daily", "time": "06:00"},
  "rotate_system_logs": {"enabled": true, "frequency": "daily", "time": "03:30"},
  "database_analyze": {"enabled": true, "frequency": "daily", "time": "03:40"},
  "database_vacuum": {"enabled": true, "frequency": "weekly", "time": "05:45"},
  "horizon_snapshot": {"enabled": true, "frequency": "everyMinute", "time": "00:00"},
  "stats_send": {"enabled": true, "frequency": "daily", "time": "00:00"}
}`

func seedSettings(tx *sql.Tx) error {
	type kv struct{ name, value string }
	encoded := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			panic(err)
		}
		return string(b)
	}
	rows := []kv{
		{"cookies_content", "REDACTED"},
		{"multi_partition_download_enabled", encoded("on")},
		{"danmaku_download_enabled", encoded("on")},
		{"video_download_enabled", encoded("on")},
		{"favorite_sync_enabled", encoded("on")},
		{"human_readable_name_enabled", encoded("on")},
		{"usage_analytics_enabled", encoded("off")},
		{"name_exclude", `{"contains":null,"regex":null,"type":"off"}`},
		{"size_exclude", `{"custom_size":0,"type":"off"}`},
		{"duration_video_exclude", `{"custom_duration":0,"type":"off"}`},
		{"duration_video_part_exclude", `{"custom_duration":0,"type":"off"}`},
		{"fav_exclude", `{"enabled":true,"selected":[902721586,3898802686]}`},
		{"telegram_bot_api_url", encoded("https://api.telegram.org")},
		{"telegram_bot_enabled", encoded("off")},
		{"telegram_bot_token", "REDACTED"},
		{"telegram_chat_id", encoded("2")},
		{"download_comments_enabled", encoded("on")},
		{"transcode_video_enabled", encoded("on")},
		{"fav_time_exclude", `{"custom_date":null,"type":"off"}`},
		{"comment_download_config", `{"auto_update":true,"percent":1,"incremental":20,"limit":0,"max_videos":0,"interval":0,"sleep":0}`},
		{"transcode_config", `{"hwaccel":"auto","quality":26,"preset":"veryfast"}`},
		{"mail_config", `{"host":null,"port":465,"username":null,"password":null,"encryption":"ssl","from_address":null,"from_name":"mybili","to":null}`},
		{"scheduled_tasks", defaultScheduledTasks},
	}
	if len(rows) != syntheticSettingCount {
		return fmt.Errorf("settings 夹具行数 = %d, want %d", len(rows), syntheticSettingCount)
	}
	for i, row := range rows {
		if err := mustExec(tx,
			`INSERT INTO settings (id, name, value, created_at, updated_at) VALUES (?, ?, ?, '2026-01-01 00:00:00', '2026-01-01 00:00:00')`,
			i+1, row.name, row.value); err != nil {
			return err
		}
	}
	return nil
}

// seedUppers 写入 90 个合成 UP 主并返回可用 mid 列表。
func seedUppers(tx *sql.Tx) ([]int64, error) {
	type upper struct {
		mid  int64
		name string
	}
	uppers := []upper{
		{9961250, "番库计划"},
		{3546984065534716, "兜里有糖99"},
		{1414623822, "合成UP1414623822"},
		{166395631, "合成UP166395631"},
		{1555413697, "合成UP1555413697"},
		{91136837, "合成UP91136837"},
	}
	for i := len(uppers); i < syntheticUpperCount; i++ {
		uppers = append(uppers, upper{
			mid:  700000000001 + int64(i),
			name: fmt.Sprintf("合成UP%03d", i+1),
		})
	}
	mids := make([]int64, 0, len(uppers))
	for i, u := range uppers {
		if err := mustExec(tx,
			`INSERT INTO upper (id, mid, name, face, created_at, updated_at) VALUES (?, ?, ?, ?, '2026-01-01 00:00:00', '2026-01-01 00:00:00')`,
			i+1, u.mid, u.name, fmt.Sprintf("https://example.invalid/face/%d.jpg", u.mid)); err != nil {
			return nil, err
		}
		mids = append(mids, u.mid)
	}
	return mids, nil
}

// seedVideos 写入 200 条合成视频（特殊断言行 + 确定性填充行），返回 ID 索引。
func seedVideos(tx *sql.Tx, uppers []int64) (*mainVideos, error) {
	specials := append(specialVideoSeeds(), sub3VideoSeeds()...)
	mv := &mainVideos{special: make(map[int64]bool, len(specials)), uppers: uppers}
	fillerCount := syntheticVideoCount - len(specials)
	if fillerCount < 0 {
		return nil, fmt.Errorf("特殊视频数量超过样本总数")
	}
	base := time.Date(2025, 1, 1, 8, 0, 0, 0, time.UTC)
	const layout = "2006-01-02 15:04:05"
	for i := 0; i < fillerCount; i++ {
		id := int64(118000000000001) + int64(i)
		day := base.AddDate(0, 0, i)
		pub := day.Add(time.Duration((i%12)+1) * time.Hour).Format(layout)
		created := day.AddDate(0, 0, 1).Format(layout)
		updated := day.AddDate(0, 0, 2).Format(layout)
		downloadedNum := int64(0)
		if i%5 != 0 {
			downloadedNum = 1
			if i%11 == 0 {
				downloadedNum = 2
			}
		}
		seed := videoSeed{
			id: id, title: fmt.Sprintf("合成视频%03d", i+1), bvid: fmt.Sprintf("BV1SYN%06d", i+1),
			pubtime: pub, favTimeNull: i%3 == 0, favTime: created,
			createdAt: created, updatedAt: updated, downloadedNum: downloadedNum,
			duration: int64(30 + i), page: 1, view: int64(1000 + i*37),
			invalid: int64((i / 17) % 2), frozen: int64((i / 29) % 2),
			upperID: uppers[i%len(uppers)], commentsNull: i%4 != 0,
			tagsNull: i%5 == 0, tags: syntheticTagsJSON,
		}
		switch {
		case i%5 == 0:
			seed.downloadedAtNull = true
		case i%3 == 0:
			seed.downloadedAt = updated
		default:
			seed.downloadedAt = day.AddDate(0, 0, 2).Format(layout)
		}
		if !seed.commentsNull {
			seed.commentsUpdatedAt = fmt.Sprintf("2026-01-%02d 03:00:00", (i%27)+1)
		}
		if err := insertVideoSeed(tx, seed); err != nil {
			return nil, err
		}
		mv.filler = append(mv.filler, id)
	}
	for _, seed := range specials {
		if mv.special[seed.id] {
			return nil, fmt.Errorf("重复的特殊视频 ID %d", seed.id)
		}
		if err := insertVideoSeed(tx, seed); err != nil {
			return nil, err
		}
		mv.special[seed.id] = true
	}
	if len(mv.filler)+len(mv.special) != syntheticVideoCount {
		return nil, fmt.Errorf("视频夹具数量 = %d, want %d", len(mv.filler)+len(mv.special), syntheticVideoCount)
	}
	return mv, nil
}

func insertVideoSeed(tx *sql.Tx, s videoSeed) error {
	page := s.page
	if page <= 0 {
		page = 1
	}
	var favTime, downloadedAt, commentsUpdated, tags any
	if !s.favTimeNull && s.favTime != "" {
		favTime = s.favTime
	}
	if !s.downloadedAtNull && s.downloadedAt != "" {
		downloadedAt = s.downloadedAt
	}
	if !s.commentsNull && s.commentsUpdatedAt != "" {
		commentsUpdated = s.commentsUpdatedAt
	}
	if !s.tagsNull && s.tags != "" {
		tags = s.tags
	}
	return mustExec(tx, `INSERT INTO videos
		(id, link, title, intro, cover, bvid, pubtime, attr, invalid, frozen, cache_image, page,
		 fav_time, created_at, updated_at, video_downloaded_at, video_downloaded_num, duration,
		 upper_id, deleted_at, comments_updated_at, type, audio_downloaded_num, tags, view)
		VALUES (?, ?, ?, ?, ?, ?, ?, 0, ?, ?, '', ?, ?, ?, ?, ?, ?, ?, ?, NULL, ?, 2, 0, ?, ?)`,
		s.id, fmt.Sprintf("bilibili://video/%d", s.id), s.title, "合成简介",
		fmt.Sprintf("http://example.invalid/cover/%d.jpg", s.id), s.bvid, s.pubtime,
		s.invalid, s.frozen, page, favTime, s.createdAt, s.updatedAt, downloadedAt,
		s.downloadedNum, s.duration, s.upperID, commentsUpdated, tags, s.view)
}

type favoriteSeed struct {
	id         int64
	title      string
	cover      string
	ctime      int64
	mtime      int64
	mediaCount int64
	sortOrder  int64
	createdAt  string
	updatedAt  string
}

func favoriteSeeds() []favoriteSeed {
	seeds := []favoriteSeed{
		{favDefault, "默认收藏夹", fmt.Sprintf("http://example.invalid/fav/%d.jpg", favDefault), 1497395874, 1557635493, 3250, 0, "2025-09-16 22:25:01", "2026-12-24 19:00:01"},
		{favPartSix, "合成收藏夹-01", fmt.Sprintf("http://example.invalid/fav/%d.jpg", favPartSix), 1783784840, 1783784840, 615, 1, "2026-07-11 23:50:02", "2026-12-25 15:10:01"},
		{favAnime2, "Anime Part2", fmt.Sprintf("http://example.invalid/fav/%d.jpg", favAnime2), 1739518971, 1739519010, 1000, 16, "2025-09-16 22:25:01", "2026-12-13 15:46:02"},
		{favCourse, "课程/教程", fmt.Sprintf("http://example.invalid/fav/%d.jpg", favCourse), 1588046993, 1672971747, 337, 13, "2025-09-16 22:25:01", "2026-12-24 02:30:02"},
		{favOxygen, "缺氧", fmt.Sprintf("http://example.invalid/fav/%d.jpg", favOxygen), 1542787853, 1542789153, 139, 25, "2025-09-16 22:25:02", "2026-12-13 15:46:02"},
		{2531829086, "合成收藏夹-02", "http://example.invalid/fav/2531829086.jpg", 1590000000, 1690000000, 88, 2, "2025-09-16 22:25:02", "2026-12-13 15:46:02"},
	}
	for i := 0; len(seeds) < syntheticFavoriteListCount; i++ {
		id := int64(2000000001 + i)
		seeds = append(seeds, favoriteSeed{
			id: id, title: fmt.Sprintf("合成收藏夹%02d", i+1),
			cover: fmt.Sprintf("http://example.invalid/fav/%d.jpg", id),
			ctime: 1600000000 + int64(i)*86400, mtime: 1700000000 + int64(i)*3600,
			mediaCount: int64(10 + i), sortOrder: int64(i + 2),
			createdAt: "2025-09-16 22:25:03", updatedAt: "2026-12-01 00:00:00",
		})
	}
	return seeds
}

func seedFavoriteLists(tx *sql.Tx) error {
	seeds := favoriteSeeds()
	if len(seeds) != syntheticFavoriteListCount {
		return fmt.Errorf("favorite_lists 夹具行数 = %d, want %d", len(seeds), syntheticFavoriteListCount)
	}
	for _, s := range seeds {
		if err := mustExec(tx, `INSERT INTO favorite_lists
			(id, title, cover, ctime, mtime, media_count, cache_image, created_at, updated_at, sort_order)
			VALUES (?, ?, ?, ?, ?, ?, '', ?, ?, ?)`,
			s.id, s.title, s.cover, s.ctime, s.mtime, s.mediaCount, s.createdAt, s.updatedAt, s.sortOrder); err != nil {
			return err
		}
	}
	return nil
}

type subscriptionSeed struct {
	id          int64
	typ         string
	mid         string
	listID      any
	name        string
	url         string
	cover       string
	description string
	total       string
	status      int64
	lastCheck   string
	createdAt   string
	updatedAt   string
	sortOrder   int64
}

func subscriptionSeeds() []subscriptionSeed {
	seeds := []subscriptionSeed{
		{1, "seasons", "7810173", "4290942", "合集·合成示例一", "https://space.bilibili.com/7810173/lists/4290942",
			"https://example.invalid/cover/sub1.jpg", "", "100", 1, "2026-11-25 11:30:17", "2026-01-01 00:00:00", "2026-11-25 11:30:17", 63},
		{2, "up", "7810173", nil, "合成UP订阅2", "https://space.bilibili.com/7810173",
			"https://example.invalid/cover/sub2.jpg", "", "96", 1, "2026-12-25 22:20:20", "2026-01-01 00:00:00", "2026-12-25 22:20:20", 62},
		{subTarget, "up", "91136837", nil, "花兮_honoka", "https://space.bilibili.com/91136837",
			"https://example.invalid/cover/sub3.jpg", "", "512", 1, "2026-12-25 22:20:19", "2026-01-31 23:28:31", "2026-12-25 22:20:19", 47},
		{4, "up", "3493133646039953", nil, "合成UP订阅4", "https://space.bilibili.com/3493133646039953",
			"https://example.invalid/cover/sub4.jpg", "", "484", 0, "2026-12-13 15:40:18", "2026-01-01 00:00:00", "2026-12-13 15:40:18", 46},
	}
	for i := len(seeds); len(seeds) < syntheticSubscriptionCount; i++ {
		id := int64(i + 1)
		typ := "up"
		listID := any(nil)
		url := fmt.Sprintf("https://space.bilibili.com/%d", 900000000+id)
		if i == 9 || i == 22 {
			typ = "seasons"
			listVal := fmt.Sprintf("%d", 7000000+id)
			listID = listVal
			url = fmt.Sprintf("https://space.bilibili.com/%d/lists/%s", 900000000+id, listVal)
		}
		seeds = append(seeds, subscriptionSeed{
			id: id, typ: typ, mid: fmt.Sprintf("%d", 900000000+id), listID: listID,
			name: fmt.Sprintf("合成订阅%d", id), url: url,
			cover: fmt.Sprintf("https://example.invalid/cover/sub%d.jpg", id), description: "",
			total: fmt.Sprintf("%d", 10+int(id)*7), status: 1,
			lastCheck: fmt.Sprintf("2026-12-25 22:20:%02d", id), createdAt: "2026-01-01 00:00:00",
			updatedAt: fmt.Sprintf("2026-12-25 22:20:%02d", id), sortOrder: 65 - int64(i),
		})
	}
	return seeds
}

func seedSubscriptions(tx *sql.Tx) error {
	seeds := subscriptionSeeds()
	if len(seeds) != syntheticSubscriptionCount {
		return fmt.Errorf("subscriptions 夹具行数 = %d, want %d", len(seeds), syntheticSubscriptionCount)
	}
	for _, s := range seeds {
		if err := mustExec(tx, `INSERT INTO subscriptions
			(id, type, mid, list_id, name, url, cover, description, total, status, last_check_at,
			 created_at, updated_at, cache_image, media_id, sort_order)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', NULL, ?)`,
			s.id, s.typ, s.mid, s.listID, s.name, s.url, s.cover, s.description, s.total,
			s.status, s.lastCheck, s.createdAt, s.updatedAt, s.sortOrder); err != nil {
			return err
		}
	}
	return nil
}
