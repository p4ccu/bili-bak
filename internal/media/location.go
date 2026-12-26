// Package media 承载 Phase 3 引擎 2 的媒体处理能力（零前端改动、零物理路径变更）：
//   - 物理路径与命名公式（videos/images/comments/avatars/emotes/danmaku/medias）
//   - 6 类下载过滤规则（含已确认审计修复：120min、size_exclude MB、name_exclude 提前）
//   - 外部进程组管控（yt-dlp / ffmpeg：exec.CommandContext + Setpgid，取消时杀整组）
//   - FFmpeg/QSV 移动端转码、WebP 图片优化、磁盘弹幕原子存储与 Emby 硬链接树
//
// 契约来源：docs/refactor/business_rules.md、docs/refactor/rules/01_bilibili_client.md、
// docs/refactor/rules/02_sync_and_storage.md、docs/refactor/rules/03_comments_danmaku.md。
//
// 本包不访问数据库连接本身（磁盘弹幕的 danmaku_files / danmaku 适配器只接收 *sql.DB），
// 不修改任何既有业务表结构，也不感知 HTTP / 前端。
package media

import (
	"sync"
	"time"
	_ "time/tzdata"
)

var (
	defaultLocationMu sync.RWMutex
	defaultLocation   = loadLocation("Asia/Shanghai")
)

func loadLocation(name string) *time.Location {
	if loc, err := time.LoadLocation(name); err == nil {
		return loc
	}
	return time.UTC
}

// DefaultLocation 返回媒体层默认时区（对齐旧版 config('app.timezone')：Asia/Shanghai）。
func DefaultLocation() *time.Location {
	defaultLocationMu.RLock()
	defer defaultLocationMu.RUnlock()
	return defaultLocation
}

// SetDefaultLocation 注入应用时区（main 可用 cfg.AppTimezone 解析后的 Location 调用）。
func SetDefaultLocation(loc *time.Location) {
	if loc == nil {
		return
	}
	defaultLocationMu.Lock()
	defaultLocation = loc
	defaultLocationMu.Unlock()
}
