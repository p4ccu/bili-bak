package logger

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRingBufferCircularAndCapacity(t *testing.T) {
	var out bytes.Buffer
	l := New(&out, slog.LevelInfo)

	total := RingCapacity + 37
	for i := 0; i < total; i++ {
		l.Info("entry", "seq", i)
	}

	snap := l.Snapshot()
	if len(snap) != RingCapacity {
		t.Fatalf("Snapshot() len = %d, want %d", len(snap), RingCapacity)
	}
	if got := snap[0].Attrs["seq"]; got != int64(total-RingCapacity) {
		t.Errorf("最旧条目 seq = %v, want %d", got, total-RingCapacity)
	}
	if got := snap[len(snap)-1].Attrs["seq"]; got != int64(total-1) {
		t.Errorf("最新条目 seq = %v, want %d", got, total-1)
	}

	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if len(lines) != total {
		t.Fatalf("stdout 行数 = %d, want %d", len(lines), total)
	}
	var first Entry
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatalf("stdout 行不是合法 JSON: %v", err)
	}
	if first.Message != "entry" || first.Level != "info" {
		t.Errorf("首行 = %+v", first)
	}
}

func TestRedaction(t *testing.T) {
	var out bytes.Buffer
	l := New(&out, slog.LevelInfo)

	l.Info("login failed",
		"password", "hunter2",
		"cookie", "SESSDATA=cookie-secret-value; bili_jct=csrf-secret",
		"app_key", "super-secret-key",
		"sso_client_secret", "client-s3cr3t",
		"telegram_bot_token", "12345:TOKEN-VALUE",
		"Authorization", "Bearer bearer-secret",
		"nested", map[string]any{
			"mail_config": map[string]any{"password": "smtp-pw", "host": "smtp.example"},
		},
		"note", "header Authorization: Bearer xyz SESSDATA=abc123; DedeUserID=42",
	)
	l.Error("raw SESSDATA=rawsecret; bili_jct=rawcsrf password=rawpw")

	snap := l.Snapshot()
	if len(snap) != 2 {
		t.Fatalf("snapshot len = %d", len(snap))
	}
	info := snap[0]
	if info.Attrs["password"] != redactedValue || info.Attrs["cookie"] != redactedValue {
		t.Errorf("敏感键未脱敏: %+v", info.Attrs)
	}
	if info.Attrs["app_key"] != redactedValue || info.Attrs["sso_client_secret"] != redactedValue {
		t.Errorf("密钥键未脱敏: %+v", info.Attrs)
	}
	if info.Attrs["telegram_bot_token"] != redactedValue || info.Attrs["Authorization"] != redactedValue {
		t.Errorf("token/Authorization 未脱敏: %+v", info.Attrs)
	}
	nested := info.Attrs["nested"].(map[string]any)["mail_config"].(map[string]any)
	if nested["password"] != redactedValue {
		t.Errorf("嵌套 password 未脱敏: %+v", nested)
	}
	if nested["host"] != "smtp.example" {
		t.Errorf("非敏感字段被误改: %+v", nested)
	}
	if note := info.Attrs["note"].(string); strings.Contains(note, "xyz") || strings.Contains(note, "abc123") || strings.Contains(note, "42") {
		t.Errorf("文本属性未脱敏: %q", note)
	}

	msg := snap[1].Message
	if strings.Contains(msg, "rawsecret") || strings.Contains(msg, "rawcsrf") || strings.Contains(msg, "rawpw") {
		t.Errorf("日志消息未脱敏: %q", msg)
	}
	if !strings.Contains(msg, "password="+redactedValue) {
		t.Errorf("日志消息缺少脱敏占位: %q", msg)
	}

	all := out.String()
	for _, secret := range []string{
		"hunter2", "cookie-secret-value", "csrf-secret", "super-secret-key",
		"client-s3cr3t", "TOKEN-VALUE", "bearer-secret", "smtp-pw", "xyz", "abc123",
		"rawsecret", "rawcsrf", "rawpw",
	} {
		if strings.Contains(all, secret) {
			t.Errorf("stdout 泄漏敏感值 %q: %s", secret, all)
		}
	}
}

func TestWithAttrsAndGroup(t *testing.T) {
	l := New(io.Discard, slog.LevelDebug)

	child := l.With("service", "api", "api_key", "k-secret").WithGroup("http")
	child.Debug("request", "method", "GET", "header_token", "t-secret")

	snap := l.Snapshot()
	if len(snap) != 1 {
		t.Fatalf("snapshot len = %d", len(snap))
	}
	e := snap[0]
	if e.Level != "debug" {
		t.Errorf("level = %q, want debug", e.Level)
	}
	if e.Attrs["service"] != "api" {
		t.Errorf("预置属性丢失: %+v", e.Attrs)
	}
	if e.Attrs["api_key"] != redactedValue {
		t.Errorf("api_key 未脱敏: %+v", e.Attrs)
	}
	if e.Attrs["http.method"] != "GET" {
		t.Errorf("group 属性 = %+v, want http.method=GET", e.Attrs)
	}
	if e.Attrs["http.header_token"] != redactedValue {
		t.Errorf("group 内敏感键未脱敏: %+v", e.Attrs)
	}
}

func TestConcurrentWritesAndSubscriptionBroadcast(t *testing.T) {
	l := New(io.Discard, slog.LevelInfo)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	const subscriberCount = 4
	var received atomic.Int64
	var subWG sync.WaitGroup
	unsubs := make([]func(), 0, subscriberCount)
	done := make(chan struct{})

	for i := 0; i < subscriberCount; i++ {
		ch, unsub := l.Subscribe(ctx)
		unsubs = append(unsubs, unsub)
		subWG.Add(1)
		go func(ch <-chan Entry) {
			defer subWG.Done()
			for {
				select {
				case _, ok := <-ch:
					if !ok {
						return
					}
					received.Add(1)
				case <-done:
					return
				}
			}
		}(ch)
	}

	// 并发读取 Snapshot（与写入竞争），结束后快照必须完整。
	snapshotDone := make(chan struct{})
	go func() {
		defer close(snapshotDone)
		for {
			select {
			case <-done:
				return
			default:
				_ = l.Snapshot()
			}
		}
	}()

	const writers = 12
	const perWriter = 40
	var writeWG sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < writers; i++ {
		writeWG.Add(1)
		go func(id int) {
			defer writeWG.Done()
			<-start
			for j := 0; j < perWriter; j++ {
				l.Info("concurrent", "writer", id, "seq", j, "password", "secret")
			}
		}(i)
	}
	close(start)
	writeWG.Wait()

	deadline := time.Now().Add(2 * time.Second)
	for received.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	close(done)
	subWG.Wait()
	<-snapshotDone

	snap := l.Snapshot()
	if len(snap) != writers*perWriter {
		t.Fatalf("Snapshot() len = %d, want %d", len(snap), writers*perWriter)
	}
	for _, e := range snap {
		if e.Attrs["password"] != redactedValue {
			t.Fatalf("并发日志泄漏敏感值: %+v", e.Attrs)
		}
	}
	if received.Load() == 0 {
		t.Error("订阅者未收到任何广播日志")
	}

	// 取消函数幂等，退订后通道关闭。
	for _, unsub := range unsubs {
		unsub()
		unsub()
	}
	cancel()
}

func TestSubscribeCancelAndSlowConsumer(t *testing.T) {
	l := New(io.Discard, slog.LevelInfo)

	// 慢消费者（从不读取）：写入 1000 条不得被阻塞。
	_, slowUnsub := l.Subscribe(context.Background())
	defer slowUnsub()

	floodDone := make(chan struct{})
	go func() {
		for i := 0; i < 1000; i++ {
			l.Info("flood", "i", i)
		}
		close(floodDone)
	}()
	select {
	case <-floodDone:
	case <-time.After(3 * time.Second):
		t.Fatal("慢订阅者阻塞了日志写入")
	}

	// ctx 取消后订阅通道自动关闭。
	ctx, cancel := context.WithCancel(context.Background())
	ch, unsub := l.Subscribe(ctx)
	defer unsub()
	cancel()

	deadline := time.Now().Add(time.Second)
	for {
		_, ok := <-ch
		if !ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("ctx 取消后订阅通道未关闭")
		}
	}
}

// 回归：环形缓冲内容版本号在写入日志与 Clear 时递增（供 /api/system/logs 短缓存判断内容未变）。
func TestLoggerVersionIncrementsOnPushAndClear(t *testing.T) {
	l := New(io.Discard, slog.LevelInfo)
	v0 := l.Version()
	l.Info("first")
	v1 := l.Version()
	if v1 <= v0 {
		t.Fatalf("写入日志后版本应递增: %d -> %d", v0, v1)
	}
	l.Clear()
	v2 := l.Version()
	if v2 <= v1 {
		t.Fatalf("Clear 后版本应递增: %d -> %d", v1, v2)
	}
	if got := (&Logger{}).Version(); got != 0 {
		t.Errorf("零值 Logger.Version() = %d, want 0", got)
	}
}
