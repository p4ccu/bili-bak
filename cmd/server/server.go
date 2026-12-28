package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/p4ccu/bili-bak/internal/api"
	"github.com/p4ccu/bili-bak/internal/cli"
	"github.com/p4ccu/bili-bak/internal/config"
	"github.com/p4ccu/bili-bak/internal/jobs"
	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/service"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// serve 启动完整常驻服务并阻塞直到 ctx 取消（SIGINT/SIGTERM 或测试取消）后执行优雅停机。
// ready 非空时在开始监听后发送实际监听地址（测试可传 PORT=0 获取随机端口）。
func serve(ctx context.Context, cfg *config.Config, log *logger.Logger, ready chan<- string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if log == nil {
		log = logger.New(io.Discard, slog.LevelInfo)
	}
	db, err := storage.NewDBManager(storage.DBConfig{
		MainPath: cfg.DBPath, CommentsPath: cfg.CommentsDBPath, MarkerPath: cfg.CommentsDBMarker,
	})
	if err != nil {
		return err
	}
	closed := false
	defer func() {
		if !closed {
			if cerr := db.Close(); cerr != nil {
				log.Error("关闭数据库连接池失败", "error", cerr)
			}
		}
	}()
	initCtx, cancelInit := context.WithTimeout(ctx, 10*time.Second)
	err = db.EnsureOperationalTables(initCtx)
	cancelInit()
	if err != nil {
		return err
	}

	settings := storage.NewSettingsRepo(db)
	cache := queue.NewCacheStore(db)
	locks := queue.NewLockStore(db)

	websiteID := ""
	if cfg.WebsiteID != "" {
		readCtx, cancelRead := context.WithTimeout(ctx, 5*time.Second)
		value, ok, getErr := settings.GetString(readCtx, storage.SettingUsageAnalyticsEnabled)
		cancelRead()
		if getErr != nil {
			log.Warn("读取 usage_analytics_enabled 失败，跳过 umami 注入", "error", getErr)
		} else if ok && value == "on" {
			websiteID = cfg.WebsiteID
		}
	}

	pool, err := queue.NewPool(db, queue.NewRegistry(), queue.PoolOptions{Logger: log})
	if err != nil {
		return err
	}
	cliReg := cli.NewRegistry(cli.Deps{
		DB: db, Config: cfg, Logger: log, Settings: settings, Cache: cache, Locks: locks, Pool: pool,
	})
	sched, err := queue.NewScheduler(queue.SchedulerOptions{Settings: settings, Locks: locks, Logger: log})
	if err != nil {
		return err
	}
	deps := jobs.NewDeps(db, cfg, log)
	deps.Settings = settings
	deps.Cache = cache
	deps.Locks = locks
	deps.Pool = pool
	deps.Queue = pool
	deps.Scheduler = sched
	deps.CommandRunner = func(c context.Context, command string, args []string, out io.Writer) error {
		return cliReg.Run(c, command, args, out)
	}
	if err := jobs.RegisterAll(pool, deps); err != nil {
		return err
	}

	sysSvc := service.NewSystemService(service.SystemServiceDeps{
		DB: db, Config: cfg, Logger: log, Context: ctx,
		StoragePublic: cfg.StoragePublicPath, CLIRegistry: cliReg,
	})
	router := api.NewRouter(api.RouterDeps{
		Cfg: cfg, Logger: log, Tickets: api.NewTicketManager(cfg.AppKey), DB: db,
		WebsiteID: websiteID, Context: ctx, Scheduler: sched, SystemService: sysSvc,
	})
	ln, err := net.Listen("tcp", ":"+cfg.Port)
	if err != nil {
		return fmt.Errorf("监听端口 %s 失败: %w", cfg.Port, err)
	}
	srv := &http.Server{
		Handler:           router,
		ReadHeaderTimeout: 15 * time.Second,
		// 不设 WriteTimeout：媒体 Range 下载与 SSE 日志流需要长时写出。
	}

	runtimeCtx, runtimeCancel := context.WithCancel(context.Background())
	defer runtimeCancel()
	if err := pool.Start(runtimeCtx); err != nil {
		_ = ln.Close()
		return err
	}
	if err := sched.Start(runtimeCtx); err != nil {
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = pool.Shutdown(stopCtx)
		cancel()
		_ = ln.Close()
		return err
	}
	// 启动预热系统统计缓存（数据库计数 + 触发后台媒体目录扫描）：客户端请求直接命中缓存。
	warmStatsCtx, cancelWarmStats := context.WithTimeout(ctx, 30*time.Second)
	if err := sysSvc.CalcSystemStats(warmStatsCtx); err != nil && ctx.Err() == nil {
		log.Warn("启动预热系统统计缓存失败，使用后台扫盘兜底", "error", err)
		go func() {
			scanCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			_ = sysSvc.RefreshMediaSizes(scanCtx)
		}()
	}
	cancelWarmStats()

	mainPath, commentsPath, markerPath := db.Paths()
	log.Info("bili-bak server starting",
		"addr", ln.Addr().String(),
		"base_path", cfg.BasePath(),
		"timezone", cfg.AppTimezone,
		"db", mainPath,
		"comments_db", commentsPath,
		"comments_db_split", db.SplitActive(),
		"split_marker", markerPath,
	)
	serveErr := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
			return
		}
		serveErr <- nil
	}()
	if ready != nil {
		select {
		case ready <- ln.Addr().String():
		default:
		}
	}

	select {
	case <-ctx.Done():
		log.Info("收到退出信号，开始优雅停机")
	case err := <-serveErr:
		if err != nil {
			shutdownServer(log, srv, sched, pool, sysSvc, db, runtimeCancel, &closed)
			return fmt.Errorf("HTTP 服务异常退出: %w", err)
		}
	}
	return shutdownServer(log, srv, sched, pool, sysSvc, db, runtimeCancel, &closed)
}
