// Package bilibili 提供 B 站上游客户端、WBI 签名、全局限流与 412 熔断器、
// 全量 API 封装及弹幕 Protobuf 解析（对应 docs/refactor/rules/01_bilibili_client.md）。
//
// 本包严格保持外部契约：WBI 混淆表与过滤规则、Cookie Netscape 解析、
// 上游 URL/参数/错误码语义、弹幕 5 字段输出均与旧版 Lua/PHP 实现对齐；
// 不在日志中输出 Cookie/Ticket 等敏感信息。
package bilibili

import (
	"errors"
	"fmt"
	"time"
)

// 语义化哨兵错误。
var (
	// ErrMissingDedeUserID 对应旧版收藏夹列表缺 DedeUserID 异常。
	ErrMissingDedeUserID = errors.New("DedeUserID 不存在")
	// ErrWBIKeysUnavailable 对应旧版无法获取 WBI keys 异常。
	ErrWBIKeysUnavailable = errors.New("无法获取 WBI keys")
	// ErrNotLoggedIn 表示 nav 接口返回 isLogin=false。
	ErrNotLoggedIn = errors.New("Cookie 未登录")
	// ErrInvalidResponse 表示上游响应不符合预期结构（非业务错误码）。
	ErrInvalidResponse = errors.New("上游响应格式无效")
)

// APIError 是 B 站业务错误码（JSON code != 0）的结构化错误。
// 其中 -412/412 会由客户端转换为 RiskControlError，-101 仍为本类型。
type APIError struct {
	Code     int
	Message  string
	Endpoint string
}

// Error 实现 error 接口；不包含任何请求头或 Cookie。
func (e *APIError) Error() string {
	if e.Endpoint != "" {
		return fmt.Sprintf("bilibili api error: endpoint=%s code=%d message=%s", e.Endpoint, e.Code, e.Message)
	}
	return fmt.Sprintf("bilibili api error: code=%d message=%s", e.Code, e.Message)
}

// HTTPError 表示上游返回非 2xx 且不属于风控/Cookie 过期的 HTTP 错误。
type HTTPError struct {
	StatusCode  int
	Status      string
	Endpoint    string
	BodySnippet string
}

// Error 实现 error 接口。
func (e *HTTPError) Error() string {
	if e.Status != "" {
		return fmt.Sprintf("bilibili http error: endpoint=%s status=%s(%d)", e.Endpoint, e.Status, e.StatusCode)
	}
	return fmt.Sprintf("bilibili http error: endpoint=%s status=%d", e.Endpoint, e.StatusCode)
}

// RiskControlError 表示触发 B 站风控（HTTP 412/429 或业务码 -412/412）。
// 触发时共享熔断器会同时打开，后续请求将直接返回 CircuitOpenError。
type RiskControlError struct {
	HTTPStatus int
	Code       int
	Message    string
	Endpoint   string
}

// Error 实现 error 接口。
func (e *RiskControlError) Error() string {
	switch {
	case e.HTTPStatus != 0:
		if e.Endpoint != "" {
			return fmt.Sprintf("bilibili risk control: HTTP %d endpoint=%s", e.HTTPStatus, e.Endpoint)
		}
		return fmt.Sprintf("bilibili risk control: HTTP %d", e.HTTPStatus)
	case e.Code != 0:
		if e.Endpoint != "" {
			return fmt.Sprintf("bilibili risk control: code=%d endpoint=%s message=%s", e.Code, e.Endpoint, e.Message)
		}
		return fmt.Sprintf("bilibili risk control: code=%d message=%s", e.Code, e.Message)
	default:
		return "bilibili risk control"
	}
}

// VideoStatusError 对应旧版 ApiGetVideoStatusException：
// 稿件不可见(62002)、审核中(62004)、仅 UP 主可见(62012)。
type VideoStatusError struct {
	Code    int
	Message string
}

// Error 实现 error 接口。
func (e *VideoStatusError) Error() string {
	return fmt.Sprintf("bilibili video status abnormal: code=%d message=%s", e.Code, e.Message)
}

// CircuitOpenError 表示全局 412 熔断器处于打开状态，本次请求未发往上游。
type CircuitOpenError struct {
	Until     time.Time
	Remaining time.Duration
	Reason    string
	Source    string
}

// Error 实现 error 接口。
func (e *CircuitOpenError) Error() string {
	reason := e.Reason
	if reason == "" {
		reason = "risk control cooldown"
	}
	if e.Remaining > 0 {
		return fmt.Sprintf("bilibili circuit breaker open: %s (source=%s, retry after %s)", reason, e.Source, e.Remaining.Round(time.Second))
	}
	return fmt.Sprintf("bilibili circuit breaker open: %s (source=%s)", reason, e.Source)
}

// IsAPIErrorCode 判断错误链中是否包含指定业务码的 APIError。
func IsAPIErrorCode(err error, code int) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Code == code
}

// AsAPIError 提取错误链中的 *APIError。
func AsAPIError(err error) (*APIError, bool) {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr, true
	}
	return nil, false
}

// IsRiskControl 判断错误链中是否包含触发风控的 RiskControlError。
func IsRiskControl(err error) bool {
	var risk *RiskControlError
	return errors.As(err, &risk)
}

// IsCircuitOpen 判断错误链中是否包含 CircuitOpenError。
func IsCircuitOpen(err error) bool {
	var open *CircuitOpenError
	return errors.As(err, &open)
}

// IsCookieExpired 判断错误链是否为 Cookie 过期（业务码 -101）。
func IsCookieExpired(err error) bool {
	return IsAPIErrorCode(err, -101)
}

// IsVideoStatusError 判断错误链中是否包含稿件状态异常 VideoStatusError。
func IsVideoStatusError(err error) bool {
	var status *VideoStatusError
	return errors.As(err, &status)
}

// isVideoStatusAbnormalCode 判断业务码是否属于稿件状态异常（不重试）。
func isVideoStatusAbnormalCode(code int) bool {
	switch code {
	case 62002, 62004, 62012:
		return true
	default:
		return false
	}
}
