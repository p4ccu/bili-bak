// 评论与弹幕模块 HTTP 处理器（docs/refactor/api/03_comments_danmaku.md）。
// 导出 RegisterCommentDanmakuRoutes(r chi.Router) 供主路由统一挂载；依赖通过
// SetCommentDanmakuDeps 注入（同时注册不带 /api 前缀与带 /api 前缀两种形态，
// 兼容挂载在 /api 子路由或直接挂在根路由器两种方式）。
package api

import (
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/p4ccu/bili-bak/internal/config"
	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/service"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// CommentDanmakuDeps 是评论与弹幕模块的依赖集合。
type CommentDanmakuDeps struct {
	DB     *storage.DBManager
	Config *config.Config
	Logger *logger.Logger
	Now    func() time.Time
}

// CommentDanmakuHandler 处理评论与弹幕模块 7 条路由。
type CommentDanmakuHandler struct {
	provider func() (CommentDanmakuDeps, bool)
}

var (
	defaultCommentDanmakuMu   sync.RWMutex
	defaultCommentDanmakuDeps *CommentDanmakuDeps
)

// SetCommentDanmakuDeps 注入默认依赖（供 RegisterCommentDanmakuRoutes 使用，可在挂载前后调用）。
func SetCommentDanmakuDeps(deps CommentDanmakuDeps) {
	defaultCommentDanmakuMu.Lock()
	d := deps
	defaultCommentDanmakuDeps = &d
	defaultCommentDanmakuMu.Unlock()
}

func getDefaultCommentDanmakuDeps() (CommentDanmakuDeps, bool) {
	defaultCommentDanmakuMu.RLock()
	d := defaultCommentDanmakuDeps
	defaultCommentDanmakuMu.RUnlock()
	if d == nil || d.DB == nil {
		return CommentDanmakuDeps{}, false
	}
	return *d, true
}

// NewCommentDanmakuHandler 用显式依赖构造处理器（测试/嵌入式使用）。
func NewCommentDanmakuHandler(deps CommentDanmakuDeps) *CommentDanmakuHandler {
	return &CommentDanmakuHandler{
		provider: func() (CommentDanmakuDeps, bool) {
			return deps, deps.DB != nil
		},
	}
}

// RegisterCommentDanmakuRoutes 挂载本模块 7 条路由；依赖由 SetCommentDanmakuDeps 注入。
func RegisterCommentDanmakuRoutes(r chi.Router) {
	(&CommentDanmakuHandler{provider: getDefaultCommentDanmakuDeps}).Register(r)
}

// Register 注册 7 条路由（同时注册 `/{path}` 与 `/api/{path}` 两种形态）。
func (h *CommentDanmakuHandler) Register(r chi.Router) {
	for _, prefix := range []string{"", "/api"} {
		r.Get(prefix+"/videos/{id}/comments", h.VideoComments)
		r.Get(prefix+"/comments/{rootId}/replies", h.CommentReplies)
		r.Get(prefix+"/danmaku", h.Danmaku)
		r.Post(prefix+"/videos/{id}/danmaku/refresh", h.RefreshDanmaku)
		r.Post(prefix+"/videos/{id}/update-danmaku", h.UpdateDanmaku)
		r.Post(prefix+"/videos/{id}/update-comments", h.UpdateComments)
		r.Post(prefix+"/videos/{id}/update-stats", h.UpdateStats)
	}
}

// resolve 按当前依赖构造请求级服务与子路径前缀；依赖缺失返回 ok=false（响应 500）。
func (h *CommentDanmakuHandler) resolve() (svc *service.CommentDanmakuService, basePath string, deps CommentDanmakuDeps, ok bool) {
	if h == nil || h.provider == nil {
		return nil, "", CommentDanmakuDeps{}, false
	}
	deps, ok = h.provider()
	if !ok || deps.DB == nil {
		return nil, "", CommentDanmakuDeps{}, false
	}
	danmakuPath := ""
	if deps.Config != nil {
		danmakuPath = deps.Config.DanmakuPath
		basePath = deps.Config.BasePath()
	}
	svc = service.NewCommentDanmakuService(service.CommentDanmakuOptions{
		DB:          deps.DB,
		DanmakuPath: danmakuPath,
		Logger:      deps.Logger,
		Now:         deps.Now,
	})
	return svc, basePath, deps, true
}

func (h *CommentDanmakuHandler) logError(deps CommentDanmakuDeps, msg string, args ...any) {
	if deps.Logger != nil {
		deps.Logger.Error(msg, args...)
	}
}

// writeCommentDanmakuServerError 写出 Laravel 通用 500 JSON：{"message":"Server Error"}。
func writeCommentDanmakuServerError(w http.ResponseWriter) {
	_ = WriteJSON(w, http.StatusInternalServerError, map[string]string{"message": "Server Error"})
}

func firstCSV(v string) string {
	if v == "" {
		return ""
	}
	if i := strings.IndexByte(v, ','); i >= 0 {
		v = v[:i]
	}
	return strings.TrimSpace(v)
}

// requestRootURL 复刻 Laravel request->root()（如 http://localhost）：
// TLS 连接用 https；否则 X-Forwarded-Proto；主机取 Host 头（缺失回落 X-Forwarded-Host/localhost）。
func requestRootURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if proto := firstCSV(r.Header.Get("X-Forwarded-Proto")); proto != "" {
		scheme = strings.ToLower(proto)
	}
	host := strings.TrimSpace(r.Host)
	if host == "" {
		host = firstCSV(r.Header.Get("X-Forwarded-Host"))
	}
	if host == "" {
		host = "localhost"
	}
	return scheme + "://" + host
}

// requestBaseURL 复刻 Laravel request->url()：不带 query 的绝对 URL（如 http://localhost/api/videos/42/comments）。
func requestBaseURL(r *http.Request) string {
	path := r.URL.Path
	if path == "" {
		path = "/"
	}
	return requestRootURL(r) + path
}

func commentAssetContext(r *http.Request, basePath string) service.AssetContext {
	return service.AssetContext{Root: requestRootURL(r), BasePath: basePath}
}

// parsePaginatorPerPage 复刻 `paginate($request->input('per_page', default))` 的可观测行为：
//   - 缺省 → default；非数字/负数 → 错误（对齐 Laravel 抛异常 → HTTP 500）；
//   - 0 → 回落模型默认 15。
func parsePaginatorPerPage(r *http.Request, def int) (int, error) {
	q := r.URL.Query()
	if !q.Has("per_page") {
		return def, nil
	}
	raw := strings.TrimSpace(q.Get("per_page"))
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, err
	}
	if n < 0 {
		return 0, strconv.ErrRange
	}
	if n == 0 {
		return 15, nil
	}
	return n, nil
}

// parsePaginatorPage 复刻 Laravel PaginationState：仅合法正整数采用，否则回落 1。
func parsePaginatorPage(r *http.Request) int {
	raw := strings.TrimSpace(r.URL.Query().Get("page"))
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 1
	}
	return n
}

// settingReadOnlyEnabled 复刻 config('services.bilibili.setting_read_only') = (bool) env('BILIBILI_SETTING_READ_ONLY')。
func settingReadOnlyEnabled() bool {
	v, ok := os.LookupEnv("BILIBILI_SETTING_READ_ONLY")
	if !ok {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "0", "false", "(false)", "null", "empty":
		return false
	default:
		return true
	}
}

// danmakuEnvelope 是 GET /api/danmaku 的固定响应壳：成功 {"code":0,"data":[...]}，
// 缺 id {"code":1,"message":"CID 参数不能为空","data":[]}。
type danmakuEnvelope struct {
	Code    int                        `json:"code"`
	Message string                     `json:"message,omitempty"`
	Data    []service.ConvertedDanmaku `json:"data"`
}

// refreshDanmakuResponse 是 POST /api/videos/{id}/danmaku/refresh 的业务信封。
type refreshDanmakuResponse struct {
	Code        int    `json:"code"`
	Message     string `json:"message"`
	PartsQueued int    `json:"parts_queued"`
}

// codeMessageResponse 是 update-danmaku / update-comments / update-stats 的固定业务信封（HTTP 恒 200）。
type codeMessageResponse struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// VideoComments 处理 GET /api/videos/{id}/comments（Laravel LengthAwarePaginator 外壳）。
func (h *CommentDanmakuHandler) VideoComments(w http.ResponseWriter, r *http.Request) {
	svc, basePath, deps, ok := h.resolve()
	if !ok {
		writeCommentDanmakuServerError(w)
		return
	}
	perPage, err := parsePaginatorPerPage(r, 20)
	if err != nil {
		writeCommentDanmakuServerError(w)
		return
	}
	page := parsePaginatorPage(r)
	result, err := svc.ListVideoComments(r.Context(), chi.URLParam(r, "id"), page, perPage, commentAssetContext(r, basePath))
	if err != nil {
		h.logError(deps, "查询主评论失败", "error", err)
		writeCommentDanmakuServerError(w)
		return
	}
	paginator := NewLengthAwarePaginator(result.Items, int(result.Total), perPage, page, requestBaseURL(r))
	_ = WriteJSON(w, http.StatusOK, paginator)
}

// CommentReplies 处理 GET /api/comments/{rootId}/replies（楼中楼分页，无 replies_count/replies）。
func (h *CommentDanmakuHandler) CommentReplies(w http.ResponseWriter, r *http.Request) {
	svc, basePath, deps, ok := h.resolve()
	if !ok {
		writeCommentDanmakuServerError(w)
		return
	}
	perPage, err := parsePaginatorPerPage(r, 10)
	if err != nil {
		writeCommentDanmakuServerError(w)
		return
	}
	page := parsePaginatorPage(r)
	result, err := svc.ListCommentReplies(r.Context(), chi.URLParam(r, "rootId"), page, perPage, commentAssetContext(r, basePath))
	if err != nil {
		h.logError(deps, "查询楼中楼失败", "error", err)
		writeCommentDanmakuServerError(w)
		return
	}
	paginator := NewLengthAwarePaginator(result.Items, int(result.Total), perPage, page, requestBaseURL(r))
	_ = WriteJSON(w, http.StatusOK, paginator)
}

// Danmaku 处理 GET /api/danmaku?id={cid}：文件优先 + legacy 兜底合并去重 + ETag/304/Cache-Control。
func (h *CommentDanmakuHandler) Danmaku(w http.ResponseWriter, r *http.Request) {
	svc, _, deps, ok := h.resolve()
	if !ok {
		writeCommentDanmakuServerError(w)
		return
	}
	cid := r.URL.Query().Get("id")
	// PHP `if (! $cid)`：缺失、""、"0" 均视为缺失（HTTP 200 code=1，不带 ETag/Cache-Control）。
	if cid == "" || cid == "0" {
		_ = WriteJSON(w, http.StatusOK, danmakuEnvelope{
			Code:    1,
			Message: "CID 参数不能为空",
			Data:    []service.ConvertedDanmaku{},
		})
		return
	}
	data, etagHex, err := svc.GetConvertedDanmaku(r.Context(), cid)
	if err != nil {
		h.logError(deps, "读取弹幕失败", "cid", cid, "error", err)
		writeCommentDanmakuServerError(w)
		return
	}
	if data == nil {
		data = []service.ConvertedDanmaku{}
	}
	quoted := `"` + etagHex + `"`
	w.Header().Set("ETag", quoted)
	w.Header().Set("Cache-Control", "max-age=60, public")
	if r.Header.Get("If-None-Match") == quoted {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_ = WriteJSON(w, http.StatusOK, danmakuEnvelope{Code: 0, Data: data})
}

// RefreshDanmaku 处理 POST /api/videos/{id}/danmaku/refresh：
// 只读开关 403 → `{id}` 非整数 500（PHP int 类型强转 TypeError）→ 视频不存在 404 →
// 音频/无分 P 200 code=1 → 按分 P 延迟入队 slow 队列 200 code=0。
func (h *CommentDanmakuHandler) RefreshDanmaku(w http.ResponseWriter, r *http.Request) {
	svc, _, deps, ok := h.resolve()
	if !ok {
		writeCommentDanmakuServerError(w)
		return
	}
	if settingReadOnlyEnabled() {
		_ = WriteJSON(w, http.StatusForbidden, map[string]string{"message": ""})
		return
	}
	id, err := strconv.Atoi(strings.TrimSpace(chi.URLParam(r, "id")))
	if err != nil {
		writeCommentDanmakuServerError(w)
		return
	}
	outcome, queued, err := svc.QueueDanmakuRefresh(r.Context(), strconv.Itoa(id))
	if err != nil {
		h.logError(deps, "弹幕刷新任务投递失败", "video_id", id, "error", err)
		writeCommentDanmakuServerError(w)
		return
	}
	switch outcome {
	case service.RefreshVideoNotFound:
		_ = WriteJSON(w, http.StatusNotFound, map[string]string{"message": ""})
	case service.RefreshAudioUnsupported:
		_ = WriteJSON(w, http.StatusOK, refreshDanmakuResponse{
			Code:        1,
			Message:     "音频稿件不支持分 P 弹幕同步",
			PartsQueued: 0,
		})
	case service.RefreshNoParts:
		_ = WriteJSON(w, http.StatusOK, refreshDanmakuResponse{
			Code:        1,
			Message:     "暂无可更新的分 P",
			PartsQueued: 0,
		})
	case service.RefreshQueued:
		_ = WriteJSON(w, http.StatusOK, refreshDanmakuResponse{
			Code:        0,
			Message:     "弹幕更新任务已加入队列",
			PartsQueued: queued,
		})
	default:
		writeCommentDanmakuServerError(w)
	}
}

// UpdateDanmaku 处理 POST /api/videos/{id}/update-danmaku（不检查只读开关，HTTP 恒 200）。
func (h *CommentDanmakuHandler) UpdateDanmaku(w http.ResponseWriter, r *http.Request) {
	svc, _, deps, ok := h.resolve()
	if !ok {
		writeCommentDanmakuServerError(w)
		return
	}
	found, err := svc.QueueDanmakuUpdate(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		h.logError(deps, "弹幕更新任务投递失败", "error", err)
		_ = WriteJSON(w, http.StatusOK, codeMessageResponse{
			Code:    500,
			Message: "任务投递失败: " + err.Error(),
		})
		return
	}
	if !found {
		_ = WriteJSON(w, http.StatusOK, codeMessageResponse{Code: 404, Message: "Video not found"})
		return
	}
	_ = WriteJSON(w, http.StatusOK, codeMessageResponse{Code: 0, Message: "弹幕更新任务已优先插队执行"})
}

// UpdateComments 处理 POST /api/videos/{id}/update-comments（不检查只读开关，HTTP 恒 200）。
// 红线：仅入队 download_comments，不更新 videos.comments_updated_at。
func (h *CommentDanmakuHandler) UpdateComments(w http.ResponseWriter, r *http.Request) {
	svc, _, deps, ok := h.resolve()
	if !ok {
		writeCommentDanmakuServerError(w)
		return
	}
	found, err := svc.QueueCommentsUpdate(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		h.logError(deps, "评论更新任务投递失败", "error", err)
		_ = WriteJSON(w, http.StatusOK, codeMessageResponse{
			Code:    500,
			Message: "任务投递失败: " + err.Error(),
		})
		return
	}
	if !found {
		_ = WriteJSON(w, http.StatusOK, codeMessageResponse{Code: 404, Message: "Video not found"})
		return
	}
	_ = WriteJSON(w, http.StatusOK, codeMessageResponse{Code: 0, Message: "评论更新任务已优先插队执行"})
}

// UpdateStats 处理 POST /api/videos/{id}/update-stats（不检查只读开关，HTTP 恒 200）。
func (h *CommentDanmakuHandler) UpdateStats(w http.ResponseWriter, r *http.Request) {
	svc, _, deps, ok := h.resolve()
	if !ok {
		writeCommentDanmakuServerError(w)
		return
	}
	found, err := svc.QueueVideoStatsUpdate(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		h.logError(deps, "数据更新任务投递失败", "error", err)
		_ = WriteJSON(w, http.StatusOK, codeMessageResponse{
			Code:    500,
			Message: "任务投递失败: " + err.Error(),
		})
		return
	}
	if !found {
		_ = WriteJSON(w, http.StatusOK, codeMessageResponse{Code: 404, Message: "Video not found"})
		return
	}
	_ = WriteJSON(w, http.StatusOK, codeMessageResponse{Code: 0, Message: "数据更新任务已优先插队执行"})
}
