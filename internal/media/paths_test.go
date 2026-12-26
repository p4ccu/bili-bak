package media

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestVideoPathFormulas(t *testing.T) {
	cases := []struct {
		name string
		got  string
		want string
	}{
		{"part cid 12345 page1", VideoPartRelativePath(123, 12345), "videos/123.part12345.mp4"},
		{"part cid 1 degenerate", VideoPartRelativePath(123, 1), "videos/123.mp4"},
		{"part cid 2", VideoPartRelativePath(123, 2), "videos/123.part2.mp4"},
		{"page 1", VideoPageRelativePath(123, 1), "videos/123.mp4"},
		{"page 2", VideoPageRelativePath(123, 2), "videos/123.part2.mp4"},
		{"hash suffix", VideoHashRelativePath("videos/123.part12345.mp4"), "videos/123.part12345.mp4.hash"},
		{"audio", AudioRelativePath(123), "videos/au123.mp3"},
		{"mobile from relative", MobilePathFromSource("videos/123.part12345.mp4"), "videos/123.part12345_mobile.mp4"},
		{"mobile from abs", MobilePathFromSource("/app/storage/app/public/videos/123.part12345.mp4"), "/app/storage/app/public/videos/123.part12345_mobile.mp4"},
		{"mobile no ext", MobilePathFromSource("videos/noext"), "videos/noext"},
		{"cookie file", CookieFilePath("storage/app"), "storage/app/cookie.txt"},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, tc.got, tc.want)
		}
	}
}

func TestVideoPartCandidateOrder(t *testing.T) {
	check := func(label string, got, want []string) {
		t.Helper()
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("%s candidates = %v, want %v", label, got, want)
		}
	}
	check("page1", VideoPartCandidateRelativePaths(123, 12345, 1),
		[]string{"videos/123.mp4", "videos/123.part12345.mp4"})
	check("page2", VideoPartCandidateRelativePaths(123, 12345, 2),
		[]string{"videos/123.mp4", "videos/123.part2.mp4", "videos/123.part12345.mp4"})
	check("cid1", VideoPartCandidateRelativePaths(123, 1, 1), []string{"videos/123.mp4"})
}

func TestCoverFilenameFromURL(t *testing.T) {
	fallbackURL := "https://i0.hdslb.com/bfs/archive/"
	fallbackWant := base64.StdEncoding.EncodeToString([]byte(fallbackURL)) + ".jpg"
	cases := []struct {
		url  string
		want string
	}{
		{"https://i0.hdslb.com/bfs/archive/abc.jpg", "abc.jpg"},
		{"https://i0.hdslb.com/bfs/archive/abc.png", "abc.png"},
		{"https://i0.hdslb.com/bfs/archive/abc-1_2.webp", "abc12.webp"},
		{"https://i0.hdslb.com/bfs/archive/abc?x=1.jpg", "abcx1.jpg"},
		{"https://i0.hdslb.com/bfs/archive/abc.JPG", "abcJPG"},
		{fallbackURL, fallbackWant},
	}
	for _, tc := range cases {
		if got := CoverFilenameFromURL(tc.url); got != tc.want {
			t.Errorf("CoverFilenameFromURL(%q) = %q, want %q", tc.url, got, tc.want)
		}
	}

	if got := CoverRelativePathFromURL("https://i0.hdslb.com/bfs/archive/abc.jpg"); got != "images/abc.jpg" {
		t.Errorf("CoverRelativePathFromURL = %q", got)
	}
	if got := CoverOptimizedRelativePath("abc.jpg"); got != "images/abc.webp" {
		t.Errorf("CoverOptimizedRelativePath(jpg) = %q", got)
	}
	if got := CoverOptimizedRelativePath("abc.PNG"); got != "images/abc.webp" {
		t.Errorf("CoverOptimizedRelativePath(PNG) = %q", got)
	}
	if got := CoverOptimizedRelativePath("abc.gif"); got != "images/abc.gif" {
		t.Errorf("CoverOptimizedRelativePath(gif) = %q", got)
	}
	if got := CoverOptimizedRelativePath("abc.webp"); got != "images/abc.webp" {
		t.Errorf("CoverOptimizedRelativePath(webp) = %q", got)
	}
}
