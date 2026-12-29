package media

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestBuildVideoAndAudioURLs(t *testing.T) {
	if got := BuildVideoPageURL("bv", "BV1xx411c7mD", 123); got != "https://www.bilibili.com/video/BV1xx411c7mD/" {
		t.Errorf("bv url = %q", got)
	}
	if got := BuildVideoPageURL("av", "", 123); got != "https://www.bilibili.com/video/av123/" {
		t.Errorf("av url = %q", got)
	}
	if got := BuildAudioURL(123); got != "https://www.bilibili.com/audio/au123" {
		t.Errorf("audio url = %q", got)
	}
}

func TestBuildYTDLPArgs(t *testing.T) {
	video := BuildYTDLPVideoArgs(
		"https://www.bilibili.com/video/BV1xx/",
		"/app/storage/app/public/videos/123.part12345.mp4",
		2,
		"/app/storage/app/cookie.txt",
		false,
	)
	wantVideo := []string{
		"-f", "bestvideo+bestaudio/best",
		"--playlist-items", "2",
		"--cookies=/app/storage/app/cookie.txt",
		"-o", "/app/storage/app/public/videos/123.part12345.mp4",
		"https://www.bilibili.com/video/BV1xx/",
	}
	if strings.Join(video, "\x00") != strings.Join(wantVideo, "\x00") {
		t.Errorf("video args = %#v, want %#v", video, wantVideo)
	}

	videoNoCookie := BuildYTDLPVideoArgs("u", "s", 1, "/cookie", true)
	if strings.Join(videoNoCookie, " ") != "-f bestvideo+bestaudio/best --playlist-items 1 -o s u" {
		t.Errorf("video no-cookie args = %v", videoNoCookie)
	}

	audio := BuildYTDLPAudioArgs("https://www.bilibili.com/audio/au123", "videos/au123.mp3", "/cookie.txt", false)
	wantAudio := []string{
		"-f", "bestaudio/best",
		"--playlist-items", "1",
		"--cookies=/cookie.txt",
		"-o", "videos/au123.mp3",
		"https://www.bilibili.com/audio/au123",
	}
	if strings.Join(audio, "\x00") != strings.Join(wantAudio, "\x00") {
		t.Errorf("audio args = %#v, want %#v", audio, wantAudio)
	}

	audioNoCookie := BuildYTDLPAudioArgs("u", "s", "/cookie.txt", true)
	if strings.Join(audioNoCookie, " ") != "-f bestaudio/best --playlist-items 1 -o s u" {
		t.Errorf("audio no-cookie args = %v", audioNoCookie)
	}
}

// 回归：B 站「稿件仅自己可见」等不可访问场景（trueCode 62012）下 yt-dlp 抛 KeyError('bvid')，
// 需识别为永久性不可访问错误并提供可读原因，同时不得误伤 412 风控与普通网络错误。
func TestIsVideoInaccessibleErrorAndDescribe(t *testing.T) {
	const sample = "ERROR: 17MU2zPEcg: An extractor error has occurred. (caused by KeyError('bvid')); " +
		"please report this issue on https://github.com/yt-dlp/yt-dlp/issues?q= , filling out the appropriate " +
		"issue template. Confirm you are on the latest version using yt-dlp -U\n"
	cases := []struct {
		name   string
		output string
		want   bool
	}{
		{"keyerror bvid", sample, true},
		{"unable to extract initial state", "ERROR: Unable to extract initial state\n", true},
		{"deleted or geo-restricted", "ERROR: This video may be deleted or geo-restricted. You might want to try a VPN\n", true},
		{"supporter-only", "ERROR: This is a supporter-only video: xxx\n", true},
		{"412 risk control", "ERROR: Unable to download webpage: HTTP Error 412: Precondition Failed\n", false},
		{"network timeout", "ERROR: network timeout\n", false},
		{"empty", "   \n", false},
		{"other extractor error", "ERROR: [BiliBili] 1: Requested format is not available\n", false},
	}
	for _, tc := range cases {
		if got := IsVideoInaccessibleError(tc.output); got != tc.want {
			t.Errorf("%s: IsVideoInaccessibleError = %v, want %v", tc.name, got, tc.want)
		}
	}

	msg := DescribeVideoInaccessibleError(sample)
	if !strings.Contains(msg, "视频不可访问") {
		t.Errorf("DescribeVideoInaccessibleError = %q, want 含「视频不可访问」", msg)
	}
	if !strings.Contains(msg, "KeyError('bvid')") {
		t.Errorf("DescribeVideoInaccessibleError 应保留 yt-dlp 原始错误行: %q", msg)
	}
	if strings.Contains(msg, "ERROR:") {
		t.Errorf("DescribeVideoInaccessibleError 不应保留 ERROR: 前缀: %q", msg)
	}
	// 无 ERROR 行时回落基础说明；超长行按字符（rune）截断，避免破坏 UTF-8。
	if got := DescribeVideoInaccessibleError("no error line"); !strings.Contains(got, "视频不可访问") || strings.Contains(got, "yt-dlp:") {
		t.Errorf("无错误行时的说明 = %q", got)
	}
	long := "ERROR: " + strings.Repeat("中", 300)
	longMsg := DescribeVideoInaccessibleError(long)
	if !utf8.ValidString(longMsg) || !strings.Contains(longMsg, "...") {
		t.Errorf("超长错误行应 rune 截断并保留 UTF-8: valid=%v", utf8.ValidString(longMsg))
	}
}
