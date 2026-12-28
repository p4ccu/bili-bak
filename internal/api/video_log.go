package api

import (
	"context"
	"strconv"
	"strings"

	"github.com/p4ccu/bili-bak/internal/storage"
)

// appendVideoLogAttrs 返回在 base 后追加 extra 的新切片（避免共享底层数组）。
func appendVideoLogAttrs(base []any, extra ...any) []any {
	out := make([]any, 0, len(base)+len(extra))
	out = append(out, base...)
	out = append(out, extra...)
	return out
}

// videoLogAttrsByIDParam 按路由 {id} 参数（数字 ID 或 BVID）反查视频，返回统一日志字段
// video_id / bvid / title；查不到返回 nil。
func videoLogAttrsByIDParam(ctx context.Context, db *storage.DBManager, idParam string) []any {
	if db == nil {
		return nil
	}
	raw := strings.TrimSpace(idParam)
	if raw == "" {
		return nil
	}
	var (
		videoID int64
		bvid    string
		title   string
		err     error
	)
	if n, parseErr := strconv.ParseInt(raw, 10, 64); parseErr == nil && n > 0 {
		err = db.MainRead().QueryRowContext(ctx,
			`SELECT id, COALESCE(bvid, ''), COALESCE(title, '') FROM videos WHERE id = ?`, n).
			Scan(&videoID, &bvid, &title)
	} else {
		err = db.MainRead().QueryRowContext(ctx,
			`SELECT id, COALESCE(bvid, ''), COALESCE(title, '') FROM videos WHERE bvid = ? ORDER BY id LIMIT 1`, raw).
			Scan(&videoID, &bvid, &title)
	}
	if err != nil {
		return nil
	}
	return []any{"video_id", videoID, "bvid", bvid, "title", title}
}
