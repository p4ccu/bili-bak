package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/p4ccu/bili-bak/internal/config"
	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/web"
)

// RouterDeps 是 NewRouter 的依赖集合。
type RouterDeps struct {
	Cfg        *config.Config
	Logger     *logger.Logger
	Tickets    *TicketManager
	APIHandler http.Handler // 挂载于 /api 与 /api/*（受登录门禁保护）
	AuthRoutes http.Handler // 挂载于 /auth 与 /auth/*（免登录门禁）
	WebsiteID  string       // 非空时注入 umami（调用方需已结合 usage_analytics_enabled == "on"）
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
	auth := NewAuth(cfg, deps.Tickets)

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

	storage := NewStorageHandler(cfg.StoragePublicPath, base)
	r.Handle("/storage", storage)
	r.Handle("/storage/*", storage)

	authRoutes := deps.AuthRoutes
	if authRoutes == nil {
		authRoutes = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		})
	}
	r.Handle("/auth", authRoutes)
	r.Handle("/auth/*", authRoutes)

	apiRoutes := deps.APIHandler
	if apiRoutes == nil {
		apiRoutes = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			WriteJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		})
	}
	gatedAPI := auth.Gate(apiRoutes)
	r.Handle("/api", gatedAPI)
	r.Handle("/api/*", gatedAPI)

	spa := web.NewSPAHandler(web.Options{BasePath: base, WebsiteID: deps.WebsiteID})
	gatedSPA := auth.Gate(spa)
	postRedirect := auth.Gate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target := base + "/" + strings.TrimLeft(r.URL.Path, "/")
		http.Redirect(w, r, target, http.StatusFound)
	}))
	r.Get("/", gatedSPA.ServeHTTP)
	r.Head("/", gatedSPA.ServeHTTP)
	r.Post("/", postRedirect.ServeHTTP)
	r.Get("/*", gatedSPA.ServeHTTP)
	r.Head("/*", gatedSPA.ServeHTTP)
	r.Post("/*", postRedirect.ServeHTTP)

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
