package api

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/p4ccu/bili-bak/internal/bilibili"
	"github.com/p4ccu/bili-bak/internal/config"
	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/service"
	"github.com/p4ccu/bili-bak/internal/storage"
	"github.com/p4ccu/bili-bak/web"
)

// RouterDeps 是 NewRouter 的依赖集合。
type RouterDeps struct {
	Cfg        *config.Config
	Logger     *logger.Logger
	Tickets    *TicketManager
	DB         *storage.DBManager // 主/评论库连接池（注入后 NewRouter 自动装配 49 条 API 路由）
	APIHandler http.Handler       // 可选外部 API 处理器；优先于 DB 自动装配
	AuthRoutes http.Handler       // 可选外部 Auth 处理器；优先于内置 8 条 Auth 路由
	WebsiteID  string             // 非空时注入 umami（调用方需已结合 usage_analytics_enabled == "on"）
	Context    context.Context    // 进程生命周期上下文（取消时中止后台扫盘等异步工作）
	Scheduler  SchedulerReloader  // 可选：POST /api/settings 修改 scheduled_tasks 后热重载
	Bilibili   *bilibili.Client
	BiliClient *bilibili.Client
	Bili       *bilibili.Client // 可选：Cookie 有效性校验真实客户端
	// SystemService 可选：外部（cmd/server）预构造的系统服务实例（含 CLI Registry / 生命周期上下文）。
	SystemService *service.SystemService
}

// NewRouter 组装 HTTP 路由骨架：
//   - GET/HEAD /up 健康检查；
//   - /storage/* 公开静态媒体（无鉴权，Range）；
//   - /auth 与 /auth/* 预留认证路由组（免门禁）；
//   - /api 与 /api/* 预留 API 路由组（受 EnsureSsoAuthenticated 门禁）；
//   - 其余 GET/HEAD 交给 web/embed.go 的 SPA 处理器，POST /{any} → 302 到同路径 GET。
func NewRouter(deps RouterDeps) http.Handler {
	if deps.Cfg == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "server misconfigured: nil config", http.StatusInternalServerError)
		})
	}

	cfg := deps.Cfg
	base := cfg.BasePath()
	tickets := deps.Tickets
	if tickets == nil {
		tickets = NewTicketManager(cfg.AppKey)
	}
	auth := NewAuth(cfg, tickets)

	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	r.Use(middleware.RealIP)
	if deps.Logger != nil {
		r.Use(requestLogMiddleware(deps.Logger))
	}
	if base != "" {
		r.Use(stripBasePrefix(base))
	}

	health := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write([]byte("OK"))
		}
	}
	r.Get("/up", health)
	r.Head("/up", health)

	staticHandler := NewStorageHandler(cfg.StoragePublicPath, base)
	r.Handle("/storage", staticHandler)
	r.Handle("/storage/*", staticHandler)

	authRoutes := deps.AuthRoutes
	var localAuth *AuthRoutesHandler
	if authRoutes == nil {
		localAuth = NewAuthRoutesHandler(AuthRoutesDeps{
			Config: cfg, Tickets: tickets, Logger: deps.Logger,
		})
		ar := chi.NewRouter()
		localAuth.Register(ar)
		authRoutes = ar
	}
	r.Handle("/auth", authRoutes)
	r.Handle("/auth/*", authRoutes)

	apiRoutes := deps.APIHandler
	if apiRoutes == nil {
		db := deps.DB
		if db == nil && strings.TrimSpace(cfg.DBPath) != "" {
			if _, err := os.Stat(cfg.DBPath); err == nil {
				if opened, err := storage.NewDBManager(storage.DBConfig{
					MainPath: cfg.DBPath, CommentsPath: cfg.CommentsDBPath, MarkerPath: cfg.CommentsDBMarker,
				}); err == nil {
					db = opened
				}
			}
		}
		if db != nil {
			initCtx, cancelInit := context.WithTimeout(context.Background(), 5*time.Second)
			if err := db.EnsureOperationalTables(initCtx); err != nil && deps.Logger != nil {
				deps.Logger.Warn("初始化 Go 运维表失败", "error", err)
			}
			cancelInit()
			bili := deps.Bilibili
			if bili == nil {
				bili = deps.BiliClient
			}
			if bili == nil {
				bili = deps.Bili
			}
			apiRoutes = buildAPIRouterWithDeps(cfg, db, deps.Logger, deps.Context, deps.Scheduler, bili, deps.SystemService)
		}
	}
	if apiRoutes == nil {
		apiRoutes = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			WriteJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		})
	}
	gatedAPI := auth.Gate(apiRoutes)
	r.Handle("/api", gatedAPI)
	r.Handle("/api/*", gatedAPI)

	spa := web.NewSPAHandler(web.Options{BasePath: base, WebsiteID: deps.WebsiteID, Version: cfg.AppVersion})
	gatedSPA := auth.Gate(spa)
	spaRoot := gatedSPA
	if localAuth != nil {
		spaRoot = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/" && r.URL.Query().Get("local") == "true" {
				localAuth.RenderLocalLoginPage(w, r)
				return
			}
			gatedSPA.ServeHTTP(w, r)
		})
	}
	postRedirect := auth.Gate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target := base + "/" + strings.TrimLeft(r.URL.Path, "/")
		http.Redirect(w, r, target, http.StatusFound)
	}))
	r.Get("/", spaRoot.ServeHTTP)
	r.Head("/", spaRoot.ServeHTTP)
	r.Post("/", postRedirect.ServeHTTP)
	r.Get("/*", spaRoot.ServeHTTP)
	r.Head("/*", spaRoot.ServeHTTP)
	r.Post("/*", postRedirect.ServeHTTP)

	return r
}

// buildAPIRouter 统一装配 4 组共 49 条有效 API 路由（收藏夹/视频/评论弹幕/系统工具）。
func buildAPIRouter(cfg *config.Config, db *storage.DBManager, log *logger.Logger, lifecycle ...context.Context) chi.Router {
	var bgCtx context.Context
	if len(lifecycle) > 0 {
		bgCtx = lifecycle[0]
	}
	return buildAPIRouterWithDeps(cfg, db, log, bgCtx, nil, nil, nil)
}

func buildAPIRouterWithDeps(cfg *config.Config, db *storage.DBManager, log *logger.Logger, bgCtx context.Context, scheduler SchedulerReloader, bili *bilibili.Client, sysSvc *service.SystemService) chi.Router {
	r := chi.NewRouter()

	if favSvc, err := service.NewFavSubService(service.FavSubServiceDeps{
		DB: db, StoragePublicRoot: cfg.StoragePublicPath, BasePath: cfg.BasePath(),
	}); err == nil {
		NewFavSubHandler(FavSubHandlerDeps{
			Service: favSvc, SettingReadOnly: settingReadOnlyEnabled(),
		}).RegisterRoutes(r)
	}

	videoSvc := service.NewVideoService(service.VideoServiceDeps{
		DB: db, StoragePublicPath: cfg.StoragePublicPath, DanmakuPath: cfg.DanmakuPath,
		BasePath: cfg.BasePath(), ReadOnly: settingReadOnlyEnabled(),
		Context: bgCtx, ProgressCache: true,
	})
	NewVideoHandler(videoSvc).Register(r)

	NewCommentDanmakuHandler(CommentDanmakuDeps{
		DB: db, Config: cfg, Logger: log,
	}).Register(r)

	NewSystemToolsHandler(SystemToolsDeps{
		DB: db, Config: cfg, Logger: log, Context: bgCtx, Scheduler: scheduler, Bilibili: bili,
		SystemService: sysSvc,
	}).Register(r)

	return r
}

// stripBasePrefix 在路由前剥离请求路径上的子路径前缀：
// 兼容 nginx 已剥前缀（请求为 /api/...）与直接带前缀（/mybili/api/...）两种部署。
func stripBasePrefix(base string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := r.URL.Path
			switch {
			case p == base:
				r.URL.Path = "/"
			case strings.HasPrefix(p, base+"/"):
				r.URL.Path = p[len(base):]
			default:
				next.ServeHTTP(w, r)
				return
			}
			r.URL.RawPath = ""
			next.ServeHTTP(w, r)
		})
	}
}

// requestLogMiddleware 用 logger 记录访问日志（脱敏由 logger 负责）。
func requestLogMiddleware(log *logger.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			next.ServeHTTP(ww, r)
			status := ww.Status()
			if status == 0 {
				status = http.StatusOK
			}
			log.Info("http request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", status,
				"duration_ms", time.Since(start).Milliseconds(),
			)
		})
	}
}
