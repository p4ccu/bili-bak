package service

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/bilibili"
	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

const queueNamePattern = `^[a-zA-Z0-9_-]+$`

var (
	queueNameRE  = regexp.MustCompile(queueNamePattern)
	digitsOnlyRE = regexp.MustCompile(`^[0-9]+$`)
)

func appendPullAllArg(args []string, params map[string]any) []string {
	if maintenanceBoolParam(params, "pullAll") {
		return append(args, "--pull-all")
	}
	return args
}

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

// FormatLogEntry 将 logger.Entry 格式化为单行文本日志：
// `[2026-12-27 23:57:00] INFO: message key=value ...`
// （Go 单二进制没有 Laravel 的 production 日志通道，不再输出生产通道前缀）。
func FormatLogEntry(e logger.Entry) string {
	ts := e.Time.In(storage.DefaultLocation()).Format("2006-01-02 15:04:05")
	line := fmt.Sprintf("[%s] %s: %s", ts, strings.ToUpper(e.Level), e.Message)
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
// Go 运行期日志只写环形缓冲（+ stdout），不落 legacy 的 storage/logs/laravel.log；
// 因此 laravel 类型的清空即使文件不存在也视为成功（只清环形缓冲），其余类型保持 404 语义。
func (s *SystemService) ClearLogFile(kind string) error {
	path, known := s.LogFilePath(kind)
	if !known {
		return ErrLogFileNotFound
	}
	fileExists := false
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		fileExists = true
		if err := os.WriteFile(path, []byte{}, 0o644); err != nil {
			return fmt.Errorf("清空失败: %w", err)
		}
	}
	if s.log != nil {
		s.log.Clear()
	}
	if fileExists {
		return nil
	}
	if kind == "laravel" {
		return nil
	}
	return ErrLogFileNotFound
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
		// 复刻 PHP json_decode 的整数表现：124416686 不能变成 "1.24416686e+08"
		return formatScalarFloat(x)
	case float32:
		return formatScalarFloat(float64(x))
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case bool:
		return strconv.FormatBool(x)
	default:
		return fmt.Sprintf("%v", x)
	}
}

// formatScalarFloat 把 JSON 数字（float64）还原成字符串：
// 整数值输出十进制整数（无科学计数法），其余用最短浮点表示。
func formatScalarFloat(x float64) string {
	if x == 0 {
		return "0"
	}
	if x == math.Trunc(x) && math.Abs(x) < 1e15 {
		return strconv.FormatInt(int64(x), 10)
	}
	return strconv.FormatFloat(x, 'g', -1, 64)
}

// jsonNumberToFloat 解析 json.Number（整数优先，其次浮点）；非法返回 ok=false。
func jsonNumberToFloat(n json.Number) (float64, bool) {
	if i, err := n.Int64(); err == nil {
		return float64(i), true
	}
	f, err := n.Float64()
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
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
	case json.Number:
		f, ok := jsonNumberToFloat(x)
		return ok && f != 0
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
	case json.Number:
		if f, ok := jsonNumberToFloat(x); ok {
			return int64(f)
		}
		return 0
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

// RunMaintenanceCommand 执行运维工具箱命令（Phase 3.5B：真实调用 internal/cli.Registry）：
//   - 短耗时/同步维护命令：在请求内执行 CLI 子命令并捕获输出写入 logger（SSE 可见）；
//   - 长耗时维护命令：投递 go_jobs `run_cli_command` 任务异步执行（Worker 中调用同一 CLI 子命令）；
//   - clear-queue：沿用队列白名单正则校验与 queue_flush / horizon_clear 运维任务。
func (s *SystemService) RunMaintenanceCommand(ctx context.Context, params map[string]any) error {
	command := maintenanceStringParam(params, "command")
	runSync := func(name string, args ...string) error {
		if s.cliRegistry == nil {
			return errors.New("service: CLI Registry 未初始化")
		}
		var w io.Writer = io.Discard
		if s.log != nil {
			w = s.log.LineWriter("[maintenance] ")
		}
		if err := s.cliRegistry.Run(ctx, name, args, w); err != nil {
			return err
		}
		return nil
	}
	enqueue := func(queueName, jobType string, payload any, maxAttempts int) error {
		if s.repo == nil {
			return errors.New("service: system repo 未初始化")
		}
		return s.repo.EnqueueJob(ctx, queueName, jobType, payload, maxAttempts)
	}
	enqueueCLI := func(name string, args ...string) error {
		if args == nil {
			args = []string{}
		}
		return enqueue(queue.QueueDefault, queue.JobRunCLICommand, map[string]any{
			"command": name, "args": args,
		}, 1)
	}
	switch command {
	case "sync-fav-list":
		return enqueueCLI("app:sync-media", "--fav-list")
	case "sync-target":
		if maintenanceStringParam(params, "type") == "fav" {
			args := []string{"--fav-videos"}
			if favID := strings.TrimSpace(maintenanceStringParam(params, "favId")); favID != "" {
				args = append(args, "--fav="+favID)
			}
			if maintenanceBoolParam(params, "page1") {
				args = append(args, "--fav-page=1")
			}
			args = appendPullAllArg(args, params)
			return enqueueCLI("app:sync-media", args...)
		}
		args := []string{"--subscriptions"}
		subID := strings.TrimSpace(maintenanceStringParam(params, "subId"))
		if subID == "" {
			subID = strings.TrimSpace(maintenanceStringParam(params, "subscriptionId"))
		}
		if subID != "" {
			if !digitsOnlyRE.MatchString(subID) {
				return fmt.Errorf("非法的订阅 ID subId=%q", subID)
			}
			args = append(args, "--subscription="+subID)
		}
		args = appendPullAllArg(args, params)
		return enqueueCLI("app:sync-media", args...)
	case "sync-all-favs":
		return enqueueCLI("app:sync-media", "--fav-videos")
	case "sync-all-subs":
		args := []string{"--subscriptions"}
		args = appendPullAllArg(args, params)
		return enqueueCLI("app:sync-media", args...)
	case "scan-cover":
		target := strings.ToLower(strings.TrimSpace(maintenanceStringParam(params, "target")))
		switch target {
		case "favorite", "subscription", "video", "upper":
		default:
			return fmt.Errorf("非法的扫描目标 target=%q（可选 favorite|subscription|video|upper）", target)
		}
		args := []string{"--target=" + target}
		if id := strings.TrimSpace(maintenanceStringParam(params, "id")); id != "" {
			if !digitsOnlyRE.MatchString(id) {
				return fmt.Errorf("非法的扫描目标 ID id=%q", id)
			}
			args = append(args, "--id="+id)
		}
		return enqueueCLI("app:scan-cover-image", args...)
	case "make-readable":
		return runSync("app:make-human-readable-names")
	case "transcode-all":
		return enqueueCLI("app:transcode-all")
	case "download-comments":
		return enqueueCLI("app:download-all-comments")
	case "download-tags":
		return enqueueCLI("app:download-tags")
	case "download-danmaku":
		return enqueueCLI("app:danmaku-download")
	case "update-stats":
		return enqueueCLI("app:update-video-stats")
	case "scan-video-file":
		return enqueueCLI("app:scan-video-file")
	case "sync-mobile-videos":
		return enqueueCLI("app:sync-mobile-videos")
	case "optimize-images":
		return enqueueCLI("app:optimize-images")
	case "fix-freeze-status":
		return enqueueCLI("app:fix-freeze-status")
	case "process-download-queue":
		return enqueueCLI("app:process-download-queue")
	case "update-no-parts":
		args := []string{}
		if id := strings.TrimSpace(maintenanceStringParam(params, "id")); id != "" {
			if !digitsOnlyRE.MatchString(id) {
				return fmt.Errorf("非法的视频 ID id=%q", id)
			}
			args = append(args, "--id="+id)
		}
		if maintenanceBoolParam(params, "force") {
			args = append(args, "--force")
		}
		return enqueueCLI("app:update-no-parts-valid-video", args...)
	case "download-diagnose":
		args := []string{}
		if maintenanceBoolParam(params, "pruneInvalid") {
			args = append(args, "--prune-invalid")
		}
		if maintenanceBoolParam(params, "resetStale") {
			staleHours := maintenanceIntParam(params, "staleHours", 6)
			if staleHours < 1 {
				staleHours = 6
			}
			if staleHours > 720 {
				staleHours = 720
			}
			args = append(args, "--reset-stale", "--stale-hours="+strconv.FormatInt(staleHours, 10))
		}
		return runSync("app:download-diagnose", args...)
	case "clear-queue":
		queueName := maintenanceStringParam(params, "queue")
		if queueName == "" || !queueNameRE.MatchString(queueName) {
			return errors.New("安全警告：检测到非法的队列名称参数，操作已拦截！")
		}
		if queueName == "all" {
			return enqueue(queue.QueueDefault, queue.JobQueueFlush, map[string]any{}, 1)
		}
		return enqueue(queue.QueueDefault, queue.JobHorizonClear, map[string]any{"queue": queueName}, 1)
	case "calc-stats":
		if err := runSync("app:calculate-system-stats"); err != nil {
			return err
		}
		// CLI 已把最新统计写入 go_cache：同步回填内存缓存，下一次 /api/system/info 立即读到新值。
		if s.repo != nil {
			if counts, dbSize, ok := s.loadFreshSystemStatsFromGoCache(ctx); ok {
				s.markSystemStatsRefreshed(counts, dbSize)
			}
		}
		return nil
	case "danmaku-migrate":
		limit := maintenanceIntParam(params, "limit", 200)
		if limit < 0 {
			limit = 0
		}
		args := []string{"--limit=" + strconv.FormatInt(limit, 10)}
		if maintenanceBoolParam(params, "dryRun") {
			args = append(args, "--dry-run")
		}
		return runSync("app:danmaku-migrate-to-files", args...)
	case "comments-backfill":
		batch := maintenanceIntParam(params, "batch", 500)
		if batch < 50 {
			batch = 500
		}
		return runSync("app:comments-backfill-users", "--batch="+strconv.FormatInt(batch, 10))
	case "comments-reclaim":
		vacuum := maintenanceBoolParam(params, "vacuum")
		return runSync("app:comments-reclaim-space", "--vacuum="+strconv.FormatBool(vacuum))
	case "db-vacuum":
		return runSync("app:database-maintenance", "--vacuum")
	case "cleanup-orphans":
		force := maintenanceBoolParam(params, "force")
		return runSync("app:cleanup-orphan-data", "--force="+strconv.FormatBool(force))
	default:
		return ErrUnknownCommand
	}
}

// EnqueueProcessDownloadQueue 入队 trigger_process_download_queue（fast，1 次尝试）。
func (s *SystemService) EnqueueProcessDownloadQueue(ctx context.Context) error {
	if s.repo == nil {
		return errors.New("service: SystemRepo 未初始化")
	}
	return s.repo.EnqueueJob(ctx, "fast", "trigger_process_download_queue", map[string]any{}, 1)
}

// TestTelegramConnection 测试 Telegram Bot getMe + sendMessage（复用 queue.TelegramSender）。
func (s *SystemService) TestTelegramConnection(ctx context.Context, token, chatID string, botURL *string) bool {
	if s.telegramTester == nil {
		return false
	}
	ok, err := s.telegramTester.TestConnection(ctx, token, chatID, botURL)
	return err == nil && ok
}

// TestMailConnection 同步发送测试邮件（复用 queue.MailSender.SendNow）。
func (s *SystemService) TestMailConnection(ctx context.Context) error {
	if s.mailTester == nil {
		return errors.New("邮件推送未配置：请填写 SMTP 服务器与收件人")
	}
	body := "这是一封测试邮件。\n发送时间：" + s.now().In(storage.DefaultLocation()).Format("2006-01-02 15:04:05")
	return s.mailTester.SendNow(ctx, "mybili 邮件推送测试", body, "")
}

// CookieValidationResult 区分“格式/内容检查”与“B 站登录态校验”，
// 并显式标记因 412 风控暂停而未能发起校验的情况（旧字段 logged 保持兼容）。
type CookieValidationResult struct {
	FormatValid  bool   `json:"format_valid"`
	CookieCount  int    `json:"cookie_count"`
	HasSESSDATA  bool   `json:"has_sessdata"`
	Logged       bool   `json:"logged"`
	Suspended    bool   `json:"suspended"`
	SuspendUntil string `json:"suspend_until,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

// CookieSuspendUntil 读取持久化 `bilibili:suspend` 缓存，返回仍在生效的暂停截止时间。
func (s *SystemService) CookieSuspendUntil(ctx context.Context) (time.Time, bool) {
	if s == nil || s.db == nil {
		return time.Time{}, false
	}
	cache := queue.NewCacheStore(s.db)
	raw, ok, err := cache.Get(ctx, queue.CacheKeyBilibiliSuspend)
	if err != nil || !ok {
		return time.Time{}, false
	}
	ts, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	now := time.Now()
	if s.now != nil {
		now = s.now()
	}
	until := time.Unix(ts, 0)
	if until.After(now) {
		return until, true
	}
	return time.Time{}, false
}

func formatCookieSuspendUntil(until time.Time) string {
	if until.IsZero() {
		return ""
	}
	return until.In(storage.DefaultLocation()).Format("2006-01-02 15:04:05")
}

// ValidateCookieContent 先做 Netscape 格式/必需 Cookie 检查，再在未处于风控暂停时
// 请求 B 站 nav 校验登录态。风控暂停期间不发起上游请求，避免 412 雪崩。
func (s *SystemService) ValidateCookieContent(ctx context.Context, content string) CookieValidationResult {
	var res CookieValidationResult
	cookies, err := storage.ParseCookiesNetscape(content)
	if err != nil || len(cookies) == 0 {
		res.Reason = "Cookie 格式无效（需要 Netscape 7 列 Tab 格式）"
		return res
	}
	res.FormatValid = true
	res.CookieCount = len(cookies)
	if v, ok := storage.FindCookie(cookies, "SESSDATA"); ok && strings.TrimSpace(v) != "" {
		res.HasSESSDATA = true
	}
	if !res.HasSESSDATA {
		res.Reason = "Cookie 内容不完整：缺少 SESSDATA"
		return res
	}
	if until, suspended := s.CookieSuspendUntil(ctx); suspended {
		res.Suspended = true
		res.SuspendUntil = formatCookieSuspendUntil(until)
		res.Reason = "B 站风控暂停中，暂未发起登录校验"
		return res
	}
	if s.cookieChecker != nil {
		ok, err := s.cookieChecker.CheckCookie(ctx)
		if err != nil {
			if bilibili.IsRiskControl(err) || bilibili.IsCircuitOpen(err) {
				res.Suspended = true
				if until, suspended := s.CookieSuspendUntil(ctx); suspended {
					res.SuspendUntil = formatCookieSuspendUntil(until)
				}
				res.Reason = "B 站风控暂停中，暂未发起登录校验"
				return res
			}
			res.Reason = "登录校验请求失败"
			return res
		}
		res.Logged = ok
		if !ok {
			res.Reason = "B 站返回未登录或 Cookie 已过期"
		}
		return res
	}
	pairs := make([]string, 0, len(cookies))
	for _, c := range cookies {
		pairs = append(pairs, c.Name+"="+c.Value)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.bilibili.com/x/web-interface/nav", nil)
	if err != nil {
		res.Reason = "登录校验请求构造失败"
		return res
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
		res.Reason = "登录校验请求失败"
		return res
	}
	defer resp.Body.Close()
	var payload struct {
		Code int `json:"code"`
		Data struct {
			IsLogin bool `json:"isLogin"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		res.Reason = "登录校验响应解析失败"
		return res
	}
	res.Logged = payload.Code == 0 && payload.Data.IsLogin
	if !res.Logged {
		res.Reason = "B 站返回未登录或 Cookie 已过期"
	}
	return res
}

// CheckCookieValid 兼容旧调用方：返回登录校验是否有效（风控暂停/格式无效均为 false）。
func (s *SystemService) CheckCookieValid(ctx context.Context, content string) bool {
	return s.ValidateCookieContent(ctx, content).Logged
}
