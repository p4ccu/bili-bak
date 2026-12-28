package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/p4ccu/bili-bak/internal/config"
	"github.com/p4ccu/bili-bak/internal/service"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// VideoHandler 实现视频与媒体模块的 5 条核心 API（Phase 2 切片 2）。
type VideoHandler struct {
	svc *service.VideoService
}

// NewVideoHandler 构造处理器；svc 为 nil 时所有端点回 500（用于懒初始化失败兜底）。
func NewVideoHandler(svc *service.VideoService) *VideoHandler {
	return &VideoHandler{svc: svc}
}

// Register 将 6 条端点注册到给定 chi.Router（路径含 /api 前缀）：
//   - GET    /api/videos
//   - GET    /api/videos/{id}
//   - DELETE /api/videos/{id}
//   - GET    /api/videos/{id}/tags
//   - GET    /api/progress
//   - GET    /api/progress/downloads
//   - GET    /api/progress/playlist
func (h *VideoHandler) Register(r chi.Router) {
	r.Get("/api/videos", h.list)
	r.Get("/api/videos/{id}", h.show)
	r.Delete("/api/videos/{id}", h.destroy)
	r.Get("/api/videos/{id}/tags", h.tags)
	r.Get("/api/progress", h.progress)
	r.Get("/api/progress/downloads", h.progressDownloads)
	r.Get("/api/progress/playlist", h.progressPlaylist)
}

// RegisterVideoRoutes 导出给主分支统一挂载：按默认配置（环境变量）懒初始化依赖。
func RegisterVideoRoutes(r chi.Router) {
	NewVideoHandler(defaultVideoService()).Register(r)
}

var defaultVideoSvcOnce sync.Once

func defaultVideoService() *service.VideoService {
	var svc *service.VideoService
	defaultVideoSvcOnce.Do(func() {
		cfg, err := config.Load()
		if err != nil {
			return
		}
		if loc, err := time.LoadLocation(cfg.AppTimezone); err == nil {
			storage.SetDefaultLocation(loc)
		}
		db, err := storage.NewDBManager(storage.DBConfig{
			MainPath:     cfg.DBPath,
			CommentsPath: cfg.CommentsDBPath,
			MarkerPath:   cfg.CommentsDBMarker,
		})
		if err != nil {
			return
		}
		svc = service.NewVideoService(service.VideoServiceDeps{
			DB:                db,
			StoragePublicPath: cfg.StoragePublicPath,
			DanmakuPath:       cfg.DanmakuPath,
			BasePath:          cfg.BasePath(),
			ReadOnly:          settingReadOnlyEnabled(),
		})
	})
	return svc
}

// list 处理 GET /api/videos。
func (h *VideoHandler) list(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.svc == nil {
		writeServerError(w)
		return
	}
	params, verr := parseListVideosParams(r.URL.Query())
	if verr != nil {
		writeValidationError(w, verr)
		return
	}
	res, err := h.svc.ListVideos(r.Context(), params)
	if err != nil {
		writeServerError(w)
		return
	}
	if res.List == nil {
		res.List = make([]service.VideoJSON, 0)
	}
	_ = WriteJSON(w, http.StatusOK, res)
}

// show 处理 GET /api/videos/{id}：非数字 → 500（对齐 PHP TypeError）；缺失 → 404。
func (h *VideoHandler) show(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.svc == nil {
		writeServerError(w)
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeServerError(w)
		return
	}
	detail, err := h.svc.GetVideoDetail(r.Context(), id)
	if errors.Is(err, service.ErrVideoNotFound) {
		writeAbortJSON(w, http.StatusNotFound)
		return
	}
	if err != nil {
		writeServerError(w)
		return
	}
	_ = WriteJSON(w, http.StatusOK, detail)
}

// tags 处理 GET /api/videos/{id}/tags：不存在/非法 id → HTTP 200 {code:404,message}。
func (h *VideoHandler) tags(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.svc == nil {
		writeServerError(w)
		return
	}
	notFound := func() {
		_ = WriteJSON(w, http.StatusOK, tagsNotFoundResponse{Code: 404, Message: "Video not found"})
	}
	id, err := strconv.ParseInt(strings.TrimSpace(chi.URLParam(r, "id")), 10, 64)
	if err != nil {
		notFound()
		return
	}
	found, tags, err := h.svc.VideoTags(r.Context(), id)
	if err != nil {
		writeServerError(w)
		return
	}
	if !found {
		notFound()
		return
	}
	if len(tags) == 0 {
		tags = json.RawMessage("[]")
	}
	_ = WriteJSON(w, http.StatusOK, tagsSuccessResponse{Code: 0, Data: tags})
}

// progress 处理 GET /api/progress（不带 limit → 全量；带 limit → 分块）。
func (h *VideoHandler) progress(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.svc == nil {
		writeServerError(w)
		return
	}
	q := r.URL.Query()
	limitRaw, limitPresent := firstQueryValue(q, "limit")
	chunk := limitPresent && limitRaw != ""
	offset := 0
	limit := 0
	if chunk {
		limit = clampProgressLimit(phpAtoi(limitRaw))
	}
	if offRaw, ok := firstQueryValue(q, "offset"); ok && offRaw != "" {
		offset = phpAtoi(offRaw)
		if offset < 0 {
			offset = 0
		}
	}
	res, err := h.svc.Progress(r.Context(), chunk, offset, limit)
	if err != nil {
		writeServerError(w)
		return
	}
	if res.Data == nil {
		res.Data = make([]service.ProgressVideoJSON, 0)
	}
	if chunk {
		_ = WriteJSON(w, http.StatusOK, service.ProgressChunkResponse{
			Data: res.Data, Stat: res.Stat, Offset: res.Offset, Limit: res.Limit, Total: res.Total, HasMore: res.HasMore,
		})
		return
	}
	_ = WriteJSON(w, http.StatusOK, service.ProgressFullResponse{Data: res.Data, Stat: res.Stat})
}

// progressDownloads 处理 GET /api/progress/downloads：返回当前 pending/running 下载及实时进度/速度。
func (h *VideoHandler) progressDownloads(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.svc == nil {
		writeServerError(w)
		return
	}
	res, err := h.svc.ActiveDownloads(r.Context())
	if err != nil {
		writeServerError(w)
		return
	}
	if res.List == nil {
		res.List = make([]service.ProgressDownloadItem, 0)
	}
	_ = WriteJSON(w, http.StatusOK, res)
}

// progressPlaylist 处理 GET /api/progress/playlist：进度页连播清单（按最近下载时间倒序）。
func (h *VideoHandler) progressPlaylist(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.svc == nil {
		writeServerError(w)
		return
	}
	list, err := h.svc.ProgressPlaylist(r.Context())
	if err != nil {
		writeServerError(w)
		return
	}
	if list == nil {
		list = make([]service.LightweightVideo, 0)
	}
	_ = WriteJSON(w, http.StatusOK, list)
}

// deleteVideoOptions 是 DELETE /api/videos/{id} 的已校验 body。
type deleteVideoOptions struct {
	extendIDs []int64
	permanent bool
	requeue   bool
}

type deleteSuccessResponse struct {
	Code       int     `json:"code"`
	Message    string  `json:"message"`
	DeletedIDs []int64 `json:"deleted_ids"`
}

type deleteFailureResponse struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type tagsSuccessResponse struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
}

type tagsNotFoundResponse struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// destroy 处理 DELETE /api/videos/{id}（单删/批量）。
func (h *VideoHandler) destroy(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.svc == nil {
		writeServerError(w)
		return
	}
	if h.svc.ReadOnly() {
		writeAbortJSON(w, http.StatusForbidden)
		return
	}
	opts, verr := parseDeleteVideoOptions(r)
	if verr != nil {
		writeValidationError(w, verr)
		return
	}
	ids := make([]int64, 0, 1+len(opts.extendIDs))
	ids = append(ids, phpIntval(chi.URLParam(r, "id")))
	ids = append(ids, opts.extendIDs...)

	deleted, err := h.svc.DeleteVideos(r.Context(), ids, opts.permanent, opts.requeue)
	if err != nil {
		writeServerError(w)
		return
	}
	if len(deleted) == 0 {
		_ = WriteJSON(w, http.StatusOK, deleteFailureResponse{Code: 1, Message: "Video deletion failed"})
		return
	}
	_ = WriteJSON(w, http.StatusOK, deleteSuccessResponse{
		Code:       0,
		Message:    "Video deleted successfully",
		DeletedIDs: deleted,
	})
}

func parseDeleteVideoOptions(r *http.Request) (deleteVideoOptions, *validationErrorResponse) {
	opts := deleteVideoOptions{permanent: true, requeue: false}
	var raw map[string]json.RawMessage
	if err := DecodeJSONBody(r, &raw); err != nil {
		return opts, invalidBodyValidationError()
	}
	if raw == nil {
		return opts, nil
	}
	fe := newFieldErrors()

	if v, ok := raw["extend_ids"]; ok && !isJSONNull(v) {
		arr, err := decodeRawArray(v)
		if err != nil {
			fe.add("extend_ids", "The extend ids field must be an array.")
		} else {
			for i, elem := range arr {
				n, ok := decodeIntegerElem(elem)
				if !ok {
					key := fmt.Sprintf("extend_ids.%d", i)
					fe.add(key, fmt.Sprintf("The extend ids.%d field must be an integer.", i))
					continue
				}
				opts.extendIDs = append(opts.extendIDs, n)
			}
		}
	}
	if v, ok := raw["permanent"]; ok && !isJSONNull(v) {
		b, valid := decodeBooleanElem(v)
		if !valid {
			fe.add("permanent", "The permanent field must be true or false.")
		} else {
			opts.permanent = b
		}
	}
	if v, ok := raw["requeue"]; ok && !isJSONNull(v) {
		b, valid := decodeBooleanElem(v)
		if !valid {
			fe.add("requeue", "The requeue field must be true or false.")
		} else {
			opts.requeue = b
		}
	}
	if resp := fe.toResponse(); resp != nil {
		return opts, resp
	}
	return opts, nil
}

func invalidBodyValidationError() *validationErrorResponse {
	return &validationErrorResponse{
		Message: "The given data was invalid.",
		Errors:  map[string][]string{},
	}
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func decodeRawArray(raw json.RawMessage) ([]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, errors.New("not an array")
	}
	var arr []json.RawMessage
	if err := json.Unmarshal(trimmed, &arr); err != nil {
		return nil, err
	}
	return arr, nil
}

func decodeIntegerElem(raw json.RawMessage) (int64, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return 0, false
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return 0, false
		}
		s = strings.TrimSpace(s)
		if !isIntegerLiteral(s) {
			return 0, false
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return 0, false
		}
		return n, true
	}
	switch trimmed[0] {
	case 't', 'f', '{', '[', 'n':
		return 0, false
	}
	if n, err := strconv.ParseInt(string(trimmed), 10, 64); err == nil {
		return n, true
	}
	f, err := strconv.ParseFloat(string(trimmed), 64)
	if err != nil || f != math.Trunc(f) || f < -9223372036854775808.0 || f >= 9223372036854775808.0 {
		return 0, false
	}
	return int64(f), true
}

func decodeBooleanElem(raw json.RawMessage) (bool, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false, false
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return false, false
	}
	switch x := v.(type) {
	case bool:
		return x, true
	case json.Number:
		switch string(x) {
		case "0":
			return false, true
		case "1":
			return true, true
		}
		return false, false
	case string:
		switch x {
		case "0":
			return false, true
		case "1":
			return true, true
		}
		return false, false
	default:
		return false, false
	}
}

// validationErrorResponse 是 Laravel 校验失败（HTTP 422）响应体。
type validationErrorResponse struct {
	Message string              `json:"message"`
	Errors  map[string][]string `json:"errors"`
}

type fieldErrors struct {
	order []string
	msgs  map[string][]string
}

func newFieldErrors() *fieldErrors {
	return &fieldErrors{msgs: make(map[string][]string)}
}

func (f *fieldErrors) add(field, msg string) {
	if _, ok := f.msgs[field]; !ok {
		f.order = append(f.order, field)
	}
	f.msgs[field] = append(f.msgs[field], msg)
}

func (f *fieldErrors) toResponse() *validationErrorResponse {
	total := 0
	for _, ms := range f.msgs {
		total += len(ms)
	}
	if total == 0 {
		return nil
	}
	first := ""
	for _, field := range f.order {
		if len(f.msgs[field]) > 0 {
			first = f.msgs[field][0]
			break
		}
	}
	msg := first
	if total > 1 {
		msg = fmt.Sprintf("%s (and %d more errors)", first, total-1)
	}
	errsCopy := make(map[string][]string, len(f.msgs))
	for k, v := range f.msgs {
		errsCopy[k] = append([]string(nil), v...)
	}
	return &validationErrorResponse{Message: msg, Errors: errsCopy}
}

func parseListVideosParams(q url.Values) (service.ListVideosParams, *validationErrorResponse) {
	fe := newFieldErrors()
	p := service.ListVideosParams{Page: 1, PageSize: 30, Order: "desc"}

	if v, _, ok := validateStringParam(q, "query", "query", fe); ok {
		p.Query = v
	}
	if n, present, ok := validateIntParam(q, "page", "page", fe); ok && present {
		if n < 1 {
			fe.add("page", "The page field must be at least 1.")
		} else {
			p.Page = int(n)
		}
	}
	if n, present, ok := validateIntParam(q, "page_size", "page size", fe); ok && present {
		if n < 1 {
			fe.add("page_size", "The page size field must be at least 1.")
		} else {
			p.PageSize = int(n)
		}
	}
	if v, _, ok := validateStringParam(q, "status", "status", fe); ok {
		p.Status = v
	}
	if v, _, ok := validateStringParam(q, "downloaded", "downloaded", fe); ok {
		p.Downloaded = v
	}
	if v, _, ok := validateStringParam(q, "multi_part", "multi part", fe); ok {
		p.MultiPart = v
	}
	if n, present, ok := validateIntParam(q, "fav_id", "fav id", fe); ok && present {
		p.FavID = n
	}
	if v, present, ok := validateStringParam(q, "sort", "sort", fe); ok && present {
		switch v {
		case "view", "danmaku", "duration", "pubtime", "favtime":
			p.Sort = v
		default:
			fe.add("sort", "The selected sort is invalid.")
		}
	}
	if v, present, ok := validateStringParam(q, "order", "order", fe); ok && present {
		switch v {
		case "asc", "desc":
			p.Order = v
		default:
			fe.add("order", "The selected order is invalid.")
		}
	}
	if resp := fe.toResponse(); resp != nil {
		return service.ListVideosParams{}, resp
	}
	return p, nil
}

func firstQueryValue(q url.Values, key string) (string, bool) {
	vals, ok := q[key]
	if !ok || len(vals) == 0 {
		return "", false
	}
	return strings.TrimSpace(vals[0]), true
}

func queryHasMultiple(q url.Values, key string) bool {
	vals, ok := q[key]
	return ok && len(vals) > 1
}

func isArrayParam(q url.Values, key string) bool {
	if _, ok := q[key+"[]"]; ok {
		return true
	}
	prefix := key + "["
	for k := range q {
		if strings.HasPrefix(k, prefix) {
			return true
		}
	}
	return false
}

// validateStringParam 校验 nullable|string；空串按 ConvertEmptyStringsToNull 视作 null。
// 返回值依次为 (值, 是否非空 present, 是否通过校验)。
func validateStringParam(q url.Values, key, display string, fe *fieldErrors) (string, bool, bool) {
	if isArrayParam(q, key) || queryHasMultiple(q, key) {
		fe.add(key, fmt.Sprintf("The %s field must be a string.", display))
		return "", false, false
	}
	v, ok := firstQueryValue(q, key)
	if !ok || v == "" {
		return "", false, true
	}
	return v, true, true
}

// validateIntParam 校验 nullable|integer；返回 (值, 是否非空 present, 是否通过校验)。
func validateIntParam(q url.Values, key, display string, fe *fieldErrors) (int64, bool, bool) {
	if isArrayParam(q, key) || queryHasMultiple(q, key) {
		fe.add(key, fmt.Sprintf("The %s field must be an integer.", display))
		return 0, false, false
	}
	v, ok := firstQueryValue(q, key)
	if !ok || v == "" {
		return 0, false, true
	}
	if !isIntegerLiteral(v) {
		fe.add(key, fmt.Sprintf("The %s field must be an integer.", display))
		return 0, true, false
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		fe.add(key, fmt.Sprintf("The %s field must be an integer.", display))
		return 0, true, false
	}
	return n, true, true
}

func isIntegerLiteral(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	if s[0] == '+' || s[0] == '-' {
		i = 1
		if len(s) == 1 {
			return false
		}
	}
	for ; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func clampProgressLimit(n int) int {
	if n < 1 {
		return 1
	}
	if n > 5000 {
		return 5000
	}
	return n
}

// phpIntval 复刻 PHP intval(string)：跳过前导空白，解析可选符号与数字前缀（非法 → 0）。
func phpIntval(s string) int64 {
	s = strings.TrimLeft(s, " \t\n\r\v\f")
	if s == "" {
		return 0
	}
	sign := int64(1)
	switch s[0] {
	case '-':
		sign = -1
		s = s[1:]
	case '+':
		s = s[1:]
	}
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0
	}
	n, err := strconv.ParseInt(s[:end], 10, 64)
	if err != nil {
		if sign < 0 {
			return -9223372036854775807 - 1
		}
		return 9223372036854775807
	}
	return sign * n
}

func phpAtoi(s string) int {
	n := phpIntval(s)
	if strconv.IntSize == 32 {
		if n > 2147483647 {
			return 2147483647
		}
		if n < -2147483648 {
			return -2147483648
		}
	}
	return int(n)
}

func writeValidationError(w http.ResponseWriter, resp *validationErrorResponse) {
	if resp.Errors == nil {
		resp.Errors = map[string][]string{}
	}
	_ = WriteJSON(w, http.StatusUnprocessableEntity, resp)
}

// writeAbortJSON 复刻 Laravel abort(404/403) 在 APP_DEBUG=false 下的响应体：
// JSON_PRETTY_PRINT 4 空格缩进 {"message": ""}。
func writeAbortJSON(w http.ResponseWriter, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte("{\n    \"message\": \"\"\n}"))
}
