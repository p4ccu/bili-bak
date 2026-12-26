package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
)

// TicketCookieName 是登录票据 Cookie 名（不参与加密，web/api 两组共享明文）。
const TicketCookieName = "sso_ticket"

// TicketClaims 是 sso_ticket 载荷（sub,name,email,exp[,pwd]）。
type TicketClaims struct {
	Sub   string `json:"sub"`
	Name  string `json:"name"`
	Email string `json:"email"`
	Exp   int64  `json:"exp"`
	Pwd   string `json:"pwd,omitempty"`
}

// TicketManager 实现旧版 SsoTicket 的签发与验签：
//
//	base64(json{sub,name,email,exp[,pwd]}) + "." + hash_hmac('sha256', payload, config('app.key'))
//
// 核对要点（docs/refactor/api/04_system_tools.md §1.2、rules/04 §4.4.2）：
//   - base64 为标准 base64（含 "=" 填充、"+"/"/"），即 PHP base64_encode；
//   - 签名为小写 hex 的 HMAC-SHA256（PHP hash_hmac 默认二进制=false）；
//   - 载荷 JSON 复刻 PHP json_encode(..., JSON_UNESCAPED_UNICODE)：不转义 Unicode、
//     但默认转义 "/" 为 "\/"、不转义 < > &；键序固定 sub,name,email,exp[,pwd]；
//   - HMAC key 直接使用 config('app.key') 原始字符串（即使含 "base64:" 前缀也不解码）；
//   - pwd 仅密码登录票据携带（空串时 JSON 中不出现该键）；
//   - verify() 校验两段非空、hash_equals 签名、json 含 exp 且 exp >= time()（相等有效）。
type TicketManager struct {
	key []byte
	now func() time.Time
}

// NewTicketManager 构造票据管理器。appKey 为 APP_KEY 原始值。
func NewTicketManager(appKey string) *TicketManager {
	return &TicketManager{key: []byte(appKey), now: time.Now}
}

func (m *TicketManager) currentTime() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

type ticketPayload struct {
	Sub   string  `json:"sub"`
	Name  string  `json:"name"`
	Email string  `json:"email"`
	Exp   int64   `json:"exp"`
	Pwd   *string `json:"pwd,omitempty"`
}

// Make 按 TTL（小时，最小 1）签发票据：exp = now + max(1,ttlHours)*3600。
// pwd 非空时写入载荷（密码登录票据使用 PasswordFingerprint 结果）。
func (m *TicketManager) Make(sub, name, email string, ttlHours int, pwd string) string {
	if ttlHours < 1 {
		ttlHours = 1
	}
	exp := m.currentTime().Add(time.Duration(ttlHours) * time.Hour).Unix()
	ticket, err := m.Issue(TicketClaims{Sub: sub, Name: name, Email: email, Exp: exp, Pwd: pwd})
	if err != nil {
		return ""
	}
	return ticket
}

// Issue 按给定 claims（含 Exp）签发。
func (m *TicketManager) Issue(claims TicketClaims) (string, error) {
	payload := ticketPayload{
		Sub:   claims.Sub,
		Name:  claims.Name,
		Email: claims.Email,
		Exp:   claims.Exp,
	}
	if claims.Pwd != "" {
		pwd := claims.Pwd
		payload.Pwd = &pwd
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(phpJSONEncodeUnescapedUnicode(raw)))
	return encoded + "." + m.sign(encoded), nil
}

func (m *TicketManager) sign(payload string) string {
	mac := hmac.New(sha256.New, m.key)
	_, _ = mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}

// phpJSONEncodeUnescapedUnicode 把 Go json.Marshal 结果调整为 PHP
// json_encode(..., JSON_UNESCAPED_UNICODE) 的字节形态（用于 payload 签名一致性）。
func phpJSONEncodeUnescapedUnicode(goJSON []byte) string {
	s := string(goJSON)
	// Go 默认 HTML 安全转义 < > &；PHP 默认不转义
	s = strings.ReplaceAll(s, `\u003c`, "<")
	s = strings.ReplaceAll(s, `\u003e`, ">")
	s = strings.ReplaceAll(s, `\u0026`, "&")
	// PHP 未启用 JSON_UNESCAPED_SLASHES："/" → "\/"
	s = strings.ReplaceAll(s, "/", `\/`)
	return s
}

// Verify 校验票据：格式、HMAC（常量时间）、json 载荷、exp >= now。
// 任一失败返回 (nil, false)。
func (m *TicketManager) Verify(ticket string) (*TicketClaims, bool) {
	if ticket == "" {
		return nil, false
	}
	parts := strings.SplitN(ticket, ".", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return nil, false
	}
	payload, sig := parts[0], parts[1]
	expected := m.sign(payload)
	if subtle.ConstantTimeCompare([]byte(sig), []byte(expected)) != 1 {
		return nil, false
	}
	decoded, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return nil, false
	}
	var data struct {
		Sub   string `json:"sub"`
		Name  string `json:"name"`
		Email string `json:"email"`
		Exp   *int64 `json:"exp"`
		Pwd   string `json:"pwd"`
	}
	if err := json.Unmarshal(decoded, &data); err != nil {
		return nil, false
	}
	if data.Exp == nil || *data.Exp < m.currentTime().Unix() {
		return nil, false
	}
	return &TicketClaims{
		Sub:   data.Sub,
		Name:  data.Name,
		Email: data.Email,
		Exp:   *data.Exp,
		Pwd:   data.Pwd,
	}, true
}
