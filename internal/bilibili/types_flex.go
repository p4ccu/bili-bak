package bilibili

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// FlexInt 是 B 站接口「同一字段在不同稿件上类型不一致」的容错整数类型：
// 上游实际出现过整数当布尔用（如 space/archive/cursor 的 item.state、
// web-interface/view 的 is_upower_exclusive 返回 true/false），按 int 解析会直接
// json.Unmarshal 失败并让整个任务报错重试。
//
// 解析规则（对齐 PHP 的 (int) 宽松语义）：
//   - 整数 / 浮点 → 数值（浮点截断取整）；
//   - 布尔 → true=1、false=0；
//   - 字符串 → "1"/"12" 走数字解析，"true"/"false" 按布尔，空串视为 0；
//   - null / 缺失 → 0；
//   - 其它无法解释的值 → 返回错误（不静默吞掉脏数据）。
//
// 序列化仍输出 JSON 整数，不改变既有线上字段类型（如 invalid/frozen 的 0/1）。
type FlexInt int

// UnmarshalJSON 实现 json.Unmarshaler。
func (f *FlexInt) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = 0
		return nil
	}
	switch string(trimmed) {
	case "true":
		*f = 1
		return nil
	case "false":
		*f = 0
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return fmt.Errorf("bilibili: FlexInt 解析字符串失败: %w", err)
		}
		return f.setFromString(s)
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var num json.Number
	if err := dec.Decode(&num); err != nil {
		return fmt.Errorf("bilibili: FlexInt 不支持的 JSON 值 %s", trimmed)
	}
	return f.setFromNumber(num)
}

func (f *FlexInt) setFromNumber(num json.Number) error {
	if n, err := num.Int64(); err == nil {
		*f = FlexInt(n)
		return nil
	}
	fl, err := num.Float64()
	if err != nil || math.IsNaN(fl) || math.IsInf(fl, 0) {
		return fmt.Errorf("bilibili: FlexInt 非法数字 %q", num.String())
	}
	*f = FlexInt(int64(fl))
	return nil
}

func (f *FlexInt) setFromString(s string) error {
	t := strings.ToLower(strings.TrimSpace(s))
	switch t {
	case "", "false":
		*f = 0
		return nil
	case "true":
		*f = 1
		return nil
	}
	if n, err := strconv.ParseInt(t, 10, 64); err == nil {
		*f = FlexInt(n)
		return nil
	}
	if fl, err := strconv.ParseFloat(t, 64); err == nil && !math.IsNaN(fl) && !math.IsInf(fl, 0) {
		*f = FlexInt(int64(fl))
		return nil
	}
	return fmt.Errorf("bilibili: FlexInt 非法字符串 %q", s)
}
