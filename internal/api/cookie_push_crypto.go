package api

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// Cookie 自动推送（加密通信）协议常量：
//   - 密钥存放于 COOKIE_PUSH_KEY_FILE（默认主库同目录 cookie-push-key.txt，0600）；
//   - 推送体 JSON：{version, nonce, timestamp, ciphertext}；
//   - ciphertext = AES-256-GCM(key=SHA-256(密钥), iv=nonce, aad="bili-bak-cookie-push:v1",
//     plaintext=JSON{version,cookies,timestamp,nonce})，Base64URL(无填充)。
const (
	cookiePushVersion         = 1
	cookiePushAAD             = "bili-bak-cookie-push:v1"
	cookiePushMaxSkewSeconds  = 600
	cookiePushNonceBytes      = 12
	cookiePushMaxCipherBytes  = 512 << 10
	cookiePushMaxCookieBytes  = 256 << 10
	cookiePushRateLimitPerMin = 60
)

var (
	// ErrCookiePushKeyNotConfigured 表示推送密钥文件不存在或为空。
	ErrCookiePushKeyNotConfigured = errors.New("Cookie 推送密钥未配置")
	// ErrCookiePushKeyInvalid 表示自定义推送密钥不符合格式要求。
	ErrCookiePushKeyInvalid = errors.New("Cookie 推送密钥格式无效")

	errCookiePushMalformed  = errors.New("cookie push request malformed")
	errCookiePushExpired    = errors.New("cookie push timestamp outside allowed window")
	errCookiePushAuthFailed = errors.New("cookie push authentication failed")
)

type cookiePushRequest struct {
	Version    int    `json:"version"`
	Nonce      string `json:"nonce"`
	Timestamp  int64  `json:"timestamp"`
	Ciphertext string `json:"ciphertext"`
}

type cookiePushPlaintext struct {
	Version   int    `json:"version"`
	Cookies   string `json:"cookies"`
	Timestamp int64  `json:"timestamp"`
	Nonce     string `json:"nonce"`
}

func deriveCookiePushKey(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

func decodeCookiePushBase64(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("empty base64")
	}
	for _, enc := range []*base64.Encoding{
		base64.RawURLEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.StdEncoding,
	} {
		if decoded, err := enc.DecodeString(s); err == nil {
			return decoded, nil
		}
	}
	return nil, errors.New("invalid base64")
}

func encodeCookiePushBase64(raw []byte) string {
	return base64.RawURLEncoding.EncodeToString(raw)
}

// encryptCookiePushPayload 供测试与脚本协议对齐使用；运行时仅做解密。
func encryptCookiePushPayload(secret string, req cookiePushRequest, plain cookiePushPlaintext) (string, error) {
	nonce, err := decodeCookiePushBase64(req.Nonce)
	if err != nil || len(nonce) != cookiePushNonceBytes {
		return "", errors.New("invalid nonce")
	}
	plain.Version = cookiePushVersion
	plain.Timestamp = req.Timestamp
	plain.Nonce = req.Nonce
	payload, err := json.Marshal(plain)
	if err != nil {
		return "", err
	}
	if len(payload) > cookiePushMaxCookieBytes {
		return "", errors.New("plaintext too large")
	}
	block, err := aes.NewCipher(deriveCookiePushKey(secret))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	sealed := gcm.Seal(nil, nonce, payload, []byte(cookiePushAAD))
	return encodeCookiePushBase64(sealed), nil
}

func decryptCookiePushRequest(secret string, req cookiePushRequest, now time.Time) (cookiePushPlaintext, error) {
	var out cookiePushPlaintext
	if req.Version != cookiePushVersion {
		return out, fmt.Errorf("%w: unsupported version %d", errCookiePushMalformed, req.Version)
	}
	nonce, err := decodeCookiePushBase64(req.Nonce)
	if err != nil || len(nonce) != cookiePushNonceBytes {
		return out, fmt.Errorf("%w: invalid nonce", errCookiePushMalformed)
	}
	ciphertext, err := decodeCookiePushBase64(req.Ciphertext)
	if err != nil || len(ciphertext) == 0 || len(ciphertext) > cookiePushMaxCipherBytes {
		return out, fmt.Errorf("%w: invalid ciphertext", errCookiePushMalformed)
	}
	if req.Timestamp <= 0 || math.Abs(float64(now.Unix()-req.Timestamp)) > cookiePushMaxSkewSeconds {
		return out, errCookiePushExpired
	}
	block, err := aes.NewCipher(deriveCookiePushKey(secret))
	if err != nil {
		return out, errCookiePushAuthFailed
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return out, errCookiePushAuthFailed
	}
	payload, err := gcm.Open(nil, nonce, ciphertext, []byte(cookiePushAAD))
	if err != nil {
		return out, errCookiePushAuthFailed
	}
	if err := json.Unmarshal(payload, &out); err != nil {
		return cookiePushPlaintext{}, fmt.Errorf("%w: invalid plaintext", errCookiePushMalformed)
	}
	if out.Version != cookiePushVersion || out.Nonce != req.Nonce || out.Timestamp != req.Timestamp {
		return cookiePushPlaintext{}, fmt.Errorf("%w: payload binding mismatch", errCookiePushMalformed)
	}
	if len(out.Cookies) == 0 || len(out.Cookies) > cookiePushMaxCookieBytes {
		return cookiePushPlaintext{}, fmt.Errorf("%w: cookie content size invalid", errCookiePushMalformed)
	}
	return out, nil
}

func randomCookiePushNonce() ([]byte, error) {
	nonce := make([]byte, cookiePushNonceBytes)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return nonce, nil
}
