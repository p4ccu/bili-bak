package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// DownloadQueueRow 是 download_queue 列表行（含 LEFT JOIN videos 摘要）。
type DownloadQueueRow struct {
	ID          int64
	Type        string
	VideoID     int64
	VideoPartID sql.NullInt64
	Status      string
	Priority    int64
	ErrorMsg    sql.NullString
	ScheduledAt RawTime
	CompletedAt RawTime
	CreatedAt   RawTime
	UpdatedAt   RawTime
	VideoTitle  sql.NullString
	VideoBvid   sql.NullString
	VideoType   sql.NullInt64
	QueueUnique string
	RetryCount  int64
}

// DownloadQueueStat 是五个状态的计数。
type DownloadQueueStat struct {
	Pending   int64 `json:"pending"`
	Running   int64 `json:"running"`
	Done      int64 `json:"done"`
	Failed    int64 `json:"failed"`
	Cancelled int64 `json:"cancelled"`
}

// DownloadQueueRepo 封装 download_queue 事实表查询/维护操作（始终主库）。
type DownloadQueueRepo struct {
	db  *DBManager
	now func() time.Time
}

// NewDownloadQueueRepo 构造下载队列仓库。
func NewDownloadQueueRepo(db *DBManager) *DownloadQueueRepo {
	return &DownloadQueueRepo{db: db, now: time.Now}
}

// SetClock 注入时钟（测试用）。
func (r *DownloadQueueRepo) SetClock(now func() time.Time) {
	if now != nil {
		r.now = now
	}
}

func (r *DownloadQueueRepo) nowString() string {
	return r.now().In(DefaultLocation()).Format("2006-01-02 15:04:05")
}

func buildDownloadQueueWhere(statuses []string) (string, []any) {
	if len(statuses) == 0 {
		return "", nil
	}
	ph := sqlPlaceholders(len(statuses))
	args := make([]any, 0, len(statuses))
	for _, s := range statuses {
		args = append(args, s)
	}
	return " WHERE q.status IN (" + ph + ")", args
}

// List 返回过滤后的队列行与总数（排序：running→pending→其他，priority DESC，id DESC）。
func (r *DownloadQueueRepo) List(ctx context.Context, statuses []string, limit, offset int) ([]DownloadQueueRow, int64, error) {
	where, args := buildDownloadQueueWhere(statuses)

	var total int64
	countQuery := `SELECT COUNT(*) FROM download_queue q` + where
	if err := r.db.mainRead.QueryRowContext(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("storage: 统计 download_queue 总数失败: %w", err)
	}

	query := `SELECT q.id, q.type, q.video_id, q.video_part_id, q.status, q.priority, q.error_msg,
			q.scheduled_at, q.completed_at, q.created_at, q.updated_at,
			q.unique_key, q.retry_count,
			v.title, v.bvid, v.type
		FROM download_queue q
		LEFT JOIN videos v ON v.id = q.video_id AND v.deleted_at IS NULL` +
		where + `
		ORDER BY CASE q.status WHEN 'running' THEN 0 WHEN 'pending' THEN 1 ELSE 2 END,
			q.priority DESC, q.id DESC
		LIMIT ? OFFSET ?`
	listArgs := append(append([]any{}, args...), limit, offset)
	rows, err := r.db.mainRead.QueryContext(ctx, query, listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("storage: 查询 download_queue 失败: %w", err)
	}
	defer rows.Close()

	out := make([]DownloadQueueRow, 0)
	for rows.Next() {
		var row DownloadQueueRow
		if err := rows.Scan(
			&row.ID, &row.Type, &row.VideoID, &row.VideoPartID, &row.Status, &row.Priority, &row.ErrorMsg,
			&row.ScheduledAt, &row.CompletedAt, &row.CreatedAt, &row.UpdatedAt,
			&row.QueueUnique, &row.RetryCount,
			&row.VideoTitle, &row.VideoBvid, &row.VideoType,
		); err != nil {
			return nil, 0, fmt.Errorf("storage: 扫描 download_queue 失败: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("storage: 遍历 download_queue 失败: %w", err)
	}
	return out, total, nil
}

// Stat 按状态聚合计数（缺失补 0，其他未知状态忽略）。
func (r *DownloadQueueRepo) Stat(ctx context.Context) (DownloadQueueStat, error) {
	rows, err := r.db.mainRead.QueryContext(ctx,
		`SELECT status, COUNT(*) FROM download_queue GROUP BY status`)
	if err != nil {
		return DownloadQueueStat{}, fmt.Errorf("storage: 统计 download_queue 状态失败: %w", err)
	}
	defer rows.Close()
	var st DownloadQueueStat
	for rows.Next() {
		var status string
		var count int64
		if err := rows.Scan(&status, &count); err != nil {
			return DownloadQueueStat{}, fmt.Errorf("storage: 扫描 download_queue 状态失败: %w", err)
		}
		switch status {
		case "pending":
			st.Pending = count
		case "running":
			st.Running = count
		case "done":
			st.Done = count
		case "failed":
			st.Failed = count
		case "cancelled":
			st.Cancelled = count
		}
	}
	if err := rows.Err(); err != nil {
		return DownloadQueueStat{}, fmt.Errorf("storage: 遍历 download_queue 状态失败: %w", err)
	}
	return st, nil
}

// Cancel 仅将 pending 任务改为 cancelled。
func (r *DownloadQueueRepo) Cancel(ctx context.Context, id int64) (bool, error) {
	now := r.nowString()
	res, err := r.db.mainWrite.ExecContext(ctx,
		`UPDATE download_queue SET status = 'cancelled', updated_at = ?
		 WHERE id = ? AND status = 'pending'`, now, id)
	if err != nil {
		return false, fmt.Errorf("storage: 取消 download_queue 任务失败: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// Retry 仅将 failed/cancelled 任务重置为 pending，并清空重试/错误/调度/完成时间字段。
func (r *DownloadQueueRepo) Retry(ctx context.Context, id int64) (bool, error) {
	now := r.nowString()
	res, err := r.db.mainWrite.ExecContext(ctx,
		`UPDATE download_queue
		 SET status = 'pending', retry_count = 0, error_msg = NULL, scheduled_at = NULL, completed_at = NULL, updated_at = ?
		 WHERE id = ? AND status IN ('failed','cancelled')`, now, id)
	if err != nil {
		return false, fmt.Errorf("storage: 重试 download_queue 任务失败: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// SetPriority 更新任意存在任务的优先级。
func (r *DownloadQueueRepo) SetPriority(ctx context.Context, id, priority int64) (bool, error) {
	now := r.nowString()
	res, err := r.db.mainWrite.ExecContext(ctx,
		`UPDATE download_queue SET priority = ?, updated_at = ? WHERE id = ?`, priority, now, id)
	if err != nil {
		return false, fmt.Errorf("storage: 更新 download_queue 优先级失败: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n > 0 {
		return true, nil
	}
	var exists int
	err = r.db.mainRead.QueryRowContext(ctx, `SELECT COUNT(*) FROM download_queue WHERE id = ?`, id).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return exists > 0, nil
}

// DownloadQueueStatusCounts 返回 download_queue 按状态计数（供 queue-stats=download_queue 特殊分支）。
func (r *DownloadQueueRepo) DownloadQueueStatusCounts(ctx context.Context) ([]QueueStatItem, error) {
	rows, err := r.db.mainRead.QueryContext(ctx,
		`SELECT status, COUNT(*) FROM download_queue GROUP BY status ORDER BY COUNT(*) DESC`)
	if err != nil {
		return nil, fmt.Errorf("storage: 统计 download_queue 状态失败: %w", err)
	}
	defer rows.Close()
	out := make([]QueueStatItem, 0)
	for rows.Next() {
		var name string
		var count int64
		if err := rows.Scan(&name, &count); err != nil {
			return nil, fmt.Errorf("storage: 扫描 download_queue 状态失败: %w", err)
		}
		if strings.TrimSpace(name) == "" {
			name = "Unknown"
		}
		out = append(out, QueueStatItem{Name: name, Count: count})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历 download_queue 状态失败: %w", err)
	}
	return out, nil
}
