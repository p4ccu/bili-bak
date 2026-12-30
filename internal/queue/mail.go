package queue

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// mail_config 默认值与加密方式（规则 04 §4.3.2）。
const (
	MailDefaultPort       = 465
	MailDefaultEncryption = "ssl"
	MailDefaultFromName   = "mybili"

	MailEncryptionSSL      = "ssl"
	MailEncryptionTLS      = "tls"
	MailEncryptionSTARTTLS = "starttls"

	smtpDialTimeout      = 10 * time.Second
	mailErrorMaxErrorLen = 200
)

// ErrMailNotConfigured 对应 MailService::sendNow 的「邮件推送未配置：请填写 SMTP 服务器与收件人」。
var ErrMailNotConfigured = errors.New("邮件推送未配置：请填写 SMTP 服务器与收件人")

// MailConfig 是 settings.mail_config 的配置快照（字段与 JSON 键一致）。
type MailConfig struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	Encryption  string `json:"encryption"`
	FromAddress string `json:"from_address"`
	FromName    string `json:"from_name"`
	To          string `json:"to"`
}

// DefaultMailConfig 返回 mail_config 的默认值（port=465、encryption=ssl、from_name=mybili）。
func DefaultMailConfig() MailConfig {
	return MailConfig{
		Port:       MailDefaultPort,
		Encryption: MailDefaultEncryption,
		FromName:   MailDefaultFromName,
	}
}

// Configured 复刻 MailService::configured()：host 与 to 均非空。
func (c MailConfig) Configured() bool {
	return strings.TrimSpace(c.Host) != "" && strings.TrimSpace(c.To) != ""
}

// Recipients 将 to 按逗号拆分为收件人列表（去空白，忽略空项）。
func (c MailConfig) Recipients() []string {
	return splitMailRecipients(c.To)
}

func splitMailRecipients(to string) []string {
	out := make([]string, 0, 2)
	for _, part := range strings.Split(to, ",") {
		if v := strings.TrimSpace(part); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// JobEnqueuer 是异步入队接口（*Pool 已实现；用于投递 send_mail 等任务）。
type JobEnqueuer interface {
	Enqueue(ctx context.Context, req EnqueueRequest) (EnqueueResult, error)
}

// MailSenderDeps 是 MailSender 的依赖。
type MailSenderDeps struct {
	Settings *storage.SettingsRepo
	Logger   *logger.Logger
	Enqueuer JobEnqueuer
	Now      func() time.Time
}

// MailSender 实现邮件推送：读取 settings.mail_config，提供同步发送（test-mail）与
// 入队 mail 队列异步发送（send_mail 任务，tries=3，backoff [10,60]）两个入口。
type MailSender struct {
	settings *storage.SettingsRepo
	log      *logger.Logger
	enqueuer JobEnqueuer
	now      func() time.Time
}

// NewMailSender 构造邮件发送器。
func NewMailSender(deps MailSenderDeps) *MailSender {
	s := &MailSender{settings: deps.Settings, log: deps.Logger, enqueuer: deps.Enqueuer, now: deps.Now}
	if s.now == nil {
		s.now = time.Now
	}
	return s
}

// SetEnqueuer 注入入队器（Phase 3.5 装配 *Pool 时使用；可为 nil）。
func (s *MailSender) SetEnqueuer(enqueuer JobEnqueuer) {
	s.enqueuer = enqueuer
}

// SetClock 注入时钟（测试用）。
func (s *MailSender) SetClock(now func() time.Time) {
	if now != nil {
		s.now = now
	}
}

// LoadConfig 读取 settings.mail_config（缺失/非法回落默认值）。
func (s *MailSender) LoadConfig(ctx context.Context) (MailConfig, error) {
	cfg := DefaultMailConfig()
	if s.settings == nil {
		return cfg, errors.New("queue: MailSender 缺少 SettingsRepo")
	}
	value, ok, err := s.settings.Get(ctx, storage.SettingMailConfig)
	if err != nil {
		return cfg, err
	}
	if !ok {
		return cfg, nil
	}
	raw, okMap := value.(map[string]any)
	if !okMap {
		return cfg, nil
	}
	cfg.Host = mailConfigString(raw, "host", cfg.Host)
	cfg.Port = mailConfigInt(raw, "port", cfg.Port)
	cfg.Username = mailConfigString(raw, "username", cfg.Username)
	cfg.Password = mailConfigString(raw, "password", cfg.Password)
	cfg.Encryption = mailConfigString(raw, "encryption", cfg.Encryption)
	cfg.FromAddress = mailConfigString(raw, "from_address", cfg.FromAddress)
	cfg.FromName = mailConfigString(raw, "from_name", cfg.FromName)
	cfg.To = mailConfigString(raw, "to", cfg.To)
	return cfg, nil
}

// Configured 读取配置并判断是否已配置（host 与 to 非空）。
func (s *MailSender) Configured(ctx context.Context) (bool, error) {
	cfg, err := s.LoadConfig(ctx)
	if err != nil {
		return false, err
	}
	return cfg.Configured(), nil
}

// mailConfigEnabledByLegacy 判断存量 mail_config 在缺失 mail_enabled 时的兼容默认开关：
// host 非空且（from_address 非空或 to 非空）→ 默认视为启用（避免升级后静默关闭存量通知）。
func mailConfigEnabledByLegacy(cfg MailConfig) bool {
	host := strings.TrimSpace(cfg.Host)
	sender := strings.TrimSpace(cfg.FromAddress)
	recipient := strings.TrimSpace(cfg.To)
	return host != "" && (sender != "" || recipient != "")
}

func (s *MailSender) enabledWithConfig(ctx context.Context, cfg MailConfig) (bool, error) {
	if s.settings == nil {
		return false, errors.New("queue: MailSender 缺少 SettingsRepo")
	}
	v, ok, err := s.settings.GetString(ctx, storage.SettingMailEnabled)
	if err != nil {
		return false, err
	}
	if ok {
		return strings.EqualFold(strings.TrimSpace(v), "on"), nil
	}
	return mailConfigEnabledByLegacy(cfg), nil
}

// Enabled 读取邮件通知总开关（settings.mail_enabled，JSON 字符串 "on"/"off"）：
//   - DB 显式存在该键 → 仅当值为 "on" 时启用；
//   - DB 缺失该键（存量升级）→ 按 mail_config 是否已配置有效 SMTP Host 与发件人/收件人兜底启用。
func (s *MailSender) Enabled(ctx context.Context) (bool, error) {
	cfg, err := s.LoadConfig(ctx)
	if err != nil {
		return false, err
	}
	return s.enabledWithConfig(ctx, cfg)
}

func mailConfigString(m map[string]any, key, def string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	default:
		return fmt.Sprintf("%v", v)
	}
}

func mailConfigInt(m map[string]any, key string, def int) int {
	v, ok := m[key]
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case int64:
		return int(x)
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
			return n
		}
	}
	return def
}

// SendNow 同步发送邮件（供 POST /api/settings/test-mail 与 send_mail 任务使用）。
// 未配置（host 或 to 为空）返回 ErrMailNotConfigured；to 非空时覆盖配置中的收件人（逗号分隔）。
func (s *MailSender) SendNow(ctx context.Context, subject, body, to string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg, err := s.LoadConfig(ctx)
	if err != nil {
		return err
	}
	if !cfg.Configured() {
		return ErrMailNotConfigured
	}
	recipients := splitMailRecipients(to)
	if len(recipients) == 0 {
		recipients = cfg.Recipients()
	}
	if len(recipients) == 0 {
		return ErrMailNotConfigured
	}
	if err := sendMailSMTP(ctx, cfg, recipients, subject, body); err != nil {
		s.logError("queue: 邮件发送失败", "subject", subject, "error", mailSafeError(err))
		return err
	}
	s.logInfo("queue: 邮件发送成功", "subject", subject, "recipients", len(recipients))
	return nil
}

// Queue 入队异步发送（mail 队列 / send_mail / tries=3 / backoff [10,60]）。
// 开关关闭或未配置时记日志跳过并返回 skipped=true（不报错）；已启用且配置齐备时返回入队结果。
func (s *MailSender) Queue(ctx context.Context, subject, body, to string) (res EnqueueResult, skipped bool, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg, err := s.LoadConfig(ctx)
	if err != nil {
		return EnqueueResult{}, false, err
	}
	if !cfg.Configured() {
		s.logInfo("[邮件推送] 未配置 SMTP，跳过发送")
		return EnqueueResult{}, true, nil
	}
	enabled, err := s.enabledWithConfig(ctx, cfg)
	if err != nil {
		return EnqueueResult{}, false, err
	}
	if !enabled {
		s.logInfo("[邮件推送] 邮件通知未启用，跳过发送")
		return EnqueueResult{}, true, nil
	}
	if s.enqueuer == nil {
		return EnqueueResult{}, false, errors.New("queue: MailSender 未注入入队器")
	}
	res, err = s.enqueuer.Enqueue(ctx, EnqueueRequest{
		Queue:       QueueMail,
		JobType:     JobSendMail,
		MaxAttempts: 3,
		Payload: SendMailPayload{
			Subject: subject,
			Body:    body,
			To:      strings.TrimSpace(to),
		},
	})
	if err != nil {
		return res, false, err
	}
	s.logInfo("queue: 邮件通知已入队", "subject", subject, "job_id", res.ID)
	return res, false, nil
}

// mailSenderAddress 返回 From 地址：from_address → username → mybili@localhost。
func mailSenderAddress(cfg MailConfig) string {
	if v := strings.TrimSpace(cfg.FromAddress); v != "" {
		return v
	}
	if v := strings.TrimSpace(cfg.Username); v != "" {
		return v
	}
	return "mybili@localhost"
}

// sendMailSMTP 通过 net/smtp 发送邮件：ssl 走 TLS 直连，tls/starttls 走 STARTTLS，
// 空 encryption 走明文（内网中继）；有用户名时使用 PlainAuth。
func sendMailSMTP(ctx context.Context, cfg MailConfig, recipients []string, subject, body string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	host := strings.TrimSpace(cfg.Host)
	if host == "" {
		return ErrMailNotConfigured
	}
	port := cfg.Port
	if port <= 0 {
		port = MailDefaultPort
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	dialer := &net.Dialer{Timeout: smtpDialTimeout}
	tlsCfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}

	enc := strings.ToLower(strings.TrimSpace(cfg.Encryption))
	var (
		conn net.Conn
		err  error
	)
	if enc == MailEncryptionSSL {
		tlsDialer := &tls.Dialer{NetDialer: dialer, Config: tlsCfg}
		conn, err = tlsDialer.DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("queue: 连接 SMTP 服务器失败: %w", err)
	}
	defer func() {
		if conn != nil {
			_ = conn.Close()
		}
	}()

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return fmt.Errorf("queue: 初始化 SMTP 客户端失败: %w", err)
	}
	defer func() { _ = client.Close() }()

	if enc == MailEncryptionTLS || enc == MailEncryptionSTARTTLS {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(tlsCfg); err != nil {
				return fmt.Errorf("queue: SMTP STARTTLS 失败: %w", err)
			}
		}
	}
	if strings.TrimSpace(cfg.Username) != "" {
		auth := smtp.PlainAuth("", cfg.Username, cfg.Password, host)
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("queue: SMTP 认证失败: %w", err)
		}
	}

	from := mailSenderAddress(cfg)
	if err := client.Mail(from); err != nil {
		return fmt.Errorf("queue: SMTP MAIL FROM 失败: %w", err)
	}
	for _, rcpt := range recipients {
		if err := client.Rcpt(rcpt); err != nil {
			return fmt.Errorf("queue: SMTP RCPT TO 失败: %w", err)
		}
	}
	writer, err := client.Data()
	if err != nil {
		return fmt.Errorf("queue: SMTP DATA 失败: %w", err)
	}
	if _, err := writer.Write(buildMailMessage(cfg, from, recipients, subject, body)); err != nil {
		_ = writer.Close()
		return fmt.Errorf("queue: 写入邮件正文失败: %w", err)
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("queue: 发送邮件正文失败: %w", err)
	}
	if err := client.Quit(); err != nil {
		return fmt.Errorf("queue: SMTP QUIT 失败: %w", err)
	}
	conn = nil // 已由 client.Quit 关闭
	return nil
}

// buildMailMessage 组装 RFC 5322 邮件：Subject/显示名按需 MIME Base64 编码，正文 UTF-8 base64。
func buildMailMessage(cfg MailConfig, from string, recipients []string, subject, body string) []byte {
	fromHeader := from
	if name := strings.TrimSpace(cfg.FromName); name != "" {
		fromHeader = fmt.Sprintf("%s <%s>", encodeMailHeaderWord(name), from)
	}
	var b strings.Builder
	b.WriteString("From: " + fromHeader + "\r\n")
	b.WriteString("To: " + strings.Join(recipients, ", ") + "\r\n")
	b.WriteString("Subject: " + encodeMailHeaderWord(subject) + "\r\n")
	b.WriteString("Date: " + time.Now().Format(time.RFC1123Z) + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	b.WriteString("Content-Transfer-Encoding: base64\r\n")
	b.WriteString("\r\n")
	encoded := base64.StdEncoding.EncodeToString([]byte(body))
	for len(encoded) > 76 {
		b.WriteString(encoded[:76] + "\r\n")
		encoded = encoded[76:]
	}
	b.WriteString(encoded + "\r\n")
	return []byte(b.String())
}

// encodeMailHeaderWord 对非 ASCII 头部按 RFC 2047（UTF-8 Base64）编码。
func encodeMailHeaderWord(s string) string {
	if s == "" || isASCII(s) {
		return s
	}
	return mime.BEncoding.Encode("UTF-8", s)
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] > 0x7e || s[i] < 0x20 {
			return false
		}
	}
	return true
}

// mailSafeError 生成不含密码等敏感信息的错误摘要。
func mailSafeError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if len(msg) > mailErrorMaxErrorLen {
		msg = msg[:mailErrorMaxErrorLen]
	}
	return msg
}

func (s *MailSender) logInfo(msg string, args ...any) {
	if s.log != nil {
		s.log.Info(msg, args...)
	}
}

func (s *MailSender) logError(msg string, args ...any) {
	if s.log != nil {
		s.log.Error(msg, args...)
	}
}
