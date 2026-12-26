package media

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// SQLDanmakuIndex 是 DanmakuFileIndex 的 SQLite 实现：
// 只操作主库 danmaku_files（cid PK, video_id, count, path, updated_at），不修改表结构。
type SQLDanmakuIndex struct {
	DB  *sql.DB
	Now func() time.Time
}

// UpsertDanmakuFile 写入/更新 danmaku_files（updated_at 存本地 `Y-m-d H:i:s`）。
func (s *SQLDanmakuIndex) UpsertDanmakuFile(ctx context.Context, rec DanmakuFileRecord) error {
	if s == nil || s.DB == nil {
		return errors.New("media: SQLDanmakuIndex 未初始化 DB")
	}
	ts := rec.UpdatedAt
	if ts.IsZero() {
		if s.Now != nil {
			ts = s.Now()
		} else {
			ts = time.Now()
		}
	}
	updatedAt := ts.In(DefaultLocation()).Format("2006-01-02 15:04:05")
	var videoID any
	if rec.VideoID != nil {
		videoID = *rec.VideoID
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO danmaku_files (cid, video_id, count, path, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(cid) DO UPDATE SET
			video_id = excluded.video_id,
			count = excluded.count,
			path = excluded.path,
			updated_at = excluded.updated_at`,
		rec.CID, videoID, rec.Count, rec.Path, updatedAt)
	if err != nil {
		return fmt.Errorf("media: upsert danmaku_files 失败: %w", err)
	}
	return nil
}

// DeleteDanmakuFile 删除 danmaku_files 该 cid 行。
func (s *SQLDanmakuIndex) DeleteDanmakuFile(ctx context.Context, cid int64) error {
	if s == nil || s.DB == nil {
		return errors.New("media: SQLDanmakuIndex 未初始化 DB")
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM danmaku_files WHERE cid = ?`, cid); err != nil {
		return fmt.Errorf("media: 删除 danmaku_files 行失败: %w", err)
	}
	return nil
}

// SQLLegacyDanmaku 是 DanmakuLegacySource 的 SQLite 实现（主库 danmaku 遗留表）。
type SQLLegacyDanmaku struct {
	DB *sql.DB
}

// DanmakuLegacyRows 读取该 cid 的遗留行（无排序，对齐 DanmakuFileStore::legacyRows）。
// color 列可空：NULL 使用默认色 16777215。
func (s *SQLLegacyDanmaku) DanmakuLegacyRows(ctx context.Context, cid int64) ([]DanmakuItem, error) {
	if s == nil || s.DB == nil {
		return nil, errors.New("media: SQLLegacyDanmaku 未初始化 DB")
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, progress, mode, color, content FROM danmaku WHERE cid = ?`, cid)
	if err != nil {
		return nil, fmt.Errorf("media: 查询 danmaku 遗留行失败: %w", err)
	}
	defer rows.Close()

	out := make([]DanmakuItem, 0)
	for rows.Next() {
		var (
			id       int64
			progress int64
			mode     int64
			color    sql.NullInt64
			content  string
		)
		if err := rows.Scan(&id, &progress, &mode, &color, &content); err != nil {
			return nil, fmt.Errorf("media: 扫描 danmaku 遗留行失败: %w", err)
		}
		item := DanmakuItem{
			ID:       id,
			Progress: progress,
			Mode:     mode,
			Color:    DanmakuDefaultColor,
			Content:  content,
		}
		if color.Valid {
			item.Color = color.Int64
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("media: 遍历 danmaku 遗留行失败: %w", err)
	}
	return out, nil
}

// DeleteDanmakuLegacyRows 删除该 cid 的 danmaku 遗留行（弹幕自迁移清理）。
func (s *SQLLegacyDanmaku) DeleteDanmakuLegacyRows(ctx context.Context, cid int64) error {
	if s == nil || s.DB == nil {
		return errors.New("media: SQLLegacyDanmaku 未初始化 DB")
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM danmaku WHERE cid = ?`, cid); err != nil {
		return fmt.Errorf("media: 删除 danmaku 遗留行失败: %w", err)
	}
	return nil
}
