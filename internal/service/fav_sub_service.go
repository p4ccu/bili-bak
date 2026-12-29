// Package service 实现 mybili Go 后端的业务编排层（Phase 2 收藏夹与订阅切片）。
package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // 注册 GIF 解码器（dominant_color）
	_ "image/jpeg" // 注册 JPEG 解码器（dominant_color）
	_ "image/png"  // 注册 PNG 解码器（dominant_color）
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/config"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// 已确认行为错误文案（对齐旧版 SubscriptionService 抛出的异常消息）。
var (
	ErrInvalidFavoriteURL           = errors.New("invalid favorite url or id")
	ErrInvalidSeasonsURL            = errors.New("invalid seasons url")
	ErrInvalidSeriesURL             = errors.New("invalid series url")
	ErrInvalidUpURL                 = errors.New("invalid up url")
	ErrFavoriteFolderUnavailable    = errors.New("无法获取收藏夹信息，请确认ID正确且公开")
	ErrFavoriteFetcherNotConfigured = errors.New("收藏夹信息获取器未配置（Bilibili 客户端尚未接入）")
)

// FavoriteFolderInfo 是创建 favorite 类型订阅时所需的最小收藏夹信息。
type FavoriteFolderInfo struct {
	Mid   string
	Title string
	Cover string
}

// FavoriteFolderFetcher 是可替换的收藏夹信息获取接口（后续由 Bilibili 客户端实现）。
type FavoriteFolderFetcher interface {
	GetFavoriteFolderInfo(ctx context.Context, mediaID string) (*FavoriteFolderInfo, error)
}

// ShortURLResolver 解析 b23.tv 短链为最终地址（可注入以隔离网络）。
type ShortURLResolver interface {
	Resolve(ctx context.Context, rawURL string) (string, error)
}

// DominantColorExtractor 提取本地封面主色调（返回 "#rrggbb" 或 nil）。
type DominantColorExtractor interface {
	Extract(filePath string) *string
}

// UpdateSubscriptionEnqueuer 是订阅更新异步任务的入队接口（默认写入 go_jobs）。
type UpdateSubscriptionEnqueuer interface {
	EnqueueUpdateSubscription(ctx context.Context, subscriptionID int64, pullAll bool) error
}

// FavSubServiceDeps 是 FavSubService 的依赖集合。
type FavSubServiceDeps struct {
	DB                     *storage.DBManager
	Repo                   *storage.FavSubRepo
	StoragePublicRoot      string
	BasePath               string
	FavoriteFolderFetcher  FavoriteFolderFetcher
	ShortURLResolver       ShortURLResolver
	DominantColorExtractor DominantColorExtractor
	JobEnqueuer            UpdateSubscriptionEnqueuer
	Now                    func() time.Time
}

// FavSubService 实现收藏夹与订阅模块的全部业务逻辑与响应组装。
type FavSubService struct {
	repo              *storage.FavSubRepo
	storagePublicRoot string
	basePath          string
	favoriteFetcher   FavoriteFolderFetcher
	shortResolver     ShortURLResolver
	dominantColor     DominantColorExtractor
	jobEnqueuer       UpdateSubscriptionEnqueuer
}

// NewFavSubService 构造服务；Repo 为空时使用 DB 构造默认仓库。
func NewFavSubService(deps FavSubServiceDeps) (*FavSubService, error) {
	repo := deps.Repo
	if repo == nil {
		if deps.DB == nil {
			return nil, errors.New("service: NewFavSubService 需要 DB 或 Repo")
		}
		repo = storage.NewFavSubRepo(deps.DB)
	}
	if deps.Now != nil {
		repo.SetClock(deps.Now)
	}
	resolver := deps.ShortURLResolver
	if resolver == nil {
		resolver = defaultShortURLResolver{client: &http.Client{Timeout: 10 * time.Second}}
	}
	extractor := deps.DominantColorExtractor
	if extractor == nil {
		extractor = FileDominantColorExtractor{}
	}
	return &FavSubService{
		repo:              repo,
		storagePublicRoot: deps.StoragePublicRoot,
		basePath:          config.NormalizeBasePath(deps.BasePath),
		favoriteFetcher:   deps.FavoriteFolderFetcher,
		shortResolver:     resolver,
		dominantColor:     extractor,
		jobEnqueuer:       deps.JobEnqueuer,
	}, nil
}

// CoverPivot 对应 coverables withTimestamps() 的 pivot 对象。
type CoverPivot struct {
	CoverableType string          `json:"coverable_type"`
	CoverableID   int64           `json:"coverable_id"`
	CoverID       int64           `json:"cover_id"`
	CreatedAt     storage.UTCTime `json:"created_at"`
	UpdatedAt     storage.UTCTime `json:"updated_at"`
}

// CoverDTO 对应旧版 Cover 模型序列化（appends image_url + pivot）。
type CoverDTO struct {
	ID        int64           `json:"id"`
	Type      string          `json:"type"`
	URL       string          `json:"url"`
	Filename  string          `json:"filename"`
	Path      string          `json:"path"`
	MimeType  string          `json:"mime_type"`
	Size      int             `json:"size"`
	Width     int             `json:"width"`
	Height    int             `json:"height"`
	CreatedAt storage.UTCTime `json:"created_at"`
	ImageURL  *string         `json:"image_url"`
	Pivot     CoverPivot      `json:"pivot"`
}

// FavListItem 是 GET /api/fav 统一列表项。
type FavListItem struct {
	ID          int64  `json:"id"`
	Type        string `json:"type"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Cover       string `json:"cover"`
	MediaCount  int    `json:"media_count"`
	CreatedAt   *int64 `json:"created_at"`
	UpdatedAt   *int64 `json:"updated_at"`
	Ctime       *int64 `json:"ctime"`
	Mtime       *int64 `json:"mtime"`
	CoverInfo   any    `json:"cover_info"`
	SortOrder   int    `json:"sort_order"`
}

// FavoriteVideoPivot 是收藏夹内嵌视频的 pivot（仅外键两列）。
type FavoriteVideoPivot struct {
	FavoriteListID int64 `json:"favorite_list_id"`
	VideoID        int64 `json:"video_id"`
}

// SubscriptionVideoPivot 是订阅内嵌视频的 pivot（仅外键两列）。
type SubscriptionVideoPivot struct {
	SubscriptionID int64 `json:"subscription_id"`
	VideoID        int64 `json:"video_id"`
}

// FavoriteDetailVideo 是 GET /api/fav/{positive} 的 videos[] 元素。
type FavoriteDetailVideo struct {
	ID                 int64              `json:"id"`
	Title              string             `json:"title"`
	Cover              string             `json:"cover"`
	Pubtime            *int64             `json:"pubtime"`
	FavTime            *int64             `json:"fav_time"`
	Frozen             int                `json:"frozen"`
	Page               int                `json:"page"`
	VideoDownloadedNum int                `json:"video_downloaded_num"`
	AudioDownloadedNum int                `json:"audio_downloaded_num"`
	Bvid               string             `json:"bvid"`
	Duration           int                `json:"duration"`
	Invalid            int                `json:"invalid"`
	View               int                `json:"view"`
	CoverInfo          *CoverDTO          `json:"cover_info"`
	Pivot              FavoriteVideoPivot `json:"pivot"`
	CoverImage         []CoverDTO         `json:"cover_image"`
}

// SubscriptionDetailVideo 是订阅详情 videos[] 元素（无 fav_time）。
type SubscriptionDetailVideo struct {
	ID                 int64                  `json:"id"`
	Title              string                 `json:"title"`
	Cover              string                 `json:"cover"`
	Pubtime            *int64                 `json:"pubtime"`
	Frozen             int                    `json:"frozen"`
	Page               int                    `json:"page"`
	VideoDownloadedNum int                    `json:"video_downloaded_num"`
	AudioDownloadedNum int                    `json:"audio_downloaded_num"`
	Bvid               string                 `json:"bvid"`
	Duration           int                    `json:"duration"`
	Invalid            int                    `json:"invalid"`
	View               int                    `json:"view"`
	CoverInfo          *CoverDTO              `json:"cover_info"`
	Pivot              SubscriptionVideoPivot `json:"pivot"`
	CoverImage         []CoverDTO             `json:"cover_image"`
}

// FavoriteDetail 是 GET /api/fav/{positive} 顶层结构。
type FavoriteDetail struct {
	ID          int64                 `json:"id"`
	Type        string                `json:"type"`
	Title       string                `json:"title"`
	Description string                `json:"description"`
	Cover       string                `json:"cover"`
	MediaCount  int                   `json:"media_count"`
	CreatedAt   *int64                `json:"created_at"`
	UpdatedAt   *int64                `json:"updated_at"`
	Fid         *int64                `json:"fid"`
	Mid         *int64                `json:"mid"`
	Videos      []FavoriteDetailVideo `json:"videos"`
}

// SubscriptionDetail 是 GET /api/fav/{negative} 顶层结构。
type SubscriptionDetail struct {
	ID               int64                     `json:"id"`
	Type             string                    `json:"type"`
	Title            string                    `json:"title"`
	Description      string                    `json:"description"`
	Cover            string                    `json:"cover"`
	MediaCount       int                       `json:"media_count"`
	CreatedAt        *int64                    `json:"created_at"`
	UpdatedAt        *int64                    `json:"updated_at"`
	SubscriptionType string                    `json:"subscription_type"`
	Mid              string                    `json:"mid"`
	SeasonID         *int64                    `json:"season_id"`
	Status           int                       `json:"status"`
	LastCheckAt      *int64                    `json:"last_check_at"`
	Videos           []SubscriptionDetailVideo `json:"videos"`
}

// SubscriptionDTO 对应旧版 Subscription 模型 JSON（HTTP 请求上下文）。
type SubscriptionDTO struct {
	ID          int64                   `json:"id"`
	Type        string                  `json:"type"`
	Mid         string                  `json:"mid"`
	ListID      *string                 `json:"list_id"`
	Name        string                  `json:"name"`
	URL         string                  `json:"url"`
	Cover       string                  `json:"cover"`
	Description string                  `json:"description"`
	Total       string                  `json:"total"`
	Status      int                     `json:"status"`
	LastCheckAt storage.LocalMinuteTime `json:"last_check_at"`
	CreatedAt   storage.UTCTime         `json:"created_at"`
	UpdatedAt   storage.UTCTime         `json:"updated_at"`
	CacheImage  string                  `json:"cache_image"`
	MediaID     *string                 `json:"media_id"`
	SortOrder   int                     `json:"sort_order"`
	CoverInfo   *CoverDTO               `json:"cover_info"`
	CoverImage  []CoverDTO              `json:"cover_image"`
}

// SubscriptionListItem 是 GET /api/subscription 数组元素（模型 + dominant_color）。
type SubscriptionListItem struct {
	SubscriptionDTO
	DominantColor *string `json:"dominant_color"`
}

// SubscriptionDetailResponse 是 GET /api/subscription/{id} 响应（模型 + videos 数组，始终输出 []）。
type SubscriptionDetailResponse struct {
	SubscriptionDTO
	Videos []SubscriptionDetailVideo `json:"videos"`
}

// LightweightVideo 是 GET /api/fav/{id}/videos 的 JSON 元素。
type LightweightVideo struct {
	ID                 int64           `json:"id"`
	Title              string          `json:"title"`
	Bvid               string          `json:"bvid"`
	Pubtime            *int64          `json:"pubtime"`
	FavTime            *int64          `json:"fav_time"`
	Page               int             `json:"page"`
	VideoDownloadedNum int             `json:"video_downloaded_num"`
	AudioDownloadedNum int             `json:"audio_downloaded_num"`
	Frozen             int             `json:"frozen"`
	Invalid            int             `json:"invalid"`
	Cover              string          `json:"cover"`
	CreatedAt          storage.RawTime `json:"created_at"`
	Duration           int             `json:"duration"`
	View               int             `json:"view"`
	UpperID            *int64          `json:"upper_id"`
	UpperName          *string         `json:"upper_name"`
	DanmakuCount       int             `json:"danmaku_count"`
	CoverImageURL      *string         `json:"cover_image_url"`
}

// ListUnifiedFavs 复刻 FavoriteService::getUnifiedContentList（GET /api/fav）。
func (s *FavSubService) ListUnifiedFavs(ctx context.Context) ([]FavListItem, error) {
	favs, err := s.repo.ListFavoriteLists(ctx)
	if err != nil {
		return nil, err
	}
	subs, err := s.repo.ListSubscriptions(ctx)
	if err != nil {
		return nil, err
	}

	favIDs := make([]int64, 0, len(favs))
	for _, f := range favs {
		favIDs = append(favIDs, f.ID)
	}
	subIDs := make([]int64, 0, len(subs))
	for _, sub := range subs {
		subIDs = append(subIDs, sub.ID)
	}
	favCovers, err := s.repo.ListCoversByCoverable(ctx, storage.CoverableTypeFavoriteList, favIDs)
	if err != nil {
		return nil, err
	}
	subCovers, err := s.repo.ListCoversByCoverable(ctx, storage.CoverableTypeSubscription, subIDs)
	if err != nil {
		return nil, err
	}
	latestVideoCovers, err := s.repo.LatestFavoriteVideoCovers(ctx, favIDs)
	if err != nil {
		return nil, err
	}

	items := make([]FavListItem, 0, len(favs)+len(subs))
	for _, f := range favs {
		cover := s.coverOrDefault(f.Cover, favCovers[f.ID])
		if strings.TrimSpace(cover) == "" {
			cover = s.favoriteCoverFallback(latestVideoCovers[f.ID])
		}
		items = append(items, FavListItem{
			ID:          f.ID,
			Type:        "favorite",
			Title:       f.Title,
			Description: "",
			Cover:       cover,
			MediaCount:  f.MediaCount,
			CreatedAt:   unixPtr(f.CreatedAt),
			UpdatedAt:   unixPtr(f.UpdatedAt),
			Ctime:       unixPtr(f.Ctime),
			Mtime:       unixPtr(f.Mtime),
			CoverInfo:   nil,
			SortOrder:   f.SortOrder,
		})
	}
	for _, sub := range subs {
		created := unixPtr(sub.CreatedAt)
		updated := unixPtr(sub.UpdatedAt)
		items = append(items, FavListItem{
			ID:          -sub.ID,
			Type:        "subscription",
			Title:       sub.Name,
			Description: sub.Description,
			Cover:       s.coverOrDefault(sub.Cover, subCovers[sub.ID]),
			MediaCount:  int(phpIntval(sub.Total)),
			CreatedAt:   created,
			UpdatedAt:   updated,
			Ctime:       created,
			Mtime:       updated,
			CoverInfo:   nil,
			SortOrder:   sub.SortOrder,
		})
	}
	// 稳定排序：sort_order asc；相同则 abs(id) desc（收藏夹先于订阅加入，等值保持插入顺序）。
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].SortOrder != items[j].SortOrder {
			return items[i].SortOrder < items[j].SortOrder
		}
		return absInt64(items[i].ID) > absInt64(items[j].ID)
	})
	return items, nil
}

// GetUnifiedFavDetail 复刻 FavoriteService::getUnifiedContentDetail（GET /api/fav/{fav}）。
// 找不到时返回空切片（JSON []），不是 404。
func (s *FavSubService) GetUnifiedFavDetail(ctx context.Context, rawID string) (any, error) {
	id := phpIntval(rawID)
	if id == 0 {
		return []any{}, nil
	}
	if id > 0 {
		return s.getFavoriteDetail(ctx, id)
	}
	return s.getFavoriteSubscriptionDetail(ctx, -id)
}

func (s *FavSubService) getFavoriteDetail(ctx context.Context, id int64) (any, error) {
	fav, err := s.repo.GetFavoriteList(ctx, id)
	if err != nil {
		return nil, err
	}
	if fav == nil {
		return []any{}, nil
	}
	videos, err := s.repo.ListFavoriteVideos(ctx, fav.ID)
	if err != nil {
		return nil, err
	}
	videoIDs := make([]int64, 0, len(videos))
	for _, v := range videos {
		videoIDs = append(videoIDs, v.ID)
	}
	videoCovers, err := s.repo.ListCoversByCoverable(ctx, storage.CoverableTypeVideo, videoIDs)
	if err != nil {
		return nil, err
	}
	detailVideos := make([]FavoriteDetailVideo, 0, len(videos))
	for _, v := range videos {
		coverDTOs := s.coverDTOList(videoCovers[v.ID])
		var coverInfo *CoverDTO
		if len(coverDTOs) > 0 {
			first := coverDTOs[0]
			coverInfo = &first
		}
		detailVideos = append(detailVideos, FavoriteDetailVideo{
			ID:                 v.ID,
			Title:              v.Title,
			Cover:              s.coverOrDefault(v.Cover, videoCovers[v.ID]),
			Pubtime:            unixPtr(v.Pubtime),
			FavTime:            unixPtr(v.FavTime),
			Frozen:             v.Frozen,
			Page:               v.Page,
			VideoDownloadedNum: v.VideoDownloadedNum,
			AudioDownloadedNum: v.AudioDownloadedNum,
			Bvid:               v.Bvid,
			Duration:           v.Duration,
			Invalid:            v.Invalid,
			View:               v.View,
			CoverInfo:          coverInfo,
			Pivot:              FavoriteVideoPivot{FavoriteListID: fav.ID, VideoID: v.ID},
			CoverImage:         coverDTOs,
		})
	}
	return &FavoriteDetail{
		ID:          fav.ID,
		Type:        "favorite",
		Title:       fav.Title,
		Description: "",
		Cover:       fav.Cover,
		MediaCount:  fav.MediaCount,
		CreatedAt:   unixPtr(fav.CreatedAt),
		UpdatedAt:   unixPtr(fav.UpdatedAt),
		Fid:         nil,
		Mid:         nil,
		Videos:      detailVideos,
	}, nil
}

func (s *FavSubService) getFavoriteSubscriptionDetail(ctx context.Context, id int64) (any, error) {
	sub, err := s.repo.GetSubscription(ctx, id)
	if err != nil {
		return nil, err
	}
	if sub == nil {
		return []any{}, nil
	}
	videos, err := s.repo.ListSubscriptionVideos(ctx, sub.ID, true)
	if err != nil {
		return nil, err
	}
	detailVideos, err := s.buildSubscriptionDetailVideos(ctx, sub.ID, videos)
	if err != nil {
		return nil, err
	}
	return &SubscriptionDetail{
		ID:               -sub.ID,
		Type:             "subscription",
		Title:            sub.Name,
		Description:      sub.Description,
		Cover:            sub.Cover,
		MediaCount:       int(phpIntval(sub.Total)),
		CreatedAt:        unixPtr(sub.CreatedAt),
		UpdatedAt:        unixPtr(sub.UpdatedAt),
		SubscriptionType: sub.Type,
		Mid:              sub.Mid,
		SeasonID:         nil,
		Status:           sub.Status,
		LastCheckAt:      unixPtr(sub.LastCheckAt),
		Videos:           detailVideos,
	}, nil
}

func (s *FavSubService) buildSubscriptionDetailVideos(ctx context.Context, subID int64, videos []storage.FavSubVideoRow) ([]SubscriptionDetailVideo, error) {
	videoIDs := make([]int64, 0, len(videos))
	for _, v := range videos {
		videoIDs = append(videoIDs, v.ID)
	}
	videoCovers, err := s.repo.ListCoversByCoverable(ctx, storage.CoverableTypeVideo, videoIDs)
	if err != nil {
		return nil, err
	}
	out := make([]SubscriptionDetailVideo, 0, len(videos))
	for _, v := range videos {
		coverDTOs := s.coverDTOList(videoCovers[v.ID])
		var coverInfo *CoverDTO
		if len(coverDTOs) > 0 {
			first := coverDTOs[0]
			coverInfo = &first
		}
		out = append(out, SubscriptionDetailVideo{
			ID:                 v.ID,
			Title:              v.Title,
			Cover:              s.coverOrDefault(v.Cover, videoCovers[v.ID]),
			Pubtime:            unixPtr(v.Pubtime),
			Frozen:             v.Frozen,
			Page:               v.Page,
			VideoDownloadedNum: v.VideoDownloadedNum,
			AudioDownloadedNum: v.AudioDownloadedNum,
			Bvid:               v.Bvid,
			Duration:           v.Duration,
			Invalid:            v.Invalid,
			View:               v.View,
			CoverInfo:          coverInfo,
			Pivot:              SubscriptionVideoPivot{SubscriptionID: subID, VideoID: v.ID},
			CoverImage:         coverDTOs,
		})
	}
	return out, nil
}

// ListFavVideos 复刻 FavController@videos（GET /api/fav/{id}/videos）。
func (s *FavSubService) ListFavVideos(ctx context.Context, rawID string) ([]LightweightVideo, error) {
	id := phpIntval(rawID)
	if id == 0 {
		return []LightweightVideo{}, nil
	}
	var rows []storage.LightweightVideoRow
	var err error
	if id > 0 {
		rows, err = s.repo.ListFavoriteVideosLightweight(ctx, id)
	} else {
		rows, err = s.repo.ListSubscriptionVideosLightweight(ctx, -id)
	}
	if err != nil {
		return nil, err
	}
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
	return out, nil
}

// ListSubscriptions 复刻 SubscriptionController@index（含 dominant_color 规则）。
func (s *FavSubService) ListSubscriptions(ctx context.Context) ([]SubscriptionListItem, error) {
	subs, err := s.repo.ListSubscriptions(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(subs))
	for _, sub := range subs {
		ids = append(ids, sub.ID)
	}
	covers, err := s.repo.ListCoversByCoverable(ctx, storage.CoverableTypeSubscription, ids)
	if err != nil {
		return nil, err
	}
	out := make([]SubscriptionListItem, 0, len(subs))
	for _, sub := range subs {
		coverRows := covers[sub.ID]
		out = append(out, SubscriptionListItem{
			SubscriptionDTO: s.buildSubscriptionDTO(sub, coverRows),
			DominantColor:   s.dominantColorFor(sub.Type, coverRows),
		})
	}
	return out, nil
}

func (s *FavSubService) buildSubscriptionDTO(sub storage.SubscriptionRow, coverRows []storage.CoverRow) SubscriptionDTO {
	coverDTOs := s.coverDTOList(coverRows)
	var coverInfo *CoverDTO
	if len(coverDTOs) > 0 {
		first := coverDTOs[0]
		coverInfo = &first
	}
	return SubscriptionDTO{
		ID:          sub.ID,
		Type:        sub.Type,
		Mid:         sub.Mid,
		ListID:      nullableStringPtr(sub.ListID),
		Name:        sub.Name,
		URL:         sub.URL,
		Cover:       s.coverOrDefault(sub.Cover, coverRows),
		Description: sub.Description,
		Total:       sub.Total,
		Status:      sub.Status,
		LastCheckAt: storage.LocalMinuteTime{FlexTime: sub.LastCheckAt},
		CreatedAt:   storage.UTCTime{FlexTime: sub.CreatedAt},
		UpdatedAt:   storage.UTCTime{FlexTime: sub.UpdatedAt},
		CacheImage:  sub.CacheImage,
		MediaID:     nullableStringPtr(sub.MediaID),
		SortOrder:   sub.SortOrder,
		CoverInfo:   coverInfo,
		CoverImage:  coverDTOs,
	}
}

func (s *FavSubService) coverDTOList(rows []storage.CoverRow) []CoverDTO {
	out := make([]CoverDTO, 0, len(rows))
	for _, row := range rows {
		out = append(out, s.coverDTO(row))
	}
	return out
}

func (s *FavSubService) coverDTO(row storage.CoverRow) CoverDTO {
	var imageURL *string
	if row.Path != "" {
		u := s.storageURL(row.Path)
		imageURL = &u
	}
	return CoverDTO{
		ID:        row.ID,
		Type:      row.Type,
		URL:       row.URL,
		Filename:  row.Filename,
		Path:      row.Path,
		MimeType:  row.MimeType,
		Size:      row.Size,
		Width:     row.Width,
		Height:    row.Height,
		CreatedAt: storage.UTCTime{FlexTime: row.CreatedAt},
		ImageURL:  imageURL,
		Pivot: CoverPivot{
			CoverableType: row.CoverableType,
			CoverableID:   row.CoverableID,
			CoverID:       row.CoverID,
			CreatedAt:     storage.UTCTime{FlexTime: row.PivotCreated},
			UpdatedAt:     storage.UTCTime{FlexTime: row.PivotUpdated},
		},
	}
}

// coverOrDefault 复刻 LocalImagePrioritizerTrait：有本地封面且原始 URL 非空时替换为本地 URL。
func (s *FavSubService) coverOrDefault(rawCover string, coverRows []storage.CoverRow) string {
	if rawCover != "" && len(coverRows) > 0 && coverRows[0].Path != "" {
		return s.storageURL(coverRows[0].Path)
	}
	return rawCover
}

// favoriteCoverFallback 返回收藏夹内最新视频的封面兜底 URL：
// 优先本地已存在封面文件，其次视频原始封面 URL；无可用封面时返回空串。
func (s *FavSubService) favoriteCoverFallback(row storage.FavoriteLatestCoverRow) string {
	if row.CoverPath.Valid && strings.TrimSpace(row.CoverPath.String) != "" {
		if s.coverFileExists(row.CoverPath.String) || strings.TrimSpace(s.storagePublicRoot) == "" {
			return s.storageURL(row.CoverPath.String)
		}
	}
	if strings.TrimSpace(row.Cover) != "" {
		return row.Cover
	}
	if row.CoverPath.Valid && strings.TrimSpace(row.CoverPath.String) != "" {
		return s.storageURL(row.CoverPath.String)
	}
	return ""
}

func (s *FavSubService) coverFileExists(relPath string) bool {
	if strings.TrimSpace(s.storagePublicRoot) == "" {
		return false
	}
	clean := filepath.Clean(filepath.FromSlash(strings.ReplaceAll(relPath, `\`, "/")))
	full := filepath.Join(s.storagePublicRoot, clean)
	info, err := os.Stat(full)
	return err == nil && !info.IsDir()
}

// storageURL 对齐 Storage::url 的子路径语义（根部署 /storage/...）。
func (s *FavSubService) storageURL(relPath string) string {
	return buildStorageURL(s.basePath, strings.ReplaceAll(relPath, `\`, "/"))
}

// GetSubscriptionDetail 复刻 SubscriptionController@show（GET /api/subscription/{id}）。
func (s *FavSubService) GetSubscriptionDetail(ctx context.Context, rawID string) (*SubscriptionDetailResponse, bool, error) {
	id, ok := parseSubscriptionID(rawID)
	if !ok {
		return nil, false, nil
	}
	sub, err := s.repo.GetSubscription(ctx, id)
	if err != nil {
		return nil, false, err
	}
	if sub == nil {
		return nil, false, nil
	}
	covers, err := s.repo.ListCoversByCoverable(ctx, storage.CoverableTypeSubscription, []int64{sub.ID})
	if err != nil {
		return nil, false, err
	}
	videos, err := s.repo.ListSubscriptionVideos(ctx, sub.ID, false)
	if err != nil {
		return nil, false, err
	}
	detailVideos, err := s.buildSubscriptionDetailVideos(ctx, sub.ID, videos)
	if err != nil {
		return nil, false, err
	}
	return &SubscriptionDetailResponse{
		SubscriptionDTO: s.buildSubscriptionDTO(*sub, covers[sub.ID]),
		Videos:          detailVideos,
	}, true, nil
}

var (
	reFavoriteFID = regexp.MustCompile(`fid=(\d+)`)
	reFavoriteML  = regexp.MustCompile(`/ml(\d+)`)
	rePureDigits  = regexp.MustCompile(`^\d+$`)
	reSeasonsURL  = regexp.MustCompile(`/(\d+)/lists/(\d+)`)
	reUpUploadURL = regexp.MustCompile(`/(\d+)/upload`)
	reUpSpaceURL  = regexp.MustCompile(`https://space\.bilibili\.com/(\d+)`)
)

// CreateSubscription 复刻 SubscriptionService::addSubscription（POST /api/subscription）。
// 仅创建/更新订阅并入队异步更新任务，不阻塞等待远端同步。
func (s *FavSubService) CreateSubscription(ctx context.Context, subType, rawURL string) error {
	switch subType {
	case "favorite":
		u := rawURL
		if strings.Contains(u, "https://b23.tv") {
			resolved, err := s.shortResolver.Resolve(ctx, u)
			if err != nil {
				return fmt.Errorf("service: 展开 b23.tv 短链失败: %w", err)
			}
			u = resolved
		}
		mediaID, ok := parseFavoriteMediaID(u)
		if !ok {
			return ErrInvalidFavoriteURL
		}
		if s.favoriteFetcher == nil {
			return ErrFavoriteFetcherNotConfigured
		}
		info, err := s.favoriteFetcher.GetFavoriteFolderInfo(ctx, mediaID)
		if err != nil {
			return fmt.Errorf("service: 获取收藏夹信息失败: %w", err)
		}
		if info == nil {
			return ErrFavoriteFolderUnavailable
		}
		existing, err := s.repo.FindSubscriptionByMediaID(ctx, mediaID)
		if err != nil {
			return err
		}
		fields := map[string]any{
			"type":     "favorite",
			"media_id": mediaID,
			"mid":      info.Mid,
			"name":     info.Title,
			"cover":    info.Cover,
			"url":      rawURL,
		}
		id, err := s.upsertSubscription(ctx, existing, fields)
		if err != nil {
			return err
		}
		return s.enqueueUpdateSubscription(ctx, id, true)

	case "seasons", "series":
		matches := reSeasonsURL.FindStringSubmatch(rawURL)
		if matches == nil {
			if subType == "seasons" {
				return ErrInvalidSeasonsURL
			}
			return ErrInvalidSeriesURL
		}
		mid, listID := matches[1], matches[2]
		existing, err := s.repo.FindSubscriptionByMidListID(ctx, mid, listID)
		if err != nil {
			return err
		}
		fields := map[string]any{
			"type":    subType,
			"mid":     mid,
			"list_id": listID,
			"url":     rawURL,
		}
		id, err := s.upsertSubscription(ctx, existing, fields)
		if err != nil {
			return err
		}
		return s.enqueueUpdateSubscription(ctx, id, true)

	default:
		mid, ok := parseUpMid(rawURL)
		if !ok {
			return ErrInvalidUpURL
		}
		existing, err := s.repo.FindSubscriptionByMidType(ctx, mid, "up")
		if err != nil {
			return err
		}
		fields := map[string]any{
			"type": "up",
			"mid":  mid,
			"url":  rawURL,
		}
		id, err := s.upsertSubscription(ctx, existing, fields)
		if err != nil {
			return err
		}
		return s.enqueueUpdateSubscription(ctx, id, true)
	}
}

func parseFavoriteMediaID(url string) (string, bool) {
	if m := reFavoriteFID.FindStringSubmatch(url); m != nil {
		return m[1], true
	}
	if m := reFavoriteML.FindStringSubmatch(url); m != nil {
		return m[1], true
	}
	if rePureDigits.MatchString(url) {
		return url, true
	}
	return "", false
}

func parseUpMid(url string) (string, bool) {
	if m := reUpUploadURL.FindStringSubmatch(url); m != nil {
		return m[1], true
	}
	if m := reUpSpaceURL.FindStringSubmatch(url); m != nil {
		return m[1], true
	}
	return "", false
}

func (s *FavSubService) upsertSubscription(ctx context.Context, existing *storage.SubscriptionRow, fields map[string]any) (int64, error) {
	if existing == nil {
		return s.repo.CreateSubscription(ctx, fields)
	}
	changed := make(map[string]any)
	for k, v := range fields {
		if !subscriptionFieldEqual(existing, k, v) {
			changed[k] = v
		}
	}
	if len(changed) > 0 {
		if err := s.repo.UpdateSubscriptionColumns(ctx, existing.ID, changed); err != nil {
			return 0, err
		}
	}
	return existing.ID, nil
}

func (s *FavSubService) enqueueUpdateSubscription(ctx context.Context, subscriptionID int64, pullAll bool) error {
	if s.jobEnqueuer != nil {
		return s.jobEnqueuer.EnqueueUpdateSubscription(ctx, subscriptionID, pullAll)
	}
	payload := map[string]any{"subscription_id": subscriptionID, "pull_all": pullAll}
	return s.repo.EnqueueJob(ctx, "default", "update_subscription", payload, 3)
}

func subscriptionFieldEqual(cur *storage.SubscriptionRow, key string, value any) bool {
	switch key {
	case "type":
		v, ok := value.(string)
		return ok && cur.Type == v
	case "mid":
		v, ok := value.(string)
		return ok && cur.Mid == v
	case "name":
		v, ok := value.(string)
		return ok && cur.Name == v
	case "description":
		v, ok := value.(string)
		return ok && cur.Description == v
	case "cover":
		v, ok := value.(string)
		return ok && cur.Cover == v
	case "url":
		v, ok := value.(string)
		return ok && cur.URL == v
	case "total":
		v, ok := value.(string)
		return ok && cur.Total == v
	case "status":
		v, ok := value.(int)
		return ok && cur.Status == v
	case "list_id":
		v, ok := value.(string)
		return ok && cur.ListID.Valid && cur.ListID.String == v
	case "media_id":
		if value == nil {
			return !cur.MediaID.Valid
		}
		v, ok := value.(string)
		return ok && cur.MediaID.Valid && cur.MediaID.String == v
	case "last_check_at":
		if value == nil {
			return !cur.LastCheckAt.Valid
		}
		v, ok := value.(string)
		if !ok {
			return false
		}
		parsed, err := storage.ParseFlexTime(v)
		if err != nil || !parsed.Valid {
			return false
		}
		return cur.LastCheckAt.Valid && cur.LastCheckAt.Time.Unix() == parsed.Time.Unix()
	default:
		return false
	}
}

// UpdateSubscription 复刻 SubscriptionController@update（PUT/PATCH /api/subscription/{id}）。
// 仅接受旧版 Subscription::$fillable 字段；list_id/sort_order/cache_image/id/season_id 等静默忽略。
func (s *FavSubService) UpdateSubscription(ctx context.Context, rawID string, rawFields map[string]json.RawMessage) (*SubscriptionDTO, bool, error) {
	id, ok := parseSubscriptionID(rawID)
	if !ok {
		return nil, false, nil
	}
	cur, err := s.repo.GetSubscription(ctx, id)
	if err != nil {
		return nil, false, err
	}
	if cur == nil {
		return nil, false, nil
	}
	// 处理顺序固定，保证错误定位与 SQL 列顺序稳定。
	orderedKeys := []string{"type", "mid", "media_id", "name", "description", "cover", "url", "total", "status", "last_check_at"}
	updates := make(map[string]any)
	for _, key := range orderedKeys {
		raw, present := rawFields[key]
		if !present {
			continue
		}
		value, err := decodeSubscriptionPatchValue(key, raw)
		if err != nil {
			return nil, true, err
		}
		if !subscriptionFieldEqual(cur, key, value) {
			if key == "last_check_at" && value != nil {
				// 存库统一为本地 Y-m-d H:i:s（serialize 时再由 LocalMinuteTime 输出 Y-m-d H:i）。
				parsed, perr := storage.ParseFlexTime(value.(string))
				if perr != nil || !parsed.Valid {
					return nil, true, fmt.Errorf("service: 非法 last_check_at %q", value.(string))
				}
				value = parsed.Time.In(storage.DefaultLocation()).Format("2006-01-02 15:04:05")
			}
			updates[key] = value
		}
	}
	if len(updates) > 0 {
		if err := s.repo.UpdateSubscriptionColumns(ctx, cur.ID, updates); err != nil {
			return nil, true, err
		}
		fresh, err := s.repo.GetSubscription(ctx, cur.ID)
		if err != nil {
			return nil, true, err
		}
		if fresh == nil {
			return nil, false, nil
		}
		cur = fresh
	}
	covers, err := s.repo.ListCoversByCoverable(ctx, storage.CoverableTypeSubscription, []int64{cur.ID})
	if err != nil {
		return nil, true, err
	}
	dto := s.buildSubscriptionDTO(*cur, covers[cur.ID])
	return &dto, true, nil
}

func decodeSubscriptionPatchValue(key string, raw json.RawMessage) (any, error) {
	switch key {
	case "type", "mid", "name", "description", "cover", "url", "total":
		v, err := rawJSONStringField(raw)
		if err != nil {
			return nil, fmt.Errorf("service: 字段 %s 非法: %w", key, err)
		}
		return v, nil
	case "media_id":
		v, err := rawJSONNullableStringField(raw)
		if err != nil {
			return nil, fmt.Errorf("service: 字段 %s 非法: %w", key, err)
		}
		if v == nil {
			return nil, nil
		}
		return *v, nil
	case "status":
		v, err := rawJSONIntField(raw)
		if err != nil {
			return nil, fmt.Errorf("service: 字段 %s 非法: %w", key, err)
		}
		return v, nil
	case "last_check_at":
		v, err := rawJSONNullableTimeString(raw)
		if err != nil {
			return nil, fmt.Errorf("service: 字段 %s 非法: %w", key, err)
		}
		if v == nil {
			return nil, nil
		}
		return *v, nil
	default:
		return nil, fmt.Errorf("service: 未支持字段 %s", key)
	}
}

func rawJSONStringField(raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", errors.New("值不能为 null")
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return "", err
		}
		return s, nil
	}
	if _, ok := decodeJSONNumber(trimmed); ok {
		return string(trimmed), nil
	}
	return "", errors.New("需要字符串或数字")
}

func rawJSONNullableStringField(raw json.RawMessage) (*string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	v, err := rawJSONStringField(trimmed)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func rawJSONIntField(raw json.RawMessage) (int, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return 0, errors.New("值不能为 null")
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return 0, err
		}
		n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		if err != nil {
			return 0, fmt.Errorf("不是合法整数: %q", s)
		}
		return int(n), nil
	}
	if num, ok := decodeJSONNumber(trimmed); ok {
		if n, err := strconv.ParseInt(num, 10, 64); err == nil {
			return int(n), nil
		}
		if f, err := strconv.ParseFloat(num, 64); err == nil {
			return int(f), nil
		}
	}
	return 0, errors.New("不是合法整数")
}

func rawJSONNullableTimeString(raw json.RawMessage) (*string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var s string
	if trimmed[0] == '"' {
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return nil, err
		}
	} else if _, ok := decodeJSONNumber(trimmed); ok {
		s = string(trimmed)
	} else {
		return nil, errors.New("需要时间字符串或 null")
	}
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	parsed, err := storage.ParseFlexTime(s)
	if err != nil || !parsed.Valid {
		return nil, fmt.Errorf("无法解析时间 %q", s)
	}
	formatted := parsed.Time.In(storage.DefaultLocation()).Format("2006-01-02 15:04:05")
	return &formatted, nil
}

func decodeJSONNumber(trimmed []byte) (string, bool) {
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", false
	}
	num, ok := v.(json.Number)
	if !ok {
		return "", false
	}
	return num.String(), true
}

// DeleteSubscription 复刻 SubscriptionService::deleteSubscription（DELETE /api/subscription/{id}）。
func (s *FavSubService) DeleteSubscription(ctx context.Context, rawID string) (bool, error) {
	id, ok := parseSubscriptionID(rawID)
	if !ok {
		return false, nil
	}
	sub, err := s.repo.GetSubscription(ctx, id)
	if err != nil {
		return false, err
	}
	if sub == nil {
		return false, nil
	}
	videoIDs, err := s.repo.SubscriptionVideoIDs(ctx, sub.ID)
	if err != nil {
		return false, err
	}
	removeIDs := make([]int64, 0, len(videoIDs))
	for _, vid := range videoIDs {
		hasFav, err := s.repo.VideoHasFavoriteReference(ctx, vid)
		if err != nil {
			return false, err
		}
		if hasFav {
			continue
		}
		count, err := s.repo.CountSubscriptionsForVideo(ctx, vid)
		if err != nil {
			return false, err
		}
		if count > 1 {
			continue
		}
		removeIDs = append(removeIDs, vid)
	}
	if len(removeIDs) > 0 {
		if err := s.repo.PurgeVideosPermanently(ctx, removeIDs, s.storagePublicRoot); err != nil {
			return false, err
		}
		// 永久删除订阅下视频会改变 videos/video_parts/danmaku/comments 计数：标记统计缓存失效。
		queue.InvalidateSystemStats()
	}
	if err := s.repo.DeleteSubscriptionRecord(ctx, sub.ID); err != nil {
		return false, err
	}
	return true, nil
}

func unixPtr(t storage.FlexTime) *int64 {
	if !t.Valid {
		return nil
	}
	v := t.Time.Unix()
	return &v
}

func absInt64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// parseSubscriptionID 模拟 Laravel 控制器 int 参数绑定：非数字视为不存在（404）。
func parseSubscriptionID(raw string) (int64, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// phpIntval 复刻 PHP intval() 对字符串的主要语义（前导空白、符号、数字前缀、小数/E 指数截断）。
func phpIntval(s string) int64 {
	t := strings.TrimLeft(s, " \t\n\r\v\f")
	if t == "" {
		return 0
	}
	i := 0
	if t[0] == '+' || t[0] == '-' {
		i++
	}
	startDigits := i
	for i < len(t) && t[i] >= '0' && t[i] <= '9' {
		i++
	}
	if i == startDigits {
		return 0
	}
	end := i
	if i < len(t) && t[i] == '.' {
		j := i + 1
		for j < len(t) && t[j] >= '0' && t[j] <= '9' {
			j++
		}
		if j > i+1 {
			end = j
			i = j
		}
	}
	if i < len(t) && (t[i] == 'e' || t[i] == 'E') {
		j := i + 1
		if j < len(t) && (t[j] == '+' || t[j] == '-') {
			j++
		}
		digitsStart := j
		for j < len(t) && t[j] >= '0' && t[j] <= '9' {
			j++
		}
		if j > digitsStart {
			end = j
			i = j
		}
	}
	numStr := t[:end]
	if n, err := strconv.ParseInt(numStr, 10, 64); err == nil {
		return n
	}
	f, err := strconv.ParseFloat(numStr, 64)
	if err != nil {
		return 0
	}
	if math.IsNaN(f) {
		return 0
	}
	if f >= float64(math.MaxInt64) {
		return math.MaxInt64
	}
	if f <= float64(math.MinInt64) {
		return math.MinInt64
	}
	return int64(f)
}

// dominantColorFor 复刻 SubscriptionController@index：仅 type=up 且本地封面文件可读时返回 #rrggbb。
func (s *FavSubService) dominantColorFor(subType string, coverRows []storage.CoverRow) *string {
	if subType != "up" || len(coverRows) == 0 || s.dominantColor == nil {
		return nil
	}
	path := strings.TrimSpace(coverRows[0].Path)
	if path == "" || strings.TrimSpace(s.storagePublicRoot) == "" {
		return nil
	}
	full := filepath.Clean(filepath.Join(s.storagePublicRoot, filepath.FromSlash(strings.TrimLeft(path, "/"))))
	if !isInsideRoot(s.storagePublicRoot, full) {
		return nil
	}
	return s.dominantColor.Extract(full)
}

func isInsideRoot(root, target string) bool {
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

// FileDominantColorExtractor 使用标准库解码 PNG/JPEG/GIF 并按 4-bit 分桶取众数桶均值。
// 说明：标准库不含 WebP 解码器（且本切片禁止新增第三方依赖），无法解码的文件统一返回 nil（等价 PHP 提取失败）。
type FileDominantColorExtractor struct{}

// Extract 实现 DominantColorExtractor。
func (FileDominantColorExtractor) Extract(filePath string) *string {
	f, err := os.Open(filePath)
	if err != nil {
		return nil
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil
	}
	return dominantColorFromImage(img)
}

type colorBucket struct {
	count            int64
	sumR, sumG, sumB int64
}

func dominantColorFromImage(img image.Image) *string {
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= 0 || height <= 0 {
		return nil
	}
	step := 1
	const maxSamples = 200000
	if width*height > maxSamples {
		step = int(math.Sqrt(float64(width*height)/maxSamples)) + 1
	}
	buckets := make(map[uint32]*colorBucket)
	for y := bounds.Min.Y; y < bounds.Max.Y; y += step {
		for x := bounds.Min.X; x < bounds.Max.X; x += step {
			r16, g16, b16, a16 := img.At(x, y).RGBA()
			if a16 < 0x8000 {
				continue
			}
			r := uint8(r16 >> 8)
			g := uint8(g16 >> 8)
			b := uint8(b16 >> 8)
			key := uint32(r>>4)<<8 | uint32(g>>4)<<4 | uint32(b>>4)
			bucket := buckets[key]
			if bucket == nil {
				bucket = &colorBucket{}
				buckets[key] = bucket
			}
			bucket.count++
			bucket.sumR += int64(r)
			bucket.sumG += int64(g)
			bucket.sumB += int64(b)
		}
	}
	var bestKey uint32
	var best *colorBucket
	for key, bucket := range buckets {
		if best == nil || bucket.count > best.count || (bucket.count == best.count && key < bestKey) {
			bestKey = key
			best = bucket
		}
	}
	if best == nil || best.count == 0 {
		return nil
	}
	r := best.sumR / best.count
	g := best.sumG / best.count
	b := best.sumB / best.count
	hex := fmt.Sprintf("#%02x%02x%02x", r, g, b)
	return &hex
}

// defaultShortURLResolver 使用 net/http 跟随重定向获取最终 URL（仅用于 b23.tv 短链）。
type defaultShortURLResolver struct {
	client *http.Client
}

// Resolve 实现 ShortURLResolver。
func (r defaultShortURLResolver) Resolve(ctx context.Context, rawURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("短链解析返回 HTTP %d", resp.StatusCode)
	}
	if resp.Request == nil || resp.Request.URL == nil {
		return rawURL, nil
	}
	return resp.Request.URL.String(), nil
}

// ReorderFavs 复刻 FavController@reorder：按数组下标更新 sort_order（0 忽略）。
func (s *FavSubService) ReorderFavs(ctx context.Context, ids []int64) error {
	return s.repo.Reorder(ctx, ids)
}
