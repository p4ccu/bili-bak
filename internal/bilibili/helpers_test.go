package bilibili

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"testing"
	"time"
)

const (
	testImgURL  = "https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png"
	testSubURL  = "https://i0.hdslb.com/bfs/wbi/492caffa8a1af62449548615ff92f4f.png"
	testImgKey  = "7cd084941338484aae1ad9425b84077c"
	testSubKey  = "492caffa8a1af62449548615ff92f4f"
	testMixin   = "241d6124a53c906c4a49931a704a4fa8"
	testFixedTS = int64(1767312000)
)

const testCookieContent = "# Netscape HTTP Cookie File\n" +
	"127.0.0.1\tFALSE\t/\tFALSE\t0\tSESSDATA\tsess-secret\n" +
	"127.0.0.1\tFALSE\t/\tFALSE\t0\tbili_jct\tjct-secret\n" +
	"127.0.0.1\tFALSE\t/\tFALSE\t0\tDedeUserID\t4242\n"

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock(t time.Time) *fakeClock { return &fakeClock{t: t} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type recordingSleep struct {
	mu    sync.Mutex
	calls []time.Duration
}

func (s *recordingSleep) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	s.calls = append(s.calls, d)
	s.mu.Unlock()
	return nil
}

func (s *recordingSleep) Calls() []time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]time.Duration, len(s.calls))
	copy(out, s.calls)
	return out
}

func (s *recordingSleep) Reset() {
	s.mu.Lock()
	s.calls = nil
	s.mu.Unlock()
}

type testOptions struct {
	cookieProvider  CookieProvider
	ignoreCookies   bool
	clock           *fakeClock
	sleeps          *recordingSleep
	breakerCfg      *BreakerConfig
	limiterCfg      *LimiterConfig
	maxAttempts     int
	wbiTTL          time.Duration
	onCookieExpired func(context.Context)
	logger          *slog.Logger
	favPageSize     int
	randReader      io.Reader
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func bufferLogger(buf *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

func testClock() *fakeClock {
	return newFakeClock(time.Unix(testFixedTS, 0).UTC())
}

func newClientForServer(t *testing.T, serverURL string, opts testOptions) (*Client, *fakeClock, *recordingSleep) {
	t.Helper()
	clock := opts.clock
	if clock == nil {
		clock = testClock()
	}
	sleeps := opts.sleeps
	if sleeps == nil {
		sleeps = &recordingSleep{}
	}
	cookieProvider := opts.cookieProvider
	if cookieProvider == nil && !opts.ignoreCookies {
		cookieProvider = StaticCookieProvider(testCookieContent)
	}
	logger := opts.logger
	if logger == nil {
		logger = discardLogger()
	}
	breakerCfg := BreakerConfig{BaseCooldown: time.Hour, MaxCooldown: 4 * time.Hour, Now: clock.Now}
	if opts.breakerCfg != nil {
		breakerCfg = *opts.breakerCfg
		if breakerCfg.Now == nil {
			breakerCfg.Now = clock.Now
		}
	}
	limiterCfg := LimiterConfig{
		RequestsPerSecond: 100000,
		Burst:             100000,
		Jitter:            0,
		SleepFunc:         sleeps.Sleep,
		RandFloat64:       func() float64 { return 0.5 },
	}
	if opts.limiterCfg != nil {
		limiterCfg = *opts.limiterCfg
		if limiterCfg.SleepFunc == nil {
			limiterCfg.SleepFunc = sleeps.Sleep
		}
		if limiterCfg.RandFloat64 == nil {
			limiterCfg.RandFloat64 = func() float64 { return 0.5 }
		}
	}
	attempts := opts.maxAttempts
	if attempts <= 0 {
		attempts = 1
	}
	ttl := opts.wbiTTL
	if ttl <= 0 {
		ttl = 30 * time.Minute
	}
	cfg := Config{
		APIHost:            serverURL,
		AppAPIHost:         serverURL,
		WebHost:            serverURL,
		CookieProvider:     cookieProvider,
		IgnoreCookies:      opts.ignoreCookies,
		Logger:             logger,
		LimiterCfg:         &limiterCfg,
		BreakerCfg:         &breakerCfg,
		MaxAttempts:        attempts,
		RetryBaseDelay:     time.Millisecond,
		RetryMaxDelay:      4 * time.Millisecond,
		DisableRetryJitter: true,
		WBIKeyTTL:          ttl,
		FavVideosPageSize:  opts.favPageSize,
		OnCookieExpired:    opts.onCookieExpired,
		Now:                clock.Now,
		Sleep:              sleeps.Sleep,
		RandFloat64:        func() float64 { return 0.5 },
		RandReader:         opts.randReader,
	}
	return NewClient(cfg), clock, sleeps
}

func writeJSON(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, body)
}

func writeEnvelope(w http.ResponseWriter, code int, message string, data any) {
	w.Header().Set("Content-Type", "application/json")
	payload := map[string]any{
		"code":    code,
		"message": message,
		"ttl":     1,
		"data":    data,
	}
	_ = json.NewEncoder(w).Encode(payload)
}

func navDataJSON(isLogin bool) string {
	return fmt.Sprintf(`{"isLogin":%t,"mid":4242,"uname":"tester","face":"https://i0.hdslb.com/bfs/face/a.jpg","wbi_img":{"img_url":%q,"sub_url":%q}}`, isLogin, testImgURL, testSubURL)
}

func writeNav(w http.ResponseWriter) {
	writeJSON(w, `{"code":0,"message":"0","ttl":1,"data":`+navDataJSON(true)+`}`)
}

// validateWbiQuery 校验请求上的 WBI 签名与测试 keys 完全一致（raw query 逐字节匹配）。
// 返回解析后的 query 参数。
func validateWbiQuery(t *testing.T, r *http.Request) url.Values {
	t.Helper()
	values := r.URL.Query()
	if values.Get("w_rid") == "" {
		t.Fatalf("缺少 w_rid: raw=%s", r.URL.RawQuery)
	}
	params := make(map[string]any, len(values))
	for k, vs := range values {
		if k == "w_rid" || len(vs) == 0 {
			continue
		}
		params[k] = vs[0]
	}
	expected := EncWbi(params, testImgKey, testSubKey)
	if r.URL.RawQuery != expected {
		t.Fatalf("WBI query 不匹配:\n got=%s\nwant=%s", r.URL.RawQuery, expected)
	}
	return values
}
