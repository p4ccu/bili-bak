package jobs

import (
	"context"
	"database/sql"
	"strings"

	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/queue"
)

// videoLogInfo 是日志用的视频最小身份信息。
type videoLogInfo struct {
	ID    int64
	BVID  string
	Title string
}

// videoLogArgsFor 组装统一视频日志字段：video_id / bvid / title。
func videoLogArgsFor(id int64, bvid, title string) []any {
	if id <= 0 && strings.TrimSpace(bvid) == "" {
		return nil
	}
	return []any{"video_id", id, "bvid", bvid, "title", title}
}

// videoLogArgsForState 从已加载的 videoState 生成视频日志字段。
func videoLogArgsForState(v *videoState) []any {
	if v == nil {
		return nil
	}
	return videoLogArgsFor(v.ID, v.Bvid, v.Title)
}

// appendLogAttrs 返回追加附加字段的新切片（不修改原切片底层数组，避免共享污染）。
func appendLogAttrs(base []any, extra ...any) []any {
	out := make([]any, 0, len(base)+len(extra))
	out = append(out, base...)
	out = append(out, extra...)
	return out
}

// loggerWithAttrs 返回带预设字段的派生 Logger（共享同一环形缓冲）；无字段或 Logger 为空时原样返回。
func (d *Deps) loggerWithAttrs(attrs ...any) *logger.Logger {
	if d == nil {
		return nil
	}
	if d.Logger == nil || len(attrs) == 0 {
		return d.Logger
	}
	return d.Logger.With(attrs...)
}

func (d *Deps) lookupVideoLogInfo(ctx context.Context, id int64) *videoLogInfo {
	if d == nil || d.DB == nil || id <= 0 {
		return nil
	}
	var info videoLogInfo
	err := d.DB.MainRead().QueryRowContext(ctx,
		`SELECT id, COALESCE(bvid, ''), COALESCE(title, '') FROM videos WHERE id = ?`, id).
		Scan(&info.ID, &info.BVID, &info.Title)
	if err != nil {
		return nil
	}
	return &info
}

func (d *Deps) lookupVideoLogInfoByBVID(ctx context.Context, bvid string) *videoLogInfo {
	bvid = strings.TrimSpace(bvid)
	if d == nil || d.DB == nil || bvid == "" {
		return nil
	}
	var info videoLogInfo
	err := d.DB.MainRead().QueryRowContext(ctx,
		`SELECT id, COALESCE(bvid, ''), COALESCE(title, '') FROM videos WHERE bvid = ? ORDER BY id LIMIT 1`, bvid).
		Scan(&info.ID, &info.BVID, &info.Title)
	if err != nil {
		return nil
	}
	return &info
}

func (d *Deps) lookupVideoLogInfoByPartID(ctx context.Context, partID int64) *videoLogInfo {
	if d == nil || d.DB == nil || partID <= 0 {
		return nil
	}
	var info videoLogInfo
	err := d.DB.MainRead().QueryRowContext(ctx,
		`SELECT v.id, COALESCE(v.bvid, ''), COALESCE(v.title, '')
		 FROM video_parts vp JOIN videos v ON v.id = vp.video_id
		 WHERE vp.id = ?`, partID).
		Scan(&info.ID, &info.BVID, &info.Title)
	if err != nil {
		return nil
	}
	return &info
}

func (d *Deps) lookupVideoLogInfoByCID(ctx context.Context, cid int64) *videoLogInfo {
	if d == nil || d.DB == nil || cid <= 0 {
		return nil
	}
	var info videoLogInfo
	err := d.DB.MainRead().QueryRowContext(ctx,
		`SELECT v.id, COALESCE(v.bvid, ''), COALESCE(v.title, '')
		 FROM video_parts vp JOIN videos v ON v.id = vp.video_id
		 WHERE vp.cid = ? LIMIT 1`, cid).
		Scan(&info.ID, &info.BVID, &info.Title)
	if err != nil {
		return nil
	}
	return &info
}

// videoLogArgs 按视频 ID 查询并返回统一日志字段；查不到返回 nil。
func (d *Deps) videoLogArgs(ctx context.Context, videoID int64) []any {
	info := d.lookupVideoLogInfo(ctx, videoID)
	if info == nil {
		return nil
	}
	return videoLogArgsFor(info.ID, info.BVID, info.Title)
}

// videoLogArgsByBVID 按 BVID 查询并返回统一日志字段；查不到返回 nil。
func (d *Deps) videoLogArgsByBVID(ctx context.Context, bvid string) []any {
	info := d.lookupVideoLogInfoByBVID(ctx, bvid)
	if info == nil {
		return nil
	}
	return videoLogArgsFor(info.ID, info.BVID, info.Title)
}

// videoLogArgsByCID 按弹幕 cid 反查视频并返回统一日志字段；查不到返回 nil。
func (d *Deps) videoLogArgsByCID(ctx context.Context, cid int64) []any {
	info := d.lookupVideoLogInfoByCID(ctx, cid)
	if info == nil {
		return nil
	}
	return videoLogArgsFor(info.ID, info.BVID, info.Title)
}

// coverVideoLogArgs 按封面 ID 反查关联视频（coverables）并返回统一日志字段。
func (d *Deps) coverVideoLogArgs(ctx context.Context, coverID int64) []any {
	if d == nil || d.DB == nil || coverID <= 0 {
		return nil
	}
	var info videoLogInfo
	err := d.DB.MainRead().QueryRowContext(ctx,
		`SELECT v.id, COALESCE(v.bvid, ''), COALESCE(v.title, '')
		 FROM coverables c JOIN videos v ON v.id = c.coverable_id
		 WHERE c.cover_id = ? AND c.coverable_type = 'video' LIMIT 1`, coverID).
		Scan(&info.ID, &info.BVID, &info.Title)
	if err != nil {
		return nil
	}
	return videoLogArgsFor(info.ID, info.BVID, info.Title)
}

// commentVideoLogArgs 按评论 ID 反查所属视频并返回统一日志字段。
func (d *Deps) commentVideoLogArgs(ctx context.Context, commentID int64) []any {
	if d == nil || d.DB == nil || commentID <= 0 {
		return nil
	}
	commentRead, err := d.DB.CommentReadDB()
	if err != nil {
		return nil
	}
	var videoID sql.NullInt64
	if err := commentRead.QueryRowContext(ctx, `SELECT video_id FROM comments WHERE id = ?`, commentID).Scan(&videoID); err != nil {
		return nil
	}
	if !videoID.Valid || videoID.Int64 <= 0 {
		return nil
	}
	return d.videoLogArgs(ctx, videoID.Int64)
}

// jobLogLabeler 是 Worker Pool 的任务日志标签解析器：
// 从 job payload 解析 video_id / video_part_id / bvid / model_id，并查询主库返回
// video_id + bvid + title（供「任务失败，稍后重试」「任务最终失败」「任务延后」日志携带视频身份）。
func (d *Deps) jobLogLabeler(ctx context.Context, job *queue.Job) []any {
	if d == nil || job == nil {
		return nil
	}
	params, err := decodePayloadMap(job)
	if err != nil {
		return nil
	}
	if partID := payloadInt64(params, "video_part_id", "videoPartId"); partID > 0 {
		if info := d.lookupVideoLogInfoByPartID(ctx, partID); info != nil {
			return append(videoLogArgsFor(info.ID, info.BVID, info.Title), "video_part_id", partID)
		}
		return []any{"video_part_id", partID}
	}
	if videoID := payloadInt64(params, "video_id", "videoId", "video"); videoID > 0 {
		if info := d.lookupVideoLogInfo(ctx, videoID); info != nil {
			return videoLogArgsFor(info.ID, info.BVID, info.Title)
		}
		return []any{"video_id", videoID}
	}
	if bvid := strings.TrimSpace(payloadString(params, "bvid")); bvid != "" {
		if info := d.lookupVideoLogInfoByBVID(ctx, bvid); info != nil {
			return videoLogArgsFor(info.ID, info.BVID, info.Title)
		}
		return []any{"bvid", bvid}
	}
	modelType := strings.ToLower(strings.TrimSpace(payloadString(params, "model_type", "modelType")))
	typ := strings.ToLower(strings.TrimSpace(payloadString(params, "type")))
	if typ == "" {
		typ = modelType
	}
	modelID := payloadInt64(params, "model_id", "modelId", "id")
	switch typ {
	case "video", "app\\models\\video":
		if modelID > 0 {
			if info := d.lookupVideoLogInfo(ctx, modelID); info != nil {
				return videoLogArgsFor(info.ID, info.BVID, info.Title)
			}
			return []any{"video_id", modelID}
		}
	case "cover":
		if modelID > 0 {
			return d.coverVideoLogArgs(ctx, modelID)
		}
	case "comment":
		if modelID > 0 {
			return d.commentVideoLogArgs(ctx, modelID)
		}
	}
	return nil
}
