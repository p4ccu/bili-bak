package service

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/storage"
)

const queueNamePattern = `^[a-zA-Z0-9_-]+$`

var queueNameRE = regexp.MustCompile(queueNamePattern)

// LogFilePath 解析日志类型到绝对/相对路径；未知类型返回 known=false。
func (s *SystemService) LogFilePath(kind string) (path string, known bool) {
	switch kind {
	case "laravel":
		root := strings.TrimSpace(s.storageRoot)
		if root == "" {
			root = "storage"
		}
		return filepath.Join(root, "logs", "laravel.log"), true
	case "supervisor":
		return "/var/log/supervisord.log", true
	default:
		return "", false
	}
}

// ReadLogTailFile 读取文件末尾最多 maxLines 行（行间 \n，不带末尾换行）。
func ReadLogTailFile(path string, maxLines int) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return "", false
	}
	if maxLines < 1 {
		maxLines = 1000
	}
	ring := make([]string, 0, maxLines)
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		if len(ring) == maxLines {
			copy(ring, ring[1:])
			ring[maxLines-1] = scanner.Text()
		} else {
			ring = append(ring, scanner.Text())
		}
	}
	return strings.Join(ring, "\n"), true
}

// FormatLogEntry 将 logger.Entry 转成兼容原纯文本日志的一行。
func FormatLogEntry(e logger.Entry) string {
	ts := e.Time.In(storage.DefaultLocation()).Format("2006-01-02 15:04:05")
	line := fmt.Sprintf("[%s] production.%s: %s", ts, strings.ToUpper(e.Level), e.Message)
	if len(e.Attrs) > 0 {
		keys := make([]string, 0, len(e.Attrs))
		for k := range e.Attrs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			line += fmt.Sprintf(" %s=%v", k, e.Attrs[k])
		}
	}
	return line
}

// ClearLogFile 原地截断日志文件并清空 logger 环形缓冲。
func (s *SystemService) ClearLogFile(kind string) error {
	path, known := s.LogFilePath(kind)
	if !known {
		return ErrLogFileNotFound
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return ErrLogFileNotFound
	}
	if err := os.WriteFile(path, []byte{}, 0o644); err != nil {
		return fmt.Errorf("清空失败: %w", err)
	}
	if s.log != nil {
		s.log.Clear()
	}
	return nil
}

// QueueStats 统计 go_jobs（默认）或 download_queue（queue=download_queue）积压构成。
func (s *SystemService) QueueStats(ctx context.Context, queue string) (total int64, sampled int64, items []storage.QueueStatItem, err error) {
	if queue == "download_queue" && s.downloadRepo != nil {
		items, err = s.downloadRepo.DownloadQueueStatusCounts(ctx)
		if err != nil {
			return 0, 0, nil, err
		}
		for _, it := range items {
			total += it.Count
		}
		sampled = total
		if sampled > 500 {
			sampled = 500
		}
		return total, sampled, items, nil
	}
	if s.repo == nil {
		return 0, 0, nil, errors.New("service: system repo 未初始化")
	}
	return s.repo.GoJobQueueStats(ctx, queue)
}

// MaintenanceMetadata 返回收藏夹/订阅下拉与队列选项。
func (s *SystemService) MaintenanceMetadata(ctx context.Context) (favs, subs []storage.OptionItem, queues []string, err error) {
	if s.repo == nil {
		return nil, nil, nil, errors.New("service: system repo 未初始化")
	}
	favs, err = s.repo.ListFavoriteOptions(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	subs, err = s.repo.ListSubscriptionOptions(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	queues = []string{
		"default", "fast", "slow", "comments", "comments-batch", "transcode", "bilibili-rate-limit",
	}
	return favs, subs, queues, nil
}

func maintenanceStringParam(params map[string]any, key string) string {
	v, ok := params[key]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case float64:
		return fmt.Sprintf("%v", x)
	default:
		return fmt.Sprintf("%v", x)
	}
}

func maintenanceBoolParam(params map[string]any, key string) bool {
	v, ok := params[key]
	if !ok || v == nil {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case int:
		return x != 0
	case int64:
		return x != 0
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "1", "true", "on", "yes":
			return true
		default:
			return false
		}
	default:
		return phpTruthyValue(v)
	}
}

func maintenanceIntParam(params map[string]any, key string, def int64) int64 {
	v, ok := params[key]
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int:
		return int64(x)
	case int64:
		return x
	case string:
		n, err := strconvParseIntLoose(x)
		if err != nil {
			return 0
		}
		return n
	default:
		return 0
	}
}

func strconvParseIntLoose(s string) (int64, error) {
	t := strings.TrimLeft(strings.TrimSpace(s), " \t\n\r\v\f")
	if t == "" {
		return 0, errors.New("empty")
	}
	end := 0
	if t[0] == '+' || t[0] == '-' {
		end = 1
	}
	start := end
	for end < len(t) && t[end] >= '0' && t[end] <= '9' {
		end++
	}
	if end == start {
		return 0, errors.New("no digits")
	}
	var n int64
	sign := int64(1)
	digits := t[start:end]
	if t[0] == '-' {
		sign = -1
	}
	for i := 0; i < len(digits); i++ {
		n = n*10 + int64(digits[i]-'0')
	}
	return sign * n, nil
}

// RunMaintenanceCommand 执行运维工具箱命令：短耗时命令同步完成，其余写入 go_jobs 执行记录。
func (s *SystemService) RunMaintenanceCommand(ctx context.Context, params map[string]any) error {
	command := maintenanceStringParam(params, "command")
	enqueue := func(queue, jobType string, payload any, maxAttempts int) error {
		if s.repo == nil {
			return errors.New("service: system repo 未初始化")
		}
		return s.repo.EnqueueJob(ctx, queue, jobType, payload, maxAttempts)
	}
	switch command {
	case "sync-fav-list":
		return enqueue("default", "update_fav_list", map[string]any{}, 3)
	case "sync-target":
		if maintenanceStringParam(params, "type") == "fav" {
			payload := map[string]any{}
			if favID := params["favId"]; favID != nil && maintenanceStringParam(params, "favId") != "" {
				payload["fav"] = favID
			}
			if maintenanceBoolParam(params, "page1") {
				payload["page"] = 1
			}
			return enqueue("default", "update_fav_videos", payload, 3)
		}
		return enqueue("default", "update_subscription", map[string]any{}, 3)
	case "sync-all-favs":
		return enqueue("default", "update_fav_videos", map[string]any{}, 3)
	case "sync-all-subs":
		return enqueue("default", "update_subscription", map[string]any{}, 3)
	case "scan-cover":
		return enqueue("default", "scan_cover_image", map[string]any{
			"target": maintenanceStringParam(params, "target"),
		}, 3)
	case "make-readable":
		return enqueue("default", "make_human_readable_names", map[string]any{}, 1)
	case "transcode-all":
		if s.settings != nil {
			v, ok, err := s.settings.GetString(ctx, storage.SettingTranscodeVideoEnabled)
			if err != nil {
				return err
			}
			if !ok || v != "on" {
				return nil
			}
		}
		return enqueue("transcode", "transcode_video", map[string]any{}, 1)
	case "download-comments":
		if s.settings != nil {
			v, ok, err := s.settings.GetString(ctx, storage.SettingDownloadCommentsEnabled)
			if err != nil {
				return err
			}
			if ok && v != "on" {
				return nil
			}
		}
		return enqueue("comments", "download_comments", map[string]any{}, 3)
	case "download-tags":
		return enqueue("default", "download_video_tags", map[string]any{}, 3)
	case "download-danmaku":
		if s.settings != nil {
			v, ok, err := s.settings.GetString(ctx, storage.SettingDanmakuDownloadEnabled)
			if err != nil {
				return err
			}
			if !ok || v != "on" {
				return nil
			}
		}
		return enqueue("slow", "download_danmaku", map[string]any{}, 3)
	case "update-stats":
		return enqueue("default", "pull_video_info", map[string]any{}, 3)
	case "clear-queue":
		queue := maintenanceStringParam(params, "queue")
		if queue == "" || !queueNameRE.MatchString(queue) {
			return errors.New("安全警告：检测到非法的队列名称参数，操作已拦截！")
		}
		if queue == "all" {
			return enqueue("default", "queue_flush", map[string]any{}, 1)
		}
		return enqueue("default", "horizon_clear", map[string]any{"queue": queue}, 1)
	case "calc-stats":
		return s.CalcSystemStats(ctx)
	case "danmaku-migrate":
		limit := maintenanceIntParam(params, "limit", 200)
		return enqueue("default", "danmaku_migrate_to_files", map[string]any{"limit": limit}, 1)
	case "comments-backfill":
		return enqueue("default", "comments_backfill_users", map[string]any{}, 1)
	case "comments-reclaim":
		return enqueue("default", "comments_reclaim_space", map[string]any{
			"vacuum": maintenanceBoolParam(params, "vacuum"),
		}, 1)
	case "db-vacuum":
		return enqueue("default", "database_maintenance", map[string]any{"vacuum": true}, 1)
	case "cleanup-orphans":
		return enqueue("default", "cleanup_orphan_data", map[string]any{
			"force": maintenanceBoolParam(params, "force"),
		}, 1)
	default:
		return ErrUnknownCommand
	}
}

// TestTelegramConnection 测试 Telegram Bot getMe + sendMessage（任意失败返回 false）。
func (s *SystemService) TestTelegramConnection(ctx context.Context, token, chatID string, botURL *string) bool {
	base := "https://api.telegram.org"
	if botURL != nil {
		base = *botURL
	}
	client := s.httpClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	getURL := base + "/bot" + token + "/getMe"
	req, err := http.NewRequestWithContext(callCtx, http.MethodGet, getURL, nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false
	}
	var getResp struct {
		OK bool `json:"ok"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&getResp); err != nil || !getResp.OK {
		return false
	}

	form := url.Values{}
	form.Set("chat_id", chatID)
	form.Set("text", "Test Message - Your Telegram Bot has been connected successfully!")
	postURL := base + "/bot" + token + "/sendMessage"
	postReq, err := http.NewRequestWithContext(callCtx, http.MethodPost, postURL, strings.NewReader(form.Encode()))
	if err != nil {
		return false
	}
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postResp, err := client.Do(postReq)
	if err != nil {
		return false
	}
	defer postResp.Body.Close()
	return postResp.StatusCode >= 200 && postResp.StatusCode < 300
}

type mailConfigSnapshot struct {
	Host        string
	Port        int
	Username    string
	Password    string
	Encryption  string
	FromAddress string
	FromName    string
	To          string
}

func mailMapString(m map[string]any, key, def string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return def
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprintf("%v", v)
}

func mailMapInt(m map[string]any, key string, def int) int {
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
		if n, err := strconvParseIntLoose(x); err == nil {
			return int(n)
		}
	}
	return def
}

func (s *SystemService) loadMailConfig(ctx context.Context) mailConfigSnapshot {
	cfg := mailConfigSnapshot{Port: 465, Encryption: "ssl", FromName: "mybili"}
	if s.settings == nil {
		return cfg
	}
	v, ok, err := s.settings.Get(ctx, storage.SettingMailConfig)
	if err != nil || !ok {
		return cfg
	}
	m, ok := v.(map[string]any)
	if !ok {
		return cfg
	}
	cfg.Host = mailMapString(m, "host", cfg.Host)
	cfg.Port = mailMapInt(m, "port", cfg.Port)
	cfg.Username = mailMapString(m, "username", cfg.Username)
	cfg.Password = mailMapString(m, "password", cfg.Password)
	cfg.Encryption = mailMapString(m, "encryption", cfg.Encryption)
	cfg.FromAddress = mailMapString(m, "from_address", cfg.FromAddress)
	cfg.FromName = mailMapString(m, "from_name", cfg.FromName)
	cfg.To = mailMapString(m, "to", cfg.To)
	return cfg
}

// TestMailConnection 同步发送测试邮件（未配置或 SMTP 失败返回 error）。
func (s *SystemService) TestMailConnection(ctx context.Context) error {
	cfg := s.loadMailConfig(ctx)
	if cfg.Host == "" || cfg.To == "" {
		return errors.New("邮件推送未配置：请填写 SMTP 服务器与收件人")
	}
	body := "这是一封测试邮件。\n发送时间：" + s.now().In(storage.DefaultLocation()).Format("2006-01-02 15:04:05")
	return sendSMTPMail(ctx, cfg, "mybili 邮件推送测试", body)
}

func sendSMTPMail(ctx context.Context, cfg mailConfigSnapshot, subject, body string) error {
	addr := net.JoinHostPort(cfg.Host, fmt.Sprintf("%d", cfg.Port))
	from := cfg.FromAddress
	if from == "" {
		from = cfg.Username
	}
	if from == "" {
		from = "mybili@localhost"
	}
	recipients := make([]string, 0)
	for _, part := range strings.Split(cfg.To, ",") {
		if v := strings.TrimSpace(part); v != "" {
			recipients = append(recipients, v)
		}
	}
	if len(recipients) == 0 {
		return errors.New("邮件推送未配置：请填写 SMTP 服务器与收件人")
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	var conn net.Conn
	var err error
	enc := strings.ToLower(strings.TrimSpace(cfg.Encryption))
	if enc == "ssl" {
		tlsDialer := &tls.Dialer{NetDialer: dialer, Config: &tls.Config{ServerName: cfg.Host, MinVersion: tls.VersionTLS12}}
		conn, err = tlsDialer.DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return err
	}
	client, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		_ = conn.Close()
		return err
	}
	defer client.Close()
	if enc == "tls" || enc == "starttls" {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(&tls.Config{ServerName: cfg.Host, MinVersion: tls.VersionTLS12}); err != nil {
				return err
			}
		}
	}
	if cfg.Username != "" {
		auth := smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host)
		if err := client.Auth(auth); err != nil {
			return err
		}
	}
	if err := client.Mail(from); err != nil {
		return err
	}
	for _, rcpt := range recipients {
		if err := client.Rcpt(rcpt); err != nil {
			return err
		}
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	fromHeader := from
	if cfg.FromName != "" {
		fromHeader = fmt.Sprintf("%s <%s>", cfg.FromName, from)
	}
	msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s",
		fromHeader, strings.Join(recipients, ", "), subject, body)
	if _, err := w.Write([]byte(msg)); err != nil {
		_ = w.Close()
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return client.Quit()
}

// CheckCookieValid 解析 Netscape Cookie 并请求 B 站 nav 的 data.isLogin 判断有效。
func (s *SystemService) CheckCookieValid(ctx context.Context, content string) bool {
	cookies, err := storage.ParseCookiesNetscape(content)
	if err != nil || len(cookies) == 0 {
		return false
	}
	pairs := make([]string, 0, len(cookies))
	for _, c := range cookies {
		pairs = append(pairs, c.Name+"="+c.Value)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.bilibili.com/x/web-interface/nav", nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/128.0.0.0 Safari/537.36")
	req.Header.Set("Referer", "https://space.bilibili.com/")
	req.Header.Set("Cookie", strings.Join(pairs, "; "))
	client := s.httpClient
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req = req.WithContext(callCtx)
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var payload struct {
		Code int `json:"code"`
		Data struct {
			IsLogin bool `json:"isLogin"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return false
	}
	return payload.Data.IsLogin
}
