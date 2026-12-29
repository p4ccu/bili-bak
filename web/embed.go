// Package web 内嵌构建后的 Vue 3 SPA（web/dist），并提供与旧版
// resources/views/welcome.blade.php 等价的运行时注入静态托管。
//
// 旧 Laravel 入口模板中的注入点在本包中的对应关系：
//   - window.__MYBILI_BASE__ = @json(SsoUrl::base(), JSON_HEX_TAG|...) → index.html 内的
//     %MYBILI_BASE_JSON% 占位，由 Options.BasePath 经 encoding/json 安全序列化后替换；
//   - <link rel="icon" href="{{ asset('assets/images/favicon.svg') }}"> → %MYBILI_FAVICON%
//     占位，由 Options.BasePath 前缀生成；
//   - 可选 umami 统计脚本（config('app.website_id') && usage_analytics_enabled()）→
//     %MYBILI_UMAMI% 占位，仅当 Options.WebsiteID 非空时注入；
//   - Vite 构建产物（入口 JS/CSS 与 JS 内模块预加载 base 常量）使用 /__MYBILI_BASE__/
//     占位，托管层返回时统一替换为实际子路径前缀（根部署为空串 → "/"）。
package web

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"html"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"
)

// distEmbed 内嵌 web/dist 全部产物；all: 前缀保证点文件（.gitkeep）也被纳入，
// 避免未执行前端构建的检出（仅有 dist/.gitkeep）导致 go:embed 编译失败。
//
//go:embed all:dist
var distEmbed embed.FS

var distFS = mustSubFS(distEmbed, "dist")

func mustSubFS(f fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(f, dir)
	if err != nil {
		panic(fmt.Sprintf("web: 内嵌 dist 目录不可用: %v", err))
	}
	return sub
}

// DistFS 返回剥离 "dist/" 前缀后的内嵌前端构建产物（index.html + assets/*）。
// 供 internal/api 等上层复用（例如直接读取静态资源清单）。
func DistFS() fs.FS { return distFS }

// index.html 运行时占位符（与 web/vite.config.ts 约定一致）。
const (
	tokenBaseJSON = "%MYBILI_BASE_JSON%"
	tokenFavicon  = "%MYBILI_FAVICON%"
	tokenUmami    = "%MYBILI_UMAMI%"
	tokenViteBase = "/__MYBILI_BASE__/"

	umamiScriptURL = "https://cloud.umami.is/script.js"
	faviconPath    = "/assets/images/favicon.svg"
)

// Options 控制 SPA 入口的运行时注入。
type Options struct {
	// BasePath 是子路径部署前缀（如 "/mybili"），等价旧版 SsoUrl::base()：
	// 根部署或未开启 SSO/密码登录时为空字符串；末尾斜杠会被规范化去除。
	BasePath string

	// WebsiteID 非空时注入 umami 统计脚本，等价旧版
	// config('app.website_id') && usage_analytics_enabled() 的条件渲染。
	WebsiteID string

	// Version 是运行环境 APP_VERSION（如 1.0.10）；为合法 X.Y(.Z) 版本号时，
	// 返回油猴脚本时把 `// @version` 改写为该版本，保证 Tampermonkey 随发版更新。
	Version string
}

const userscriptName = "userscript/bili-bak-cookie-sync.user.js"

// 预留路由前缀：SPA 处理器绝不接管这些路径。
var reservedPrefixes = [...]string{"/api", "/storage", "/auth", "/up"}

// 需要做子路径占位符重写的文本类资产扩展名。
var textAssetExts = map[string]bool{
	".js": true, ".mjs": true, ".css": true, ".html": true,
	".svg": true, ".json": true, ".txt": true, ".map": true, ".webmanifest": true,
}

// NewSPAHandler 构造内嵌 SPA 的 HTTP 处理器：
//   - 静态文件命中直出（支持 HTTP Range / HEAD / 条件请求，交由 http.ServeContent）；
//   - 文本类静态资产（JS/CSS/SVG 等）按 BasePath 重写 /__MYBILI_BASE__/ 占位符；
//   - 子路径前缀兼容：请求路径带 BasePath 时先剥离，便于未做前缀剥离的反向代理直接挂载；
//   - 未知前端 history 路由回退 index.html（运行时注入 __MYBILI_BASE__ 等）；
//   - 不劫持 /api/*、/storage/*、/auth/*、/up（直接 404，交由上层路由处理）。
func NewSPAHandler(opts Options) http.Handler {
	return newSPAHandlerWithFS(distFS, opts)
}

// newSPAHandlerWithFS 以任意 fs.FS 构造 SPA 处理器（测试空 dist / 缺 index.html 兜底）。
func newSPAHandlerWithFS(fsys fs.FS, opts Options) http.Handler {
	h := &spaHandler{
		fsys:    fsys,
		base:    normalizeBasePath(opts.BasePath),
		version: normalizeUserscriptVersion(opts.Version),
	}
	h.index, h.indexErr = buildIndex(fsys, h.base, opts.WebsiteID)
	return h
}

type spaHandler struct {
	fsys     fs.FS
	base     string
	version  string
	index    []byte
	indexErr error

	files sync.Map // name -> cachedFile（内嵌文件不可变，按需缓存重写后的字节）
}

type cachedFile struct {
	data []byte
	err  error
}

func (h *spaHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	if h.indexErr != nil {
		// 前端未构建（web/dist 仅有 .gitkeep 等）时不要静默白屏/500：
		// 返回 503 并给出可直接执行的构建指引。
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = fmt.Fprintf(w, "web 前端构建产物不可用：请先执行 `cd web && pnpm run build` 后重新编译 Go 程序。\n详情: %v\n", h.indexErr)
		return
	}

	rawPath := r.URL.Path
	if rawPath == "" {
		rawPath = "/"
	}
	if isReservedPath(rawPath) {
		http.NotFound(w, r)
		return
	}
	p := h.stripBase(rawPath)
	if isReservedPath(p) {
		http.NotFound(w, r)
		return
	}
	clean, ok := cleanRequestPath(p)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if isReservedPath(clean) {
		http.NotFound(w, r)
		return
	}

	if clean == "/" || clean == "/index.html" {
		h.serveIndex(w, r)
		return
	}

	name := strings.TrimPrefix(clean, "/")
	if info, err := fs.Stat(h.fsys, name); err == nil && !info.IsDir() {
		h.serveFile(w, r, name)
		return
	}

	// /assets 静态资源命名空间或带扩展名的路径缺失时直接 404，
	// 其余无扩展路径视为 Vue Router history 路由，回退 index.html。
	if clean == "/assets" || strings.HasPrefix(clean, "/assets/") || path.Ext(clean) != "" {
		http.NotFound(w, r)
		return
	}
	h.serveIndex(w, r)
}

func (h *spaHandler) stripBase(p string) string {
	if h.base == "" {
		return p
	}
	if p == h.base {
		return "/"
	}
	if strings.HasPrefix(p, h.base+"/") {
		return p[len(h.base):]
	}
	return p
}

func (h *spaHandler) serveIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(h.index))
}

func (h *spaHandler) serveFile(w http.ResponseWriter, r *http.Request, name string) {
	data, err := h.loadFile(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}

func (h *spaHandler) loadFile(name string) ([]byte, error) {
	if v, ok := h.files.Load(name); ok {
		cf := v.(cachedFile)
		return cf.data, cf.err
	}
	data, err := fs.ReadFile(h.fsys, name)
	if err == nil && textAssetExts[strings.ToLower(path.Ext(name))] {
		// Vite 在入口 HTML 与 JS 模块预加载辅助里写入 /__MYBILI_BASE__/ 占位，
		// 必须在所有文本资产中统一替换为实际子路径前缀（根部署为空串 → "/"）。
		data = bytes.ReplaceAll(data, []byte(tokenViteBase), []byte(h.base+"/"))
	}
	if err == nil && name == userscriptName && h.version != "" {
		data = rewriteUserscriptVersion(data, h.version)
	}
	h.files.Store(name, cachedFile{data: data, err: err})
	return data, err
}

// normalizeUserscriptVersion 仅接受 2–4 段十进制版本号（如 1.0.10），
// 非法/开发态值（如 dev）返回空串并保留脚本源文件中的 @version。
func normalizeUserscriptVersion(raw string) string {
	v := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "v"))
	if v == "" {
		return ""
	}
	parts := strings.Split(v, ".")
	if len(parts) < 2 || len(parts) > 4 {
		return ""
	}
	for _, part := range parts {
		if len(part) == 0 || len(part) > 6 {
			return ""
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return ""
			}
		}
	}
	return v
}

// rewriteUserscriptVersion 将油猴元数据中的 @version 行替换为运行环境版本。
func rewriteUserscriptVersion(data []byte, version string) []byte {
	text := string(data)
	lines := strings.Split(text, "\n")
	changed := false
	for i, line := range lines {
		if strings.HasPrefix(line, "// @version") {
			lines[i] = "// @version      " + version
			changed = true
			break
		}
	}
	if !changed {
		return data
	}
	return []byte(strings.Join(lines, "\n"))
}

func buildIndex(fsys fs.FS, base, websiteID string) ([]byte, error) {
	raw, err := fs.ReadFile(fsys, "index.html")
	if err != nil {
		return nil, fmt.Errorf("web: 读取内嵌 index.html 失败（请先执行 cd web && pnpm run build 后重新编译 Go 程序）: %w", err)
	}
	return renderIndex(raw, base, websiteID), nil
}

// renderIndex 按运行时参数注入旧 welcome.blade.php 的等价内容。
func renderIndex(raw []byte, base, websiteID string) []byte {
	out := string(raw)
	out = strings.ReplaceAll(out, tokenViteBase, base+"/")
	out = strings.ReplaceAll(out, tokenFavicon, faviconTag(base))
	out = strings.ReplaceAll(out, tokenUmami, umamiTag(websiteID))

	baseJSON, err := json.Marshal(base)
	if err != nil {
		baseJSON = []byte(`""`)
	}
	out = strings.ReplaceAll(out, tokenBaseJSON, string(baseJSON))
	return []byte(out)
}

func faviconTag(base string) string {
	return `<link rel="icon" href="` + html.EscapeString(base) + faviconPath + `" />`
}

func umamiTag(websiteID string) string {
	id := strings.TrimSpace(websiteID)
	if id == "" {
		return ""
	}
	return `<script defer src="` + umamiScriptURL + `" data-website-id="` + html.EscapeString(id) + `"></script>`
}

func isReservedPath(p string) bool {
	for _, prefix := range reservedPrefixes {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return true
		}
	}
	return false
}

// cleanRequestPath 规范化请求路径并拒绝点文件（.gitkeep 等）。
func cleanRequestPath(p string) (string, bool) {
	if p == "" {
		p = "/"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if strings.ContainsRune(p, 0) {
		return "", false
	}
	clean := path.Clean(p)
	for _, seg := range strings.Split(clean, "/") {
		if len(seg) > 1 && strings.HasPrefix(seg, ".") {
			return "", false
		}
	}
	return clean, true
}

// normalizeBasePath 规范化子路径前缀：去空白、去尾斜杠、补前导斜杠；
// 仅允许 URL 路径安全字符，非法输入回退为空串（根部署）。
func normalizeBasePath(base string) string {
	b := strings.TrimRight(strings.TrimSpace(base), "/")
	if b == "" {
		return ""
	}
	if !strings.HasPrefix(b, "/") {
		b = "/" + b
	}
	for _, r := range b {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '/', r == '-', r == '_', r == '.', r == '~', r == '%':
		default:
			return ""
		}
	}
	b = path.Clean(b)
	if b == "/" || b == "." {
		return ""
	}
	return b
}
