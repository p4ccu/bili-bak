package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/p4ccu/bili-bak/internal/config"
	"github.com/p4ccu/bili-bak/internal/service"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// FavSubHandlerDeps 是收藏夹与订阅处理器依赖。
type FavSubHandlerDeps struct {
	Service         *service.FavSubService
	SettingReadOnly bool
}

// FavSubHandler 实现收藏夹与订阅模块 10 条 API 的 HTTP 处理器。
type FavSubHandler struct {
	svc             *service.FavSubService
	settingReadOnly bool
	initErr         error
}

// NewFavSubHandler 构造处理器。
func NewFavSubHandler(deps FavSubHandlerDeps) *FavSubHandler {
	return &FavSubHandler{svc: deps.Service, settingReadOnly: deps.SettingReadOnly}
}

// RegisterRoutes 在给定 chi.Router 上挂载收藏夹与订阅 10 条路由（完整 /api/... 路径）。
func (h *FavSubHandler) RegisterRoutes(r chi.Router) {
	if r == nil {
		return
	}
	r.Get("/api/fav", h.handleListFav)
	r.Post("/api/fav/reorder", h.handleReorderFavs)
	r.Get("/api/fav/{fav}", h.handleFavDetail)
	r.Get("/api/fav/{id}/videos", h.handleFavVideos)
	r.Get("/api/subscription", h.handleListSubscriptions)
	r.Post("/api/subscription", h.handleCreateSubscription)
	r.Get("/api/subscription/{subscription}", h.handleSubscriptionDetail)
	r.Put("/api/subscription/{subscription}", h.handleUpdateSubscription)
	r.Patch("/api/subscription/{subscription}", h.handleUpdateSubscription)
	r.Delete("/api/subscription/{subscription}", h.handleDeleteSubscription)
}

// RegisterFavSubRoutes 是主分支统一挂载入口：按进程环境（DB_DATABASE 等）懒初始化依赖并挂载路由。
// 集成主分支亦可使用 service.NewFavSubService + api.NewFavSubHandler + h.RegisterRoutes 显式注入。
func RegisterFavSubRoutes(r chi.Router) {
	if r == nil {
		return
	}
	defaultFavSubHandler().RegisterRoutes(r)
}

var (
	defaultFavSubOnce sync.Once
	defaultFavSubInst *FavSubHandler
)

func defaultFavSubHandler() *FavSubHandler {
	defaultFavSubOnce.Do(func() {
		cfg, err := config.Load()
		if err != nil {
			defaultFavSubInst = &FavSubHandler{initErr: fmt.Errorf("加载配置失败: %w", err)}
			return
		}
		if loc, locErr := time.LoadLocation(cfg.AppTimezone); locErr == nil {
			storage.SetDefaultLocation(loc)
		}
		db, err := storage.NewDBManager(storage.DBConfig{
			MainPath:     cfg.DBPath,
			CommentsPath: cfg.CommentsDBPath,
			MarkerPath:   cfg.CommentsDBMarker,
		})
		if err != nil {
			defaultFavSubInst = &FavSubHandler{initErr: err}
			return
		}
		initCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := db.EnsureOperationalTables(initCtx); err != nil {
			_ = db.Close()
			defaultFavSubInst = &FavSubHandler{initErr: err}
			return
		}
		svc, err := service.NewFavSubService(service.FavSubServiceDeps{
			DB:                db,
			StoragePublicRoot: cfg.StoragePublicPath,
			BasePath:          cfg.BasePath(),
		})
		if err != nil {
			_ = db.Close()
			defaultFavSubInst = &FavSubHandler{initErr: err}
			return
		}
		defaultFavSubInst = NewFavSubHandler(FavSubHandlerDeps{
			Service:         svc,
			SettingReadOnly: settingReadOnlyFromEnv(),
		})
	})
	return defaultFavSubInst
}

// settingReadOnlyFromEnv 复刻 env('BILIBILI_SETTING_READ_ONLY', false) + PHP (bool) 语义。
func settingReadOnlyFromEnv() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("BILIBILI_SETTING_READ_ONLY"))) {
	case "", "0", "false", "(false)", "null", "empty":
		return false
	default:
		return true
	}
}

func (h *FavSubHandler) ready(w http.ResponseWriter) bool {
	if h == nil {
		WriteJSONError(w, http.StatusInternalServerError, "Server Error")
		return false
	}
	if h.initErr != nil {
		WriteJSONError(w, http.StatusInternalServerError, h.initErr.Error())
		return false
	}
	if h.svc == nil {
		WriteJSONError(w, http.StatusInternalServerError, "Server Error")
		return false
	}
	return true
}

func writeFavSubError(w http.ResponseWriter, err error) {
	msg := "Server Error"
	for _, known := range []error{
		service.ErrInvalidFavoriteURL,
		service.ErrInvalidSeasonsURL,
		service.ErrInvalidSeriesURL,
		service.ErrInvalidUpURL,
		service.ErrFavoriteFolderUnavailable,
		service.ErrFavoriteFetcherNotConfigured,
	} {
		if errors.Is(err, known) {
			msg = err.Error()
			break
		}
	}
	WriteJSONError(w, http.StatusInternalServerError, msg)
}

func (h *FavSubHandler) handleListFav(w http.ResponseWriter, r *http.Request) {
	if !h.ready(w) {
		return
	}
	items, err := h.svc.ListUnifiedFavs(r.Context())
	if err != nil {
		writeFavSubError(w, err)
		return
	}
	_ = WriteJSON(w, http.StatusOK, items)
}

func (h *FavSubHandler) handleFavDetail(w http.ResponseWriter, r *http.Request) {
	if !h.ready(w) {
		return
	}
	detail, err := h.svc.GetUnifiedFavDetail(r.Context(), chi.URLParam(r, "fav"))
	if err != nil {
		writeFavSubError(w, err)
		return
	}
	_ = WriteJSON(w, http.StatusOK, detail)
}

func (h *FavSubHandler) handleFavVideos(w http.ResponseWriter, r *http.Request) {
	if !h.ready(w) {
		return
	}
	videos, err := h.svc.ListFavVideos(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeFavSubError(w, err)
		return
	}
	_ = WriteJSON(w, http.StatusOK, videos)
}

func (h *FavSubHandler) handleReorderFavs(w http.ResponseWriter, r *http.Request) {
	if !h.ready(w) {
		return
	}
	ids, err := parseReorderIDs(r)
	if err != nil {
		writeFavSubError(w, err)
		return
	}
	if err := h.svc.ReorderFavs(r.Context(), ids); err != nil {
		writeFavSubError(w, err)
		return
	}
	_ = WriteJSON(w, http.StatusOK, map[string]any{"code": 0, "message": "success"})
}

// parseReorderIDs 解析 {ids: [...]}：缺失/非数组/非法 JSON 均静默视为空（保持 PHP 容错）。
func parseReorderIDs(r *http.Request) ([]int64, error) {
	var raw map[string]json.RawMessage
	err := DecodeJSONBody(r, &raw)
	if err != nil {
		if errors.Is(err, ErrInvalidJSON) {
			return nil, nil
		}
		return nil, err
	}
	idsRaw, ok := raw["ids"]
	if !ok {
		return nil, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(idsRaw, &items); err != nil {
		return nil, nil
	}
	ids := make([]int64, len(items))
	for i, item := range items {
		ids[i] = parseLooseInt(item)
	}
	return ids, nil
}

func parseLooseInt(raw json.RawMessage) int64 {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return 0
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return 0
		}
		return parseLooseIntString(s)
	}
	var n json.Number
	if err := json.Unmarshal(trimmed, &n); err == nil {
		if v, err := strconv.ParseInt(n.String(), 10, 64); err == nil {
			return v
		}
		if f, err := strconv.ParseFloat(n.String(), 64); err == nil {
			return int64(f)
		}
	}
	return 0
}

func parseLooseIntString(s string) int64 {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return 0
	}
	v, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil {
		return 0
	}
	return v
}

func (h *FavSubHandler) handleListSubscriptions(w http.ResponseWriter, r *http.Request) {
	if !h.ready(w) {
		return
	}
	items, err := h.svc.ListSubscriptions(r.Context())
	if err != nil {
		writeFavSubError(w, err)
		return
	}
	_ = WriteJSON(w, http.StatusOK, items)
}

func (h *FavSubHandler) handleCreateSubscription(w http.ResponseWriter, r *http.Request) {
	if h.settingReadOnly {
		WriteJSONError(w, http.StatusForbidden, "Forbidden")
		return
	}
	if !h.ready(w) {
		return
	}
	var raw map[string]json.RawMessage
	if err := DecodeJSONBody(r, &raw); err != nil && !errors.Is(err, ErrInvalidJSON) {
		writeFavSubError(w, err)
		return
	}
	subType := rawLooseString(raw["type"])
	rawURL := rawLooseString(raw["url"])
	if err := h.svc.CreateSubscription(r.Context(), subType, rawURL); err != nil {
		writeFavSubError(w, err)
		return
	}
	_ = WriteJSON(w, http.StatusOK, map[string]string{"message": "Subscription added successfully"})
}

func (h *FavSubHandler) handleSubscriptionDetail(w http.ResponseWriter, r *http.Request) {
	if !h.ready(w) {
		return
	}
	resp, found, err := h.svc.GetSubscriptionDetail(r.Context(), chi.URLParam(r, "subscription"))
	if err != nil {
		writeFavSubError(w, err)
		return
	}
	if !found {
		WriteJSONError(w, http.StatusNotFound, "Subscription not found")
		return
	}
	_ = WriteJSON(w, http.StatusOK, resp)
}

func (h *FavSubHandler) handleUpdateSubscription(w http.ResponseWriter, r *http.Request) {
	if h.settingReadOnly {
		WriteJSONError(w, http.StatusForbidden, "Forbidden")
		return
	}
	if !h.ready(w) {
		return
	}
	fields := make(map[string]json.RawMessage)
	if err := DecodeJSONBody(r, &fields); err != nil && !errors.Is(err, ErrInvalidJSON) {
		writeFavSubError(w, err)
		return
	}
	dto, found, err := h.svc.UpdateSubscription(r.Context(), chi.URLParam(r, "subscription"), fields)
	if err != nil {
		writeFavSubError(w, err)
		return
	}
	if !found {
		WriteJSONError(w, http.StatusNotFound, "Subscription not found")
		return
	}
	_ = WriteJSON(w, http.StatusOK, dto)
}

func (h *FavSubHandler) handleDeleteSubscription(w http.ResponseWriter, r *http.Request) {
	if h.settingReadOnly {
		WriteJSONError(w, http.StatusForbidden, "Forbidden")
		return
	}
	if !h.ready(w) {
		return
	}
	found, err := h.svc.DeleteSubscription(r.Context(), chi.URLParam(r, "subscription"))
	if err != nil {
		writeFavSubError(w, err)
		return
	}
	if !found {
		WriteJSONError(w, http.StatusNotFound, "Subscription not found")
		return
	}
	_ = WriteJSON(w, http.StatusOK, map[string]string{"message": "Subscription deleted successfully"})
}

// rawLooseString 提取 JSON 字符串或数字字面量；缺失/null/其他类型返回 ""（对齐 PHP 弱类型读取的常见行为）。
func rawLooseString(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return ""
		}
		return s
	}
	var n json.Number
	if err := json.Unmarshal(trimmed, &n); err == nil {
		return n.String()
	}
	return ""
}
