package queue

import (
	"strconv"
	"strings"
)

// FormatFileSize 将字节数格式化为人类可读文本（B/KB/MB/GB/TB/PB，最多 2 位小数并去尾零）。
// 与 /api/system/info 的 formatBytes 口径一致（1024 进制、0 显示 "0 B"）。
func FormatFileSize(bytes int64) string {
	if bytes <= 0 {
		return "0 B"
	}
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	idx := 0
	v := float64(bytes)
	for v >= 1024 && idx < len(units)-1 {
		v /= 1024
		idx++
	}
	rounded := float64(int64(v*100+0.5)) / 100
	return strconv.FormatFloat(rounded, 'f', -1, 64) + " " + units[idx]
}

// FormatDuration 将秒数格式化为 `H:MM:SS`（不足 1 小时为 `MM:SS`），用于通知文案。
func FormatDuration(seconds int64) string {
	if seconds < 0 {
		seconds = 0
	}
	hours := seconds / 3600
	minutes := (seconds % 3600) / 60
	secs := seconds % 60
	if hours > 0 {
		return strconv.FormatInt(hours, 10) + ":" + pad2(minutes) + ":" + pad2(secs)
	}
	return pad2(minutes) + ":" + pad2(secs)
}

func pad2(v int64) string {
	if v < 0 {
		v = 0
	}
	s := strconv.FormatInt(v, 10)
	if len(s) >= 2 {
		return s
	}
	return "0" + s
}

// htmlEscape 转义 Telegram HTML parse_mode 的动态文本（避免破坏标签）。
func htmlEscape(s string) string {
	replacer := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
	)
	return replacer.Replace(s)
}
