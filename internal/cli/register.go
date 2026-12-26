package cli

// registerDefaults 注册全部 29 条运维子命令（规范名称对齐
// docs/refactor/rules/04_jobs_cron_ops.md §3 + audit_report.md §4.3）。
// 同时提供去掉 `app:` 前缀的短别名（如 sync-media / transcode-all），方便终端使用。
func (r *Registry) registerDefaults() {
	r.add(Command{Name: "app:sync-media", Aliases: []string{"sync-media"},
		Summary: "手动同步收藏夹/订阅/视频分 P/下载入队/失效修复",
		Run:     r.cmdSyncMedia})
	r.add(Command{Name: "app:process-download-queue", Aliases: []string{"process-download-queue"},
		Summary: "处理 download_queue（回收卡死、限流并发槽位派发下载任务）",
		Run:     r.cmdProcessDownloadQueue})
	r.add(Command{Name: "app:download-all-comments", Aliases: []string{"download-all-comments"},
		Summary: "批量/增量下载视频评论（支持 --status 统计）",
		Run:     r.cmdDownloadAllComments})
	r.add(Command{Name: "app:danmaku-download", Aliases: []string{"danmaku-download"},
		Summary: "手动派发分 P 弹幕下载（磁盘 .json.gz）",
		Run:     r.cmdDanmakuDownload})
	r.add(Command{Name: "app:download-tags", Aliases: []string{"download-tags"},
		Summary: "补全视频标签（tags 为空的有效视频）",
		Run:     r.cmdDownloadTags})
	r.add(Command{Name: "app:update-video-stats", Aliases: []string{"update-video-stats"},
		Summary: "更新视频播放量/时长等统计信息",
		Run:     r.cmdUpdateVideoStats})
	r.add(Command{Name: "app:transcode-all", Aliases: []string{"transcode-all"},
		Summary: "批量派发移动端转码（默认 --hwaccel=cpu，仅 auto 读配置/探测）",
		Run:     r.cmdTranscodeAll})
	r.add(Command{Name: "app:make-human-readable-names", Aliases: []string{"make-human-readable-names"},
		Summary: "重建 Emby 可读文件名硬链接目录（medias/，无 NFO/无软链）",
		Run:     r.cmdMakeHumanReadableNames})
	r.add(Command{Name: "app:scan-cover-image", Aliases: []string{"scan-cover-image"},
		Summary: "扫描缺失封面并派发封面下载（favorite/subscription/video/upper）",
		Run:     r.cmdScanCoverImage})
	r.add(Command{Name: "app:scan-video-file", Aliases: []string{"scan-video-file"},
		Summary: "扫描本地视频分 P 文件并回填/入队下载",
		Run:     r.cmdScanVideoFile})
	r.add(Command{Name: "app:sync-mobile-videos", Aliases: []string{"sync-mobile-videos"},
		Summary: "扫描磁盘已有 _mobile.mp4 并回填 mobile_download_path（不转码）",
		Run:     r.cmdSyncMobileVideos})
	r.add(Command{Name: "app:optimize-images", Aliases: []string{"optimize-images"},
		Summary: "批量派发评论图/封面 WebP 优化任务",
		Run:     r.cmdOptimizeImages})
	r.add(Command{Name: "app:fix-freeze-status", Aliases: []string{"fix-freeze-status"},
		Summary: "重算失效视频冻结状态与下载计数",
		Run:     r.cmdFixFreezeStatus})
	r.add(Command{Name: "app:update-no-parts-valid-video", Aliases: []string{"update-no-parts-valid-video"},
		Summary: "检查无有效分 P 的视频并补全视频分 P",
		Run:     r.cmdUpdateNoPartsValidVideo})
	r.add(Command{Name: "app:download-diagnose", Aliases: []string{"download-diagnose"},
		Summary: "下载队列诊断（--prune-invalid/--reset-stale/--stale-hours）",
		Run:     r.cmdDownloadDiagnose})
	r.add(Command{Name: "app:calculate-system-stats", Aliases: []string{"calculate-system-stats"},
		Summary: "全量重算系统统计缓存（计数/DB 大小/媒体目录大小）",
		Run:     r.cmdCalculateSystemStats})
	r.add(Command{Name: "app:database-maintenance", Aliases: []string{"database-maintenance"},
		Summary: "SQLite 维护（--init/--analyze/--vacuum）",
		Run:     r.cmdDatabaseMaintenance})
	r.add(Command{Name: "app:split-comments-db", Aliases: []string{"split-comments-db"},
		Summary: "评论分库拆分/状态/回滚（comments.sqlite + marker）",
		Run:     r.cmdSplitCommentsDB})
	r.add(Command{Name: "app:archive-legacy-comments", Aliases: []string{"archive-legacy-comments"},
		Summary: "主库旧评论三表归档/恢复/删除（--status/--execute/--drop/--restore）",
		Run:     r.cmdArchiveLegacyComments})
	r.add(Command{Name: "app:comments-backfill-users", Aliases: []string{"comments-backfill-users"},
		Summary: "回填评论用户信息到 comment_users（只加不删）",
		Run:     r.cmdCommentsBackfillUsers})
	r.add(Command{Name: "app:comments-reclaim-space", Aliases: []string{"comments-reclaim-space"},
		Summary: "回收评论冗余字段并压缩表情映射（可 --vacuum）",
		Run:     r.cmdCommentsReclaimSpace})
	r.add(Command{Name: "app:cleanup-orphan-data", Aliases: []string{"cleanup-orphan-data"},
		Summary: "孤儿数据扫描/清理（默认只报告，--force 才删除）",
		Run:     r.cmdCleanupOrphanData})
	r.add(Command{Name: "app:danmaku-migrate-to-files", Aliases: []string{"danmaku-migrate-to-files"},
		Summary: "将 danmaku 遗留表迁移到 {cid}.json.gz（--cid/--limit/--dry-run）",
		Run:     r.cmdDanmakuMigrateToFiles})
	r.add(Command{Name: "app:password-login", Aliases: []string{"password-login"},
		Summary: "查看/设置/轮换密码登录访问密码（--set/--rotate）",
		Run:     r.cmdPasswordLogin})
	r.add(Command{Name: "app:sso-local-password", Aliases: []string{"sso-local-password"},
		Summary: "查看/轮换 SSO 本地应急登录密码（--rotate）",
		Run:     r.cmdSSOLocalPassword})
	r.add(Command{Name: "app:api-key", Aliases: []string{"api-key"},
		Summary: "查看/设置/轮换接口 API Key（--set/--rotate）",
		Run:     r.cmdAPIKey})
	r.add(Command{Name: "stats:send",
		Summary: "使用统计上报（usage_analytics_enabled=on 时才上报）",
		Run:     r.cmdStatsSend})
	r.add(Command{Name: "scheduled-rate-limit:status",
		Summary: "旧版限流状态查看/重置（Legacy，基于 go_locks）",
		Run:     r.cmdScheduledRateLimitStatus})
	r.add(Command{Name: "app:upgrade-redis-to-sqlite", Aliases: []string{"upgrade-redis-to-sqlite"},
		Summary: "旧版 Redis→SQLite 升级命令（Legacy，Go 单二进制无需执行）",
		Run:     r.cmdUpgradeRedisToSQLite})
}
