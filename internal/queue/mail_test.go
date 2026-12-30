package queue

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/storage"
)

// fakeSMTP 是本地假 SMTP 服务器（明文，无认证），用于验证 SendNow 的真实投递内容。
type fakeSMTP struct {
	ln       net.Listener
	mu       sync.Mutex
	sessions []fakeSMTPSession
}

type fakeSMTPSession struct {
	MailFrom string
	RcptTo   []string
	Data     string
}

func newFakeSMTP(t *testing.T) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听本地端口失败: %v", err)
	}
	s := &fakeSMTP{ln: ln}
	t.Cleanup(func() { _ = ln.Close() })
	go s.serve()
	return s
}

func (s *fakeSMTP) Port() int {
	return s.ln.Addr().(*net.TCPAddr).Port
}

func (s *fakeSMTP) Sessions() []fakeSMTPSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]fakeSMTPSession(nil), s.sessions...)
}

func (s *fakeSMTP) serve() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *fakeSMTP) handle(conn net.Conn) {
	defer conn.Close()
	reader := bufio.NewReader(conn)
	write := func(line string) {
		_, _ = conn.Write([]byte(line + "\r\n"))
	}
	write("220 fake ESMTP")
	session := fakeSMTPSession{}
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		upper := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
			write("250 OK")
		case strings.HasPrefix(upper, "MAIL FROM:"):
			session.MailFrom = strings.Trim(line[len("MAIL FROM:"):], "<> ")
			write("250 OK")
		case strings.HasPrefix(upper, "RCPT TO:"):
			session.RcptTo = append(session.RcptTo, strings.Trim(line[len("RCPT TO:"):], "<> "))
			write("250 OK")
		case upper == "DATA":
			write("354 End data with <CR><LF>.<CR><LF>")
			var data strings.Builder
			for {
				dataLine, err := reader.ReadString('\n')
				if err != nil {
					return
				}
				if strings.TrimRight(dataLine, "\r\n") == "." {
					break
				}
				data.WriteString(dataLine)
			}
			session.Data = data.String()
			s.mu.Lock()
			s.sessions = append(s.sessions, session)
			s.mu.Unlock()
			write("250 OK")
		case upper == "QUIT":
			write("221 Bye")
			return
		case upper == "RSET":
			session = fakeSMTPSession{}
			write("250 OK")
		default:
			write("250 OK")
		}
	}
}

func TestMailConfigDefaultsAndLoading(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	sender := NewMailSender(MailSenderDeps{Settings: env.Settings})

	cfg, err := sender.LoadConfig(ctx)
	if err != nil {
		t.Fatalf("LoadConfig 失败: %v", err)
	}
	if cfg.Port != MailDefaultPort || cfg.Encryption != MailDefaultEncryption || cfg.FromName != MailDefaultFromName {
		t.Errorf("默认 mail_config 异常: %+v", cfg)
	}
	if cfg.Configured() {
		t.Error("空配置时 Configured 应为 false")
	}
	if ok, err := sender.Configured(ctx); err != nil || ok {
		t.Errorf("Configured = (%v,%v), want false", ok, err)
	}

	env.setSetting(t, storage.SettingMailConfig, map[string]any{
		"host": "smtp.example.test", "port": 587, "username": "u", "password": "p",
		"encryption": "starttls", "from_address": "from@example.test", "from_name": "mybili2", "to": "a@example.test, b@example.test",
	})
	cfg, err = sender.LoadConfig(ctx)
	if err != nil {
		t.Fatalf("LoadConfig 失败: %v", err)
	}
	if cfg.Host != "smtp.example.test" || cfg.Port != 587 || cfg.Encryption != "starttls" ||
		cfg.FromAddress != "from@example.test" || cfg.FromName != "mybili2" {
		t.Errorf("读取 mail_config 异常: %+v", cfg)
	}
	if !cfg.Configured() {
		t.Error("host 与 to 非空时 Configured 应为 true")
	}
	recipients := cfg.Recipients()
	if len(recipients) != 2 || recipients[0] != "a@example.test" || recipients[1] != "b@example.test" {
		t.Errorf("Recipients = %v", recipients)
	}

	// 仅缺 to → 未配置；仅缺 host → 未配置。
	env.setSetting(t, storage.SettingMailConfig, map[string]any{"host": "smtp.example.test"})
	if cfg, _ := sender.LoadConfig(ctx); cfg.Configured() {
		t.Error("缺少 to 应视为未配置")
	}
	env.setSetting(t, storage.SettingMailConfig, map[string]any{"to": "a@example.test"})
	if cfg, _ := sender.LoadConfig(ctx); cfg.Configured() {
		t.Error("缺少 host 应视为未配置")
	}

	// 非对象配置 → 回落默认值。
	env.setSetting(t, storage.SettingMailConfig, "not-an-object")
	if cfg, err := sender.LoadConfig(ctx); err != nil || cfg.Port != MailDefaultPort || cfg.Configured() {
		t.Errorf("非对象配置应回落默认: %+v (err=%v)", cfg, err)
	}
}

func TestMailQueueSkipsWhenUnconfigured(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	store := NewJobStore(env.DB)
	sender := NewMailSender(MailSenderDeps{Settings: env.Settings, Enqueuer: store})

	res, skipped, err := sender.Queue(ctx, "subject", "body", "")
	if err != nil {
		t.Fatalf("未配置 Queue 不应报错: %v", err)
	}
	if !skipped || res.ID != 0 {
		t.Errorf("未配置 Queue = (%+v,%v), want skipped=true", res, skipped)
	}
	if n := countJobs(t, env, "", ""); n != 0 {
		t.Errorf("未配置时不应入队: %d 行", n)
	}

	// 未配置 SendNow 返回 ErrMailNotConfigured（test-mail 语义）。
	if err := sender.SendNow(ctx, "s", "b", ""); !errors.Is(err, ErrMailNotConfigured) {
		t.Errorf("未配置 SendNow = %v, want ErrMailNotConfigured", err)
	}
}

func TestMailQueueEnqueuesSendMailJob(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	store := NewJobStore(env.DB)
	sender := NewMailSender(MailSenderDeps{Settings: env.Settings, Enqueuer: store})

	env.setSetting(t, storage.SettingMailConfig, map[string]any{
		"host": "smtp.example.test", "port": 465, "to": "to@example.test",
	})
	res, skipped, err := sender.Queue(ctx, "主题", "正文", "other@example.test")
	if err != nil || skipped || res.ID == 0 {
		t.Fatalf("Queue = (%+v,%v,%v), want 入队成功", res, skipped, err)
	}
	job, err := store.Get(ctx, res.ID)
	if err != nil {
		t.Fatalf("Get 失败: %v", err)
	}
	if job.Queue != QueueMail || job.Type != JobSendMail || job.MaxAttempts != 3 || job.Status != JobStatusPending {
		t.Errorf("入队任务字段异常: %+v", job)
	}
	var payload SendMailPayload
	if err := job.Decode(&payload); err != nil {
		t.Fatalf("Decode 失败: %v", err)
	}
	if payload.Subject != "主题" || payload.Body != "正文" || payload.To != "other@example.test" {
		t.Errorf("邮件 payload = %+v", payload)
	}

	// 未注入入队器时报错（配置已齐备）。
	bare := NewMailSender(MailSenderDeps{Settings: env.Settings})
	if _, _, err := bare.Queue(ctx, "s", "b", ""); err == nil {
		t.Error("未注入入队器应报错")
	}
}

func TestMailSendNowDeliversViaSMTP(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	smtpServer := newFakeSMTP(t)

	env.setSetting(t, storage.SettingMailConfig, map[string]any{
		"host": "127.0.0.1", "port": smtpServer.Port(), "encryption": "",
		"from_address": "sender@example.test", "from_name": "mybili", "to": "to@example.test",
	})
	sender := NewMailSender(MailSenderDeps{Settings: env.Settings})
	if err := sender.SendNow(ctx, "mybili 邮件推送测试", "这是一封测试邮件。", ""); err != nil {
		t.Fatalf("SendNow 失败: %v", err)
	}

	waitFor(t, 2*time.Second, func() bool { return len(smtpServer.Sessions()) == 1 }, "假 SMTP 应收到一封邮件")
	session := smtpServer.Sessions()[0]
	if session.MailFrom != "sender@example.test" {
		t.Errorf("MAIL FROM = %q, want sender@example.test", session.MailFrom)
	}
	if len(session.RcptTo) != 1 || session.RcptTo[0] != "to@example.test" {
		t.Errorf("RCPT TO = %v, want [to@example.test]", session.RcptTo)
	}
	data := session.Data
	if !strings.Contains(data, "From: mybili <sender@example.test>") {
		t.Errorf("邮件 From 头异常: %q", data)
	}
	if !strings.Contains(data, "To: to@example.test") {
		t.Errorf("邮件 To 头异常: %q", data)
	}
	if !strings.Contains(data, "MIME-Version: 1.0") || !strings.Contains(data, "Content-Type: text/plain; charset=UTF-8") {
		t.Errorf("邮件头部异常: %q", data)
	}
	if !strings.Contains(data, "Content-Transfer-Encoding: base64") {
		t.Errorf("邮件正文应 base64 编码: %q", data)
	}
	body := decodeMailBody(t, data)
	if body != "这是一封测试邮件。" {
		t.Errorf("邮件正文 = %q, want 这是一封测试邮件。", body)
	}

	// to 参数覆盖配置收件人（多个收件人逗号分隔）。
	if err := sender.SendNow(ctx, "subject2", "body2", "a@example.test, b@example.test"); err != nil {
		t.Fatalf("SendNow(to 覆盖) 失败: %v", err)
	}
	waitFor(t, 2*time.Second, func() bool { return len(smtpServer.Sessions()) == 2 }, "假 SMTP 应收到第二封邮件")
	session = smtpServer.Sessions()[1]
	if len(session.RcptTo) != 2 || session.RcptTo[0] != "a@example.test" || session.RcptTo[1] != "b@example.test" {
		t.Errorf("RCPT TO = %v, want [a@example.test b@example.test]", session.RcptTo)
	}
	if body := decodeMailBody(t, session.Data); body != "body2" {
		t.Errorf("第二封正文 = %q, want body2", body)
	}
}

func decodeMailBody(t *testing.T, data string) string {
	t.Helper()
	parts := strings.SplitN(data, "\r\n\r\n", 2)
	if len(parts) != 2 {
		t.Fatalf("邮件缺少头/正文分隔: %q", data)
	}
	encoded := strings.ReplaceAll(parts[1], "\r\n", "")
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("解码 base64 正文失败: %v", err)
	}
	return string(decoded)
}

func TestMailSendNowSMTPErrors(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	// 指向一个已关闭端口：连接失败应返回错误，且不泄露密码。
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听失败: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	const password = "very-secret-password"
	env.setSetting(t, storage.SettingMailConfig, map[string]any{
		"host": "127.0.0.1", "port": port, "encryption": "",
		"username": "user", "password": password, "to": "to@example.test",
	})
	sender := NewMailSender(MailSenderDeps{Settings: env.Settings})
	err = sender.SendNow(ctx, "s", "b", "")
	if err == nil {
		t.Fatal("连接失败应返回错误")
	}
	if strings.Contains(err.Error(), password) {
		t.Errorf("错误信息泄露密码: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "SMTP") {
		t.Errorf("错误信息应说明 SMTP 失败: %q", err.Error())
	}
}

func TestMailSenderEnabledSwitchAndQueueGate(t *testing.T) {
	env := newQueueEnv(t)
	ctx := context.Background()
	store := NewJobStore(env.DB)
	sender := NewMailSender(MailSenderDeps{Settings: env.Settings, Enqueuer: store})

	// 缺失开关 + 空配置 → 默认禁用。
	if enabled, err := sender.Enabled(ctx); err != nil || enabled {
		t.Fatalf("空配置 Enabled = (%v,%v), want false", enabled, err)
	}

	// 缺失开关 + 存量有效配置（host+to）→ 默认启用。
	env.setSetting(t, storage.SettingMailConfig, map[string]any{
		"host": "smtp.example.test", "port": 465, "to": "to@example.test",
	})
	if enabled, err := sender.Enabled(ctx); err != nil || !enabled {
		t.Fatalf("存量配置 Enabled = (%v,%v), want true", enabled, err)
	}

	// 显式关闭：即使配置有效也不启用、不入队。
	env.setSetting(t, storage.SettingMailEnabled, "off")
	if enabled, err := sender.Enabled(ctx); err != nil || enabled {
		t.Fatalf("mail_enabled=off Enabled = (%v,%v), want false", enabled, err)
	}
	if res, skipped, err := sender.Queue(ctx, "s", "b", ""); err != nil || !skipped || res.ID != 0 {
		t.Fatalf("mail_enabled=off Queue = (%+v,%v,%v), want skipped", res, skipped, err)
	}
	if n := countJobs(t, env, QueueMail, ""); n != 0 {
		t.Fatalf("mail_enabled=off 不应入队: %d 行", n)
	}

	// 显式开启：入队成功。
	env.setSetting(t, storage.SettingMailEnabled, "on")
	if res, skipped, err := sender.Queue(ctx, "s", "b", ""); err != nil || skipped || res.ID == 0 {
		t.Fatalf("mail_enabled=on Queue = (%+v,%v,%v), want 入队", res, skipped, err)
	}

	// 显式开启但配置不完整 → 仍未配置跳过。
	env.setSetting(t, storage.SettingMailConfig, map[string]any{"host": "", "to": ""})
	if res, skipped, err := sender.Queue(ctx, "s", "b", ""); err != nil || !skipped || res.ID != 0 {
		t.Fatalf("未配置 Queue = (%+v,%v,%v), want skipped", res, skipped, err)
	}
}
