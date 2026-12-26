package media

import (
	"fmt"
	"strconv"
)

const (
	// YTDLPVideoFormat 对齐 DownloadVideoPartFileAction：-f "bestvideo+bestaudio/best"。
	YTDLPVideoFormat = "bestvideo+bestaudio/best"
	// YTDLPAudioFormat 对齐 DownloadAudioPartFileAction：-f "bestaudio/best"。
	YTDLPAudioFormat = "bestaudio/best"
	// DefaultYTDLPBinary 是默认可执行文件名。
	DefaultYTDLPBinary = "yt-dlp"
)

// DownloadKind 区分视频/音频下载（错误文案不同）。
type DownloadKind string

// 下载类型。
const (
	DownloadKindVideo DownloadKind = "video"
	DownloadKindAudio DownloadKind = "audio"
)

// DownloadError 是 yt-dlp 非零退出时的下载异常（错误文案对齐 PHP Exception("下载异常:\n...")）。
type DownloadError struct {
	Kind      DownloadKind
	ExitCode  int
	Output    string
	Suspended bool // 输出包含 "412"（疑似风控，调用方触发全局熔断）
}

func (e *DownloadError) Error() string {
	label := "下载异常"
	if e.Kind == DownloadKindAudio {
		label = "音频下载异常"
	}
	return label + ":\n" + e.Output
}

// BuildVideoPageURL 复刻 DownloadVideoPartFileAction 的页面 URL：
// id_type == "bv" → https://www.bilibili.com/video/{bvid}/，否则 av{id}。
func BuildVideoPageURL(idType, bvid string, videoID int64) string {
	if idType == "bv" {
		return "https://www.bilibili.com/video/" + bvid + "/"
	}
	return fmt.Sprintf("https://www.bilibili.com/video/av%d/", videoID)
}

// BuildAudioURL 复刻音频页面 URL：https://www.bilibili.com/audio/au{sid}。
func BuildAudioURL(sid int64) string {
	return fmt.Sprintf("https://www.bilibili.com/audio/au%d", sid)
}

// BuildYTDLPVideoArgs 精确构造视频下载参数：
//
//	-f "bestvideo+bestaudio/best" --playlist-items {page} [--cookies={cookieFile}] -o {savePath} {url}
//
// ignoreCookies=true 时省略 `--cookies`（红线 8 / 审计决策 15）。
func BuildYTDLPVideoArgs(url, savePath string, page int, cookieFile string, ignoreCookies bool) []string {
	if page < 1 {
		page = 1
	}
	args := []string{"-f", YTDLPVideoFormat, "--playlist-items", strconv.Itoa(page)}
	if !ignoreCookies && cookieFile != "" {
		args = append(args, "--cookies="+cookieFile)
	}
	args = append(args, "-o", savePath, url)
	return args
}

// BuildYTDLPAudioArgs 精确构造音频下载参数：
//
//	-f "bestaudio/best" --playlist-items 1 [--cookies={cookieFile}] -o {savePath} {url}
func BuildYTDLPAudioArgs(url, savePath, cookieFile string, ignoreCookies bool) []string {
	args := []string{"-f", YTDLPAudioFormat, "--playlist-items", "1"}
	if !ignoreCookies && cookieFile != "" {
		args = append(args, "--cookies="+cookieFile)
	}
	args = append(args, "-o", savePath, url)
	return args
}
