package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/p4ccu/bili-bak/internal/bilibili"
	"github.com/p4ccu/bili-bak/internal/config"
	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/service"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// SchedulerReloader 是定时调度器热重载接口（*queue.Scheduler 满足）。
type SchedulerReloader interface {
	Reload(ctx context.Context) error
}

// SchedulerTaskRunner 是定时任务手动触发接口（*queue.Scheduler 满足）。
type SchedulerTaskRunner interface {
	TriggerTask(ctx context.Context, taskKey string) error
}

// SystemToolsDeps 是系统/设置/Cookie/下载队列模块依赖。
type SystemToolsDeps struct {
	DB             *storage.DBManager
	Config         *config.Config
	Logger         *logger.Logger
	SystemService  *service.SystemService
	QueueService   *service.DownloadQueueService
	Now            func() time.Time
	HTTPClient     *http.Client
	Context        context.Context
	StorageRoot    string
	StoragePublic  string
	Scheduler      SchedulerReloader
	Bilibili       *bilibili.Client
	BiliClient     *bilibili.Client
	Bili           *bilibili.Client
	CookieChecker  service.CookieChecker
	TelegramTester service.TelegramTester
	MailTester     service.MailTester
}

// SystemToolsHandler 实现 26 条系统设置/Cookie/下载队列路由。
type SystemToolsHandler struct {
	sys       *service.SystemService
	queue     *service.DownloadQueueService
	cfg       *config.Config
	log       *logger.Logger
	now       func() time.Time
	limiter   *memoryRateLimiter
	scheduler SchedulerReloader

	cookiePushMu     sync.Mutex
	cookiePushNonces map[string]time.Time

	// /api/system/logs 轮询的格式化结果短缓存：按 Logger 环形缓冲内容版本号判定是否可复用。
	logCacheMu    sync.Mutex
	logCacheValid bool
	logCacheVer   uint64
	logCacheMax   int
	logCacheLine  string
}

const (
	// sseWriteTimeout 是单次 SSE 写出的上限：避免卡死/半开客户端长期阻塞 handler goroutine。
	sseWriteTimeout = 10 * time.Second
	// sseHeartbeatInterval 是 SSE 心跳（注释帧）间隔，避免反向代理因空闲断流。
	sseHeartbeatInterval = 20 * time.Second
)

var (
	systemToolsMu     sync.RWMutex
	systemToolsGlobal *SystemToolsDeps
)

// SetSystemToolsDeps 注入默认依赖（供 RegisterSystemToolsRoutes 使用）。
func SetSystemToolsDeps(deps SystemToolsDeps) {
	systemToolsMu.Lock()
	d := deps
	systemToolsGlobal = &d
	systemToolsMu.Unlock()
}

func getSystemToolsDeps() SystemToolsDeps {
	systemToolsMu.RLock()
	d := systemToolsGlobal
	systemToolsMu.RUnlock()
	if d != nil {
		return *d
	}
	cfg, _ := config.Load()
	if cfg == nil {
		cfg = &config.Config{}
	}
	d = &SystemToolsDeps{Config: cfg}
	if db, err := storage.NewDBManager(storage.DBConfig{
		MainPath: cfg.DBPath, CommentsPath: cfg.CommentsDBPath, MarkerPath: cfg.CommentsDBMarker,
	}); err == nil {
		_ = db.EnsureOperationalTables(context.Background())
		d.DB = db
	}
	return *d
}

// NewSystemToolsHandler 构造处理器；未提供 Service 时按依赖创建。
func NewSystemToolsHandler(deps SystemToolsDeps) *SystemToolsHandler {
	cfg := deps.Config
	if cfg == nil {
		cfg = &config.Config{}
	}
	now := deps.Now
	if now == nil {
		now = time.Now
	}
	sys := deps.SystemService
	if sys == nil {
		bili := deps.Bilibili
		if bili == nil {
			bili = deps.BiliClient
		}
		if bili == nil {
			bili = deps.Bili
		}
		sys = service.NewSystemService(service.SystemServiceDeps{
			DB: deps.DB, Config: cfg, Logger: deps.Logger, HTTPClient: deps.HTTPClient,
			Bilibili: bili, CookieChecker: deps.CookieChecker, TelegramTester: deps.TelegramTester,
			MailTester: deps.MailTester, Now: now, Context: deps.Context,
			StorageRoot: deps.StorageRoot, StoragePublic: deps.StoragePublic,
		})
	}
	if deps.DB != nil {
		initCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = deps.DB.EnsureOperationalTables(initCtx)
		cancel()
	}
	queue := deps.QueueService
	if queue == nil {
		queue = service.NewDownloadQueueService(service.DownloadQueueServiceDeps{
			DB: deps.DB, BasePath: cfg.BasePath(), Now: now,
		})
	}
	return &SystemToolsHandler{
		sys: sys, queue: queue, cfg: cfg, log: deps.Logger, now: now,
		limiter: newMemoryRateLimiter(time.Minute), scheduler: deps.Scheduler,
	}
}

// RegisterSystemToolsRoutes 挂载系统/设置/Cookie/下载队列 26 条有效路由。
func RegisterSystemToolsRoutes(r chi.Router) {
	NewSystemToolsHandler(getSystemToolsDeps()).Register(r)
}

// Register 挂载 26 条路由（含 /api 前缀；不实现已移除的 /api/system/media-usage）。
func (h *SystemToolsHandler) Register(r chi.Router) {
	if r == nil {
		return
	}
	r.Get("/api/cookie/exist", h.cookieExist)
	r.Get("/api/cookie/status", h.cookieStatus)
	r.Post("/api/cookie/upload", h.cookieUpload)
	r.Post("/api/cookie/push", h.cookiePush)
	r.Get("/api/settings/cookie-push-key", h.getCookiePushKey)
	r.Post("/api/settings/cookie-push-key", h.saveCookiePushKey)
	r.Get("/api/settings", h.getSettings)
	r.Post("/api/settings", h.saveSettings)
	r.Get("/api/settings/security/status", h.securityStatus)
	r.Post("/api/settings/password-login", h.changePasswordLogin)
	r.Get("/api/settings/api-key", h.getAPIKey)
	r.Post("/api/settings/api-key/rotate", h.rotateAPIKey)
	r.Post("/api/settings/test-telegram", h.testTelegram)
	r.Post("/api/settings/test-mail", h.testMail)
	r.Get("/api/system/scheduled-tasks", h.scheduledTasks)
	r.Get("/api/system/scheduled-tasks/progress", h.scheduledTasksProgress)
	r.Post("/api/system/scheduled-tasks/{key}/run", h.runScheduledTask)
	r.Get("/api/system/info", h.systemInfo)
	r.Get("/api/system/logs", h.logs)
	r.Post("/api/system/logs/clear", h.clearLogs)
	r.Get("/api/system/queue-stats", h.queueStats)
	r.Get("/api/system/maintenance/metadata", h.maintenanceMetadata)
	r.Post("/api/system/maintenance/run-command", h.runMaintenanceCommand)
	r.Get("/api/download-queue", h.downloadQueueList)
	r.Get("/api/download-queue/stat", h.downloadQueueStat)
	r.Get("/api/download-queue/tasks", h.downloadQueueTasks)
	r.Post("/api/download-queue/{id}/cancel", h.downloadQueueCancel)
	r.Post("/api/download-queue/{id}/retry", h.downloadQueueRetry)
	r.Post("/api/download-queue/{id}/priority", h.downloadQueuePriority)
}

func (h *SystemToolsHandler) cookieExist(w http.ResponseWriter, r *http.Request) {
	exist, err := h.sys.CookieExists(r.Context())
	if err != nil {
		writeServerError(w)
		return
	}
	_ = WriteJSON(w, http.StatusOK, map[string]bool{"exist": exist})
}

func (h *SystemToolsHandler) cookieStatus(w http.ResponseWriter, r *http.Request) {
	content, ok, err := h.sys.CookieContent(r.Context())
	if err != nil {
		writeServerError(w)
		return
	}
	if !ok || strings.TrimSpace(content) == "" {
		_ = WriteJSON(w, http.StatusOK, service.CookieValidationResult{Reason: "尚未上传或推送 Cookie"})
		return
	}
	_ = WriteJSON(w, http.StatusOK, h.sys.ValidateCookieContent(r.Context(), content))
}

func (h *SystemToolsHandler) cookieUpload(w http.ResponseWriter, r *http.Request) {
	if settingReadOnlyEnabled() {
		writeAbortJSON(w, http.StatusForbidden)
		return
	}
	if err := r.ParseMultipartForm(MaxJSONBodyBytes); err != nil {
		writeAbortJSON(w, http.StatusBadRequest)
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeAbortJSON(w, http.StatusBadRequest)
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, MaxJSONBodyBytes))
	if err != nil {
		writeAbortJSON(w, http.StatusBadRequest)
		return
	}
	ctHeader := strings.ToLower(strings.TrimSpace(header.Header.Get("Content-Type")))
	detected := strings.ToLower(http.DetectContentType(data))
	if !strings.HasPrefix(ctHeader, "text/plain") && !strings.HasPrefix(detected, "text/plain") {
		writeAbortJSON(w, http.StatusBadRequest)
		return
	}
	content := string(data)
	if err := h.sys.SaveCookieContent(r.Context(), content); err != nil {
		writeServerError(w)
		return
	}
	validation := h.sys.ValidateCookieContent(r.Context(), content)
	if validation.Logged {
		if err := h.sys.EnqueueUpdateFavList(r.Context()); err != nil && h.log != nil {
			h.log.Warn("Cookie 有效但入队收藏夹同步失败", "error", err)
		}
	}
	_ = WriteJSON(w, http.StatusOK, struct {
		Success      bool   `json:"success"`
		Valid        bool   `json:"valid"`
		FormatValid  bool   `json:"format_valid"`
		CookieCount  int    `json:"cookie_count"`
		HasSESSDATA  bool   `json:"has_sessdata"`
		Suspended    bool   `json:"suspended"`
		SuspendUntil string `json:"suspend_until,omitempty"`
		Reason       string `json:"reason,omitempty"`
	}{
		Success: true, Valid: validation.Logged, FormatValid: validation.FormatValid,
		CookieCount: validation.CookieCount, HasSESSDATA: validation.HasSESSDATA,
		Suspended: validation.Suspended, SuspendUntil: validation.SuspendUntil, Reason: validation.Reason,
	})
}

func (h *SystemToolsHandler) getSettings(w http.ResponseWriter, r *http.Request) {
	presets, err := h.sys.GetSettings(r.Context())
	if err != nil {
		writeServerError(w)
		return
	}
	_ = WriteJSON(w, http.StatusOK, presets)
}

func (h *SystemToolsHandler) securityStatus(w http.ResponseWriter, r *http.Request) {
	_ = WriteJSON(w, http.StatusOK, struct {
		PasswordLoginEnabled bool `json:"password_login_enabled"`
		SSOEnabled           bool `json:"sso_enabled"`
	}{h.cfg.PasswordLoginEnabled, h.cfg.SSOEnabled})
}

func (h *SystemToolsHandler) saveSettings(w http.ResponseWriter, r *http.Request) {
	if settingReadOnlyEnabled() {
		writeAbortJSON(w, http.StatusForbidden)
		return
	}
	var raw map[string]json.RawMessage
	if err := DecodeJSONBody(r, &raw); err != nil {
		writeServerError(w)
		return
	}
	if raw == nil {
		raw = map[string]json.RawMessage{}
	}
	values, verr := validateSettingsPayload(raw)
	if verr != nil {
		writeValidationError(w, verr)
		return
	}
	if err := h.sys.SaveSettings(r.Context(), values); err != nil {
		writeServerError(w)
		return
	}
	if _, changed := raw["scheduled_tasks"]; changed && h.scheduler != nil {
		if err := h.scheduler.Reload(r.Context()); err != nil && h.log != nil {
			h.log.Warn("定时调度热重载失败", "error", err)
		}
	}
	_ = WriteJSON(w, http.StatusOK, map[string]string{"message": "Settings saved successfully"})
}

func (h *SystemToolsHandler) changePasswordLogin(w http.ResponseWriter, r *http.Request) {
	if !h.cfg.PasswordLoginEnabled {
		writeAbortJSON(w, http.StatusNotFound)
		return
	}
	key := "password-login-change:" + clientIPKey(r)
	allowed, retryAfter := h.limiter.allow(key, 5)
	if !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		_ = WriteJSON(w, http.StatusTooManyRequests, map[string]string{"message": "尝试过于频繁，请稍后再试"})
		return
	}
	var body map[string]any
	if err := DecodeJSONBody(r, &body); err != nil {
		writeServerError(w)
		return
	}
	if body == nil {
		body = map[string]any{}
	}
	fe := newFieldErrors()
	current, hasCurrent := body["current_password"]
	if !hasCurrent || current == nil || current == "" {
		fe.add("current_password", "The current password field is required.")
	} else if _, ok := current.(string); !ok {
		fe.add("current_password", "The current password field must be a string.")
	}
	newPw, hasNew := body["new_password"]
	newStr, newIsString := newPw.(string)
	if !hasNew || newPw == nil || newPw == "" {
		fe.add("new_password", "The new password field is required.")
	} else if !newIsString {
		fe.add("new_password", "The new password field must be a string.")
	} else if utf8.RuneCountInString(newStr) < 8 {
		fe.add("new_password", "The new password field must be at least 8 characters.")
	} else if utf8.RuneCountInString(newStr) > 128 {
		fe.add("new_password", "The new password field must not be greater than 128 characters.")
	} else {
		conf, hasConf := body["new_password_confirmation"]
		confStr, confOK := conf.(string)
		if !hasConf || !confOK || confStr != newStr {
			fe.add("new_password", "The new password field confirmation does not match.")
		}
	}
	if resp := fe.toResponse(); resp != nil {
		writeValidationError(w, resp)
		return
	}
	currentStr, _ := current.(string)
	if !VerifyPasswordFile(h.cfg.PasswordLoginFile, currentStr) {
		WriteJSONError(w, http.StatusUnprocessableEntity, "当前密码不正确")
		return
	}
	newPwTrimmed := strings.TrimSpace(newStr)
	if len(newPwTrimmed) < 8 || strings.ContainsAny(newPwTrimmed, "\r\n") {
		writeServerError(w)
		return
	}
	if err := writeFileAtomic0600(h.cfg.PasswordLoginFile, newPwTrimmed+"\n"); err != nil {
		writeServerError(w)
		return
	}
	h.limiter.clear(key)
	_ = WriteJSON(w, http.StatusOK, map[string]string{"message": "密码已修改，其他登录会话已失效"})
}

func (h *SystemToolsHandler) apiKeyAllowed() bool {
	return h.cfg.SSOEnabled || h.cfg.PasswordLoginEnabled
}

func (h *SystemToolsHandler) getAPIKey(w http.ResponseWriter, r *http.Request) {
	if !h.apiKeyAllowed() {
		writeAbortJSON(w, http.StatusNotFound)
		return
	}
	key, err := ensureAPIKeyFile(h.cfg.APIKeyFile)
	if err != nil {
		writeServerError(w)
		return
	}
	_ = WriteJSON(w, http.StatusOK, struct {
		APIKey string `json:"api_key"`
		File   string `json:"file"`
	}{key, absoluteFilePath(h.cfg.APIKeyFile)})
}

func (h *SystemToolsHandler) rotateAPIKey(w http.ResponseWriter, r *http.Request) {
	if !h.apiKeyAllowed() {
		writeAbortJSON(w, http.StatusNotFound)
		return
	}
	key, err := rotateAPIKeyFile(h.cfg.APIKeyFile)
	if err != nil {
		writeServerError(w)
		return
	}
	_ = WriteJSON(w, http.StatusOK, struct {
		APIKey string `json:"api_key"`
		File   string `json:"file"`
	}{key, absoluteFilePath(h.cfg.APIKeyFile)})
}

func (h *SystemToolsHandler) testTelegram(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := DecodeJSONBody(r, &body); err != nil {
		writeServerError(w)
		return
	}
	if body == nil {
		body = map[string]any{}
	}
	fe := newFieldErrors()
	token, tokenOK := body["telegram_bot_token"].(string)
	if !tokenOK || token == "" {
		fe.add("telegram_bot_token", "The telegram bot token field is required.")
	}
	chatID, chatOK := body["telegram_chat_id"].(string)
	if !chatOK || chatID == "" {
		fe.add("telegram_chat_id", "The telegram chat id field is required.")
	}
	var botURL *string
	if rawURL, exists := body["telegram_bot_api_url"]; exists && rawURL != nil {
		if s, ok := rawURL.(string); ok {
			botURL = &s
		} else {
			fe.add("telegram_bot_api_url", "The telegram bot api url field must be a string.")
		}
	}
	if resp := fe.toResponse(); resp != nil {
		writeValidationError(w, resp)
		return
	}
	result := h.sys.TestTelegramConnection(r.Context(), token, chatID, botURL)
	_ = WriteJSON(w, http.StatusOK, struct {
		Message string `json:"message"`
		Result  bool   `json:"result"`
	}{"Telegram connection test successful", result})
}

func (h *SystemToolsHandler) testMail(w http.ResponseWriter, r *http.Request) {
	if err := h.sys.TestMailConnection(r.Context()); err != nil {
		_ = WriteJSON(w, http.StatusOK, struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		}{1, "发送失败：" + err.Error()})
		return
	}
	_ = WriteJSON(w, http.StatusOK, struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}{0, "测试邮件已发送，请检查收件箱"})
}

func (h *SystemToolsHandler) scheduledTasks(w http.ResponseWriter, r *http.Request) {
	res, err := h.sys.GetScheduledTasks(r.Context())
	if err != nil {
		writeServerError(w)
		return
	}
	_ = WriteJSON(w, http.StatusOK, res)
}

// runScheduledTask 处理 POST /api/system/scheduled-tasks/{key}/run：
// 手动单次触发任意已注册定时任务（忽略定时启用开关且不修改配置；运行中返回 409 防重入）。
func (h *SystemToolsHandler) runScheduledTask(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(chi.URLParam(r, "key"))
	if key == "" {
		_ = WriteJSON(w, http.StatusBadRequest, map[string]any{"success": false, "message": "缺少定时任务 key"})
		return
	}
	runner, ok := h.scheduler.(SchedulerTaskRunner)
	if !ok || runner == nil {
		_ = WriteJSON(w, http.StatusServiceUnavailable, map[string]any{
			"success": false,
			"message": "调度器未连接，无法手动执行",
		})
		return
	}
	if err := runner.TriggerTask(r.Context(), key); err != nil {
		switch {
		case errors.Is(err, queue.ErrUnknownScheduledTask):
			_ = WriteJSON(w, http.StatusNotFound, map[string]any{"success": false, "message": "未知的定时任务"})
		case errors.Is(err, queue.ErrScheduledTaskRunning):
			_ = WriteJSON(w, http.StatusConflict, map[string]any{
				"success": false,
				"running": true,
				"message": "任务正在运行中，请等待当前执行结束",
			})
		case errors.Is(err, queue.ErrScheduledTaskNoHandler):
			_ = WriteJSON(w, http.StatusServiceUnavailable, map[string]any{
				"success": false,
				"message": "任务执行器未注册，无法手动执行",
			})
		default:
			_ = WriteJSON(w, http.StatusInternalServerError, map[string]any{"success": false, "message": "手动执行触发失败"})
		}
		return
	}
	_ = WriteJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"key":     key,
		"running": true,
		"message": "已触发手动执行",
	})
}

func (h *SystemToolsHandler) systemInfo(w http.ResponseWriter, r *http.Request) {
	info, err := h.sys.GetSystemInfo(r.Context())
	if err != nil {
		writeServerError(w)
		return
	}
	_ = WriteJSON(w, http.StatusOK, info)
}

func queryValueWithDefault(r *http.Request, key, def string) string {
	q := r.URL.Query()
	if values, ok := q[key]; ok && len(values) > 0 {
		return values[0]
	}
	return def
}

func (h *SystemToolsHandler) logs(w http.ResponseWriter, r *http.Request) {
	kind := queryValueWithDefault(r, "type", "laravel")
	path, known := h.sys.LogFilePath(kind)
	if !known {
		_ = WriteJSON(w, http.StatusOK, map[string]string{"data": "No logs found for [" + kind + "] at path: "})
		return
	}
	stream := r.URL.Query().Get("stream") == "1" || strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/event-stream")
	if stream {
		h.serveLogSSE(w, r, kind, path)
		return
	}
	// Go 单二进制日志的唯一真实来源是进程内环形缓冲（+ stdout）；legacy 的
	// storage/logs/laravel.log 仅作为启动初期/迁移期的历史回退，避免空文件挡住新日志。
	if h.sys.Logger() != nil {
		if lines := h.cachedLogSnapshot(h.sys.Logger(), 1000); lines != "" {
			_ = WriteJSON(w, http.StatusOK, map[string]string{"data": lines})
			return
		}
	}
	if data, exists := service.ReadLogTailFile(path, 1000); exists {
		_ = WriteJSON(w, http.StatusOK, map[string]string{"data": data})
		return
	}
	_ = WriteJSON(w, http.StatusOK, map[string]string{"data": "No logs found for [" + kind + "] at path: " + path})
}

func formatLogSnapshot(log *logger.Logger, maxLines int) string {
	entries := log.Snapshot()
	if len(entries) > maxLines {
		entries = entries[len(entries)-maxLines:]
	}
	lines := make([]string, 0, len(entries))
	for _, e := range entries {
		lines = append(lines, service.FormatLogEntry(e))
	}
	return strings.Join(lines, "\n")
}

// cachedLogSnapshot 按环形缓冲内容版本号缓存格式化结果：
// 前端 LogView 每 5s 轮询一次，无新日志时避免重复复制 2000 条并重新格式化 1000 行。
func (h *SystemToolsHandler) cachedLogSnapshot(log *logger.Logger, maxLines int) string {
	version := log.Version()
	h.logCacheMu.Lock()
	defer h.logCacheMu.Unlock()
	if h.logCacheValid && h.logCacheVer == version && h.logCacheMax == maxLines {
		return h.logCacheLine
	}
	lines := formatLogSnapshot(log, maxLines)
	h.logCacheValid = true
	h.logCacheVer = version
	h.logCacheMax = maxLines
	h.logCacheLine = lines
	return lines
}

func (h *SystemToolsHandler) serveLogSSE(w http.ResponseWriter, r *http.Request, kind, path string) {
	flusher, _ := w.(http.Flusher)
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	// 关闭反向代理（nginx 等）响应缓冲，保证日志实时推送。
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	// write 每次写出前设置写 deadline、写完后清除；写失败（断开/超时）返回 false 立即退出，
	// 避免卡死客户端让 handler goroutine 永久阻塞（server 未设全局 WriteTimeout）。
	// SetWriteDeadline 的错误一律忽略：底层不支持写 deadline 时返回 http.ErrNotSupported
	// （如测试桩 httptest.ResponseRecorder，或中间件包装链缺少 Unwrap），绝不视为连接断开；
	// 真正断连由随后的 io.WriteString 返回错误判定。
	write := func(payload string) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(sseWriteTimeout))
		if _, err := io.WriteString(w, payload); err != nil {
			return false
		}
		if flusher != nil {
			flusher.Flush()
		}
		_ = rc.SetWriteDeadline(time.Time{})
		return true
	}
	send := func(line string) bool { return write("data: " + line + "\n\n") }

	log := h.sys.Logger()
	if log == nil {
		if data, exists := service.ReadLogTailFile(path, 1000); exists && data != "" {
			for _, line := range strings.Split(data, "\n") {
				if !send(line) {
					return
				}
			}
		}
		return
	}

	// 先订阅再回放快照：订阅与快照之间的日志不会丢失（该极短窗口内可能重复一条）。
	ch, unsub := log.Subscribe(r.Context())
	defer unsub()
	for _, e := range log.Snapshot() {
		if !send(service.FormatLogEntry(e)) {
			return
		}
	}

	heartbeat := time.NewTicker(sseHeartbeatInterval)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			if !write(": ping\n\n") {
				return
			}
		case e, ok := <-ch:
			if !ok {
				return
			}
			if !send(service.FormatLogEntry(e)) {
				return
			}
		}
	}
}

func (h *SystemToolsHandler) clearLogs(w http.ResponseWriter, r *http.Request) {
	kind := "laravel"
	if values, ok := r.URL.Query()["type"]; ok && len(values) > 0 {
		kind = values[0]
	}
	var body map[string]any
	if err := DecodeJSONBody(r, &body); err == nil && body != nil {
		if v, ok := body["type"]; ok && v != nil {
			if s, ok := v.(string); ok {
				kind = s
			}
		}
	}
	if err := h.sys.ClearLogFile(kind); err != nil {
		if errors.Is(err, service.ErrLogFileNotFound) {
			_ = WriteJSON(w, http.StatusNotFound, map[string]any{"success": false, "message": "日志文件不存在"})
			return
		}
		_ = WriteJSON(w, http.StatusInternalServerError, map[string]any{"success": false, "message": err.Error()})
		return
	}
	_ = WriteJSON(w, http.StatusOK, map[string]any{"success": true, "message": "日志已清空"})
}

func (h *SystemToolsHandler) queueStats(w http.ResponseWriter, r *http.Request) {
	queue := queryValueWithDefault(r, "queue", "default")
	total, sampled, items, err := h.sys.QueueStats(r.Context(), queue)
	if err != nil {
		_ = WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	_ = WriteJSON(w, http.StatusOK, struct {
		Data       []storage.QueueStatItem `json:"data"`
		QueueTotal int64                   `json:"queue_total"`
		Sampled    int64                   `json:"sampled"`
	}{items, total, sampled})
}

func (h *SystemToolsHandler) maintenanceMetadata(w http.ResponseWriter, r *http.Request) {
	favs, subs, queues, err := h.sys.MaintenanceMetadata(r.Context())
	if err != nil {
		_ = WriteJSON(w, http.StatusInternalServerError, map[string]any{"success": false, "message": err.Error()})
		return
	}
	if favs == nil {
		favs = []storage.OptionItem{}
	}
	if subs == nil {
		subs = []storage.OptionItem{}
	}
	if queues == nil {
		queues = []string{}
	}
	_ = WriteJSON(w, http.StatusOK, struct {
		Success bool `json:"success"`
		Data    struct {
			Favs   []storage.OptionItem `json:"favs"`
			Subs   []storage.OptionItem `json:"subs"`
			Queues []string             `json:"queues"`
		} `json:"data"`
	}{true, struct {
		Favs   []storage.OptionItem `json:"favs"`
		Subs   []storage.OptionItem `json:"subs"`
		Queues []string             `json:"queues"`
	}{favs, subs, queues}})
}

func (h *SystemToolsHandler) runMaintenanceCommand(w http.ResponseWriter, r *http.Request) {
	params := map[string]any{}
	// UseNumber：保留 JSON 数字字面量（如 favId=124416686），避免 float64 科学计数法
	if err := DecodeJSONBodyUseNumber(r, &params); err != nil {
		_ = WriteJSON(w, http.StatusInternalServerError, map[string]any{"success": false, "message": "执行失败: " + err.Error()})
		return
	}
	if params == nil {
		params = map[string]any{}
	}
	command, _ := params["command"].(string)
	if err := h.sys.RunMaintenanceCommand(r.Context(), params); err != nil {
		if errors.Is(err, service.ErrUnknownCommand) {
			_ = WriteJSON(w, http.StatusBadRequest, map[string]any{"success": false, "message": "未知命令"})
			return
		}
		_ = WriteJSON(w, http.StatusInternalServerError, map[string]any{"success": false, "message": "执行失败: " + err.Error()})
		return
	}
	_ = WriteJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": "命令 [" + command + "] 触发成功，请查看日志关注进度。",
	})
}

func (h *SystemToolsHandler) downloadQueueList(w http.ResponseWriter, r *http.Request) {
	statusRaw := queryValueWithDefault(r, "status", "pending,running")
	statuses := make([]string, 0)
	for _, s := range strings.Split(statusRaw, ",") {
		if s != "" {
			statuses = append(statuses, s)
		}
	}
	page := 1
	if v, ok := firstQueryValue(r.URL.Query(), "page"); ok {
		page = phpAtoi(v)
	}
	perPage := 30
	if v, ok := firstQueryValue(r.URL.Query(), "per_page"); ok {
		perPage = phpAtoi(v)
	}
	res, err := h.queue.List(r.Context(), statuses, page, perPage)
	if err != nil {
		writeServerError(w)
		return
	}
	if res.List == nil {
		res.List = make([]service.DownloadQueueItem, 0)
	}
	_ = WriteJSON(w, http.StatusOK, res)
}

func (h *SystemToolsHandler) downloadQueueStat(w http.ResponseWriter, r *http.Request) {
	st, err := h.queue.Stat(r.Context())
	if err != nil {
		writeServerError(w)
		return
	}
	_ = WriteJSON(w, http.StatusOK, st)
}

func parseQueueID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		return 0, false
	}
	return id, true
}

func (h *SystemToolsHandler) downloadQueueCancel(w http.ResponseWriter, r *http.Request) {
	id, ok := parseQueueID(r)
	if !ok {
		writeServerError(w)
		return
	}
	success, err := h.queue.Cancel(r.Context(), id)
	if err != nil {
		writeServerError(w)
		return
	}
	_ = WriteJSON(w, http.StatusOK, map[string]bool{"success": success})
}

func (h *SystemToolsHandler) downloadQueueRetry(w http.ResponseWriter, r *http.Request) {
	id, ok := parseQueueID(r)
	if !ok {
		writeServerError(w)
		return
	}
	success, err := h.queue.Retry(r.Context(), id)
	if err != nil {
		writeServerError(w)
		return
	}
	if success {
		if err := h.sys.EnqueueProcessDownloadQueue(r.Context()); err != nil && h.log != nil {
			h.log.Warn("重试后入队下载队列处理任务失败", "error", err)
		}
	}
	_ = WriteJSON(w, http.StatusOK, map[string]bool{"success": success})
}

func (h *SystemToolsHandler) downloadQueuePriority(w http.ResponseWriter, r *http.Request) {
	id, ok := parseQueueID(r)
	if !ok {
		writeServerError(w)
		return
	}
	var body map[string]any
	if err := DecodeJSONBody(r, &body); err != nil {
		writeServerError(w)
		return
	}
	if body == nil {
		body = map[string]any{}
	}
	fe := newFieldErrors()
	raw, exists := body["priority"]
	if !exists || raw == nil || raw == "" {
		fe.add("priority", "The priority field is required.")
	} else if n, valid := settingIntValue(raw); !valid {
		fe.add("priority", "The priority field must be an integer.")
	} else if n < 0 {
		fe.add("priority", "The priority field must be at least 0.")
	} else if n > 9999 {
		fe.add("priority", "The priority field must not be greater than 9999.")
	}
	if resp := fe.toResponse(); resp != nil {
		writeValidationError(w, resp)
		return
	}
	priority, _ := settingIntValue(raw)
	success, err := h.queue.SetPriority(r.Context(), id, priority)
	if err != nil {
		writeServerError(w)
		return
	}
	_ = WriteJSON(w, http.StatusOK, map[string]bool{"success": success})
}
