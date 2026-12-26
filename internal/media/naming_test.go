package media

import (
	"strings"
	"testing"
)

func TestSanitizeFileName(t *testing.T) {
	long := strings.Repeat("a", 100)
	cjk100 := strings.Repeat("中", 100)
	cjk30 := strings.Repeat("中", 30)
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"illegal replaced", "我的/收藏:test*?", "我的 收藏 test"},
		{"illegal to spaces collapse", `a/b\c:d*e?f"g<h>i|j`, "a b c d e f g h i j"},
		{"special symbols", "a#b%c&d{e}f`g$h!i@j+k=l", "a b c d e f g h i j k l"},
		{"control chars removed", "a\x01\x02b\x7fc", "abc"},
		{"nul becomes space", "a\x00b", "a b"},
		{"whitespace collapsed", "  a \t\n b  ", "a b"},
		{"empty becomes untitled", " \t\n ", "untitled"},
		{"slash only untitled", "/", "untitled"},
		{"ascii truncates 80 bytes", long, strings.Repeat("a", 80)},
		{"cjk 100 runes truncates to 80 chars", cjk100, strings.Repeat("中", 80)},
		{"cjk 30 runes over 80 bytes keeps all", cjk30, cjk30},
		{"episode-like", "第一集 S00E01", "第一集 S00E01"},
	}
	for _, tc := range cases {
		if got := SanitizeFileName(tc.in); got != tc.want {
			t.Errorf("%s: SanitizeFileName(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
}

func TestFormatEpisodeName(t *testing.T) {
	cases := []struct {
		part string
		page int
		want string
	}{
		{"第一集", 1, "第一集 S00E01"},
		{"第二集", 2, "第二集 S00E02"},
		{"", 1, "S00E01"},
		{"", 12, "S00E12"},
		{"x", 100, "x S00E100"},
	}
	for _, tc := range cases {
		if got := EpisodeFileName(tc.part, tc.page); got != tc.want {
			t.Errorf("EpisodeFileName(%q,%d) = %q, want %q", tc.part, tc.page, got, tc.want)
		}
	}
	if got := FormatEpisodeName("", 1); got != " S00E01" {
		t.Errorf("FormatEpisodeName raw = %q, want %q", got, " S00E01")
	}
}
