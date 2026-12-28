// Package jobs 实现 Phase 3.5A 的全部 21 个业务 Job 与 18 项动态定时任务接线。
// 本包单向依赖 storage / bilibili / media / queue / config / logger。
package jobs

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/bilibili"
	"github.com/p4ccu/bili-bak/internal/config"
	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/media"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// Deps 是 jobs 包全部业务处理器与调度任务所需的依赖集合。
// 仅 DB 为必填；其余缺失项在 normalize 中按 Config/Settings 自动补齐（便于单测注入）。
type Deps struct {
	DB      *storage.DBManager
	Config  *config.Config
	Logger  *logger.Logger
	Runners media.ProcessRunner // 可选：注入 yt-dlp / ffmpeg 假进程

	// Bilibili 客户端（三个别名任一非空即可，便于测试注入指向 httptest 上游的 Client）。
	Bilibili       *bilibili.Client
	BilibiliClient *bilibili.Client
	Client         *bilibili.Client
	Bili           *bilibili.Client

	// 引擎依赖。
	Settings       *storage.SettingsRepo
	Cache          *queue.CacheStore
	Locks          *queue.LockStore
	Pool           *queue.Pool
	Queue          *queue.Pool
	Notifier       *queue.Notifier
	Telegram       *queue.TelegramSender
	Mail           *queue.MailSender
	DownloadQueue  *queue.DownloadQueueCoordinator
	Scheduler      *queue.Scheduler
	YTDLP          *media.YTDLP
	Transcoder     *media.Transcoder
	ImageOptimizer *media.ImageOptimizer

	HTTPClient *http.Client
	Now        func() time.Time

	// CommandRunner 是 run_cli_command 任务的执行器（由 main 绑定 internal/cli.Registry）。
	CommandRunner func(ctx context.Context, command string, args []string, out io.Writer) error

	// 路径（缺省从 Config 推导）。
	StoragePublic    string
	PublicRoot       string
	StorageApp       string
	DanmakuPath      string
	DanmakuBasePath  string
	HumanReadableDir string

	// 可执行文件路径（测试/部署覆盖）。
	YTDLPBinary  string
	FFmpegBinary string

	// normalize 后的私有字段。
	now         func() time.Time
	publicRoot  string
	storageApp  string
	danmakuPath string
	humanDir    string
	enqueuer    queue.JobEnqueuer
}

func envTruthy(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "on", "yes":
		return true
	default:
		return false
	}
}

func envFirst(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

// normalize 返回补齐默认依赖后的副本（不修改调用方传入的值）。
func (d Deps) normalize(pool *queue.Pool) *Deps {
	out := d
	if out.Config == nil {
		out.Config = &config.Config{}
	}
	if out.Now == nil {
		out.Now = time.Now
	}
	if out.DB != nil {
		if out.Settings == nil {
			out.Settings = storage.NewSettingsRepo(out.DB)
		}
		if out.Cache == nil {
			out.Cache = queue.NewCacheStore(out.DB)
		}
		if out.Locks == nil {
			out.Locks = queue.NewLockStore(out.DB)
		}
		if out.DownloadQueue == nil {
			out.DownloadQueue = queue.NewDownloadQueueCoordinator(out.DB)
		}
	}
	if out.Queue == nil {
		out.Queue = pool
	}
	if out.Pool == nil {
		out.Pool = out.Queue
	}
	if out.Pool != nil {
		out.enqueuer = out.Pool
	}
	if out.enqueuer == nil && out.DB != nil {
		out.enqueuer = jobStoreEnqueuer{db: out.DB}
	}

	if out.StoragePublic != "" {
		out.publicRoot = out.StoragePublic
	} else if strings.TrimSpace(out.PublicRoot) != "" {
		out.publicRoot = out.PublicRoot
	} else if strings.TrimSpace(out.Config.StoragePublicPath) != "" {
		out.publicRoot = out.Config.StoragePublicPath
	} else {
		out.publicRoot = filepath.Join("storage", "app", "public")
	}
	if abs, err := filepath.Abs(out.publicRoot); err == nil {
		out.publicRoot = abs
	}

	if out.StorageApp != "" {
		out.storageApp = out.StorageApp
	} else if strings.TrimSpace(out.Config.StorageAppPath) != "" {
		out.storageApp = out.Config.StorageAppPath
	} else {
		out.storageApp = filepath.Dir(out.publicRoot)
	}
	if abs, err := filepath.Abs(out.storageApp); err == nil {
		out.storageApp = abs
	}

	if out.DanmakuPath != "" {
		out.danmakuPath = out.DanmakuPath
	} else if strings.TrimSpace(out.DanmakuBasePath) != "" {
		out.danmakuPath = out.DanmakuBasePath
	} else if strings.TrimSpace(out.Config.DanmakuPath) != "" {
		out.danmakuPath = out.Config.DanmakuPath
	} else {
		out.danmakuPath = filepath.Join(out.publicRoot, media.DanmakuDirName)
	}
	if abs, err := filepath.Abs(out.danmakuPath); err == nil {
		out.danmakuPath = abs
	}

	if out.HumanReadableDir != "" {
		out.humanDir = out.HumanReadableDir
	} else if strings.TrimSpace(out.Config.HumanReadableDir) != "" {
		out.humanDir = out.Config.HumanReadableDir
	} else {
		out.humanDir = filepath.Join(out.publicRoot, media.MediasDirName)
	}
	if abs, err := filepath.Abs(out.humanDir); err == nil {
		out.humanDir = abs
	}

	if out.HTTPClient == nil {
		out.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}

	if out.Telegram == nil && out.Settings != nil {
		out.Telegram = queue.NewTelegramSender(out.Settings, out.Logger, out.HTTPClient)
	}
	if out.Mail == nil && out.Settings != nil {
		out.Mail = queue.NewMailSender(queue.MailSenderDeps{
			Settings: out.Settings, Logger: out.Logger, Enqueuer: out.enqueuer, Now: out.Now,
		})
	} else if out.Mail != nil && out.enqueuer != nil {
		out.Mail.SetEnqueuer(out.enqueuer)
	}

	bili := out.Bilibili
	if bili == nil {
		bili = out.BilibiliClient
	}
	if bili == nil {
		bili = out.Client
	}
	if bili == nil {
		bili = out.Bili
	}
	if bili == nil && out.Settings != nil {
		cfg := bilibili.Config{
			CookieProvider: bilibili.NewSettingsCookieProvider(out.Settings),
			HTTPClient:     out.HTTPClient,
			Timezone:       out.Config.AppTimezone,
		}
		if out.Logger != nil {
			cfg.Logger = out.Logger.Slog()
		}
		cfg.IgnoreCookies = envTruthy("BILIBILI_IGNORE_COOKIES")
		cfg.OnCookieExpired = func(ctx context.Context) {
			out.triggerCookieExpired(ctx)
		}
		cfg.BreakerCfg = &bilibili.BreakerConfig{
			OnTrip: NewRiskControlHook(RiskControlHookOptions{
				DB: out.DB, Cache: out.Cache, Now: out.Now, Logger: out.Logger,
				Enqueue: func(ctx context.Context, req queue.EnqueueRequest) (queue.EnqueueResult, error) {
					return out.enqueue(ctx, req)
				},
			}),
		}
		if out.Cache != nil {
			cfg.SuspendUntil = func(ctx context.Context) (time.Time, bool) {
				return out.suspendUntil(ctx)
			}
		}
		bili = bilibili.NewClient(cfg)
	}
	if bili != nil {
		out.Bilibili = bili
		out.BilibiliClient = bili
		out.Client = bili
		out.Bili = bili
	}

	if out.Notifier == nil && out.Settings != nil {
		out.Notifier = queue.NewNotifier(queue.NotifierDeps{
			Settings: out.Settings,
			Logger:   out.Logger,
			Telegram: out.Telegram,
			Mail:     out.Mail,
			Enqueuer: out.enqueuer,
			Cache:    out.Cache,
			Details:  &notifierDetails{d: &out},
			Now:      out.Now,
		})
	} else if out.Notifier != nil && out.enqueuer != nil {
		// 已注入 Notifier 时保留用户配置（通常其 Enqueuer 已注入）。
	}

	ytdlpBinary := strings.TrimSpace(out.YTDLPBinary)
	if ytdlpBinary == "" {
		ytdlpBinary = envFirst("YTDLP_BIN", "YTDLP_PATH", "YTDLP_BINARY")
	}
	if out.YTDLP == nil {
		opts := media.YTDLPOptions{
			Binary:        ytdlpBinary,
			CookieFile:    media.CookieFilePath(out.storageApp),
			IgnoreCookies: envTruthy("BILIBILI_IGNORE_COOKIES"),
			Runner:        out.Runners,
			Logger:        out.Logger,
		}
		if out.Bilibili != nil {
			opts.OnSuspended = func(_ context.Context) {
				out.Bilibili.Breaker().Trip("yt-dlp 412", "yt-dlp")
			}
		}
		out.YTDLP = media.NewYTDLP(opts)
	} else if out.Bilibili != nil {
		// 注入 YTDLP 时由其自带的 Runner/回调控制。
	}

	ffmpegBinary := strings.TrimSpace(out.FFmpegBinary)
	if ffmpegBinary == "" {
		ffmpegBinary = envFirst("FFMPEG_BIN", "FFMPEG_PATH", "FFMPEG_BINARY")
	}
	if out.Transcoder == nil {
		out.Transcoder = media.NewTranscoder(media.TranscoderOptions{
			FFmpegPath: ffmpegBinary, Runner: out.Runners, PublicRoot: out.publicRoot, Logger: out.Logger,
		})
	}
	if out.ImageOptimizer == nil {
		out.ImageOptimizer = media.NewFFmpegImageOptimizer(ffmpegBinary, out.Runners, out.Logger)
	}

	out.now = out.Now
	return &out
}

// triggerCookieExpired 触发 Cookie 过期通知（24h 去重）。
func (d *Deps) triggerCookieExpired(ctx context.Context) {
	if d == nil || d.Notifier == nil {
		return
	}
	allowed, err := d.Notifier.ShouldNotifyCookieExpired(ctx)
	if err != nil || !allowed {
		return
	}
	_, _ = d.Notifier.EnqueueCookieExpired(ctx)
}

func (d *Deps) logInfo(msg string, args ...any) {
	if d != nil && d.Logger != nil {
		d.Logger.Info(msg, args...)
	}
}

func (d *Deps) logWarn(msg string, args ...any) {
	if d != nil && d.Logger != nil {
		d.Logger.Warn(msg, args...)
	}
}

func (d *Deps) logError(msg string, args ...any) {
	if d != nil && d.Logger != nil {
		d.Logger.Error(msg, args...)
	}
}

func (d *Deps) slog() *slog.Logger {
	if d != nil && d.Logger != nil {
		return d.Logger.Slog()
	}
	return slog.Default()
}

// NewDeps 构造最小依赖集合（其余依赖在 RegisterAll/WireScheduler 时自动补齐）。
func NewDeps(db *storage.DBManager, cfg *config.Config, log *logger.Logger) Deps {
	return Deps{DB: db, Config: cfg, Logger: log}
}
