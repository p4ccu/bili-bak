package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

func walkRoutes(r chi.Router) []string {
	out := make([]string, 0)
	_ = chi.Walk(r, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		out = append(out, method+" "+route)
		return nil
	})
	return out
}

func TestRouterMountsAllRoutesAndRemovedMediaUsage(t *testing.T) {
	env := newSysTestEnv(t, nil)

	apiRoutes := walkRoutes(buildAPIRouter(env.cfg, env.db, env.logger))
	uniqueAPI := map[string]struct{}{}
	for _, r := range apiRoutes {
		if strings.HasPrefix(strings.SplitN(r, " ", 2)[1], "/api") {
			uniqueAPI[r] = struct{}{}
		}
	}
	if len(uniqueAPI) != 52 {
		t.Fatalf("/api 有效路由数 = %d, want 52: %v", len(uniqueAPI), apiRoutes)
	}

	authRouter := chi.NewRouter()
	NewAuthRoutesHandler(AuthRoutesDeps{Config: env.cfg, Tickets: env.tickets, Logger: env.logger}).Register(authRouter)
	authRoutes := walkRoutes(authRouter)
	uniqueAuth := map[string]struct{}{}
	for _, r := range authRoutes {
		uniqueAuth[r] = struct{}{}
	}
	if len(uniqueAuth) != 8 {
		t.Fatalf("Auth 路由数 = %d, want 8: %v", len(uniqueAuth), authRoutes)
	}

	// 通过 NewRouter 实际请求验证已装配
	if rec := env.request(http.MethodGet, "/up", "", ""); rec.Code != http.StatusOK {
		t.Errorf("GET /up = %d, want 200", rec.Code)
	}
	if rec := env.request(http.MethodGet, "/api/settings", "", ""); rec.Code != http.StatusOK {
		t.Errorf("GET /api/settings = %d, want 200", rec.Code)
	}
	if rec := env.request(http.MethodGet, "/api/system/scheduled-tasks", "", ""); rec.Code != http.StatusOK {
		t.Errorf("GET /api/system/scheduled-tasks = %d, want 200", rec.Code)
	}
	if rec := env.request(http.MethodPost, "/api/download-queue/999999/cancel", "", ""); rec.Code != http.StatusOK {
		t.Errorf("POST /api/download-queue/999999/cancel = %d, want 200", rec.Code)
	}
	if rec := env.request(http.MethodGet, "/auth/local?local=true", "", ""); rec.Code != http.StatusOK {
		t.Errorf("GET /auth/local?local=true = %d, want 200", rec.Code)
	}
	if rec := env.request(http.MethodGet, "/auth/sso/logout", "", ""); rec.Code != http.StatusFound {
		t.Errorf("GET /auth/sso/logout = %d, want 302", rec.Code)
	}

	// 油猴脚本版本号跟随运行环境 APP_VERSION（testutil 构造为 1.2.3）
	rec := env.request(http.MethodGet, "/userscript/bili-bak-cookie-sync.user.js", "", "")
	if rec.Code != http.StatusOK || !strings.Contains(string(rec.Body), "// @version      1.2.3\n") {
		t.Errorf("GET userscript 版本同步失败: code=%d body(前200)=%.200s", rec.Code, rec.Body)
	}

	// 明确移除的坏路由必须 404
	rec = env.request(http.MethodGet, "/api/system/media-usage", "", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET /api/system/media-usage = %d, want 404", rec.Code)
	}

	// /storage/* 无鉴权且支持 Range（路径在 temp public/videos 下）
	rec = env.request(http.MethodGet, "/storage/videos/sample.mp4", "", "")
	if rec.Code != http.StatusOK {
		t.Errorf("GET /storage 文件 = %d, want 200", rec.Code)
	}
	if ct := rec.Header.Get("Accept-Ranges"); ct != "bytes" {
		t.Errorf("GET /storage Accept-Ranges = %q", ct)
	}
}
