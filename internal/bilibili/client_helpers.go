package bilibili

import (
	"context"
	cryptorand "crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/storage"
)

// Breaker 返回共享 412 熔断器（供调度器/运维查询与手动恢复）。
func (c *Client) Breaker() *CircuitBreaker { return c.breaker }

// Limiter 返回全局限流器。
func (c *Client) Limiter() *Limiter { return c.limiter }

// WBI 返回 WBI 签名缓存器。
func (c *Client) WBI() *WbiSigner { return c.wbi }

// InvalidateWBIKeys 主动失效 WBI key 缓存。
func (c *Client) InvalidateWBIKeys() { c.wbi.Invalidate() }

// ResetCookieExpiredNotification 清除 Cookie 过期通知的 24h 去重标记
// （对应旧版上传新 Cookie 后 clearCookieExpiredNotification）。
func (c *Client) ResetCookieExpiredNotification() {
	c.cookieExpiredMu.Lock()
	c.cookieExpiredAt = time.Time{}
	c.cookieExpiredMu.Unlock()
}

// Location 返回用于评论时间格式化的时区（默认 Asia/Shanghai）。
func (c *Client) Location() *time.Location { return c.loc }

func (c *Client) nowTime() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *Client) randomFloat() float64 {
	c.randMu.Lock()
	defer c.randMu.Unlock()
	r := c.randFloat()
	if r < 0 {
		return 0
	}
	if r >= 1 {
		return 0.999999
	}
	return r
}

// loadCookies 每次请求动态读取 Cookie 提供者并解析 Netscape 7 列。
// 空内容在 IgnoreCookies=true 时视为无 Cookie，否则返回 ErrEmptyCookieContent。
func (c *Client) loadCookies(ctx context.Context) ([]storage.NetscapeCookie, error) {
	if c.cfg.CookieProvider == nil {
		if c.cfg.IgnoreCookies {
			return nil, nil
		}
		return nil, ErrEmptyCookieContent
	}
	content, exists, err := c.cfg.CookieProvider.CookieContent(ctx)
	if err != nil {
		return nil, formatCookieError(err)
	}
	if !exists {
		content = ""
	}
	cookies, err := storage.ParseCookiesNetscape(content)
	if err != nil {
		if c.cfg.IgnoreCookies && (err == ErrEmptyCookieContent || content == "" || content == "0") {
			return nil, nil
		}
		return nil, err
	}
	return cookies, nil
}

func (c *Client) notifyCookieExpired(ctx context.Context) {
	if c.cfg.OnCookieExpired == nil {
		return
	}
	now := c.nowTime()
	c.cookieExpiredMu.Lock()
	if !c.cookieExpiredAt.IsZero() && now.Sub(c.cookieExpiredAt) < CookieExpiredNotifyInterval {
		c.cookieExpiredMu.Unlock()
		return
	}
	c.cookieExpiredAt = now
	c.cookieExpiredMu.Unlock()
	c.cfg.OnCookieExpired(ctx)
}

func (c *Client) sleepFor(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	return c.sleep(ctx, d)
}

func (c *Client) sleepRange(ctx context.Context, min, max time.Duration) error {
	if max <= min {
		return c.sleepFor(ctx, min)
	}
	d := min + time.Duration(c.randomFloat()*float64(max-min))
	return c.sleepFor(ctx, d)
}

// appRequestHeaders 生成 APP 客户端随机设备头（旧版 getAppClient 规则）。
// 每次请求独立随机；不携带 Cookie。
func (c *Client) appRequestHeaders() (map[string]string, error) {
	buvid, err := randomHex(c.randReader, 16)
	if err != nil {
		return nil, err
	}
	displayID, err := randomHex(c.randReader, 6)
	if err != nil {
		return nil, err
	}
	deviceID, err := randomHex(c.randReader, 20)
	if err != nil {
		return nil, err
	}
	return map[string]string{
		"User-Agent": c.cfg.AppUserAgent,
		"Buvid":      "XY" + buvid,
		"Display-ID": "MAC-" + strings.ToUpper(displayID),
		"Device-ID":  deviceID,
		"Channel":    "AppStore",
		"App-Key":    "iphone",
		"Env":        "prod",
	}, nil
}

func randomHex(reader io.Reader, n int) (string, error) {
	if reader == nil {
		reader = cryptorand.Reader
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(reader, buf); err != nil {
		return "", fmt.Errorf("bilibili: 生成随机设备头失败: %w", err)
	}
	return hex.EncodeToString(buf), nil
}
