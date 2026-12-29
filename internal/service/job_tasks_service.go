package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// ErrUnknownJobTaskCategory 表示任务分类不在支持范围内。
var ErrUnknownJobTaskCategory = errors.New("service: 未知任务分类")

// jobTaskCategoryTypes 将下载队列页的切换分类映射到 go_jobs.job_type。
var jobTaskCategoryTypes = map[string][]string{
	"danmaku":   {queue.JobDownloadDanmaku},
	"comments":  {queue.JobDownloadComments},
	"cover":     {queue.JobDownloadCoverImage},
	"transcode": {queue.JobTranscodeVideo},
}

// JobTaskStat 是某任务分类下 go_jobs 的五状态计数。
type JobTaskStat struct {
	Pending   int64 `json:"pending"`
	Running   int64 `json:"running"`
	Done      int64 `json:"done"`
	Failed    int64 `json:"failed"`
	Cancelled int64 `json:"cancelled"`
}

// JobTaskItem 是 GET /api/download-queue/tasks 列表元素。
type JobTaskItem struct {
	ID          int64                   `json:"id"`
	JobType     string                  `json:"job_type"`
	Category    string                  `json:"category"`
	Status      string                  `json:"status"`
	Attempts    int                     `json:"attempts"`
	MaxAttempts int                     `json:"max_attempts"`
	ErrorMsg    *string                 `json:"error_msg"`
	RunAt       *string                 `json:"run_at"`
	CreatedAt   *string                 `json:"created_at"`
	UpdatedAt   *string                 `json:"updated_at"`
	VideoID     *int64                  `json:"video_id"`
	VideoPartID *int64                  `json:"video_part_id"`
	VideoTitle  *string                 `json:"video_title"`
	VideoBvid   *string                 `json:"video_bvid"`
	VideoCover  *DownloadQueueCoverJSON `json:"video_cover"`
	PartTitle   *string                 `json:"part_title"`
	Target      *string                 `json:"target"`
}

// JobTaskListResponse 是 GET /api/download-queue/tasks 响应。
type JobTaskListResponse struct {
	List  []JobTaskItem `json:"list"`
	Total int64         `json:"total"`
	Stat  JobTaskStat   `json:"stat"`
}

// JobTaskCategoryTypes 返回分类对应的 job_type 列表（副本）。
func JobTaskCategoryTypes(category string) ([]string, bool) {
	types, ok := jobTaskCategoryTypes[strings.TrimSpace(strings.ToLower(category))]
	if !ok {
		return nil, false
	}
	return append([]string(nil), types...), true
}

func jobTaskPlaceholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimRight(strings.Repeat("?,", n), ",")
}

func jobTaskPayloadInt(payload map[string]any, keys ...string) int64 {
	for _, key := range keys {
		v, ok := payload[key]
		if !ok || v == nil {
			continue
		}
		switch x := v.(type) {
		case json.Number:
			if n, err := x.Int64(); err == nil {
				return n
			}
		case float64:
			return int64(x)
		case int64:
			return x
		case int:
			return int64(x)
		case string:
			if n := parseIDStringLoose(x); n != 0 {
				return n
			}
		}
	}
	return 0
}

func jobTaskPayloadString(payload map[string]any, keys ...string) string {
	for _, key := range keys {
		if v, ok := payload[key]; ok {
			if s, ok := v.(string); ok {
				return s
			}
		}
	}
	return ""
}

func parseIDStringLoose(s string) int64 {
	s = strings.TrimSpace(s)
	var n int64
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			break
		}
		n = n*10 + int64(s[i]-'0')
	}
	return n
}

func jobTaskCoverTarget(modelType string, modelID int64) *string {
	label := ""
	switch strings.ToLower(strings.TrimSpace(modelType)) {
	case "upper", "up":
		label = "UP 头像"
	case "favorite", "favorite_list", "favoritelist":
		label = "收藏夹封面"
	case "subscription":
		label = "订阅封面"
	}
	if label == "" {
		return nil
	}
	v := fmt.Sprintf("%s #%d", label, modelID)
	return &v
}

type jobTaskPartInfo struct {
	videoID int64
	title   string
}

func normalizeJobTaskStatuses(statuses []string) []string {
	allowed := map[string]struct{}{
		queue.JobStatusPending: {}, queue.JobStatusRunning: {}, queue.JobStatusDone: {},
		queue.JobStatusFailed: {}, queue.JobStatusCancelled: {},
	}
	seen := map[string]struct{}{}
	out := make([]string, 0, len(statuses))
	for _, raw := range statuses {
		for _, part := range strings.Split(raw, ",") {
			st := strings.ToLower(strings.TrimSpace(part))
			if st == "" || st == "all" {
				continue
			}
			if _, ok := allowed[st]; !ok {
				continue
			}
			if _, ok := seen[st]; ok {
				continue
			}
			seen[st] = struct{}{}
			out = append(out, st)
		}
	}
	return out
}

func decodeJobTaskPayload(text string) (map[string]any, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, false
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var payload map[string]any
	if err := dec.Decode(&payload); err != nil || payload == nil {
		return nil, false
	}
	return payload, true
}

func stringPtrNonEmpty(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	v := s
	return &v
}

func int64Ptr(v int64) *int64 {
	if v == 0 {
		return nil
	}
	return &v
}

type jobTaskRaw struct {
	item       JobTaskItem
	payload    map[string]any
	partID     int64
	payloadVID int64
}

// ListJobTasks 分页返回指定分类的 go_jobs 任务（含视频/分P摘要与状态统计）。
func (s *DownloadQueueService) ListJobTasks(ctx context.Context, category string, statuses []string, page, perPage int) (*JobTaskListResponse, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("service: 下载队列数据库未初始化")
	}
	category = strings.ToLower(strings.TrimSpace(category))
	jobTypes, ok := JobTaskCategoryTypes(category)
	if !ok {
		return nil, ErrUnknownJobTaskCategory
	}
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 30
	}
	if perPage > 100 {
		perPage = 100
	}
	statuses = normalizeJobTaskStatuses(statuses)

	typeArgs := make([]any, 0, len(jobTypes))
	for _, jt := range jobTypes {
		typeArgs = append(typeArgs, jt)
	}
	baseWhere := `job_type IN (` + jobTaskPlaceholders(len(jobTypes)) + `)`
	where := baseWhere
	args := append([]any(nil), typeArgs...)
	if len(statuses) > 0 {
		where += ` AND status IN (` + jobTaskPlaceholders(len(statuses)) + `)`
		for _, st := range statuses {
			args = append(args, st)
		}
	}

	// 状态统计与 total 由同一条 GROUP BY 查询推导（原实现额外执行一次 COUNT(*) 全表/索引扫描）。
	stat := JobTaskStat{}
	statRows, err := s.db.MainRead().QueryContext(ctx,
		`SELECT status, COUNT(*) FROM go_jobs WHERE `+baseWhere+` GROUP BY status`, typeArgs...)
	if err != nil {
		return nil, err
	}
	statusFilter := make(map[string]struct{}, len(statuses))
	for _, st := range statuses {
		statusFilter[st] = struct{}{}
	}
	var allTotal, filteredTotal int64
	for statRows.Next() {
		var status string
		var count int64
		if err := statRows.Scan(&status, &count); err != nil {
			_ = statRows.Close()
			return nil, err
		}
		allTotal += count
		if _, ok := statusFilter[status]; ok {
			filteredTotal += count
		}
		switch status {
		case queue.JobStatusPending:
			stat.Pending = count
		case queue.JobStatusRunning:
			stat.Running = count
		case queue.JobStatusDone:
			stat.Done = count
		case queue.JobStatusFailed:
			stat.Failed = count
		case queue.JobStatusCancelled:
			stat.Cancelled = count
		}
	}
	if err := statRows.Err(); err != nil {
		_ = statRows.Close()
		return nil, err
	}
	_ = statRows.Close()

	total := allTotal
	if len(statusFilter) > 0 {
		total = filteredTotal
	}

	offset := (page - 1) * perPage
	queryArgs := append(append([]any(nil), args...), perPage, offset)
	rows, err := s.db.MainRead().QueryContext(ctx,
		`SELECT id, job_type, status, attempts, max_attempts, COALESCE(last_error, ''), run_at, created_at, updated_at, payload
		 FROM go_jobs WHERE `+where+`
		 ORDER BY CASE status WHEN 'running' THEN 0 WHEN 'pending' THEN 1 ELSE 2 END, id DESC
		 LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	raws := make([]jobTaskRaw, 0, perPage)
	for rows.Next() {
		var (
			item                   JobTaskItem
			lastError              string
			runAt, created, update string
			payloadText            string
		)
		if err := rows.Scan(&item.ID, &item.JobType, &item.Status, &item.Attempts, &item.MaxAttempts,
			&lastError, &runAt, &created, &update, &payloadText); err != nil {
			return nil, err
		}
		item.Category = category
		item.ErrorMsg = stringPtrNonEmpty(lastError)
		item.RunAt = stringPtrNonEmpty(runAt)
		item.CreatedAt = stringPtrNonEmpty(created)
		item.UpdatedAt = stringPtrNonEmpty(update)
		payload := map[string]any{}
		if decoded, ok := decodeJobTaskPayload(payloadText); ok {
			payload = decoded
		}
		raw := jobTaskRaw{item: item, payload: payload}
		raw.payloadVID = jobTaskPayloadInt(payload, "video_id")
		raw.partID = jobTaskPayloadInt(payload, "video_part_id")
		if raw.partID > 0 {
			item.VideoPartID = int64Ptr(raw.partID)
			raw.item.VideoPartID = item.VideoPartID
		}
		if category == "cover" && raw.payloadVID == 0 {
			modelID := jobTaskPayloadInt(payload, "model_id", "modelId")
			modelType := jobTaskPayloadString(payload, "model_type", "modelType", "type")
			mt := strings.ToLower(strings.TrimSpace(modelType))
			if mt == "video" || mt == "app\\models\\video" {
				raw.payloadVID = modelID
			} else {
				raw.item.Target = jobTaskCoverTarget(modelType, modelID)
			}
		}
		raws = append(raws, raw)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	list, err := s.hydrateJobTaskItems(ctx, category, raws)
	if err != nil {
		return nil, err
	}
	return &JobTaskListResponse{List: list, Total: total, Stat: stat}, nil
}

func (s *DownloadQueueService) hydrateJobTaskItems(ctx context.Context, category string, raws []jobTaskRaw) ([]JobTaskItem, error) {
	seenPart := map[int64]struct{}{}
	seenVideo := map[int64]struct{}{}
	partIDs := make([]int64, 0, len(raws))
	videoIDs := make([]int64, 0, len(raws))
	addVideo := func(id int64) {
		if id <= 0 {
			return
		}
		if _, ok := seenVideo[id]; ok {
			return
		}
		seenVideo[id] = struct{}{}
		videoIDs = append(videoIDs, id)
	}
	for _, raw := range raws {
		if raw.partID > 0 {
			if _, ok := seenPart[raw.partID]; !ok {
				seenPart[raw.partID] = struct{}{}
				partIDs = append(partIDs, raw.partID)
			}
		}
		addVideo(raw.payloadVID)
	}

	parts := map[int64]jobTaskPartInfo{}
	if len(partIDs) > 0 {
		args := make([]any, len(partIDs))
		for i, id := range partIDs {
			args[i] = id
		}
		rows, err := s.db.MainRead().QueryContext(ctx,
			`SELECT id, video_id, COALESCE(part, ''), page FROM video_parts WHERE id IN (`+jobTaskPlaceholders(len(partIDs))+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id, vid int64
			var title string
			var pageNum int
			if err := rows.Scan(&id, &vid, &title, &pageNum); err != nil {
				rows.Close()
				return nil, err
			}
			if strings.TrimSpace(title) == "" {
				title = fmt.Sprintf("P%d", pageNum)
			}
			parts[id] = jobTaskPartInfo{videoID: vid, title: title}
			addVideo(vid)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}

	type jobTaskVideoInfo struct {
		title string
		bvid  string
	}
	videos := map[int64]jobTaskVideoInfo{}
	if len(videoIDs) > 0 {
		args := make([]any, len(videoIDs))
		for i, id := range videoIDs {
			args[i] = id
		}
		rows, err := s.db.MainRead().QueryContext(ctx,
			`SELECT id, title, COALESCE(bvid, '') FROM videos WHERE id IN (`+jobTaskPlaceholders(len(videoIDs))+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var title, bvid string
			if err := rows.Scan(&id, &title, &bvid); err != nil {
				rows.Close()
				return nil, err
			}
			videos[id] = jobTaskVideoInfo{title: title, bvid: bvid}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}

	covers := map[int64]storage.CoverRecord{}
	if len(videoIDs) > 0 && s.videoRepo != nil {
		var err error
		covers, err = s.videoRepo.GetCoversByCoverableIDs(ctx, storage.CoverableTypeVideo, videoIDs)
		if err != nil {
			return nil, err
		}
	}

	list := make([]JobTaskItem, 0, len(raws))
	for _, raw := range raws {
		item := raw.item
		item.Category = category
		videoID := raw.payloadVID
		if raw.partID > 0 {
			if p, ok := parts[raw.partID]; ok {
				videoID = p.videoID
				title := p.title
				item.PartTitle = &title
			}
		}
		if videoID > 0 {
			item.VideoID = int64Ptr(videoID)
			if v, ok := videos[videoID]; ok {
				if v.title != "" {
					title := v.title
					item.VideoTitle = &title
				}
				if v.bvid != "" {
					bvid := v.bvid
					item.VideoBvid = &bvid
				}
			}
			if cover, ok := covers[videoID]; ok {
				item.VideoCover = s.buildCoverJSON(cover)
			}
		}
		list = append(list, item)
	}
	return list, nil
}
