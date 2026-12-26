package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// Telegram Bot 通知常量（规则 04 §4.3.1）。
const (
	// TelegramDefaultAPIURL 是 telegram_bot_api_url 为空时的回落地址。
	TelegramDefaultAPIURL = "https://api.telegram.org"
	// TelegramParseModeHTML / MarkdownV2 是 sendMessage 的 parse_mode。
	TelegramParseModeHTML     = "HTML"
	TelegramParseModeMarkdown = "MarkdownV2"
	telegramRequestTimeout    = 10 * time.Second
)

// TelegramConfig 是 settings 中的 Telegram 通知配置快照。
type TelegramConfig struct {
	// APIURL 对应 telegram_bot_api_url（空 → TelegramDefaultAPIURL）。
	APIURL  string
	Enabled bool // telegram_bot_enabled == "on"
	Token   string
	ChatID  string
}

// BaseURL 返回实际请求根地址（去尾斜杠，空串回落默认地址）。
func (c TelegramConfig) BaseURL() string {
	base := strings.TrimSpace(c.APIURL)
	if base == "" {
		return TelegramDefaultAPIURL
	}
	return strings.TrimRight(base, "/")
}

// Configured 判断 token 与 chat_id 是否齐备。
func (c TelegramConfig) Configured() bool {
	return strings.TrimSpace(c.Token) != "" && strings.TrimSpace(c.ChatID) != ""
}

// Ready 判断通知可用（已启用且配置齐备）。
func (c TelegramConfig) Ready() bool {
	return c.Enabled && c.Configured()
}

// TelegramSender 读取 settings 中的 Telegram 配置并通过 Bot API 发送消息。
// 未启用（telegram_bot_enabled != "on"）或未配置时跳过发送并记日志（不发请求）。
type TelegramSender struct {
	settings *storage.SettingsRepo
	log      *logger.Logger
	client   *http.Client
	now      func() time.Time
}

// NewTelegramSender 构造 Telegram 发送器；client 为 nil 时使用 10s 超时的默认 client。
func NewTelegramSender(settings *storage.SettingsRepo, log *logger.Logger, client *http.Client) *TelegramSender {
	if client == nil {
		client = &http.Client{Timeout: telegramRequestTimeout}
	}
	return &TelegramSender{settings: settings, log: log, client: client, now: time.Now}
}

// SetClock 注入时钟（测试用）。
func (s *TelegramSender) SetClock(now func() time.Time) {
	if now != nil {
		s.now = now
	}
}

// SetHTTPClient 覆盖 HTTP 客户端（测试用）。
func (s *TelegramSender) SetHTTPClient(client *http.Client) {
	if client != nil {
		s.client = client
	}
}

// LoadConfig 从 settings 读取 Telegram 配置（缺失键回落默认值）。
func (s *TelegramSender) LoadConfig(ctx context.Context) (TelegramConfig, error) {
	cfg := TelegramConfig{}
	if s.settings == nil {
		return cfg, errors.New("queue: TelegramSender 缺少 SettingsRepo")
	}
	if v, ok, err := s.settings.GetString(ctx, storage.SettingTelegramBotEnabled); err != nil {
		return cfg, err
	} else if ok {
		cfg.Enabled = v == "on"
	}
	if v, ok, err := s.settings.GetString(ctx, storage.SettingTelegramBotToken); err != nil {
		return cfg, err
	} else if ok {
		cfg.Token = strings.TrimSpace(v)
	}
	if v, ok, err := s.settings.GetString(ctx, storage.SettingTelegramChatID); err != nil {
		return cfg, err
	} else if ok {
		cfg.ChatID = strings.TrimSpace(v)
	}
	if v, ok, err := s.settings.GetString(ctx, storage.SettingTelegramBotAPIURL); err != nil {
		return cfg, err
	} else if ok {
		cfg.APIURL = strings.TrimSpace(v)
	}
	return cfg, nil
}

// Enabled 返回 telegram_bot_enabled 是否为 "on"。
func (s *TelegramSender) Enabled(ctx context.Context) (bool, error) {
	cfg, err := s.LoadConfig(ctx)
	if err != nil {
		return false, err
	}
	return cfg.Enabled, nil
}

// SendHTML 以 parse_mode=HTML 发送消息。返回 (是否已发送, error)：
//   - 未启用/未配置 → (false, nil) 并记日志；
//   - 请求失败/响应非 ok → (false, error)（错误信息已脱敏，不含 token）。
func (s *TelegramSender) SendHTML(ctx context.Context, text string) (bool, error) {
	return s.SendMessage(ctx, text, TelegramParseModeHTML, false)
}

// SendMarkdown 以 parse_mode=MarkdownV2 发送消息。
func (s *TelegramSender) SendMarkdown(ctx context.Context, text string) (bool, error) {
	return s.SendMessage(ctx, text, TelegramParseModeMarkdown, false)
}

// SendMessage 调用 POST {botUrl}/bot{token}/sendMessage（表单 chat_id/text/parse_mode/disable_notification）。
func (s *TelegramSender) SendMessage(ctx context.Context, text, parseMode string, disableNotification bool) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg, err := s.LoadConfig(ctx)
	if err != nil {
		return false, err
	}
	if !cfg.Enabled {
		s.logInfo("queue: Telegram 未启用，跳过消息发送")
		return false, nil
	}
	if !cfg.Configured() {
		s.logWarn("queue: Telegram 已启用但缺少 token 或 chat_id，跳过消息发送")
		return false, nil
	}

	form := url.Values{}
	form.Set("chat_id", cfg.ChatID)
	form.Set("text", text)
	if mode := strings.TrimSpace(parseMode); mode != "" {
		form.Set("parse_mode", mode)
	}
	if disableNotification {
		form.Set("disable_notification", "true")
	}
	endpoint := cfg.BaseURL() + "/bot" + cfg.Token + "/sendMessage"

	callCtx, cancel := context.WithTimeout(ctx, telegramRequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return false, sanitizeTelegramError(err, cfg.Token)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := s.client.Do(req)
	if err != nil {
		sanitized := sanitizeTelegramError(err, cfg.Token)
		s.logError("queue: Telegram 消息发送失败", "error", sanitized.Error())
		return false, sanitized
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if readErr != nil {
		sanitized := sanitizeTelegramError(readErr, cfg.Token)
		s.logError("queue: Telegram 响应读取失败", "error", sanitized.Error())
		return false, sanitized
	}
	var payload struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	_ = json.Unmarshal(body, &payload)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !payload.OK {
		err := fmt.Errorf("telegram: sendMessage 失败（HTTP %d）: %s",
			resp.StatusCode, sanitizeTelegramText(payload.Description, cfg.Token))
		s.logError("queue: Telegram 消息发送失败", "status", resp.StatusCode)
		return false, err
	}
	s.logInfo("queue: Telegram 消息发送成功", "chat_id", cfg.ChatID)
	return true, nil
}

// sanitizeTelegramError 从错误文本中抹去 bot token（避免泄露到日志/go_jobs.last_error）。
func sanitizeTelegramError(err error, token string) error {
	if err == nil {
		return nil
	}
	msg := sanitizeTelegramText(err.Error(), token)
	return errors.New(msg)
}

func sanitizeTelegramText(text, token string) string {
	if token == "" || text == "" {
		return text
	}
	return strings.ReplaceAll(text, token, "[REDACTED]")
}

func (s *TelegramSender) logInfo(msg string, args ...any) {
	if s.log != nil {
		s.log.Info(msg, args...)
	}
}

func (s *TelegramSender) logWarn(msg string, args ...any) {
	if s.log != nil {
		s.log.Warn(msg, args...)
	}
}

func (s *TelegramSender) logError(msg string, args ...any) {
	if s.log != nil {
		s.log.Error(msg, args...)
	}
}

// TestConnection 使用显式 token/chatID/botURL 执行 getMe + sendMessage（供
// POST /api/settings/test-telegram 复用真实 Telegram 发送器）。
// botURL 为 nil 时回落 https://api.telegram.org；显式空串按旧版语义不回落。
func (s *TelegramSender) TestConnection(ctx context.Context, token, chatID string, botURL *string) (bool, error) {
	base := TelegramDefaultAPIURL
	if botURL != nil {
		base = *botURL
	}
	if ctx == nil {
		ctx = context.Background()
	}
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	getURL := base + "/bot" + token + "/getMe"
	req, err := http.NewRequestWithContext(callCtx, http.MethodGet, getURL, nil)
	if err != nil {
		return false, nil
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return false, sanitizeTelegramError(err, token)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false, nil
	}
	var getResp struct {
		OK bool `json:"ok"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&getResp); err != nil || !getResp.OK {
		return false, nil
	}

	form := url.Values{}
	form.Set("chat_id", chatID)
	form.Set("text", "Test Message - Your Telegram Bot has been connected successfully!")
	postURL := base + "/bot" + token + "/sendMessage"
	postReq, err := http.NewRequestWithContext(callCtx, http.MethodPost, postURL, strings.NewReader(form.Encode()))
	if err != nil {
		return false, nil
	}
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postResp, err := s.client.Do(postReq)
	if err != nil {
		return false, sanitizeTelegramError(err, token)
	}
	defer postResp.Body.Close()
	return postResp.StatusCode >= 200 && postResp.StatusCode < 300, nil
}
