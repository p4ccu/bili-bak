package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/bilibili"
	"github.com/p4ccu/bili-bak/internal/media"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

func coverableTypeFor(modelType string) string {
	switch strings.ToLower(strings.TrimSpace(modelType)) {
	case "video", "app\\models\\video":
		return storage.CoverableTypeVideo
	case "favorite", "favorite_list", "favoritelist", "app\\models\\favoritelist":
		return storage.CoverableTypeFavoriteList
	case "subscription", "app\\models\\subscription":
		return storage.CoverableTypeSubscription
	case "upper", "up", "app\\models\\upper":
		return storage.CoverableTypeUpper
	default:
		return ""
	}
}

func mimeTypeFromFilename(filename string) string {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".svg":
		return "image/svg+xml"
	default:
		return "image/jpeg"
	}
}

func imageDimensions(path string) (int, int) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

func (d *Deps) handleDownloadCoverImage(ctx context.Context, job *queue.Job) error {
	params, err := decodePayloadMap(job)
	if err != nil {
		return err
	}
	url := payloadString(params, "url")
	if strings.TrimSpace(url) == "" {
		return nil
	}
	coverType := payloadString(params, "type")
	if coverType == "" {
		coverType = payloadString(params, "model_type")
	}
	modelType := payloadString(params, "model_type", "modelType")
	modelID := payloadInt64(params, "model_id", "modelId")
	st := newJobStore(d.DB)
	now := st.nowLocalAt(d.now())
	originalFilename := media.CoverFilenameFromURL(url)
	baseFilename := strings.TrimSuffix(originalFilename, filepath.Ext(originalFilename))

	var coverID int64
	var existingPath, existingFilename, existingMime string
	var existingSize, existingWidth, existingHeight int64
	err = d.DB.MainRead().QueryRowContext(ctx,
		`SELECT id, path, filename, mime_type, size, width, height FROM covers WHERE filename IN (?, ?) LIMIT 1`,
		originalFilename, baseFilename+".webp").Scan(&coverID, &existingPath, &existingFilename, &existingMime, &existingSize, &existingWidth, &existingHeight)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if errors.Is(err, sql.ErrNoRows) || coverID == 0 {
		rawRel := media.CoverRelativePathFromURL(url)
		rawAbs := media.AbsoluteFromRelative(d.publicRoot, rawRel)
		if _, statErr := os.Stat(rawAbs); errors.Is(statErr, os.ErrNotExist) {
			data, _, fetchErr := d.fetchImageBytes(ctx, url)
			if fetchErr != nil {
				return fetchErr
			}
			if err := os.MkdirAll(filepath.Dir(rawAbs), 0o755); err != nil {
				return err
			}
			if err := media.WriteFileAtomic(rawAbs, data, 0o644); err != nil {
				return err
			}
			_ = writeSHA256Sidecar(rawAbs)
			if d.Cache != nil {
				_, _ = d.Cache.Increment(ctx, queue.CacheKeyStatImagesSize, int64(len(data)), 0)
			}
		}
		finalAbs := rawAbs
		if d.ImageOptimizer != nil {
			var coverAttrs []any
			if coverableTypeFor(modelType) == storage.CoverableTypeVideo && modelID > 0 {
				coverAttrs = d.videoLogArgs(ctx, modelID)
			}
			if optimized := d.ImageOptimizer.Optimize(ctx, rawAbs, coverAttrs...); optimized != "" {
				finalAbs = optimized
			}
		}
		finalFilename := filepath.Base(finalAbs)
		finalRel := media.RelativeFromAbsolute(d.publicRoot, finalAbs)
		mime := mimeTypeFromFilename(finalFilename)
		size := fileSize(finalAbs)
		width, height := imageDimensions(finalAbs)
		// 若同 finalFilename 已存在（并发/已存在），复用；否则插入。
		err = d.DB.MainRead().QueryRowContext(ctx, `SELECT id, path, filename, mime_type, size, width, height FROM covers WHERE filename = ? LIMIT 1`, finalFilename).Scan(
			&coverID, &existingPath, &existingFilename, &existingMime, &existingSize, &existingWidth, &existingHeight)
		if errors.Is(err, sql.ErrNoRows) {
			res, insErr := d.DB.MainWrite().ExecContext(ctx,
				`INSERT INTO covers (type, url, filename, path, mime_type, size, width, height, created_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				coverType, url, finalFilename, finalRel, mime, size, width, height, now)
			if insErr != nil {
				return fmt.Errorf("jobs: 写入 covers 失败: %w", insErr)
			}
			coverID, _ = res.LastInsertId()
			existingPath = finalRel
		} else if err != nil {
			return err
		}
	}
	if coverID == 0 {
		return nil
	}
	if modelID > 0 {
		ctype := coverableTypeFor(modelType)
		if ctype != "" {
			if _, err := d.DB.MainWrite().ExecContext(ctx,
				`INSERT INTO coverables (cover_id, coverable_type, coverable_id, created_at, updated_at)
				 VALUES (?, ?, ?, ?, ?)
				 ON CONFLICT(coverable_id, coverable_type) DO UPDATE SET cover_id = excluded.cover_id, updated_at = excluded.updated_at`,
				coverID, ctype, modelID, now, now); err != nil {
				return fmt.Errorf("jobs: 写入 coverables 失败: %w", err)
			}
		}
	}
	// 封面成功后 debounce 2s 重建视频列表缓存。
	if d.Cache != nil {
		ok, _ := d.Cache.SetNX(ctx, queue.LockKeyRebuildVideosCache, []byte("1"), 10*time.Second)
		if ok {
			_, _ = d.enqueue(ctx, queue.EnqueueRequest{
				Queue: queue.QueueFast, JobType: queue.JobRebuildVideosCache,
				RunAt: d.now().Add(2 * time.Second),
			})
		}
	}
	return nil
}

func (d *Deps) handleRebuildVideosCache(ctx context.Context, _ *queue.Job) error {
	if d.Cache != nil {
		_ = d.Cache.Delete(ctx, queue.CacheKeyVideoListV2)
		_, _ = d.Cache.PurgeExpired(ctx)
	}
	if d.DB != nil {
		_, _ = d.DB.MainWrite().ExecContext(ctx, `DELETE FROM go_cache WHERE key = ? OR key LIKE ? OR key LIKE ? OR key = ?`,
			queue.CacheKeyVideoListV2, queue.CachePrefixFavVideos+"%", queue.CachePrefixSubVideos+"%", queue.LockKeyRebuildVideosCache)
	}
	return nil
}

func (d *Deps) handleOptimizeImages(ctx context.Context, job *queue.Job) error {
	params, err := decodePayloadMap(job)
	if err != nil {
		return err
	}
	typ := strings.ToLower(strings.TrimSpace(payloadString(params, "type")))
	modelID := payloadInt64(params, "model_id", "id")
	switch typ {
	case "cover":
		return d.optimizeCover(ctx, modelID)
	case "comment":
		return d.optimizeCommentImages(ctx, modelID)
	default:
		return nil
	}
}

func (d *Deps) optimizeCover(ctx context.Context, coverID int64) error {
	var filename, path string
	err := d.DB.MainRead().QueryRowContext(ctx, `SELECT filename, path FROM covers WHERE id = ?`, coverID).Scan(&filename, &path)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if strings.HasSuffix(strings.ToLower(filename), ".webp") {
		return nil
	}
	fullPath := media.AbsoluteFromRelative(d.publicRoot, path)
	if d.ImageOptimizer == nil {
		return nil
	}
	coverAttrs := d.coverVideoLogArgs(ctx, coverID)
	finalAbs := d.ImageOptimizer.Optimize(ctx, fullPath, coverAttrs...)
	if !strings.HasSuffix(strings.ToLower(finalAbs), ".webp") {
		return nil
	}
	desiredRel := media.CoverOptimizedRelativePath(filename)
	desiredAbs := media.AbsoluteFromRelative(d.publicRoot, desiredRel)
	if finalAbs != desiredAbs {
		if err := os.MkdirAll(filepath.Dir(desiredAbs), 0o755); err != nil {
			return err
		}
		if err := os.Rename(finalAbs, desiredAbs); err != nil {
			data, readErr := os.ReadFile(finalAbs)
			if readErr != nil {
				return readErr
			}
			if writeErr := media.WriteFileAtomic(desiredAbs, data, 0o644); writeErr != nil {
				return writeErr
			}
			_ = os.Remove(finalAbs)
		}
	}
	finalFilename := filepath.Base(desiredAbs)
	mime := "image/webp"
	size := fileSize(desiredAbs)
	width, height := imageDimensions(desiredAbs)
	_, err = d.DB.MainWrite().ExecContext(ctx,
		`UPDATE covers SET filename = ?, path = ?, mime_type = ?, size = ?, width = ?, height = ? WHERE id = ?`,
		finalFilename, desiredRel, mime, size, width, height, coverID)
	return err
}

func (d *Deps) optimizeCommentImages(ctx context.Context, commentID int64) error {
	readDB, err := d.DB.CommentReadDB()
	if err != nil {
		return err
	}
	writeDB, err := d.DB.CommentWriteDB()
	if err != nil {
		return err
	}
	var picturesRaw, emotesRaw sql.NullString
	err = readDB.QueryRowContext(ctx, `SELECT pictures, emotes FROM comments WHERE id = ?`, commentID).Scan(&picturesRaw, &emotesRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if picturesRaw.Valid && strings.Contains(picturesRaw.String, "/storage/") {
		var arr []any
		if json.Unmarshal([]byte(picturesRaw.String), &arr) == nil {
			changed := false
			for i, item := range arr {
				if s, ok := item.(string); ok && strings.HasPrefix(s, "/storage/") {
					arr[i] = upgradeDualPath(s)
					changed = true
				}
			}
			if changed {
				encoded, _ := json.Marshal(arr)
				_, _ = writeDB.ExecContext(ctx, `UPDATE comments SET pictures = ? WHERE id = ?`, string(encoded), commentID)
			}
		}
	}
	return nil
}

func upgradeDualPath(raw string) map[string]string {
	ext := filepath.Ext(raw)
	base := strings.TrimSuffix(raw, ext)
	if strings.EqualFold(ext, ".webp") {
		return map[string]string{"webp": raw, "raw": raw}
	}
	return map[string]string{"webp": base + ".webp", "raw": raw}
}

func (d *Deps) handleDownloadVideoTags(ctx context.Context, job *queue.Job) error {
	params, err := decodePayloadMap(job)
	if err != nil {
		return err
	}
	st := newJobStore(d.DB)
	videoID := payloadInt64(params, "video_id", "id")
	bvid := payloadString(params, "bvid")
	var video *videoState
	if videoID > 0 {
		video, _, err = st.getVideoState(ctx, videoID)
		if err != nil {
			return err
		}
	} else if bvid != "" {
		video, _, err = st.getVideoStateByBVID(ctx, bvid)
		if err != nil {
			return err
		}
	}
	if video == nil || !video.DeletedAt.Null || video.Invalid > 0 {
		return nil
	}
	if video.Bvid == "" {
		return nil
	}
	if d.Bilibili == nil {
		return errors.New("jobs: Bilibili 客户端未初始化")
	}
	tags, err := d.Bilibili.GetVideoTags(ctx, video.Bvid)
	if err != nil {
		if bilibili.IsCookieExpired(err) {
			d.triggerCookieExpired(ctx)
		}
		return err
	}
	out := make([]map[string]any, 0, len(tags))
	for _, tag := range tags {
		tagType := strings.TrimSpace(tag.TagType)
		if tagType == "" {
			tagType = "ordinary"
		}
		var tagID any = tag.TagID
		if tag.TagID == 0 {
			tagID = nil
		}
		out = append(out, map[string]any{
			"tag_id": tagID, "tag_name": tag.TagName, "tag_type": tagType, "jump_url": tag.JumpURL,
		})
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		return err
	}
	now := st.nowLocalAt(d.now())
	_, err = d.DB.MainWrite().ExecContext(ctx, `UPDATE videos SET tags = ?, updated_at = ? WHERE id = ?`, string(encoded), now, video.ID)
	return err
}

func (d *Deps) handleMakeHumanReadableNames(ctx context.Context, _ *queue.Job) error {
	return d.makeHumanReadableNames(ctx)
}

func (d *Deps) makeHumanReadableNames(ctx context.Context) error {
	if d.DB == nil {
		return errors.New("jobs: DB 未初始化")
	}
	rows, err := d.DB.MainRead().QueryContext(ctx, `SELECT id, COALESCE(bvid, ''), title, cover FROM videos WHERE deleted_at IS NULL AND video_downloaded_num > 0 ORDER BY id`)
	if err != nil {
		return err
	}
	videos := make([]media.EmbyVideo, 0)
	for rows.Next() {
		var id int64
		var bvid, title, cover string
		if err := rows.Scan(&id, &bvid, &title, &cover); err != nil {
			rows.Close()
			return err
		}
		v := media.EmbyVideo{ID: id, BVID: bvid, Title: title}
		// favorite/subscription names
		favRows, err := d.DB.MainRead().QueryContext(ctx,
			`SELECT f.title FROM favorite_lists f JOIN favorite_list_videos flv ON flv.favorite_list_id = f.id WHERE flv.video_id = ?`, id)
		if err == nil {
			for favRows.Next() {
				var name string
				if favRows.Scan(&name) == nil {
					v.FavoriteNames = append(v.FavoriteNames, name)
				}
			}
			favRows.Close()
		}
		subRows, err := d.DB.MainRead().QueryContext(ctx,
			`SELECT s.name FROM subscriptions s JOIN subscription_videos sv ON sv.subscription_id = s.id WHERE sv.video_id = ?`, id)
		if err == nil {
			for subRows.Next() {
				var name string
				if subRows.Scan(&name) == nil {
					v.SubscriptionNames = append(v.SubscriptionNames, name)
				}
			}
			subRows.Close()
		}
		partRows, err := d.DB.MainRead().QueryContext(ctx,
			`SELECT page, part, cid FROM video_parts WHERE video_id = ? ORDER BY page, id`, id)
		if err == nil {
			for partRows.Next() {
				var page, cid int64
				var part sql.NullString
				if partRows.Scan(&page, &part, &cid) == nil {
					v.Parts = append(v.Parts, media.EmbyPart{Page: int(page), Part: part.String, CID: cid})
				}
			}
			partRows.Close()
		}
		var coverPath sql.NullString
		_ = d.DB.MainRead().QueryRowContext(ctx,
			`SELECT c.path FROM covers c JOIN coverables cab ON cab.cover_id = c.id WHERE cab.coverable_type = ? AND cab.coverable_id = ? LIMIT 1`,
			storage.CoverableTypeVideo, id).Scan(&coverPath)
		if coverPath.Valid && coverPath.String != "" {
			v.CoverInfo = &media.EmbyCoverInfo{Path: coverPath.String}
		}
		videos = append(videos, v)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	builder := media.NewEmbyBuilder(d.humanDir, d.publicRoot, d.Logger)
	if err := builder.PrepareDirectories(); err != nil {
		return err
	}
	_, err = builder.Build(ctx, videos)
	return err
}

func (d *Deps) handleScanCoverImage(ctx context.Context, job *queue.Job) error {
	params, err := decodePayloadMap(job)
	if err != nil {
		return err
	}
	target := strings.ToLower(strings.TrimSpace(payloadString(params, "target")))
	if target == "" {
		target = "favorite"
	}
	return d.scanCoverImagesWithID(ctx, target, payloadInt64(params, "id", "model_id"))
}

func (d *Deps) scanCoverImages(ctx context.Context, target string) error {
	return d.scanCoverImagesWithID(ctx, target, 0)
}

func (d *Deps) scanCoverImagesWithID(ctx context.Context, target string, onlyID int64) error {
	enqueueCover := func(url, typ, modelType string, modelID int64) {
		_, _ = d.enqueue(ctx, queue.EnqueueRequest{
			Queue: queue.QueueDefault, JobType: queue.JobDownloadCoverImage,
			Payload: downloadCoverPayload{URL: url, Type: typ, ModelType: modelType, ModelID: modelID},
		})
	}
	switch target {
	case "favorite":
		rows, err := d.DB.MainRead().QueryContext(ctx,
			`SELECT f.id, f.cover FROM favorite_lists f WHERE f.cover IS NOT NULL AND f.cover != ''
			 AND (? = 0 OR f.id = ?)
			 AND NOT EXISTS (SELECT 1 FROM coverables cab WHERE cab.coverable_type = ? AND cab.coverable_id = f.id)`, onlyID, onlyID, storage.CoverableTypeFavoriteList)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var url string
			if err := rows.Scan(&id, &url); err != nil {
				return err
			}
			enqueueCover(url, "favorite", "favorite", id)
		}
		if err := rows.Err(); err != nil {
			return err
		}
	case "subscription":
		rows, err := d.DB.MainRead().QueryContext(ctx,
			`SELECT s.id, s.cover FROM subscriptions s WHERE s.cover IS NOT NULL AND s.cover != ''
			 AND (? = 0 OR s.id = ?)
			 AND NOT EXISTS (SELECT 1 FROM coverables cab WHERE cab.coverable_type = ? AND cab.coverable_id = s.id)`, onlyID, onlyID, storage.CoverableTypeSubscription)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var url string
			if err := rows.Scan(&id, &url); err != nil {
				return err
			}
			enqueueCover(url, "subscription", "subscription", id)
		}
		if err := rows.Err(); err != nil {
			return err
		}
	case "upper":
		rows, err := d.DB.MainRead().QueryContext(ctx,
			`SELECT u.mid, u.face FROM upper u WHERE u.face IS NOT NULL AND u.face != ''
			 AND (? = 0 OR u.mid = ?)
			 AND NOT EXISTS (SELECT 1 FROM coverables cab WHERE cab.coverable_type = ? AND cab.coverable_id = u.mid)`, onlyID, onlyID, storage.CoverableTypeUpper)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var url string
			if err := rows.Scan(&id, &url); err != nil {
				return err
			}
			enqueueCover(url, "avatar", "upper", id)
		}
		if err := rows.Err(); err != nil {
			return err
		}
	default:
		rows, err := d.DB.MainRead().QueryContext(ctx,
			`SELECT v.id, v.cover FROM videos v WHERE v.deleted_at IS NULL AND v.invalid = 0 AND v.cover IS NOT NULL AND v.cover != ''
			 AND (? = 0 OR v.id = ?)
			 AND NOT EXISTS (SELECT 1 FROM coverables cab WHERE cab.coverable_type = ? AND cab.coverable_id = v.id)`, onlyID, onlyID, storage.CoverableTypeVideo)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var url string
			if err := rows.Scan(&id, &url); err != nil {
				return err
			}
			enqueueCover(url, "video", "video", id)
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	return nil
}

var _ = http.StatusOK
