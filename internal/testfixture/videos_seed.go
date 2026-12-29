package testfixture

import "fmt"

type mainVideos struct {
	all     []int64
	special map[int64]bool
	filler  []int64
	uppers  []int64
}

func specialVideoSeeds() []videoSeed {
	return []videoSeed{
		{
			id: vDemo, title: "合成示例视频A", bvid: "BV1iKAZzLEP7",
			pubtime: "2026-03-03 17:37:00", favTime: "2026-03-05 01:59:25",
			createdAt: "2026-03-05 02:03:12", updatedAt: "2026-12-25 04:50:00",
			downloadedAt: "2026-12-25 04:50:00", downloadedNum: 2,
			duration: 91, page: 2, view: 292148, upperID: 9961250,
			commentsUpdatedAt: "2026-10-17 03:00:01", tags: syntheticTagsJSON,
		},
		{
			id: vRedstone, title: "红石装饰柱", bvid: "BV192Nwz4EiZ",
			pubtime: "2026-03-07 19:04:17", favTime: "2026-03-09 10:25:12",
			createdAt: "2026-03-09 12:47:37", updatedAt: "2026-12-25 04:50:00",
			downloadedAt: "2026-12-25 04:50:00", downloadedNum: 2,
			duration: 208, page: 2, view: 55555, upperID: 1414623822,
			commentsUpdatedAt: "2026-11-01 03:00:00", tags: syntheticTagsJSON,
		},
		{
			id: vInvalid, title: "合成示例视频C", bvid: "BV1wiNKzDEMe",
			pubtime: "2026-03-08 12:44:40", favTime: "2026-03-11 10:13:01",
			createdAt: "2026-03-11 21:53:08", updatedAt: "2026-04-13 00:00:26",
			downloadedAt: "2026-03-11 22:00:07", downloadedNum: 0,
			duration: 32, page: 3, view: 3407, invalid: 1, upperID: 1414623822,
			commentsNull: true, tagsNull: true,
		},
		{
			id: vComments, title: "合成示例视频D", bvid: "BV1K2w8znEbL",
			pubtime: "2026-03-18 10:00:00", favTime: "2026-04-02 00:44:42",
			createdAt: "2026-04-02 00:50:40", updatedAt: "2026-12-25 04:49:38",
			downloadedAt: "2026-12-25 04:49:38", downloadedNum: 2,
			duration: 245, page: 2, view: 11738, upperID: 166395631,
			commentsUpdatedAt: "2026-11-11 03:00:00", tags: syntheticTagsJSON,
		},
		{
			id: vNullFav, title: "合成示例视频E", bvid: "BV1NULLFAV001",
			pubtime: "2026-05-01 12:00:00", favTimeNull: true,
			createdAt: "2026-05-01 12:05:00", updatedAt: "2026-12-20 00:00:00",
			downloadedAtNull: true, downloadedNum: 0,
			duration: 235, page: 2, view: 8888, upperID: 1892760583,
			commentsUpdatedAt: "2026-11-20 03:00:00", tags: syntheticTagsJSON,
		},
		{
			id: vSub3, title: "合成订阅视频1", bvid: "BV1ygmUz2Etm",
			pubtime: "2026-12-16 17:00:00", favTimeNull: true,
			createdAt: "2026-12-16 17:10:18", updatedAt: "2026-12-16 17:10:18",
			downloadedAtNull: true, downloadedNum: 0,
			duration: 11, page: 1, view: 12345, upperID: 91136837,
			commentsUpdatedAt: "2026-12-17 03:00:00", tags: syntheticTagsJSON,
		},
		{
			id: vCommentsUpd, title: "合成示例视频F", bvid: "BV1COMMUPD001",
			pubtime: "2026-03-16 01:00:00", favTime: "2026-03-16 02:00:00",
			createdAt: "2026-03-16 02:30:00", updatedAt: "2026-03-16 03:00:06",
			downloadedAt: "2026-03-16 03:10:00", downloadedNum: 2,
			duration: 247, page: 2, view: 23456, upperID: 9961250,
			commentsUpdatedAt: "2026-03-16 03:00:06", tags: syntheticTagsJSON,
		},
		{
			id: vSecond, title: "合成示例视频G", bvid: "BV1SECOND0001",
			pubtime: "2026-03-19 22:00:00", favTime: "2026-03-19 22:30:00",
			createdAt: "2026-03-19 23:00:00", updatedAt: "2026-12-25 04:50:00",
			downloadedAt: "2026-12-25 04:50:00", downloadedNum: 2,
			duration: 137, page: 2, view: 34567, upperID: 9961250,
			commentsNull: true, tags: syntheticTagsJSON,
		},
		{
			id: vTranscode, title: "合成转码视频", bvid: "BV1TRANSCODE1",
			pubtime: "2026-11-02 22:14:57", favTime: "2026-11-02 22:20:00",
			createdAt: "2026-11-02 22:20:54", updatedAt: "2026-12-16 05:23:33",
			downloadedAt: "2026-12-09 11:41:07", downloadedNum: 1,
			duration: 13, page: 1, view: 2761, upperID: 1555413697,
			commentsNull: true, tags: syntheticTagsJSON,
		},
		{
			id: vFavTop, title: "合成收藏视频", bvid: "BV1RJSFzAEc1",
			pubtime: "2026-12-21 14:00:07", favTime: "2026-12-24 17:15:16",
			createdAt: "2026-12-24 17:20:04", updatedAt: "2026-12-24 17:20:04",
			downloadedAt: "2026-12-24 17:25:00", downloadedNum: 1,
			duration: 90, page: 1, view: 99999, upperID: 3546984065534716,
			commentsUpdatedAt: "2026-12-25 03:00:00", tags: syntheticTagsJSON,
		},
		{
			id: vShared, title: "合成共享视频", bvid: "BV1SHARED001",
			pubtime: "2026-12-17 18:00:00", favTimeNull: true,
			createdAt: "2026-12-17 18:20:18", updatedAt: "2026-12-17 18:20:18",
			downloadedAtNull: true, duration: 45, page: 1, view: 4000,
			upperID: 91136837, commentsNull: true, tags: syntheticTagsJSON,
		},
		{
			id: vUnresolved, title: "合成表情测试视频", bvid: "BV1UNRES001",
			pubtime: "2026-12-16 18:00:00", favTime: "2026-12-16 18:10:00",
			createdAt: "2026-12-16 18:20:00", updatedAt: "2026-12-16 18:20:00",
			downloadedAtNull: true, duration: 30, page: 1, view: 3000,
			upperID: 91136837, commentsNull: true, tags: syntheticTagsJSON,
		},
		{
			id: vFav2, title: "合成收藏视频2", bvid: "BV1FAV0000002",
			pubtime: "2026-12-20 10:00:00", favTime: "2026-12-24 02:51:31",
			createdAt: "2026-12-24 02:51:31", updatedAt: "2026-12-24 02:51:31",
			downloadedAtNull: true, downloadedNum: 1, duration: 60, page: 1, view: 1002,
			upperID: 700000000001, commentsNull: true, tags: syntheticTagsJSON,
		},
		{
			id: vFav3, title: "合成收藏视频3", bvid: "BV1FAV0000003",
			pubtime: "2026-12-19 10:00:00", favTime: "2026-12-23 11:59:34",
			createdAt: "2026-12-23 11:59:34", updatedAt: "2026-12-23 11:59:34",
			downloadedAtNull: true, downloadedNum: 1, duration: 60, page: 1, view: 1003,
			upperID: 700000000001, commentsNull: true, tags: syntheticTagsJSON,
		},
		{
			id: vFav4, title: "合成收藏视频4", bvid: "BV1FAV0000004",
			pubtime: "2026-12-18 10:00:00", favTime: "2026-12-22 19:32:07",
			createdAt: "2026-12-22 19:32:07", updatedAt: "2026-12-22 19:32:07",
			downloadedAtNull: true, downloadedNum: 1, duration: 60, page: 1, view: 1004,
			upperID: 700000000001, commentsNull: true, tags: syntheticTagsJSON,
		},
		{
			id: vFav5, title: "合成收藏视频5", bvid: "BV1FAV0000005",
			pubtime: "2026-11-03 10:00:00", favTime: "2026-11-04 11:54:08",
			createdAt: "2026-11-04 11:54:08", updatedAt: "2026-11-04 11:54:08",
			downloadedAtNull: true, downloadedNum: 1, duration: 60, page: 1, view: 1005,
			upperID: 700000000001, commentsNull: true, tags: syntheticTagsJSON,
		},
		{
			id: vFav6, title: "合成收藏视频6", bvid: "BV1FAV0000006",
			pubtime: "2026-09-14 10:00:00", favTime: "2026-09-15 20:25:24",
			createdAt: "2026-09-15 20:25:24", updatedAt: "2026-09-15 20:25:24",
			downloadedAtNull: true, downloadedNum: 1, duration: 60, page: 1, view: 1006,
			upperID: 700000000001, commentsNull: true, tags: syntheticTagsJSON,
		},
	}
}

func sub3VideoSeeds() []videoSeed {
	ids := []int64{vSub3B, vSub3C, vSub3D, vSub3E, vSub3F, vSub3G, vSub3H}
	seeds := make([]videoSeed, 0, len(ids))
	for i, id := range ids {
		created := fmt.Sprintf("2026-12-%02d %02d:%02d:18", 17+i, 18, 20+i)
		seeds = append(seeds, videoSeed{
			id: id, title: fmt.Sprintf("合成订阅视频%d", i+2), bvid: fmt.Sprintf("BV1SUB%07d", i+2),
			pubtime:     fmt.Sprintf("2026-12-%02d %02d:%02d:00", 17+i, 16, 30+i),
			favTimeNull: true, createdAt: created, updatedAt: created,
			downloadedAtNull: true, duration: int64(40 + i), page: 1, view: int64(2000 + i),
			upperID: 91136837, commentsNull: true, tags: syntheticTagsJSON,
		})
	}
	return seeds
}
