package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// FavoriteListRow 对应 favorite_lists 表一行。
type FavoriteListRow struct {
	ID         int64
	Title      string
	Cover      string
	Ctime      FlexTime
	Mtime      FlexTime
	MediaCount int
	CacheImage string
	CreatedAt  FlexTime
	UpdatedAt  FlexTime
	SortOrder  int
}

// SubscriptionRow 对应 subscriptions 表一行。
type SubscriptionRow struct {
	ID          int64
	Type        string
	Mid         string
	ListID      sql.NullString
	Name        string
	URL         string
	Cover       string
	Description string
	Total       string
	Status      int
	LastCheckAt FlexTime
	CreatedAt   FlexTime
	UpdatedAt   FlexTime
	CacheImage  string
	MediaID     sql.NullString
	SortOrder   int
}

// CoverRow 是 covers 与 coverables pivot 的合并投影。
type CoverRow struct {
	ID            int64
	Type          string
	URL           string
	Filename      string
	Path          string
	MimeType      string
	Size          int
	Width         int
	Height        int
	CreatedAt     FlexTime
	CoverableType string
	CoverableID   int64
	CoverID       int64
	PivotCreated  FlexTime
	PivotUpdated  FlexTime
}

// FavSubVideoRow 是收藏夹/订阅详情内嵌 Video 模型的轻量投影。
type FavSubVideoRow struct {
	ID                 int64
	Title              string
	Cover              string
	Pubtime            FlexTime
	FavTime            FlexTime
	Frozen             int
	Page               int
	VideoDownloadedNum int
	AudioDownloadedNum int
	Bvid               string
	Duration           int
	Invalid            int
	View               int
}

// LightweightVideoRow 是 GET /api/fav/{id}/videos 的轻量 SQL 结果行。
type LightweightVideoRow struct {
	ID                 int64
	Title              string
	Bvid               string
	Pubtime            FlexTime
	FavTime            FlexTime
	Page               int
	VideoDownloadedNum int
	AudioDownloadedNum int
	Frozen             int
	Invalid            int
	Cover              string
	CreatedAt          RawTime
	Duration           int
	View               int
	UpperID            sql.NullInt64
	UpperName          sql.NullString
	DanmakuCount       int
	CoverPath          sql.NullString
}

// FavSubRepo 封装收藏夹与订阅模块的全部主库读写（含删除订阅时的跨库评论清理）。
type FavSubRepo struct {
	db  *DBManager
	now func() time.Time
}

// NewFavSubRepo 构造收藏夹/订阅仓库。
func NewFavSubRepo(db *DBManager) *FavSubRepo {
	return &FavSubRepo{db: db, now: time.Now}
}

// SetClock 注入时钟（测试用）。
func (r *FavSubRepo) SetClock(now func() time.Time) {
	if now != nil {
		r.now = now
	}
}

func (r *FavSubRepo) nowString() string {
	return r.now().In(DefaultLocation()).Format("2006-01-02 15:04:05")
}

const favoriteListColumns = `id, title, cover, ctime, mtime, media_count, cache_image, created_at, updated_at, sort_order`

const subscriptionColumns = `id, type, mid, list_id, name, url, cover, description, total, status, last_check_at, created_at, updated_at, cache_image, media_id, sort_order`

const embeddedVideoColumns = `v.id, v.title, v.cover, v.pubtime, v.fav_time, v.frozen, v.page, v.video_downloaded_num, v.audio_downloaded_num, v.bvid, v.duration, v.invalid, v.view`

// ListFavoriteLists 返回全部收藏夹，排序严格复刻 PHP：sort_order asc, id desc。
func (r *FavSubRepo) ListFavoriteLists(ctx context.Context) ([]FavoriteListRow, error) {
	rows, err := r.db.mainRead.QueryContext(ctx,
		`SELECT `+favoriteListColumns+` FROM favorite_lists ORDER BY sort_order ASC, id DESC`)
	if err != nil {
		return nil, fmt.Errorf("storage: 查询 favorite_lists 失败: %w", err)
	}
	defer rows.Close()

	var out []FavoriteListRow
	for rows.Next() {
		row, err := scanFavoriteList(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历 favorite_lists 失败: %w", err)
	}
	return out, nil
}

// ListSubscriptions 返回全部订阅（复刻 PHP Subscription::query()->get()，不加显式 ORDER BY）。
func (r *FavSubRepo) ListSubscriptions(ctx context.Context) ([]SubscriptionRow, error) {
	rows, err := r.db.mainRead.QueryContext(ctx, `SELECT `+subscriptionColumns+` FROM subscriptions`)
	if err != nil {
		return nil, fmt.Errorf("storage: 查询 subscriptions 失败: %w", err)
	}
	defer rows.Close()

	var out []SubscriptionRow
	for rows.Next() {
		row, err := scanSubscription(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历 subscriptions 失败: %w", err)
	}
	return out, nil
}

// GetFavoriteList 按主键查询收藏夹；不存在返回 (nil, nil)。
func (r *FavSubRepo) GetFavoriteList(ctx context.Context, id int64) (*FavoriteListRow, error) {
	row := r.db.mainRead.QueryRowContext(ctx, `SELECT `+favoriteListColumns+` FROM favorite_lists WHERE id = ?`, id)
	out, err := scanFavoriteList(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return out, err
}

// GetSubscription 按主键查询订阅；不存在返回 (nil, nil)。
func (r *FavSubRepo) GetSubscription(ctx context.Context, id int64) (*SubscriptionRow, error) {
	row := r.db.mainRead.QueryRowContext(ctx, `SELECT `+subscriptionColumns+` FROM subscriptions WHERE id = ?`, id)
	out, err := scanSubscription(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return out, err
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanFavoriteList(s rowScanner) (*FavoriteListRow, error) {
	var row FavoriteListRow
	err := s.Scan(
		&row.ID, &row.Title, &row.Cover, &row.Ctime, &row.Mtime,
		&row.MediaCount, &row.CacheImage, &row.CreatedAt, &row.UpdatedAt, &row.SortOrder,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		return nil, fmt.Errorf("storage: 扫描 favorite_lists 行失败: %w", err)
	}
	return &row, nil
}

func scanSubscription(s rowScanner) (*SubscriptionRow, error) {
	var row SubscriptionRow
	err := s.Scan(
		&row.ID, &row.Type, &row.Mid, &row.ListID, &row.Name, &row.URL, &row.Cover,
		&row.Description, &row.Total, &row.Status, &row.LastCheckAt,
		&row.CreatedAt, &row.UpdatedAt, &row.CacheImage, &row.MediaID, &row.SortOrder,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		return nil, fmt.Errorf("storage: 扫描 subscriptions 行失败: %w", err)
	}
	return &row, nil
}

// ListCoversByCoverable 批量加载多态封面（coverables JOIN covers），按 coverable_id 分组。
func (r *FavSubRepo) ListCoversByCoverable(ctx context.Context, coverableType string, ids []int64) (map[int64][]CoverRow, error) {
	out := make(map[int64][]CoverRow, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, 0, len(ids)+1)
	args = append(args, coverableType)
	for i, id := range ids {
		placeholders[i] = "?"
		args = append(args, id)
	}
	query := `SELECT c.id, c.type, c.url, c.filename, c.path, c.mime_type, c.size, c.width, c.height, c.created_at,
		cb.coverable_type, cb.coverable_id, cb.cover_id, cb.created_at, cb.updated_at
		FROM coverables cb
		INNER JOIN covers c ON c.id = cb.cover_id
		WHERE cb.coverable_type = ? AND cb.coverable_id IN (` + strings.Join(placeholders, ",") + `)
		ORDER BY cb.id ASC`
	rows, err := r.db.mainRead.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("storage: 查询 coverables 失败: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var row CoverRow
		if err := rows.Scan(
			&row.ID, &row.Type, &row.URL, &row.Filename, &row.Path, &row.MimeType,
			&row.Size, &row.Width, &row.Height, &row.CreatedAt,
			&row.CoverableType, &row.CoverableID, &row.CoverID, &row.PivotCreated, &row.PivotUpdated,
		); err != nil {
			return nil, fmt.Errorf("storage: 扫描 coverables 行失败: %w", err)
		}
		out[row.CoverableID] = append(out[row.CoverableID], row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历 coverables 失败: %w", err)
	}
	return out, nil
}

// ListFavoriteVideos 返回收藏夹详情内嵌视频：fav_time DESC, created_at DESC，排除软删除。
func (r *FavSubRepo) ListFavoriteVideos(ctx context.Context, favID int64) ([]FavSubVideoRow, error) {
	query := `SELECT ` + embeddedVideoColumns + `
		FROM videos v
		INNER JOIN favorite_list_videos flv ON flv.video_id = v.id
		WHERE flv.favorite_list_id = ? AND v.deleted_at IS NULL
		ORDER BY v.fav_time DESC, v.created_at DESC`
	return r.queryVideoRows(ctx, query, favID)
}

// FavoriteLatestCoverRow 是收藏夹内最新视频的封面兜底信息。
type FavoriteLatestCoverRow struct {
	FavoriteListID int64
	Cover          string
	CoverPath      sql.NullString
}

// LatestFavoriteVideoCovers 批量返回各收藏夹内最新视频的封面（按 fav_time DESC, created_at DESC, id DESC）。
// 用于首页收藏夹封面缺失/加载失败时的兜底展示。
func (r *FavSubRepo) LatestFavoriteVideoCovers(ctx context.Context, favIDs []int64) (map[int64]FavoriteLatestCoverRow, error) {
	out := make(map[int64]FavoriteLatestCoverRow, len(favIDs))
	if len(favIDs) == 0 {
		return out, nil
	}
	placeholders := make([]string, len(favIDs))
	args := make([]any, 0, len(favIDs)+1)
	args = append(args, CoverableTypeVideo)
	for i, id := range favIDs {
		placeholders[i] = "?"
		args = append(args, id)
	}
	query := `SELECT favorite_list_id, cover, cover_path FROM (
		SELECT flv.favorite_list_id AS favorite_list_id, v.cover AS cover, c.path AS cover_path,
			ROW_NUMBER() OVER (
				PARTITION BY flv.favorite_list_id
				ORDER BY COALESCE(strftime('%s', v.fav_time), CAST(v.fav_time AS INTEGER), strftime('%s', v.created_at)) DESC,
					v.created_at DESC, v.id DESC
			) AS rn
		FROM favorite_list_videos flv
		INNER JOIN videos v ON v.id = flv.video_id AND v.deleted_at IS NULL
		LEFT JOIN coverables cb ON cb.coverable_id = v.id AND cb.coverable_type = ?
		LEFT JOIN covers c ON c.id = cb.cover_id
		WHERE flv.favorite_list_id IN (` + strings.Join(placeholders, ",") + `)
	) WHERE rn = 1`
	rows, err := r.db.mainRead.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("storage: 查询收藏夹最新视频封面失败: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var row FavoriteLatestCoverRow
		if err := rows.Scan(&row.FavoriteListID, &row.Cover, &row.CoverPath); err != nil {
			return nil, fmt.Errorf("storage: 扫描收藏夹最新视频封面失败: %w", err)
		}
		out[row.FavoriteListID] = row
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历收藏夹最新视频封面失败: %w", err)
	}
	return out, nil
}

// ListSubscriptionVideos 返回订阅详情内嵌视频（pubtime DESC，可选 created_at DESC 次序）。
func (r *FavSubRepo) ListSubscriptionVideos(ctx context.Context, subID int64, tieBreakCreatedAt bool) ([]FavSubVideoRow, error) {
	query := `SELECT ` + embeddedVideoColumns + `
		FROM videos v
		INNER JOIN subscription_videos sv ON sv.video_id = v.id
		WHERE sv.subscription_id = ? AND v.deleted_at IS NULL
		ORDER BY v.pubtime DESC`
	if tieBreakCreatedAt {
		query += `, v.created_at DESC`
	}
	return r.queryVideoRows(ctx, query, subID)
}

func (r *FavSubRepo) queryVideoRows(ctx context.Context, query string, arg int64) ([]FavSubVideoRow, error) {
	rows, err := r.db.mainRead.QueryContext(ctx, query, arg)
	if err != nil {
		return nil, fmt.Errorf("storage: 查询内嵌视频失败: %w", err)
	}
	defer rows.Close()

	var out []FavSubVideoRow
	for rows.Next() {
		var row FavSubVideoRow
		if err := rows.Scan(
			&row.ID, &row.Title, &row.Cover, &row.Pubtime, &row.FavTime, &row.Frozen,
			&row.Page, &row.VideoDownloadedNum, &row.AudioDownloadedNum, &row.Bvid,
			&row.Duration, &row.Invalid, &row.View,
		); err != nil {
			return nil, fmt.Errorf("storage: 扫描内嵌视频行失败: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历内嵌视频失败: %w", err)
	}
	return out, nil
}

const lightweightVideoSelect = `SELECT v.id, v.title, v.bvid, v.pubtime, v.fav_time, v.page,
		v.video_downloaded_num, v.audio_downloaded_num, v.frozen, v.invalid, v.cover, v.created_at,
		v.duration, v.view, v.upper_id, u.name AS upper_name,
		(SELECT COALESCE(SUM(df.count), 0) FROM danmaku_files df WHERE df.video_id = v.id) AS danmaku_count,
		c.path AS cover_path
	FROM videos v`

// lightweightVideoSelectAggregated 与 lightweightVideoSelect 列完全一致，但弹幕总数改为
// 对 danmaku_files 一次性聚合后 LEFT JOIN：适用于结果集覆盖全站/数万行的查询
// （如进度页连播清单），避免逐行相关子查询的 N 次索引查找。
const lightweightVideoSelectAggregated = `SELECT v.id, v.title, v.bvid, v.pubtime, v.fav_time, v.page,
		v.video_downloaded_num, v.audio_downloaded_num, v.frozen, v.invalid, v.cover, v.created_at,
		v.duration, v.view, v.upper_id, u.name AS upper_name,
		COALESCE(df.danmaku_total, 0) AS danmaku_count,
		c.path AS cover_path
	FROM videos v
	LEFT JOIN (SELECT video_id, SUM(count) AS danmaku_total FROM danmaku_files GROUP BY video_id) df
		ON df.video_id = v.id`

const lightweightVideoJoins = `
	LEFT JOIN coverables cb ON cb.coverable_id = v.id AND cb.coverable_type = ?
	LEFT JOIN covers c ON c.id = cb.cover_id
	LEFT JOIN upper u ON u.mid = v.upper_id`

// ListFavoriteVideosLightweight 复刻 VideoService::queryFavVideosLightweight：
// fav_time 混合格式按 COALESCE(strftime('%s',fav_time), CAST(fav_time AS INTEGER), strftime('%s',created_at)) 排序。
func (r *FavSubRepo) ListFavoriteVideosLightweight(ctx context.Context, favID int64) ([]LightweightVideoRow, error) {
	query := lightweightVideoSelect + `
	INNER JOIN favorite_list_videos flv ON flv.video_id = v.id` + lightweightVideoJoins + `
	WHERE flv.favorite_list_id = ? AND v.deleted_at IS NULL
	ORDER BY COALESCE(strftime('%s', v.fav_time), CAST(v.fav_time AS INTEGER), strftime('%s', v.created_at)) DESC, v.created_at DESC`
	return r.queryLightweightRows(ctx, query, CoverableTypeVideo, favID)
}

// ListSubscriptionVideosLightweight 复刻 VideoService::querySubVideosLightweight：pubtime DESC, created_at DESC。
func (r *FavSubRepo) ListSubscriptionVideosLightweight(ctx context.Context, subID int64) ([]LightweightVideoRow, error) {
	query := lightweightVideoSelect + `
	INNER JOIN subscription_videos sv ON sv.video_id = v.id` + lightweightVideoJoins + `
	WHERE sv.subscription_id = ? AND v.deleted_at IS NULL
	ORDER BY v.pubtime DESC, v.created_at DESC`
	return r.queryLightweightRows(ctx, query, CoverableTypeVideo, subID)
}

func (r *FavSubRepo) queryLightweightRows(ctx context.Context, query string, args ...any) ([]LightweightVideoRow, error) {
	rows, err := r.db.mainRead.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("storage: 查询轻量视频列表失败: %w", err)
	}
	defer rows.Close()

	var out []LightweightVideoRow
	for rows.Next() {
		var row LightweightVideoRow
		if err := rows.Scan(
			&row.ID, &row.Title, &row.Bvid, &row.Pubtime, &row.FavTime, &row.Page,
			&row.VideoDownloadedNum, &row.AudioDownloadedNum, &row.Frozen, &row.Invalid,
			&row.Cover, &row.CreatedAt, &row.Duration, &row.View,
			&row.UpperID, &row.UpperName, &row.DanmakuCount, &row.CoverPath,
		); err != nil {
			return nil, fmt.Errorf("storage: 扫描轻量视频行失败: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历轻量视频列表失败: %w", err)
	}
	return out, nil
}

// Reorder 在单个事务内按数组下标更新 sort_order：正数收藏夹、负数订阅（abs），0 忽略。
func (r *FavSubRepo) Reorder(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := r.db.mainWrite.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("storage: 开启排序事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for index, id := range ids {
		switch {
		case id > 0:
			if _, err := tx.ExecContext(ctx,
				`UPDATE favorite_lists SET sort_order = ? WHERE id = ?`, index, id); err != nil {
				return fmt.Errorf("storage: 更新收藏夹排序失败 (id=%d): %w", id, err)
			}
		case id < 0:
			if _, err := tx.ExecContext(ctx,
				`UPDATE subscriptions SET sort_order = ? WHERE id = ?`, index, -id); err != nil {
				return fmt.Errorf("storage: 更新订阅排序失败 (id=%d): %w", -id, err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("storage: 提交排序事务失败: %w", err)
	}
	return nil
}

// FindSubscriptionByMediaID 复刻 Subscription::where('media_id',$mediaId)->first()。
func (r *FavSubRepo) FindSubscriptionByMediaID(ctx context.Context, mediaID string) (*SubscriptionRow, error) {
	row := r.db.mainRead.QueryRowContext(ctx,
		`SELECT `+subscriptionColumns+` FROM subscriptions WHERE media_id = ? LIMIT 1`, mediaID)
	out, err := scanSubscription(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return out, err
}

// FindSubscriptionByMidListID 复刻 Subscription::where('mid',$mid)->where('list_id',$listId)->first()。
func (r *FavSubRepo) FindSubscriptionByMidListID(ctx context.Context, mid, listID string) (*SubscriptionRow, error) {
	row := r.db.mainRead.QueryRowContext(ctx,
		`SELECT `+subscriptionColumns+` FROM subscriptions WHERE mid = ? AND list_id = ? LIMIT 1`, mid, listID)
	out, err := scanSubscription(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return out, err
}

// FindSubscriptionByMidType 复刻 Subscription::where('mid',$mid)->where('type',$type)->first()。
func (r *FavSubRepo) FindSubscriptionByMidType(ctx context.Context, mid, subType string) (*SubscriptionRow, error) {
	row := r.db.mainRead.QueryRowContext(ctx,
		`SELECT `+subscriptionColumns+` FROM subscriptions WHERE mid = ? AND type = ? LIMIT 1`, mid, subType)
	out, err := scanSubscription(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return out, err
}

// subscriptionWritableColumns 是 subscriptions 表允许 Go 写入的真实列（不含 schema 外 season_id）。
var subscriptionWritableColumns = []string{
	"type", "mid", "list_id", "name", "url", "cover", "description", "total", "status", "last_check_at", "media_id",
}

func (r *FavSubRepo) writableSubscriptionColumns(cols map[string]any) ([]string, error) {
	allowed := make(map[string]struct{}, len(subscriptionWritableColumns))
	for _, c := range subscriptionWritableColumns {
		allowed[c] = struct{}{}
	}
	if len(cols) == 0 {
		return nil, nil
	}
	ordered := make([]string, 0, len(cols))
	for _, c := range subscriptionWritableColumns {
		if _, ok := cols[c]; ok {
			ordered = append(ordered, c)
		}
	}
	if len(ordered) != len(cols) {
		for k := range cols {
			if _, ok := allowed[k]; !ok {
				return nil, fmt.Errorf("storage: subscriptions 不允许写入列 %q", k)
			}
		}
	}
	return ordered, nil
}

// CreateSubscription 插入新订阅（自动写入本地 created_at/updated_at），返回新主键。
func (r *FavSubRepo) CreateSubscription(ctx context.Context, cols map[string]any) (int64, error) {
	ordered, err := r.writableSubscriptionColumns(cols)
	if err != nil {
		return 0, err
	}
	names := append(append([]string{}, ordered...), "created_at", "updated_at")
	placeholders := make([]string, len(names))
	args := make([]any, 0, len(names))
	for i, name := range ordered {
		placeholders[i] = "?"
		args = append(args, cols[name])
	}
	now := r.nowString()
	for i := len(ordered); i < len(names); i++ {
		placeholders[i] = "?"
	}
	args = append(args, now, now)

	query := `INSERT INTO subscriptions (` + strings.Join(names, ", ") + `) VALUES (` + strings.Join(placeholders, ", ") + `)`
	res, err := r.db.mainWrite.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("storage: 创建订阅失败: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("storage: 读取新订阅主键失败: %w", err)
	}
	return id, nil
}

// UpdateSubscriptionColumns 更新指定列并刷新 updated_at（空 cols 直接返回 nil）。
func (r *FavSubRepo) UpdateSubscriptionColumns(ctx context.Context, id int64, cols map[string]any) error {
	if len(cols) == 0 {
		return nil
	}
	ordered, err := r.writableSubscriptionColumns(cols)
	if err != nil {
		return err
	}
	sets := make([]string, 0, len(ordered)+1)
	args := make([]any, 0, len(ordered)+2)
	for _, col := range ordered {
		sets = append(sets, col+" = ?")
		args = append(args, cols[col])
	}
	sets = append(sets, "updated_at = ?")
	args = append(args, r.nowString(), id)
	query := `UPDATE subscriptions SET ` + strings.Join(sets, ", ") + ` WHERE id = ?`
	if _, err := r.db.mainWrite.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("storage: 更新订阅 %d 失败: %w", id, err)
	}
	return nil
}

// EnqueueJob 向 Go 自有 go_jobs 表入队（供订阅更新等异步任务使用）。
func (r *FavSubRepo) EnqueueJob(ctx context.Context, queue, jobType string, payload any, maxAttempts int) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("storage: 编码 go_jobs payload 失败: %w", err)
	}
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	now := r.nowString()
	_, err = r.db.mainWrite.ExecContext(ctx, `INSERT INTO go_jobs
		(queue, job_type, payload, unique_key, status, attempts, max_attempts, run_at, created_at, updated_at)
		VALUES (?, ?, ?, NULL, 'pending', 0, ?, ?, ?, ?)`,
		queue, jobType, string(data), maxAttempts, now, now, now)
	if err != nil {
		return fmt.Errorf("storage: 入队 go_jobs 失败 (%s): %w", jobType, err)
	}
	return nil
}

// SubscriptionVideoIDs 返回订阅关联且未软删除的视频 ID 列表。
func (r *FavSubRepo) SubscriptionVideoIDs(ctx context.Context, subID int64) ([]int64, error) {
	rows, err := r.db.mainRead.QueryContext(ctx,
		`SELECT v.id FROM videos v
		INNER JOIN subscription_videos sv ON sv.video_id = v.id
		WHERE sv.subscription_id = ? AND v.deleted_at IS NULL`, subID)
	if err != nil {
		return nil, fmt.Errorf("storage: 查询订阅视频失败: %w", err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("storage: 扫描订阅视频 ID 失败: %w", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历订阅视频失败: %w", err)
	}
	return out, nil
}

// VideoHasFavoriteReference 判断视频是否被任一收藏夹引用（favorite_list_videos）。
func (r *FavSubRepo) VideoHasFavoriteReference(ctx context.Context, videoID int64) (bool, error) {
	var exists int
	err := r.db.mainRead.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM favorite_list_videos WHERE video_id = ?)`, videoID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("storage: 查询视频收藏夹引用失败: %w", err)
	}
	return exists != 0, nil
}

// CountSubscriptionsForVideo 返回视频被多少个订阅引用。
func (r *FavSubRepo) CountSubscriptionsForVideo(ctx context.Context, videoID int64) (int, error) {
	var count int
	err := r.db.mainRead.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM subscription_videos WHERE video_id = ?`, videoID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("storage: 查询视频订阅引用数失败: %w", err)
	}
	return count, nil
}

// DeleteSubscriptionRecord 删除订阅：subscription_videos、coverables(订阅) 与 subscriptions 行。
func (r *FavSubRepo) DeleteSubscriptionRecord(ctx context.Context, subID int64) error {
	tx, err := r.db.mainWrite.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("storage: 开启删除订阅事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM subscription_videos WHERE subscription_id = ?`, subID); err != nil {
		return fmt.Errorf("storage: 删除订阅视频关联失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM coverables WHERE coverable_type = ? AND coverable_id = ?`,
		CoverableTypeSubscription, subID); err != nil {
		return fmt.Errorf("storage: 解除订阅封面关联失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM subscriptions WHERE id = ?`, subID); err != nil {
		return fmt.Errorf("storage: 删除订阅失败: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("storage: 提交删除订阅事务失败: %w", err)
	}
	return nil
}

// purgeVideosBatchSize 限制单次永久删除事务涵盖的视频数：避免超大事务长时间占用唯一写连接、
// 集中制造 WAL，并阻断其他写入。
const purgeVideosBatchSize = 200

// PurgeVideosPermanently 复刻 VideoService::deleteVideos($ids, permanent=true, requeue=false)：
// 删除视频/音频文件（保留 _mobile.mp4）、弹幕文件、评论（评论库路由）、分P/音频/关联/封面绑定与 videos 行。
// 按 purgeVideosBatchSize 分批提交，缩短单事务持锁时间。
func (r *FavSubRepo) PurgeVideosPermanently(ctx context.Context, videoIDs []int64, publicRoot string) error {
	if len(videoIDs) == 0 {
		return nil
	}
	commentDB, err := r.db.CommentWriteDB()
	if err != nil {
		return fmt.Errorf("storage: 打开评论库写连接失败: %w", err)
	}
	for start := 0; start < len(videoIDs); start += purgeVideosBatchSize {
		end := start + purgeVideosBatchSize
		if end > len(videoIDs) {
			end = len(videoIDs)
		}
		if err := r.purgeVideoBatch(ctx, commentDB, videoIDs[start:end], publicRoot); err != nil {
			return err
		}
	}
	return nil
}

func (r *FavSubRepo) purgeVideoBatch(ctx context.Context, commentDB *sql.DB, videoIDs []int64, publicRoot string) error {
	for _, vid := range videoIDs {
		if err := r.removeVideoFilesAndResetState(ctx, vid, publicRoot); err != nil {
			return err
		}
	}
	for _, vid := range videoIDs {
		if _, err := commentDB.ExecContext(ctx, `DELETE FROM comments WHERE video_id = ?`, vid); err != nil {
			return fmt.Errorf("storage: 删除视频 %d 评论失败: %w", vid, err)
		}
	}

	tx, err := r.db.mainWrite.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("storage: 开启视频永久删除事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, vid := range videoIDs {
		cids, err := txQueryInt64s(ctx, tx, `SELECT cid FROM video_parts WHERE video_id = ?`, vid)
		if err != nil {
			return err
		}
		danmakuPaths, err := txQueryDanmakuPaths(ctx, tx, vid, cids)
		if err != nil {
			return err
		}
		for _, p := range danmakuPaths {
			if err := removePublicFile(publicRoot, p, true); err != nil {
				return err
			}
		}

		if _, err := tx.ExecContext(ctx, `DELETE FROM danmaku_files WHERE video_id = ?`, vid); err != nil {
			return fmt.Errorf("storage: 删除 danmaku_files 失败 (video=%d): %w", vid, err)
		}
		if len(cids) > 0 {
			ph := strings.TrimSuffix(strings.Repeat("?,", len(cids)), ",")
			args := make([]any, len(cids))
			for i, cid := range cids {
				args[i] = cid
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM danmaku_files WHERE cid IN (`+ph+`)`, args...); err != nil {
				return fmt.Errorf("storage: 按 cid 删除 danmaku_files 失败 (video=%d): %w", vid, err)
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM danmaku WHERE cid IN (`+ph+`)`, args...); err != nil {
				return fmt.Errorf("storage: 按 cid 删除 danmaku 失败 (video=%d): %w", vid, err)
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM danmaku WHERE video_id = ?`, vid); err != nil {
			return fmt.Errorf("storage: 删除 danmaku 失败 (video=%d): %w", vid, err)
		}
		for _, stmt := range []string{
			`DELETE FROM video_parts WHERE video_id = ?`,
			`DELETE FROM audio_parts WHERE video_id = ?`,
			`DELETE FROM favorite_list_videos WHERE video_id = ?`,
			`DELETE FROM subscription_videos WHERE video_id = ?`,
		} {
			if _, err := tx.ExecContext(ctx, stmt, vid); err != nil {
				return fmt.Errorf("storage: 清理视频关联失败 (%s, video=%d): %w", stmt, vid, err)
			}
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM coverables WHERE coverable_id = ? AND coverable_type = ?`, vid, CoverableTypeVideo); err != nil {
			return fmt.Errorf("storage: 删除视频封面绑定失败 (video=%d): %w", vid, err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM videos WHERE id = ?`, vid); err != nil {
			return fmt.Errorf("storage: 删除 videos 行失败 (video=%d): %w", vid, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("storage: 提交视频永久删除事务失败: %w", err)
	}
	return nil
}

func (r *FavSubRepo) removeVideoFilesAndResetState(ctx context.Context, videoID int64, publicRoot string) error {
	// 1) 分 P 文件：videos/{video_id}.mp4 / .part{page}.mp4 / .part{cid}.mp4 及 .hash（不删除 _mobile.mp4）
	rows, err := r.db.mainRead.QueryContext(ctx,
		`SELECT cid, page FROM video_parts WHERE video_id = ?`, videoID)
	if err != nil {
		return fmt.Errorf("storage: 查询视频分P失败 (video=%d): %w", videoID, err)
	}
	type partKey struct{ cid, page int64 }
	var parts []partKey
	for rows.Next() {
		var p partKey
		if err := rows.Scan(&p.cid, &p.page); err != nil {
			_ = rows.Close()
			return fmt.Errorf("storage: 扫描视频分P失败 (video=%d): %w", videoID, err)
		}
		parts = append(parts, p)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("storage: 遍历视频分P失败 (video=%d): %w", videoID, err)
	}
	_ = rows.Close()

	for _, p := range parts {
		for _, rel := range []string{
			fmt.Sprintf("videos/%d.mp4", videoID),
			fmt.Sprintf("videos/%d.part%d.mp4", videoID, p.page),
			fmt.Sprintf("videos/%d.part%d.mp4", videoID, p.cid),
		} {
			if err := removePublicFile(publicRoot, rel, false); err != nil {
				return err
			}
			if err := removePublicFile(publicRoot, rel+".hash", false); err != nil {
				return err
			}
		}
	}
	if _, err := r.db.mainWrite.ExecContext(ctx,
		`UPDATE video_parts SET video_download_path = NULL, video_downloaded_at = NULL WHERE video_id = ?`, videoID); err != nil {
		return fmt.Errorf("storage: 重置视频分P下载状态失败 (video=%d): %w", videoID, err)
	}

	// 2) 音频文件：audio_download_path 去 /storage/ 前缀或 ltrim('/') 后相对公开根删除
	audioRows, err := r.db.mainRead.QueryContext(ctx,
		`SELECT audio_download_path FROM audio_parts WHERE video_id = ?`, videoID)
	if err != nil {
		return fmt.Errorf("storage: 查询音频分P失败 (video=%d): %w", videoID, err)
	}
	var audioPaths []string
	for audioRows.Next() {
		var p sql.NullString
		if err := audioRows.Scan(&p); err != nil {
			_ = audioRows.Close()
			return fmt.Errorf("storage: 扫描音频路径失败 (video=%d): %w", videoID, err)
		}
		if p.Valid && strings.TrimSpace(p.String) != "" {
			audioPaths = append(audioPaths, p.String)
		}
	}
	if err := audioRows.Err(); err != nil {
		_ = audioRows.Close()
		return fmt.Errorf("storage: 遍历音频分P失败 (video=%d): %w", videoID, err)
	}
	_ = audioRows.Close()

	for _, p := range audioPaths {
		if err := removePublicFile(publicRoot, normalizeStoredAudioPath(p), false); err != nil {
			return err
		}
	}
	if _, err := r.db.mainWrite.ExecContext(ctx,
		`UPDATE audio_parts SET audio_download_path = NULL, audio_downloaded_at = NULL WHERE video_id = ?`, videoID); err != nil {
		return fmt.Errorf("storage: 重置音频分P下载状态失败 (video=%d): %w", videoID, err)
	}
	return nil
}

func txQueryInt64s(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("storage: 查询失败: %w", err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			return nil, fmt.Errorf("storage: 扫描失败: %w", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历失败: %w", err)
	}
	return out, nil
}

func txQueryDanmakuPaths(ctx context.Context, tx *sql.Tx, videoID int64, cids []int64) ([]string, error) {
	query := `SELECT cid, path FROM danmaku_files WHERE video_id = ?`
	args := []any{videoID}
	if len(cids) > 0 {
		ph := strings.TrimSuffix(strings.Repeat("?,", len(cids)), ",")
		query += ` OR cid IN (` + ph + `)`
		for _, cid := range cids {
			args = append(args, cid)
		}
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("storage: 查询 danmaku_files 失败: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var cid int64
		var path sql.NullString
		if err := rows.Scan(&cid, &path); err != nil {
			return nil, fmt.Errorf("storage: 扫描 danmaku_files 失败: %w", err)
		}
		if path.Valid && strings.TrimSpace(path.String) != "" {
			out = append(out, path.String)
		} else {
			out = append(out, fmt.Sprintf("danmaku/%d.json.gz", cid))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历 danmaku_files 失败: %w", err)
	}
	return out, nil
}

func normalizeStoredAudioPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if idx := strings.Index(p, "/storage/"); idx >= 0 {
		return p[idx+len("/storage/"):]
	}
	return strings.TrimLeft(p, "/")
}

// removePublicFile 删除公开根下的相对文件；allowAbs=true 时允许删除 danmaku_files 记录的绝对路径。
func removePublicFile(publicRoot, raw string, allowAbs bool) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var target string
	if filepath.IsAbs(raw) {
		if !allowAbs {
			return nil
		}
		target = filepath.Clean(raw)
	} else {
		if strings.TrimSpace(publicRoot) == "" {
			return nil
		}
		root := filepath.Clean(publicRoot)
		rel := strings.TrimLeft(strings.ReplaceAll(raw, `\`, "/"), "/")
		target = filepath.Clean(filepath.Join(root, filepath.FromSlash(rel)))
		if !isPathInsideRoot(root, target) {
			return fmt.Errorf("storage: 拒绝删除公开根之外的文件 %q", raw)
		}
	}
	if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("storage: 删除文件失败 %s: %w", target, err)
	}
	return nil
}

func isPathInsideRoot(root, target string) bool {
	root = filepath.Clean(root)
	target = filepath.Clean(target)
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return !filepath.IsAbs(rel)
}
