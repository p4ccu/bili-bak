package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// VideoRepo 封装 videos 模块（主库 26 表）的 SQL 访问；评论表仅在永久删除时
// 经 CommentWriteDB() 路由（拆分标记存在 → comments.sqlite，否则主库）。
type VideoRepo struct {
	db  *DBManager
	now func() time.Time
}

// NewVideoRepo 构造 videos 仓库。
func NewVideoRepo(db *DBManager) *VideoRepo {
	return &VideoRepo{db: db, now: time.Now}
}

// SetClock 注入时钟（删除时 updated_at / download_queue 时间戳；测试用）。
func (r *VideoRepo) SetClock(now func() time.Time) {
	if now != nil {
		r.now = now
	}
}

func (r *VideoRepo) nowString() string {
	return r.now().In(DefaultLocation()).Format("2006-01-02 15:04:05")
}

// VideoRecord 是 videos 行（时间列按 RawTime 原样保留，由上层按字段格式化）。
type VideoRecord struct {
	ID                 int64
	Link               string
	Title              string
	Intro              string
	Cover              string
	Bvid               string
	Pubtime            RawTime
	Attr               int64
	Invalid            int64
	Frozen             int64
	CacheImage         string
	Page               int64
	FavTime            RawTime
	CreatedAt          RawTime
	UpdatedAt          RawTime
	VideoDownloadedAt  RawTime
	VideoDownloadedNum int64
	Duration           int64
	UpperID            sql.NullInt64
	DeletedAt          RawTime
	CommentsUpdatedAt  RawTime
	Type               int64
	AudioDownloadedNum int64
	Tags               RawTime
	View               int64
}

const videoSelectColumns = `id, link, title, intro, cover, bvid, pubtime, attr, invalid, frozen, ` +
	`cache_image, page, fav_time, created_at, updated_at, video_downloaded_at, ` +
	`video_downloaded_num, duration, upper_id, deleted_at, comments_updated_at, ` +
	`type, audio_downloaded_num, tags, view`

func scanVideoRecord(scanner interface{ Scan(dest ...any) error }) (VideoRecord, error) {
	var v VideoRecord
	err := scanner.Scan(
		&v.ID, &v.Link, &v.Title, &v.Intro, &v.Cover, &v.Bvid, &v.Pubtime, &v.Attr, &v.Invalid, &v.Frozen,
		&v.CacheImage, &v.Page, &v.FavTime, &v.CreatedAt, &v.UpdatedAt, &v.VideoDownloadedAt,
		&v.VideoDownloadedNum, &v.Duration, &v.UpperID, &v.DeletedAt, &v.CommentsUpdatedAt,
		&v.Type, &v.AudioDownloadedNum, &v.Tags, &v.View,
	)
	if err != nil {
		return VideoRecord{}, err
	}
	return v, nil
}

// VideoListFilter 是 GET /api/videos 的筛选/排序条件（校验由上层完成）。
type VideoListFilter struct {
	Query      string
	Status     string
	Downloaded string
	MultiPart  string
	FavID      int64
	Sort       string // ""（不排序）或 view/danmaku/duration/pubtime/favtime
	Order      string // asc / desc（默认 desc）
}

// VideoStat 是 /api/videos 与 /api/progress 的 stat 聚合结果。
//   - Downloaded / Undownloaded 使用「完整缓存」口径（见 videoDownloadedSQL），二者恒互补；
//   - Invalid / Valid / Frozen 保持原有口径不变（向后兼容）。
type VideoStat struct {
	Count        int64
	Downloaded   int64
	Invalid      int64
	Valid        int64
	Frozen       int64
	Undownloaded int64
}

// 已下载视频（完整缓存）唯一判定口径（纯 SQLite 现有字段，绝不对媒体目录 os.Stat）：
//   - 存在分 P：COALESCE(page,0) > 0（0 分 P 异常记录归入未下载）；
//   - 全部分 P 均已下载完成：COALESCE(video_downloaded_num,0) + COALESCE(audio_downloaded_num,0) >= page
//     （与旧版 needsMoreDownloadTask「未下完：audio_downloaded_num + video_downloaded_num < page」严格互补）；
//   - invalid / frozen 不参与判定：失效/冻结视频只要全部分 P 已落盘仍归入已下载。
//
// 该表达式同时用于 VideoStats 聚合、buildVideoWhere 的 status=downloaded/undownloaded 筛选
// 与 ListProgress 的逐行 is_downloaded，确保统计与列表条数完全一致。
const (
	videoDownloadedSQL   = `(COALESCE(videos.page, 0) > 0 AND (COALESCE(videos.video_downloaded_num, 0) + COALESCE(videos.audio_downloaded_num, 0)) >= COALESCE(videos.page, 0))`
	videoUndownloadedSQL = `(NOT ` + videoDownloadedSQL + `)`
)

// buildVideoWhere 构造与旧版 $query 等价的过滤条件（stat 与 list 共享）。
func buildVideoWhere(f VideoListFilter) (string, []any) {
	clauses := []string{"videos.deleted_at IS NULL"}
	args := make([]any, 0, 4)

	// query：strtolower 后以 bv 开头 → bvid 精确；纯数字 → id；否则 title LIKE %query%。
	// 空串不再追加 `title LIKE '%%'`：videos.title 为 NOT NULL，`LIKE '%%'` 恒真，省略后语义等价
	// 且避免无谓的 LIKE 逐行求值（前导通配符无法走索引）。
	if f.Query != "" {
		if strings.HasPrefix(strings.ToLower(f.Query), "bv") {
			clauses = append(clauses, "videos.bvid = ?")
			args = append(args, f.Query)
		} else if isDigits(f.Query) {
			clauses = append(clauses, "videos.id = ?")
			args = append(args, f.Query)
		} else {
			clauses = append(clauses, "videos.title LIKE ?")
			args = append(args, "%"+f.Query+"%")
		}
	}

	switch f.Status {
	case "valid":
		clauses = append(clauses, "videos.invalid = 0")
	case "invalid":
		clauses = append(clauses, "videos.invalid = 1")
	case "frozen":
		clauses = append(clauses, "videos.frozen = 1")
	case "downloaded":
		clauses = append(clauses, videoDownloadedSQL)
	case "undownloaded":
		clauses = append(clauses, videoUndownloadedSQL)
	}

	switch f.Downloaded {
	case "yes":
		clauses = append(clauses, "videos.video_downloaded_num > 0")
	case "no":
		clauses = append(clauses, "videos.video_downloaded_num = 0")
	}

	// multi_part：yes = 存在 page>1 的分 P；no = 其反集（不存在 page>1 的分 P）。
	// 两条都走 idx_video_parts_video_id_page(video_id, page) 索引查找，不再全表扫 video_parts。
	switch f.MultiPart {
	case "yes":
		clauses = append(clauses, "EXISTS (SELECT 1 FROM video_parts vp WHERE vp.video_id = videos.id AND vp.page > 1)")
	case "no":
		clauses = append(clauses, "NOT EXISTS (SELECT 1 FROM video_parts vp WHERE vp.video_id = videos.id AND vp.page > 1)")
	}

	if f.FavID > 0 {
		clauses = append(clauses, "EXISTS (SELECT 1 FROM favorite_list_videos flv WHERE flv.video_id = videos.id AND flv.favorite_list_id = ?)")
		args = append(args, f.FavID)
	} else if f.FavID < 0 {
		clauses = append(clauses, "EXISTS (SELECT 1 FROM subscription_videos sv WHERE sv.video_id = videos.id AND sv.subscription_id = ?)")
		args = append(args, -f.FavID)
	}

	return strings.Join(clauses, " AND "), args
}

// videoSortPlan 返回排序所需的可选 JOIN 与 ORDER BY 表达式。
// danmaku 排序把逐行相关子查询改为「一次聚合 + LEFT JOIN」：先按 video_id 聚合一次
// danmaku_files，再按聚合值排序（COALESCE(...,0) 与原 COALESCE(SUM(...),0) 语义一致）。
func videoSortPlan(sort string) (join, expr string) {
	switch sort {
	case "view":
		return "", "videos.view"
	case "duration":
		return "", "videos.duration"
	case "pubtime":
		return "", "videos.pubtime"
	case "favtime":
		return "", "videos.fav_time"
	case "danmaku":
		return " LEFT JOIN (SELECT video_id, SUM(count) AS danmaku_total FROM danmaku_files GROUP BY video_id) df" +
			" ON df.video_id = videos.id", "COALESCE(df.danmaku_total, 0)"
	default:
		return "", ""
	}
}

// ListVideos 按筛选/排序/分页读取 videos（不传 sort → 无 ORDER BY，保持 SQLite 自然顺序）。
func (r *VideoRepo) ListVideos(ctx context.Context, f VideoListFilter, limit, offset int) ([]VideoRecord, error) {
	where, args := buildVideoWhere(f)
	join, orderExpr := videoSortPlan(f.Sort)
	var b strings.Builder
	b.WriteString("SELECT ")
	b.WriteString(videoSelectColumns)
	b.WriteString(" FROM videos")
	b.WriteString(join)
	b.WriteString(" WHERE ")
	b.WriteString(where)
	if orderExpr != "" {
		dir := "DESC"
		if strings.EqualFold(f.Order, "asc") {
			dir = "ASC"
		}
		b.WriteString(" ORDER BY ")
		b.WriteString(orderExpr)
		b.WriteString(" ")
		b.WriteString(dir)
	}
	b.WriteString(" LIMIT ? OFFSET ?")
	args = append(args, limit, offset)

	rows, err := r.db.mainRead.QueryContext(ctx, b.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("storage: 查询 videos 列表失败: %w", err)
	}
	defer rows.Close()

	capHint := limit
	if capHint < 0 || capHint > 1000 {
		capHint = 0
	}
	out := make([]VideoRecord, 0, capHint)
	for rows.Next() {
		v, err := scanVideoRecord(rows)
		if err != nil {
			return nil, fmt.Errorf("storage: 扫描 videos 行失败: %w", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历 videos 列表失败: %w", err)
	}
	return out, nil
}

// VideoStats 按与列表相同的过滤条件聚合 stat（忽略排序与分页）。
// 单次聚合同时产出原有 count/downloaded/invalid/valid/frozen 与新增 undownloaded（无额外查询）。
func (r *VideoRepo) VideoStats(ctx context.Context, f VideoListFilter) (VideoStat, error) {
	where, args := buildVideoWhere(f)
	query := `SELECT COUNT(*),
		COALESCE(SUM(CASE WHEN ` + videoDownloadedSQL + ` THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN invalid = 1 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN invalid = 0 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN frozen = 1 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN ` + videoUndownloadedSQL + ` THEN 1 ELSE 0 END), 0)
		FROM videos WHERE ` + where
	var s VideoStat
	if err := r.db.mainRead.QueryRowContext(ctx, query, args...).Scan(
		&s.Count, &s.Downloaded, &s.Invalid, &s.Valid, &s.Frozen, &s.Undownloaded,
	); err != nil {
		return VideoStat{}, fmt.Errorf("storage: 聚合 videos stat 失败: %w", err)
	}
	return s, nil
}

// GetVideoByID 读取未软删除的视频；不存在返回 ok=false。
func (r *VideoRepo) GetVideoByID(ctx context.Context, id int64) (VideoRecord, bool, error) {
	row := r.db.mainRead.QueryRowContext(ctx,
		"SELECT "+videoSelectColumns+" FROM videos WHERE id = ? AND deleted_at IS NULL", id)
	v, err := scanVideoRecord(row)
	if errors.Is(err, sql.ErrNoRows) {
		return VideoRecord{}, false, nil
	}
	if err != nil {
		return VideoRecord{}, false, fmt.Errorf("storage: 查询 video %d 失败: %w", id, err)
	}
	return v, true, nil
}

// ListVideosByIDs 批量读取未软删除的视频（按 id IN 查询，保持 SQLite 自然顺序）。
func (r *VideoRepo) ListVideosByIDs(ctx context.Context, ids []int64) ([]VideoRecord, error) {
	if len(ids) == 0 {
		return make([]VideoRecord, 0), nil
	}
	ph := sqlPlaceholders(len(ids))
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := r.db.mainRead.QueryContext(ctx,
		"SELECT "+videoSelectColumns+" FROM videos WHERE videos.deleted_at IS NULL AND id IN ("+ph+")", args...)
	if err != nil {
		return nil, fmt.Errorf("storage: 批量查询 videos 失败: %w", err)
	}
	defer rows.Close()

	out := make([]VideoRecord, 0, len(ids))
	for rows.Next() {
		v, err := scanVideoRecord(rows)
		if err != nil {
			return nil, fmt.Errorf("storage: 扫描 videos 行失败: %w", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历 videos 批量结果失败: %w", err)
	}
	return out, nil
}

// VideoPartRecord 是 video_parts 行（Part 为 NOT NULL 但保留 NullString 兼容历史 NULL）。
type VideoPartRecord struct {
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
	CreatedAt           RawTime
	UpdatedAt           RawTime
	DanmakuDownloadedAt RawTime
	VideoDownloadPath   sql.NullString
	VideoDownloadedAt   RawTime
	MobileDownloadPath  sql.NullString
}

// ListVideoParts 读取视频全部分 P（无 ORDER BY，对齐旧版自然顺序）。
func (r *VideoRepo) ListVideoParts(ctx context.Context, videoID int64) ([]VideoPartRecord, error) {
	rows, err := r.db.mainRead.QueryContext(ctx, `SELECT id, video_id, cid, page, "from", part, duration,
		vid, weblink, width, height, rotate, first_frame, created_at, updated_at,
		danmaku_downloaded_at, video_download_path, video_downloaded_at, mobile_download_path
		FROM video_parts WHERE video_id = ?`, videoID)
	if err != nil {
		return nil, fmt.Errorf("storage: 查询 video_parts 失败: %w", err)
	}
	defer rows.Close()

	out := make([]VideoPartRecord, 0)
	for rows.Next() {
		var p VideoPartRecord
		if err := rows.Scan(
			&p.ID, &p.VideoID, &p.Cid, &p.Page, &p.From, &p.Part, &p.Duration,
			&p.Vid, &p.Weblink, &p.Width, &p.Height, &p.Rotate, &p.FirstFrame,
			&p.CreatedAt, &p.UpdatedAt, &p.DanmakuDownloadedAt,
			&p.VideoDownloadPath, &p.VideoDownloadedAt, &p.MobileDownloadPath,
		); err != nil {
			return nil, fmt.Errorf("storage: 扫描 video_parts 行失败: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历 video_parts 失败: %w", err)
	}
	return out, nil
}

// AudioPartRecord 是 audio_parts 行。
type AudioPartRecord struct {
	ID                int64
	VideoID           int64
	Sid               int64
	Duration          int64
	AudioDownloadedAt RawTime
	AudioDownloadPath sql.NullString
	CreatedAt         RawTime
	UpdatedAt         RawTime
}

// GetAudioPart 读取音频稿件的 1:1 audio_parts 记录。
func (r *VideoRepo) GetAudioPart(ctx context.Context, videoID int64) (AudioPartRecord, bool, error) {
	var a AudioPartRecord
	err := r.db.mainRead.QueryRowContext(ctx, `SELECT id, video_id, sid, duration,
		audio_downloaded_at, audio_download_path, created_at, updated_at
		FROM audio_parts WHERE video_id = ?`, videoID).Scan(
		&a.ID, &a.VideoID, &a.Sid, &a.Duration,
		&a.AudioDownloadedAt, &a.AudioDownloadPath, &a.CreatedAt, &a.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return AudioPartRecord{}, false, nil
	}
	if err != nil {
		return AudioPartRecord{}, false, fmt.Errorf("storage: 查询 audio_parts 失败: %w", err)
	}
	return a, true, nil
}

// CoverRecord 是 covers + coverables 关联行（多态封面）。
type CoverRecord struct {
	ID                 int64
	Type               string
	URL                string
	Filename           string
	Path               string
	MimeType           string
	Size               int64
	Width              int64
	Height             int64
	CreatedAt          RawTime
	PivotCoverableType string
	PivotCoverableID   int64
	PivotCoverID       int64
	PivotCreatedAt     RawTime
	PivotUpdatedAt     RawTime
}

const coverSelectColumns = `c.id, c.type, c.url, c.filename, c.path, c.mime_type,
	c.size, c.width, c.height, c.created_at,
	cab.coverable_type, cab.coverable_id, cab.cover_id, cab.created_at, cab.updated_at`

func scanCoverRecord(scanner interface{ Scan(dest ...any) error }) (CoverRecord, error) {
	var c CoverRecord
	err := scanner.Scan(
		&c.ID, &c.Type, &c.URL, &c.Filename, &c.Path, &c.MimeType,
		&c.Size, &c.Width, &c.Height, &c.CreatedAt,
		&c.PivotCoverableType, &c.PivotCoverableID, &c.PivotCoverID, &c.PivotCreatedAt, &c.PivotUpdatedAt,
	)
	if err != nil {
		return CoverRecord{}, err
	}
	return c, nil
}

// GetCover 读取某多态对象的本地封面；无封面返回 ok=false。
func (r *VideoRepo) GetCover(ctx context.Context, coverableType string, coverableID int64) (CoverRecord, bool, error) {
	row := r.db.mainRead.QueryRowContext(ctx,
		`SELECT `+coverSelectColumns+`
		FROM coverables cab JOIN covers c ON c.id = cab.cover_id
		WHERE cab.coverable_type = ? AND cab.coverable_id = ?
		ORDER BY cab.id LIMIT 1`, coverableType, coverableID)
	c, err := scanCoverRecord(row)
	if errors.Is(err, sql.ErrNoRows) {
		return CoverRecord{}, false, nil
	}
	if err != nil {
		return CoverRecord{}, false, fmt.Errorf("storage: 查询封面失败: %w", err)
	}
	return c, true, nil
}

// GetCoversByCoverableIDs 批量读取多态封面（id → CoverRecord）。
func (r *VideoRepo) GetCoversByCoverableIDs(ctx context.Context, coverableType string, ids []int64) (map[int64]CoverRecord, error) {
	out := make(map[int64]CoverRecord)
	if len(ids) == 0 {
		return out, nil
	}
	ph := sqlPlaceholders(len(ids))
	args := make([]any, 0, len(ids)+1)
	args = append(args, coverableType)
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := r.db.mainRead.QueryContext(ctx,
		`SELECT `+coverSelectColumns+`
		FROM coverables cab JOIN covers c ON c.id = cab.cover_id
		WHERE cab.coverable_type = ? AND cab.coverable_id IN (`+ph+`)
		ORDER BY cab.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("storage: 批量查询封面失败: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		c, err := scanCoverRecord(rows)
		if err != nil {
			return nil, fmt.Errorf("storage: 扫描封面行失败: %w", err)
		}
		if _, exists := out[c.PivotCoverableID]; !exists {
			out[c.PivotCoverableID] = c
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历封面失败: %w", err)
	}
	return out, nil
}

// FavoriteListRecord 是 favorite_lists 行（ctime/mtime 为混合历史时间）。
type FavoriteListRecord struct {
	ID         int64
	Title      string
	Cover      string
	Ctime      RawTime
	Mtime      RawTime
	MediaCount int64
	CacheImage string
	CreatedAt  RawTime
	UpdatedAt  RawTime
	SortOrder  int64
}

// ListFavoriteListsByVideo 读取视频所属收藏夹（belongsToMany 自然顺序）。
func (r *VideoRepo) ListFavoriteListsByVideo(ctx context.Context, videoID int64) ([]FavoriteListRecord, error) {
	rows, err := r.db.mainRead.QueryContext(ctx, `SELECT f.id, f.title, f.cover, f.ctime, f.mtime,
		f.media_count, f.cache_image, f.created_at, f.updated_at, f.sort_order
		FROM favorite_lists f
		JOIN favorite_list_videos flv ON flv.favorite_list_id = f.id
		WHERE flv.video_id = ?`, videoID)
	if err != nil {
		return nil, fmt.Errorf("storage: 查询 favorite_lists 失败: %w", err)
	}
	defer rows.Close()

	out := make([]FavoriteListRecord, 0)
	for rows.Next() {
		var f FavoriteListRecord
		if err := rows.Scan(
			&f.ID, &f.Title, &f.Cover, &f.Ctime, &f.Mtime,
			&f.MediaCount, &f.CacheImage, &f.CreatedAt, &f.UpdatedAt, &f.SortOrder,
		); err != nil {
			return nil, fmt.Errorf("storage: 扫描 favorite_lists 行失败: %w", err)
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历 favorite_lists 失败: %w", err)
	}
	return out, nil
}

// SubscriptionRecord 是 subscriptions 行（total/mid 为 varchar，last_check_at 为混合时间）。
type SubscriptionRecord struct {
	ID          int64
	Type        string
	Mid         string
	ListID      sql.NullString
	Name        string
	URL         string
	Cover       string
	Description string
	Total       string
	Status      int64
	LastCheckAt RawTime
	CreatedAt   RawTime
	UpdatedAt   RawTime
	CacheImage  string
	MediaID     sql.NullString
	SortOrder   int64
}

// ListSubscriptionsByVideo 读取视频所属订阅（belongsToMany 自然顺序）。
func (r *VideoRepo) ListSubscriptionsByVideo(ctx context.Context, videoID int64) ([]SubscriptionRecord, error) {
	rows, err := r.db.mainRead.QueryContext(ctx, `SELECT s.id, s.type, s.mid, s.list_id, s.name,
		s.url, s.cover, s.description, s.total, s.status, s.last_check_at, s.created_at,
		s.updated_at, s.cache_image, s.media_id, s.sort_order
		FROM subscriptions s
		JOIN subscription_videos sv ON sv.subscription_id = s.id
		WHERE sv.video_id = ?`, videoID)
	if err != nil {
		return nil, fmt.Errorf("storage: 查询 subscriptions 失败: %w", err)
	}
	defer rows.Close()

	out := make([]SubscriptionRecord, 0)
	for rows.Next() {
		var s SubscriptionRecord
		if err := rows.Scan(
			&s.ID, &s.Type, &s.Mid, &s.ListID, &s.Name,
			&s.URL, &s.Cover, &s.Description, &s.Total, &s.Status, &s.LastCheckAt, &s.CreatedAt,
			&s.UpdatedAt, &s.CacheImage, &s.MediaID, &s.SortOrder,
		); err != nil {
			return nil, fmt.Errorf("storage: 扫描 subscriptions 行失败: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历 subscriptions 失败: %w", err)
	}
	return out, nil
}

// UpperRecord 是 upper 行。
type UpperRecord struct {
	ID        int64
	Mid       int64
	Name      string
	Face      string
	CreatedAt RawTime
	UpdatedAt RawTime
}

// GetUpperByMID 按 upper.mid（videos.upper_id 指向该列）读取 UP 主信息。
func (r *VideoRepo) GetUpperByMID(ctx context.Context, mid int64) (UpperRecord, bool, error) {
	var u UpperRecord
	err := r.db.mainRead.QueryRowContext(ctx,
		`SELECT id, mid, name, face, created_at, updated_at FROM upper WHERE mid = ?`, mid).
		Scan(&u.ID, &u.Mid, &u.Name, &u.Face, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return UpperRecord{}, false, nil
	}
	if err != nil {
		return UpperRecord{}, false, fmt.Errorf("storage: 查询 upper 失败: %w", err)
	}
	return u, true, nil
}

// DanmakuCountByCids 统计弹幕总数：danmaku 遗留行 count + danmaku_files.count 之和。
func (r *VideoRepo) DanmakuCountByCids(ctx context.Context, cids []int64) (int64, error) {
	if len(cids) == 0 {
		return 0, nil
	}
	ph := sqlPlaceholders(len(cids))
	args := make([]any, 0, len(cids)*2)
	for _, c := range cids {
		args = append(args, c)
	}
	for _, c := range cids {
		args = append(args, c)
	}
	query := `SELECT
		(SELECT COUNT(*) FROM danmaku WHERE cid IN (` + ph + `)) +
		(SELECT COALESCE(SUM(count), 0) FROM danmaku_files WHERE cid IN (` + ph + `))`
	var n int64
	if err := r.db.mainRead.QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("storage: 统计 danmaku_count 失败: %w", err)
	}
	return n, nil
}

// GetVideoTags 读取 videos.tags 原始文本（未软删除）；不存在返回 ok=false。
func (r *VideoRepo) GetVideoTags(ctx context.Context, id int64) (RawTime, bool, error) {
	var tags RawTime
	err := r.db.mainRead.QueryRowContext(ctx,
		`SELECT tags FROM videos WHERE id = ? AND deleted_at IS NULL`, id).Scan(&tags)
	if errors.Is(err, sql.ErrNoRows) {
		return RawTime{}, false, nil
	}
	if err != nil {
		return RawTime{}, false, fmt.Errorf("storage: 查询 video tags 失败: %w", err)
	}
	return tags, true, nil
}

// ProgressRecord 是 GET /api/progress 轻量列表行。
type ProgressRecord struct {
	ID                 int64
	Title              string
	Bvid               string
	Pubtime            RawTime
	FavTime            RawTime
	Page               int64
	VideoDownloadedNum int64
	AudioDownloadedNum int64
	Frozen             int64
	Invalid            int64
	Cover              string
	CreatedAt          RawTime
	Duration           int64
	View               int64
	CoverPath          sql.NullString
	IsDownloaded       int64 // 与 VideoStats 同一 videoDownloadedSQL 口径（1=已完整下载）
}

// ActiveDownloadRecord 是 download_queue 中 pending/running 行的最小字段（进度页实时标注用）。
type ActiveDownloadRecord struct {
	VideoID     int64
	VideoPartID int64
	Status      string
}

// ListActiveDownloads 返回 download_queue 中全部 pending/running 行（running 优先）。
func (r *VideoRepo) ListActiveDownloads(ctx context.Context) ([]ActiveDownloadRecord, error) {
	rows, err := r.db.mainRead.QueryContext(ctx,
		`SELECT video_id, COALESCE(video_part_id, 0), status
		 FROM download_queue
		 WHERE status IN ('pending', 'running')
		 ORDER BY CASE status WHEN 'running' THEN 0 ELSE 1 END, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("storage: 查询活动下载队列失败: %w", err)
	}
	defer rows.Close()
	out := make([]ActiveDownloadRecord, 0)
	for rows.Next() {
		var rec ActiveDownloadRecord
		if err := rows.Scan(&rec.VideoID, &rec.VideoPartID, &rec.Status); err != nil {
			return nil, fmt.Errorf("storage: 扫描活动下载队列失败: %w", err)
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历活动下载队列失败: %w", err)
	}
	return out, nil
}

// ListProgress 读取 /api/progress 轻量列表：
//   - 排序与旧版重建 SQL 完全一致（fav_time 三种历史形态归一 epoch，空回退 created_at）；
//   - chunk=true 时应用 LIMIT/OFFSET，否则返回全量。
func (r *VideoRepo) ListProgress(ctx context.Context, chunk bool, limit, offset int) ([]ProgressRecord, error) {
	query := `SELECT videos.id, videos.title, videos.bvid, videos.pubtime, videos.fav_time,
		videos.page, videos.video_downloaded_num, videos.audio_downloaded_num,
		videos.frozen, videos.invalid, videos.cover, videos.created_at, videos.duration,
		videos.view, covers.path, ` + videoDownloadedSQL + ` AS is_downloaded
		FROM videos
		LEFT JOIN coverables ON coverables.coverable_id = videos.id AND coverables.coverable_type = ?
		LEFT JOIN covers ON covers.id = coverables.cover_id
		WHERE videos.deleted_at IS NULL
		ORDER BY COALESCE(strftime('%s', videos.fav_time), CAST(videos.fav_time AS INTEGER), strftime('%s', videos.created_at)) DESC`
	args := []any{CoverableTypeVideo}
	if chunk {
		query += " LIMIT ? OFFSET ?"
		args = append(args, limit, offset)
	}

	rows, err := r.db.mainRead.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("storage: 查询 progress 列表失败: %w", err)
	}
	defer rows.Close()

	out := make([]ProgressRecord, 0)
	for rows.Next() {
		var p ProgressRecord
		if err := rows.Scan(
			&p.ID, &p.Title, &p.Bvid, &p.Pubtime, &p.FavTime,
			&p.Page, &p.VideoDownloadedNum, &p.AudioDownloadedNum,
			&p.Frozen, &p.Invalid, &p.Cover, &p.CreatedAt, &p.Duration,
			&p.View, &p.CoverPath, &p.IsDownloaded,
		); err != nil {
			return nil, fmt.Errorf("storage: 扫描 progress 行失败: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历 progress 列表失败: %w", err)
	}
	return out, nil
}

// ListProgressPlaylist 读取进度页连播清单：
//   - 仅包含至少已下载视频/音频的视频（进度页自动连播不夹带未下载项）；
//   - 按最近下载时间倒序（video_downloaded_at DESC），同时间回退 updated_at/id。
func (r *VideoRepo) ListProgressPlaylist(ctx context.Context) ([]LightweightVideoRow, error) {
	query := lightweightVideoSelectAggregated + lightweightVideoJoins + `
		WHERE v.deleted_at IS NULL
		  AND (v.video_downloaded_num > 0 OR v.audio_downloaded_num > 0)
		ORDER BY CASE WHEN v.video_downloaded_at IS NULL OR v.video_downloaded_at = '' THEN 1 ELSE 0 END,
			v.video_downloaded_at DESC, v.updated_at DESC, v.id DESC`
	rows, err := r.db.mainRead.QueryContext(ctx, query, CoverableTypeVideo)
	if err != nil {
		return nil, fmt.Errorf("storage: 查询进度连播清单失败: %w", err)
	}
	defer rows.Close()

	out := make([]LightweightVideoRow, 0)
	for rows.Next() {
		var row LightweightVideoRow
		if err := rows.Scan(
			&row.ID, &row.Title, &row.Bvid, &row.Pubtime, &row.FavTime, &row.Page,
			&row.VideoDownloadedNum, &row.AudioDownloadedNum, &row.Frozen, &row.Invalid,
			&row.Cover, &row.CreatedAt, &row.Duration, &row.View,
			&row.UpperID, &row.UpperName, &row.DanmakuCount, &row.CoverPath,
		); err != nil {
			return nil, fmt.Errorf("storage: 扫描进度连播清单行失败: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历进度连播清单失败: %w", err)
	}
	return out, nil
}

// CountVideos 返回未软删除视频总数（/api/progress 分块模式 total）。
func (r *VideoRepo) CountVideos(ctx context.Context) (int64, error) {
	var n int64
	if err := r.db.mainRead.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM videos WHERE deleted_at IS NULL`).Scan(&n); err != nil {
		return 0, fmt.Errorf("storage: 统计 videos 总数失败: %w", err)
	}
	return n, nil
}

// ResetVideoPartDownload 清空某分 P 的下载路径与下载时间（并更新 updated_at，对齐 Eloquent save）。
func (r *VideoRepo) ResetVideoPartDownload(ctx context.Context, partID int64) error {
	_, err := r.db.mainWrite.ExecContext(ctx,
		`UPDATE video_parts SET video_download_path = NULL, video_downloaded_at = NULL, updated_at = ? WHERE id = ?`,
		r.nowString(), partID)
	if err != nil {
		return fmt.Errorf("storage: 重置 video_parts 下载状态失败: %w", err)
	}
	return nil
}

// ResetAudioPartDownload 清空音频下载路径与下载时间。
func (r *VideoRepo) ResetAudioPartDownload(ctx context.Context, audioPartID int64) error {
	_, err := r.db.mainWrite.ExecContext(ctx,
		`UPDATE audio_parts SET audio_download_path = NULL, audio_downloaded_at = NULL, updated_at = ? WHERE id = ?`,
		r.nowString(), audioPartID)
	if err != nil {
		return fmt.Errorf("storage: 重置 audio_parts 下载状态失败: %w", err)
	}
	return nil
}

// ResetVideoDownloadState 非永久删除：清零视频下载计数与下载时间（不写 deleted_at）。
func (r *VideoRepo) ResetVideoDownloadState(ctx context.Context, videoID int64) error {
	_, err := r.db.mainWrite.ExecContext(ctx,
		`UPDATE videos SET video_downloaded_num = 0, video_downloaded_at = NULL, updated_at = ? WHERE id = ?`,
		r.nowString(), videoID)
	if err != nil {
		return fmt.Errorf("storage: 重置 videos 下载状态失败: %w", err)
	}
	return nil
}

// RestoreVideo 若视频被软删除则恢复（requeue 前置；当前查询已排除软删，保持幂等）。
func (r *VideoRepo) RestoreVideo(ctx context.Context, videoID int64) error {
	_, err := r.db.mainWrite.ExecContext(ctx,
		`UPDATE videos SET deleted_at = NULL, updated_at = ? WHERE id = ? AND deleted_at IS NOT NULL`,
		r.nowString(), videoID)
	if err != nil {
		return fmt.Errorf("storage: 恢复软删除视频失败: %w", err)
	}
	return nil
}

// DeleteCommentsByVideo 经 CommentWriteDB() 删除评论（拆分激活 → comments.sqlite；否则主库）。
func (r *VideoRepo) DeleteCommentsByVideo(ctx context.Context, videoID int64) error {
	db, err := r.db.CommentWriteDB()
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM comments WHERE video_id = ?`, videoID); err != nil {
		return fmt.Errorf("storage: 删除视频 %d 评论失败: %w", videoID, err)
	}
	return nil
}

// PurgeVideoMainData 永久删除主库侧全部关联数据并硬删 videos 行（单事务）：
// danmaku / danmaku_files（按 cid 与 video_id）、video_parts、audio_parts、
// favorite_list_videos、subscription_videos、coverables（covers 本体不删）。
// 评论由调用方经 DeleteCommentsByVideo 单独处理（跨库不可进同一事务）。
func (r *VideoRepo) PurgeVideoMainData(ctx context.Context, videoID int64, cids []int64) error {
	tx, err := r.db.mainWrite.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("storage: 开启 purge 事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	exec := func(query string, args ...any) error {
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("storage: purge 执行失败 (%s): %w", query, err)
		}
		return nil
	}

	if len(cids) > 0 {
		ph := sqlPlaceholders(len(cids))
		cidArgs := make([]any, 0, len(cids))
		for _, c := range cids {
			cidArgs = append(cidArgs, c)
		}
		if err := exec(`DELETE FROM danmaku WHERE cid IN (`+ph+`)`, cidArgs...); err != nil {
			return err
		}
		if err := exec(`DELETE FROM danmaku_files WHERE cid IN (`+ph+`)`, cidArgs...); err != nil {
			return err
		}
	}
	if err := exec(`DELETE FROM danmaku WHERE video_id = ?`, videoID); err != nil {
		return err
	}
	if err := exec(`DELETE FROM danmaku_files WHERE video_id = ?`, videoID); err != nil {
		return err
	}
	if err := exec(`DELETE FROM video_parts WHERE video_id = ?`, videoID); err != nil {
		return err
	}
	if err := exec(`DELETE FROM audio_parts WHERE video_id = ?`, videoID); err != nil {
		return err
	}
	if err := exec(`DELETE FROM favorite_list_videos WHERE video_id = ?`, videoID); err != nil {
		return err
	}
	if err := exec(`DELETE FROM subscription_videos WHERE video_id = ?`, videoID); err != nil {
		return err
	}
	if err := exec(`DELETE FROM coverables WHERE coverable_type = ? AND coverable_id = ?`,
		CoverableTypeVideo, videoID); err != nil {
		return err
	}
	if err := exec(`DELETE FROM videos WHERE id = ?`, videoID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("storage: 提交 purge 事务失败: %w", err)
	}
	return nil
}

// DownloadQueueEntry 是删除 requeue 时写入 download_queue 的行。
type DownloadQueueEntry struct {
	Type        string // video | audio
	VideoID     int64
	VideoPartID *int64
	UniqueKey   string // video:{partId} | audio:{videoId}
}

// EnqueueDownload 写入/重置 download_queue 的 pending 任务：
// 已存在同 unique_key 且 pending/running 时跳过；否则 upsert 为 pending（priority=0, retry_count=0）。
func (r *VideoRepo) EnqueueDownload(ctx context.Context, e DownloadQueueEntry) error {
	tx, err := r.db.mainWrite.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("storage: 开启 download_queue 事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var active int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM download_queue WHERE unique_key = ? AND status IN ('pending','running')`,
		e.UniqueKey).Scan(&active); err != nil {
		return fmt.Errorf("storage: 查询 download_queue 活跃任务失败: %w", err)
	}
	if active > 0 {
		return tx.Commit()
	}

	now := r.nowString()
	_, err = tx.ExecContext(ctx, `INSERT INTO download_queue
		(type, video_id, video_part_id, status, priority, created_at, updated_at, unique_key, retry_count)
		VALUES (?, ?, ?, 'pending', 0, ?, ?, ?, 0)
		ON CONFLICT(unique_key) DO UPDATE SET
			type = excluded.type,
			video_id = excluded.video_id,
			video_part_id = excluded.video_part_id,
			status = 'pending',
			priority = 0,
			error_msg = NULL,
			scheduled_at = NULL,
			completed_at = NULL,
			updated_at = excluded.updated_at,
			retry_count = 0`,
		e.Type, e.VideoID, e.VideoPartID, now, now, e.UniqueKey)
	if err != nil {
		return fmt.Errorf("storage: 写入 download_queue 失败: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("storage: 提交 download_queue 事务失败: %w", err)
	}
	return nil
}

// sqlPlaceholders 生成 n 个逗号分隔的 `?` 占位符。
func sqlPlaceholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}
