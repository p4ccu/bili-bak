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

// readJSONBody 读取请求体并做上限、BOM 与首尾空白处理；返回 trimmed 后的 JSON 字节（可能为空）。
func readJSONBody(r *http.Request) ([]byte, error) {
	if r == nil || r.Body == nil {
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, MaxJSONBodyBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取请求体失败: %w", err)
	}
	if len(data) > MaxJSONBodyBytes {
		return nil, fmt.Errorf("%w: 请求体超过 %d 字节", ErrInvalidJSON, MaxJSONBodyBytes)
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}) // UTF-8 BOM 容忍
	return bytes.TrimSpace(data), nil
}

// DecodeJSONBody 解析请求体 JSON 到 dst：
//   - 不校验 Content-Type（兼容 Subscription.vue 以 text/plain;charset=UTF-8 发送的裸 JSON）；
//   - 空请求体（含仅空白/BOM）视为无 body，返回 nil 且不改动 dst（如 update-danmaku 无 body）；
//   - 非法 JSON / 超限返回包装错误（errors.Is(err, ErrInvalidJSON)）。
func DecodeJSONBody(r *http.Request, dst any) error {
	if dst == nil {
		return nil
	}
	trimmed, err := readJSONBody(r)
	if err != nil {
		return err
	}
	if len(trimmed) == 0 {
		return nil
	}
	if err := json.Unmarshal(trimmed, dst); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidJSON, err)
	}
	return nil
}

// DecodeJSONBodyUseNumber 与 DecodeJSONBody 行为一致（含空体/非法 JSON/超限语义），
// 但把 JSON 数字解析为 json.Number 以保留原始字面量：写入 map[string]any 时，
// 124416686 不会先变成 float64 再被格式化成 "1.24416686e+08"（运维工具箱 favId 即此坑，
// 见 POST /api/system/maintenance/run-command）。
func DecodeJSONBodyUseNumber(r *http.Request, dst any) error {
	if dst == nil {
		return nil
	}
	trimmed, err := readJSONBody(r)
	if err != nil {
		return err
	}
	if len(trimmed) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidJSON, err)
	}
	// 与 json.Unmarshal 对齐：顶层值之后不允许再有其它 token（如 {"a":1}{"b":2}）
	if tok, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("%w: 末尾存在多余内容 (%v)", ErrInvalidJSON, tok)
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
