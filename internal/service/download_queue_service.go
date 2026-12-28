package service

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/storage"
)

// DownloadQueueServiceDeps 是下载队列服务的依赖。
type DownloadQueueServiceDeps struct {
	DB                *storage.DBManager
	Repo              *storage.DownloadQueueRepo
	VideoRepo         *storage.VideoRepo
	StoragePublicRoot string
	BasePath          string
	Now               func() time.Time
}

// DownloadQueueService 封装 download_queue 列表/统计/取消/重试/优先级。
type DownloadQueueService struct {
	db        *storage.DBManager
	repo      *storage.DownloadQueueRepo
	videoRepo *storage.VideoRepo
	basePath  string
}

// NewDownloadQueueService 构造下载队列服务。
func NewDownloadQueueService(deps DownloadQueueServiceDeps) *DownloadQueueService {
	repo := deps.Repo
	if repo == nil && deps.DB != nil {
		repo = storage.NewDownloadQueueRepo(deps.DB)
	}
	if deps.Now != nil && repo != nil {
		repo.SetClock(deps.Now)
	}
	videoRepo := deps.VideoRepo
	if videoRepo == nil && deps.DB != nil {
		videoRepo = storage.NewVideoRepo(deps.DB)
	}
	return &DownloadQueueService{
		db:        deps.DB,
		repo:      repo,
		videoRepo: videoRepo,
		basePath:  strings.TrimSpace(deps.BasePath),
	}
}

// DownloadQueueCoverPivot 对应 Coverables pivot 序列化对象（UTC ISO 时间）。
type DownloadQueueCoverPivot struct {
	CoverableType string          `json:"coverable_type"`
	CoverableID   int64           `json:"coverable_id"`
	CoverID       int64           `json:"cover_id"`
	CreatedAt     storage.UTCTime `json:"created_at"`
	UpdatedAt     storage.UTCTime `json:"updated_at"`
}

// DownloadQueueCoverJSON 对应队列项 video_cover（Cover 模型对象 + image_url + pivot）。
type DownloadQueueCoverJSON struct {
	ID        int64                   `json:"id"`
	Type      string                  `json:"type"`
	URL       string                  `json:"url"`
	Filename  string                  `json:"filename"`
	Path      string                  `json:"path"`
	MimeType  string                  `json:"mime_type"`
	Size      int64                   `json:"size"`
	Width     int64                   `json:"width"`
	Height    int64                   `json:"height"`
	CreatedAt storage.UTCTime         `json:"created_at"`
	ImageURL  *string                 `json:"image_url"`
	Pivot     DownloadQueueCoverPivot `json:"pivot"`
}

// DownloadQueueItem 是 GET /api/download-queue list 元素（固定 14 键顺序）。
type DownloadQueueItem struct {
	ID          int64                   `json:"id"`
	Type        string                  `json:"type"`
	VideoID     int64                   `json:"video_id"`
	VideoPartID *int64                  `json:"video_part_id"`
	Status      string                  `json:"status"`
	Priority    int64                   `json:"priority"`
	ErrorMsg    *string                 `json:"error_msg"`
	ScheduledAt *string                 `json:"scheduled_at"`
	CompletedAt *string                 `json:"completed_at"`
	CreatedAt   *string                 `json:"created_at"`
	VideoTitle  *string                 `json:"video_title"`
	VideoCover  *DownloadQueueCoverJSON `json:"video_cover"`
	VideoBvid   *string                 `json:"video_bvid"`
	VideoType   *int64                  `json:"video_type"`
}

// DownloadQueueListResponse 是 GET /api/download-queue 响应。
type DownloadQueueListResponse struct {
	List  []DownloadQueueItem       `json:"list"`
	Total int64                     `json:"total"`
	Stat  storage.DownloadQueueStat `json:"stat"`
}

func rawTimeToUTC(rt storage.RawTime) storage.UTCTime {
	if rt.Null || strings.TrimSpace(rt.Raw) == "" {
		return storage.UTCTime{}
	}
	ft, err := storage.ParseFlexTime(rt.Raw)
	if err != nil || !ft.Valid {
		return storage.UTCTime{}
	}
	return storage.UTCTime{FlexTime: ft}
}

func rawTimePtr(rt storage.RawTime) *string {
	if rt.Null {
		return nil
	}
	v := rt.Raw
	return &v
}

func nullStringValue(ns sql.NullString) *string {
	if !ns.Valid {
		return nil
	}
	v := ns.String
	return &v
}

func nullInt64Value(ni sql.NullInt64) *int64 {
	if !ni.Valid {
		return nil
	}
	v := ni.Int64
	return &v
}

func (s *DownloadQueueService) storageURL(relPath string) string {
	return buildStorageURL(s.basePath, strings.ReplaceAll(relPath, `\`, "/"))
}

func (s *DownloadQueueService) buildCoverJSON(rec storage.CoverRecord) *DownloadQueueCoverJSON {
	var imageURL *string
	if strings.TrimSpace(rec.Path) != "" {
		u := s.storageURL(rec.Path)
		imageURL = &u
	}
	return &DownloadQueueCoverJSON{
		ID:        rec.ID,
		Type:      rec.Type,
		URL:       rec.URL,
		Filename:  rec.Filename,
		Path:      rec.Path,
		MimeType:  rec.MimeType,
		Size:      rec.Size,
		Width:     rec.Width,
		Height:    rec.Height,
		CreatedAt: rawTimeToUTC(rec.CreatedAt),
		ImageURL:  imageURL,
		Pivot: DownloadQueueCoverPivot{
			CoverableType: rec.PivotCoverableType,
			CoverableID:   rec.PivotCoverableID,
			CoverID:       rec.PivotCoverID,
			CreatedAt:     rawTimeToUTC(rec.PivotCreatedAt),
			UpdatedAt:     rawTimeToUTC(rec.PivotUpdatedAt),
		},
	}
}

// List 返回队列列表（过滤 + 偏移分页 + 统计）。
func (s *DownloadQueueService) List(ctx context.Context, statuses []string, page, perPage int) (*DownloadQueueListResponse, error) {
	if page < 1 {
		page = 1
	}
	offset := (page - 1) * perPage
	if offset < 0 {
		offset = 0
	}
	rows, total, err := s.repo.List(ctx, statuses, perPage, offset)
	if err != nil {
		return nil, err
	}
	videoIDs := make([]int64, 0, len(rows))
	for _, row := range rows {
		if row.VideoTitle.Valid && row.VideoID > 0 {
			videoIDs = append(videoIDs, row.VideoID)
		}
	}
	covers := map[int64]storage.CoverRecord{}
	if len(videoIDs) > 0 && s.videoRepo != nil {
		covers, err = s.videoRepo.GetCoversByCoverableIDs(ctx, storage.CoverableTypeVideo, videoIDs)
		if err != nil {
			return nil, err
		}
	}
	list := make([]DownloadQueueItem, 0, len(rows))
	for _, row := range rows {
		item := DownloadQueueItem{
			ID:          row.ID,
			Type:        row.Type,
			VideoID:     row.VideoID,
			VideoPartID: nullInt64Value(row.VideoPartID),
			Status:      row.Status,
			Priority:    row.Priority,
			ErrorMsg:    nullStringValue(row.ErrorMsg),
			ScheduledAt: rawTimePtr(row.ScheduledAt),
			CompletedAt: rawTimePtr(row.CompletedAt),
			CreatedAt:   rawTimePtr(row.CreatedAt),
		}
		if row.VideoTitle.Valid {
			item.VideoTitle = nullStringValue(row.VideoTitle)
			item.VideoBvid = nullStringValue(row.VideoBvid)
			item.VideoType = nullInt64Value(row.VideoType)
			if cover, ok := covers[row.VideoID]; ok {
				item.VideoCover = s.buildCoverJSON(cover)
			}
		}
		list = append(list, item)
	}
	stat, err := s.repo.Stat(ctx)
	if err != nil {
		return nil, err
	}
	return &DownloadQueueListResponse{List: list, Total: total, Stat: stat}, nil
}

// Stat 返回五状态统计。
func (s *DownloadQueueService) Stat(ctx context.Context) (storage.DownloadQueueStat, error) {
	return s.repo.Stat(ctx)
}

// Cancel 取消 pending 任务。
func (s *DownloadQueueService) Cancel(ctx context.Context, id int64) (bool, error) {
	return s.repo.Cancel(ctx, id)
}

// Retry 重试 failed/cancelled 任务。
func (s *DownloadQueueService) Retry(ctx context.Context, id int64) (bool, error) {
	return s.repo.Retry(ctx, id)
}

// SetPriority 调整优先级。
func (s *DownloadQueueService) SetPriority(ctx context.Context, id, priority int64) (bool, error) {
	return s.repo.SetPriority(ctx, id, priority)
}
