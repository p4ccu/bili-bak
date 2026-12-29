// Package logger 基于标准库 log/slog 提供自定义 Handler：
// 同时写 stdout（JSON 行）与线程安全的内存环形缓冲（最近 RingCapacity 条），
// 并向实时日志接口的订阅者广播；所有日志在落盘/广播前做敏感信息脱敏。
package logger

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// RingCapacity 环形缓冲保留的最近日志条数（旧版实时日志接口语义）。
	RingCapacity = 2000

	subscriberBuffer = 256
	redactedValue    = "[REDACTED]"
)

// Entry 是一条已脱敏的结构化日志（Snapshot / Subscribe 的载荷）。
type Entry struct {
	Time    time.Time      `json:"time"`
	Level   string         `json:"level"`
	Message string         `json:"message"`
	Attrs   map[string]any `json:"attrs,omitempty"`
}

// Logger 封装 slog.Logger 与环形缓冲/广播中心。
type Logger struct {
	log *slog.Logger
	hub *hub
}

// New 构造 Logger。w 为 nil 时写 os.Stdout；level 建议 slog.LevelInfo。
func New(w io.Writer, level slog.Level) *Logger {
	if w == nil {
		w = os.Stdout
	}
	hub := newHub(RingCapacity)
	h := &handler{
		out:   w,
		outMu: &sync.Mutex{},
		hub:   hub,
		level: level,
		pre:   map[string]any{},
	}
	return &Logger{log: slog.New(h), hub: hub}
}

// Slog 返回底层 *slog.Logger。
func (l *Logger) Slog() *slog.Logger { return l.log }

// Snapshot 返回环形缓冲中按时间正序排列的当前日志副本。
func (l *Logger) Snapshot() []Entry { return l.hub.snapshot() }

// Clear 清空环形缓冲（不清订阅者）；用于维护工具清空日志。
func (l *Logger) Clear() {
	l.hub.mu.Lock()
	l.hub.size = 0
	l.hub.next = 0
	l.hub.version.Add(1)
	l.hub.mu.Unlock()
}

// Version 返回环形缓冲的内容版本号：每次写入日志或 Clear 都会递增。
// 供 /api/system/logs 之类的轮询接口做短缓存（版本未变即内容未变）。
func (l *Logger) Version() uint64 {
	if l == nil || l.hub == nil {
		return 0
	}
	return l.hub.version.Load()
}

// Subscribe 订阅后续日志。ctx 取消或调用返回的取消函数都会退订并关闭通道。
func (l *Logger) Subscribe(ctx context.Context) (<-chan Entry, func()) {
	if ctx == nil {
		ctx = context.Background()
	}
	return l.hub.subscribe(ctx)
}

// With 返回带预设属性的派生 Logger（共享同一环形缓冲与订阅者）。
func (l *Logger) With(args ...any) *Logger {
	return &Logger{log: l.log.With(args...), hub: l.hub}
}

// WithGroup 返回带属性分组的派生 Logger（共享同一环形缓冲与订阅者）。
func (l *Logger) WithGroup(name string) *Logger {
	return &Logger{log: l.log.WithGroup(name), hub: l.hub}
}

func (l *Logger) Debug(msg string, args ...any) { l.log.Debug(msg, args...) }
func (l *Logger) Info(msg string, args ...any)  { l.log.Info(msg, args...) }
func (l *Logger) Warn(msg string, args ...any)  { l.log.Warn(msg, args...) }
func (l *Logger) Error(msg string, args ...any) { l.log.Error(msg, args...) }

// ---------------------------------------------------------------------------
// 环形缓冲 + Pub/Sub 广播
// ---------------------------------------------------------------------------

type hub struct {
	mu      sync.Mutex
	entries []Entry
	next    int
	size    int
	subs    map[*subscription]struct{}
	version atomic.Uint64 // 环形缓冲内容版本：写入/清空时递增
}

type subscription struct {
	ch   chan Entry
	stop chan struct{}
	once sync.Once
}

func newHub(capacity int) *hub {
	if capacity <= 0 {
		capacity = RingCapacity
	}
	return &hub{
		entries: make([]Entry, capacity),
		subs:    make(map[*subscription]struct{}),
	}
}

func (h *hub) push(e Entry) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.entries[h.next] = e
	h.next = (h.next + 1) % len(h.entries)
	if h.size < len(h.entries) {
		h.size++
	}
	h.version.Add(1)
	for s := range h.subs {
		// 慢消费者直接丢事件，绝不阻塞日志写入。
		select {
		case s.ch <- e:
		default:
		}
	}
}

func (h *hub) snapshot() []Entry {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Entry, 0, h.size)
	start := 0
	if h.size == len(h.entries) {
		start = h.next
	}
	for i := 0; i < h.size; i++ {
		out = append(out, h.entries[(start+i)%len(h.entries)])
	}
	return out
}

func (h *hub) subscribe(ctx context.Context) (<-chan Entry, func()) {
	s := &subscription{
		ch:   make(chan Entry, subscriberBuffer),
		stop: make(chan struct{}),
	}
	h.mu.Lock()
	h.subs[s] = struct{}{}
	h.mu.Unlock()

	unsub := func() {
		s.once.Do(func() {
			close(s.stop)
			h.mu.Lock()
			if _, ok := h.subs[s]; ok {
				delete(h.subs, s)
				close(s.ch)
			}
			h.mu.Unlock()
		})
	}

	go func() {
		select {
		case <-ctx.Done():
			unsub()
		case <-s.stop:
		}
	}()

	return s.ch, unsub
}

// ---------------------------------------------------------------------------
// slog.Handler 实现
// ---------------------------------------------------------------------------

type handler struct {
	out   io.Writer
	outMu *sync.Mutex
	hub   *hub
	level slog.Level
	pre   map[string]any // WithAttrs 预置的已脱敏属性（已含 group 前缀）
	group []string
}

func (h *handler) Enabled(_ context.Context, l slog.Level) bool { return l >= h.level }

func (h *handler) Handle(_ context.Context, r slog.Record) error {
	e := Entry{
		Time:    r.Time,
		Level:   levelName(r.Level),
		Message: redactString(r.Message),
	}

	attrs := make(map[string]any, len(h.pre)+r.NumAttrs())
	for k, v := range h.pre {
		attrs[k] = v
	}
	r.Attrs(func(a slog.Attr) bool {
		addAttr(attrs, h.group, a)
		return true
	})
	if len(attrs) > 0 {
		e.Attrs = attrs
	}

	h.hub.push(e)

	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	h.outMu.Lock()
	_, werr := h.out.Write(line)
	h.outMu.Unlock()
	return werr
}

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	nh := *h
	nh.pre = make(map[string]any, len(h.pre)+len(attrs))
	for k, v := range h.pre {
		nh.pre[k] = v
	}
	for _, a := range attrs {
		addAttr(nh.pre, h.group, a)
	}
	return &nh
}

func (h *handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	nh := *h
	nh.group = append(append([]string{}, h.group...), name)
	nh.pre = make(map[string]any, len(h.pre))
	for k, v := range h.pre {
		nh.pre[k] = v
	}
	return &nh
}

func levelName(l slog.Level) string {
	switch {
	case l < slog.LevelInfo:
		return "debug"
	case l < slog.LevelWarn:
		return "info"
	case l < slog.LevelError:
		return "warn"
	default:
		return "error"
	}
}

// addAttr 把 slog.Attr 展开为扁平 key（group 用 "." 连接）并脱敏。
func addAttr(out map[string]any, groups []string, a slog.Attr) {
	key := a.Key
	if len(groups) > 0 {
		parts := append(append([]string{}, groups...), key)
		key = strings.Join(parts, ".")
	}
	if a.Value.Kind() == slog.KindGroup {
		subGroups := groups
		if a.Key != "" {
			subGroups = append(append([]string{}, groups...), a.Key)
		}
		for _, child := range a.Value.Group() {
			addAttr(out, subGroups, child)
		}
		return
	}
	out[key] = sanitizeValue(key, a.Value.Resolve())
}

// ---------------------------------------------------------------------------
// 脱敏
// ---------------------------------------------------------------------------

// sensitiveKeyParts 命中任意子串的属性键都会被整体替换为 [REDACTED]
// （覆盖 Cookie、SESSDATA、bili_jct、DedeUserID、Token、APP_KEY、
//
//	SSO_CLIENT_SECRET、password/pwd、Authorization、API Key 等）。
var sensitiveKeyParts = []string{
	"password", "passwd", "pwd", "secret", "token", "cookie", "sessdata",
	"bili_jct", "dedeuserid", "app_key", "apikey", "api_key", "authorization",
	"credential", "sso_ticket", "private_key",
}

func redactKey(key string) bool {
	k := strings.ToLower(key)
	for _, part := range sensitiveKeyParts {
		if strings.Contains(k, part) {
			return true
		}
	}
	return false
}

var (
	reCookieHeader = regexp.MustCompile(`(?i)\b(cookies?(?:_content)?)\s*[:=]\s*[^\r\n]+`)
	reAuthHeader   = regexp.MustCompile(`(?i)\bauthorization\s*[:=]\s*(?:bearer|basic)?\s*[^\s,;]+`)
	reCookiePair   = regexp.MustCompile(`(?i)\b(SESSDATA|bili_jct|DedeUserID__ckMd5|DedeUserID|sso_ticket)\s*=\s*[^;\s,"']+`)
	reSecretKV     = regexp.MustCompile(`(?i)\b(password|passwd|pwd|token|secret|api[_-]?key|app[_-]?key|client_secret|access_token|refresh_token)\s*[=:]\s*["']?[^\s,;&"']+`)
)

// redactString 对自由文本（日志消息/字符串属性）中的敏感片段做模式脱敏。
func redactString(s string) string {
	if s == "" {
		return s
	}
	s = reCookieHeader.ReplaceAllString(s, "$1: "+redactedValue)
	s = reAuthHeader.ReplaceAllString(s, "authorization: "+redactedValue)
	s = reCookiePair.ReplaceAllString(s, "$1="+redactedValue)
	s = reSecretKV.ReplaceAllString(s, "$1="+redactedValue)
	return s
}

func sanitizeValue(key string, v slog.Value) any {
	if redactKey(key) {
		return redactedValue
	}
	switch v.Kind() {
	case slog.KindString:
		return redactString(v.String())
	case slog.KindInt64:
		return v.Int64()
	case slog.KindUint64:
		return v.Uint64()
	case slog.KindFloat64:
		return v.Float64()
	case slog.KindBool:
		return v.Bool()
	case slog.KindDuration:
		return v.Duration().String()
	case slog.KindTime:
		return v.Time()
	default:
		return sanitizeAny(v.Any())
	}
}

func sanitizeAny(x any) any {
	switch v := x.(type) {
	case nil:
		return nil
	case string:
		return redactString(v)
	case []byte:
		return redactString(string(v))
	case time.Time:
		return v
	case error:
		return redactString(v.Error())
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, val := range v {
			if redactKey(k) {
				out[k] = redactedValue
				continue
			}
			out[k] = sanitizeAny(val)
		}
		return out
	case map[string]string:
		out := make(map[string]any, len(v))
		for k, val := range v {
			if redactKey(k) {
				out[k] = redactedValue
				continue
			}
			out[k] = redactString(val)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = sanitizeAny(item)
		}
		return out
	case []string:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = redactString(item)
		}
		return out
	default:
		if _, ok := v.(json.Number); ok {
			return v
		}
		// 保守处理未知结构：转为字符串并脱敏，避免带出隐藏凭据。
		return redactString(fmt.Sprint(v))
	}
}
