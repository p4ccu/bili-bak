// Package service 承载业务服务层：评论序列化/楼中楼/表情包解析、磁盘弹幕读取转换与任务入队策略。
// 本文件仅提供评论与弹幕模块（docs/refactor/api/03_comments_danmaku.md）的垂直切片。
package service

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/storage"
)

const (
	// commentRepliesPreviewLimit 是主评论内嵌 replies 预览条数（旧版 limit(5)）。
	commentRepliesPreviewLimit = 5
	// defaultDanmakuColor 是弹幕颜色缺省值（16777215 = #FFFFFF）。
	defaultDanmakuColor = 16777215
)

// CommentDanmakuOptions 是构造评论/弹幕服务的依赖。
type CommentDanmakuOptions struct {
	DB          *storage.DBManager
	DanmakuPath string // DANMAKU_PATH；空则回落 storage/app/public/danmaku
	Logger      *logger.Logger
	Now         func() time.Time
}

// CommentDanmakuService 是评论与弹幕模块的业务服务（无请求级可变状态，可并发复用）。
type CommentDanmakuService struct {
	repo        *storage.CommentDanmakuRepo
	db          *storage.DBManager
	danmakuPath string
	log         *logger.Logger
	now         func() time.Time
	// emotes 是进程级表情解析缓存（带 TTL）：跨请求复用，避免每次评论列表都回查 emotes 表。
	emotes *emoteResolver
}

// NewCommentDanmakuService 构造服务。
func NewCommentDanmakuService(opts CommentDanmakuOptions) *CommentDanmakuService {
	danmakuPath := strings.TrimSpace(opts.DanmakuPath)
	if danmakuPath == "" {
		danmakuPath = filepath.Join("storage", "app", "public", "danmaku")
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	repo := storage.NewCommentDanmakuRepo(opts.DB)
	return &CommentDanmakuService{
		repo:        repo,
		db:          opts.DB,
		danmakuPath: danmakuPath,
		log:         opts.Logger,
		now:         now,
		emotes:      newEmoteResolver(repo),
	}
}

// emoteResolverFor 返回进程级表情解析缓存（服务以字面量构造时的兜底）。
func (s *CommentDanmakuService) emoteResolverFor() *emoteResolver {
	if s.emotes != nil {
		return s.emotes
	}
	return newEmoteResolver(s.repo)
}

// appendLogArgs 返回 base 追加 extra 后的新切片（供日志附加视频身份字段）。
func appendLogArgs(base []any, extra ...any) []any {
	out := make([]any, 0, len(base)+len(extra))
	out = append(out, base...)
	out = append(out, extra...)
	return out
}

// danmakuLogArgs 按弹幕 cid 反查视频身份，返回统一日志字段 video_id / bvid / title。
func (s *CommentDanmakuService) danmakuLogArgs(cid string) []any {
	if s == nil || s.db == nil {
		return nil
	}
	n, err := strconv.ParseInt(strings.TrimSpace(cid), 10, 64)
	if err != nil || n <= 0 {
		return nil
	}
	var (
		videoID int64
		bvid    string
		title   string
	)
	err = s.db.MainRead().QueryRowContext(context.Background(),
		`SELECT v.id, COALESCE(v.bvid, ''), COALESCE(v.title, '')
		 FROM video_parts vp JOIN videos v ON v.id = vp.video_id
		 WHERE vp.cid = ? LIMIT 1`, n).Scan(&videoID, &bvid, &title)
	if err != nil {
		return nil
	}
	return []any{"video_id", videoID, "bvid", bvid, "title", title}
}

func (s *CommentDanmakuService) logError(msg string, args ...any) {
	if s != nil && s.log != nil {
		s.log.Error(msg, args...)
	}
}

func (s *CommentDanmakuService) logWarn(msg string, args ...any) {
	if s != nil && s.log != nil {
		s.log.Warn(msg, args...)
	}
}

// AssetContext 描述把 `/storage/...` 相对路径转浏览器地址所需的请求上下文（对齐 Laravel asset()）：
//   - 子路径部署（BasePath 非空）→ 根相对地址 `{base}/storage/...`（ApplyBasePathMiddleware 设 asset_url）；
//   - 根部署（BasePath 为空）→ 当前请求根 `scheme://host/storage/...`。
type AssetContext struct {
	Root     string // 如 http://localhost
	BasePath string // 如 /mybili
}

// Asset 把 `/storage/` 开头的相对路径转成浏览器地址；其他值（外链、空串、已带 scheme）原样返回。
func (a AssetContext) Asset(p string) string {
	if !strings.HasPrefix(p, "/storage/") {
		return p
	}
	if a.BasePath != "" {
		return a.BasePath + p
	}
	return a.Root + p
}

// CommentUser 是 comment_user 关系的序列化形态（avatar 保持数据库原样，不做 asset() 转换）。
type CommentUser struct {
	Mid       int64           `json:"mid"`
	Uname     string          `json:"uname"`
	Avatar    string          `json:"avatar"`
	UpdatedAt storage.UTCTime `json:"updated_at"`
}

// Comment 是 Comment::toArray() 的 Go 等价形态（基础 17 列 + comment_user）。
type Comment struct {
	ID          int64           `json:"id"`
	VideoID     int64           `json:"video_id"`
	RPID        int64           `json:"rpid"`
	OID         int64           `json:"oid"`
	Mid         int64           `json:"mid"`
	Uname       string          `json:"uname"`
	Avatar      string          `json:"avatar"`
	Content     string          `json:"content"`
	Like        int64           `json:"like"`
	Root        int64           `json:"root"`
	Parent      int64           `json:"parent"`
	Ctime       storage.UTCTime `json:"ctime"`
	CreatedAt   storage.UTCTime `json:"created_at"`
	UpdatedAt   storage.UTCTime `json:"updated_at"`
	Pictures    []any           `json:"pictures"`
	Emotes      any             `json:"emotes"`
	IsTop       bool            `json:"is_top"`
	CommentUser *CommentUser    `json:"comment_user"`
}

// MainComment 是主评论分页项：基础 Comment + replies_count + 最多 5 条 replies 预览。
type MainComment struct {
	Comment
	RepliesCount int64     `json:"replies_count"`
	Replies      []Comment `json:"replies"`
}

// CommentPage 是主评论分页结果（data + total，分页外壳由 HTTP 层组装）。
type CommentPage struct {
	Items []MainComment
	Total int64
}

// ReplyPage 是楼中楼分页结果（data + total）。
type ReplyPage struct {
	Items []Comment
	Total int64
}

// EmotePaths 是 EmoteResolver::toDualPaths() 的双路径结果（均为 /storage 相对路径）。
type EmotePaths struct {
	Webp string
	Raw  string
}

// toEmoteDualPaths 复刻 EmoteResolver::toDualPaths()：
//   - filename 以 .webp 结尾 → webp=/storage/emotes/{base}.webp、raw=/storage/emotes/{filename}（两者相同）；
//   - 其他扩展名（gif/png 等）→ 两者均为原始文件 /storage/emotes/{filename}。
func toEmoteDualPaths(filename string) EmotePaths {
	filename = strings.TrimSpace(filename)
	if filename == "" {
		return EmotePaths{}
	}
	if strings.HasSuffix(filename, ".webp") {
		base := strings.TrimSuffix(filename, ".webp")
		return EmotePaths{
			Webp: "/storage/emotes/" + base + ".webp",
			Raw:  "/storage/emotes/" + filename,
		}
	}
	raw := "/storage/emotes/" + filename
	return EmotePaths{Webp: raw, Raw: raw}
}

// emoteCacheTTL 是进程级表情解析缓存的存活时间（emotes 表约 2.6 万行，常驻内存开销极小）。
const emoteCacheTTL = 5 * time.Minute

// emoteResolver 复刻 EmoteResolver（进程缓存 + 批量预热）：命中缓存与未命中（null）均缓存。
// 缓存带 TTL，跨请求共享（挂在 CommentDanmakuService 上），并发安全。
type emoteResolver struct {
	repo      *storage.CommentDanmakuRepo
	mu        sync.Mutex
	cache     map[string]*EmotePaths
	ttl       time.Duration
	now       func() time.Time
	expiresAt time.Time
}

func newEmoteResolver(repo *storage.CommentDanmakuRepo) *emoteResolver {
	return &emoteResolver{
		repo:  repo,
		cache: make(map[string]*EmotePaths),
		ttl:   emoteCacheTTL,
		now:   time.Now,
	}
}

// resetIfExpiredLocked 在缓存过期时清空（调用方已持有 r.mu）。
func (r *emoteResolver) resetIfExpiredLocked() {
	if r.cache == nil {
		r.cache = make(map[string]*EmotePaths)
	}
	if r.ttl <= 0 {
		r.ttl = emoteCacheTTL
	}
	if r.now == nil {
		r.now = time.Now
	}
	now := r.now()
	if r.expiresAt.IsZero() || !now.Before(r.expiresAt) {
		r.cache = make(map[string]*EmotePaths)
		r.expiresAt = now.Add(r.ttl)
	}
}

// prime 批量预热缺失的 text（先全部置 null，再写入命中行；同 text 多行时后出现覆盖先出现）。
func (r *emoteResolver) prime(ctx context.Context, texts []string) error {
	missing := make([]string, 0, len(texts))
	seen := make(map[string]struct{}, len(texts))

	r.mu.Lock()
	r.resetIfExpiredLocked()
	for _, t := range texts {
		if t == "" {
			continue
		}
		if _, dup := seen[t]; dup {
			continue
		}
		seen[t] = struct{}{}
		if _, ok := r.cache[t]; ok {
			continue
		}
		missing = append(missing, t)
	}
	r.mu.Unlock()

	if len(missing) == 0 {
		return nil
	}
	rows, err := r.repo.ListEmotesByTexts(ctx, missing)
	if err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	// 查询期间缓存可能已过期重置：仅在仍处于同一有效期内写入。
	if r.cache == nil {
		r.cache = make(map[string]*EmotePaths)
	}
	for _, t := range missing {
		if _, exists := r.cache[t]; !exists {
			r.cache[t] = nil
		}
	}
	for _, row := range rows {
		paths := toEmoteDualPaths(row.Filename)
		p := paths
		r.cache[row.Text] = &p
	}
	return nil
}

// expandPrimed 取已预热结果；不可解析（null/未缓存）的 key 跳过。
func (r *emoteResolver) expandPrimed(keys []string) map[string]EmotePaths {
	out := make(map[string]EmotePaths, len(keys))
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, k := range keys {
		if p := r.cache[k]; p != nil {
			out[k] = *p
		}
	}
	return out
}

type emoteFieldKind int

const (
	emoteFieldEmpty emoteFieldKind = iota
	emoteFieldList                 // 新版 key 列表（需查 emotes 表展开）
	emoteFieldMap                  // 旧版完整映射对象（不查表）
)

// emoteField 是 comments.emotes 列解析后的中间形态。
type emoteField struct {
	kind    emoteFieldKind
	keys    []string
	mapping map[string]any
}

// parseEmotesField 解析 comments.emotes 文本（对齐 Comment::formatEmotes 的输入判定）：
//   - null/空/非法 JSON/标量 → 空（输出 []）；
//   - JSON 数组（含 []）→ key 列表；非字符串项跳过；
//   - JSON 对象（含 {}）→ 旧版映射；空对象与空数组等价（输出 []）。
func parseEmotesField(raw sql.NullString) emoteField {
	if !raw.Valid {
		return emoteField{}
	}
	trimmed := strings.TrimSpace(raw.String)
	if trimmed == "" {
		return emoteField{}
	}
	var decoded any
	if err := json.Unmarshal([]byte(trimmed), &decoded); err != nil {
		return emoteField{}
	}
	switch v := decoded.(type) {
	case []any:
		keys := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				keys = append(keys, s)
			}
		}
		if len(keys) == 0 {
			return emoteField{}
		}
		return emoteField{kind: emoteFieldList, keys: keys}
	case map[string]any:
		if len(v) == 0 {
			return emoteField{}
		}
		return emoteField{kind: emoteFieldMap, mapping: v}
	default:
		return emoteField{}
	}
}

// formatDualPathsValue 复刻 Comment::formatDualPaths() 对单个条目的处理：
// map 内所有以 /storage/ 开头的字符串值（webp/raw）转 asset()；字符串条目同理；其他值原样。
func formatDualPathsValue(v any, asset AssetContext) any {
	switch x := v.(type) {
	case string:
		return asset.Asset(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, vv := range x {
			if s, ok := vv.(string); ok {
				out[k] = asset.Asset(s)
				continue
			}
			out[k] = vv
		}
		return out
	default:
		return v
	}
}

// parsePicturesField 复刻 Comment::toArray() 对 pictures 的处理：
// json_decode 结果为 list 时逐项转换 /storage/ 路径；null/非法/非 list → []。
func parsePicturesField(raw sql.NullString, asset AssetContext) []any {
	out := make([]any, 0)
	if !raw.Valid {
		return out
	}
	trimmed := strings.TrimSpace(raw.String)
	if trimmed == "" {
		return out
	}
	var decoded any
	if err := json.Unmarshal([]byte(trimmed), &decoded); err != nil {
		return out
	}
	list, ok := decoded.([]any)
	if !ok {
		return out
	}
	for _, item := range list {
		out = append(out, formatDualPathsValue(item, asset))
	}
	return out
}

// buildEmotesValue 生成 emotes 输出：非空映射 → JSON object；空/全部解析不到 → JSON array `[]`。
func buildEmotesValue(field emoteField, resolver *emoteResolver, asset AssetContext) any {
	switch field.kind {
	case emoteFieldList:
		expanded := resolver.expandPrimed(field.keys)
		if len(expanded) == 0 {
			return []any{}
		}
		out := make(map[string]any, len(expanded))
		for k, p := range expanded {
			out[k] = map[string]any{
				"webp": asset.Asset(p.Webp),
				"raw":  asset.Asset(p.Raw),
			}
		}
		return out
	case emoteFieldMap:
		out := make(map[string]any, len(field.mapping))
		for k, v := range field.mapping {
			out[k] = formatDualPathsValue(v, asset)
		}
		if len(out) == 0 {
			return []any{}
		}
		return out
	default:
		return []any{}
	}
}

// serializeComment 把数据库行转换为 Comment::toArray() 等价输出：
//   - uname/avatar 行内为空时用 comment_user 回填（非空值不覆盖）；
//   - 顶层 avatar / pictures / emotes 内 /storage/ 路径转 asset()；comment_user.avatar 保持原样；
//   - is_top 输出 bool；ctime/created_at/updated_at 输出 UTC ISO（...Z）。
func (s *CommentDanmakuService) serializeComment(
	row storage.CommentRow,
	field emoteField,
	users map[int64]storage.CommentUserRow,
	resolver *emoteResolver,
	asset AssetContext,
) Comment {
	var cu *CommentUser
	userRow, hasUser := users[row.Mid]
	if hasUser {
		cu = &CommentUser{
			Mid:       userRow.Mid,
			Uname:     userRow.Uname,
			Avatar:    userRow.Avatar,
			UpdatedAt: storage.UTCTime{FlexTime: userRow.UpdatedAt},
		}
	}
	uname, avatar := row.Uname, row.Avatar
	if uname == "" || avatar == "" {
		if hasUser {
			if uname == "" {
				uname = userRow.Uname
			}
			if avatar == "" {
				avatar = userRow.Avatar
			}
		}
	}
	return Comment{
		ID:          row.ID,
		VideoID:     row.VideoID,
		RPID:        row.RPID,
		OID:         row.OID,
		Mid:         row.Mid,
		Uname:       uname,
		Avatar:      asset.Asset(avatar),
		Content:     row.Content,
		Like:        row.Like,
		Root:        row.Root,
		Parent:      row.Parent,
		Ctime:       storage.UTCTime{FlexTime: row.Ctime},
		CreatedAt:   storage.UTCTime{FlexTime: row.CreatedAt},
		UpdatedAt:   storage.UTCTime{FlexTime: row.UpdatedAt},
		Pictures:    parsePicturesField(row.Pictures, asset),
		Emotes:      buildEmotesValue(field, resolver, asset),
		IsTop:       row.IsTop != 0,
		CommentUser: cu,
	}
}

// ListVideoComments 返回某视频主评论分页（含 replies_count 与最多 5 条 replies 预览）。
// 所有评论三表查询经 CommentReadDB 路由（拆分激活 → comments.sqlite）。
func (s *CommentDanmakuService) ListVideoComments(
	ctx context.Context,
	videoIDParam string,
	page, perPage int,
	asset AssetContext,
) (CommentPage, error) {
	pageResult := CommentPage{Items: make([]MainComment, 0), Total: 0}
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 1
	}

	total, err := s.repo.CountMainComments(ctx, videoIDParam)
	if err != nil {
		return CommentPage{}, err
	}
	pageResult.Total = total

	rootRows, err := s.repo.ListMainComments(ctx, videoIDParam, perPage, (page-1)*perPage)
	if err != nil {
		return CommentPage{}, err
	}
	if len(rootRows) == 0 {
		return pageResult, nil
	}

	rpids := make([]int64, 0, len(rootRows))
	for _, row := range rootRows {
		rpids = append(rpids, row.RPID)
	}
	counts, err := s.repo.ReplyCountsByRoot(ctx, rpids)
	if err != nil {
		return CommentPage{}, err
	}
	repliesByRoot, err := s.repo.TopRepliesByRoots(ctx, rpids, commentRepliesPreviewLimit)
	if err != nil {
		return CommentPage{}, err
	}

	rootFields := make([]emoteField, len(rootRows))
	replyFields := make(map[int64][]emoteField, len(rootRows))
	mids := make([]int64, 0, len(rootRows)*2)
	emoteKeys := make([]string, 0)

	for i, row := range rootRows {
		mids = append(mids, row.Mid)
		field := parseEmotesField(row.Emotes)
		rootFields[i] = field
		if field.kind == emoteFieldList {
			emoteKeys = append(emoteKeys, field.keys...)
		}
		replyRows := repliesByRoot[row.RPID]
		fields := make([]emoteField, 0, len(replyRows))
		for _, reply := range replyRows {
			mids = append(mids, reply.Mid)
			rf := parseEmotesField(reply.Emotes)
			fields = append(fields, rf)
			if rf.kind == emoteFieldList {
				emoteKeys = append(emoteKeys, rf.keys...)
			}
		}
		replyFields[row.RPID] = fields
	}

	users, err := s.repo.ListCommentUsers(ctx, mids)
	if err != nil {
		return CommentPage{}, err
	}
	resolver := s.emoteResolverFor()
	if len(emoteKeys) > 0 {
		if err := resolver.prime(ctx, emoteKeys); err != nil {
			return CommentPage{}, err
		}
	}

	for i, row := range rootRows {
		replyRows := repliesByRoot[row.RPID]
		fields := replyFields[row.RPID]
		replies := make([]Comment, 0, len(replyRows))
		for j, reply := range replyRows {
			replies = append(replies, s.serializeComment(reply, fields[j], users, resolver, asset))
		}
		pageResult.Items = append(pageResult.Items, MainComment{
			Comment:      s.serializeComment(row, rootFields[i], users, resolver, asset),
			RepliesCount: counts[row.RPID],
			Replies:      replies,
		})
	}
	return pageResult, nil
}

// ListCommentReplies 返回某主评论 rpid 的楼中楼分页（仅 like DESC，无 video_id/root=0 条件）。
// 分页项为基础 Comment（含 comment_user，不含 replies_count / replies）。
func (s *CommentDanmakuService) ListCommentReplies(
	ctx context.Context,
	rootIDParam string,
	page, perPage int,
	asset AssetContext,
) (ReplyPage, error) {
	result := ReplyPage{Items: make([]Comment, 0), Total: 0}
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 1
	}

	total, err := s.repo.CountRepliesByRoot(ctx, rootIDParam)
	if err != nil {
		return ReplyPage{}, err
	}
	result.Total = total

	rows, err := s.repo.ListRepliesByRootPage(ctx, rootIDParam, perPage, (page-1)*perPage)
	if err != nil {
		return ReplyPage{}, err
	}
	if len(rows) == 0 {
		return result, nil
	}

	fields := make([]emoteField, len(rows))
	mids := make([]int64, 0, len(rows))
	emoteKeys := make([]string, 0)
	for i, row := range rows {
		mids = append(mids, row.Mid)
		field := parseEmotesField(row.Emotes)
		fields[i] = field
		if field.kind == emoteFieldList {
			emoteKeys = append(emoteKeys, field.keys...)
		}
	}

	users, err := s.repo.ListCommentUsers(ctx, mids)
	if err != nil {
		return ReplyPage{}, err
	}
	resolver := s.emoteResolverFor()
	if len(emoteKeys) > 0 {
		if err := resolver.prime(ctx, emoteKeys); err != nil {
			return ReplyPage{}, err
		}
	}
	for i, row := range rows {
		result.Items = append(result.Items, s.serializeComment(row, fields[i], users, resolver, asset))
	}
	return result, nil
}

// ConvertedDanmaku 是 /api/danmaku 输出的 6 键播放器弹幕格式（对齐 DanmakuConverterService::convertSingle）。
type ConvertedDanmaku struct {
	Text   string   `json:"text"`
	Time   float64  `json:"time"`
	Mode   int      `json:"mode"`
	Color  string   `json:"color"`
	Border bool     `json:"border"`
	Style  struct{} `json:"style"` // 恒为 JSON 对象 {}（不是 [] 或 null）
}

// danmakuItem 是归一化后的弹幕条目（固定 5 键语义：id/progress/mode/color/content）。
type danmakuItem struct {
	idKey    string
	progress int64
	mode     int64
	color    int64
	content  string
}

// phpString 近似 PHP 字符串转换（用于去重键拼接与高级弹幕文本提取）。
func phpString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "1"
		}
		return ""
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case json.Number:
		return x.String()
	default:
		return fmt.Sprint(x)
	}
}

// toInt64Or 把任意 JSON 值转 int64，缺失/null/无法解析时返回 def（复刻 PHP `?? default` + 数值强转）。
func toInt64Or(v any, def int64) int64 {
	switch x := v.(type) {
	case nil:
		return def
	case int:
		return int64(x)
	case int64:
		return x
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return def
		}
		return int64(x)
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n
		}
		if f, err := x.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return int64(f)
		}
		return def
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return def
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return int64(f)
		}
		return def
	case bool:
		if x {
			return 1
		}
		return 0
	default:
		return def
	}
}

// normalizeDanmakuItem 把原始条目归一化为固定 5 键形态并计算去重键：
//   - 有 id（非 ""/null 且 isset）→ `i:{id}`；
//   - 否则 → `s:{md5(content|progress|mode)}`（raw 值缺失按空串，对齐 PHP 空值合并语义）。
func normalizeDanmakuItem(raw map[string]any) danmakuItem {
	it := danmakuItem{
		progress: toInt64Or(raw["progress"], 0),
		mode:     toInt64Or(raw["mode"], 1),
		color:    toInt64Or(raw["color"], defaultDanmakuColor),
		content:  phpString(raw["content"]),
	}
	if id, ok := raw["id"]; ok && id != nil {
		if s, isStr := id.(string); !isStr || s != "" {
			it.idKey = "i:" + phpString(id)
		}
	}
	if it.idKey == "" {
		fingerprint := it.content + "|" + phpRawFieldString(raw, "progress") + "|" + phpRawFieldString(raw, "mode")
		sum := md5.Sum([]byte(fingerprint))
		it.idKey = "s:" + hex.EncodeToString(sum[:])
	}
	return it
}

func phpRawFieldString(raw map[string]any, key string) string {
	v, ok := raw[key]
	if !ok || v == nil {
		return ""
	}
	return phpString(v)
}

// MergeDanmakuItems 复刻 DanmakuFileStore::merged()：文件条目在前、danmaku 遗留行在后，
// 按去重键去重（后出现覆盖值、保留首次出现位置）。
func MergeDanmakuItems(fileItems []any, legacy []storage.LegacyDanmakuRow) []danmakuItem {
	order := make([]string, 0, len(fileItems)+len(legacy))
	byKey := make(map[string]danmakuItem, len(fileItems)+len(legacy))
	put := func(it danmakuItem) {
		if _, exists := byKey[it.idKey]; !exists {
			order = append(order, it.idKey)
		}
		byKey[it.idKey] = it
	}
	for _, raw := range fileItems {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		put(normalizeDanmakuItem(m))
	}
	for _, row := range legacy {
		m := map[string]any{
			"id":       row.ID,
			"progress": row.Progress,
			"mode":     row.Mode,
			"content":  row.Content,
		}
		if row.Color.Valid {
			m["color"] = row.Color.Int64
		}
		put(normalizeDanmakuItem(m))
	}
	out := make([]danmakuItem, 0, len(order))
	for _, key := range order {
		out = append(out, byKey[key])
	}
	return out
}

// downgradeAdvancedDanmaku 复刻 DanmakuConverterService::downgradeAdvancedDanmaku：
// content 为 JSON 数组且存在索引 4（或对象含键 "4"）时取其文本，否则原样返回。
func downgradeAdvancedDanmaku(content string) string {
	trimmed := strings.TrimSpace(content)
	if !strings.HasPrefix(trimmed, "[") && !strings.HasPrefix(trimmed, "{") {
		return content
	}
	var decoded any
	if err := json.Unmarshal([]byte(trimmed), &decoded); err != nil {
		return content
	}
	switch d := decoded.(type) {
	case []any:
		if len(d) > 4 {
			return phpString(d[4])
		}
	case map[string]any:
		if v, ok := d["4"]; ok {
			return phpString(v)
		}
	}
	return content
}

// ConvertDanmaku 把合并后的条目转成 6 键播放器格式。
func ConvertDanmaku(items []danmakuItem) []ConvertedDanmaku {
	out := make([]ConvertedDanmaku, 0, len(items))
	for _, it := range items {
		mode := 0
		switch it.mode {
		case 5:
			mode = 1 // 顶部
		case 4:
			mode = 2 // 底部
		}
		out = append(out, ConvertedDanmaku{
			Text:   downgradeAdvancedDanmaku(it.content),
			Time:   float64(it.progress) / 1000, // 毫秒 → 秒，保留 3 位小数
			Mode:   mode,
			Color:  fmt.Sprintf("#%06X", it.color),
			Border: false,
		})
	}
	return out
}

// DanmakuETag 复刻 DanmakuService::danmakuEtag：
// md5("{cid}|{danmaku_files.count}|{danmaku_files.updated_at.timestamp}|{legacyCount}")。
func DanmakuETag(cid string, meta storage.DanmakuFileMeta, legacyCount int64) string {
	var count, ts int64
	if meta.Exists {
		count = meta.Count
		if meta.UpdatedAt.Valid {
			ts = meta.UpdatedAt.Time.Unix()
		}
	}
	sum := md5.Sum([]byte(fmt.Sprintf("%s|%d|%d|%d", cid, count, ts, legacyCount)))
	return hex.EncodeToString(sum[:])
}

// GetConvertedDanmaku 读取某 cid 的转换后弹幕与 ETag（不带引号的 32 位 md5）。
// 读取路径：danmaku_files 元数据 + danmaku 遗留计数（仅参与 ETag）→
// 文件优先（{DANMAKU_PATH}/{cid}.json.gz，gzip 或明文 JSON）与 danmaku 遗留行合并去重。
func (s *CommentDanmakuService) GetConvertedDanmaku(ctx context.Context, cid string) ([]ConvertedDanmaku, string, error) {
	meta, err := s.repo.GetDanmakuFileMeta(ctx, cid)
	if err != nil {
		return nil, "", err
	}
	legacyCount, err := s.repo.CountLegacyDanmaku(ctx, cid)
	if err != nil {
		return nil, "", err
	}
	etag := DanmakuETag(cid, meta, legacyCount)

	fileItems := s.readDanmakuFile(cid)
	legacyRows, err := s.repo.ListLegacyDanmaku(ctx, cid)
	if err != nil {
		return nil, "", err
	}
	merged := MergeDanmakuItems(fileItems, legacyRows)
	data := ConvertDanmaku(merged)
	if data == nil {
		data = make([]ConvertedDanmaku, 0)
	}
	return data, etag, nil
}

// isSafeDanmakuCID 拒绝可能造成目录穿越的 cid（仅允许单级安全文件名；数字 cid 不受影响）。
func isSafeDanmakuCID(cid string) bool {
	if cid == "" || cid == "." || cid == ".." {
		return false
	}
	return !strings.ContainsAny(cid, "/\\\x00")
}

// parseDanmakuJSON 解析弹幕文件 JSON：顶层为数组（或对象时取其值，复刻 PHP array_values），
// 其余（标量/非法 JSON/尾随多余内容）视为损坏返回 false。
func parseDanmakuJSON(data []byte) ([]any, bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return nil, false
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil, false
	}
	items := make([]any, 0)
	switch delim {
	case '[':
		for dec.More() {
			var v any
			if err := dec.Decode(&v); err != nil {
				return nil, false
			}
			items = append(items, v)
		}
	case '{':
		for dec.More() {
			if _, err := dec.Token(); err != nil { // key
				return nil, false
			}
			var v any
			if err := dec.Decode(&v); err != nil {
				return nil, false
			}
			items = append(items, v)
		}
	default:
		return nil, false
	}
	if _, err := dec.Token(); err != nil { // 闭合分隔符
		return nil, false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, false // 尾随多余内容
	}
	return items, true
}

// readDanmakuFile 读取 {danmakuPath}/{cid}.json.gz（文件优先）：
//   - 文件缺失/读取失败/解压失败/内容损坏 → 记日志并返回 nil（最终可能仅剩 legacy 行或空数组）；
//   - 首字节 0x1f 0x8b 按 gzip 解压，否则按明文 JSON 兼容；
//   - 不读取 danmaku_files.path（始终由 DANMAKU_PATH + cid 推导）。
func (s *CommentDanmakuService) readDanmakuFile(cid string) []any {
	logAttrs := s.danmakuLogArgs(cid)
	if !isSafeDanmakuCID(cid) {
		s.logWarn("[弹幕存储] 忽略非法 cid 文件路径", appendLogArgs(logAttrs, "cid", cid)...)
		return nil
	}
	path := filepath.Join(s.danmakuPath, cid+".json.gz")
	raw, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			s.logError("[弹幕存储] 弹幕文件读取失败", appendLogArgs(logAttrs, "cid", cid, "path", path, "error", err)...)
		}
		return nil
	}
	payload := raw
	if len(raw) >= 2 && raw[0] == 0x1f && raw[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			s.logError("[弹幕存储] 弹幕文件解压失败", appendLogArgs(logAttrs, "cid", cid, "path", path, "error", err)...)
			return nil
		}
		unzipped, readErr := io.ReadAll(zr)
		closeErr := zr.Close()
		if readErr != nil || closeErr != nil {
			s.logError("[弹幕存储] 弹幕文件解压失败", appendLogArgs(logAttrs, "cid", cid, "path", path)...)
			return nil
		}
		payload = unzipped
	}
	items, ok := parseDanmakuJSON(payload)
	if !ok {
		s.logError("[弹幕存储] 弹幕文件内容损坏", appendLogArgs(logAttrs, "cid", cid, "path", path)...)
		return nil
	}
	return items
}

// downloadDanmakuPayload 是 go_jobs 中 download_danmaku 任务的 payload（规则 04 §1.4）。
type downloadDanmakuPayload struct {
	VideoPartID  int64 `json:"video_part_id"`
	DelaySeconds int64 `json:"delay_seconds,omitempty"`
}

// downloadCommentsPayload 是 go_jobs 中 download_comments 任务的 payload（规则 04 §1.4）。
// limit 始终输出（null 表示由 DownloadCommentsAction 自适应）。
type downloadCommentsPayload struct {
	VideoID   int64  `json:"video_id"`
	Limit     *int64 `json:"limit"`
	Sleep     int    `json:"sleep"`
	QueueName string `json:"queue_name"`
}

// pullVideoInfoPayload 是 go_jobs 中 pull_video_info 任务的 payload（规则 04 §1.4）。
type pullVideoInfoPayload struct {
	BVID string `json:"bvid"`
}

func (s *CommentDanmakuService) enqueueJob(ctx context.Context, job storage.GoJob, now time.Time) error {
	job.Now = now
	if job.RunAt.IsZero() {
		job.RunAt = now
	}
	_, err := s.repo.EnqueueJob(ctx, job)
	return err
}

// QueueDanmakuUpdate 处理 POST /api/videos/{id}/update-danmaku：
// 视频存在则对每个分 P 投递 download_danmaku（fast 队列、无延迟、tries=3）。
// 返回 false 表示视频不存在/已软删除；err 非 nil 表示查询或投递异常。
func (s *CommentDanmakuService) QueueDanmakuUpdate(ctx context.Context, videoIDParam string) (bool, error) {
	video, err := s.repo.FindVideo(ctx, videoIDParam)
	if err != nil {
		return false, err
	}
	if video == nil {
		return false, nil
	}
	parts, err := s.repo.ListVideoParts(ctx, video.ID, false)
	if err != nil {
		return true, err
	}
	now := s.now()
	for _, part := range parts {
		job := storage.GoJob{
			Queue:       "fast",
			JobType:     "download_danmaku",
			Payload:     downloadDanmakuPayload{VideoPartID: part.ID},
			MaxAttempts: 3,
		}
		if err := s.enqueueJob(ctx, job, now); err != nil {
			return true, err
		}
	}
	return true, nil
}

// QueueCommentsUpdate 处理 POST /api/videos/{id}/update-comments：
// 视频存在则投递 download_comments（fast 队列、limit=null 自适应、sleep=3、tries=3）。
// 红线：本操作不更新 videos.comments_updated_at。
func (s *CommentDanmakuService) QueueCommentsUpdate(ctx context.Context, videoIDParam string) (bool, error) {
	video, err := s.repo.FindVideo(ctx, videoIDParam)
	if err != nil {
		return false, err
	}
	if video == nil {
		return false, nil
	}
	job := storage.GoJob{
		Queue:   "fast",
		JobType: "download_comments",
		Payload: downloadCommentsPayload{
			VideoID:   video.ID,
			Limit:     nil,
			Sleep:     3,
			QueueName: "fast",
		},
		MaxAttempts: 3,
	}
	if err := s.enqueueJob(ctx, job, s.now()); err != nil {
		return true, err
	}
	return true, nil
}

// QueueVideoStatsUpdate 处理 POST /api/videos/{id}/update-stats：
// 视频存在则投递 PullVideoInfoJob 等价任务 pull_video_info（fast 队列、tries=3）。
func (s *CommentDanmakuService) QueueVideoStatsUpdate(ctx context.Context, videoIDParam string) (bool, error) {
	video, err := s.repo.FindVideo(ctx, videoIDParam)
	if err != nil {
		return false, err
	}
	if video == nil {
		return false, nil
	}
	job := storage.GoJob{
		Queue:       "fast",
		JobType:     "pull_video_info",
		Payload:     pullVideoInfoPayload{BVID: video.BVID},
		MaxAttempts: 3,
	}
	if err := s.enqueueJob(ctx, job, s.now()); err != nil {
		return true, err
	}
	return true, nil
}

// RefreshOutcome 是 POST /api/videos/{id}/danmaku/refresh 的业务分支结果。
type RefreshOutcome int

const (
	// RefreshVideoNotFound 视频不存在/已软删除（HTTP 404）。
	RefreshVideoNotFound RefreshOutcome = iota
	// RefreshAudioUnsupported 音频稿件 type=12（HTTP 200 code=1）。
	RefreshAudioUnsupported
	// RefreshNoParts 视频无任何分 P（HTTP 200 code=1）。
	RefreshNoParts
	// RefreshQueued 已按分 P 入队（HTTP 200 code=0，parts_queued=N）。
	RefreshQueued
)

// QueueDanmakuRefresh 处理 POST /api/videos/{id}/danmaku/refresh：
// 视频存在且非音频时，按 page 升序对每个分 P 投递 download_danmaku（slow 队列，
// 第 index 个 part（从 0 起）延迟 index 分钟，tries=3）。
func (s *CommentDanmakuService) QueueDanmakuRefresh(ctx context.Context, idParam string) (RefreshOutcome, int, error) {
	video, err := s.repo.FindVideo(ctx, idParam)
	if err != nil {
		return 0, 0, err
	}
	if video == nil {
		return RefreshVideoNotFound, 0, nil
	}
	if video.Type == 12 {
		return RefreshAudioUnsupported, 0, nil
	}
	parts, err := s.repo.ListVideoParts(ctx, video.ID, true)
	if err != nil {
		return 0, 0, err
	}
	if len(parts) == 0 {
		return RefreshNoParts, 0, nil
	}
	now := s.now()
	for index, part := range parts {
		delaySeconds := int64(index) * 60
		job := storage.GoJob{
			Queue:       "slow",
			JobType:     "download_danmaku",
			Payload:     downloadDanmakuPayload{VideoPartID: part.ID, DelaySeconds: delaySeconds},
			MaxAttempts: 3,
			RunAt:       now.Add(time.Duration(index) * time.Minute),
		}
		if err := s.enqueueJob(ctx, job, now); err != nil {
			return 0, 0, err
		}
	}
	return RefreshQueued, len(parts), nil
}
