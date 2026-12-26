package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strconv"
	"strings"
	"testing"
	"time"
)

func fixedClock(ts time.Time) func() time.Time {
	return func() time.Time { return ts }
}

func hmacHex(key, payload string) string {
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}

func TestTicketIssueMatchesPHPPayloadAndHMAC(t *testing.T) {
	now := time.Date(2026, 1, 1, 4, 0, 0, 0, time.UTC)
	const appKey = "raw-app-key-material"
	tm := NewTicketManager(appKey)
	tm.now = fixedClock(now)

	exp := now.Add(time.Hour).Unix()
	ticket, err := tm.Issue(TicketClaims{Sub: "user-1", Name: "测试用户", Email: "a/b@example.com", Exp: exp})
	if err != nil {
		t.Fatalf("Issue 失败: %v", err)
	}
	parts := strings.SplitN(ticket, ".", 2)
	if len(parts) != 2 {
		t.Fatalf("票据格式错误: %q", ticket)
	}
	payloadB64, sig := parts[0], parts[1]

	// 标准 base64（含 = 填充）解码后与 PHP json_encode(JSON_UNESCAPED_UNICODE) 字节一致：
	// 键序 sub,name,email,exp；"/" 转义为 "\/"；中文不转义；无 pwd 键。
	raw, err := base64.StdEncoding.DecodeString(payloadB64)
	if err != nil {
		t.Fatalf("payload 非标准 base64: %v", err)
	}
	wantJSON := `{"sub":"user-1","name":"测试用户","email":"a\/b@example.com","exp":` + strconv.FormatInt(exp, 10) + `}`
	if string(raw) != wantJSON {
		t.Errorf("payload JSON = %s\nwant            %s", raw, wantJSON)
	}

	// 签名为小写 hex 的 HMAC-SHA256(payload, APP_KEY 原始值)
	if wantSig := hmacHex(appKey, payloadB64); sig != wantSig {
		t.Errorf("signature = %s, want %s", sig, wantSig)
	}
	if sig != strings.ToLower(sig) || len(sig) != 64 {
		t.Errorf("signature 应为 64 位小写 hex: %s", sig)
	}

	claims, ok := tm.Verify(ticket)
	if !ok {
		t.Fatal("Verify 应通过")
	}
	if claims.Sub != "user-1" || claims.Name != "测试用户" || claims.Email != "a/b@example.com" || claims.Exp != exp || claims.Pwd != "" {
		t.Errorf("claims = %+v", claims)
	}
}

func TestTicketAppKeyUsedVerbatimNoBase64Decode(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	const appKey = "base64:bGl0ZXJhbA=="
	tm := NewTicketManager(appKey)
	tm.now = fixedClock(now)

	ticket := tm.Make("u", "n", "e", 24, "")
	parts := strings.SplitN(ticket, ".", 2)
	if parts[1] != hmacHex(appKey, parts[0]) {
		t.Error("HMAC key 必须使用 APP_KEY 原始字符串（含 base64: 前缀不解码）")
	}
	if parts[1] == hmacHex("bGl0ZXJhbA==", parts[0]) {
		t.Error("不得对 APP_KEY 做 base64 解码")
	}
	if _, ok := tm.Verify(ticket); !ok {
		t.Error("Verify 应通过")
	}
}

func TestTicketMakeTTLAndPwdOmission(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tm := NewTicketManager("k")
	tm.now = fixedClock(now)

	// ttl=24 → +86400s
	ticket := tm.Make("u", "n", "e", 24, "")
	claims, ok := tm.Verify(ticket)
	if !ok || claims.Exp != now.Add(24*time.Hour).Unix() {
		t.Errorf("TTL 24 exp = %d, %v", claims.Exp, ok)
	}
	// ttl <= 0 → max(1) 小时
	ticket = tm.Make("u", "n", "e", 0, "")
	claims, _ = tm.Verify(ticket)
	if claims.Exp != now.Add(time.Hour).Unix() {
		t.Errorf("TTL 0 应按 1 小时: exp=%d", claims.Exp)
	}
	// SSO/本地票据不含 pwd 键
	raw, _ := base64.StdEncoding.DecodeString(strings.SplitN(ticket, ".", 2)[0])
	if strings.Contains(string(raw), `"pwd"`) {
		t.Errorf("无 pwd 传入时 JSON 不应含 pwd: %s", raw)
	}

	// 密码票据携带 pwd
	pwdTicket := tm.Make("password", "local", "", 24, "0123456789abcdef0123456789abcdef")
	claims, ok = tm.Verify(pwdTicket)
	if !ok || claims.Sub != "password" || claims.Pwd != "0123456789abcdef0123456789abcdef" {
		t.Errorf("密码票据 claims = %+v, ok=%v", claims, ok)
	}
	raw, _ = base64.StdEncoding.DecodeString(strings.SplitN(pwdTicket, ".", 2)[0])
	if !strings.Contains(string(raw), `"pwd":"0123456789abcdef0123456789abcdef"`) {
		t.Errorf("密码票据缺少 pwd: %s", raw)
	}
}

func TestTicketVerifyRejectsExpiredTamperedAndMalformed(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tm := NewTicketManager("secret-key")
	tm.now = fixedClock(now)

	// exp == now 有效（exp >= time()）；exp == now-1 过期
	ticket, _ := tm.Issue(TicketClaims{Sub: "u", Name: "n", Email: "e", Exp: now.Unix()})
	if _, ok := tm.Verify(ticket); !ok {
		t.Error("exp == now 应有效")
	}
	expired, _ := tm.Issue(TicketClaims{Sub: "u", Name: "n", Email: "e", Exp: now.Unix() - 1})
	if _, ok := tm.Verify(expired); ok {
		t.Error("exp < now 应失效")
	}

	valid := tm.Make("u", "n", "e", 1, "")
	parts := strings.SplitN(valid, ".", 2)

	// 篡改 payload / 签名
	tamperedPayload := parts[0][:len(parts[0])-1] + "A." + parts[1]
	if _, ok := tm.Verify(tamperedPayload); ok {
		t.Error("篡改 payload 应拒绝")
	}
	badSig := parts[0] + "." + strings.Repeat("0", 64)
	if _, ok := tm.Verify(badSig); ok {
		t.Error("篡改签名应拒绝")
	}
	// 换 key 签发的同 payload 无效
	other := NewTicketManager("other-key")
	other.now = fixedClock(now)
	if _, ok := tm.Verify(other.Make("u", "n", "e", 1, "")); ok {
		t.Error("不同 APP_KEY 签发的票据应拒绝")
	}

	// 格式错误
	for _, bad := range []string{
		"", "abc", ".", "a.", ".b", "no-dot",
		base64.StdEncoding.EncodeToString([]byte("[]")) + "." + hmacHex("secret-key", base64.StdEncoding.EncodeToString([]byte("[]"))),
		base64.StdEncoding.EncodeToString([]byte(`{"sub":"u"}`)) + "." + hmacHex("secret-key", base64.StdEncoding.EncodeToString([]byte(`{"sub":"u"}`))),
	} {
		if _, ok := tm.Verify(bad); ok {
			t.Errorf("非法票据应拒绝: %q", bad)
		}
	}
}

func TestTicketVerifyAcceptsManuallyBuiltPHPTicket(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tm := NewTicketManager("php-key")
	tm.now = fixedClock(now)

	// 模拟 PHP：json_encode(JSON_UNESCAPED_UNICODE) 载荷 + hash_hmac
	payload := `{"sub":"u-9","name":"本地用户","email":"","exp":` + strconv.FormatInt(now.Unix()+3600, 10) + `}`
	b64 := base64.StdEncoding.EncodeToString([]byte(payload))
	ticket := b64 + "." + hmacHex("php-key", b64)

	claims, ok := tm.Verify(ticket)
	if !ok {
		t.Fatal("应接受 PHP 生成的票据")
	}
	if claims.Sub != "u-9" || claims.Name != "本地用户" || claims.Email != "" {
		t.Errorf("claims = %+v", claims)
	}
}
