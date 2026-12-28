package media

import (
	"sync"
	"time"
)

// DownloadProgress 是单个视频分 P 的实时下载进度快照（仅内存保存，不修改 legacy 表结构）。
type DownloadProgress struct {
	Percent    float64 // 0-100
	Speed      int64   // 字节/秒
	Downloaded int64   // 已下载字节（yt-dlp 输出可得时）
	Total      int64   // 总字节（yt-dlp 输出可得时）
	UpdatedAt  time.Time
}

// DownloadProgressTracker 是线程安全的实时下载进度表（键为 video_part_id）。
type DownloadProgressTracker struct {
	mu    sync.RWMutex
	items map[int64]DownloadProgress
}

// NewDownloadProgressTracker 构造空进度表。
func NewDownloadProgressTracker() *DownloadProgressTracker {
	return &DownloadProgressTracker{items: make(map[int64]DownloadProgress)}
}

var defaultDownloadProgress = NewDownloadProgressTracker()

// DefaultDownloadProgress 返回全局默认进度表（Worker 写入、HTTP 服务读取共享同一实例）。
func DefaultDownloadProgress() *DownloadProgressTracker {
	return defaultDownloadProgress
}

// Start 标记某分 P 开始下载（进度归零）。
func (t *DownloadProgressTracker) Start(partID int64) {
	if t == nil || partID <= 0 {
		return
	}
	t.mu.Lock()
	t.items[partID] = DownloadProgress{Percent: 0, UpdatedAt: time.Now()}
	t.mu.Unlock()
}

// Set 更新某分 P 的下载进度。
func (t *DownloadProgressTracker) Set(partID int64, p DownloadProgress) {
	if t == nil || partID <= 0 {
		return
	}
	if p.UpdatedAt.IsZero() {
		p.UpdatedAt = time.Now()
	}
	if p.Percent < 0 {
		p.Percent = 0
	}
	if p.Percent > 100 {
		p.Percent = 100
	}
	if p.Speed < 0 {
		p.Speed = 0
	}
	t.mu.Lock()
	t.items[partID] = p
	t.mu.Unlock()
}

// Delete 清除某分 P 的下载进度（下载结束/失败后调用）。
func (t *DownloadProgressTracker) Delete(partID int64) {
	if t == nil || partID <= 0 {
		return
	}
	t.mu.Lock()
	delete(t.items, partID)
	t.mu.Unlock()
}

// Get 读取某分 P 的当前下载进度。
func (t *DownloadProgressTracker) Get(partID int64) (DownloadProgress, bool) {
	if t == nil || partID <= 0 {
		return DownloadProgress{}, false
	}
	t.mu.RLock()
	p, ok := t.items[partID]
	t.mu.RUnlock()
	return p, ok
}

// Snapshot 返回当前全部进度副本（测试/诊断用）。
func (t *DownloadProgressTracker) Snapshot() map[int64]DownloadProgress {
	if t == nil {
		return nil
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make(map[int64]DownloadProgress, len(t.items))
	for k, v := range t.items {
		out[k] = v
	}
	return out
}
