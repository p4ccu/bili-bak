package jobs

import (
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/bilibili"
	"github.com/p4ccu/bili-bak/internal/media"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

func adaptiveCommentLimit(view, reply int64) int {
	score := 20
	if view > 0 {
		s := int(math.Floor(math.Log10(float64(view)) * 2))
		if s > 40 {
			s = 40
		}
		if s < 0 {
			s = 0
		}
		score += s
	}
	if reply > 0 {
		s := int(math.Floor(math.Log10(float64(reply)) * 3))
		if s > 40 {
			s = 40
		}
		if s < 0 {
			s = 0
		}
		score += s
	}
	if score > 100 {
		score = 100
	}
	return score
}

func (d *Deps) handleDownloadComments(ctx context.Context, job *queue.Job) error {
	params, err := decodePayloadMap(job)
	if err != nil {
		return err
	}
	videoID := payloadInt64(params, "video_id")
	if !d.settingBoolOn(ctx, storage.SettingDownloadCommentsEnabled, true) {
		d.logInfo("jobs: 评论下载功能未开启，跳过", d.videoLogArgs(ctx, videoID)...)
		return nil
	}
	sleepSeconds := int64(3)
	if raw, exists := params["sleep"]; exists && raw != nil {
		if n, ok := anyInt64(raw); ok {
			sleepSeconds = n
		}
	}
	if sleepSeconds > 0 {
		if err := sleepContext(ctx, time.Duration(sleepSeconds)*time.Second); err != nil {
			return err
		}
	}
	st := newJobStore(d.DB)
	video, exists, err := st.getVideoState(ctx, videoID)
	if err != nil {
		return err
	}
	if !exists || !video.DeletedAt.Null {
		return nil
	}
	attrs := videoLogArgsForState(video)
	if d.Bilibili == nil {
		return errors.New("jobs: Bilibili 客户端未初始化")
	}
	info, err := d.Bilibili.GetVideoInfo(ctx, video.Bvid)
	if err != nil {
		if bilibili.IsVideoStatusError(err) || bilibili.IsAPIErrorCode(err, -404) || bilibili.IsAPIErrorCode(err, -403) || bilibili.IsAPIErrorCode(err, 62002) || bilibili.IsAPIErrorCode(err, 62004) || bilibili.IsAPIErrorCode(err, 62012) {
			d.logWarn("jobs: 视频状态异常，跳过评论下载", appendLogAttrs(attrs, "error", err)...)
			return nil
		}
		if bilibili.IsCookieExpired(err) {
			d.triggerCookieExpired(ctx)
		}
		return err
	}
	if info == nil || info.Aid == 0 {
		d.logWarn("jobs: 视频信息为空，跳过评论下载", attrs...)
		return nil
	}
	target := adaptiveCommentLimit(infoStatView(info), infoStatReply(info))
	if raw, has := params["limit"]; has && raw != nil {
		if n, ok := anyInt64(raw); ok {
			target = int(n)
		}
	}
	// B 站主评论单页 20 条、最多 20 页（400 根评论）；历史批量任务把本地评论数+20 作为目标
	// 会出现 1000+ 的无意义目标并触发长时间楼中楼抓取（30m 超时）。此处封顶 + 时间预算兜底。
	if maxTarget := bilibili.DefaultCommentMaxPages * 20; target > maxTarget {
		target = maxTarget
	}
	comments, err := d.Bilibili.FetchVideoComments(ctx, info.Aid, &bilibili.CommentFetchOptions{
		MinCount:    target,
		MaxDuration: bilibili.DefaultCommentFetchMaxDuration,
	})
	if err != nil {
		if bilibili.IsCookieExpired(err) {
			d.triggerCookieExpired(ctx)
		}
		return err
	}
	if len(comments) == 0 {
		d.logInfo("jobs: 未获取到评论", appendLogAttrs(attrs, "oid", info.Aid)...)
		return nil
	}
	if err := d.writeComments(ctx, videoID, comments, attrs...); err != nil {
		return err
	}
	return nil
}

func infoStatView(info *bilibili.VideoInfo) int64 {
	if info == nil || info.Stat == nil {
		return 0
	}
	return info.Stat.View
}

func infoStatReply(info *bilibili.VideoInfo) int64 {
	if info == nil || info.Stat == nil {
		return 0
	}
	return info.Stat.Reply
}

type commentAsset struct {
	WebPURL   string
	RawURL    string
	FinalName string
	RawName   string
	WebPRel   string
	RawRel    string
}

func (d *Deps) fetchImageBytes(ctx context.Context, rawURL string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Referer", "https://www.bilibili.com/")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")
	resp, err := d.HTTPClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("jobs: 图片下载状态码 %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, "", err
	}
	return data, resp.Header.Get("Content-Type"), nil
}

func (d *Deps) saveCommentImage(ctx context.Context, folder, originalURL string, logAttrs ...any) (*commentAsset, error) {
	targetURL, preferWebP := media.EmoteTargetURL(originalURL)
	tryURL := originalURL
	if preferWebP && targetURL != "" {
		tryURL = targetURL
	}
	data, contentType, err := d.fetchImageBytes(ctx, tryURL)
	if err != nil && tryURL != originalURL {
		data, contentType, err = d.fetchImageBytes(ctx, originalURL)
	}
	if err != nil {
		return nil, err
	}
	ext := media.ExtensionFromContentType(contentType)
	rawRel := media.CommentImageRelativePath(folder, originalURL, ext)
	rawAbs := media.AbsoluteFromRelative(d.publicRoot, rawRel)
	if err := os.MkdirAll(filepath.Dir(rawAbs), 0o755); err != nil {
		return nil, err
	}
	// 原子替换写入：旧版容器遗留的 root 属主只读头像/配图在降权后可写目录中可被 rename 覆盖，
	// 避免 open ... permission denied 导致头像/配图全部回退远链（原 os.WriteFile 直接覆盖失败）。
	if err := media.WriteFileAtomic(rawAbs, data, 0o644); err != nil {
		return nil, err
	}
	if d.Cache != nil {
		_, _ = d.Cache.Increment(ctx, queue.CacheKeyStatImagesSize, int64(len(data)), 0)
	}
	finalAbs := rawAbs
	if d.ImageOptimizer != nil {
		if optimized := d.ImageOptimizer.Optimize(ctx, rawAbs, logAttrs...); optimized != "" {
			finalAbs = optimized
		}
	}
	finalRel := media.RelativeFromAbsolute(d.publicRoot, finalAbs)
	webpRel := finalRel
	// 若优化器输出了 .webp，则 webp 路径指向它；否则与原图相同。
	return &commentAsset{
		WebPURL:   media.StorageURLForRelative(webpRel),
		RawURL:    media.StorageURLForRelative(rawRel),
		FinalName: filepath.Base(finalAbs),
		RawName:   filepath.Base(rawAbs),
		WebPRel:   webpRel,
		RawRel:    rawRel,
	}, nil
}

func (d *Deps) processCommentPictures(ctx context.Context, urls []string, logAttrs ...any) []media.DualImagePaths {
	out := make([]media.DualImagePaths, 0, len(urls))
	for _, rawURL := range urls {
		if strings.TrimSpace(rawURL) == "" {
			continue
		}
		asset, err := d.saveCommentImage(ctx, media.CommentsDirName, rawURL, logAttrs...)
		if err != nil {
			d.logWarn("jobs: 评论配图下载失败，丢弃该项", appendLogAttrs(logAttrs, "url", rawURL, "error", err)...)
			continue
		}
		out = append(out, media.DualImagePaths{WebP: asset.WebPURL, Raw: asset.RawURL})
	}
	return out
}

func (d *Deps) processCommentAvatar(ctx context.Context, rawURL string, logAttrs ...any) string {
	if strings.TrimSpace(rawURL) == "" {
		return ""
	}
	asset, err := d.saveCommentImage(ctx, media.AvatarsDirName, rawURL, logAttrs...)
	if err != nil {
		d.logWarn("jobs: 评论头像下载失败，保留远链", appendLogAttrs(logAttrs, "error", err)...)
		return rawURL
	}
	return asset.WebPURL
}

type emoteInsert struct {
	URLHash  string
	Filename string
	Text     string
}

func (d *Deps) processCommentEmotes(ctx context.Context, raw map[string]string, logAttrs ...any) (any, []emoteInsert) {
	if len(raw) == 0 {
		return []any{}, nil
	}
	commentRead, err := d.DB.CommentReadDB()
	if err != nil {
		commentRead = nil
	}
	result := make(map[string]any, len(raw))
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	inserts := make([]emoteInsert, 0)
	allLocalized := true
	for _, text := range keys {
		rawURL := raw[text]
		if strings.TrimSpace(rawURL) == "" {
			result[text] = rawURL
			allLocalized = false
			continue
		}
		urlHash := md5Hex(rawURL)
		if commentRead != nil {
			var cachedFilename string
			if err := commentRead.QueryRowContext(ctx, `SELECT filename FROM emotes WHERE url_hash = ? LIMIT 1`, urlHash).Scan(&cachedFilename); err == nil && cachedFilename != "" {
				paths := media.EmoteCachePaths(cachedFilename)
				result[text] = paths
				continue
			}
		}
		asset, err := d.saveCommentImage(ctx, media.EmotesDirName, rawURL, logAttrs...)
		if err != nil {
			d.logWarn("jobs: 表情下载失败，保留原 URL", appendLogAttrs(logAttrs, "text", text, "error", err)...)
			result[text] = rawURL
			allLocalized = false
			continue
		}
		result[text] = media.DualImagePaths{WebP: asset.WebPURL, Raw: asset.RawURL}
		inserts = append(inserts, emoteInsert{URLHash: urlHash, Filename: asset.FinalName, Text: text})
	}
	if allLocalized {
		compressed := make([]string, 0, len(keys))
		for _, k := range keys {
			if _, ok := result[k].(media.DualImagePaths); ok {
				compressed = append(compressed, k)
			}
		}
		return compressed, inserts
	}
	return result, inserts
}

func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

func (d *Deps) writeComments(ctx context.Context, videoID int64, comments []bilibili.Comment, logAttrs ...any) error {
	if len(logAttrs) == 0 {
		logAttrs = d.videoLogArgs(ctx, videoID)
	}
	commentWrite, err := d.DB.CommentWriteDB()
	if err != nil {
		return err
	}
	now := d.now().In(storage.DefaultLocation()).Format("2006-01-02 15:04:05")
	type commentRow struct {
		RPID     int64
		OID      int64
		Mid      int64
		Uname    string
		Avatar   string
		Content  string
		Like     int64
		Root     int64
		Parent   int64
		Ctime    string
		Pictures string
		Emotes   string
		IsTop    int
	}
	rows := make([]commentRow, 0, len(comments))
	users := make(map[int64]struct {
		Uname  string
		Avatar string
	})
	emoteInserts := make([]emoteInsert, 0)
	for _, c := range comments {
		pictures := d.processCommentPictures(ctx, c.Pictures, logAttrs...)
		picsJSON, _ := json.Marshal(pictures)
		emotesVal, ins := d.processCommentEmotes(ctx, c.Emotes, logAttrs...)
		emoteInserts = append(emoteInserts, ins...)
		emotesJSON, _ := json.Marshal(emotesVal)
		avatar := d.processCommentAvatar(ctx, c.Avatar, logAttrs...)
		mid := c.Mid
		uname := c.Uname
		avatarVal := avatar
		if mid > 0 {
			users[mid] = struct {
				Uname  string
				Avatar string
			}{Uname: uname, Avatar: avatarVal}
			uname = ""
			avatarVal = ""
		}
		ctime := c.Ctime
		if strings.TrimSpace(ctime) == "" {
			ctime = now
		}
		isTop := 0
		if c.IsTop {
			isTop = 1
		}
		pics := string(picsJSON)
		if string(picsJSON) == "null" {
			pics = "[]"
		}
		emotes := string(emotesJSON)
		if string(emotesJSON) == "null" {
			emotes = "{}"
		}
		rows = append(rows, commentRow{
			RPID: c.Rpid, OID: c.Oid, Mid: mid, Uname: uname, Avatar: avatarVal,
			Content: c.Content, Like: int64(c.Like), Root: c.Root, Parent: c.Parent,
			Ctime: ctime, Pictures: pics, Emotes: emotes, IsTop: isTop,
		})
	}
	tx, err := commentWrite.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, ins := range emoteInserts {
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO emotes (url_hash, filename, text, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
			ins.URLHash, ins.Filename, ins.Text, now, now); err != nil {
			return fmt.Errorf("jobs: 写入 emotes 失败: %w", err)
		}
	}
	for mid, u := range users {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO comment_users (mid, uname, avatar, updated_at) VALUES (?, ?, ?, ?)
			 ON CONFLICT(mid) DO UPDATE SET uname = excluded.uname, avatar = excluded.avatar, updated_at = excluded.updated_at`,
			mid, u.Uname, u.Avatar, now); err != nil {
			return fmt.Errorf("jobs: 写入 comment_users 失败: %w", err)
		}
	}
	for _, row := range rows {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO comments (video_id, rpid, oid, mid, uname, avatar, content, like, root, parent,
				ctime, created_at, updated_at, pictures, emotes, is_top)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT(rpid) DO UPDATE SET oid = excluded.oid, mid = excluded.mid, uname = excluded.uname,
				avatar = excluded.avatar, content = excluded.content, like = excluded.like, root = excluded.root,
				parent = excluded.parent, ctime = excluded.ctime, pictures = excluded.pictures,
				emotes = excluded.emotes, is_top = excluded.is_top, updated_at = excluded.updated_at`,
			videoID, row.RPID, row.OID, row.Mid, row.Uname, row.Avatar, row.Content, row.Like,
			row.Root, row.Parent, row.Ctime, now, now, row.Pictures, row.Emotes, row.IsTop); err != nil {
			return fmt.Errorf("jobs: 写入 comments 失败: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if len(rows) > 0 {
		// 评论写入成功：标记系统统计缓存失效（刷新由读取方按 30s 冷却防抖，避免批任务期间高频 COUNT(*)）。
		queue.InvalidateSystemStats()
	}
	return nil
}

func (d *Deps) handleDownloadDanmaku(ctx context.Context, job *queue.Job) error {
	params, err := decodePayloadMap(job)
	if err != nil {
		return err
	}
	partID := payloadInt64(params, "video_part_id")
	st := newJobStore(d.DB)
	part, ok, err := st.getVideoPart(ctx, partID)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	video, exists, err := st.getVideoState(ctx, part.VideoID)
	if err != nil {
		return err
	}
	if !exists || !video.DeletedAt.Null {
		return nil
	}
	danmakuLogAttrs := videoLogArgsForState(video)
	engine, err := d.loadFilterEngine(ctx)
	if err != nil {
		return err
	}
	favIDs, err := st.favoriteVideoIDs(ctx, video.ID)
	if err != nil {
		return err
	}
	subIDs, err := st.subscriptionIDs(ctx, video.ID)
	if err != nil {
		return err
	}
	if engine.ShouldExcludeByFavTime(rawUnix(video.FavTime), rawUnix(video.Pubtime), d.now()) ||
		engine.ShouldExcludeByVideo(favIDs, subIDs) {
		d.logInfo("jobs: 弹幕下载过滤命中，跳过", appendLogAttrs(danmakuLogAttrs, "video_part_id", part.ID)...)
		return nil
	}
	if d.Locks != nil {
		lock, ok, err := d.Locks.Acquire(ctx, queue.DanmakuLockKey(part.Cid), 8*time.Hour)
		if err != nil {
			return err
		}
		if !ok {
			d.logInfo("jobs: 弹幕下载锁已被占用，跳过", appendLogAttrs(danmakuLogAttrs, "cid", part.Cid)...)
			return nil
		}
		defer func() { _, _ = lock.Release(context.WithoutCancel(ctx)) }()
	}
	if d.Bilibili == nil {
		return errors.New("jobs: Bilibili 客户端未初始化")
	}
	danmakus, err := d.Bilibili.GetDanmaku(ctx, part.Cid, int(part.Duration))
	if err != nil {
		if bilibili.IsCookieExpired(err) {
			d.triggerCookieExpired(ctx)
		}
		return err
	}
	items := make([]media.DanmakuItem, 0, len(danmakus))
	for _, item := range danmakus {
		items = append(items, media.DanmakuItem{
			ID: item.ID, Progress: item.Progress, Mode: int64(item.Mode), Color: item.Color, Content: item.Content,
		})
	}
	store := media.NewDanmakuStore(media.DanmakuStoreOptions{
		BasePath: d.danmakuPath, PublicRoot: d.publicRoot,
		Index:  &media.SQLDanmakuIndex{DB: d.DB.MainWrite(), Now: d.now},
		Legacy: &media.SQLLegacyDanmaku{DB: d.DB.MainWrite()},
		Logger: d.loggerWithAttrs(danmakuLogAttrs...), Now: d.now,
	})
	videoID := video.ID
	saved, err := store.Save(ctx, part.Cid, &videoID, items)
	if err != nil {
		return err
	}
	now := st.nowLocalAt(d.now())
	_, _ = d.DB.MainWrite().ExecContext(ctx,
		`UPDATE video_parts SET danmaku_downloaded_at = ?, updated_at = ? WHERE id = ?`, now, now, part.ID)
	d.logInfo("jobs: 弹幕归档完成", appendLogAttrs(danmakuLogAttrs, "cid", part.Cid, "count", saved)...)
	return nil
}

var _ = sql.ErrNoRows
