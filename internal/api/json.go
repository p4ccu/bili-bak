package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// MaxJSONBodyBytes 是 JSON 请求体上限（10 MiB，兼容大配置 payload）。
const MaxJSONBodyBytes = 10 << 20

// ErrInvalidJSON 表示请求体不是合法 JSON。
var ErrInvalidJSON = errors.New("invalid JSON body")

// DecodeJSONBody 解析请求体 JSON 到 dst：
//   - 不校验 Content-Type（兼容 Subscription.vue 以 text/plain;charset=UTF-8 发送的裸 JSON）；
//   - 空请求体（含仅空白/BOM）视为无 body，返回 nil 且不改动 dst（如 update-danmaku 无 body）；
//   - 非法 JSON / 超限返回包装错误（errors.Is(err, ErrInvalidJSON)）。
func DecodeJSONBody(r *http.Request, dst any) error {
	if r == nil || r.Body == nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, MaxJSONBodyBytes+1))
	if err != nil {
		return fmt.Errorf("读取请求体失败: %w", err)
	}
	if len(data) > MaxJSONBodyBytes {
		return fmt.Errorf("%w: 请求体超过 %d 字节", ErrInvalidJSON, MaxJSONBodyBytes)
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}) // UTF-8 BOM 容忍
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil
	}
	if dst == nil {
		return nil
	}
	if err := json.Unmarshal(trimmed, dst); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidJSON, err)
	}
	return nil
}

// WriteJSON 写出 JSON 响应：
//   - Content-Type: application/json（与 Laravel JsonResponse 一致）；
//   - 禁用 HTML 转义（< > & 与 UTF-8 原样输出，匹配 Laravel 默认 JSON_UNESCAPED_SLASHES|Unicode 输出）；
//   - 不追加尾部换行（Laravel JsonResponse 无换行）。
func WriteJSON(w http.ResponseWriter, status int, v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return err
	}
	body := bytes.TrimRight(buf.Bytes(), "\n")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, err := w.Write(body)
	return err
}

// WriteJSONError 写出 {"message": message} 形态的错误响应。
func WriteJSONError(w http.ResponseWriter, status int, message string) {
	_ = WriteJSON(w, status, map[string]string{"message": message})
}
