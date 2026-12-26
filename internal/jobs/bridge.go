package jobs

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/p4ccu/bili-bak/internal/queue"
)

// 本文件向 internal/cli 暴露既有业务 Job 处理器的同步执行入口，
// 避免 CLI 与 jobs 包互相依赖（jobs 不导入 cli）。

// RunJobOnce 同步执行单个已注册任务类型（用于 CLI 运维命令复用既有业务语义）。
func RunJobOnce(ctx context.Context, deps Deps, jobType string, payload any) error {
	d := deps.normalize(deps.Pool)
	handlers := make(map[string]queue.HandlerFunc)
	for k, fn := range coreHandlers(d) {
		handlers[k] = fn
	}
	for k, fn := range opsHandlers(d) {
		handlers[k] = fn
	}
	fn, ok := handlers[jobType]
	if !ok {
		return fmt.Errorf("jobs: 未注册任务处理器 %s", jobType)
	}
	encoded := []byte("{}")
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("jobs: 编码任务 payload 失败: %w", err)
		}
		encoded = b
	}
	job := &queue.Job{Type: jobType, Queue: queue.QueueDefault, Payload: encoded, MaxAttempts: 1}
	return fn(ctx, job)
}

// RunProcessDownloadQueue 同步执行一次 app:process-download-queue 语义。
func RunProcessDownloadQueue(ctx context.Context, deps Deps) error {
	d := deps.normalize(deps.Pool)
	return d.processDownloadQueue(ctx)
}

// RunCalculateSystemStats 同步重算全部系统统计缓存（app:calculate-system-stats）。
func RunCalculateSystemStats(ctx context.Context, deps Deps) error {
	d := deps.normalize(deps.Pool)
	return d.calculateSystemStats(ctx)
}

// RunFixFreezeStatus 同步执行冻结状态修复（app:fix-freeze-status）。
func RunFixFreezeStatus(ctx context.Context, deps Deps) error {
	d := deps.normalize(deps.Pool)
	return d.fixFreezeStatus(ctx)
}

// RunUpdateNoPartsValidVideo 同步执行无分 P 有效视频检查（app:update-no-parts-valid-video）。
func RunUpdateNoPartsValidVideo(ctx context.Context, deps Deps, id int64, force bool) error {
	d := deps.normalize(deps.Pool)
	return d.updateNoPartsValidVideo(ctx, id, force)
}

// RunMakeHumanReadableNames 同步重建 Emby 硬链接目录（app:make-human-readable-names）。
func RunMakeHumanReadableNames(ctx context.Context, deps Deps) error {
	d := deps.normalize(deps.Pool)
	return d.makeHumanReadableNames(ctx)
}

// RunScanCoverImages 同步扫描并派发封面下载任务（app:scan-cover-image）。
func RunScanCoverImages(ctx context.Context, deps Deps, target string, onlyID int64) error {
	d := deps.normalize(deps.Pool)
	return d.scanCoverImagesWithID(ctx, target, onlyID)
}

// RunAnalyzeDatabase 同步执行 PRAGMA optimize（app:database-maintenance --analyze）。
func RunAnalyzeDatabase(ctx context.Context, deps Deps) error {
	d := deps.normalize(deps.Pool)
	return d.analyzeDatabase(ctx)
}

// RunVacuumDatabase 同步执行 WAL checkpoint + VACUUM + ANALYZE（app:database-maintenance --vacuum）。
func RunVacuumDatabase(ctx context.Context, deps Deps) error {
	d := deps.normalize(deps.Pool)
	return d.vacuumDatabase(ctx)
}
