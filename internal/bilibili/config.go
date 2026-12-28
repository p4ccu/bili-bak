package bilibili

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"time"
)

// 上游主机、请求头与默认参数常量（对应 rules/01_bilibili_client.md §1）。
const (
	DefaultAPIHost    = "https://api.bilibili.com"
	DefaultAppAPIHost = "https://app.biliapi.com"
	DefaultWebHost    = "https://www.bilibili.com"

	// WebUserAgent 是 Web 客户端默认 User-Agent（Chrome 58）。
	WebUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/58.0.3029.110 Safari/537.3"
	// CheckCookieUserAgent 是 Cookie 有效性检查专用 User-Agent（Chrome 128）。
	CheckCookieUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/128.0.0.0 Safari/537.36"
	// AppUserAgent 是 APP 客户端 User-Agent。
	AppUserAgent = "bili-universal/77100100 CFNetwork/1404.0.5 Darwin/22.3.0"

	// WebReferer 是 Web 客户端默认 Referer。
	WebReferer = "https://www.bilibili.com/"
	// CheckCookieReferer 是 Cookie 检查专用 Referer。
	CheckCookieReferer = "https://space.bilibili.com/"

	// DefaultAppKey/DefaultAppSecret 是旧版 BilibiliClient 的 APP 签名常量。
	DefaultAppKey    = "1d8b6e7d45233436"
	DefaultAppSecret = "560c52ccd288fed045859ed18bffd973"

	// 超时、分页与重试默认值。
	DefaultTimeout            = 30 * time.Second
	DefaultConnectTimeout     = 10 * time.Second
	DefaultFavVideosPageSize  = 40
	DefaultWBIKeyTTL          = 30 * time.Minute
	DefaultSuspendDuration    = 2 * time.Hour
	DefaultMaxSuspendDuration = 8 * time.Hour
	DefaultMaxAttempts        = 3
	DefaultRetryBaseDelay     = time.Second
	DefaultRetryMaxDelay      = 60 * time.Second
	DefaultRetryJitter        = 0.2
	DefaultCommentMinCount    = 20
	DefaultCommentMaxPages    = 20
	DefaultSubCommentMaxPages = 3
	// DefaultCommentFetchMaxDuration 是单次评论抓取时间预算：到点返回已抓部分，避免 Job 30m 超时循环。
	DefaultCommentFetchMaxDuration = 6 * time.Minute
	DanmakuSegmentDuration         = 360
	CookieExpiredNotifyInterval    = 24 * time.Hour

	// 限流默认值。
	DefaultRequestsPerSecond = 5
	DefaultBurst             = 10
	DefaultJitter            = 100 * time.Millisecond
)

// Config 是 Client 构造配置。所有零值字段都会回退到与旧版一致的默认值；
// HTTPClient/Logger/Now/Sleep/RandReader 等可用于测试注入。
type Config struct {
	APIHost    string
	AppAPIHost string
	WebHost    string

	HTTPClient     *http.Client
	Timeout        time.Duration
	ConnectTimeout time.Duration

	CookieProvider CookieProvider
	IgnoreCookies  bool

	AppKey    string
	AppSecret string

	Logger      *slog.Logger
	Limiter     *Limiter
	LimiterCfg  *LimiterConfig
	Breaker     *CircuitBreaker
	BreakerCfg  *BreakerConfig
	WBIKeyTTL   time.Duration
	MaxAttempts int

	RetryBaseDelay     time.Duration
	RetryMaxDelay      time.Duration
	RetryJitter        float64
	DisableRetryJitter bool

	FavVideosPageSize int
	Timezone          string

	// OnCookieExpired 在业务码 -101 时触发（默认 24 小时内仅触发一次，可通过
	// ResetCookieExpiredNotification 清除去重标记）。
	OnCookieExpired func(ctx context.Context)

	// SuspendUntil 返回持久化的 B 站风控暂停截止时间（go_cache `bilibili:suspend`）。
	// 非 nil 且返回有效未来时间时，所有出站请求在发送前被拦截（进程重启后仍沿用旧版 2h 暂停语义）。
	SuspendUntil func(ctx context.Context) (time.Time, bool)

	// 测试/运维注入点。
	Now          func() time.Time
	Sleep        func(ctx context.Context, d time.Duration) error
	RandFloat64  func() float64
	RandReader   io.Reader
	WebUserAgent string
	AppUserAgent string
}
