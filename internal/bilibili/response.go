package bilibili

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
)

type apiEnvelope struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	TTL     int             `json:"ttl"`
	Data    json.RawMessage `json:"data"`
}

// doJSON 请求并解析标准 {code,message,ttl,data} 信封。
// code==0 视为成功并重置熔断器连续计数；code!=0 返回 typed error。
func (c *Client) doJSON(ctx context.Context, spec requestSpec) (json.RawMessage, error) {
	return c.doJSONTolerate(ctx, spec, nil)
}

// doJSONTolerate 与 doJSON 相同，但当 tolerate(code) 为真且响应仍带 data 时返回该 data
// 而不报错。用于 nav：B 站在 -101（未登录/Cookie 过期）响应里依然返回 data.wbi_img，
// 旧版 WbiSigner 直接读 data.wbi_img 不判 code；Go 若按业务码丢弃会导致弹幕、评论、
// WBI 分 P 在未登录/登录态失效时全部失败。
// 无论是否容忍，仍会执行 handleBusinessCode 的日志 / 熔断 / Cookie 过期通知副作用。
func (c *Client) doJSONTolerate(ctx context.Context, spec requestSpec, tolerate func(code int) bool) (json.RawMessage, error) {
	body, err := c.send(ctx, spec)
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("bilibili: %s 响应为空: %w", spec.path, ErrInvalidResponse)
	}
	var env apiEnvelope
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return nil, fmt.Errorf("bilibili: 解析 %s 响应失败: %w", spec.path, err)
	}
	if env.Code != 0 {
		codeErr := c.handleBusinessCode(ctx, spec, env.Code, env.Message)
		if tolerate != nil && tolerate(env.Code) && !isJSONNull(env.Data) {
			return env.Data, nil
		}
		return nil, codeErr
	}
	c.breaker.RecordSuccess()
	return env.Data, nil
}

// doBinary 请求二进制接口（弹幕 seg.so）。
// 若上游返回 JSON 错误信封则按业务码分类；成功响应返回原始字节。
func (c *Client) doBinary(ctx context.Context, spec requestSpec) ([]byte, error) {
	body, err := c.send(ctx, spec)
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var env struct {
			Code    *int   `json:"code"`
			Message string `json:"message"`
		}
		if json.Unmarshal(trimmed, &env) == nil && env.Code != nil {
			if *env.Code != 0 {
				return nil, c.handleBusinessCode(ctx, spec, *env.Code, env.Message)
			}
			return nil, fmt.Errorf("bilibili: %s 返回 JSON 而非 protobuf: %w", spec.path, ErrInvalidResponse)
		}
	}
	c.breaker.RecordSuccess()
	return body, nil
}

func isJSONNull(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
}

func encodeQuery(params map[string]string) string {
	if len(params) == 0 {
		return ""
	}
	values := url.Values{}
	for k, v := range params {
		values.Set(k, v)
	}
	return values.Encode()
}

func parseJSONMessage(body []byte) string {
	var env struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(bytes.TrimSpace(body), &env) == nil {
		return env.Message
	}
	return ""
}

func extractJSONErrorCode(body []byte) (int, string, bool) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return 0, "", false
	}
	var env struct {
		Code    *int   `json:"code"`
		Message string `json:"message"`
	}
	if json.Unmarshal(trimmed, &env) != nil || env.Code == nil {
		return 0, "", false
	}
	return *env.Code, env.Message, true
}

func bodySnippet(body []byte) string {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return ""
	}
	const maxSnippet = 512
	if len(trimmed) > maxSnippet {
		trimmed = trimmed[:maxSnippet]
	}
	return string(trimmed)
}
