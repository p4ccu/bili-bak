package media

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

var (
	// yt-dlp 默认进度行示例：
	//   [download]  12.3% of  10.00MiB at  1.23MiB/s ETA 00:12
	//   [download]   0.0% of ~ 10.00MiB at    1.23MiB/s ETA 00:12 (frag 0/10)
	// 使用独立正则分别提取百分比与速度，兼容 "Unknown B/s" 与片段下载后缀。
	ytdlpPercentRe = regexp.MustCompile(`\[download\]\s+([0-9]+(?:\.[0-9]+)?)%`)
	ytdlpSpeedRe   = regexp.MustCompile(`\bat\s+([0-9]+(?:\.[0-9]+)?)\s*([KMGTPE]?i?B)/s`)
)

// ParseYTDLPProgressLine 从 yt-dlp 输出行中解析下载百分比与速度（字节/秒）。
// 仅包含百分比行即返回 ok=true；速度未知（如 "Unknown B/s"）时 speed=0。
func ParseYTDLPProgressLine(line string) (percent float64, speed int64, ok bool) {
	line = strings.TrimSpace(line)
	if line == "" {
		return 0, 0, false
	}
	pm := ytdlpPercentRe.FindStringSubmatch(line)
	if len(pm) < 2 {
		return 0, 0, false
	}
	pct, err := strconv.ParseFloat(pm[1], 64)
	if err != nil || math.IsNaN(pct) || math.IsInf(pct, 0) {
		return 0, 0, false
	}
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	speed = 0
	if sm := ytdlpSpeedRe.FindStringSubmatch(line); len(sm) >= 3 {
		if v, parseErr := strconv.ParseFloat(sm[1], 64); parseErr == nil && !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 {
			mult := speedUnitMultiplier(sm[2])
			if mult > 0 {
				speed = int64(v * mult)
			}
		}
	}
	return pct, speed, true
}

func speedUnitMultiplier(unit string) float64 {
	switch strings.ToUpper(strings.TrimSpace(unit)) {
	case "B":
		return 1
	case "KIB":
		return 1024
	case "KB":
		return 1000
	case "MIB":
		return 1024 * 1024
	case "MB":
		return 1000 * 1000
	case "GIB":
		return 1024 * 1024 * 1024
	case "GB":
		return 1000 * 1000 * 1000
	case "TIB":
		return 1024 * 1024 * 1024 * 1024
	case "TB":
		return 1000 * 1000 * 1000 * 1000
	case "PIB":
		return 1024 * 1024 * 1024 * 1024 * 1024
	case "PB":
		return 1000 * 1000 * 1000 * 1000 * 1000
	default:
		return 0
	}
}
