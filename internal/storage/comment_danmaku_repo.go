// 评论与弹幕模块的存储访问层（只读查询 + go_jobs 入队）。
// 红线 1/2：comments / comment_users / emotes 三表的一切查询必须走 DBManager.CommentReadDB()
// （拆分标记存在 → comments.sqlite；否则回落主库同名表），绝不写死主库连接。
// 红线 3：danmaku / danmaku_files 始终位于主库（不参与拆分）。
package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// inClauseChunk 限制单条 SQL 的 IN (...) 参数个数，避免超出 SQLite 变量上限。
const inClauseChunk = 400

// JobTimeFormat 是 go_jobs 时间列（run_at/created_at/updated_at/locked_at）的存储格式：
// 应用时区（默认 Asia/Shanghai）本地 `Y-m-d H:i:s`，与 settings/业务表本地时间一致且可字典序排序。
const JobTimeFormat = "2006-01-02 15:04:05"

// FormatJobTime 按应用时区格式化 go_jobs 时间列。
func FormatJobTime(t time.Time) string {
	return t.In(DefaultLocation()).Format(JobTimeFormat)
}

// commentSelectColumns 是 comments 表 17 列的固定顺序（对齐 docs/refactor/schema_comments.sql）。
const commentSelectColumns = `id, video_id, rpid, oid, mid, uname, avatar, content, "like", root, parent, ctime, created_at, updated_at, pictures, emotes, is_top`

// CommentRow 是 comments 表的原始行（字段与 schema_comments.sql 一一对应）。
type CommentRow struct {
	ID        int64
	VideoID   int64
	RPID      int64
	OID       int64
	Mid       int64
	Uname     string
	Avatar    string
	Content   string
	Like      int64
	Root      int64
	Parent    int64
	Ctime     FlexTime
	CreatedAt FlexTime
	UpdatedAt FlexTime
	Pictures  sql.NullString
	Emotes    sql.NullString
	IsTop     int64
}

// CommentUserRow 是 comment_users 表行（mid 主键 + uname/avatar/updated_at）。
type CommentUserRow struct {
	Mid       int64
	Uname     string
	Avatar    string
	UpdatedAt FlexTime
}

// EmoteRow 是 EmoteResolver 查询所需的最小 emotes 表行。
type EmoteRow struct {
	Text     string
	Filename string
}

// DanmakuFileMeta 是 danmaku_files 表按 cid 的索引元数据（参与 ETag 计算）。
type DanmakuFileMeta struct {
	Exists    bool
	Count     int64
	UpdatedAt FlexTime
}

// LegacyDanmakuRow 是主库 danmaku 表遗留行（5 列：id/progress/mode/color/content）。
type LegacyDanmakuRow struct {
	ID       int64
	Progress int64
	Mode     int64
	Color    sql.NullInt64
	Content  string
}

// CommentVideoRow 是本模块写接口查视频所需的最小列集（软删除已由 SQL 过滤）。
type CommentVideoRow struct {
	ID   int64
	BVID string
	Type int64
}

// VideoPartRow 是 video_parts 表定位弹幕任务所需的最小列集。
type VideoPartRow struct {
	ID      int64
	VideoID int64
	CID     int64
	Page    int64
}

// GoJob 是待写入 go_jobs 表的后台任务（见 docs/refactor/rules/04_jobs_cron_ops.md §1.4）。
type GoJob struct {
	Queue       string
	JobType     string
	Payload     any
	MaxAttempts int
	RunAt       time.Time
	Now         time.Time // 零值取 time.Now()
}

// CommentDanmakuRepo 封装评论/弹幕模块的存储访问。
type CommentDanmakuRepo struct {
	db *DBManager
}

// NewCommentDanmakuRepo 构造仓库。
func NewCommentDanmakuRepo(db *DBManager) *CommentDanmakuRepo {
	return &CommentDanmakuRepo{db: db}
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func dedupeInt64(in []int64) []int64 {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[int64]struct{}, len(in))
	out := make([]int64, 0, len(in))
	for _, v := range in {
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func dedupeStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func scanCommentRow(scanner interface{ Scan(dest ...any) error }) (CommentRow, error) {
	var r CommentRow
	var uname, avatar, content sql.NullString
	if err := scanner.Scan(
		&r.ID, &r.VideoID, &r.RPID, &r.OID, &r.Mid, &uname, &avatar, &content,
		&r.Like, &r.Root, &r.Parent, &r.Ctime, &r.CreatedAt, &r.UpdatedAt,
		&r.Pictures, &r.Emotes, &r.IsTop,
	); err != nil {
		return CommentRow{}, err
	}
	r.Uname, r.Avatar, r.Content = uname.String, avatar.String, content.String
	return r, nil
}

func queryCommentRows(ctx context.Context, db *sql.DB, query string, args ...any) ([]CommentRow, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]CommentRow, 0)
	for rows.Next() {
		r, err := scanCommentRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// ListMainComments 查询某视频的主评论页：video_id = ? AND root = 0 ORDER BY is_top DESC, like DESC。
// videoIDParam 原样绑定（与旧版 `where('video_id', $id)` 一致，非数字/不存在 → 空结果）。
func (r *CommentDanmakuRepo) ListMainComments(ctx context.Context, videoIDParam string, limit, offset int) ([]CommentRow, error) {
	db, err := r.db.CommentReadDB()
	if err != nil {
		return nil, fmt.Errorf("storage: 获取评论库读连接失败: %w", err)
	}
	q := `SELECT ` + commentSelectColumns +
		` FROM comments WHERE video_id = ? AND root = 0 ORDER BY is_top DESC, "like" DESC LIMIT ? OFFSET ?`
	rows, err := queryCommentRows(ctx, db, q, videoIDParam, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("storage: 查询主评论失败: %w", err)
	}
	return rows, nil
}

// CountMainComments 统计主评论总数（video_id = ? AND root = 0）。
func (r *CommentDanmakuRepo) CountMainComments(ctx context.Context, videoIDParam string) (int64, error) {
	db, err := r.db.CommentReadDB()
	if err != nil {
		return 0, fmt.Errorf("storage: 获取评论库读连接失败: %w", err)
	}
	var n int64
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM comments WHERE video_id = ? AND root = 0`, videoIDParam).Scan(&n); err != nil {
		return 0, fmt.Errorf("storage: 统计主评论失败: %w", err)
	}
	return n, nil
}

// ListRepliesByRootPage 查询楼中楼分页：root = ? ORDER BY like DESC（无 video_id 条件，对齐旧版关系查询）。
func (r *CommentDanmakuRepo) ListRepliesByRootPage(ctx context.Context, rootIDParam string, limit, offset int) ([]CommentRow, error) {
	db, err := r.db.CommentReadDB()
	if err != nil {
		return nil, fmt.Errorf("storage: 获取评论库读连接失败: %w", err)
	}
	q := `SELECT ` + commentSelectColumns +
		` FROM comments WHERE root = ? ORDER BY "like" DESC LIMIT ? OFFSET ?`
	rows, err := queryCommentRows(ctx, db, q, rootIDParam, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("storage: 查询楼中楼失败: %w", err)
	}
	return rows, nil
}

// CountRepliesByRoot 统计某 root 的楼中楼总数。
func (r *CommentDanmakuRepo) CountRepliesByRoot(ctx context.Context, rootIDParam string) (int64, error) {
	db, err := r.db.CommentReadDB()
	if err != nil {
		return 0, fmt.Errorf("storage: 获取评论库读连接失败: %w", err)
	}
	var n int64
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM comments WHERE root = ?`, rootIDParam).Scan(&n); err != nil {
		return 0, fmt.Errorf("storage: 统计楼中楼失败: %w", err)
	}
	return n, nil
}

// ReplyCountsByRoot 批量统计主评论 rpid 集合的 replies_count（root IN (...) GROUP BY root）。
func (r *CommentDanmakuRepo) ReplyCountsByRoot(ctx context.Context, rootRPIDs []int64) (map[int64]int64, error) {
	out := make(map[int64]int64, len(rootRPIDs))
	roots := dedupeInt64(rootRPIDs)
	if len(roots) == 0 {
		return out, nil
	}
	db, err := r.db.CommentReadDB()
	if err != nil {
		return nil, fmt.Errorf("storage: 获取评论库读连接失败: %w", err)
	}
	for start := 0; start < len(roots); start += inClauseChunk {
		end := start + inClauseChunk
		if end > len(roots) {
			end = len(roots)
		}
		chunk := roots[start:end]
		args := make([]any, len(chunk))
		for i, v := range chunk {
			args[i] = v
		}
		q := `SELECT root, COUNT(*) FROM comments WHERE root IN (` + placeholders(len(chunk)) + `) GROUP BY root`
		rows, err := db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, fmt.Errorf("storage: 统计 replies_count 失败: %w", err)
		}
		for rows.Next() {
			var root, n int64
			if err := rows.Scan(&root, &n); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("storage: 扫描 replies_count 失败: %w", err)
			}
			out[root] = n
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("storage: 遍历 replies_count 失败: %w", err)
		}
		_ = rows.Close()
	}
	return out, nil
}

// TopRepliesByRoots 批量取每个主评论 rpid 的前 perRoot 条回复（按 like DESC）。
// 使用 SQLite 窗口函数 ROW_NUMBER() PARTITION BY root，结果有界（≤ perRoot × len(roots)），
// 避免把超大热评（数万楼）整批读入内存；每个 root 内保持 like DESC 顺序。
func (r *CommentDanmakuRepo) TopRepliesByRoots(ctx context.Context, rootRPIDs []int64, perRoot int) (map[int64][]CommentRow, error) {
	out := make(map[int64][]CommentRow, len(rootRPIDs))
	roots := dedupeInt64(rootRPIDs)
	if len(roots) == 0 || perRoot <= 0 {
		return out, nil
	}
	db, err := r.db.CommentReadDB()
	if err != nil {
		return nil, fmt.Errorf("storage: 获取评论库读连接失败: %w", err)
	}
	for start := 0; start < len(roots); start += inClauseChunk {
		end := start + inClauseChunk
		if end > len(roots) {
			end = len(roots)
		}
		chunk := roots[start:end]
		args := make([]any, 0, len(chunk)+1)
		for _, v := range chunk {
			args = append(args, v)
		}
		args = append(args, perRoot)

		q := `SELECT root, ` + commentSelectColumns + ` FROM (` +
			`SELECT ` + commentSelectColumns + `, ` +
			`ROW_NUMBER() OVER (PARTITION BY root ORDER BY "like" DESC) AS rn ` +
			`FROM comments WHERE root IN (` + placeholders(len(chunk)) + `)` +
			`) WHERE rn <= ? ORDER BY root, rn`

		rows, err := db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, fmt.Errorf("storage: 查询楼中楼预览失败: %w", err)
		}
		for rows.Next() {
			var root int64
			var row CommentRow
			var uname, avatar, content sql.NullString
			if err := rows.Scan(
				&root,
				&row.ID, &row.VideoID, &row.RPID, &row.OID, &row.Mid, &uname, &avatar, &content,
				&row.Like, &row.Root, &row.Parent, &row.Ctime, &row.CreatedAt, &row.UpdatedAt,
				&row.Pictures, &row.Emotes, &row.IsTop,
			); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("storage: 扫描楼中楼预览失败: %w", err)
			}
			row.Uname, row.Avatar, row.Content = uname.String, avatar.String, content.String
			out[root] = append(out[root], row)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("storage: 遍历楼中楼预览失败: %w", err)
		}
		_ = rows.Close()
	}
	return out, nil
}

// ListCommentUsers 按 mid 批量查询 comment_users（评论库路由）。
func (r *CommentDanmakuRepo) ListCommentUsers(ctx context.Context, mids []int64) (map[int64]CommentUserRow, error) {
	out := make(map[int64]CommentUserRow, len(mids))
	uniq := dedupeInt64(mids)
	if len(uniq) == 0 {
		return out, nil
	}
	db, err := r.db.CommentReadDB()
	if err != nil {
		return nil, fmt.Errorf("storage: 获取评论库读连接失败: %w", err)
	}
	for start := 0; start < len(uniq); start += inClauseChunk {
		end := start + inClauseChunk
		if end > len(uniq) {
			end = len(uniq)
		}
		chunk := uniq[start:end]
		args := make([]any, len(chunk))
		for i, v := range chunk {
			args[i] = v
		}
		q := `SELECT mid, uname, avatar, updated_at FROM comment_users WHERE mid IN (` + placeholders(len(chunk)) + `)`
		rows, err := db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, fmt.Errorf("storage: 查询 comment_users 失败: %w", err)
		}
		for rows.Next() {
			var u CommentUserRow
			var uname, avatar sql.NullString
			if err := rows.Scan(&u.Mid, &uname, &avatar, &u.UpdatedAt); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("storage: 扫描 comment_users 失败: %w", err)
			}
			u.Uname, u.Avatar = uname.String, avatar.String
			out[u.Mid] = u
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("storage: 遍历 comment_users 失败: %w", err)
		}
		_ = rows.Close()
	}
	return out, nil
}

// ListEmotesByTexts 按 text 批量查询 emotes（评论库路由）；返回顺序即数据库返回顺序
// （同 text 多行时由调用方按“后出现覆盖先出现”处理，对齐 EmoteResolver::prime）。
func (r *CommentDanmakuRepo) ListEmotesByTexts(ctx context.Context, texts []string) ([]EmoteRow, error) {
	uniq := dedupeStrings(texts)
	if len(uniq) == 0 {
		return nil, nil
	}
	db, err := r.db.CommentReadDB()
	if err != nil {
		return nil, fmt.Errorf("storage: 获取评论库读连接失败: %w", err)
	}
	out := make([]EmoteRow, 0, len(uniq))
	for start := 0; start < len(uniq); start += inClauseChunk {
		end := start + inClauseChunk
		if end > len(uniq) {
			end = len(uniq)
		}
		chunk := uniq[start:end]
		args := make([]any, len(chunk))
		for i, v := range chunk {
			args[i] = v
		}
		q := `SELECT text, filename FROM emotes WHERE text IN (` + placeholders(len(chunk)) + `)`
		rows, err := db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, fmt.Errorf("storage: 查询 emotes 失败: %w", err)
		}
		for rows.Next() {
			var text, filename sql.NullString
			if err := rows.Scan(&text, &filename); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("storage: 扫描 emotes 失败: %w", err)
			}
			if !text.Valid || text.String == "" {
				continue
			}
			out = append(out, EmoteRow{Text: text.String, Filename: filename.String})
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("storage: 遍历 emotes 失败: %w", err)
		}
		_ = rows.Close()
	}
	return out, nil
}

// GetDanmakuFileMeta 读取 danmaku_files 索引（始终主库）；不存在时 Exists=false。
func (r *CommentDanmakuRepo) GetDanmakuFileMeta(ctx context.Context, cidParam string) (DanmakuFileMeta, error) {
	var meta DanmakuFileMeta
	var count sql.NullInt64
	var updated FlexTime
	err := r.db.MainRead().QueryRowContext(ctx,
		`SELECT count, updated_at FROM danmaku_files WHERE cid = ? LIMIT 1`, cidParam).Scan(&count, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return DanmakuFileMeta{}, nil
	}
	if err != nil {
		return DanmakuFileMeta{}, fmt.Errorf("storage: 读取 danmaku_files 失败: %w", err)
	}
	meta.Exists = true
	if count.Valid {
		meta.Count = count.Int64
	}
	meta.UpdatedAt = updated
	return meta, nil
}

// CountLegacyDanmaku 统计主库 danmaku 表该 cid 的遗留行数（参与 ETag 计算）。
func (r *CommentDanmakuRepo) CountLegacyDanmaku(ctx context.Context, cidParam string) (int64, error) {
	var n int64
	if err := r.db.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM danmaku WHERE cid = ?`, cidParam).Scan(&n); err != nil {
		return 0, fmt.Errorf("storage: 统计 danmaku 遗留行失败: %w", err)
	}
	return n, nil
}

// ListLegacyDanmaku 读取主库 danmaku 表该 cid 的遗留行（无排序，对齐 DanmakuFileStore::legacyRows）。
func (r *CommentDanmakuRepo) ListLegacyDanmaku(ctx context.Context, cidParam string) ([]LegacyDanmakuRow, error) {
	rows, err := r.db.MainRead().QueryContext(ctx,
		`SELECT id, progress, mode, color, content FROM danmaku WHERE cid = ?`, cidParam)
	if err != nil {
		return nil, fmt.Errorf("storage: 查询 danmaku 遗留行失败: %w", err)
	}
	defer rows.Close()

	out := make([]LegacyDanmakuRow, 0)
	for rows.Next() {
		var row LegacyDanmakuRow
		var content sql.NullString
		if err := rows.Scan(&row.ID, &row.Progress, &row.Mode, &row.Color, &content); err != nil {
			return nil, fmt.Errorf("storage: 扫描 danmaku 遗留行失败: %w", err)
		}
		row.Content = content.String
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历 danmaku 遗留行失败: %w", err)
	}
	return out, nil
}

// FindVideo 按 id 查视频（排除软删除）；不存在返回 (nil, nil)。
func (r *CommentDanmakuRepo) FindVideo(ctx context.Context, idParam string) (*CommentVideoRow, error) {
	var v CommentVideoRow
	var bvid sql.NullString
	var typ sql.NullInt64
	err := r.db.MainRead().QueryRowContext(ctx,
		`SELECT id, bvid, type FROM videos WHERE id = ? AND deleted_at IS NULL LIMIT 1`, idParam).
		Scan(&v.ID, &bvid, &typ)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("storage: 查询视频失败: %w", err)
	}
	v.BVID = bvid.String
	v.Type = typ.Int64
	return &v, nil
}

// ListVideoParts 查询视频分 P；orderByPage=true 时按 page 升序（refresh 语义），
// 否则不排序（update-danmaku 语义，SQLite 默认返回顺序）。
func (r *CommentDanmakuRepo) ListVideoParts(ctx context.Context, videoID int64, orderByPage bool) ([]VideoPartRow, error) {
	q := `SELECT id, video_id, cid, page FROM video_parts WHERE video_id = ?`
	if orderByPage {
		q += ` ORDER BY page`
	}
	rows, err := r.db.MainRead().QueryContext(ctx, q, videoID)
	if err != nil {
		return nil, fmt.Errorf("storage: 查询 video_parts 失败: %w", err)
	}
	defer rows.Close()

	out := make([]VideoPartRow, 0)
	for rows.Next() {
		var p VideoPartRow
		if err := rows.Scan(&p.ID, &p.VideoID, &p.CID, &p.Page); err != nil {
			return nil, fmt.Errorf("storage: 扫描 video_parts 失败: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历 video_parts 失败: %w", err)
	}
	return out, nil
}

// EnqueueJob 向主库 go_jobs 表插入一条 pending 任务（status=pending, attempts=0, unique_key=NULL）。
// 说明：go_jobs 是 Go 自有运维表，须先由 EnsureOperationalTables 创建；表缺失时返回错误。
func (r *CommentDanmakuRepo) EnqueueJob(ctx context.Context, job GoJob) (int64, error) {
	if strings.TrimSpace(job.Queue) == "" || strings.TrimSpace(job.JobType) == "" {
		return 0, errors.New("storage: go_jobs 的 queue 与 job_type 不能为空")
	}
	payload := []byte("{}")
	if job.Payload != nil {
		encoded, err := json.Marshal(job.Payload)
		if err != nil {
			return 0, fmt.Errorf("storage: 编码 go_jobs payload 失败: %w", err)
		}
		payload = encoded
	}
	maxAttempts := job.MaxAttempts
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	now := job.Now
	if now.IsZero() {
		now = time.Now()
	}
	runAt := job.RunAt
	if runAt.IsZero() {
		runAt = now
	}
	ts := FormatJobTime(now)
	res, err := r.db.MainWrite().ExecContext(ctx,
		`INSERT INTO go_jobs
			(queue, job_type, payload, unique_key, status, attempts, max_attempts, run_at, locked_at, last_error, created_at, updated_at)
		 VALUES (?, ?, ?, NULL, 'pending', 0, ?, ?, NULL, NULL, ?, ?)`,
		job.Queue, job.JobType, string(payload), maxAttempts, FormatJobTime(runAt), ts, ts)
	if err != nil {
		return 0, fmt.Errorf("storage: 写入 go_jobs 失败: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("storage: 读取 go_jobs 自增 id 失败: %w", err)
	}
	return id, nil
}
