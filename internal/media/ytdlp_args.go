package media

import (
	"fmt"
	"strconv"
	"strings"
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

// ytdlpInaccessibleMarkers 是「视频不可访问」类 yt-dlp 失败输出特征（大小写不敏感）：
// B 站对不可见/受限稿件（UP 主设为仅自己可见、已删除、仅粉丝或充电专属等）会在页面
// __INITIAL_STATE__ 中返回 error.trueCode 62012 且 videoData 缺少 bvid，yt-dlp 未对该分支
// 做提示，直接抛出 KeyError('bvid')；其余为 yt-dlp 已有的可预期不可访问错误。
var ytdlpInaccessibleMarkers = []string{
	"keyerror('bvid')",
	"unable to extract initial state",
	"this video may be deleted or geo-restricted",
	"this is a supporter-only video",
}

// IsVideoInaccessibleError 判断 yt-dlp 输出是否属于「视频不可访问」的永久性失败：
// 重试不会成功，调用方应直接标记失败并给出可读原因（避免无意义重试与误导性堆栈文案）。
// 注意：风控（412）与网络类错误不在此列，仍由调用方按可重试路径处理。
func IsVideoInaccessibleError(output string) bool {
	if strings.TrimSpace(output) == "" {
		return false
	}
	lower := strings.ToLower(output)
	for _, marker := range ytdlpInaccessibleMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// DescribeVideoInaccessibleError 返回面向用户的「视频不可访问」原因说明（保留 yt-dlp 原始错误行便于排查）。
func DescribeVideoInaccessibleError(output string) string {
	const base = "视频不可访问（不可下载）：稿件可能已被 UP 主设为仅自己可见、已删除，或仅特定用户（粉丝/充电）可见"
	line := firstYTDLPErrorLine(output)
	if line == "" {
		return base
	}
	return base + "（yt-dlp: " + line + "）"
}

// firstYTDLPErrorLine 取 yt-dlp 输出中第一条 ERROR: 行（去掉前缀并截断过长内容）。
func firstYTDLPErrorLine(output string) string {
	for _, raw := range strings.Split(strings.ReplaceAll(output, "\r", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if len(line) < 6 || !strings.EqualFold(line[:6], "ERROR:") {
			continue
		}
		line = strings.TrimSpace(line[6:])
		if runes := []rune(line); len(runes) > 120 {
			line = string(runes[:120]) + "..."
		}
		return line
	}
	return ""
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
