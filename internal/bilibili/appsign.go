package bilibili

import (
	"sort"
	"strings"
)

// AppSign 复刻旧版 BilibiliClient::appSign：
//  1. params["appkey"] = appKey；
//  2. 按 key 字典序排序（ksort）；
//  3. query = http_build_query(sortedParams)；
//  4. sign = md5(query + appSecret)；
//  5. 返回包含 sign 的参数副本（sign 最后追加）。
func AppSign(params map[string]string, appKey, appSecret string) map[string]string {
	signed, _ := appSignAndQuery(params, appKey, appSecret)
	return signed
}

// AppSignedQuery 返回与 AppSign 对应的最终 query 字符串：
// 已排序参数（含 appkey）+ "&sign=" + md5(query+appSecret)。
func AppSignedQuery(params map[string]string, appKey, appSecret string) string {
	_, query := appSignAndQuery(params, appKey, appSecret)
	return query
}

func appSignAndQuery(params map[string]string, appKey, appSecret string) (map[string]string, string) {
	out := make(map[string]string, len(params)+2)
	for k, v := range params {
		out[k] = v
	}
	out["appkey"] = appKey

	keys := make([]string, 0, len(out))
	for k := range out {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(phpQueryEscape(k))
		b.WriteByte('=')
		b.WriteString(phpQueryEscape(out[k]))
	}
	query := b.String()
	sign := md5Hex(query + appSecret)
	out["sign"] = sign
	return out, query + "&sign=" + sign
}
