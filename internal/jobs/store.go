package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/bilibili"
	"github.com/p4ccu/bili-bak/internal/storage"
)

type jobStore struct {
	db *storage.DBManager
}

func newJobStore(db *storage.DBManager) *jobStore { return &jobStore{db: db} }

func (s *jobStore) nowLocal() string {
	return time.Now().In(storage.DefaultLocation()).Format("2006-01-02 15:04:05")
}

func (s *jobStore) nowLocalAt(now time.Time) string {
	return now.In(storage.DefaultLocation()).Format("2006-01-02 15:04:05")
}

func formatUnixLocal(sec int64) string {
	if sec <= 0 {
		return ""
	}
	return time.Unix(sec, 0).In(storage.DefaultLocation()).Format("2006-01-02 15:04:05")
}

func rawString(rt storage.RawTime) string {
	if rt.Null {
		return ""
	}
	return rt.Raw
}

// videoState 是 jobs 关注的 videos 行字段。
type videoState struct {
	ID                 int64
	Link               string
	Title              string
	Intro              string
	Cover              string
	Bvid               string
	Pubtime            storage.RawTime
	Attr               int64
	Invalid            int64
	Frozen             int64
	Page               int64
	FavTime            storage.RawTime
	VideoDownloadedNum int64
	AudioDownloadedNum int64
	Duration           int64
	UpperID            sql.NullInt64
	DeletedAt          storage.RawTime
	Type               int64
	View               int64
	Tags               storage.RawTime
	CommentsUpdatedAt  storage.RawTime
}

func (s *jobStore) getVideoState(ctx context.Context, id int64) (*videoState, bool, error) {
	var v videoState
	err := s.db.MainRead().QueryRowContext(ctx,
		`SELECT id, link, title, intro, cover, bvid, pubtime, attr, invalid, frozen, page, fav_time,
			video_downloaded_num, audio_downloaded_num, duration, upper_id, deleted_at, type, view, tags, comments_updated_at
		 FROM videos WHERE id = ?`, id).Scan(
		&v.ID, &v.Link, &v.Title, &v.Intro, &v.Cover, &v.Bvid, &v.Pubtime, &v.Attr, &v.Invalid, &v.Frozen,
		&v.Page, &v.FavTime, &v.VideoDownloadedNum, &v.AudioDownloadedNum, &v.Duration, &v.UpperID,
		&v.DeletedAt, &v.Type, &v.View, &v.Tags, &v.CommentsUpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("jobs: 查询视频 %d 失败: %w", id, err)
	}
	return &v, true, nil
}

func (s *jobStore) getVideoStateByBVID(ctx context.Context, bvid string) (*videoState, bool, error) {
	var id int64
	err := s.db.MainRead().QueryRowContext(ctx, `SELECT id FROM videos WHERE bvid = ? ORDER BY id LIMIT 1`, bvid).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return s.getVideoState(ctx, id)
}

type videoPartState struct {
	ID                  int64
	VideoID             int64
	Cid                 int64
	Page                int64
	From                string
	Part                sql.NullString
	Duration            int64
	Vid                 string
	Weblink             string
	Width               int64
	Height              int64
	Rotate              int64
	FirstFrame          string
	DanmakuDownloadedAt storage.RawTime
	VideoDownloadPath   sql.NullString
	VideoDownloadedAt   storage.RawTime
	MobileDownloadPath  sql.NullString
}

func (s *jobStore) getVideoPart(ctx context.Context, id int64) (*videoPartState, bool, error) {
	var p videoPartState
	err := s.db.MainRead().QueryRowContext(ctx,
		`SELECT id, video_id, cid, page, "from", part, duration, vid, weblink, width, height, rotate,
			first_frame, danmaku_downloaded_at, video_download_path, video_downloaded_at, mobile_download_path
		 FROM video_parts WHERE id = ?`, id).Scan(
		&p.ID, &p.VideoID, &p.Cid, &p.Page, &p.From, &p.Part, &p.Duration, &p.Vid, &p.Weblink,
		&p.Width, &p.Height, &p.Rotate, &p.FirstFrame, &p.DanmakuDownloadedAt,
		&p.VideoDownloadPath, &p.VideoDownloadedAt, &p.MobileDownloadPath,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("jobs: 查询视频分 P %d 失败: %w", id, err)
	}
	return &p, true, nil
}

type audioPartState struct {
	ID                int64
	VideoID           int64
	Sid               int64
	Duration          int64
	AudioDownloadedAt storage.RawTime
	AudioDownloadPath sql.NullString
}

func (s *jobStore) getAudioPartByVideoID(ctx context.Context, videoID int64) (*audioPartState, bool, error) {
	var a audioPartState
	err := s.db.MainRead().QueryRowContext(ctx,
		`SELECT id, video_id, sid, duration, audio_downloaded_at, audio_download_path
		 FROM audio_parts WHERE video_id = ? LIMIT 1`, videoID).Scan(
		&a.ID, &a.VideoID, &a.Sid, &a.Duration, &a.AudioDownloadedAt, &a.AudioDownloadPath,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("jobs: 查询音频分 P 失败: %w", err)
	}
	return &a, true, nil
}

// saveVideo 按 id 插入或更新 videos 行（动态列；created_at 不被覆盖）。
// 返回是否为新建。
func (s *jobStore) saveVideo(ctx context.Context, id int64, cols map[string]any, now string) (bool, error) {
	if id == 0 {
		return false, errors.New("jobs: saveVideo 需要 video id")
	}
	var exists int
	err := s.db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM videos WHERE id = ?`, id).Scan(&exists)
	if err != nil {
		return false, err
	}
	if exists > 0 {
		if len(cols) == 0 {
			return false, nil
		}
		fields := make([]string, 0, len(cols)+1)
		args := make([]any, 0, len(cols)+2)
		keys := make([]string, 0, len(cols))
		for k := range cols {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fields = append(fields, k+" = ?")
			args = append(args, cols[k])
		}
		fields = append(fields, "updated_at = ?")
		args = append(args, now, id)
		_, err := s.db.MainWrite().ExecContext(ctx, `UPDATE videos SET `+strings.Join(fields, ", ")+` WHERE id = ?`, args...)
		if err != nil {
			return false, fmt.Errorf("jobs: 更新视频 %d 失败: %w", id, err)
		}
		return false, nil
	}

	insert := map[string]any{
		"id": id, "link": "", "title": "", "intro": "", "cover": "", "bvid": "", "pubtime": now,
		"attr": 0, "invalid": 0, "frozen": 0, "cache_image": "", "page": 1, "fav_time": nil,
		"created_at": now, "updated_at": now, "video_downloaded_num": 0, "duration": 0,
		"type": 2, "audio_downloaded_num": 0, "view": 0,
	}
	for k, v := range cols {
		insert[k] = v
	}
	keys := make([]string, 0, len(insert))
	for k := range insert {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	ph := make([]string, len(keys))
	args := make([]any, len(keys))
	for i, k := range keys {
		ph[i] = "?"
		args[i] = insert[k]
	}
	if _, err := s.db.MainWrite().ExecContext(ctx,
		`INSERT INTO videos (`+strings.Join(keys, ", ")+`) VALUES (`+strings.Join(ph, ", ")+`)`, args...); err != nil {
		return false, fmt.Errorf("jobs: 插入视频 %d 失败: %w", id, err)
	}
	return true, nil
}

func (s *jobStore) upsertVideoPart(ctx context.Context, videoID int64, part bilibili.VideoPart, now string) error {
	var existingID int64
	err := s.db.MainRead().QueryRowContext(ctx,
		`SELECT id FROM video_parts WHERE video_id = ? AND cid = ? LIMIT 1`, videoID, part.Cid).Scan(&existingID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	from := part.From
	partName := part.Part
	duration := int64(part.Duration)
	width, height, rotate := int64(0), int64(0), int64(0)
	if part.Dimension != nil {
		width = int64(part.Dimension.Width)
		height = int64(part.Dimension.Height)
		rotate = int64(part.Dimension.Rotate)
	}
	firstFrame := ""
	if part.FirstFrame != nil {
		firstFrame = *part.FirstFrame
	}
	if errors.Is(err, sql.ErrNoRows) || existingID == 0 {
		_, err = s.db.MainWrite().ExecContext(ctx,
			`INSERT INTO video_parts (video_id, cid, page, "from", part, duration, vid, weblink,
				width, height, rotate, first_frame, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			videoID, part.Cid, part.Page, from, partName, duration, part.Vid, part.Weblink,
			width, height, rotate, firstFrame, now, now)
		if err != nil {
			return fmt.Errorf("jobs: 插入视频分 P cid=%d 失败: %w", part.Cid, err)
		}
		return nil
	}
	_, err = s.db.MainWrite().ExecContext(ctx,
		`UPDATE video_parts SET page = ?, "from" = ?, part = ?, duration = ?, vid = ?, weblink = ?,
			width = ?, height = ?, rotate = ?, first_frame = ?, updated_at = ? WHERE id = ?`,
		part.Page, from, partName, duration, part.Vid, part.Weblink, width, height, rotate, firstFrame, now, existingID)
	if err != nil {
		return fmt.Errorf("jobs: 更新视频分 P cid=%d 失败: %w", part.Cid, err)
	}
	return nil
}

func (s *jobStore) upsertUpper(ctx context.Context, mid int64, name, face, now string) error {
	if mid <= 0 || (name == "" && face == "") {
		return nil
	}
	_, err := s.db.MainWrite().ExecContext(ctx,
		`INSERT INTO upper (mid, name, face, created_at, updated_at) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(mid) DO UPDATE SET name = excluded.name, face = excluded.face, updated_at = excluded.updated_at`,
		mid, name, face, now, now)
	if err != nil {
		return fmt.Errorf("jobs: upsert upper %d 失败: %w", mid, err)
	}
	return nil
}

func (s *jobStore) favoriteVideoIDs(ctx context.Context, videoID int64) ([]int64, error) {
	rows, err := s.db.MainRead().QueryContext(ctx, `SELECT favorite_list_id FROM favorite_list_videos WHERE video_id = ?`, videoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *jobStore) subscriptionIDs(ctx context.Context, videoID int64) ([]int64, error) {
	rows, err := s.db.MainRead().QueryContext(ctx, `SELECT subscription_id FROM subscription_videos WHERE video_id = ?`, videoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *jobStore) upsertFavoriteList(ctx context.Context, f bilibili.FavFolder, now string) error {
	ctime := formatUnixLocal(f.Ctime)
	mtime := formatUnixLocal(f.Mtime)
	_, err := s.db.MainWrite().ExecContext(ctx,
		`INSERT INTO favorite_lists (id, title, cover, ctime, mtime, media_count, cache_image, created_at, updated_at, sort_order)
		 VALUES (?, ?, ?, ?, ?, ?, '', ?, ?, 0)
		 ON CONFLICT(id) DO UPDATE SET title = excluded.title, cover = excluded.cover, ctime = excluded.ctime,
			mtime = excluded.mtime, media_count = excluded.media_count, updated_at = excluded.updated_at`,
		f.ID, f.Title, f.Cover, ctime, mtime, f.MediaCount, now, now)
	if err != nil {
		return fmt.Errorf("jobs: upsert favorite_lists %d 失败: %w", f.ID, err)
	}
	return nil
}

func (s *jobStore) upsertSubscriptionVideo(ctx context.Context, subID, videoID int64, bvid, now string) error {
	_, err := s.db.MainWrite().ExecContext(ctx,
		`INSERT INTO subscription_videos (subscription_id, video_id, bvid, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(subscription_id, video_id) DO UPDATE SET bvid = excluded.bvid, updated_at = excluded.updated_at`,
		subID, videoID, bvid, now, now)
	if err != nil {
		return fmt.Errorf("jobs: upsert subscription_videos 失败: %w", err)
	}
	return nil
}

func (s *jobStore) attachFavoriteVideo(ctx context.Context, favID, videoID int64, pivotTime string) error {
	if pivotTime == "" {
		pivotTime = s.nowLocal()
	}
	_, err := s.db.MainWrite().ExecContext(ctx,
		`INSERT OR IGNORE INTO favorite_list_videos (favorite_list_id, video_id, created_at, updated_at)
		 VALUES (?, ?, ?, ?)`, favID, videoID, pivotTime, pivotTime)
	if err != nil {
		return fmt.Errorf("jobs: attach favorite_list_videos 失败: %w", err)
	}
	return nil
}

func (s *jobStore) videoPartExists(ctx context.Context, videoID int64) (bool, error) {
	var n int
	if err := s.db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM video_parts WHERE video_id = ?`, videoID).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

func (s *jobStore) countVideos(ctx context.Context) (int64, error) {
	var n int64
	err := s.db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM videos WHERE deleted_at IS NULL`).Scan(&n)
	return n, err
}

func (s *jobStore) updateVideoJSONField(ctx context.Context, table, column string, id int64, value any, now string) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	query := fmt.Sprintf(`UPDATE %s SET %s = ?, updated_at = ? WHERE id = ?`, table, column)
	_, err = s.db.MainWrite().ExecContext(ctx, query, string(encoded), now, id)
	return err
}

var _ = sql.ErrNoRows
