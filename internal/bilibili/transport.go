package bilibili

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type authMode int

const (
	authWeb authMode = iota
	authApp
)

type requestSpec struct {
	host      string
	path      string
	query     string
	auth      authMode
	userAgent string
	referer   string
	noRetry   bool
}

// send 执行带限流、熔断门禁与有限重试的上游请求。
// 仅网络错误与 HTTP 5xx 重试；412/429 与业务错误不重试（412/429 已触发熔断）。
func (c *Client) send(ctx context.Context, spec requestSpec) ([]byte, error) {
	attempts := c.cfg.MaxAttempts
	if spec.noRetry || attempts < 1 {
		attempts = 1
	}
	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		if attempt > 1 {
			if err := c.sleepFor(ctx, c.retryDelay(attempt-1)); err != nil {
				return nil, err
			}
		}
		if err := c.waitPermission(ctx); err != nil {
			return nil, err
		}
		body, retryable, err := c.sendOnce(ctx, spec)
		if err == nil {
			return body, nil
		}
		lastErr = err
		if !retryable || attempt == attempts {
			break
		}
		if ctx.Err() != nil || c.breaker.Open() {
			break
		}
	}
	return nil, lastErr
}

func (c *Client) waitPermission(ctx context.Context) error {
	if err := c.breaker.ErrorSnapshot(); err != nil {
		return err
	}
	if err := c.suspendError(ctx); err != nil {
		return err
	}
	if c.limiter != nil {
		if err := c.limiter.Wait(ctx); err != nil {
			return fmt.Errorf("bilibili: 等待限流令牌失败: %w", err)
		}
	}
	if err := c.breaker.ErrorSnapshot(); err != nil {
		return err
	}
	return c.suspendError(ctx)
}

// suspendError 在持久化风控暂停（go_cache bilibili:suspend）未到期时拦截出站请求，
// 保证进程重启后仍遵守旧版 2h 风控暂停（对齐 rules/01 R5）。
func (c *Client) suspendError(ctx context.Context) error {
	if c == nil || c.suspendUntil == nil {
		return nil
	}
	until, ok := c.suspendUntil(ctx)
	if !ok || until.IsZero() {
		return nil
	}
	now := c.nowTime()
	if !until.After(now) {
		return nil
	}
	return &CircuitOpenError{
		Until:     until,
		Remaining: until.Sub(now),
		Reason:    "bilibili suspend active",
		Source:    "bilibili:suspend",
	}
}

func (c *Client) retryDelay(retryIndex int) time.Duration {
	base := c.cfg.RetryBaseDelay
	for i := 1; i < retryIndex; i++ {
		if base >= c.cfg.RetryMaxDelay/2 {
			base = c.cfg.RetryMaxDelay
			break
		}
		base *= 2
	}
	if base > c.cfg.RetryMaxDelay {
		base = c.cfg.RetryMaxDelay
	}
	if c.cfg.DisableRetryJitter || c.cfg.RetryJitter <= 0 {
		return base
	}
	return base + time.Duration(c.randomFloat()*c.cfg.RetryJitter*float64(base))
}

func (c *Client) sendOnce(ctx context.Context, spec requestSpec) ([]byte, bool, error) {
	fullURL := strings.TrimRight(spec.host, "/") + spec.path
	if spec.query != "" {
		fullURL += "?" + spec.query
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return nil, false, fmt.Errorf("bilibili: 构造请求 %s 失败: %w", spec.path, err)
	}

	if spec.auth == authApp {
		headers, err := c.appRequestHeaders()
		if err != nil {
			return nil, false, err
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
	} else {
		ua := spec.userAgent
		if ua == "" {
			ua = c.cfg.WebUserAgent
		}
		referer := spec.referer
		if referer == "" {
			referer = WebReferer
		}
		req.Header.Set("User-Agent", ua)
		req.Header.Set("Referer", referer)

		cookies, err := c.loadCookies(ctx)
		if err != nil {
			return nil, false, err
		}
		header := BuildCookieHeader(cookies, req.URL.Hostname(), spec.path, c.nowTime())
		if header != "" {
			req.Header.Set("Cookie", header)
		}
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, true, fmt.Errorf("bilibili: 请求 %s 失败: %w", spec.path, err)
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return nil, true, fmt.Errorf("bilibili: 读取 %s 响应失败: %w", spec.path, readErr)
	}

	if resp.StatusCode == http.StatusPreconditionFailed || resp.StatusCode == http.StatusTooManyRequests {
		return nil, false, c.handleHTTPRisk(spec, resp.StatusCode, body)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if code, msg, ok := extractJSONErrorCode(body); ok && (code == -412 || code == 412 || code == -101) {
			return nil, false, c.handleBusinessCode(ctx, spec, code, msg)
		}
		retryable := resp.StatusCode >= 500
		return nil, retryable, &HTTPError{
			StatusCode:  resp.StatusCode,
			Status:      resp.Status,
			Endpoint:    spec.path,
			BodySnippet: bodySnippet(body),
		}
	}

	return body, false, nil
}

func (c *Client) handleHTTPRisk(spec requestSpec, status int, body []byte) error {
	message := parseJSONMessage(body)
	reason := fmt.Sprintf("HTTP %d", status)
	if message != "" {
		reason += ": " + message
	}
	c.log.Warn("[Bilibili] 触发风险控制", "status", status, "endpoint", spec.path, "message", message)
	c.breaker.Trip(reason, spec.path)
	c.wbi.Invalidate()
	return &RiskControlError{HTTPStatus: status, Message: message, Endpoint: spec.path}
}

func (c *Client) handleBusinessCode(ctx context.Context, spec requestSpec, code int, message string) error {
	switch code {
	case -412, 412:
		c.log.Warn("[Bilibili] 触发风险控制", "code", code, "endpoint", spec.path, "message", message)
		reason := fmt.Sprintf("business code %d", code)
		if message != "" {
			reason += ": " + message
		}
		c.breaker.Trip(reason, spec.path)
		c.wbi.Invalidate()
		return &RiskControlError{Code: code, Message: message, Endpoint: spec.path}
	case -101:
		c.log.Error("[Cookie] Cookie 已过期", "endpoint", spec.path, "message", message)
		c.wbi.Invalidate()
		c.notifyCookieExpired(ctx)
		return &APIError{Code: code, Message: message, Endpoint: spec.path}
	default:
		return &APIError{Code: code, Message: message, Endpoint: spec.path}
	}
}
