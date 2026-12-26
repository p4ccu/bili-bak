package bilibili

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// wbiMixinKeyEncTab 严格复刻旧版 WbiSigner.php 的 64 项混淆表。
var wbiMixinKeyEncTab = [64]int{
	46, 47, 18, 2, 53, 8, 23, 32, 15, 50, 10, 31, 58, 3, 45, 35, 27, 43, 5, 49,
	33, 9, 42, 19, 29, 28, 14, 39, 12, 38, 41, 13, 37, 48, 7, 16, 24, 55, 40,
	61, 26, 17, 0, 1, 60, 51, 30, 4, 22, 25, 54, 21, 56, 59, 6, 63, 57, 62, 11,
	36, 20, 34, 44, 52,
}

const wbiMixinKeyLength = 32

// ExtractWbiKey 从 wbi_img 的 img_url/sub_url 提取 key：
// 取最后一个 "/" 之后的文件名，并去掉最后 4 个字符（通常是 .png）。
func ExtractWbiKey(rawURL string) string {
	idx := strings.LastIndex(rawURL, "/")
	name := rawURL
	if idx >= 0 {
		name = rawURL[idx+1:]
	}
	if len(name) <= 4 {
		return ""
	}
	return name[:len(name)-4]
}

// MixinKey 按混淆表重排 imgKey+subKey 并截取前 32 个字符。
func MixinKey(imgKey, subKey string) string {
	orig := imgKey + subKey
	var b strings.Builder
	b.Grow(wbiMixinKeyLength)
	for _, n := range wbiMixinKeyEncTab {
		if n >= 0 && n < len(orig) {
			b.WriteByte(orig[n])
			if b.Len() >= wbiMixinKeyLength {
				break
			}
		}
	}
	return b.String()
}

// FilterWbiValue 逐字符删除 ! ' ( ) * 五个字符（与 preg_replace("/[!'()*]/", ”, ...) 等价）。
func FilterWbiValue(v string) string {
	if !strings.ContainsAny(v, "!'()*") {
		return v
	}
	return strings.Map(func(r rune) rune {
		switch r {
		case '!', '\'', '(', ')', '*':
			return -1
		default:
			return r
		}
	}, v)
}

// EncWbi 对参数执行 WBI 签名：
//  1. 每个参数值转字符串并过滤 !'()*；
//  2. 按参数名字典序排序（ksort）；
//  3. 使用 PHP http_build_query 默认 RFC1738 编码拼 query（空格为 +，~ 编码为 %7E）；
//  4. w_rid = md5(query + mixinKey(imgKey, subKey))，追加在 query 末尾。
//
// 本函数不自动添加 wts 时间戳（由调用方加入 params）。
func EncWbi(params map[string]any, imgKey, subKey string) string {
	keys := make([]string, 0, len(params))
	filtered := make(map[string]string, len(params))
	for k, v := range params {
		keys = append(keys, k)
		filtered[k] = FilterWbiValue(wbiValueString(v))
	}
	sort.Strings(keys)

	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(phpQueryEscape(k))
		b.WriteByte('=')
		b.WriteString(phpQueryEscape(filtered[k]))
	}
	query := b.String()
	sign := md5Hex(query + MixinKey(imgKey, subKey))
	return query + "&w_rid=" + sign
}

// phpQueryEscape 复刻 PHP urlencode / http_build_query 默认的 PHP_QUERY_RFC1738 编码：
// 只保留 A-Z a-z 0-9 - _ .，空格编码为 +，其余字节编码为大写 %XX（~ 编码为 %7E）。
func phpQueryEscape(s string) string {
	const upperHex = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.':
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('+')
		default:
			b.WriteByte('%')
			b.WriteByte(upperHex[c>>4])
			b.WriteByte(upperHex[c&0x0F])
		}
	}
	return b.String()
}

func wbiValueString(v any) string {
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
	case int8:
		return strconv.FormatInt(int64(x), 10)
	case int16:
		return strconv.FormatInt(int64(x), 10)
	case int32:
		return strconv.FormatInt(int64(x), 10)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint:
		return strconv.FormatUint(uint64(x), 10)
	case uint8:
		return strconv.FormatUint(uint64(x), 10)
	case uint16:
		return strconv.FormatUint(uint64(x), 10)
	case uint32:
		return strconv.FormatUint(uint64(x), 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float32:
		return strconv.FormatFloat(float64(x), 'f', -1, 32)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case json.Number:
		return x.String()
	case fmt.Stringer:
		return x.String()
	default:
		return fmt.Sprint(x)
	}
}

// WbiKeyFetchFunc 获取新的 imgKey/subKey（通常请求 /x/web-interface/nav）。
type WbiKeyFetchFunc func(ctx context.Context) (imgKey, subKey string, err error)

// WbiSigner 缓存 WBI keys（默认 30 分钟），并发请求合并为一次上游 nav 调用。
// 相比旧版每次任务实时请求 nav 更省配额，但签名算法与 key 提取保持完全一致。
type WbiSigner struct {
	mu       sync.Mutex
	fetch    WbiKeyFetchFunc
	ttl      time.Duration
	now      func() time.Time
	imgKey   string
	subKey   string
	expires  time.Time
	inFlight chan struct{}
}

// NewWbiSigner 构造 WBI 签名缓存器。ttl<=0 时使用默认 30 分钟。
func NewWbiSigner(fetch WbiKeyFetchFunc, ttl time.Duration, now func() time.Time) *WbiSigner {
	if ttl <= 0 {
		ttl = DefaultWBIKeyTTL
	}
	if now == nil {
		now = time.Now
	}
	return &WbiSigner{fetch: fetch, ttl: ttl, now: now}
}

// Keys 返回缓存的 imgKey/subKey；过期或缺失时获取新 key。
// 并发调用会合并为一次 fetch（singleflight 语义）。
func (s *WbiSigner) Keys(ctx context.Context) (string, string, error) {
	if s == nil || s.fetch == nil {
		return "", "", ErrWBIKeysUnavailable
	}
	for {
		s.mu.Lock()
		if s.imgKey != "" && s.subKey != "" && s.now().Before(s.expires) {
			imgKey, subKey := s.imgKey, s.subKey
			s.mu.Unlock()
			return imgKey, subKey, nil
		}
		if s.inFlight != nil {
			wait := s.inFlight
			s.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return "", "", ctx.Err()
			}
		}
		done := make(chan struct{})
		s.inFlight = done
		s.mu.Unlock()

		imgKey, subKey, err := s.fetch(ctx)

		s.mu.Lock()
		if err == nil && imgKey != "" && subKey != "" {
			s.imgKey = imgKey
			s.subKey = subKey
			s.expires = s.now().Add(s.ttl)
		}
		s.inFlight = nil
		close(done)
		s.mu.Unlock()
		if err != nil {
			return "", "", err
		}
		if imgKey == "" || subKey == "" {
			return "", "", ErrWBIKeysUnavailable
		}
		return imgKey, subKey, nil
	}
}

// Sign 使用当前缓存 keys 对 params 签名（不自动添加 wts）。
func (s *WbiSigner) Sign(ctx context.Context, params map[string]any) (string, error) {
	imgKey, subKey, err := s.Keys(ctx)
	if err != nil {
		return "", err
	}
	return EncWbi(params, imgKey, subKey), nil
}

// Invalidate 主动使缓存失效（-101/412 或运维刷新时调用）。
func (s *WbiSigner) Invalidate() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.imgKey = ""
	s.subKey = ""
	s.expires = time.Time{}
	s.mu.Unlock()
}

// Cached 返回当前是否存在未过期的缓存 keys（测试/运维观测用）。
func (s *WbiSigner) Cached() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.imgKey != "" && s.subKey != "" && s.now().Before(s.expires)
}

func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}
