package web

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func serve(h http.Handler, method, target string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func firstJSAsset(t *testing.T) string {
	t.Helper()
	entries, err := fs.ReadDir(DistFS(), "assets")
	if err != nil {
		t.Fatalf("读取内嵌 assets 目录失败: %v", err)
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".js") {
			return e.Name()
		}
	}
	t.Fatal("dist/assets 中未找到 JS 构建产物")
	return ""
}

func TestDistFSReadsIndex(t *testing.T) {
	fsys := DistFS()

	raw, err := fs.ReadFile(fsys, "index.html")
	if err != nil {
		t.Fatalf("从嵌入文件系统读取 index.html 失败: %v", err)
	}
	if len(raw) == 0 {
		t.Fatal("嵌入的 index.html 内容为空")
	}
	html := string(raw)
	for _, want := range []string{`<div id="app"></div>`, tokenBaseJSON, tokenViteBase} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html 缺少预期片段 %q（请确认已在 web/ 下执行 pnpm build）", want)
		}
	}
	if _, err := fs.Stat(fsys, "dist"); err == nil {
		t.Error("DistFS 未剥离 dist/ 前缀")
	}
	entries, err := fs.ReadDir(fsys, "assets")
	if err != nil || len(entries) == 0 {
		t.Fatalf("dist/assets 产物缺失: %v", err)
	}
}

func TestIndexRuntimeInjection(t *testing.T) {
	cases := []struct {
		name     string
		opts     Options
		wantBase string // window.__MYBILI_BASE__ 的 JSON 字面量
		prefix   string // 资源 URL 前缀（根部署为空串）
	}{
		{name: "root", opts: Options{}, wantBase: `""`, prefix: ""},
		{name: "subpath", opts: Options{BasePath: "/mybili"}, wantBase: `"/mybili"`, prefix: "/mybili"},
		{name: "subpath-normalized", opts: Options{BasePath: "mybili/"}, wantBase: `"/mybili"`, prefix: "/mybili"},
		{name: "invalid-base-falls-back-root", opts: Options{BasePath: `"><script>alert(1)</script>`}, wantBase: `""`, prefix: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewSPAHandler(tc.opts)
			rec := serve(h, http.MethodGet, "/", nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET / 状态码 = %d, want 200", rec.Code)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
				t.Errorf("Content-Type = %q, want text/html", ct)
			}
			if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
				t.Errorf("Cache-Control = %q, want no-cache", cc)
			}

			body := rec.Body.String()
			if !strings.Contains(body, "window.__MYBILI_BASE__ = "+tc.wantBase+";") {
				t.Errorf("未注入预期的 __MYBILI_BASE__（want %s）: %s", tc.wantBase, body)
			}
			if want := `href="` + tc.prefix + `/assets/images/favicon.svg"`; !strings.Contains(body, want) {
				t.Errorf("favicon 链接未按前缀注入，want 包含 %s", want)
			}
			if want := `src="` + tc.prefix + `/assets/`; !strings.Contains(body, want) {
				t.Errorf("JS 入口未按前缀注入，want 包含 %s", want)
			}
			for _, leftover := range []string{"%MYBILI_", tokenViteBase} {
				if strings.Contains(body, leftover) {
					t.Errorf("index.html 仍残留占位符 %q", leftover)
				}
			}
			if strings.Contains(body, "cloud.umami.is") {
				t.Error("未配置 WebsiteID 时不应注入 umami 脚本")
			}
		})
	}
}

func TestUmamiInjection(t *testing.T) {
	h := NewSPAHandler(Options{BasePath: "/mybili", WebsiteID: "site-123"})
	body := serve(h, http.MethodGet, "/", nil).Body.String()
	if !strings.Contains(body, `src="https://cloud.umami.is/script.js"`) {
		t.Errorf("缺少 umami 脚本: %s", body)
	}
	if !strings.Contains(body, `data-website-id="site-123"`) {
		t.Errorf("缺少 data-website-id: %s", body)
	}

	// WebsiteID 需要 HTML 转义，避免注入
	h = NewSPAHandler(Options{WebsiteID: `x"><script>alert(1)</script>`})
	body = serve(h, http.MethodGet, "/", nil).Body.String()
	if strings.Contains(body, `data-website-id="x">`) {
		t.Errorf("WebsiteID 未转义: %s", body)
	}
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Errorf("WebsiteID 注入脚本标签: %s", body)
	}
}

func TestStaticAssetServing(t *testing.T) {
	name := firstJSAsset(t)
	raw, err := fs.ReadFile(DistFS(), "assets/"+name)
	if err != nil {
		t.Fatalf("读取内嵌资产失败: %v", err)
	}

	for _, base := range []string{"", "/mybili"} {
		h := NewSPAHandler(Options{BasePath: base})
		target := "/assets/" + name
		if base != "" {
			target = base + target
		}
		rec := serve(h, http.MethodGet, target, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s 状态码 = %d, want 200", target, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
			t.Errorf("Content-Type = %q, want javascript", ct)
		}
		want := strings.ReplaceAll(string(raw), tokenViteBase, base+"/")
		if rec.Body.String() != want {
			t.Errorf("GET %s 资产内容与内嵌重写结果不一致", target)
		}
		if strings.Contains(rec.Body.String(), tokenViteBase) {
			t.Errorf("GET %s 资产仍残留 %s 占位符", target, tokenViteBase)
		}
	}

	h := NewSPAHandler(Options{})
	rec := serve(h, http.MethodGet, "/assets/"+name, map[string]string{"Range": "bytes=0-9"})
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("Range 请求状态码 = %d, want 206", rec.Code)
	}
	if rec.Body.Len() != 10 {
		t.Errorf("Range 响应体长度 = %d, want 10", rec.Body.Len())
	}

	rec = serve(h, http.MethodHead, "/assets/"+name, nil)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Errorf("HEAD 响应 code=%d body=%d, want 200/0", rec.Code, rec.Body.Len())
	}
}

func TestSPAFallbackAndReservedPaths(t *testing.T) {
	h := NewSPAHandler(Options{BasePath: "/mybili"})

	fallbacks := []string{
		"/fav/123",
		"/fav/123/video/456",
		"/video/42",
		"/settings",
		"/subscription/7/video/9",
	}
	for _, p := range fallbacks {
		for _, target := range []string{p, "/mybili" + p} {
			rec := serve(h, http.MethodGet, target, nil)
			if rec.Code != http.StatusOK {
				t.Errorf("GET %s 状态码 = %d, want 200", target, rec.Code)
				continue
			}
			body := rec.Body.String()
			if !strings.Contains(body, `id="app"`) {
				t.Errorf("GET %s 未回退 index.html", target)
			}
			if !strings.Contains(body, `window.__MYBILI_BASE__ = "/mybili";`) {
				t.Errorf("GET %s 回退页未注入子路径", target)
			}
		}
	}

	if rec := serve(h, http.MethodGet, "/mybili", nil); rec.Code != http.StatusOK {
		t.Errorf("GET /mybili 状态码 = %d, want 200", rec.Code)
	}

	notFound := []string{
		"/api", "/api/videos", "/api/system/info",
		"/storage", "/storage/images/a.webp",
		"/auth", "/auth/login",
		"/up",
		"/mybili/api/videos", "/mybili/storage/images/a.webp", "/mybili/auth/login", "/mybili/up",
		"/assets/missing.js", "/assets/missing", "/assets",
		"/.gitkeep",
		"/assets/../api/videos",
	}
	for _, target := range notFound {
		rec := serve(h, http.MethodGet, target, nil)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s 状态码 = %d, want 404", target, rec.Code)
		}
	}

	rec := serve(h, http.MethodPost, "/fav/1", nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /fav/1 状态码 = %d, want 405", rec.Code)
	}
	if allow := rec.Header().Get("Allow"); allow != "GET, HEAD" {
		t.Errorf("Allow = %q, want \"GET, HEAD\"", allow)
	}
}

// TestEmptyDistReturns503WithBuildHint 验证 web/dist 仅有 .gitkeep（开发者未执行
// pnpm run build 就直接 go build）时，访问前端页面不会静默白屏/500，而是返回
// 明确的 503 明文提示与构建命令。
func TestEmptyDistReturns503WithBuildHint(t *testing.T) {
	emptyDist := fstest.MapFS{
		".gitkeep": &fstest.MapFile{Data: []byte{}},
	}
	h := newSPAHandlerWithFS(emptyDist, Options{})

	for _, target := range []string{"/", "/index.html", "/fav/123", "/video/42"} {
		rec := serve(h, http.MethodGet, target, nil)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("GET %s 状态码 = %d, want 503（空 dist 兜底）", target, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
			t.Errorf("GET %s Content-Type = %q, want text/plain", target, ct)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "cd web && pnpm run build") {
			t.Errorf("GET %s 提示缺少构建命令 cd web && pnpm run build: %s", target, body)
		}
	}
}

func TestNormalizeBasePath(t *testing.T) {
	cases := map[string]string{
		"":                       "",
		"/":                      "",
		"   ":                    "",
		"mybili":                 "/mybili",
		"/mybili":                "/mybili",
		"/mybili/":               "/mybili",
		"  /a/b/  ":              "/a/b",
		"/a//b":                  "/a/b",
		`"><script>`:             "",
		"https://evil.example/x": "",
	}
	for in, want := range cases {
		if got := normalizeBasePath(in); got != want {
			t.Errorf("normalizeBasePath(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestDistImageAssetsServed 回归：页面左上角 logo 与标签页 favicon 曾因 dist 缺少
// assets/images/{logo-white.svg,favicon.svg} 而 404；占位图 notfound.webp 同理。
func TestDistImageAssetsServed(t *testing.T) {
	for _, name := range []string{"favicon.svg", "logo-white.svg", "notfound.webp"} {
		if _, err := fs.Stat(DistFS(), "assets/images/"+name); err != nil {
			t.Errorf("dist/assets/images/%s 缺失（请确认 web/public/assets/images 存在并已 pnpm build）: %v", name, err)
		}
	}
	h := NewSPAHandler(Options{BasePath: "/mybili"})
	cases := []struct {
		path      string
		mediaType string
	}{
		{"/assets/images/favicon.svg", "image/svg+xml"},
		{"/assets/images/logo-white.svg", "image/svg+xml"},
		{"/assets/images/notfound.webp", "image/webp"},
		{"/mybili/assets/images/favicon.svg", "image/svg+xml"},
	}
	for _, tc := range cases {
		rec := serve(h, http.MethodGet, tc.path, nil)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", tc.path, rec.Code)
			continue
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, tc.mediaType) {
			t.Errorf("GET %s Content-Type = %q, want 前缀 %q", tc.path, ct, tc.mediaType)
		}
		if rec.Body.Len() == 0 {
			t.Errorf("GET %s 响应体为空", tc.path)
		}
	}
}

// TestDistCookieSyncUserscriptServed 校验油猴脚本随前端构建产物内嵌并支持根路径/子路径访问。
func TestDistCookieSyncUserscriptServed(t *testing.T) {
	const name = "userscript/bili-bak-cookie-sync.user.js"
	raw, err := fs.ReadFile(DistFS(), name)
	if err != nil {
		t.Fatalf("dist/%s 缺失（请确认 web/public/userscript 存在并已 npm run build）: %v", name, err)
	}
	body := string(raw)
	for _, want := range []string{
		"// ==UserScript==",
		"@match        *://*.bilibili.com/*",
		"@match        https://api.bilibili.com/*",
		"@grant        GM_cookie",
		"@grant        GM_xmlhttpRequest",
		"AES-GCM",
		"/api/cookie/push",
		"所有 Cookie（包含 HttpOnly）",
		"window.location.href",
		"configurePushUrl",
		"configureKey",
		"配置 bili-bak 推送地址",
		"配置 Cookie 推送密钥",
		"const pushUrl = cfg.server;",
		"已保存，风控暂停",
		"Cookie 格式有效",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("userscript 缺少预期片段 %q", want)
		}
	}
	h := NewSPAHandler(Options{BasePath: "/mybili", Version: "9.9.9"})
	for _, target := range []string{"/" + name, "/mybili/" + name} {
		rec := serve(h, http.MethodGet, target, nil)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", target, rec.Code)
			continue
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
			t.Errorf("GET %s Content-Type = %q, want javascript", target, ct)
		}
		if !strings.Contains(rec.Body.String(), "// @version      9.9.9\n") {
			t.Errorf("GET %s 未按 APP 版本重写 @version", target)
		}
	}
	if got := string(serve(NewSPAHandler(Options{}), http.MethodGet, "/"+name, nil).Body.Bytes()); got == "" {
		t.Error("默认版本响应为空")
	}
}

// TestDistIndexTitleAndBrand 校验构建产物已切换到 Bili-bak 品牌。
func TestDistIndexTitleAndBrand(t *testing.T) {
	raw, err := fs.ReadFile(DistFS(), "index.html")
	if err != nil {
		t.Fatalf("读取内嵌 index.html 失败: %v", err)
	}
	if !strings.Contains(string(raw), "<title>Bili-bak</title>") {
		t.Errorf("index.html 标题应为 Bili-bak")
	}
	if strings.Contains(string(raw), "Mybili") {
		t.Errorf("index.html 仍残留 Mybili 品牌")
	}
}
