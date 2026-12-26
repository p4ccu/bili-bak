package media

import (
	"encoding/base64"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// 公开存储根（storage/app/public）下的固定子目录名（红线 8：零路径变更）。
const (
	VideosDirName   = "videos"
	ImagesDirName   = "images"
	CommentsDirName = "comments"
	AvatarsDirName  = "avatars"
	EmotesDirName   = "emotes"
	DanmakuDirName  = "danmaku"
	MediasDirName   = "medias"

	// HashFileSuffix 是视频有效性侧车文件后缀（sha256 文本）。
	HashFileSuffix = ".hash"
	// MobileFileSuffix 是移动端转码副本后缀（替换源扩展名）。
	MobileFileSuffix = "_mobile.mp4"
	// CookieFileName 是 yt-dlp 临时 Cookie 文件名（位于 storage/app/ 下）。
	CookieFileName = "cookie.txt"
)

var mobileExtRe = regexp.MustCompile(`\.(\w+)$`)

// VideoPartRelativePath 是新版按 cid 的视频分 P 相对路径：
//
//	videos/{video_id}.part{cid}.mp4（cid == 1 退化为 videos/{video_id}.mp4）
//
// 对齐 DownloadVideoService::buildVideoPartFilePath / getDownloadPath。
func VideoPartRelativePath(videoID, cid int64) string {
	if cid == 1 {
		return fmt.Sprintf("%s/%d.mp4", VideosDirName, videoID)
	}
	return fmt.Sprintf("%s/%d.part%d.mp4", VideosDirName, videoID, cid)
}

// VideoPageRelativePath 是旧版按 page 的视频分 P 相对路径：
//
//	videos/{video_id}.mp4（page == 1）或 videos/{video_id}.part{page}.mp4
//
// 对齐 DownloadVideoService::getDownloadPath($id, $part=page)。
func VideoPageRelativePath(videoID, page int64) string {
	if page <= 1 {
		return fmt.Sprintf("%s/%d.mp4", VideosDirName, videoID)
	}
	return fmt.Sprintf("%s/%d.part%d.mp4", VideosDirName, videoID, page)
}

// VideoPartCandidateRelativePaths 返回 getVideoPartValidFilePath 的探测顺序（去重、保持顺序）：
//  1. videos/{video_id}.mp4（旧 page=1 路径）
//  2. videos/{video_id}.part{page}.mp4（page != 1 时的旧 page 路径）
//  3. videos/{video_id}.part{cid}.mp4（新版 cid 路径；cid == 1 退化为 videos/{video_id}.mp4）
func VideoPartCandidateRelativePaths(videoID, cid, page int64) []string {
	if page <= 0 {
		page = 1
	}
	out := make([]string, 0, 3)
	add := func(p string) {
		for _, existing := range out {
			if existing == p {
				return
			}
		}
		out = append(out, p)
	}
	add(VideoPageRelativePath(videoID, 1))
	if page != 1 {
		add(VideoPageRelativePath(videoID, page))
	}
	add(VideoPartRelativePath(videoID, cid))
	return out
}

// VideoHashRelativePath 返回视频哈希侧车路径：{savePath}.hash。
func VideoHashRelativePath(videoRelPath string) string {
	return videoRelPath + HashFileSuffix
}

// MobilePathFromSource 复刻 preg_replace('/\.(\w+)$/', '_mobile.mp4', $sourcePath)：
// 把源文件扩展名替换为 `_mobile.mp4`；对相对/绝对路径同样适用，无扩展名时原样返回。
func MobilePathFromSource(sourcePath string) string {
	return mobileExtRe.ReplaceAllString(sourcePath, MobileFileSuffix)
}

// AudioRelativePath 是音频相对路径：videos/au{sid}.mp3（sid 取 video_id）。
func AudioRelativePath(sid int64) string {
	return fmt.Sprintf("%s/au%d.mp3", VideosDirName, sid)
}

// CoverFilenameFromURL 复刻 DownloadImageService::convertToFilename($url)：
//   - 按 "/" 取最后一段；为空（如 URL 以 "/" 结尾）则返回 base64(url) + ".jpg"；
//   - 否则按精确正则 `/[^a-zA-Z90-9](?!(jpg|png|gif|svg|webp))/` 移除字符：
//     保留 ASCII 字母数字，以及其后紧跟 jpg/png/gif/svg/webp 的非字母数字字符（如 "."）。
func CoverFilenameFromURL(rawURL string) string {
	parts := strings.Split(rawURL, "/")
	filename := parts[len(parts)-1]
	if filename == "" {
		return base64.StdEncoding.EncodeToString([]byte(rawURL)) + ".jpg"
	}
	return stripNonImageFilenameChars(filename)
}

var coverExtLookahead = []string{"jpg", "png", "gif", "svg", "webp"}

func stripNonImageFilenameChars(filename string) string {
	var b strings.Builder
	b.Grow(len(filename))
	for i := 0; i < len(filename); i++ {
		c := filename[i]
		if isASCIIAlnum(c) {
			b.WriteByte(c)
			continue
		}
		rest := filename[i+1:]
		for _, ext := range coverExtLookahead {
			if strings.HasPrefix(rest, ext) {
				b.WriteByte(c)
				break
			}
		}
	}
	return b.String()
}

// CoverRelativePathFromURL 返回封面原图相对路径：images/{convertToFilename(url)}。
func CoverRelativePathFromURL(rawURL string) string {
	return ImagesDirName + "/" + CoverFilenameFromURL(rawURL)
}

// CoverOptimizedRelativePath 返回封面经 WebP 优化后的相对路径：
// jpg/jpeg/png → images/{base}.webp；gif/webp/AVIF 等不转换 → images/{filename} 原样。
func CoverOptimizedRelativePath(filename string) string {
	ext := filepath.Ext(filename)
	switch strings.ToLower(ext) {
	case ".jpg", ".jpeg", ".png":
		return ImagesDirName + "/" + strings.TrimSuffix(filename, ext) + ".webp"
	default:
		return ImagesDirName + "/" + filename
	}
}

func isASCIIAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}
