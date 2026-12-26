package queue

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/storage"
)

type telegramCall struct {
	Path     string
	Method   string
	ChatID   string
	Text     string
	ParseMod string
	Disable  string
}

func newTelegramRecorder(t *testing.T, status int, response string) (*httptest.Server, func() []telegramCall) {
	t.Helper()
	var (
		mu    sync.Mutex
		calls []telegramCall
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		mu.Lock()
		calls = append(calls, telegramCall{
			Path:     r.URL.Path,
			Method:   r.Method,
			ChatID:   r.PostForm.Get("chat_id"),
			Text:     r.PostForm.Get("text"),
			ParseMod: r.PostForm.Get("parse_mode"),
			Disable:  r.PostForm.Get("disable_notification"),
		})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, response)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []telegramCall {
		mu.Lock()
		defer mu.Unlock()
		return append([]telegramCall(nil), calls...)
	}
}

func TestTelegramSendHTMLWithCustomAPIURL(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	srv, recorded := newTelegramRecorder(t, http.StatusOK, `{"ok":true,"result":{"message_id":1}}`)

	env.setSetting(t, storage.SettingTelegramBotEnabled, "on")
	env.setSetting(t, storage.SettingTelegramBotToken, "TEST-TOKEN")
	env.setSetting(t, storage.SettingTelegramChatID, "12345")
	env.setSetting(t, storage.SettingTelegramBotAPIURL, srv.URL+"/")

	sender := NewTelegramSender(env.Settings, nil, srv.Client())
	cfg, err := sender.LoadConfig(ctx)
	if err != nil {
		t.Fatalf("LoadConfig 失败: %v", err)
	}
	if !cfg.Enabled || !cfg.Configured() || !cfg.Ready() {
		t.Errorf("配置解析异常: %+v", cfg)
	}
	if cfg.BaseURL() != srv.URL {
		t.Errorf("BaseURL = %q, want %q（应去除尾斜杠）", cfg.BaseURL(), srv.URL)
	}

	sent, err := sender.SendHTML(ctx, "🤖 <b>hello</b>")
	if err != nil || !sent {
		t.Fatalf("SendHTML = (%v,%v), want (true,nil)", sent, err)
	}
	calls := recorded()
	if len(calls) != 1 {
		t.Fatalf("请求次数 = %d, want 1", len(calls))
	}
	call := calls[0]
	if call.Path != "/botTEST-TOKEN/sendMessage" {
		t.Errorf("请求路径 = %q, want /botTEST-TOKEN/sendMessage", call.Path)
	}
	if call.Method != http.MethodPost {
		t.Errorf("请求方法 = %q, want POST", call.Method)
	}
	if call.ChatID != "12345" || call.Text != "🤖 <b>hello</b>" || call.ParseMod != TelegramParseModeHTML {
		t.Errorf("表单字段异常: %+v", call)
	}
	if call.Disable != "" {
		t.Errorf("默认不应设置 disable_notification: %q", call.Disable)
	}
}

func TestTelegramSendMarkdownAndDisableNotification(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	srv, recorded := newTelegramRecorder(t, http.StatusOK, `{"ok":true}`)
	env.setSetting(t, storage.SettingTelegramBotEnabled, "on")
	env.setSetting(t, storage.SettingTelegramBotToken, "TOKEN2")
	env.setSetting(t, storage.SettingTelegramChatID, "999")
	env.setSetting(t, storage.SettingTelegramBotAPIURL, srv.URL)

	sender := NewTelegramSender(env.Settings, nil, srv.Client())
	if sent, err := sender.SendMarkdown(ctx, "*md*"); err != nil || !sent {
		t.Fatalf("SendMarkdown = (%v,%v), want (true,nil)", sent, err)
	}
	if sent, err := sender.SendMessage(ctx, "quiet", TelegramParseModeHTML, true); err != nil || !sent {
		t.Fatalf("SendMessage(quiet) = (%v,%v), want (true,nil)", sent, err)
	}
	calls := recorded()
	if len(calls) != 2 {
		t.Fatalf("请求次数 = %d, want 2", len(calls))
	}
	if calls[0].ParseMod != TelegramParseModeMarkdown {
		t.Errorf("SendMarkdown parse_mode = %q", calls[0].ParseMod)
	}
	if calls[1].Disable != "true" {
		t.Errorf("disable_notification = %q, want true", calls[1].Disable)
	}
}

func TestTelegramDisabledOrUnconfiguredSkipsRequest(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	srv, recorded := newTelegramRecorder(t, http.StatusOK, `{"ok":true}`)
	sender := NewTelegramSender(env.Settings, nil, srv.Client())

	// 1) 未配置任何键：默认 off → 跳过。
	sent, err := sender.SendHTML(ctx, "x")
	if err != nil || sent {
		t.Errorf("未启用 SendHTML = (%v,%v), want (false,nil)", sent, err)
	}
	if enabled, err := sender.Enabled(ctx); err != nil || enabled {
		t.Errorf("Enabled = (%v,%v), want (false,nil)", enabled, err)
	}

	// 2) 开启但缺少 token/chat_id → 跳过。
	env.setSetting(t, storage.SettingTelegramBotEnabled, "on")
	env.setSetting(t, storage.SettingTelegramBotAPIURL, srv.URL)
	sent, err = sender.SendHTML(ctx, "x")
	if err != nil || sent {
		t.Errorf("缺少配置 SendHTML = (%v,%v), want (false,nil)", sent, err)
	}
	if calls := recorded(); len(calls) != 0 {
		t.Errorf("跳过场景不应发起请求，实际 %d 次", len(calls))
	}
}

func TestTelegramFailurePaths(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()

	// HTTP 500 + ok=false。
	srv, _ := newTelegramRecorder(t, http.StatusInternalServerError, `{"ok":false,"description":"Unauthorized"}`)
	env.setSetting(t, storage.SettingTelegramBotEnabled, "on")
	env.setSetting(t, storage.SettingTelegramBotToken, "TOKEN3")
	env.setSetting(t, storage.SettingTelegramChatID, "1")
	env.setSetting(t, storage.SettingTelegramBotAPIURL, srv.URL)
	sender := NewTelegramSender(env.Settings, nil, srv.Client())
	sent, err := sender.SendHTML(ctx, "x")
	if sent || err == nil {
		t.Fatalf("HTTP 500 应失败: sent=%v err=%v", sent, err)
	}
	if !strings.Contains(err.Error(), "HTTP 500") || !strings.Contains(err.Error(), "Unauthorized") {
		t.Errorf("错误信息 = %q, 应包含状态码与 description", err.Error())
	}

	// HTTP 200 但 ok=false。
	srv2, _ := newTelegramRecorder(t, http.StatusOK, `{"ok":false,"description":"chat not found"}`)
	env.setSetting(t, storage.SettingTelegramBotAPIURL, srv2.URL)
	sender2 := NewTelegramSender(env.Settings, nil, srv2.Client())
	sent, err = sender2.SendHTML(ctx, "x")
	if sent || err == nil || !strings.Contains(err.Error(), "chat not found") {
		t.Errorf("ok=false 应失败并带 description: sent=%v err=%v", sent, err)
	}

	// 传输错误：错误信息不得泄露 bot token（日志同样脱敏）。
	const secretToken = "SUPER-SECRET-TOKEN"
	var buf strings.Builder
	log := logger.New(&buf, slog.LevelDebug)
	env.setSetting(t, storage.SettingTelegramBotToken, secretToken)
	env.setSetting(t, storage.SettingTelegramBotAPIURL, "http://127.0.0.1:1") // 立即连接拒绝
	sender3 := NewTelegramSender(env.Settings, log, &http.Client{Timeout: time.Second})
	sent, err = sender3.SendHTML(ctx, "x")
	if sent || err == nil {
		t.Fatalf("连接失败应报错: sent=%v err=%v", sent, err)
	}
	if strings.Contains(err.Error(), secretToken) {
		t.Errorf("错误信息泄露 token: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "[REDACTED]") {
		t.Errorf("错误信息应包含脱敏占位: %q", err.Error())
	}
	if strings.Contains(buf.String(), secretToken) {
		t.Errorf("日志泄露 token: %q", buf.String())
	}
	if !strings.Contains(buf.String(), "[REDACTED]") {
		t.Errorf("日志应记录脱敏后的错误: %q", buf.String())
	}
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var entry logger.Entry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Errorf("日志行不是合法 JSON: %q (%v)", line, err)
		}
	}
}

func TestTelegramConfigHelpers(t *testing.T) {
	if got := (TelegramConfig{}).BaseURL(); got != TelegramDefaultAPIURL {
		t.Errorf("空 APIURL BaseURL = %q, want %q", got, TelegramDefaultAPIURL)
	}
	if got := (TelegramConfig{APIURL: " https://example.test/api/ "}).BaseURL(); got != "https://example.test/api" {
		t.Errorf("BaseURL = %q, want https://example.test/api", got)
	}
	if (TelegramConfig{Token: "t"}).Configured() {
		t.Error("缺少 chat_id 时 Configured 应为 false")
	}
	if !(TelegramConfig{Token: "t", ChatID: "c"}).Configured() {
		t.Error("token+chat_id 齐备 Configured 应为 true")
	}
	if (TelegramConfig{Token: "t", ChatID: "c"}).Ready() {
		t.Error("未启用时 Ready 应为 false")
	}
	if !(TelegramConfig{Enabled: true, Token: "t", ChatID: "c"}).Ready() {
		t.Error("启用且配置齐备时 Ready 应为 true")
	}
}
