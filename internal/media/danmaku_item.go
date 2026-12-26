package media

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// 磁盘弹幕文件字段常量（对齐 DanmakuFileStore）。
const (
	DanmakuDefaultMode  int64 = 1
	DanmakuDefaultColor int64 = 16777215
	DanmakuGzipLevel          = 6
)

// DanmakuItem 是磁盘弹幕文件的固定 5 键条目：{id, progress, mode, color, content}。
//   - ID 可 nil / int64 / string（与 PHP 原样保留一致；nil 序列化为 JSON null）；
//   - Progress 毫秒；Mode 默认 1；Color 默认 16777215；Content 经 UTF-8 清洗。
type DanmakuItem struct {
	ID       any    `json:"id"`
	Progress int64  `json:"progress"`
	Mode     int64  `json:"mode"`
	Color    int64  `json:"color"`
	Content  string `json:"content"`
}

// NormalizeDanmakuItem 归一化条目：
//   - 缺失/空 id → nil；
//   - mode 0（缺省）→ 1；color 0（缺省）→ 16777215（0 值视为缺省，黑边 0 不保留）；
//   - content 非法 UTF-8 字节替换为 U+FFFD（JSON_INVALID_UTF8_SUBSTITUTE 等价）。
func NormalizeDanmakuItem(it DanmakuItem) DanmakuItem {
	it.ID = normalizeDanmakuID(it.ID)
	if it.Mode == 0 {
		it.Mode = DanmakuDefaultMode
	}
	if it.Color == 0 {
		it.Color = DanmakuDefaultColor
	}
	it.Content = scrubUTF8(it.Content)
	return it
}

func normalizeDanmakuID(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		if x == "" {
			return nil
		}
		return x
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil
		}
		if x == math.Trunc(x) {
			return int64(x)
		}
		return x
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n
		}
		if f, err := x.Float64(); err == nil {
			return normalizeDanmakuID(f)
		}
		return x.String()
	default:
		return v
	}
}

// ParseDanmakuMap 把原始 JSON/数据库行（map 形态）解析为条目，缺失字段应用默认值。
func ParseDanmakuMap(raw map[string]any) DanmakuItem {
	it := DanmakuItem{
		ID:       raw["id"],
		Progress: int64OrDefault(raw["progress"], 0),
		Mode:     int64OrDefault(raw["mode"], DanmakuDefaultMode),
		Color:    int64OrDefault(raw["color"], DanmakuDefaultColor),
		Content:  phpValueString(raw["content"]),
	}
	return NormalizeDanmakuItem(it)
}

// phpValueString 近似 PHP 字符串转换（用于去重键拼接）。
func phpValueString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "1"
		}
		return ""
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case json.Number:
		return x.String()
	default:
		return fmt.Sprint(x)
	}
}

func int64OrDefault(v any, def int64) int64 {
	switch x := v.(type) {
	case nil:
		return def
	case int:
		return int64(x)
	case int64:
		return x
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return def
		}
		return int64(x)
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n
		}
		if f, err := x.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return int64(f)
		}
		return def
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return def
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return int64(f)
		}
		return def
	case bool:
		if x {
			return 1
		}
		return 0
	default:
		return def
	}
}

func scrubUTF8(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	return strings.ToValidUTF8(s, "\uFFFD")
}

// DanmakuDedupeKey 复刻 DanmakuFileStore::dedupe 的去重键：
//   - 有 id（非 null、非空串）→ `i:{id}`；
//   - 否则 → `s:{md5(content|progress|mode)}`。
func DanmakuDedupeKey(it DanmakuItem) string {
	if it.ID != nil {
		s := phpValueString(it.ID)
		if _, isStr := it.ID.(string); !isStr || s != "" {
			if s != "" {
				return "i:" + s
			}
		}
	}
	fingerprint := it.Content + "|" + strconv.FormatInt(it.Progress, 10) + "|" + strconv.FormatInt(it.Mode, 10)
	sum := md5.Sum([]byte(fingerprint))
	return "s:" + hex.EncodeToString(sum[:])
}

// DedupeDanmakuItems 去重合并：后出现覆盖先出现，保留首次出现位置（对齐 PHP 数组键赋值语义）。
func DedupeDanmakuItems(items []DanmakuItem) []DanmakuItem {
	order := make([]string, 0, len(items))
	byKey := make(map[string]DanmakuItem, len(items))
	for _, raw := range items {
		it := NormalizeDanmakuItem(raw)
		key := DanmakuDedupeKey(it)
		if _, exists := byKey[key]; !exists {
			order = append(order, key)
		}
		byKey[key] = it
	}
	out := make([]DanmakuItem, 0, len(order))
	for _, key := range order {
		out = append(out, byKey[key])
	}
	return out
}

// encodeDanmakuJSON 序列化为 JSON 数组（不转义 HTML/斜杠，保留 Unicode）。
func encodeDanmakuJSON(items []DanmakuItem) ([]byte, error) {
	if items == nil {
		items = make([]DanmakuItem, 0)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(items); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// decodeDanmakuPayload 解析弹幕 JSON（顶层数组或对象取值；兼容非 gzip 明文）。
// 返回合并后的规范化条目；顶层非法返回 ok=false（对应 PHP corrupt 分支）。
func decodeDanmakuPayload(data []byte) ([]DanmakuItem, bool) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, false
	}
	var list []any
	if err := json.Unmarshal(trimmed, &list); err != nil {
		var obj map[string]any
		if err2 := json.Unmarshal(trimmed, &obj); err2 != nil {
			return nil, false
		}
		keys := make([]string, 0, len(obj))
		for k := range obj {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		list = make([]any, 0, len(keys))
		for _, k := range keys {
			list = append(list, obj[k])
		}
	}
	out := make([]DanmakuItem, 0, len(list))
	for _, v := range list {
		m, ok := v.(map[string]any)
		if !ok {
			continue
		}
		out = append(out, ParseDanmakuMap(m))
	}
	return out, true
}
