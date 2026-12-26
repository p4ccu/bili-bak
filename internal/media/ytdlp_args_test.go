package media

import (
	"strings"
	"testing"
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
