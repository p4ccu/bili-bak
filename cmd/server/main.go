// Command server 是 mybili 单二进制总入口（Phase 3.5B）：
//   - 无子命令或 `bili-bak serve`：启动完整常驻服务（HTTP API + /storage + SPA + Worker Pool + 18 项动态调度）；
//   - `bili-bak <command> [flags...]`：仅初始化配置/日志/双库与 CLI Registry，执行 29 条运维子命令之一后按退出码退出；
//   - `bili-bak help` / `--help` / `list`：打印全部 29 条运维子命令清单（不要求数据库存在）。
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/p4ccu/bili-bak/internal/cli"
	"github.com/p4ccu/bili-bak/internal/config"
	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/storage"
)

func main() {
	os.Exit(runMain(os.Args[1:], os.Stdout, os.Stderr))
}

// runMain 是可测试的统一入口：返回进程退出码（0 成功 / 非 0 失败）。
func runMain(args []string, stdout, stderr io.Writer) int {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	if len(args) > 0 {
		switch strings.ToLower(strings.TrimSpace(args[0])) {
		case "help", "--help", "-h", "list":
			// 帮助不依赖数据库/配置：即使主库尚不存在也能列出 29 条子命令。
			reg := cli.NewRegistry(cli.Deps{})
			_ = reg.Execute(context.Background(), args, stdout)
			return 0
		}
	}
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(stderr, "加载配置失败: %v\n", err)
		return 1
	}
	loc, err := time.LoadLocation(cfg.AppTimezone)
	if err != nil {
		fmt.Fprintf(stderr, "加载时区 %q 失败: %v\n", cfg.AppTimezone, err)
		return 1
	}
	time.Local = loc
	storage.SetDefaultLocation(loc)

	log := logger.New(stdout, slog.LevelInfo)
	if len(args) > 0 {
		mode := strings.ToLower(strings.TrimSpace(args[0]))
		if mode != "serve" {
			return runCLICommand(cfg, log, args, stdout, stderr)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := serve(ctx, cfg, log, nil); err != nil {
		fmt.Fprintf(stderr, "bili-bak server error: %v\n", err)
		return 1
	}
	return 0
}

// runCLICommand 执行单次运维子命令模式：不绑定 HTTP 端口、不启动常驻 Cron，命令结束后关闭双库连接池。
func runCLICommand(cfg *config.Config, log *logger.Logger, invocation []string, stdout, stderr io.Writer) int {
	db, err := storage.NewDBManager(storage.DBConfig{
		MainPath: cfg.DBPath, CommentsPath: cfg.CommentsDBPath, MarkerPath: cfg.CommentsDBMarker,
	})
	if err != nil {
		fmt.Fprintf(stderr, "打开数据库失败: %v\n", err)
		return 1
	}
	closed := false
	defer func() {
		if !closed {
			if cerr := db.Close(); cerr != nil {
				log.Error("关闭数据库连接池失败", "error", cerr)
			}
		}
	}()
	initCtx, cancelInit := context.WithTimeout(context.Background(), 10*time.Second)
	err = db.EnsureOperationalTables(initCtx)
	cancelInit()
	if err != nil {
		fmt.Fprintf(stderr, "初始化运维表失败: %v\n", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	reg := cli.NewRegistry(cli.Deps{DB: db, Config: cfg, Logger: log})
	if err := reg.Execute(ctx, invocation, stdout); err != nil {
		if errors.Is(err, context.Canceled) {
			fmt.Fprintln(stderr, "命令已被中断")
		} else {
			fmt.Fprintf(stderr, "bili-bak %s 失败: %v\n", strings.Join(invocation, " "), err)
		}
		return 1
	}
	closed = true
	if cerr := db.Close(); cerr != nil {
		log.Error("关闭数据库连接池失败", "error", cerr)
		return 1
	}
	return 0
}
