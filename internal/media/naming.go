package media

import (
	"fmt"
	"strings"
)

// 文件名清洗非法字符集合（逐字符替换为空格）：
// ['/', '\\', ':', '*', '?', '"', '<', '>', '|', "\0", '#', '%', '&', '{', '}', '`', '$', '!', '@', '+', '=']
const sanitizeIllegalChars = "/\\:*?\"<>|\x00#%&{}`$!@+="

// SanitizeFileName 精确复刻 HumanReadableNameService::sanitizeFileName：
//  1. 非法字符替换为空格；
//  2. 移除控制字符 [\x00-\x1F\x7F]；
//  3. 连续空白（ASCII \s）折叠为单个空格并 trim；
//  4. 若字节长度 > 80，则按字符（rune）截取前 80 个（对齐 strlen + mb_substr）；
//  5. 为空返回 "untitled"。
func SanitizeFileName(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		if strings.ContainsRune(sanitizeIllegalChars, r) {
			b.WriteByte(' ')
			continue
		}
		if r <= 0x1F || r == 0x7F {
			continue
		}
		b.WriteRune(r)
	}
	s := collapseASCIIWhitespace(b.String())
	s = strings.Trim(s, " ")
	if len(s) > 80 {
		runes := []rune(s)
		if len(runes) > 80 {
			s = string(runes[:80])
		}
	}
	if s == "" {
		return "untitled"
	}
	return s
}

func collapseASCIIWhitespace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	prevSpace := false
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\v' || r == '\f' {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		b.WriteRune(r)
		prevSpace = false
	}
	return b.String()
}

// FormatEpisodeName 复刻 HumanReadableNameService::formatEpisodeName：
// `{part} S00E{page}`，page 左侧补零到至少 2 位（str_pad 语义，超过 2 位不截断）。
func FormatEpisodeName(part string, page int) string {
	return fmt.Sprintf("%s S00E%02d", part, page)
}

// EpisodeFileName 复刻 processTvSeries 中的 trim(formatEpisodeName(...))：
// part 为空时结果为 `S00E01` 形态（无前导空格）。
func EpisodeFileName(part string, page int) string {
	return strings.TrimSpace(FormatEpisodeName(part, page))
}
