// Package service 实现视频与媒体模块的业务编排（wire DTO 组装、路径派生、删除清理语义）。
package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/p4ccu/bili-bak/internal/config"
	"github.com/p4ccu/bili-bak/internal/media"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// ErrVideoNotFound 表示视频不存在或已软删除。
var ErrVideoNotFound = errors.New("service: video not found")

// VideoServiceDeps 是 VideoService 的构造依赖。
type VideoServiceDeps struct {
	DB                *storage.DBManager
	Repo              *storage.VideoRepo // 可选；为空时按 DB 构造
	StoragePublicPath string
	DanmakuPath       string // 为空时回落 {StoragePublicPath}/danmaku
	BasePath          string // SsoUrl::base() 等价前缀（根部署为空串）
	ReadOnly          bool   // BILIBILI_SETTING_READ_ONLY
	Logger            *slog.Logger
	Now               func() time.Time
	// ProgressCache 启用进度页快照预计算（生产路由开启；单测默认关闭以保持实时语义）。
	ProgressCache           bool
	ProgressRefreshInterval time.Duration
	Context                 context.Context // 进程生命周期上下文（用于后台刷新）
}

// VideoService 提供视频与媒体模块的查询/删除能力。
type VideoService struct {
	repo        *storage.VideoRepo
	storageRoot string
	danmakuPath string
	basePath    string
	readOnly    bool
	logger      *slog.Logger
	now         func() time.Time

	progressCacheEnabled    bool
	progressRefreshInterval time.Duration
	progressLifecycleCtx    context.Context
	progressMu              sync.RWMutex
	progressSnapshot        *progressSnapshot
	progressExpiresAt       time.Time
	progressRefreshMu       sync.Mutex
	progressRefreshing      atomic.Bool
}

// NewVideoService 构造视频服务；storageRoot/danmakuPath 规范化为绝对路径。
func NewVideoService(deps VideoServiceDeps) *VideoService {
	root := strings.TrimSpace(deps.StoragePublicPath)
	if root == "" {
		root = filepath.Join("storage", "app", "public")
	}
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	root = filepath.Clean(root)

	danmaku := strings.TrimSpace(deps.DanmakuPath)
	if danmaku == "" {
		danmaku = filepath.Join(root, "danmaku")
	}
	if abs, err := filepath.Abs(danmaku); err == nil {
		danmaku = abs
	}
	danmaku = filepath.Clean(danmaku)

	repo := deps.Repo
	if repo == nil && deps.DB != nil {
		repo = storage.NewVideoRepo(deps.DB)
	}
	now := deps.Now
	if now == nil {
		now = time.Now
	}
	svc := &VideoService{
		repo:        repo,
		storageRoot: root,
		danmakuPath: danmaku,
		basePath:    config.NormalizeBasePath(deps.BasePath),
		readOnly:    deps.ReadOnly,
		logger:      deps.Logger,
		now:         now,
	}
	if deps.ProgressCache && repo != nil {
		svc.progressCacheEnabled = true
		svc.progressRefreshInterval = deps.ProgressRefreshInterval
		if svc.progressRefreshInterval <= 0 {
			// 进度页快照每次重建需全量扫 videos（2.5 万行 + 排序 + danmaku 聚合），
			// 60s 刷新一次既保证进度可视性，又减少长读快照对 WAL checkpoint 的阻断。
			svc.progressRefreshInterval = 60 * time.Second
		}
		svc.progressLifecycleCtx = deps.Context
		warmCtx := deps.Context
		if warmCtx == nil {
			warmCtx = context.Background()
		}
		if err := svc.WarmProgressCache(warmCtx); err != nil && svc.logger != nil {
			svc.logger.Warn("预热进度页快照失败", "error", err)
		}
		if deps.Context != nil {
			go svc.progressCacheLoop(deps.Context)
		}
	}
	return svc
}

// ReadOnly 返回只读开关（BILIBILI_SETTING_READ_ONLY）。
func (s *VideoService) ReadOnly() bool { return s.readOnly }

// PhpUnixTime 复刻 PHP `strtotime()` 输出：有效时间 → Unix 秒；空 → null；脏数据 → false。
type PhpUnixTime struct {
	State uint8 // 0 null, 1 number, 2 false
	Value int64
}

// MarshalJSON 实现 json.Marshaler。
func (t PhpUnixTime) MarshalJSON() ([]byte, error) {
	switch t.State {
	case 1:
		return []byte(strconv.FormatInt(t.Value, 10)), nil
	case 2:
		return []byte("false"), nil
	default:
		return []byte("null"), nil
	}
}

func phpStrToTime(rt storage.RawTime) PhpUnixTime {
	if rt.Null {
		return PhpUnixTime{}
	}
	s := strings.TrimSpace(rt.Raw)
	if s == "" || s == "0" {
		return PhpUnixTime{}
	}
	if isDigitsOnly(s) || (strings.HasPrefix(s, "-") && isDigitsOnly(s[1:])) {
		return PhpUnixTime{State: 2}
	}
	ft, err := storage.ParseFlexTime(s)
	if err != nil || !ft.Valid {
		return PhpUnixTime{State: 2}
	}
	return PhpUnixTime{State: 1, Value: ft.Time.Unix()}
}

func isDigitsOnly(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// parseRawTime 将 RawTime 转为 FlexTime（空/不可解析返回 ok=false）。
func parseRawTime(rt storage.RawTime) (storage.FlexTime, bool) {
	if rt.Null {
		return storage.FlexTime{}, false
	}
	s := strings.TrimSpace(rt.Raw)
	if s == "" {
		return storage.FlexTime{}, false
	}
	ft, err := storage.ParseFlexTime(s)
	if err != nil || !ft.Valid {
		return storage.FlexTime{}, false
	}
	return ft, true
}

func toUTCTime(rt storage.RawTime) storage.UTCTime {
	if ft, ok := parseRawTime(rt); ok {
		return storage.UTCTime{FlexTime: ft}
	}
	return storage.UTCTime{}
}

func toLocalMinuteTime(rt storage.RawTime) storage.LocalMinuteTime {
	if ft, ok := parseRawTime(rt); ok {
		return storage.LocalMinuteTime{FlexTime: ft}
	}
	return storage.LocalMinuteTime{}
}

// toUnixSeconds 复刻 timestamp cast：数字直接为 Unix 秒，日期字符串按应用时区转 Unix 秒。
func toUnixSeconds(rt storage.RawTime) storage.UnixTime {
	if rt.Null {
		return storage.UnixTime{}
	}
	s := strings.TrimSpace(rt.Raw)
	if s == "" {
		return storage.UnixTime{}
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return storage.UnixTime{FlexTime: storage.FlexTime{Time: time.Unix(n, 0), Valid: true}}
	}
	if ft, err := storage.ParseFlexTime(s); err == nil && ft.Valid {
		return storage.UnixTime{FlexTime: ft}
	}
	return storage.UnixTime{}
}

// normalizeTagsJSON 保留 tags 列原始 JSON（无效/空 → null 或 []）。
func normalizeTagsJSON(rt storage.RawTime, forEndpoint bool) json.RawMessage {
	fallback := json.RawMessage("null")
	if forEndpoint {
		fallback = json.RawMessage("[]")
	}
	if rt.Null {
		return fallback
	}
	raw := strings.TrimSpace(rt.Raw)
	if raw == "" || raw == "null" || !json.Valid([]byte(raw)) {
		return fallback
	}
	return json.RawMessage(append([]byte(nil), raw...))
}

func (s *VideoService) storageURL(rel string) string {
	return buildStorageURL(s.basePath, rel)
}

// resolveStoragePath 将相对 storage/app/public 的路径解析为安全绝对路径（拒绝穿越）。
func (s *VideoService) resolveStoragePath(rel string) (string, bool) {
	rel = strings.TrimSpace(rel)
	if rel == "" || strings.ContainsRune(rel, 0) {
		return "", false
	}
	rel = strings.TrimLeft(rel, "/")
	cleaned := path.Clean(rel)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", false
	}
	full := filepath.Join(s.storageRoot, filepath.FromSlash(cleaned))
	relToRoot, err := filepath.Rel(s.storageRoot, full)
	if err != nil || relToRoot == ".." || strings.HasPrefix(relToRoot, ".."+string(filepath.Separator)) {
		return "", false
	}
	return full, true
}

func (s *VideoService) storageFileExists(rel string) bool {
	full, ok := s.resolveStoragePath(rel)
	if !ok {
		return false
	}
	info, err := os.Stat(full)
	return err == nil && !info.IsDir()
}

func (s *VideoService) removeStorageFile(rel string, logAttrs ...any) {
	full, ok := s.resolveStoragePath(rel)
	if !ok {
		return
	}
	if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
		if s.logger != nil {
			s.logger.Warn("删除存储文件失败", appendLogArgs(logAttrs, "path", full, "error", err)...)
		}
	}
}

func (s *VideoService) deleteDanmakuFile(cid int64, logAttrs ...any) {
	if s.danmakuPath == "" {
		return
	}
	full := filepath.Join(s.danmakuPath, fmt.Sprintf("%d.json.gz", cid))
	if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
		if s.logger != nil {
			s.logger.Warn("删除弹幕文件失败", appendLogArgs(logAttrs, "cid", cid, "path", full, "error", err)...)
		}
	}
}

// coverPivotWithTimestamps 是 Video/FavoriteList/Subscription 封面 pivot（coverables 带时间戳）。
type coverPivotWithTimestamps struct {
	CoverableType string          `json:"coverable_type"`
	CoverableID   int64           `json:"coverable_id"`
	CoverID       int64           `json:"cover_id"`
	CreatedAt     storage.UTCTime `json:"created_at"`
	UpdatedAt     storage.UTCTime `json:"updated_at"`
}

// coverPivotNoTimestamps 是 Upper 封面 pivot（无 withTimestamps，仅三键）。
type coverPivotNoTimestamps struct {
	CoverableType string `json:"coverable_type"`
	CoverableID   int64  `json:"coverable_id"`
	CoverID       int64  `json:"cover_id"`
}

// CoverJSON 是 cover_info / cover_image[] 元素。
type CoverJSON struct {
	ID        int64           `json:"id"`
	Type      string          `json:"type"`
	URL       string          `json:"url"`
	Filename  string          `json:"filename"`
	Path      string          `json:"path"`
	MimeType  string          `json:"mime_type"`
	Size      int64           `json:"size"`
	Width     int64           `json:"width"`
	Height    int64           `json:"height"`
	CreatedAt storage.UTCTime `json:"created_at"`
	ImageURL  *string         `json:"image_url"`
	Pivot     any             `json:"pivot"`
}

// VideoJSON 是 GET /api/videos 列表项与详情主体的公共字段。
type VideoJSON struct {
	ID                 int64           `json:"id"`
	Link               string          `json:"link"`
	Title              string          `json:"title"`
	Intro              string          `json:"intro"`
	Cover              string          `json:"cover"`
	Bvid               string          `json:"bvid"`
	Pubtime            PhpUnixTime     `json:"pubtime"`
	Attr               int64           `json:"attr"`
	Invalid            int64           `json:"invalid"`
	Frozen             int64           `json:"frozen"`
	CacheImage         string          `json:"cache_image"`
	Page               int64           `json:"page"`
	FavTime            PhpUnixTime     `json:"fav_time"`
	CreatedAt          storage.UTCTime `json:"created_at"`
	UpdatedAt          storage.UTCTime `json:"updated_at"`
	VideoDownloadedAt  storage.RawTime `json:"video_downloaded_at"`
	VideoDownloadedNum int64           `json:"video_downloaded_num"`
	Duration           int64           `json:"duration"`
	UpperID            *int64          `json:"upper_id"`
	DeletedAt          storage.UTCTime `json:"deleted_at"`
	Type               int64           `json:"type"`
	AudioDownloadedNum int64           `json:"audio_downloaded_num"`
	CommentsUpdatedAt  storage.RawTime `json:"comments_updated_at"`
	Tags               json.RawMessage `json:"tags"`
	View               int64           `json:"view"`
	CoverInfo          *CoverJSON      `json:"cover_info"`
	CoverImage         []CoverJSON     `json:"cover_image"`
}

// VideoPartItemJSON 是详情接口手工映射的普通视频 video_parts[] 元素。
type VideoPartItemJSON struct {
	ID         int64   `json:"id"`
	Part       int64   `json:"part"`
	URL        *string `json:"url"`
	MobileURL  *string `json:"mobile_url"`
	Title      string  `json:"title"`
	Downloaded bool    `json:"downloaded"`
}

// AudioVideoPartItemJSON 是音频稿件的 video_parts[] 元素（无 mobile_url 键）。
type AudioVideoPartItemJSON struct {
	ID         int64   `json:"id"`
	Part       int64   `json:"part"`
	URL        *string `json:"url"`
	Title      string  `json:"title"`
	Downloaded bool    `json:"downloaded"`
}

// VideoPartJSON 是详情接口 parts[] 元素（Eloquent VideoPart 完整对象）。
type VideoPartJSON struct {
	ID                  int64           `json:"id"`
	VideoID             int64           `json:"video_id"`
	Cid                 int64           `json:"cid"`
	Page                int64           `json:"page"`
	From                string          `json:"from"`
	Part                string          `json:"part"`
	Duration            int64           `json:"duration"`
	Vid                 string          `json:"vid"`
	Weblink             string          `json:"weblink"`
	Width               int64           `json:"width"`
	Height              int64           `json:"height"`
	Rotate              int64           `json:"rotate"`
	FirstFrame          string          `json:"first_frame"`
	CreatedAt           storage.UTCTime `json:"created_at"`
	UpdatedAt           storage.UTCTime `json:"updated_at"`
	DanmakuDownloadedAt storage.RawTime `json:"danmaku_downloaded_at"`
	VideoDownloadPath   *string         `json:"video_download_path"`
	VideoDownloadedAt   storage.RawTime `json:"video_downloaded_at"`
	MobileDownloadPath  *string         `json:"mobile_download_path"`
	VideoDownloadURL    *string         `json:"video_download_url"`
	MobileURL           *string         `json:"mobile_url"`
}

// FavoriteVideoPivotJSON 是 favorite_list_videos pivot（两列，无时间戳）。
type FavoriteVideoPivotJSON struct {
	VideoID        int64 `json:"video_id"`
	FavoriteListID int64 `json:"favorite_list_id"`
}

// FavoriteListJSON 是详情 favorite[] 元素。
type FavoriteListJSON struct {
	ID         int64                  `json:"id"`
	Title      string                 `json:"title"`
	Cover      string                 `json:"cover"`
	Ctime      storage.UnixTime       `json:"ctime"`
	Mtime      storage.UnixTime       `json:"mtime"`
	MediaCount int64                  `json:"media_count"`
	CacheImage string                 `json:"cache_image"`
	CreatedAt  storage.UTCTime        `json:"created_at"`
	UpdatedAt  storage.UTCTime        `json:"updated_at"`
	SortOrder  int64                  `json:"sort_order"`
	CoverInfo  *CoverJSON             `json:"cover_info"`
	CoverImage []CoverJSON            `json:"cover_image"`
	Pivot      FavoriteVideoPivotJSON `json:"pivot"`
}

// SubscriptionVideoPivotJSON 是 subscription_videos pivot（两列，无时间戳）。
type SubscriptionVideoPivotJSON struct {
	VideoID        int64 `json:"video_id"`
	SubscriptionID int64 `json:"subscription_id"`
}

// SubscriptionJSON 是详情 subscriptions[] 元素。
type SubscriptionJSON struct {
	ID          int64                      `json:"id"`
	Type        string                     `json:"type"`
	Mid         string                     `json:"mid"`
	ListID      *string                    `json:"list_id"`
	Name        string                     `json:"name"`
	URL         string                     `json:"url"`
	Cover       string                     `json:"cover"`
	Description string                     `json:"description"`
	Total       string                     `json:"total"`
	Status      int64                      `json:"status"`
	LastCheckAt storage.LocalMinuteTime    `json:"last_check_at"`
	CreatedAt   storage.UTCTime            `json:"created_at"`
	UpdatedAt   storage.UTCTime            `json:"updated_at"`
	CacheImage  string                     `json:"cache_image"`
	MediaID     *string                    `json:"media_id"`
	SortOrder   int64                      `json:"sort_order"`
	CoverInfo   *CoverJSON                 `json:"cover_info"`
	CoverImage  []CoverJSON                `json:"cover_image"`
	Pivot       SubscriptionVideoPivotJSON `json:"pivot"`
}

// UpperJSON 是详情 upper 对象。
type UpperJSON struct {
	ID         int64           `json:"id"`
	Mid        int64           `json:"mid"`
	Name       string          `json:"name"`
	Face       string          `json:"face"`
	CreatedAt  storage.UTCTime `json:"created_at"`
	UpdatedAt  storage.UTCTime `json:"updated_at"`
	CoverInfo  *CoverJSON      `json:"cover_info"`
	CoverImage []CoverJSON     `json:"cover_image"`
}

// AudioPartJSON 是详情 audio_part 对象。
type AudioPartJSON struct {
	ID                int64           `json:"id"`
	VideoID           int64           `json:"video_id"`
	Sid               int64           `json:"sid"`
	Duration          int64           `json:"duration"`
	AudioDownloadedAt storage.RawTime `json:"audio_downloaded_at"`
	AudioDownloadPath *string         `json:"audio_download_path"`
	CreatedAt         storage.UTCTime `json:"created_at"`
	UpdatedAt         storage.UTCTime `json:"updated_at"`
	AudioDownloadURL  *string         `json:"audio_download_url"`
}

// VideoDetailResponse 是 GET /api/videos/{id} 响应。
type VideoDetailResponse struct {
	VideoJSON
	VideoParts    []any              `json:"video_parts"`
	DanmakuCount  int64              `json:"danmaku_count"`
	Parts         []VideoPartJSON    `json:"parts"`
	Favorite      []FavoriteListJSON `json:"favorite"`
	Subscriptions []SubscriptionJSON `json:"subscriptions"`
	Upper         *UpperJSON         `json:"upper"`
	AudioPart     *AudioPartJSON     `json:"audio_part"`
}

// VideoStatJSON 是 stat 六键（int）；valid/invalid/frozen 保持原口径，
// downloaded/undownloaded 为「完整缓存」互补口径（downloaded + undownloaded == count）。
type VideoStatJSON struct {
	Count        int64 `json:"count"`
	Downloaded   int64 `json:"downloaded"`
	Invalid      int64 `json:"invalid"`
	Valid        int64 `json:"valid"`
	Frozen       int64 `json:"frozen"`
	Undownloaded int64 `json:"undownloaded"`
}

// VideoListResponse 是 GET /api/videos 响应。
type VideoListResponse struct {
	Stat VideoStatJSON `json:"stat"`
	List []VideoJSON   `json:"list"`
}

// ProgressVideoJSON 是 /api/progress data[] 轻量元素。
type ProgressVideoJSON struct {
	ID                 int64           `json:"id"`
	Title              string          `json:"title"`
	Bvid               string          `json:"bvid"`
	Pubtime            PhpUnixTime     `json:"pubtime"`
	FavTime            PhpUnixTime     `json:"fav_time"`
	Page               int64           `json:"page"`
	VideoDownloadedNum int64           `json:"video_downloaded_num"`
	AudioDownloadedNum int64           `json:"audio_downloaded_num"`
	Frozen             int64           `json:"frozen"`
	Invalid            int64           `json:"invalid"`
	Cover              string          `json:"cover"`
	CreatedAt          storage.RawTime `json:"created_at"`
	Duration           int64           `json:"duration"`
	View               int64           `json:"view"`
	CoverImageURL      *string         `json:"cover_image_url"`
	// IsDownloaded 与 stat.downloaded 同一「完整缓存」口径（1=已下载视频 / 0=未下载视频）；
	// page/video_downloaded_num/audio_downloaded_num 与 invalid/frozen 均保留供前端展示与角标渲染。
	IsDownloaded int64 `json:"is_downloaded"`
}

// ProgressFullResponse 是 /api/progress 全量模式响应（无分块键）。
type ProgressFullResponse struct {
	Data []ProgressVideoJSON `json:"data"`
	Stat VideoStatJSON       `json:"stat"`
}

// ProgressChunkResponse 是 /api/progress 分块模式响应。
type ProgressChunkResponse struct {
	Data    []ProgressVideoJSON `json:"data"`
	Stat    VideoStatJSON       `json:"stat"`
	Offset  int                 `json:"offset"`
	Limit   int                 `json:"limit"`
	Total   int64               `json:"total"`
	HasMore bool                `json:"has_more"`
}

// ProgressDownloadItem 是进度页活动下载标注（pending/running 视频）。
type ProgressDownloadItem struct {
	VideoID     int64   `json:"video_id"`
	VideoPartID int64   `json:"video_part_id"`
	Status      string  `json:"status"`
	Progress    float64 `json:"progress"` // 0-100（仅 running 且有实时进度时 >0）
	Speed       int64   `json:"speed"`    // 字节/秒
}

// ProgressDownloadsResponse 是 GET /api/progress/downloads 响应。
type ProgressDownloadsResponse struct {
	List    []ProgressDownloadItem `json:"list"`
	Running int                    `json:"running"`
	Pending int                    `json:"pending"`
}

// ActiveDownloads 返回当前待下载/下载中的视频（含 yt-dlp 实时百分比与速度），
// 供进度页在封面叠加状态标注（不修改 /api/progress 既有契约键）。
func (s *VideoService) ActiveDownloads(ctx context.Context) (*ProgressDownloadsResponse, error) {
	if s == nil || s.repo == nil {
		return nil, errors.New("service: video repo 未初始化")
	}
	rows, err := s.repo.ListActiveDownloads(ctx)
	if err != nil {
		return nil, err
	}
	tracker := media.DefaultDownloadProgress()
	res := &ProgressDownloadsResponse{List: make([]ProgressDownloadItem, 0, len(rows))}
	for _, row := range rows {
		item := ProgressDownloadItem{
			VideoID: row.VideoID, VideoPartID: row.VideoPartID, Status: row.Status,
		}
		switch row.Status {
		case "running":
			res.Running++
			if row.VideoPartID > 0 {
				if p, ok := tracker.Get(row.VideoPartID); ok {
					item.Progress = math.Round(p.Percent*10) / 10
					item.Speed = p.Speed
				}
			}
		case "pending":
			res.Pending++
		}
		res.List = append(res.List, item)
	}
	return res, nil
}

// ProgressResult 是服务层返回的进度数据（由 handler 按模式选择响应结构）。
type ProgressResult struct {
	Data    []ProgressVideoJSON
	Stat    VideoStatJSON
	Offset  int
	Limit   int
	Total   int64
	HasMore bool
	Chunk   bool
}

// ListVideosParams 是 GET /api/videos 的已校验参数。
type ListVideosParams struct {
	Query      string
	Status     string
	Downloaded string
	MultiPart  string
	FavID      int64
	Sort       string
	Order      string
	Page       int
	PageSize   int
}

func statToJSON(s storage.VideoStat) VideoStatJSON {
	return VideoStatJSON{
		Count: s.Count, Downloaded: s.Downloaded, Invalid: s.Invalid, Valid: s.Valid, Frozen: s.Frozen,
		Undownloaded: s.Undownloaded,
	}
}

func nonEmptyStringPtr(ns sql.NullString) *string {
	if !ns.Valid || ns.String == "" {
		return nil
	}
	v := ns.String
	return &v
}

func stringPtr(v string) *string { return &v }

func (s *VideoService) buildCoverJSON(rec storage.CoverRecord, withTimestamps bool) CoverJSON {
	var imageURL *string
	if rec.Path != "" {
		imageURL = stringPtr(s.storageURL(rec.Path))
	}
	var pivot any
	if withTimestamps {
		pivot = coverPivotWithTimestamps{
			CoverableType: rec.PivotCoverableType,
			CoverableID:   rec.PivotCoverableID,
			CoverID:       rec.PivotCoverID,
			CreatedAt:     toUTCTime(rec.PivotCreatedAt),
			UpdatedAt:     toUTCTime(rec.PivotUpdatedAt),
		}
	} else {
		pivot = coverPivotNoTimestamps{
			CoverableType: rec.PivotCoverableType,
			CoverableID:   rec.PivotCoverableID,
			CoverID:       rec.PivotCoverID,
		}
	}
	return CoverJSON{
		ID:        rec.ID,
		Type:      rec.Type,
		URL:       rec.URL,
		Filename:  rec.Filename,
		Path:      rec.Path,
		MimeType:  rec.MimeType,
		Size:      rec.Size,
		Width:     rec.Width,
		Height:    rec.Height,
		CreatedAt: toUTCTime(rec.CreatedAt),
		ImageURL:  imageURL,
		Pivot:     pivot,
	}
}

// coverPair 构造 cover_info 与 cover_image 双键（无封面 → nil + []）。
func (s *VideoService) coverPair(rec storage.CoverRecord, ok bool, withTimestamps bool) (*CoverJSON, []CoverJSON) {
	images := make([]CoverJSON, 0, 1)
	if !ok {
		return nil, images
	}
	c := s.buildCoverJSON(rec, withTimestamps)
	images = append(images, c)
	return &c, images
}

func (s *VideoService) buildVideoJSON(rec storage.VideoRecord, cover storage.CoverRecord, hasCover bool) VideoJSON {
	coverURL := rec.Cover
	coverInfo, coverImages := s.coverPair(cover, hasCover, true)
	if hasCover && cover.Path != "" {
		coverURL = s.storageURL(cover.Path)
	}
	var upperID *int64
	if rec.UpperID.Valid {
		v := rec.UpperID.Int64
		upperID = &v
	}
	return VideoJSON{
		ID:                 rec.ID,
		Link:               rec.Link,
		Title:              rec.Title,
		Intro:              rec.Intro,
		Cover:              coverURL,
		Bvid:               rec.Bvid,
		Pubtime:            phpStrToTime(rec.Pubtime),
		Attr:               rec.Attr,
		Invalid:            rec.Invalid,
		Frozen:             rec.Frozen,
		CacheImage:         rec.CacheImage,
		Page:               rec.Page,
		FavTime:            phpStrToTime(rec.FavTime),
		CreatedAt:          toUTCTime(rec.CreatedAt),
		UpdatedAt:          toUTCTime(rec.UpdatedAt),
		VideoDownloadedAt:  rec.VideoDownloadedAt,
		VideoDownloadedNum: rec.VideoDownloadedNum,
		Duration:           rec.Duration,
		UpperID:            upperID,
		DeletedAt:          toUTCTime(rec.DeletedAt),
		Type:               rec.Type,
		AudioDownloadedNum: rec.AudioDownloadedNum,
		CommentsUpdatedAt:  rec.CommentsUpdatedAt,
		Tags:               normalizeTagsJSON(rec.Tags, false),
		View:               rec.View,
		CoverInfo:          coverInfo,
		CoverImage:         coverImages,
	}
}

// ListVideos 实现 GET /api/videos：stat（过滤后全量）+ 分页 list。
func (s *VideoService) ListVideos(ctx context.Context, p ListVideosParams) (*VideoListResponse, error) {
	if s.repo == nil {
		return nil, errors.New("service: video repo 未初始化")
	}
	if p.Page < 1 {
		p.Page = 1
	}
	if p.PageSize < 1 {
		p.PageSize = 30
	}
	filter := storage.VideoListFilter{
		Query:      p.Query,
		Status:     p.Status,
		Downloaded: p.Downloaded,
		MultiPart:  p.MultiPart,
		FavID:      p.FavID,
		Sort:       p.Sort,
		Order:      p.Order,
	}
	if filter.Order == "" {
		filter.Order = "desc"
	}

	stat, err := s.repo.VideoStats(ctx, filter)
	if err != nil {
		return nil, err
	}
	offset := 0
	if p.Page > 1 {
		maxInt := int(^uint(0) >> 1)
		if p.Page-1 > maxInt/p.PageSize {
			offset = maxInt
		} else {
			offset = (p.Page - 1) * p.PageSize
		}
	}
	recs, err := s.repo.ListVideos(ctx, filter, p.PageSize, offset)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(recs))
	for _, rec := range recs {
		ids = append(ids, rec.ID)
	}
	covers, err := s.repo.GetCoversByCoverableIDs(ctx, storage.CoverableTypeVideo, ids)
	if err != nil {
		return nil, err
	}

	list := make([]VideoJSON, 0, len(recs))
	for _, rec := range recs {
		cover, ok := covers[rec.ID]
		list = append(list, s.buildVideoJSON(rec, cover, ok))
	}
	return &VideoListResponse{Stat: statToJSON(stat), List: list}, nil
}

// GetVideoDetail 实现 GET /api/videos/{id}；不存在/已软删返回 ErrVideoNotFound。
func (s *VideoService) GetVideoDetail(ctx context.Context, id int64) (*VideoDetailResponse, error) {
	if s.repo == nil {
		return nil, errors.New("service: video repo 未初始化")
	}
	rec, ok, err := s.repo.GetVideoByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrVideoNotFound
	}
	cover, hasCover, err := s.repo.GetCover(ctx, storage.CoverableTypeVideo, rec.ID)
	if err != nil {
		return nil, err
	}
	parts, err := s.repo.ListVideoParts(ctx, rec.ID)
	if err != nil {
		return nil, err
	}
	audio, hasAudio, err := s.repo.GetAudioPart(ctx, rec.ID)
	if err != nil {
		return nil, err
	}
	favs, err := s.repo.ListFavoriteListsByVideo(ctx, rec.ID)
	if err != nil {
		return nil, err
	}
	subs, err := s.repo.ListSubscriptionsByVideo(ctx, rec.ID)
	if err != nil {
		return nil, err
	}
	cids := make([]int64, 0, len(parts))
	for _, p := range parts {
		cids = append(cids, p.Cid)
	}
	danmakuCount, err := s.repo.DanmakuCountByCids(ctx, cids)
	if err != nil {
		return nil, err
	}

	base := s.buildVideoJSON(rec, cover, hasCover)

	videoParts := make([]any, 0)
	if rec.Type == 12 {
		if hasAudio {
			videoParts = append(videoParts, AudioVideoPartItemJSON{
				ID:         audio.Sid,
				Part:       1,
				URL:        s.audioDownloadURL(audio),
				Title:      rec.Title,
				Downloaded: audio.AudioDownloadPath.Valid && audio.AudioDownloadPath.String != "",
			})
		}
	} else {
		for _, p := range parts {
			title := ""
			if p.Part.Valid {
				title = p.Part.String
			} else {
				title = fmt.Sprintf("P%d", p.Page)
			}
			videoParts = append(videoParts, VideoPartItemJSON{
				ID:         p.Cid,
				Part:       p.Page,
				URL:        s.videoDownloadURL(p),
				MobileURL:  s.mobileURL(p),
				Title:      title,
				Downloaded: p.VideoDownloadPath.Valid && p.VideoDownloadPath.String != "",
			})
		}
	}

	partJSONs := make([]VideoPartJSON, 0, len(parts))
	for _, p := range parts {
		partJSONs = append(partJSONs, s.buildVideoPartJSON(p))
	}

	favJSONs := make([]FavoriteListJSON, 0, len(favs))
	for _, f := range favs {
		fc, favHasCover, err := s.repo.GetCover(ctx, storage.CoverableTypeFavoriteList, f.ID)
		if err != nil {
			return nil, err
		}
		favJSONs = append(favJSONs, s.buildFavoriteJSON(rec.ID, f, fc, favHasCover))
	}

	subJSONs := make([]SubscriptionJSON, 0, len(subs))
	for _, sub := range subs {
		sc, subHasCover, err := s.repo.GetCover(ctx, storage.CoverableTypeSubscription, sub.ID)
		if err != nil {
			return nil, err
		}
		subJSONs = append(subJSONs, s.buildSubscriptionJSON(rec.ID, sub, sc, subHasCover))
	}

	var upperJSON *UpperJSON
	if rec.UpperID.Valid {
		u, found, err := s.repo.GetUpperByMID(ctx, rec.UpperID.Int64)
		if err != nil {
			return nil, err
		}
		if found {
			// coverables 对 Upper 使用 UP 主 mid 作为 coverable_id（旧版 PHP morph 约定），
			// 不能使用 upper 表自增主键 u.ID，否则详情页 UP 主头像恒缺失。
			uc, hasUCover, err := s.repo.GetCover(ctx, storage.CoverableTypeUpper, u.Mid)
			if err != nil {
				return nil, err
			}
			upperJSON = s.buildUpperJSON(u, uc, hasUCover)
		}
	}

	var audioJSON *AudioPartJSON
	if hasAudio {
		a := s.buildAudioPartJSON(audio)
		audioJSON = &a
	}

	return &VideoDetailResponse{
		VideoJSON:     base,
		VideoParts:    videoParts,
		DanmakuCount:  danmakuCount,
		Parts:         partJSONs,
		Favorite:      favJSONs,
		Subscriptions: subJSONs,
		Upper:         upperJSON,
		AudioPart:     audioJSON,
	}, nil
}

func (s *VideoService) videoDownloadURL(p storage.VideoPartRecord) *string {
	if !p.VideoDownloadPath.Valid || p.VideoDownloadPath.String == "" {
		return nil
	}
	return stringPtr(s.storageURL(p.VideoDownloadPath.String))
}

func (s *VideoService) mobileURL(p storage.VideoPartRecord) *string {
	if !p.MobileDownloadPath.Valid || p.MobileDownloadPath.String == "" {
		return nil
	}
	if !s.storageFileExists(p.MobileDownloadPath.String) {
		return nil
	}
	return stringPtr(s.storageURL(p.MobileDownloadPath.String))
}

func (s *VideoService) audioDownloadURL(a storage.AudioPartRecord) *string {
	if !a.AudioDownloadPath.Valid || a.AudioDownloadPath.String == "" {
		return nil
	}
	return stringPtr(s.storageURL(a.AudioDownloadPath.String))
}

func (s *VideoService) buildVideoPartJSON(p storage.VideoPartRecord) VideoPartJSON {
	part := ""
	if p.Part.Valid {
		part = p.Part.String
	}
	return VideoPartJSON{
		ID:                  p.ID,
		VideoID:             p.VideoID,
		Cid:                 p.Cid,
		Page:                p.Page,
		From:                p.From,
		Part:                part,
		Duration:            p.Duration,
		Vid:                 p.Vid,
		Weblink:             p.Weblink,
		Width:               p.Width,
		Height:              p.Height,
		Rotate:              p.Rotate,
		FirstFrame:          p.FirstFrame,
		CreatedAt:           toUTCTime(p.CreatedAt),
		UpdatedAt:           toUTCTime(p.UpdatedAt),
		DanmakuDownloadedAt: p.DanmakuDownloadedAt,
		VideoDownloadPath:   nullableStringPtr(p.VideoDownloadPath),
		VideoDownloadedAt:   p.VideoDownloadedAt,
		MobileDownloadPath:  nullableStringPtr(p.MobileDownloadPath),
		VideoDownloadURL:    s.videoDownloadURL(p),
		MobileURL:           s.mobileURL(p),
	}
}

func (s *VideoService) buildFavoriteJSON(videoID int64, rec storage.FavoriteListRecord, cover storage.CoverRecord, hasCover bool) FavoriteListJSON {
	coverURL := rec.Cover
	coverInfo, coverImages := s.coverPair(cover, hasCover, true)
	if hasCover && cover.Path != "" {
		coverURL = s.storageURL(cover.Path)
	}
	return FavoriteListJSON{
		ID:         rec.ID,
		Title:      rec.Title,
		Cover:      coverURL,
		Ctime:      toUnixSeconds(rec.Ctime),
		Mtime:      toUnixSeconds(rec.Mtime),
		MediaCount: rec.MediaCount,
		CacheImage: rec.CacheImage,
		CreatedAt:  toUTCTime(rec.CreatedAt),
		UpdatedAt:  toUTCTime(rec.UpdatedAt),
		SortOrder:  rec.SortOrder,
		CoverInfo:  coverInfo,
		CoverImage: coverImages,
		Pivot:      FavoriteVideoPivotJSON{VideoID: videoID, FavoriteListID: rec.ID},
	}
}

func (s *VideoService) buildSubscriptionJSON(videoID int64, rec storage.SubscriptionRecord, cover storage.CoverRecord, hasCover bool) SubscriptionJSON {
	coverURL := rec.Cover
	coverInfo, coverImages := s.coverPair(cover, hasCover, true)
	if hasCover && cover.Path != "" {
		coverURL = s.storageURL(cover.Path)
	}
	return SubscriptionJSON{
		ID:          rec.ID,
		Type:        rec.Type,
		Mid:         rec.Mid,
		ListID:      nullableStringPtr(rec.ListID),
		Name:        rec.Name,
		URL:         rec.URL,
		Cover:       coverURL,
		Description: rec.Description,
		Total:       rec.Total,
		Status:      rec.Status,
		LastCheckAt: toLocalMinuteTime(rec.LastCheckAt),
		CreatedAt:   toUTCTime(rec.CreatedAt),
		UpdatedAt:   toUTCTime(rec.UpdatedAt),
		CacheImage:  rec.CacheImage,
		MediaID:     nullableStringPtr(rec.MediaID),
		SortOrder:   rec.SortOrder,
		CoverInfo:   coverInfo,
		CoverImage:  coverImages,
		Pivot:       SubscriptionVideoPivotJSON{VideoID: videoID, SubscriptionID: rec.ID},
	}
}

func (s *VideoService) buildUpperJSON(rec storage.UpperRecord, cover storage.CoverRecord, hasCover bool) *UpperJSON {
	face := rec.Face
	coverInfo, coverImages := s.coverPair(cover, hasCover, false)
	if hasCover && cover.Path != "" {
		face = s.storageURL(cover.Path)
	}
	return &UpperJSON{
		ID:         rec.ID,
		Mid:        rec.Mid,
		Name:       rec.Name,
		Face:       face,
		CreatedAt:  toUTCTime(rec.CreatedAt),
		UpdatedAt:  toUTCTime(rec.UpdatedAt),
		CoverInfo:  coverInfo,
		CoverImage: coverImages,
	}
}

func (s *VideoService) buildAudioPartJSON(a storage.AudioPartRecord) AudioPartJSON {
	return AudioPartJSON{
		ID:                a.ID,
		VideoID:           a.VideoID,
		Sid:               a.Sid,
		Duration:          a.Duration,
		AudioDownloadedAt: a.AudioDownloadedAt,
		AudioDownloadPath: nullableStringPtr(a.AudioDownloadPath),
		CreatedAt:         toUTCTime(a.CreatedAt),
		UpdatedAt:         toUTCTime(a.UpdatedAt),
		AudioDownloadURL:  s.audioDownloadURL(a),
	}
}

// VideoTags 实现 GET /api/videos/{id}/tags；found=false 表示视频不存在/已软删。
// tags 为空/无效时返回 []（绝不返回 null）。
func (s *VideoService) VideoTags(ctx context.Context, id int64) (bool, json.RawMessage, error) {
	if s.repo == nil {
		return false, nil, errors.New("service: video repo 未初始化")
	}
	tags, found, err := s.repo.GetVideoTags(ctx, id)
	if err != nil {
		return false, nil, err
	}
	if !found {
		return false, nil, nil
	}
	return true, normalizeTagsJSON(tags, true), nil
}

// Progress 实现 GET /api/progress：生产启用预计算快照（秒回）；单测/未启用缓存时实时计算。
// chunk=true 时返回分页与 total/has_more。
func (s *VideoService) Progress(ctx context.Context, chunk bool, offset, limit int) (*ProgressResult, error) {
	if s.repo == nil {
		return nil, errors.New("service: video repo 未初始化")
	}
	if s.progressCacheEnabled {
		snap, err := s.ensureProgressSnapshot(ctx)
		if err != nil {
			return nil, err
		}
		data := snap.Data
		if chunk {
			if offset < 0 {
				offset = 0
			}
			if limit < 0 {
				limit = 0
			}
			start := offset
			if start > len(data) {
				start = len(data)
			}
			end := start + limit
			if end > len(data) {
				end = len(data)
			}
			data = data[start:end]
		}
		if data == nil {
			data = make([]ProgressVideoJSON, 0)
		}
		res := &ProgressResult{
			Data:   data,
			Stat:   snap.Stat,
			Offset: offset,
			Limit:  limit,
			Total:  snap.Total,
			Chunk:  chunk,
		}
		if chunk {
			res.HasMore = int64(offset+limit) < snap.Total
		}
		return res, nil
	}

	stat, err := s.repo.VideoStats(ctx, storage.VideoListFilter{})
	if err != nil {
		return nil, err
	}
	var total int64
	if chunk {
		total, err = s.repo.CountVideos(ctx)
		if err != nil {
			return nil, err
		}
	}
	recs, err := s.repo.ListProgress(ctx, chunk, limit, offset)
	if err != nil {
		return nil, err
	}
	res := &ProgressResult{
		Data:   s.progressDataFromRecords(recs),
		Stat:   statToJSON(stat),
		Offset: offset,
		Limit:  limit,
		Total:  total,
		Chunk:  chunk,
	}
	if chunk {
		res.HasMore = int64(offset+limit) < total
	}
	return res, nil
}

// progressSnapshot 是进度页/进度连播清单的预计算快照（不可变，按引用只读共享）。
type progressSnapshot struct {
	Data     []ProgressVideoJSON
	Stat     VideoStatJSON
	Playlist []LightweightVideo
	Total    int64
}

// WarmProgressCache 同步重建进度页快照（列表 + stat + 连播清单）并写入内存缓存。
func (s *VideoService) WarmProgressCache(ctx context.Context) error {
	if s.repo == nil {
		return errors.New("service: video repo 未初始化")
	}
	s.progressRefreshMu.Lock()
	defer s.progressRefreshMu.Unlock()
	snap, err := s.buildProgressSnapshot(ctx)
	if err != nil {
		return err
	}
	s.progressMu.Lock()
	s.progressSnapshot = snap
	s.progressExpiresAt = s.now().Add(s.progressRefreshInterval)
	s.progressMu.Unlock()
	return nil
}

func (s *VideoService) buildProgressSnapshot(ctx context.Context) (*progressSnapshot, error) {
	stat, err := s.repo.VideoStats(ctx, storage.VideoListFilter{})
	if err != nil {
		return nil, err
	}
	recs, err := s.repo.ListProgress(ctx, false, 0, 0)
	if err != nil {
		return nil, err
	}
	rows, err := s.repo.ListProgressPlaylist(ctx)
	if err != nil {
		return nil, err
	}
	return &progressSnapshot{
		Data:     s.progressDataFromRecords(recs),
		Stat:     statToJSON(stat),
		Playlist: s.progressPlaylistFromRows(rows),
		Total:    int64(len(recs)),
	}, nil
}

func (s *VideoService) progressDataFromRecords(recs []storage.ProgressRecord) []ProgressVideoJSON {
	data := make([]ProgressVideoJSON, 0, len(recs))
	for _, r := range recs {
		var coverURL *string
		if r.CoverPath.Valid && r.CoverPath.String != "" {
			coverURL = stringPtr(s.storageURL(r.CoverPath.String))
		}
		data = append(data, ProgressVideoJSON{
			ID:                 r.ID,
			Title:              r.Title,
			Bvid:               r.Bvid,
			Pubtime:            phpStrToTime(r.Pubtime),
			FavTime:            phpStrToTime(r.FavTime),
			Page:               r.Page,
			VideoDownloadedNum: r.VideoDownloadedNum,
			AudioDownloadedNum: r.AudioDownloadedNum,
			Frozen:             r.Frozen,
			Invalid:            r.Invalid,
			Cover:              r.Cover,
			CreatedAt:          r.CreatedAt,
			Duration:           r.Duration,
			View:               r.View,
			CoverImageURL:      coverURL,
			IsDownloaded:       r.IsDownloaded,
		})
	}
	return data
}

func (s *VideoService) progressPlaylistFromRows(rows []storage.LightweightVideoRow) []LightweightVideo {
	out := make([]LightweightVideo, 0, len(rows))
	for _, r := range rows {
		var coverURL *string
		if r.CoverPath.Valid && r.CoverPath.String != "" {
			u := s.storageURL(r.CoverPath.String)
			coverURL = &u
		}
		var upperID *int64
		if r.UpperID.Valid {
			v := r.UpperID.Int64
			upperID = &v
		}
		var upperName *string
		if r.UpperName.Valid {
			v := r.UpperName.String
			upperName = &v
		}
		out = append(out, LightweightVideo{
			ID:                 r.ID,
			Title:              r.Title,
			Bvid:               r.Bvid,
			Pubtime:            unixPtr(r.Pubtime),
			FavTime:            unixPtr(r.FavTime),
			Page:               r.Page,
			VideoDownloadedNum: r.VideoDownloadedNum,
			AudioDownloadedNum: r.AudioDownloadedNum,
			Frozen:             r.Frozen,
			Invalid:            r.Invalid,
			Cover:              r.Cover,
			CreatedAt:          r.CreatedAt,
			Duration:           r.Duration,
			View:               r.View,
			UpperID:            upperID,
			UpperName:          upperName,
			DanmakuCount:       r.DanmakuCount,
			CoverImageURL:      coverURL,
		})
	}
	return out
}

func (s *VideoService) progressCacheLoop(ctx context.Context) {
	ticker := time.NewTicker(s.progressRefreshInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.triggerProgressRefresh()
		}
	}
}

func (s *VideoService) triggerProgressRefresh() {
	if !s.progressRefreshing.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer s.progressRefreshing.Store(false)
		baseCtx := s.progressLifecycleCtx
		if baseCtx == nil {
			baseCtx = context.Background()
		}
		refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(baseCtx), 2*time.Minute)
		defer cancel()
		if err := s.WarmProgressCache(refreshCtx); err != nil && s.logger != nil {
			s.logger.Warn("刷新进度页快照失败", "error", err)
		}
	}()
}

func (s *VideoService) ensureProgressSnapshot(ctx context.Context) (*progressSnapshot, error) {
	s.progressMu.RLock()
	snap := s.progressSnapshot
	expired := !s.progressExpiresAt.IsZero() && !s.now().Before(s.progressExpiresAt)
	s.progressMu.RUnlock()
	if snap != nil {
		if expired {
			s.triggerProgressRefresh()
		}
		return snap, nil
	}
	// 冷缓存兜底：单飞构建一次，避免并发请求重复扫表。
	s.progressRefreshMu.Lock()
	defer s.progressRefreshMu.Unlock()
	s.progressMu.RLock()
	snap = s.progressSnapshot
	s.progressMu.RUnlock()
	if snap != nil {
		return snap, nil
	}
	built, err := s.buildProgressSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	s.progressMu.Lock()
	s.progressSnapshot = built
	s.progressExpiresAt = s.now().Add(s.progressRefreshInterval)
	s.progressMu.Unlock()
	return built, nil
}

// ProgressPlaylist 实现 GET /api/progress/playlist：进度页自动连播清单，
// 仅含已下载视频并按最近下载时间倒序；启用缓存时与进度快照同步刷新。
func (s *VideoService) ProgressPlaylist(ctx context.Context) ([]LightweightVideo, error) {
	if s.repo == nil {
		return nil, errors.New("service: video repo 未初始化")
	}
	if s.progressCacheEnabled {
		snap, err := s.ensureProgressSnapshot(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]LightweightVideo, len(snap.Playlist))
		copy(out, snap.Playlist)
		return out, nil
	}
	rows, err := s.repo.ListProgressPlaylist(ctx)
	if err != nil {
		return nil, err
	}
	return s.progressPlaylistFromRows(rows), nil
}

// DeleteVideos 实现 DELETE /api/videos/{id}：
//   - 两种模式都先删除本地视频/哈希/音频文件并重置分 P 与音频下载状态；
//   - permanent=true：清理弹幕文件/索引/遗留行、经 CommentWriteDB() 删评论、
//     分片/音频/pivot/coverables（不删 covers 本体），并硬删 videos 行；
//   - permanent=false：仅清零 videos 下载计数与时间（不写 deleted_at、不删 _mobile.mp4），
//     requeue=true 时额外写入 download_queue（pending）。
func (s *VideoService) DeleteVideos(ctx context.Context, ids []int64, permanent, requeue bool) ([]int64, error) {
	if s.repo == nil {
		return nil, errors.New("service: video repo 未初始化")
	}
	vids, err := s.repo.ListVideosByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	deleted := make([]int64, 0, len(vids))
	for _, v := range vids {
		vID := v.ID
		videoAttrs := []any{"video_id", v.ID, "bvid", v.Bvid, "title", v.Title}
		parts, err := s.repo.ListVideoParts(ctx, vID)
		if err != nil {
			return deleted, err
		}
		audio, hasAudio, err := s.repo.GetAudioPart(ctx, vID)
		if err != nil {
			return deleted, err
		}

		cids := make([]int64, 0, len(parts))
		for _, p := range parts {
			cids = append(cids, p.Cid)
			s.deleteVideoPartFiles(vID, p.Page, p.Cid, videoAttrs...)
		}
		for _, p := range parts {
			if err := s.repo.ResetVideoPartDownload(ctx, p.ID); err != nil {
				return deleted, err
			}
		}
		if hasAudio {
			s.deleteAudioFile(audio, videoAttrs...)
			if err := s.repo.ResetAudioPartDownload(ctx, audio.ID); err != nil {
				return deleted, err
			}
		}

		if permanent {
			for _, cid := range cids {
				s.deleteDanmakuFile(cid, videoAttrs...)
			}
			if err := s.repo.DeleteCommentsByVideo(ctx, vID); err != nil {
				return deleted, err
			}
			if err := s.repo.PurgeVideoMainData(ctx, vID, cids); err != nil {
				return deleted, err
			}
			// 永久删除会改变 videos/video_parts/danmaku/comments 计数：标记系统统计缓存失效（仅置 stale，不触发同步 COUNT(*)）。
			queue.InvalidateSystemStats()
		} else {
			if err := s.repo.ResetVideoDownloadState(ctx, vID); err != nil {
				return deleted, err
			}
			if requeue {
				if err := s.repo.RestoreVideo(ctx, vID); err != nil {
					return deleted, err
				}
				if err := s.enqueueDownloadTasks(ctx, v, parts, audio, hasAudio); err != nil {
					return deleted, err
				}
			}
		}
		deleted = append(deleted, vID)
	}
	return deleted, nil
}

func (s *VideoService) deleteVideoPartFiles(videoID, page, cid int64, logAttrs ...any) {
	candidates := []string{
		fmt.Sprintf("videos/%d.mp4", videoID),
		fmt.Sprintf("videos/%d.part%d.mp4", videoID, page),
		fmt.Sprintf("videos/%d.part%d.mp4", videoID, cid),
	}
	seen := make(map[string]struct{}, len(candidates))
	for _, rel := range candidates {
		if _, dup := seen[rel]; dup {
			continue
		}
		seen[rel] = struct{}{}
		s.removeStorageFile(rel, logAttrs...)
		s.removeStorageFile(rel+".hash", logAttrs...)
	}
}

func (s *VideoService) deleteAudioFile(a storage.AudioPartRecord, logAttrs ...any) {
	if !a.AudioDownloadPath.Valid {
		return
	}
	p := strings.TrimSpace(a.AudioDownloadPath.String)
	if p == "" {
		return
	}
	if idx := strings.Index(p, "/storage/"); idx >= 0 {
		p = p[idx+len("/storage/"):]
	} else {
		p = strings.TrimLeft(p, "/")
	}
	s.removeStorageFile(p, logAttrs...)
}

func (s *VideoService) enqueueDownloadTasks(ctx context.Context, v storage.VideoRecord, parts []storage.VideoPartRecord, audio storage.AudioPartRecord, hasAudio bool) error {
	if v.Type == 12 && hasAudio {
		return s.repo.EnqueueDownload(ctx, storage.DownloadQueueEntry{
			Type:      "audio",
			VideoID:   v.ID,
			UniqueKey: fmt.Sprintf("audio:%d", v.ID),
		})
	}
	for _, p := range parts {
		pid := p.ID
		if err := s.repo.EnqueueDownload(ctx, storage.DownloadQueueEntry{
			Type:        "video",
			VideoID:     v.ID,
			VideoPartID: &pid,
			UniqueKey:   fmt.Sprintf("video:%d", p.ID),
		}); err != nil {
			return err
		}
	}
	return nil
}
