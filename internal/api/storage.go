package api

import (
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/p4ccu/bili-bak/internal/config"
)

// 显式注册媒体/静态扩展名 MIME 类型，避免精简容器镜像缺少 /etc/mime.types 时
// http.ServeContent 依内容嗅探把视频/图片误判为 text/plain（ArtPlayer 播放依赖正确类型）。
func init() {
	types := map[string]string{
		".mp4":  "video/mp4",
		".m4s":  "video/iso.segment",
		".webm": "video/webm",
		".mkv":  "video/x-matroska",
		".mov":  "video/quicktime",
		".mp3":  "audio/mpeg",
		".m4a":  "audio/mp4",
		".aac":  "audio/aac",
		".ogg":  "audio/ogg",
		".wav":  "audio/wav",
		".flac": "audio/flac",
		".webp": "image/webp",
		".avif": "image/avif",
		".jpg":  "image/jpeg",
		".jpeg": "image/jpeg",
		".png":  "image/png",
		".gif":  "image/gif",
		".svg":  "image/svg+xml",
		".ico":  "image/x-icon",
		".json": "application/json",
		".gz":   "application/gzip",
		".txt":  "text/plain; charset=utf-8",
		".vtt":  "text/vtt",
	}
	for ext, typ := range types {
		_ = mime.AddExtensionType(ext, typ)
	}
}

// storageHandler 服务 /storage/* 静态媒体文件（对应旧版 Caddy file_server）：
//   - 无 sso_ticket 鉴权（Go 决策：保持公开直出）；
//   - 通过 http.ServeContent 支持 HTTP Range / 206 / 416 / If-Modified-Since / HEAD；
//   - 拒绝路径穿越（..、反斜杠、NUL）与符号链接逃逸公开根目录；
//   - 兼容 {base}/storage/* 与剥前缀后的 /storage/* 两种到达形态。
type storageHandler struct {
	root         string // 规范化后的公开根（绝对路径）
	resolvedRoot string // EvalSymlinks 后的根（用于防 symlink 逃逸）
	base         string // 子路径前缀（可为空）
}

// NewStorageHandler 构造静态媒体处理器。publicRoot 为空时回退 storage/app/public。
func NewStorageHandler(publicRoot, basePath string) http.Handler {
	root := strings.TrimSpace(publicRoot)
	if root == "" {
		root = filepath.Join("storage", "app", "public")
	}
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	root = filepath.Clean(root)
	resolved := root
	if r, err := filepath.EvalSymlinks(root); err == nil {
		resolved = filepath.Clean(r)
	}
	return &storageHandler{
		root:         root,
		resolvedRoot: resolved,
		base:         config.NormalizeBasePath(basePath),
	}
}

func (h *storageHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}

	p := r.URL.Path
	if h.base != "" {
		if p == h.base {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(p, h.base+"/") {
			p = p[len(h.base):]
		}
	}
	const prefix = "/storage/"
	if !strings.HasPrefix(p, prefix) {
		http.NotFound(w, r)
		return
	}
	rel := strings.TrimPrefix(p, prefix)
	if rel == "" || strings.ContainsRune(rel, 0) || strings.Contains(rel, `\`) {
		http.NotFound(w, r)
		return
	}
	// 防路径穿越：逐段校验，禁止 "."/".."/空段（%2e%2e 解码后同样拦截）
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			http.NotFound(w, r)
			return
		}
	}

	full := filepath.Join(h.root, filepath.FromSlash(rel))
	if !isWithinDir(h.root, full) {
		http.NotFound(w, r)
		return
	}
	// 解析符号链接后必须仍位于公开根内（防 symlink 逃逸）
	resolved, err := filepath.EvalSymlinks(full)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if !isWithinDir(h.resolvedRoot, resolved) {
		http.NotFound(w, r)
		return
	}
	info, err := os.Stat(resolved)
	if err != nil || info.IsDir() || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}

	f, err := os.Open(resolved)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	// 媒体文件体积大且同名文件内容由归档流程整体替换：允许短时公开缓存，让自动连播的
	// Range 预热与正式播放复用同一浏览器缓存条目；ETag 由 mtime+size 组成，配合
	// ServeContent 的 If-None-Match / If-Modified-Since 条件请求，文件更新后自动失效。
	w.Header().Set("ETag", fmt.Sprintf(`"%x-%x"`, info.ModTime().UnixNano(), info.Size()))
	w.Header().Set("Cache-Control", "public, max-age=3600")
	// ServeContent 处理 Content-Type、Range（206/416）、Last-Modified、ETag/304、HEAD。
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

// isWithinDir 判断 target 是否位于 root 之内（且不等于 root 本身）。
func isWithinDir(root, target string) bool {
	root = filepath.Clean(root)
	target = filepath.Clean(target)
	if target == root {
		return false
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return !filepath.IsAbs(rel)
}

// StorageURL 拼接带子路径前缀的公开存储地址（对齐 Storage::url 的子路径语义）。
func StorageURL(basePath, relPath string) string {
	base := config.NormalizeBasePath(basePath)
	rel := strings.TrimLeft(strings.ReplaceAll(relPath, `\`, "/"), "/")
	if base == "" {
		return "/storage/" + rel
	}
	return base + "/storage/" + rel
}
