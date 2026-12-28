package bilibili

import (
	"context"
	cryptorand "crypto/rand"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Client 是 B 站上游客户端：动态 Cookie、限流、412 熔断、WBI 签名与全部 API 封装。
// 所有导出方法均并发安全，ctx 必须作为第一个参数传入。
type Client struct {
	cfg        Config
	httpClient *http.Client
	limiter    *Limiter
	breaker    *CircuitBreaker
	wbi        *WbiSigner
	log        *slog.Logger
	now        func() time.Time
	sleep      func(ctx context.Context, d time.Duration) error
	randFloat  func() float64
	randReader io.Reader
	loc        *time.Location

	suspendUntil func(ctx context.Context) (time.Time, bool)

	randMu sync.Mutex

	cookieExpiredMu sync.Mutex
	cookieExpiredAt time.Time
}

// NewClient 构造 B 站客户端并填充默认值。
func NewClient(cfg Config) *Client {
	cfg = withConfigDefaults(cfg)

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = newDefaultHTTPClient(cfg.Timeout, cfg.ConnectTimeout)
	}

	limiter := cfg.Limiter
	if limiter == nil {
		lc := DefaultLimiterConfig()
		if cfg.LimiterCfg != nil {
			lc = *cfg.LimiterCfg
		}
		if lc.SleepFunc == nil {
			lc.SleepFunc = cfg.Sleep
		}
		if lc.RandFloat64 == nil {
			lc.RandFloat64 = cfg.RandFloat64
		}
		limiter = NewLimiter(lc)
	}

	breaker := cfg.Breaker
	if breaker == nil {
		bc := DefaultBreakerConfig()
		if cfg.BreakerCfg != nil {
			bc = *cfg.BreakerCfg
		}
		if bc.Now == nil {
			bc.Now = cfg.Now
		}
		breaker = NewCircuitBreaker(bc)
	}

	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}

	c := &Client{
		cfg:        cfg,
		httpClient: httpClient,
		limiter:    limiter,
		breaker:    breaker,
		log:        log,
		now:        cfg.Now,
		sleep:      cfg.Sleep,
		randFloat:  cfg.RandFloat64,
		randReader: cfg.RandReader,
		loc:        loadLocation(cfg.Timezone),

		suspendUntil: cfg.SuspendUntil,
	}
	c.wbi = NewWbiSigner(c.fetchWbiKeys, cfg.WBIKeyTTL, cfg.Now)
	return c
}

func withConfigDefaults(cfg Config) Config {
	if strings.TrimSpace(cfg.APIHost) == "" {
		cfg.APIHost = DefaultAPIHost
	}
	if strings.TrimSpace(cfg.AppAPIHost) == "" {
		cfg.AppAPIHost = DefaultAppAPIHost
	}
	if strings.TrimSpace(cfg.WebHost) == "" {
		cfg.WebHost = DefaultWebHost
	}
	cfg.APIHost = strings.TrimRight(cfg.APIHost, "/")
	cfg.AppAPIHost = strings.TrimRight(cfg.AppAPIHost, "/")
	cfg.WebHost = strings.TrimRight(cfg.WebHost, "/")

	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultTimeout
	}
	if cfg.ConnectTimeout <= 0 {
		cfg.ConnectTimeout = DefaultConnectTimeout
	}
	if cfg.AppKey == "" {
		cfg.AppKey = DefaultAppKey
	}
	if cfg.AppSecret == "" {
		cfg.AppSecret = DefaultAppSecret
	}
	if cfg.WBIKeyTTL <= 0 {
		cfg.WBIKeyTTL = DefaultWBIKeyTTL
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = DefaultMaxAttempts
	}
	if cfg.RetryBaseDelay <= 0 {
		cfg.RetryBaseDelay = DefaultRetryBaseDelay
	}
	if cfg.RetryMaxDelay <= 0 {
		cfg.RetryMaxDelay = DefaultRetryMaxDelay
	}
	if cfg.RetryJitter <= 0 {
		cfg.RetryJitter = DefaultRetryJitter
	}
	if cfg.FavVideosPageSize <= 0 {
		cfg.FavVideosPageSize = DefaultFavVideosPageSize
	}
	if strings.TrimSpace(cfg.Timezone) == "" {
		cfg.Timezone = "Asia/Shanghai"
	}
	if cfg.WebUserAgent == "" {
		cfg.WebUserAgent = WebUserAgent
	}
	if cfg.AppUserAgent == "" {
		cfg.AppUserAgent = AppUserAgent
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Sleep == nil {
		cfg.Sleep = sleepWithContext
	}
	if cfg.RandFloat64 == nil {
		cfg.RandFloat64 = defaultRandFloat64
	}
	if cfg.RandReader == nil {
		cfg.RandReader = cryptorand.Reader
	}
	return cfg
}

func newDefaultHTTPClient(timeout, connectTimeout time.Duration) *http.Client {
	transport, ok := http.DefaultTransport.(*http.Transport)
	var cloned *http.Transport
	if ok && transport != nil {
		cloned = transport.Clone()
	} else {
		cloned = &http.Transport{}
	}
	cloned.DialContext = (&net.Dialer{Timeout: connectTimeout, KeepAlive: 30 * time.Second}).DialContext
	return &http.Client{Timeout: timeout, Transport: cloned}
}

func loadLocation(name string) *time.Location {
	if loc, err := time.LoadLocation(name); err == nil {
		return loc
	}
	if name == "" || name == "Asia/Shanghai" || name == "CST" {
		return time.FixedZone("CST", 8*60*60)
	}
	return time.UTC
}
