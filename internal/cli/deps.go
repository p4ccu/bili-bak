package cli

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/p4ccu/bili-bak/internal/bilibili"
	"github.com/p4ccu/bili-bak/internal/config"
	"github.com/p4ccu/bili-bak/internal/jobs"
	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/media"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// Deps 是 CLI 命令执行所需依赖；除 DB 外均可缺省（normalize 自动补齐）。
type Deps struct {
	DB             *storage.DBManager
	Config         *config.Config
	Logger         *logger.Logger
	Settings       *storage.SettingsRepo
	Cache          *queue.CacheStore
	Locks          *queue.LockStore
	Pool           *queue.Pool
	Bilibili       *bilibili.Client
	HTTPClient     *http.Client
	Transcoder     *media.Transcoder
	ImageOptimizer *media.ImageOptimizer
	Now            func() time.Time

	StoragePublic    string
	StorageApp       string
	DanmakuPath      string
	HumanReadableDir string

	FFmpegBinary string
	YTDLPBinary  string
	DeviceProbe  *media.DeviceProbe
}

func (d Deps) normalize() Deps {
	out := d
	if out.Config == nil {
		out.Config = &config.Config{}
	}
	if out.Now == nil {
		out.Now = time.Now
	}
	if out.Settings == nil && out.DB != nil {
		out.Settings = storage.NewSettingsRepo(out.DB)
	}
	if out.Cache == nil && out.DB != nil {
		out.Cache = queue.NewCacheStore(out.DB)
	}
	if out.Locks == nil && out.DB != nil {
		out.Locks = queue.NewLockStore(out.DB)
	}
	if out.Logger == nil {
		out.Logger = logger.New(io.Discard, slog.LevelInfo)
	}
	pub := strings.TrimSpace(out.StoragePublic)
	if pub == "" {
		pub = strings.TrimSpace(out.Config.StoragePublicPath)
	}
	if pub == "" {
		pub = filepath.Join("storage", "app", "public")
	}
	if abs, err := filepath.Abs(pub); err == nil {
		pub = abs
	}
	out.StoragePublic = pub

	app := strings.TrimSpace(out.StorageApp)
	if app == "" {
		app = strings.TrimSpace(out.Config.StorageAppPath)
	}
	if app == "" {
		app = filepath.Dir(pub)
	}
	if abs, err := filepath.Abs(app); err == nil {
		app = abs
	}
	out.StorageApp = app

	dm := strings.TrimSpace(out.DanmakuPath)
	if dm == "" {
		dm = strings.TrimSpace(out.Config.DanmakuPath)
	}
	if dm == "" {
		dm = filepath.Join(pub, media.DanmakuDirName)
	}
	if abs, err := filepath.Abs(dm); err == nil {
		dm = abs
	}
	out.DanmakuPath = dm

	hr := strings.TrimSpace(out.HumanReadableDir)
	if hr == "" {
		hr = strings.TrimSpace(out.Config.HumanReadableDir)
	}
	if hr == "" {
		hr = filepath.Join(pub, media.MediasDirName)
	}
	if abs, err := filepath.Abs(hr); err == nil {
		hr = abs
	}
	out.HumanReadableDir = hr

	if out.HTTPClient == nil {
		out.HTTPClient = &http.Client{Timeout: 15 * time.Second}
	}
	if out.FFmpegBinary == "" {
		out.FFmpegBinary = envFirst("FFMPEG_BIN", "FFMPEG_PATH", "FFMPEG_BINARY")
	}
	if out.Bilibili == nil && out.Settings != nil {
		bcfg := bilibili.Config{
			CookieProvider: bilibili.NewSettingsCookieProvider(out.Settings),
			HTTPClient:     out.HTTPClient,
			Timezone:       out.Config.AppTimezone,
			Logger:         out.Logger.Slog(),
			IgnoreCookies:  envTruthy("BILIBILI_IGNORE_COOKIES"),
			BreakerCfg: &bilibili.BreakerConfig{
				OnTrip: jobs.NewRiskControlHook(jobs.RiskControlHookOptions{
					DB: out.DB, Cache: out.Cache, Now: out.Now, Logger: out.Logger,
					Enqueue: func(ctx context.Context, req queue.EnqueueRequest) (queue.EnqueueResult, error) {
						return out.enqueue(ctx, req)
					},
				}),
			},
		}
		if out.Cache != nil {
			bcfg.SuspendUntil = func(ctx context.Context) (time.Time, bool) {
				raw, ok, err := out.Cache.Get(ctx, queue.CacheKeyBilibiliSuspend)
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
		out.Bilibili = bilibili.NewClient(bcfg)
	}
	if out.Transcoder == nil {
		out.Transcoder = media.NewTranscoder(media.TranscoderOptions{
			FFmpegPath: out.FFmpegBinary, PublicRoot: out.StoragePublic, Logger: out.Logger,
		})
	}
	if out.ImageOptimizer == nil {
		out.ImageOptimizer = media.NewFFmpegImageOptimizer(out.FFmpegBinary, nil, out.Logger)
	}
	return out
}

func (d Deps) jobsDeps() jobs.Deps {
	return jobs.Deps{
		DB: d.DB, Config: d.Config, Logger: d.Logger, Bilibili: d.Bilibili,
		Settings: d.Settings, Cache: d.Cache, Locks: d.Locks, Pool: d.Pool,
		Now: d.Now, HTTPClient: d.HTTPClient,
		Transcoder: d.Transcoder, ImageOptimizer: d.ImageOptimizer,
		StoragePublic: d.StoragePublic, StorageApp: d.StorageApp,
		DanmakuPath: d.DanmakuPath, HumanReadableDir: d.HumanReadableDir,
		YTDLPBinary: d.YTDLPBinary, FFmpegBinary: d.FFmpegBinary,
	}
}

func (d Deps) probe() media.DeviceProbe {
	if d.DeviceProbe != nil {
		return *d.DeviceProbe
	}
	return media.DefaultDeviceProbe()
}

func (d Deps) nowString() string {
	loc := storage.DefaultLocation()
	if loc == nil {
		loc = time.Local
	}
	return d.Now().In(loc).Format("2006-01-02 15:04:05")
}

func (d Deps) enqueue(ctx context.Context, req queue.EnqueueRequest) (queue.EnqueueResult, error) {
	if d.Pool != nil {
		return d.Pool.Enqueue(ctx, req)
	}
	if d.DB == nil {
		return queue.EnqueueResult{}, errors.New("cli: DB 未初始化，无法入队任务")
	}
	return queue.NewJobStore(d.DB).Enqueue(ctx, req)
}

func (d Deps) requireDB() error {
	if d.DB == nil {
		return errors.New("cli: DB 未初始化")
	}
	return nil
}

func (d Deps) logInfo(msg string, args ...any) {
	if d.Logger != nil {
		d.Logger.Info(msg, args...)
	}
}

func (d Deps) logWarn(msg string, args ...any) {
	if d.Logger != nil {
		d.Logger.Warn(msg, args...)
	}
}

func storageLocation() *time.Location {
	if loc := storage.DefaultLocation(); loc != nil {
		return loc
	}
	return time.Local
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
