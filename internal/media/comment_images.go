package media

import (
	"path"
	"strings"
)

// ExtensionFromContentType 复刻 CommentImageService 的真实扩展名判定：
// 默认 jpg；Content-Type 含 image/webp → webp、image/gif → gif、image/png → png。
func ExtensionFromContentType(contentType string) string {
	ct := strings.ToLower(contentType)
	switch {
	case strings.Contains(ct, "image/webp"):
		return "webp"
	case strings.Contains(ct, "image/gif"):
		return "gif"
	case strings.Contains(ct, "image/png"):
		return "png"
	default:
		return "jpg"
	}
}

// EmoteTargetURL 复刻 B 站表情/garb `.png` → 优先尝试 `.webp` 的 URL 替换规则：
// URL 含 `.hdslb.com/bfs/emote/` 或 `.hdslb.com/bfs/garb/` 且以 `.png` 结尾时，
// 目标 URL 改为 `.webp`（preferWebP=true）；否则原样返回。
func EmoteTargetURL(rawURL string) (targetURL string, preferWebP bool) {
	if (strings.Contains(rawURL, ".hdslb.com/bfs/emote/") ||
		strings.Contains(rawURL, ".hdslb.com/bfs/garb/")) &&
		strings.HasSuffix(rawURL, ".png") {
		return strings.TrimSuffix(rawURL, ".png") + ".webp", true
	}
	return rawURL, false
}

// DualImagePaths 是评论图/表情的双路径对外值（`/storage/...` 相对 URL）。
type DualImagePaths struct {
	WebP string `json:"webp"`
	Raw  string `json:"raw"`
}

// CommentPicturePaths 生成评论配图双路径：`/storage/comments/{md5}.webp` 与 `/storage/comments/{md5}.{ext}`。
// 注：本文件仅负责路径/扩展名计算；评论图/头像/表情的实际落盘位于 jobs 层，
// 统一通过 media.WriteFileAtomic（同目录临时文件 + rename）原子替换，再交给 ImageOptimizer 优化。
func CommentPicturePaths(rawURL, ext string) DualImagePaths {
	return DualImagePaths{
		WebP: StorageURLForRelative(CommentImageWebPRelativePath(CommentsDirName, rawURL)),
		Raw:  StorageURLForRelative(CommentImageRelativePath(CommentsDirName, rawURL, ext)),
	}
}

// AvatarURL 生成评论用户头像对外 URL（processAvatar 写入 comment_users.avatar 的形态）：
// 传入实际优化后的文件名或扩展名；jpeg/png 返回 `.webp`，gif 等返回原扩展名。
func AvatarURL(rawURL, ext string) string {
	rel := CommentImageOptimizedRelativePath(AvatarsDirName, rawURL, ext)
	return StorageURLForRelative(rel)
}

// EmoteCachePaths 复刻 CommentImageService::processEmotes 的缓存命中分支（审计决策 15：保持兼容）：
// 已有 Emote 记录时按 pathinfo(filename, FILENAME) 构造 webp 路径——即使 filename 是 `.gif`
// 也会返回 `{base}.webp`（旧缓存分支缺陷，读取侧由 EmoteResolverPaths 修正）。
func EmoteCachePaths(filename string) DualImagePaths {
	base := strings.TrimSuffix(filename, path.Ext(filename))
	return DualImagePaths{
		WebP: "/storage/" + EmotesDirName + "/" + base + ".webp",
		Raw:  "/storage/" + EmotesDirName + "/" + filename,
	}
}

// EmoteResolverPaths 复刻 EmoteResolver::toDualPaths 的读取侧修正行为：
//   - filename 以 `.webp` 结尾 → webp 为 `/storage/emotes/{base}.webp`（即原 filename），
//     raw 为 `/storage/emotes/{filename}`（两者相同）；
//   - 其他扩展名（如动图 `.gif`）→ webp 与 raw 都返回 `/storage/emotes/{filename}`。
func EmoteResolverPaths(filename string) DualImagePaths {
	u := "/storage/" + EmotesDirName + "/" + filename
	return DualImagePaths{WebP: u, Raw: u}
}
