package main

import (
	"context"
	"net/http"
	"time"

	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/service"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// shutdownServer 按严格顺序执行全栈优雅停机：
//  1. 停止接收新 HTTP 请求并等待在途请求结束（httpServer.Shutdown）；
//  2. 停止 Scheduler 不再触发新定时任务（等待在飞定时任务）；
//  3. 通知 WorkerPool 停止拉取新任务并等待运行中任务退出（超时触发 context cancel，
//     联动杀死 yt-dlp/ffmpeg 子进程组 PGID）；
//  4. WAL checkpoint 后关闭 MainDB 与 CommentDB 读写连接池。
func shutdownServer(
	log *logger.Logger,
	srv *http.Server,
	sched *queue.Scheduler,
	pool *queue.Pool,
	sysSvc *service.SystemService,
	db *storage.DBManager,
	runtimeCancel context.CancelFunc,
	closed *bool,
) error {
	// 1. HTTP 优雅停机
	httpCtx, cancelHTTP := context.WithTimeout(context.Background(), 10*time.Second)
	if err := srv.Shutdown(httpCtx); err != nil {
		log.Error("HTTP 优雅停机失败，强制关闭剩余连接", "error", err)
		_ = srv.Close()
	}
	cancelHTTP()

	// 2. Scheduler 停止触发新定时任务并等待在飞任务
	schedCtx, cancelSched := context.WithTimeout(context.Background(), 10*time.Second)
	if err := sched.Shutdown(schedCtx); err != nil {
		log.Warn("定时调度器停机超时，已取消在飞任务", "error", err)
	}
	cancelSched()

	// 3. WorkerPool 停止拉取新任务并等待运行中任务；超时会取消任务 context（联动 PGID 杀子进程）
	poolCtx, cancelPool := context.WithTimeout(context.Background(), 30*time.Second)
	if err := pool.Shutdown(poolCtx); err != nil {
		log.Warn("Worker Pool 停机超时，已取消运行中任务", "error", err)
	}
	cancelPool()
	if runtimeCancel != nil {
		runtimeCancel()
	}
	if sysSvc != nil {
		scanCtx, cancelScan := context.WithTimeout(context.Background(), 5*time.Second)
		if err := sysSvc.WaitBackgroundScan(scanCtx); err != nil {
			log.Warn("等待后台媒体统计退出超时", "error", err)
		}
		cancelScan()
	}

	// 4. WAL checkpoint 落盘后关闭双库连接池
	ckCtx, cancelCK := context.WithTimeout(context.Background(), 10*time.Second)
	if _, err := db.MainWrite().ExecContext(ckCtx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		log.Warn("主库 WAL checkpoint 失败", "error", err)
	}
	if db.SplitActive() {
		if cw, err := db.CommentWriteDB(); err == nil && cw != nil {
			if _, cerr := cw.ExecContext(ckCtx, `PRAGMA wal_checkpoint(TRUNCATE)`); cerr != nil {
				log.Warn("评论库 WAL checkpoint 失败", "error", cerr)
			}
		}
	}
	cancelCK()
	if db != nil {
		if err := db.Close(); err != nil {
			log.Error("关闭数据库连接池失败", "error", err)
		}
		if closed != nil {
			*closed = true
		}
	}
	log.Info("bili-bak server stopped")
	return nil
}
