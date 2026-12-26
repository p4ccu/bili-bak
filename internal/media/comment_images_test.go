package media

import (
	"crypto/md5"
	"encoding/hex"
	"testing"
)

func TestExtensionFromContentType(t *testing.T) {
	cases := []struct {
		contentType string
		want        string
	}{
		{"image/webp", "webp"},
		{"image/webp; charset=binary", "webp"},
		{"image/gif", "gif"},
		{"image/png", "png"},
		{"image/jpeg", "jpg"},
		{"application/octet-stream", "jpg"},
		{"", "jpg"},
	}
	for _, tc := range cases {
		if got := ExtensionFromContentType(tc.contentType); got != tc.want {
			t.Errorf("ExtensionFromContentType(%q) = %q, want %q", tc.contentType, got, tc.want)
		}
	}
}

func TestEmoteTargetURL(t *testing.T) {
	cases := []struct {
		url        string
		wantURL    string
		wantPrefer bool
	}{
		{
			"https://i0.hdslb.com/bfs/emote/abc.png",
			"https://i0.hdslb.com/bfs/emote/abc.webp",
			true,
		},
		{
			"https://i0.hdslb.com/bfs/garb/item/abc.png",
			"https://i0.hdslb.com/bfs/garb/item/abc.webp",
			true,
		},
		{
			"https://i0.hdslb.com/bfs/emote/abc.png?x=1",
			"https://i0.hdslb.com/bfs/emote/abc.png?x=1",
			false,
		},
		{
			"https://i0.hdslb.com/bfs/face/abc.png",
			"https://i0.hdslb.com/bfs/face/abc.png",
			false,
		},
		{
			"https://i0.hdslb.com/bfs/emote/abc.gif",
			"https://i0.hdslb.com/bfs/emote/abc.gif",
			false,
		},
	}
	for _, tc := range cases {
		gotURL, gotPrefer := EmoteTargetURL(tc.url)
		if gotURL != tc.wantURL || gotPrefer != tc.wantPrefer {
			t.Errorf("EmoteTargetURL(%q) = (%q,%v), want (%q,%v)",
				tc.url, gotURL, gotPrefer, tc.wantURL, tc.wantPrefer)
		}
	}
}

func TestEmoteCachePathsLegacyBehavior(t *testing.T) {
	// 审计决策 15：processEmotes 缓存分支对 .gif 仍构造 {base}.webp（保留旧行为）
	got := EmoteCachePaths("abc.gif")
	if got.WebP != "/storage/emotes/abc.webp" || got.Raw != "/storage/emotes/abc.gif" {
		t.Errorf("EmoteCachePaths(gif) = %+v", got)
	}
	got = EmoteCachePaths("abc.webp")
	if got.WebP != "/storage/emotes/abc.webp" || got.Raw != "/storage/emotes/abc.webp" {
		t.Errorf("EmoteCachePaths(webp) = %+v", got)
	}

	// 读取侧 EmoteResolver 对非 webp 返回同一原文件
	resolved := EmoteResolverPaths("abc.gif")
	if resolved.WebP != "/storage/emotes/abc.gif" || resolved.Raw != "/storage/emotes/abc.gif" {
		t.Errorf("EmoteResolverPaths(gif) = %+v", resolved)
	}
	resolved = EmoteResolverPaths("abc.webp")
	if resolved.WebP != "/storage/emotes/abc.webp" || resolved.Raw != "/storage/emotes/abc.webp" {
		t.Errorf("EmoteResolverPaths(webp) = %+v", resolved)
	}
}

func TestCommentPictureAndAvatarURLs(t *testing.T) {
	rawURL := "https://i0.hdslb.com/bfs/new_dyn/abc.png"
	sum := md5.Sum([]byte(rawURL))
	hash := hex.EncodeToString(sum[:])

	pic := CommentPicturePaths(rawURL, "png")
	if pic.WebP != "/storage/comments/"+hash+".webp" || pic.Raw != "/storage/comments/"+hash+".png" {
		t.Errorf("CommentPicturePaths = %+v", pic)
	}
	if got := AvatarURL(rawURL, "jpg"); got != "/storage/avatars/"+hash+".webp" {
		t.Errorf("AvatarURL jpg = %q", got)
	}
	if got := AvatarURL(rawURL, "gif"); got != "/storage/avatars/"+hash+".gif" {
		t.Errorf("AvatarURL gif = %q", got)
	}
}
