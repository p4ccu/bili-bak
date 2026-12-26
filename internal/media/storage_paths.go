package media

import (
	"crypto/md5"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// CommentImageRelativePath 返回评论图/头像/表情原图相对路径：
//
//	{folder}/{md5(url)}.{ext}
//
// folder 取 comments / avatars / emotes；ext 为空时默认 jpg。
func CommentImageRelativePath(folder, rawURL, ext string) string {
	ext = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")
	if ext == "" {
		ext = "jpg"
	}
	sum := md5.Sum([]byte(rawURL))
	return folder + "/" + hex.EncodeToString(sum[:]) + "." + ext
}

// CommentImageWebPRelativePath 返回优化后 WebP 相对路径：{folder}/{md5(url)}.webp。
func CommentImageWebPRelativePath(folder, rawURL string) string {
	return CommentImageRelativePath(folder, rawURL, "webp")
}

// CommentImageOptimizedRelativePath 返回下载并优化后的实际相对路径：
// jpeg/png 成功转 WebP → `{md5}.webp`；gif/webp/APNG（不转换）→ 原图 `{md5}.{ext}`。
func CommentImageOptimizedRelativePath(folder, rawURL, ext string) string {
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), ".")) {
	case "jpg", "jpeg", "png":
		return CommentImageWebPRelativePath(folder, rawURL)
	default:
		return CommentImageRelativePath(folder, rawURL, ext)
	}
}

// StorageURLForRelative 把相对 storage/app/public 的路径转成对外 URL：/storage/{rel}。
func StorageURLForRelative(rel string) string {
	return "/storage/" + strings.TrimLeft(rel, "/")
}

// StoredRelativePath 去掉旧数据可能残留的 `/storage/` 前缀（对齐 str_replace('/storage/',”,...)）。
func StoredRelativePath(p string) string {
	return strings.ReplaceAll(p, "/storage/", "")
}

// CookieFilePath 返回临时 Cookie 文件路径（storage/app/cookie.txt）。
func CookieFilePath(storageAppPath string) string {
	return filepath.Join(storageAppPath, CookieFileName)
}

// AbsoluteFromRelative 把相对 storage/app/public 的路径还原成绝对路径。
// 若 rel 本身是绝对路径则原样返回（用于外部自定义 DANMAKU_PATH）。
func AbsoluteFromRelative(publicRoot, rel string) string {
	if filepath.IsAbs(rel) {
		return filepath.Clean(rel)
	}
	return filepath.Join(publicRoot, filepath.FromSlash(rel))
}

// RelativeFromAbsolute 复刻 get_relative_path：若 abs 位于 publicRoot 下则返回相对路径
// （统一用 "/" 分隔）；否则原样返回（例如 public 之外的自定义 DANMAKU_PATH 保存绝对路径）。
func RelativeFromAbsolute(publicRoot, abs string) string {
	if abs == "" {
		return ""
	}
	root := filepath.Clean(publicRoot)
	cleaned := filepath.Clean(abs)
	if root != "" && root != "." {
		prefix := root + string(filepath.Separator)
		if strings.HasPrefix(cleaned, prefix) {
			return filepath.ToSlash(strings.TrimPrefix(cleaned, prefix))
		}
	}
	return abs
}

// RegularFileExists 判断路径是否为存在的普通文件（跟随符号链接，对齐 PHP is_file）。
func RegularFileExists(path string) bool {
	if path == "" {
		return false
	}
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular()
}

// ResolveValidVideoPartFile 复刻 getVideoPartValidFilePath：
// 依次探测 VideoPartCandidateRelativePaths 的每个候选，要求 `.mp4` 与 `.hash` 同时存在
// （红线 8 / 审计决策 15：有效文件判定必须要求 `.hash` 存在）。命中返回绝对路径。
func ResolveValidVideoPartFile(publicRoot string, videoID, cid, page int64) (string, bool) {
	for _, rel := range VideoPartCandidateRelativePaths(videoID, cid, page) {
		abs := AbsoluteFromRelative(publicRoot, rel)
		if RegularFileExists(abs) && RegularFileExists(abs+HashFileSuffix) {
			return abs, true
		}
	}
	return "", false
}

// DanmakuFilePath 返回磁盘弹幕文件路径：{basePath}/{cid}.json.gz。
func DanmakuFilePath(basePath string, cid int64) string {
	return filepath.Join(basePath, strconv.FormatInt(cid, 10)+".json.gz")
}

// DanmakuRelativePath 计算 danmaku_files.path：
// 位于 storage/app/public 下保存相对路径（如 `danmaku/12345.json.gz`）；
// 位于 public 之外（自定义 DANMAKU_PATH）保存绝对路径原样。
func DanmakuRelativePath(publicRoot, absPath string) string {
	if strings.TrimSpace(publicRoot) == "" {
		return filepath.ToSlash(absPath)
	}
	root := filepath.Clean(publicRoot)
	cleaned := filepath.Clean(absPath)
	prefix := root + string(filepath.Separator)
	if strings.HasPrefix(cleaned, prefix) {
		return filepath.ToSlash(strings.TrimPrefix(cleaned, prefix))
	}
	return filepath.ToSlash(cleaned)
}
