package jobs

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/p4ccu/bili-bak/internal/logger"
)

// TestHorizonSnapshotLogWording 校验定时维护任务日志适配 Go 架构（不再出现 horizon/Redis 字样）。
func TestHorizonSnapshotLogWording(t *testing.T) {
	log := logger.New(io.Discard, slog.LevelInfo)
	d := &Deps{Logger: log}
	if err := d.handleHorizonSnapshot(context.Background(), nil); err != nil {
		t.Fatalf("handleHorizonSnapshot 失败: %v", err)
	}
	entries := log.Snapshot()
	if len(entries) == 0 {
		t.Fatal("未写入任何日志")
	}
	msg := entries[len(entries)-1].Message
	want := "jobs: 队列监控快照已记录（go_jobs）"
	if msg != want {
		t.Fatalf("日志消息 = %q, want %q", msg, want)
	}
	for _, banned := range []string{"horizon", "Redis", "redis", "Laravel", "PHP"} {
		if strings.Contains(msg, banned) {
			t.Errorf("日志仍含旧架构字样 %q: %s", banned, msg)
		}
	}
}
