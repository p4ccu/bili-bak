package media

import (
	"os"
	"path/filepath"
	"strings"
)

// createVideoLink 复刻 createVideoLink：
//   - 原画硬链接 {targetDir}/{videoFileName}；
//   - 若同目录存在 `{source}_mobile.mp4`，额外硬链接 {targetDir}/{videoFileName 替换 .mp4 为 " - Mobile.mp4"}。
//
// 目标已存在先删除再建链；失败只记录日志，不中断后续流程。
func (b *EmbyBuilder) createVideoLink(summary *EmbySummary, sourcePath, targetDir, videoFileName string) {
	target := filepath.Join(targetDir, videoFileName)
	if b.createHardLink(sourcePath, target) {
		summary.VideoLinks++
	} else {
		summary.SkippedLinks++
	}

	mobileSource := MobilePathFromSource(sourcePath)
	if fi, err := os.Stat(mobileSource); err == nil && fi.Mode().IsRegular() {
		mobileName := strings.ReplaceAll(videoFileName, ".mp4", " - Mobile.mp4")
		mobileTarget := filepath.Join(targetDir, mobileName)
		if b.createHardLink(mobileSource, mobileTarget) {
			summary.MobileLinks++
		} else {
			summary.SkippedLinks++
		}
	}
}

// createCoverLink 复刻 createCoverLink，并按审计决策 13 对 cover_info == nil 安全跳过：
// 封面路径 = storage/app/public/{cover_info.path}（绝对路径原样）；文件不存在则跳过；不报错不中断。
func (b *EmbyBuilder) createCoverLink(summary *EmbySummary, cover *EmbyCoverInfo, targetDir, coverFileName string) {
	if cover == nil || strings.TrimSpace(cover.Path) == "" {
		summary.SkippedLinks++
		return
	}
	coverPath := cover.Path
	if !filepath.IsAbs(coverPath) {
		coverPath = filepath.Join(b.PublicRoot, filepath.FromSlash(strings.TrimLeft(coverPath, "/")))
	}
	if !RegularFileExists(coverPath) {
		summary.SkippedLinks++
		return
	}
	target := filepath.Join(targetDir, coverFileName)
	if b.createHardLink(coverPath, target) {
		summary.CoverLinks++
	} else {
		summary.SkippedLinks++
	}
}

// createHardLink 仅使用 os.Link 创建硬链接（无软链接、无 NFO、无 ln 回退）。
// 目标目录自动创建；目标已存在先删除；失败记录日志并返回 false。
func (b *EmbyBuilder) createHardLink(sourcePath, targetPath string) bool {
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		b.logError("createLink error", "source", sourcePath, "target", targetPath, "error", err)
		return false
	}
	if _, err := os.Lstat(targetPath); err == nil {
		if err := os.Remove(targetPath); err != nil {
			b.logError("createLink error", "source", sourcePath, "target", targetPath, "error", err)
			return false
		}
	}
	if err := os.Link(sourcePath, targetPath); err != nil {
		b.logError("createLink error", "source", sourcePath, "target", targetPath, "error", err)
		return false
	}
	return true
}
