package service

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/p4ccu/bili-bak/internal/bilibili"
	"github.com/p4ccu/bili-bak/internal/cli"
	"github.com/p4ccu/bili-bak/internal/config"
	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// ErrUnknownCommand 表示运维工具箱收到未知命令。
var ErrUnknownCommand = errors.New("未知命令")

// ErrLogFileNotFound 表示日志文件不存在或 type 非法。
var ErrLogFileNotFound = errors.New("日志文件不存在")

// CookieChecker 是 Cookie 有效性校验（默认由真实 bilibili.Client 实现）。
type CookieChecker interface {
	CheckCookie(ctx context.Context) (bool, error)
}

// TelegramTester 是 Telegram 测试连接发送器（默认 queue.TelegramSender 实现）。
type TelegramTester interface {
	TestConnection(ctx context.Context, token, chatID string, botURL *string) (bool, error)
}

// MailTester 是测试邮件发送器（默认 queue.MailSender 实现）。
type MailTester interface {
	SendNow(ctx context.Context, subject, body, to string) error
}

// SystemServiceDeps 是系统设置/信息/运维服务的依赖。
type SystemServiceDeps struct {
	DB             *storage.DBManager
	Config         *config.Config
	Logger         *logger.Logger
	SystemRepo     *storage.SystemRepo
	SettingsRepo   *storage.SettingsRepo
	DownloadRepo   *storage.DownloadQueueRepo
	HTTPClient     *http.Client
	Bilibili       *bilibili.Client
	BiliClient     *bilibili.Client
	Bili           *bilibili.Client
	CookieChecker  CookieChecker
	TelegramTester TelegramTester
	MailTester     MailTester
	Now            func() time.Time
	Context        context.Context // 进程生命周期上下文（取消时中止后台扫盘）
	StorageRoot    string
	StoragePublic  string
	MediaCacheTTL  time.Duration                                        // 媒体目录大小缓存 TTL，默认 1h
	DirSizeFunc    func(ctx context.Context, dir string) (int64, error) // 可注入测试
	CLIRegistry    *cli.Registry
	StatsCacheTTL  time.Duration // /api/system/info 统计内存缓存 TTL，默认 60s
	StatsCooldown  time.Duration // 写操作失效后的最短刷新冷却（防抖），默认 30s
}

// SystemService 提供设置、定时任务、系统信息、Cookie、日志与维护工具箱业务。
type SystemService struct {
	db           *storage.DBManager
	cfg          *config.Config
	log          *logger.Logger
	repo         *storage.SystemRepo
	settings     *storage.SettingsRepo
	downloadRepo *storage.DownloadQueueRepo
	httpClient   *http.Client
	now          func() time.Time
	storageRoot  string
	storagePub   string
	basePath     string

	lifecycleCtx  context.Context
	mediaCacheTTL time.Duration
	dirSizeFn     func(ctx context.Context, dir string) (int64, error)
	scanMu        sync.Mutex
	scanRunning   atomic.Bool
	scanWG        sync.WaitGroup

	// 系统统计（/api/system/info）内存缓存：60s 软过期 + stale-while-revalidate，
	// 写操作经 queue.InvalidateSystemStats() 标记失效后按冷却窗口异步刷新。
	statsTTL         time.Duration
	statsCooldown    time.Duration
	statsMu          sync.Mutex
	statsHave        bool
	statsCounts      storage.SystemCounts
	statsDBSize      int64
	statsLoadedAt    time.Time
	statsLastRefresh time.Time
	statsRefreshing  bool
	statsGen         uint64
	statsPubGen      uint64
	statsLoadMu      sync.Mutex // 真正冷启动（无内存、无 go_cache）时的同步兜底单飞

	cookieChecker  CookieChecker
	telegramTester TelegramTester
	mailTester     MailTester
	cliRegistry    *cli.Registry
}

// NewSystemService 构造系统服务。
func NewSystemService(deps SystemServiceDeps) *SystemService {
	now := deps.Now
	if now == nil {
		now = time.Now
	}
	cfg := deps.Config
	if cfg == nil {
		cfg = &config.Config{}
	}
	repo := deps.SystemRepo
	if repo == nil && deps.DB != nil {
		repo = storage.NewSystemRepo(deps.DB)
	}
	settings := deps.SettingsRepo
	if settings == nil && deps.DB != nil {
		settings = storage.NewSettingsRepo(deps.DB)
	}
	downloadRepo := deps.DownloadRepo
	if downloadRepo == nil && deps.DB != nil {
		downloadRepo = storage.NewDownloadQueueRepo(deps.DB)
	}
	storageRoot := strings.TrimSpace(deps.StorageRoot)
	if storageRoot == "" {
		storageRoot = "storage"
		if appPath := strings.TrimSpace(cfg.StorageAppPath); appPath != "" {
			storageRoot = filepath.Dir(filepath.Clean(appPath))
		} else if pub := strings.TrimSpace(cfg.StoragePublicPath); pub != "" {
			clean := filepath.Clean(pub)
			if filepath.Base(clean) == "public" && filepath.Base(filepath.Dir(clean)) == "app" {
				storageRoot = filepath.Dir(filepath.Dir(clean))
			}
		}
	}
	pub := strings.TrimSpace(deps.StoragePublic)
	if pub == "" {
		pub = strings.TrimSpace(cfg.StoragePublicPath)
	}
	if pub == "" {
		pub = filepath.Join(storageRoot, "app", "public")
	}
	client := deps.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	lifecycle := deps.Context
	if lifecycle == nil {
		lifecycle = context.Background()
	}
	ttl := deps.MediaCacheTTL
	if ttl <= 0 {
		ttl = time.Hour
	}
	statsTTL := deps.StatsCacheTTL
	if statsTTL <= 0 {
		statsTTL = systemStatsMemoryTTL
	}
	statsCooldown := deps.StatsCooldown
	if statsCooldown <= 0 {
		statsCooldown = systemStatsRefreshCooldown
	}
	cookieChecker := deps.CookieChecker
	bili := deps.Bilibili
	if bili == nil {
		bili = deps.BiliClient
	}
	if bili == nil {
		bili = deps.Bili
	}
	if cookieChecker == nil && bili != nil {
		cookieChecker = bili
	}
	if cookieChecker == nil && settings != nil {
		checkerCfg := bilibili.Config{
			CookieProvider: bilibili.NewSettingsCookieProvider(settings),
			HTTPClient:     client,
			Timezone:       cfg.AppTimezone,
		}
		if deps.DB != nil {
			cache := queue.NewCacheStore(deps.DB)
			checkerCfg.SuspendUntil = func(ctx context.Context) (time.Time, bool) {
				raw, ok, err := cache.Get(ctx, queue.CacheKeyBilibiliSuspend)
				if err != nil || !ok {
					return time.Time{}, false
				}
				ts, parseErr := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
				if parseErr != nil {
					return time.Time{}, false
				}
				return time.Unix(ts, 0), true
			}
		}
		cookieChecker = bilibili.NewClient(checkerCfg)
	}
	telegramTester := deps.TelegramTester
	if telegramTester == nil && settings != nil {
		telegramTester = queue.NewTelegramSender(settings, deps.Logger, client)
	}
	mailTester := deps.MailTester
	if mailTester == nil && settings != nil {
		mailTester = queue.NewMailSender(queue.MailSenderDeps{Settings: settings, Logger: deps.Logger, Now: now})
	}
	dirSizeFn := deps.DirSizeFunc
	if dirSizeFn == nil {
		dirSizeFn = measureDirSize
	}
	cliReg := deps.CLIRegistry
	if cliReg == nil {
		cliReg = cli.NewRegistry(cli.Deps{
			DB: deps.DB, Config: cfg, Logger: deps.Logger, Settings: settings,
			Now: now, StoragePublic: pub,
			DanmakuPath: cfg.DanmakuPath, HumanReadableDir: cfg.HumanReadableDir,
		})
	}
	return &SystemService{
		db:             deps.DB,
		cfg:            cfg,
		log:            deps.Logger,
		repo:           repo,
		settings:       settings,
		downloadRepo:   downloadRepo,
		httpClient:     client,
		now:            now,
		storageRoot:    storageRoot,
		storagePub:     pub,
		basePath:       cfg.BasePath(),
		lifecycleCtx:   lifecycle,
		mediaCacheTTL:  ttl,
		statsTTL:       statsTTL,
		statsCooldown:  statsCooldown,
		dirSizeFn:      dirSizeFn,
		cookieChecker:  cookieChecker,
		telegramTester: telegramTester,
		mailTester:     mailTester,
		cliRegistry:    cliReg,
	}
}

// ScheduledTaskDefault 是任务默认值。
type ScheduledTaskDefault struct {
	Frequency string `json:"frequency"`
	Time      string `json:"time"`
}

// ScheduledTaskCurrent 是任务当前生效值。
type ScheduledTaskCurrent struct {
	Enabled   bool   `json:"enabled"`
	Frequency string `json:"frequency"`
	Time      string `json:"time"`
}

// ScheduledTaskJSON 是 /api/system/scheduled-tasks 的 tasks 元素。
type ScheduledTaskJSON struct {
	Key         string               `json:"key"`
	Name        string               `json:"name"`
	Description string               `json:"description"`
	Default     ScheduledTaskDefault `json:"default"`
	Current     ScheduledTaskCurrent `json:"current"`
}

// ScheduledTasksResponse 是 GET /api/system/scheduled-tasks 响应。
type ScheduledTasksResponse struct {
	Frequencies []string            `json:"frequencies"`
	Tasks       []ScheduledTaskJSON `json:"tasks"`
}

type scheduledTaskDef struct {
	Key              string
	Name             string
	Description      string
	DefaultFrequency string
	DefaultTime      string
}

var scheduleFrequencyNames = []string{
	"everyMinute", "everyFiveMinutes", "everyTenMinutes", "everyThirtyMinutes",
	"hourly", "daily", "weekly",
}

var scheduleFrequencySet = func() map[string]struct{} {
	m := make(map[string]struct{}, len(scheduleFrequencyNames))
	for _, f := range scheduleFrequencyNames {
		m[f] = struct{}{}
	}
	return m
}()

var scheduledTaskDefs = []scheduledTaskDef{
	{"update_fav", "收藏夹同步", "定时同步收藏夹基础信息与封面", "everyTenMinutes", ""},
	{"update_fav_videos", "收藏视频增量更新", "按页增量同步收藏夹视频", "everyTenMinutes", ""},
	{"update_fav_videos_all", "收藏视频全量同步", "全量同步全部收藏夹视频分页", "daily", "04:00"},
	{"fix_invalid_fav_videos", "失效视频修复", "修复收藏视频中的失效记录", "daily", "04:00"},
	{"comments_download", "评论批量下载", "按\"评论下载设置\"批量下载/增量刷新视频评论，任务错峰投递避免堆积", "daily", "03:00"},
	{"video_stats", "播放量更新", "自动更新视频播放量等统计信息", "daily", "05:00"},
	{"update_subscription", "订阅更新", "同步订阅 UP/合集/系列更新", "everyTenMinutes", ""},
	{"download_queue", "下载队列处理", "调度 download_queue 下载任务", "everyMinute", ""},
	{"human_readable_names", "可读文件名", "整理 Emby 目录硬链接文件名", "daily", "06:00"},
	{"cover_scan", "封面扫描", "扫描本地缺失封面并下载", "hourly", ""},
	{"no_parts_valid", "无效视频清理", "检查无有效分 P 的视频状态", "hourly", ""},
	{"freeze_fix", "冻结状态修复", "修复视频冻结状态", "daily", "00:00"},
	{"system_stats", "系统统计", "计算系统用量指标缓存", "daily", "06:00"},
	{"rotate_system_logs", "日志瘦身", "日志超过 50MB 时保留末 5000 行", "daily", "03:30"},
	{"database_analyze", "数据库统计更新", "执行 SQLite ANALYZE", "daily", "03:40"},
	{"database_vacuum", "数据库空间回收", "执行 SQLite VACUUM", "weekly", "05:45"},
	{"horizon_snapshot", "队列监控快照", "记录 go_jobs 队列监控快照", "everyMinute", ""},
	{"stats_send", "使用统计上报", "usage_analytics_enabled=on 时上报使用统计", "daily", "00:00"},
}

var scheduleTimePattern = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

// GetScheduledTasks 返回 18 项定时任务注册表与当前生效配置。
func (s *SystemService) GetScheduledTasks(ctx context.Context) (*ScheduledTasksResponse, error) {
	configured := map[string]any{}
	if s.settings != nil {
		if v, ok, err := s.settings.Get(ctx, storage.SettingScheduledTasks); err == nil && ok {
			if m, okMap := v.(map[string]any); okMap {
				configured = m
			}
		}
	}
	tasks := make([]ScheduledTaskJSON, 0, len(scheduledTaskDefs))
	for _, def := range scheduledTaskDefs {
		current := ScheduledTaskCurrent{
			Enabled:   true,
			Frequency: def.DefaultFrequency,
			Time:      def.DefaultTime,
		}
		if raw, ok := configured[def.Key]; ok {
			if entry, okMap := raw.(map[string]any); okMap {
				if v, has := entry["enabled"]; has {
					current.Enabled = phpTruthyValue(v)
				}
				if v, has := entry["frequency"]; has {
					if f, okStr := v.(string); okStr {
						if _, valid := scheduleFrequencySet[f]; valid {
							current.Frequency = f
						}
					}
				}
				if v, has := entry["time"]; has {
					if t, okStr := v.(string); okStr && scheduleTimePattern.MatchString(t) {
						current.Time = t
					}
				}
			}
		}
		if current.Time == "" {
			current.Time = "00:00"
		}
		tasks = append(tasks, ScheduledTaskJSON{
			Key:         def.Key,
			Name:        def.Name,
			Description: def.Description,
			Default:     ScheduledTaskDefault{Frequency: def.DefaultFrequency, Time: def.DefaultTime},
			Current:     current,
		})
	}
	return &ScheduledTasksResponse{
		Frequencies: append([]string{}, scheduleFrequencyNames...),
		Tasks:       tasks,
	}, nil
}

func phpTruthyValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != "" && x != "0"
	case float64:
		return x != 0
	case int:
		return x != 0
	case int64:
		return x != 0
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	default:
		return true
	}
}

// DatabaseUsageJSON 是 system/info 的 database_usage 对象。
type DatabaseUsageJSON struct {
	FavoriteLists int64  `json:"favorite_lists"`
	Videos        int64  `json:"videos"`
	VideoParts    int64  `json:"video_parts"`
	Danmaku       int64  `json:"danmaku"`
	Comments      int64  `json:"comments"`
	Emotes        int64  `json:"emotes"`
	DbSize        string `json:"db_size"`
}

// MediaUsageJSON 是 system/info 的 media_usage 对象。
type MediaUsageJSON struct {
	VideosSize string `json:"videos_size"`
	ImagesSize string `json:"images_size"`
}

// SystemInfoResponse 是 GET /api/system/info 响应。
//   - go_version / go_os / go_arch / num_cpu / gomaxprocs 是 Go 运行时环境信息（单二进制自述）；
//   - php_version / php_sapi / php_cli_version / laravel_version 为兼容旧版字段保留
//     （旧前端与外部调用方仍会读取），新前端已改用 Go 环境信息展示。
type SystemInfoResponse struct {
	AppVersion      string            `json:"app_version"`
	GoVersion       string            `json:"go_version"`
	GoOS            string            `json:"go_os"`
	GoArch          string            `json:"go_arch"`
	NumCPU          int               `json:"num_cpu"`
	GoMaxProcs      int               `json:"gomaxprocs"`
	PHPVersion      string            `json:"php_version"`
	PHPSAPI         string            `json:"php_sapi"`
	PHPCliVersion   string            `json:"php_cli_version"`
	LaravelVersion  string            `json:"laravel_version"`
	DatabaseVersion string            `json:"database_version"`
	Timezone        string            `json:"timezone"`
	TimeNow         string            `json:"time_now"`
	DatabaseUsage   DatabaseUsageJSON `json:"database_usage"`
	MediaUsage      MediaUsageJSON    `json:"media_usage"`
}

func formatSystemBytes(bytes int64) string {
	if bytes <= 0 {
		return "0 B"
	}
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	idx := 0
	v := float64(bytes)
	for v >= 1024 && idx < len(units)-1 {
		v /= 1024
		idx++
	}
	rounded := float64(int64(v*100+0.5)) / 100
	return strconv.FormatFloat(rounded, 'f', -1, 64) + " " + units[idx]
}

// GetSystemInfo 返回系统信息与用量指标：
//   - 数据库计数 / DB 大小读内存缓存（60s TTL，stale-while-revalidate，命中即亚毫秒返回）；
//   - 冷启动先采用 go_cache 已有值（即使过期），真正无缓存才同步计算一次；
//   - 过期或被写操作标记失效时按冷却窗口（默认 30s）异步刷新，避免 9.4M 行 COUNT(*) 阻塞请求；
//   - 媒体大小读 go_cache（缺失时后台异步扫描）。
func (s *SystemService) GetSystemInfo(ctx context.Context) (*SystemInfoResponse, error) {
	if s.repo == nil {
		return nil, errors.New("service: system repo 未初始化")
	}
	counts, dbSize, err := s.systemStats(ctx)
	if err != nil {
		return nil, err
	}
	dbVersion, _ := s.repo.SQLiteVersion(ctx)
	videosSize, videosCached := s.readCachedMediaSize(ctx, "stat_videos_size")
	imagesSize, imagesCached := s.readCachedMediaSize(ctx, "stat_images_size")
	if !videosCached || !imagesCached {
		s.triggerMediaScan()
	}

	appVersion := strings.TrimSpace(s.cfg.AppVersion)
	if appVersion == "" {
		appVersion = "1.0.0"
	}
	tz := strings.TrimSpace(s.cfg.AppTimezone)
	if tz == "" {
		tz = "Asia/Shanghai"
	}
	loc := storage.DefaultLocation()
	if l, err := time.LoadLocation(tz); err == nil {
		loc = l
	}
	return &SystemInfoResponse{
		AppVersion:      appVersion,
		GoVersion:       runtime.Version(),
		GoOS:            runtime.GOOS,
		GoArch:          runtime.GOARCH,
		NumCPU:          runtime.NumCPU(),
		GoMaxProcs:      runtime.GOMAXPROCS(0),
		PHPVersion:      runtime.Version(),
		PHPSAPI:         "go",
		PHPCliVersion:   runtime.Version(),
		LaravelVersion:  "11.x",
		DatabaseVersion: dbVersion,
		Timezone:        tz,
		TimeNow:         s.now().In(loc).Format("2006-01-02 15:04:05"),
		DatabaseUsage: DatabaseUsageJSON{
			FavoriteLists: counts.FavoriteLists,
			Videos:        counts.Videos,
			VideoParts:    counts.VideoParts,
			Danmaku:       counts.Danmaku,
			Comments:      counts.Comments,
			Emotes:        counts.Emotes,
			DbSize:        formatSystemBytes(dbSize),
		},
		MediaUsage: MediaUsageJSON{
			VideosSize: formatSystemBytes(videosSize),
			ImagesSize: formatSystemBytes(imagesSize),
		},
	}, nil
}

func measureDirSize(ctx context.Context, dir string) (int64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	info, err := os.Stat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	if !info.IsDir() {
		return 0, nil
	}
	var total int64
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if fi, err := d.Info(); err == nil && fi.Mode().IsRegular() {
			total += fi.Size()
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return total, nil
}

// 系统统计缓存参数：/api/system/info 的冷路径（SELECT COUNT(*) FROM comments，9.4M 行）
// 只允许在内存与 go_cache 都缺失时才同步执行，其余情况一律 stale-while-revalidate。
const (
	systemStatsMemoryTTL       = 60 * time.Second  // 内存缓存软过期
	systemStatsGoCacheTTL      = 300 * time.Second // go_cache 持久化 TTL
	systemStatsRefreshCooldown = 30 * time.Second  // 写操作失效后的最短刷新间隔（防抖）
	systemStatsRefreshTimeout  = 2 * time.Minute   // 单次异步刷新超时
)

// 系统统计缓存键（与 CalcSystemStats / 定时任务 / CLI 保持一致）。
var systemCountCacheKeys = []struct {
	key string
	dst func(*storage.SystemCounts) *int64
}{
	{queue.CacheKeyStatFavoriteLists, func(c *storage.SystemCounts) *int64 { return &c.FavoriteLists }},
	{queue.CacheKeyStatVideos, func(c *storage.SystemCounts) *int64 { return &c.Videos }},
	{queue.CacheKeyStatVideoParts, func(c *storage.SystemCounts) *int64 { return &c.VideoParts }},
	{queue.CacheKeyStatDanmaku, func(c *storage.SystemCounts) *int64 { return &c.Danmaku }},
	{queue.CacheKeyStatComments, func(c *storage.SystemCounts) *int64 { return &c.Comments }},
	{queue.CacheKeyStatEmotes, func(c *storage.SystemCounts) *int64 { return &c.Emotes }},
}

func systemStatsCacheKeyList() []string {
	keys := make([]string, 0, len(systemCountCacheKeys)+1)
	for _, item := range systemCountCacheKeys {
		keys = append(keys, item.key)
	}
	return append(keys, queue.CacheKeyStatDBSize)
}

// systemStats 返回（计数, DB 大小）：内存命中即返回并按需触发异步刷新；
// 冷启动先采用 go_cache 旧值；真正无缓存才同步计算一次（statsLoadMu 单飞）。
func (s *SystemService) systemStats(ctx context.Context) (storage.SystemCounts, int64, error) {
	if counts, dbSize, have, needRefresh := s.peekSystemStats(); have {
		if needRefresh {
			s.tryStartSystemStatsRefresh()
		}
		return counts, dbSize, nil
	}
	if counts, dbSize, ok := s.loadSystemStatsFromGoCache(ctx); ok {
		s.storeSystemStatsMemory(counts, dbSize)
		return counts, dbSize, nil
	}
	s.statsLoadMu.Lock()
	defer s.statsLoadMu.Unlock()
	if counts, dbSize, have, _ := s.peekSystemStats(); have {
		return counts, dbSize, nil
	}
	live, err := s.repo.Counts(ctx)
	if err != nil {
		return storage.SystemCounts{}, 0, err
	}
	dbSize, _ := s.repo.LiveDatabaseSize(ctx)
	s.persistSystemStats(ctx, live, dbSize)
	return live, dbSize, nil
}

func (s *SystemService) publishedSinceLastLoad() bool {
	s.statsMu.Lock()
	pubGen := s.statsPubGen
	s.statsMu.Unlock()
	return pubGen != queue.SystemStatsPublishGeneration()
}

// peekSystemStats 返回内存缓存快照与是否需要刷新（过期或被写操作标记失效）。
func (s *SystemService) peekSystemStats() (storage.SystemCounts, int64, bool, bool) {
	s.statsMu.Lock()
	defer s.statsMu.Unlock()
	if !s.statsHave {
		return storage.SystemCounts{}, 0, false, true
	}
	stale := s.statsGen != queue.SystemStatsGeneration() || s.now().Sub(s.statsLoadedAt) >= s.statsTTL
	return s.statsCounts, s.statsDBSize, true, stale
}

func (s *SystemService) storeSystemStatsMemory(counts storage.SystemCounts, dbSize int64) {
	s.statsMu.Lock()
	s.statsHave = true
	s.statsCounts = counts
	s.statsDBSize = dbSize
	s.statsLoadedAt = s.now()
	s.statsGen = queue.SystemStatsGeneration()
	s.statsPubGen = queue.SystemStatsPublishGeneration()
	s.statsMu.Unlock()
}

// loadSystemStatsFromGoCache 读取 go_cache 中的统计（忽略 TTL：陈旧值优于阻塞请求）。
func (s *SystemService) loadSystemStatsFromGoCache(ctx context.Context) (storage.SystemCounts, int64, bool) {
	return s.readSystemStatsFromGoCache(ctx, s.repo.ReadCacheInt64AnyBatch)
}

// loadFreshSystemStatsFromGoCache 仅在 6 项计数均未过期时采用（用于定时任务/CLI 刚写入的统计）。
func (s *SystemService) loadFreshSystemStatsFromGoCache(ctx context.Context) (storage.SystemCounts, int64, bool) {
	return s.readSystemStatsFromGoCache(ctx, s.repo.ReadCacheInt64Batch)
}

func (s *SystemService) readSystemStatsFromGoCache(
	ctx context.Context,
	read func(context.Context, []string) (map[string]int64, error),
) (storage.SystemCounts, int64, bool) {
	values, err := read(ctx, systemStatsCacheKeyList())
	if err != nil || len(values) == 0 {
		return storage.SystemCounts{}, 0, false
	}
	var counts storage.SystemCounts
	for _, item := range systemCountCacheKeys {
		v, ok := values[item.key]
		if !ok {
			return storage.SystemCounts{}, 0, false
		}
		*item.dst(&counts) = v
	}
	dbSize, ok := values[queue.CacheKeyStatDBSize]
	if !ok {
		dbSize, _ = s.repo.LiveDatabaseSize(ctx)
	}
	return counts, dbSize, true
}

// persistSystemStats 写入内存缓存 + go_cache（单事务批量 + 300s TTL）并记录刷新时间。
func (s *SystemService) persistSystemStats(ctx context.Context, counts storage.SystemCounts, dbSize int64) {
	values := make(map[string]int64, len(systemCountCacheKeys)+1)
	for _, item := range systemCountCacheKeys {
		values[item.key] = *item.dst(&counts)
	}
	values[queue.CacheKeyStatDBSize] = dbSize
	_ = s.repo.WriteCacheInt64BatchWithTTL(ctx, values, systemStatsGoCacheTTL)
	s.markSystemStatsRefreshed(counts, dbSize)
}

func (s *SystemService) markSystemStatsRefreshed(counts storage.SystemCounts, dbSize int64) {
	s.statsMu.Lock()
	s.statsLastRefresh = s.now()
	s.statsHave = true
	s.statsCounts = counts
	s.statsDBSize = dbSize
	s.statsLoadedAt = s.now()
	s.statsGen = queue.SystemStatsGeneration()
	s.statsPubGen = queue.SystemStatsPublishGeneration()
	s.statsMu.Unlock()
}

// tryStartSystemStatsRefresh 以 single-flight + 冷却防抖启动异步统计刷新（绝不阻塞调用方）。
func (s *SystemService) tryStartSystemStatsRefresh() {
	if s.repo == nil {
		return
	}
	s.statsMu.Lock()
	if s.statsRefreshing {
		s.statsMu.Unlock()
		return
	}
	if !s.statsLastRefresh.IsZero() && s.now().Sub(s.statsLastRefresh) < s.statsCooldown {
		s.statsMu.Unlock()
		return
	}
	s.statsRefreshing = true
	s.statsMu.Unlock()

	go func() {
		defer func() {
			s.statsMu.Lock()
			s.statsRefreshing = false
			s.statsMu.Unlock()
		}()
		base := s.lifecycleCtx
		if base == nil {
			base = context.Background()
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(base), systemStatsRefreshTimeout)
		defer cancel()
		if err := s.refreshSystemStats(ctx, false); err != nil && s.log != nil {
			s.log.Warn("刷新系统统计缓存失败", "error", err)
		}
	}()
}

// refreshSystemStats 重新计算并写入统计缓存；force=false 时若检测到「定时任务/CLI 刚刚
// 全量重算并发布（MarkSystemStatsPublished）」，则直接采用 go_cache 中的新值，避免重复 COUNT(*)。
func (s *SystemService) refreshSystemStats(ctx context.Context, force bool) error {
	if s.repo == nil {
		return errors.New("service: system repo 未初始化")
	}
	if !force && s.publishedSinceLastLoad() {
		if counts, dbSize, ok := s.loadFreshSystemStatsFromGoCache(ctx); ok {
			s.markSystemStatsRefreshed(counts, dbSize)
			return nil
		}
	}
	counts, err := s.repo.Counts(ctx)
	if err != nil {
		return err
	}
	dbSize, _ := s.repo.LiveDatabaseSize(ctx)
	s.persistSystemStats(ctx, counts, dbSize)
	return nil
}

// readCachedMediaSize 仅读取 go_cache 中未过期的媒体目录大小（不触发同步扫盘）。
func (s *SystemService) readCachedMediaSize(ctx context.Context, cacheKey string) (int64, bool) {
	if s.repo == nil {
		return 0, false
	}
	v, ok, err := s.repo.ReadCacheInt64(ctx, cacheKey)
	if err != nil || !ok {
		return 0, false
	}
	return v, true
}

// triggerMediaScan 启动带 CAS 防重入保护的后台媒体目录扫描（同一时刻最多一个 goroutine）。
func (s *SystemService) triggerMediaScan() {
	if s.repo == nil || s.dirSizeFn == nil {
		return
	}
	if !s.scanRunning.CompareAndSwap(false, true) {
		return
	}
	s.scanWG.Add(1)
	go func() {
		defer s.scanRunning.Store(false)
		defer s.scanWG.Done()
		s.scanMu.Lock()
		defer s.scanMu.Unlock()
		ctx := s.lifecycleCtx
		if ctx == nil {
			ctx = context.Background()
		}
		if ctx.Err() != nil {
			return
		}
		_ = s.RefreshMediaSizes(ctx)
	}()
}

// WaitBackgroundScan 等待当前后台扫盘 goroutine 结束（测试/优雅停机辅助，受 ctx 限制）。
func (s *SystemService) WaitBackgroundScan(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		s.scanWG.Wait()
		close(done)
	}()
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// RefreshMediaSizes 同步计算 videos/images 目录字节数并写入带 TTL 的 go_cache（供后台扫描与 Phase 3 定时任务使用）。
func (s *SystemService) RefreshMediaSizes(ctx context.Context) error {
	if s.repo == nil {
		return errors.New("service: system repo 未初始化")
	}
	if s.dirSizeFn == nil {
		return errors.New("service: dirSizeFn 未初始化")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	videos, err := s.dirSizeFn(ctx, filepath.Join(s.storagePub, "videos"))
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.repo.WriteCacheInt64WithTTL(ctx, "stat_videos_size", videos, s.mediaCacheTTL); err != nil {
		return err
	}
	images, err := s.dirSizeFn(ctx, filepath.Join(s.storagePub, "images"))
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.repo.WriteCacheInt64WithTTL(ctx, "stat_images_size", images, s.mediaCacheTTL)
}

// CalcSystemStats 同步重算数据库计数缓存（强制重算，跳过 go_cache 复用），
// 并触发后台媒体目录大小刷新（不阻塞 HTTP 线程）。
func (s *SystemService) CalcSystemStats(ctx context.Context) error {
	if s.repo == nil {
		return errors.New("service: system repo 未初始化")
	}
	if err := s.refreshSystemStats(ctx, true); err != nil {
		return err
	}
	s.triggerMediaScan()
	return nil
}

// CookieContent 返回 cookies_content 的 JSON 二次解码文本。
func (s *SystemService) CookieContent(ctx context.Context) (string, bool, error) {
	if s.settings == nil {
		return "", false, errors.New("service: settings repo 未初始化")
	}
	return s.settings.GetCookiesContent(ctx)
}

// CookieExists 判断 cookies_content 是否非空。
func (s *SystemService) CookieExists(ctx context.Context) (bool, error) {
	content, ok, err := s.CookieContent(ctx)
	if err != nil || !ok {
		return false, err
	}
	return strings.TrimSpace(content) != "", nil
}

// SaveCookieContent 以 JSON 字符串写入 cookies_content（强制 json.Marshal）。
func (s *SystemService) SaveCookieContent(ctx context.Context, content string) error {
	if s.settings == nil {
		return errors.New("service: settings repo 未初始化")
	}
	return s.settings.UpsertPartial(ctx, map[string]any{
		string(storage.SettingCookiesContent): content,
	})
}

// EnqueueUpdateFavList 在 Cookie 上传有效后入队收藏夹同步任务。
func (s *SystemService) EnqueueUpdateFavList(ctx context.Context) error {
	if s.repo == nil {
		return errors.New("service: system repo 未初始化")
	}
	return s.repo.EnqueueJob(ctx, "default", "update_fav_list", map[string]any{}, 3)
}

// Settings 返回设置仓库（供 API 层校验后写入）。
func (s *SystemService) Settings() *storage.SettingsRepo { return s.settings }

// Logger 返回进程日志器。
func (s *SystemService) Logger() *logger.Logger { return s.log }

// GetSettings 返回 22 个预设键与 DB 真值合并结果。
func (s *SystemService) GetSettings(ctx context.Context) (map[string]any, error) {
	if s.settings == nil {
		return nil, errors.New("service: settings repo 未初始化")
	}
	return s.settings.GetAllPresets(ctx)
}

// SaveSettings 仅 upsert values 中出现的键（调用方负责校验）。
func (s *SystemService) SaveSettings(ctx context.Context, values map[string]any) error {
	if s.settings == nil {
		return errors.New("service: settings repo 未初始化")
	}
	return s.settings.UpsertPartial(ctx, values)
}

// GetSettingString 读取 JSON 字符串设置；missing 时返回 ok=false。
func (s *SystemService) GetSettingString(ctx context.Context, key storage.SettingKey) (string, bool, error) {
	if s.settings == nil {
		return "", false, errors.New("service: settings repo 未初始化")
	}
	return s.settings.GetString(ctx, key)
}
