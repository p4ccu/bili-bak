package jobs

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"

	"github.com/p4ccu/bili-bak/internal/media"
	"github.com/p4ccu/bili-bak/internal/queue"
)

// notifierDetails 实现 queue.NotificationDetailsProvider：从主库读取通知所需详情。
type notifierDetails struct {
	d *Deps
}

func (n *notifierDetails) VideoDownloadedDetails(ctx context.Context, videoPartID int64) (*queue.VideoDownloadedDetails, error) {
	if n == nil || n.d == nil || n.d.DB == nil {
		return nil, nil
	}
	var (
		videoID      int64
		partTitle    sql.NullString
		page         int64
		duration     int64
		downloadPath sql.NullString
		title        sql.NullString
	)
	err := n.d.DB.MainRead().QueryRowContext(ctx,
		`SELECT vp.video_id, vp.part, vp.page, vp.duration, vp.video_download_path, v.title
		 FROM video_parts vp LEFT JOIN videos v ON v.id = vp.video_id
		 WHERE vp.id = ?`, videoPartID).Scan(&videoID, &partTitle, &page, &duration, &downloadPath, &title)
	if err != nil {
		return nil, err
	}
	part := partTitle.String
	if part == "" && page > 0 {
		part = "P" + itoa(page)
	}
	source := ""
	size := int64(0)
	if downloadPath.Valid && downloadPath.String != "" {
		rel := media.StoredRelativePath(downloadPath.String)
		abs := media.AbsoluteFromRelative(n.d.publicRoot, rel)
		if fi, statErr := os.Stat(abs); statErr == nil {
			size = fi.Size()
		}
		source = rel
	}
	return &queue.VideoDownloadedDetails{
		Title: title.String, Part: part, Duration: duration, FileSize: size, Source: source,
	}, nil
}

func (n *notifierDetails) VideoFrozenDetails(ctx context.Context, videoID int64) (*queue.VideoFrozenDetails, error) {
	if n == nil || n.d == nil || n.d.DB == nil {
		return nil, nil
	}
	out := &queue.VideoFrozenDetails{VideoID: videoID, Parts: make([]queue.VideoFrozenPartDetails, 0)}
	var title, bvid sql.NullString
	err := n.d.DB.MainRead().QueryRowContext(ctx, `SELECT title, bvid FROM videos WHERE id = ?`, videoID).Scan(&title, &bvid)
	if err != nil {
		return nil, err
	}
	out.Title = title.String
	out.BVID = bvid.String
	rows, err := n.d.DB.MainRead().QueryContext(ctx,
		`SELECT page, part, duration, cid, video_download_path FROM video_parts WHERE video_id = ? ORDER BY page, id`, videoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var page, duration, cid int64
		var part, downloadPath sql.NullString
		if err := rows.Scan(&page, &part, &duration, &cid, &downloadPath); err != nil {
			return nil, err
		}
		size := int64(0)
		source := ""
		if downloadPath.Valid && downloadPath.String != "" {
			source = media.AbsoluteFromRelative(n.d.publicRoot, media.StoredRelativePath(downloadPath.String))
		} else if abs, ok := media.ResolveValidVideoPartFile(n.d.publicRoot, videoID, cid, page); ok {
			source = abs
		}
		if source != "" {
			if fi, statErr := os.Stat(source); statErr == nil {
				size = fi.Size()
			}
		}
		out.Parts = append(out.Parts, queue.VideoFrozenPartDetails{
			Page: int(page), Title: part.String, Duration: duration, FileSize: size,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [24]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

var _ queue.NotificationDetailsProvider = (*notifierDetails)(nil)
var _ = filepath.Separator
