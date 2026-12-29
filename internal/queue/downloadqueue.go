package queue

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/storage"
)

// download_queue 事实表常量（规则 04 §1.3；模型 DownloadQueue）。
const (
	DownloadQueueTypeVideo = "video"
	DownloadQueueTypeAudio = "audio"

	DownloadQueuePending   = "pending"
	DownloadQueueRunning   = "running"
	DownloadQueueDone      = "done"
	DownloadQueueFailed    = "failed"
	DownloadQueueCancelled = "cancelled"

	// DownloadQueueMaxRetries 是 DownloadQueue::MAX_RETRIES。
	DownloadQueueMaxRetries = 3
	// DownloadQueueStuckTimeout 是 running 任务判定卡死超时。
	// 必须大于单次 DownloadVideo/Audio Job 超时（3600s），否则长视频下载到 10 分钟就会被
	// 误判卡死并重复派发，造成并发写同一文件/分片损坏；此处留 100s 回收宽限。
	DownloadQueueStuckTimeout = 3700 * time.Second
	// DownloadQueueHistoryDays 是终态历史保留天数（cleanupHistory(7)）。
	DownloadQueueHistoryDays = 7
	// 错误信息截断长度（mb_substr(...,0,500)）。
	downloadQueueErrorMaxRunes = 500
	downloadQueueColumns       = `id, type, video_id, video_part_id, status, priority, error_msg,
		scheduled_at, completed_at, created_at, updated_at, unique_key, retry_count`
	downloadQueueStuckMessage = "Reset: stuck timeout"
)

// DownloadQueueTask 是 download_queue 表的一行（本包只暴露状态机所需字段）。
type DownloadQueueTask struct {
	ID          int64
	Type        string
	VideoID     int64
	VideoPartID int64 // 0 表示 NULL（audio 类型）
	Status      string
	Priority    int64
	RetryCount  int64
	ErrorMsg    string
	ScheduledAt time.Time
	CompletedAt time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
	UniqueKey   string
}

// VideoQueueUniqueKey 返回视频下载任务的 unique_key（`video:{video_part_id}`）。
func VideoQueueUniqueKey(videoPartID int64) string {
	return fmt.Sprintf("video:%d", videoPartID)
}

// AudioQueueUniqueKey 返回音频下载任务的 unique_key（`audio:{video_id}`）。
func AudioQueueUniqueKey(videoID int64) string {
	return fmt.Sprintf("audio:%d", videoID)
}

// DownloadQueueRequest 是 download_queue 入队参数（对应 enqueueVideo/enqueueAudio）。
type DownloadQueueRequest struct {
	Type        string // video|audio（空 → video）
	VideoID     int64
	VideoPartID int64 // audio 类型忽略
	Priority    int64
}

// DownloadQueueCoordinator 是 download_queue 表的状态机协调辅助：
// 入队（活动任务去重/终态复用）、批量取任务、running/pending/done/failed/retry 状态迁移、
// 卡死任务回收（3700s > 单次下载 Job 3600s，避免长任务重复派发）与终态历史清理（7 天）。
type DownloadQueueCoordinator struct {
	db  *storage.DBManager
	now func() time.Time
}

// NewDownloadQueueCoordinator 构造下载队列协调器（始终主库）。
func NewDownloadQueueCoordinator(db *storage.DBManager) *DownloadQueueCoordinator {
	return &DownloadQueueCoordinator{db: db, now: time.Now}
}

// SetClock 注入时钟（测试用）。
func (c *DownloadQueueCoordinator) SetClock(now func() time.Time) {
	if now != nil {
		c.now = now
	}
}

func truncateDownloadQueueError(msg string) string {
	runes := []rune(msg)
	if len(runes) <= downloadQueueErrorMaxRunes {
		return msg
	}
	// yt-dlp 的进度输出在前、真正错误在末尾：保留末尾片段，避免把 ERROR 原因截掉。
	return string(runes[len(runes)-downloadQueueErrorMaxRunes:])
}

// Enqueue 入队一个下载任务：
//   - 同 unique_key 存在 pending/running → 返回既有 id 且 created=false（不重复入队）；
//   - 否则 insert 或复用 done/failed/cancelled 行并重置 status/priority/retry/error/时间字段。
func (c *DownloadQueueCoordinator) Enqueue(ctx context.Context, req DownloadQueueRequest) (id int64, created bool, err error) {
	taskType := strings.TrimSpace(req.Type)
	if taskType == "" {
		taskType = DownloadQueueTypeVideo
	}
	if taskType != DownloadQueueTypeVideo && taskType != DownloadQueueTypeAudio {
		return 0, false, fmt.Errorf("queue: download_queue 不支持的 type %q", req.Type)
	}
	if req.VideoID == 0 {
		return 0, false, errors.New("queue: download_queue 需要 video_id")
	}
	var (
		uniqueKey string
		partID    any
	)
	if taskType == DownloadQueueTypeAudio {
		uniqueKey = AudioQueueUniqueKey(req.VideoID)
	} else {
		if req.VideoPartID == 0 {
			return 0, false, errors.New("queue: 视频下载任务需要 video_part_id")
		}
		uniqueKey = VideoQueueUniqueKey(req.VideoPartID)
		partID = req.VideoPartID
	}

	nowText := storage.FormatJobTime(c.now())
	tx, err := c.db.MainWrite().BeginTx(ctx, nil)
	if err != nil {
		return 0, false, fmt.Errorf("queue: 开启 download_queue 事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var existingID int64
	var existingStatus string
	err = tx.QueryRowContext(ctx,
		`SELECT id, status FROM download_queue WHERE unique_key = ? LIMIT 1`, uniqueKey).Scan(&existingID, &existingStatus)
	switch {
	case err == nil:
		if existingStatus == DownloadQueuePending || existingStatus == DownloadQueueRunning {
			return existingID, false, nil
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE download_queue SET type = ?, video_id = ?, video_part_id = ?, status = ?, priority = ?,
				retry_count = 0, error_msg = NULL, scheduled_at = NULL, completed_at = NULL, updated_at = ?
			 WHERE id = ?`,
			taskType, req.VideoID, partID, DownloadQueuePending, req.Priority, nowText, existingID); err != nil {
			return 0, false, fmt.Errorf("queue: 重置 download_queue 任务失败: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return 0, false, fmt.Errorf("queue: 提交 download_queue 事务失败: %w", err)
		}
		return existingID, true, nil
	case errors.Is(err, sql.ErrNoRows):
		// 新建
	default:
		return 0, false, fmt.Errorf("queue: 查询 download_queue 失败: %w", err)
	}

	res, err := tx.ExecContext(ctx,
		`INSERT INTO download_queue
			(type, video_id, video_part_id, status, priority, error_msg, scheduled_at, completed_at,
			 created_at, updated_at, unique_key, retry_count)
		 VALUES (?, ?, ?, ?, ?, NULL, NULL, NULL, ?, ?, ?, 0)`,
		taskType, req.VideoID, partID, DownloadQueuePending, req.Priority, nowText, nowText, uniqueKey)
	if err != nil {
		return 0, false, fmt.Errorf("queue: 写入 download_queue 失败: %w", err)
	}
	newID, err := res.LastInsertId()
	if err != nil {
		return 0, false, fmt.Errorf("queue: 读取 download_queue 自增 id 失败: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, false, fmt.Errorf("queue: 提交 download_queue 事务失败: %w", err)
	}
	return newID, true, nil
}

// NextBatch 取待执行任务：status=pending ORDER BY priority DESC, id ASC LIMIT limit。
func (c *DownloadQueueCoordinator) NextBatch(ctx context.Context, limit int) ([]DownloadQueueTask, error) {
	if limit < 1 {
		return []DownloadQueueTask{}, nil
	}
	rows, err := c.db.MainRead().QueryContext(ctx,
		`SELECT `+downloadQueueColumns+` FROM download_queue WHERE status = ?
		 ORDER BY priority DESC, id ASC LIMIT ?`, DownloadQueuePending, limit)
	if err != nil {
		return nil, fmt.Errorf("queue: 查询 download_queue 待执行任务失败: %w", err)
	}
	defer rows.Close()
	out := make([]DownloadQueueTask, 0)
	for rows.Next() {
		task, err := scanDownloadQueueTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *task)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("queue: 遍历 download_queue 失败: %w", err)
	}
	return out, nil
}

// RunningCount 统计当前 running 任务数（用于计算并发槽位）。
func (c *DownloadQueueCoordinator) RunningCount(ctx context.Context) (int64, error) {
	var count int64
	if err := c.db.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM download_queue WHERE status = ?`, DownloadQueueRunning).Scan(&count); err != nil {
		return 0, fmt.Errorf("queue: 统计 download_queue running 失败: %w", err)
	}
	return count, nil
}

// Get 按 id 读取任务（不存在返回 sql.ErrNoRows 包装的 ErrJobNotFound）。
func (c *DownloadQueueCoordinator) Get(ctx context.Context, id int64) (*DownloadQueueTask, error) {
	row := c.db.MainRead().QueryRowContext(ctx,
		`SELECT `+downloadQueueColumns+` FROM download_queue WHERE id = ?`, id)
	task, err := scanDownloadQueueTask(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrJobNotFound
		}
		return nil, err
	}
	return task, nil
}

type downloadQueueScanner interface {
	Scan(dest ...any) error
}

func scanDownloadQueueTask(scanner downloadQueueScanner) (*DownloadQueueTask, error) {
	var (
		task        DownloadQueueTask
		videoPartID sql.NullInt64
		errorMsg    sql.NullString
		scheduledAt storage.FlexTime
		completedAt storage.FlexTime
		createdAt   storage.FlexTime
		updatedAt   storage.FlexTime
	)
	err := scanner.Scan(
		&task.ID, &task.Type, &task.VideoID, &videoPartID, &task.Status, &task.Priority, &errorMsg,
		&scheduledAt, &completedAt, &createdAt, &updatedAt, &task.UniqueKey, &task.RetryCount,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sql.ErrNoRows
		}
		return nil, fmt.Errorf("queue: 扫描 download_queue 失败: %w", err)
	}
	if videoPartID.Valid {
		task.VideoPartID = videoPartID.Int64
	}
	if errorMsg.Valid {
		task.ErrorMsg = errorMsg.String
	}
	if scheduledAt.Valid {
		task.ScheduledAt = scheduledAt.Time
	}
	if completedAt.Valid {
		task.CompletedAt = completedAt.Time
	}
	if createdAt.Valid {
		task.CreatedAt = createdAt.Time
	}
	if updatedAt.Valid {
		task.UpdatedAt = updatedAt.Time
	}
	return &task, nil
}

// MarkRunning 标记任务为 running 并记录 scheduled_at=now（对应 markRunning）。
func (c *DownloadQueueCoordinator) MarkRunning(ctx context.Context, id int64) (bool, error) {
	nowText := storage.FormatJobTime(c.now())
	res, err := c.db.MainWrite().ExecContext(ctx,
		`UPDATE download_queue SET status = ?, scheduled_at = ?, updated_at = ? WHERE id = ?`,
		DownloadQueueRunning, nowText, nowText, id)
	if err != nil {
		return false, fmt.Errorf("queue: 标记 download_queue %d running 失败: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// MarkPending 仅将 running 任务退回 pending（限流归还槽位，不增加 retry_count）。
func (c *DownloadQueueCoordinator) MarkPending(ctx context.Context, id int64) (bool, error) {
	nowText := storage.FormatJobTime(c.now())
	res, err := c.db.MainWrite().ExecContext(ctx,
		`UPDATE download_queue SET status = ?, updated_at = ? WHERE id = ? AND status = ?`,
		DownloadQueuePending, nowText, id, DownloadQueueRunning)
	if err != nil {
		return false, fmt.Errorf("queue: 标记 download_queue %d pending 失败: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// MarkDone 标记任务完成（status=done、completed_at=now、error_msg=NULL）。
func (c *DownloadQueueCoordinator) MarkDone(ctx context.Context, id int64) (bool, error) {
	nowText := storage.FormatJobTime(c.now())
	res, err := c.db.MainWrite().ExecContext(ctx,
		`UPDATE download_queue SET status = ?, completed_at = ?, error_msg = NULL, updated_at = ? WHERE id = ?`,
		DownloadQueueDone, nowText, nowText, id)
	if err != nil {
		return false, fmt.Errorf("queue: 标记 download_queue %d done 失败: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// MarkFailed 标记任务失败（status=failed、completed_at=now、error_msg 截断 500 字符）。
func (c *DownloadQueueCoordinator) MarkFailed(ctx context.Context, id int64, errMsg string) (bool, error) {
	nowText := storage.FormatJobTime(c.now())
	res, err := c.db.MainWrite().ExecContext(ctx,
		`UPDATE download_queue SET status = ?, completed_at = ?, error_msg = ?, updated_at = ? WHERE id = ?`,
		DownloadQueueFailed, nowText, truncateDownloadQueueError(errMsg), nowText, id)
	if err != nil {
		return false, fmt.Errorf("queue: 标记 download_queue %d failed 失败: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// MarkRetryOrFailed 失败计数 +1（MAX_RETRIES=3）：
//   - 新 retry_count >= 3 → status=failed、completed_at=now、error_msg=原文（截断 500）；
//   - 否则 → status=pending、error_msg="[retry N] 原文"（不设置下次执行时间，由轮询重新派发）。
//
// 返回更新后的状态与 retry_count。
func (c *DownloadQueueCoordinator) MarkRetryOrFailed(ctx context.Context, id int64, errMsg string) (string, int64, error) {
	nowText := storage.FormatJobTime(c.now())
	tx, err := c.db.MainWrite().BeginTx(ctx, nil)
	if err != nil {
		return "", 0, fmt.Errorf("queue: 开启 download_queue 重试事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var retryCount int64
	if err := tx.QueryRowContext(ctx, `SELECT retry_count FROM download_queue WHERE id = ?`, id).Scan(&retryCount); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", 0, ErrJobNotFound
		}
		return "", 0, fmt.Errorf("queue: 查询 download_queue %d 失败: %w", id, err)
	}
	newRetry := retryCount + 1

	status := DownloadQueuePending
	if newRetry >= DownloadQueueMaxRetries {
		status = DownloadQueueFailed
		if _, err := tx.ExecContext(ctx,
			`UPDATE download_queue SET status = ?, retry_count = ?, completed_at = ?, error_msg = ?, updated_at = ? WHERE id = ?`,
			status, newRetry, nowText, truncateDownloadQueueError(errMsg), nowText, id); err != nil {
			return "", 0, fmt.Errorf("queue: 更新 download_queue %d 失败: %w", id, err)
		}
	} else {
		prefixed := fmt.Sprintf("[retry %d] %s", newRetry, errMsg)
		if _, err := tx.ExecContext(ctx,
			`UPDATE download_queue SET status = ?, retry_count = ?, error_msg = ?, updated_at = ? WHERE id = ?`,
			status, newRetry, truncateDownloadQueueError(prefixed), nowText, id); err != nil {
			return "", 0, fmt.Errorf("queue: 更新 download_queue %d 重试失败: %w", id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return "", 0, fmt.Errorf("queue: 提交 download_queue 重试事务失败: %w", err)
	}
	return status, newRetry, nil
}

// ResetStuckTasks 回收卡死的 running 任务：scheduled_at 早于 now-3700s 的记录退回 pending，
// error_msg='Reset: stuck timeout'（scheduled_at 为 NULL 的 running 记录不匹配，与 PHP 一致）。
func (c *DownloadQueueCoordinator) ResetStuckTasks(ctx context.Context) (int64, error) {
	return c.ResetStuckTasksAt(ctx, c.now())
}

// ResetStuckTasksAt 以指定时间点为基准回收卡死任务（测试/补跑用）。
func (c *DownloadQueueCoordinator) ResetStuckTasksAt(ctx context.Context, now time.Time) (int64, error) {
	cutoff := storage.FormatJobTime(now.Add(-DownloadQueueStuckTimeout))
	nowText := storage.FormatJobTime(now)
	res, err := c.db.MainWrite().ExecContext(ctx,
		`UPDATE download_queue SET status = ?, error_msg = ?, updated_at = ?
		 WHERE status = ? AND scheduled_at IS NOT NULL AND scheduled_at < ?`,
		DownloadQueuePending, downloadQueueStuckMessage, nowText, DownloadQueueRunning, cutoff)
	if err != nil {
		return 0, fmt.Errorf("queue: 回收卡死 download_queue 任务失败: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return n, nil
}

// CleanupHistory 清理 7 天前的 done/cancelled 历史行（failed 不清理）。
func (c *DownloadQueueCoordinator) CleanupHistory(ctx context.Context) (int64, error) {
	return c.CleanupHistoryAt(ctx, c.now())
}

// CleanupHistoryAt 以指定时间点为基准清理终态历史（测试用）。
func (c *DownloadQueueCoordinator) CleanupHistoryAt(ctx context.Context, now time.Time) (int64, error) {
	cutoff := storage.FormatJobTime(now.AddDate(0, 0, -DownloadQueueHistoryDays))
	res, err := c.db.MainWrite().ExecContext(ctx,
		`DELETE FROM download_queue WHERE status IN (?, ?) AND updated_at < ?`,
		DownloadQueueDone, DownloadQueueCancelled, cutoff)
	if err != nil {
		return 0, fmt.Errorf("queue: 清理 download_queue 历史失败: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return n, nil
}
