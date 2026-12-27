package service

import (
	"strings"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// TestFormatLogEntryGoFormat 校验日志行为新架构表述：
// `[2026-12-27 23:57:00] INFO: message key=value`，不再输出 Laravel 的 production 通道前缀。
func TestFormatLogEntryGoFormat(t *testing.T) {
	loc := storage.DefaultLocation()
	ts := time.Date(2026, 12, 27, 23, 57, 0, 0, loc)
	line := FormatLogEntry(logger.Entry{
		Time:    ts,
		Level:   "info",
		Message: "jobs: 队列监控快照已记录（go_jobs）",
		Attrs:   map[string]any{"task": "horizon_snapshot", "count": 3},
	})
	want := "[2026-12-27 23:57:00] INFO: jobs: 队列监控快照已记录（go_jobs） count=3 task=horizon_snapshot"
	if line != want {
		t.Fatalf("FormatLogEntry = %q, want %q", line, want)
	}
	if strings.Contains(line, "production.") {
		t.Fatalf("不应再包含 Laravel production 通道前缀: %q", line)
	}
	if got := FormatLogEntry(logger.Entry{Time: ts, Level: "error", Message: "boom"}); got != "[2026-12-27 23:57:00] ERROR: boom" {
		t.Fatalf("ERROR 行格式异常: %q", got)
	}
}
