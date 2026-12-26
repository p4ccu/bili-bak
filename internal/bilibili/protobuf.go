package bilibili

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"google.golang.org/protobuf/encoding/protowire"
)

// 弹幕默认值（与 DanmakuFileStore / 旧版解析器一致）。
const (
	DefaultDanmakuMode  int32 = 1
	DefaultDanmakuColor int64 = 16777215
)

// Danmaku 是落盘与 API 使用的 5 字段结构：
// {id, progress, mode, color, content}；progress 单位为毫秒。
type Danmaku struct {
	ID       int64  `json:"id"`
	Progress int64  `json:"progress"`
	Mode     int32  `json:"mode"`
	Color    int64  `json:"color"`
	Content  string `json:"content"`
}

// ParseDanmakuProtobuf 解析 B 站 DmSegMobileReply（dm/web/seg.so）protobuf 分包：
// 外层 repeated DanmakuElem elems = field 1 (length-delimited)。
// 未知字段按 wire type 跳过；字段号与旧版手写解析器一致（id=1, progress=2,
// mode=3, color=5, content=7）。
func ParseDanmakuProtobuf(data []byte) ([]Danmaku, error) {
	out := make([]Danmaku, 0)
	b := data
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return nil, fmt.Errorf("bilibili: 解析弹幕 protobuf tag 失败: %w", protowire.ParseError(n))
		}
		b = b[n:]
		if num == 1 && typ == protowire.BytesType {
			msg, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return nil, fmt.Errorf("bilibili: 解析弹幕元素失败: %w", protowire.ParseError(m))
			}
			b = b[m:]
			elem, err := parseDanmakuElem(msg)
			if err != nil {
				return nil, err
			}
			out = append(out, elem)
			continue
		}
		m := protowire.ConsumeFieldValue(num, typ, b)
		if m < 0 {
			return nil, fmt.Errorf("bilibili: 跳过弹幕 protobuf 字段失败: %w", protowire.ParseError(m))
		}
		b = b[m:]
	}
	return out, nil
}

func parseDanmakuElem(data []byte) (Danmaku, error) {
	elem := Danmaku{
		Mode:  DefaultDanmakuMode,
		Color: DefaultDanmakuColor,
	}
	colorSet := false
	b := data
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return elem, fmt.Errorf("bilibili: 解析弹幕字段 tag 失败: %w", protowire.ParseError(n))
		}
		b = b[n:]
		switch typ {
		case protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return elem, fmt.Errorf("bilibili: 解析弹幕 varint 字段失败: %w", protowire.ParseError(m))
			}
			b = b[m:]
			switch num {
			case 1:
				elem.ID = int64(v)
			case 2:
				elem.Progress = int64(v)
			case 3:
				elem.Mode = int32(v)
				if elem.Mode == 0 {
					elem.Mode = DefaultDanmakuMode
				}
			case 5:
				elem.Color = int64(v)
				colorSet = true
			}
		case protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return elem, fmt.Errorf("bilibili: 解析弹幕 bytes 字段失败: %w", protowire.ParseError(m))
			}
			b = b[m:]
			if num == 7 {
				elem.Content = SanitizeUTF8(string(v))
			}
		default:
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return elem, fmt.Errorf("bilibili: 跳过弹幕未知字段失败: %w", protowire.ParseError(m))
			}
			b = b[m:]
		}
	}
	if !colorSet {
		elem.Color = DefaultDanmakuColor
	}
	if elem.Mode == 0 {
		elem.Mode = DefaultDanmakuMode
	}
	return elem, nil
}

// SanitizeUTF8 将非法 UTF-8 字节逐个替换为 U+FFFD（与 PHP JSON_INVALID_UTF8_SUBSTITUTE 对齐）。
// 合法 UTF-8（包括原本合法的 U+FFFD 编码）保持不变。
func SanitizeUTF8(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			b.WriteRune(utf8.RuneError)
			i++
			continue
		}
		b.WriteString(s[i : i+size])
		i += size
	}
	return b.String()
}
