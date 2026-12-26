// Command server 启动 mybili Go 单二进制后端（Phase 1 底座骨架）。
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/p4ccu/bili-bak/internal/api"
	"github.com/p4ccu/bili-bak/internal/config"
	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/storage"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "bili-bak server error: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("加载配置失败: %w", err)
	}

	// 时区：默认 Asia/Shanghai（APP_TIMEZONE 可覆盖）；time/tzdata 已随 storage 包内嵌。
	loc, err := time.LoadLocation(cfg.AppTimezone)
	if err != nil {
		return fmt.Errorf("加载时区 %q 失败: %w", cfg.AppTimezone, err)
	}
	time.Local = loc
	storage.SetDefaultLocation(loc)

	log := logger.New(os.Stdout, slog.LevelInfo)

	db, err := storage.NewDBManager(storage.DBConfig{
		MainPath:     cfg.DBPath,
		CommentsPath: cfg.CommentsDBPath,
		MarkerPath:   cfg.CommentsDBMarker,
	})
	if err != nil {
		return err
	}
	defer func() {
		if cerr := db.Close(); cerr != nil {
			log.Error("关闭数据库连接池失败", "error", cerr)
		}
	}()

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	initCtx, cancelInit := context.WithTimeout(sigCtx, 10*time.Second)
	err = db.EnsureOperationalTables(initCtx)
	cancelInit()
	if err != nil {
		return err
	}

	// umami 统计脚本：仅当配置 website_id 且 settings.usage_analytics_enabled == "on" 时注入
	websiteID := ""
	if cfg.WebsiteID != "" {
		settings := storage.NewSettingsRepo(db)
		readCtx, cancelRead := context.WithTimeout(sigCtx, 5*time.Second)
		value, ok, getErr := settings.GetString(readCtx, storage.SettingUsageAnalyticsEnabled)
		cancelRead()
		if getErr != nil {
			log.Warn("读取 usage_analytics_enabled 失败，跳过 umami 注入", "error", getErr)
		} else if ok && value == "on" {
			websiteID = cfg.WebsiteID
		}
	}

	router := api.NewRouter(api.RouterDeps{
		Cfg:       cfg,
		Logger:    log,
		Tickets:   api.NewTicketManager(cfg.AppKey),
		DB:        db,
		WebsiteID: websiteID,
		Context:   sigCtx,
	})

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           router,
		ReadHeaderTimeout: 15 * time.Second,
		// 不设 WriteTimeout：媒体 Range 下载与后续 SSE 日志流需要长时写出。
	}

	mainPath, commentsPath, markerPath := db.Paths()
	log.Info("bili-bak server starting",
		"addr", srv.Addr,
		"base_path", cfg.BasePath(),
		"timezone", cfg.AppTimezone,
		"db", mainPath,
		"comments_db", commentsPath,
		"comments_db_split", db.SplitActive(),
		"split_marker", markerPath,
	)

	serveErr := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
			return
		}
		serveErr <- nil
	}()

	select {
	case <-sigCtx.Done():
		log.Info("收到退出信号，开始优雅停机")
	case err := <-serveErr:
		if err != nil {
			return fmt.Errorf("HTTP 服务异常退出: %w", err)
		}
		return nil
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShutdown()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("优雅停机失败", "error", err)
		return err
	}
	log.Info("bili-bak server stopped")
	return nil
}
