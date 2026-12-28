package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/p4ccu/bili-bak/internal/config"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

type stubCookieChecker struct {
	ok    bool
	calls int
}

func (s *stubCookieChecker) CheckCookie(context.Context) (bool, error) {
	s.calls++
	return s.ok, nil
}

func makeCookiePushBody(t *testing.T, secret, cookies string, ts int64) (string, cookiePushRequest) {
	t.Helper()
	nonceRaw, err := randomCookiePushNonce()
	if err != nil {
		t.Fatal(err)
	}
	req := cookiePushRequest{Version: cookiePushVersion, Nonce: encodeCookiePushBase64(nonceRaw), Timestamp: ts}
	ct, err := encryptCookiePushPayload(secret, req, cookiePushPlaintext{Cookies: cookies})
	if err != nil {
		t.Fatal(err)
	}
	req.Ciphertext = ct
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	return string(body), req
}

func TestCookiePushCryptoRoundTripAndFailures(t *testing.T) {
	now := time.Unix(1790000000, 0)
	const secret = "unit-test-push-secret-0123456789"
	const cookies = "# Netscape HTTP Cookie File\n.bilibili.com\tTRUE\t/\tFALSE\t0\tSESSDATA\tv1\n"
	nonce, _ := randomCookiePushNonce()
	req := cookiePushRequest{Version: cookiePushVersion, Nonce: encodeCookiePushBase64(nonce), Timestamp: now.Unix()}
	ct, err := encryptCookiePushPayload(secret, req, cookiePushPlaintext{Cookies: cookies})
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	req.Ciphertext = ct
	plain, err := decryptCookiePushRequest(secret, req, now)
	if err != nil || plain.Cookies != cookies {
		t.Fatalf("decrypt = %+v err=%v", plain, err)
	}
	if _, err := decryptCookiePushRequest(secret+"x", req, now); !errors.Is(err, errCookiePushAuthFailed) {
		t.Fatalf("wrong secret err = %v, want auth failed", err)
	}
	tampered := req
	tampered.Ciphertext = req.Ciphertext[:len(req.Ciphertext)-2] + "AA"
	if _, err := decryptCookiePushRequest(secret, tampered, now); err == nil {
		t.Fatal("篡改密文必须失败")
	}
	old := req
	old.Timestamp = now.Unix() - cookiePushMaxSkewSeconds - 1
	if _, err := decryptCookiePushRequest(secret, old, now); !errors.Is(err, errCookiePushExpired) {
		t.Fatalf("过期时间戳 err = %v, want expired", err)
	}
	badVer := req
	badVer.Version = 2
	if _, err := decryptCookiePushRequest(secret, badVer, now); !errors.Is(err, errCookiePushMalformed) {
		t.Fatalf("版本错误 err = %v, want malformed", err)
	}
	badNonce := req
	badNonce.Nonce = "short"
	if _, err := decryptCookiePushRequest(secret, badNonce, now); !errors.Is(err, errCookiePushMalformed) {
		t.Fatalf("nonce 长度错误 err = %v, want malformed", err)
	}
}

func TestCookiePushKeyFileAndNormalization(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{"valid-16", "0123456789abcdef", false},
		{"valid-custom", "  my-custom-push-key-2026  ", false},
		{"too-short", "short-key", true},
		{"empty", "   ", true},
		{"control-char", "0123456789abcdef\nnext", true},
		{"too-long", strings.Repeat("k", cookiePushKeyMaxRunes+1), true},
	}
	for _, tc := range cases {
		_, err := normalizeCookiePushKey(tc.input)
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: err=%v wantErr=%v", tc.name, err, tc.wantErr)
		}
	}
	path := t.TempDir() + "/cookie-push-key.txt"
	if _, err := readCookiePushKeyFile(path); !errors.Is(err, ErrCookiePushKeyNotConfigured) {
		t.Errorf("missing file err = %v", err)
	}
	key, err := rotateCookiePushKeyFile(path)
	if err != nil || len(key) != 43 || strings.ContainsAny(key, "+/=") {
		t.Fatalf("rotate key = %q err=%v", key, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode err=%v info=%v", err, info)
	}
	stored, err := readCookiePushKeyFile(path)
	if err != nil || stored != key {
		t.Fatalf("read key = %q err=%v", stored, err)
	}
	custom, err := saveCookiePushKeyFile(path, "  custom-key-0123456789  ")
	if err != nil || custom != "custom-key-0123456789" {
		t.Fatalf("save custom = %q err=%v", custom, err)
	}
	if got, _ := readCookiePushKeyFile(path); got != custom {
		t.Fatalf("read custom = %q", got)
	}
	if _, err := saveCookiePushKeyFile(path, "short"); !errors.Is(err, ErrCookiePushKeyInvalid) {
		t.Fatalf("short key err = %v", err)
	}
}

func TestCookiePushKeyEndpoints(t *testing.T) {
	env := newSysTestEnv(t, nil)
	rec := env.request(http.MethodGet, "/api/settings/cookie-push-key", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET key = %d %s", rec.Code, rec.Body)
	}
	got := rec.JSON(t)
	if got["configured"] != false || got["key"] != "" {
		t.Fatalf("未配置时响应 = %v", got)
	}
	if file, _ := got["file"].(string); file == "" || !strings.HasPrefix(file, "/") {
		t.Fatalf("file = %v, want 绝对路径", got["file"])
	}
	// 自定义密钥校验失败 → 422
	rec = env.request(http.MethodPost, "/api/settings/cookie-push-key", "application/json", `{"key":"short"}`)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(string(rec.Body), "errors") {
		t.Fatalf("短密钥响应 = %d %s", rec.Code, rec.Body)
	}
	// 自定义密钥保存成功
	rec = env.request(http.MethodPost, "/api/settings/cookie-push-key", "application/json", `{"key":"  my-custom-push-key-0123456789  "}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("保存自定义密钥 = %d %s", rec.Code, rec.Body)
	}
	body := rec.JSON(t)
	if body["configured"] != true || body["key"] != "my-custom-push-key-0123456789" {
		t.Fatalf("保存自定义响应 = %v", body)
	}
	if info, err := os.Stat(env.cfg.CookiePushKeyFile); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode err=%v info=%v", err, info)
	}
	// 轮换生成 43 位随机 key
	rec = env.request(http.MethodPost, "/api/settings/cookie-push-key", "application/json", `{"rotate":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("轮换密钥 = %d %s", rec.Code, rec.Body)
	}
	rotated, _ := rec.JSON(t)["key"].(string)
	if len(rotated) != 43 || rotated == "my-custom-push-key-0123456789" {
		t.Fatalf("rotate key = %q", rotated)
	}
	rec = env.request(http.MethodGet, "/api/settings/cookie-push-key", "", "")
	if rec.JSON(t)["key"] != rotated {
		t.Fatalf("GET after rotate = %v", rec.JSON(t))
	}
	// 设置只读开关生效时禁止修改密钥
	t.Setenv("BILIBILI_SETTING_READ_ONLY", "1")
	rec = env.request(http.MethodPost, "/api/settings/cookie-push-key", "application/json", `{"key":"another-custom-push-key-123456"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("只读模式下保存密钥 = %d, want 403", rec.Code)
	}
}

// TestCookiePushInteropWithUserscriptVector 使用 Node WebCrypto 按油猴脚本同算法生成的
// AES-256-GCM 密文向量，验证 Go 解密与哈希/JSON/Base64URL 协议完全互通。
func TestCookiePushInteropWithUserscriptVector(t *testing.T) {
	const (
		secret     = "unit-test-push-secret-0123456789"
		nonce      = "AQIDBAUGBwgJCgsM"
		ciphertext = "jfnpCtCmD9q_VMdYIOz2-heln8UfZMEwBRGmhMxCs5WZ2bQDcal85wN42Cqa8SV86rBjCzEWMX54GHG1FRMd4E-ThR0HzLPl6Sxe_B94HLF9gU7XOn3c9e_HZF2QPgmz_1dIBZjuyxSpTx5oGASxU8oqnLXInPM2RGShknwv-3O2ywme8THkp-TG357v7lMdOrEW__kdaeYRYGdALusO1k5IMY9OKTtdkYUtTQauAxlJf4Z5PUyW3YFEmmfSpT36tw5VpEqwyq4uIqprhWUI33YxxE5j-URE6ldjYGLrW7Vq2iwOMV2TSRYy"
		wantCookie = "# Netscape HTTP Cookie File\n.bilibili.com\tTRUE\t/\tFALSE\t0\tSESSDATA\tsess-vector\n.bilibili.com\tTRUE\t/\tFALSE\t0\tbili_jct\tjct-vector\n"
	)
	req := cookiePushRequest{Version: 1, Nonce: nonce, Timestamp: 1790000000, Ciphertext: ciphertext}
	plain, err := decryptCookiePushRequest(secret, req, time.Unix(1790000000, 0))
	if err != nil {
		t.Fatalf("Go 无法解密 Node WebCrypto 向量: %v", err)
	}
	if plain.Cookies != wantCookie {
		t.Fatalf("解密 cookies mismatch:\n got=%q\nwant=%q", plain.Cookies, wantCookie)
	}
	if plain.Nonce != nonce || plain.Timestamp != req.Timestamp || plain.Version != 1 {
		t.Fatalf("解密绑定字段 mismatch: %+v", plain)
	}
}

func TestCookiePushEndpointFlow(t *testing.T) {
	env := newSysTestEnv(t, nil)
	checker := &stubCookieChecker{ok: true}
	pushNow := time.Date(2026, 12, 28, 16, 0, 0, 0, time.Local)
	handler := NewSystemToolsHandler(SystemToolsDeps{
		DB: env.db, Config: env.cfg, Logger: env.logger, CookieChecker: checker,
		Now: func() time.Time { return pushNow },
	})
	router := chi.NewRouter()
	handler.Register(router)
	do := func(method, target, contentType, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	const secret = "server-push-secret-0123456789"
	const cookieText = "# Netscape HTTP Cookie File\n" +
		".bilibili.com\tTRUE\t/\tFALSE\t0\tSESSDATA\tsess-abc\n" +
		".bilibili.com\tTRUE\t/\tFALSE\t0\tbili_jct\tjct-abc\n" +
		".bilibili.com\tTRUE\t/\tFALSE\t0\tDedeUserID\t10001\n"

	// 未配置密钥 → 503
	body, _ := makeCookiePushBody(t, secret, cookieText, pushNow.Unix())
	if rec := do(http.MethodPost, "/api/cookie/push", "application/json", body); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("未配置密钥 push = %d %s", rec.Code, rec.Body.String())
	}
	if err := os.WriteFile(env.cfg.CookiePushKeyFile, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 非法 JSON → 400
	if rec := do(http.MethodPost, "/api/cookie/push", "application/json", `{`); rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 JSON = %d %s", rec.Code, rec.Body.String())
	}
	// 错误密钥 → 401
	wrongBody, _ := makeCookiePushBody(t, secret+"-wrong", cookieText, pushNow.Unix())
	if rec := do(http.MethodPost, "/api/cookie/push", "application/json", wrongBody); rec.Code != http.StatusUnauthorized {
		t.Fatalf("错误密钥 = %d %s", rec.Code, rec.Body.String())
	}
	// 过期时间戳 → 400
	expiredBody, _ := makeCookiePushBody(t, secret, cookieText, pushNow.Unix()-cookiePushMaxSkewSeconds-10)
	if rec := do(http.MethodPost, "/api/cookie/push", "application/json", expiredBody); rec.Code != http.StatusBadRequest {
		t.Fatalf("过期时间戳 = %d %s", rec.Code, rec.Body.String())
	}
	// 正常推送 → 200，写入 settings.cookies_content，并校验有效入队一次
	rec := do(http.MethodPost, "/api/cookie/push", "application/json", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("有效推送 = %d %s", rec.Code, rec.Body.String())
	}
	var pushResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &pushResp); err != nil {
		t.Fatal(err)
	}
	if pushResp["success"] != true || pushResp["valid"] != true || pushResp["unchanged"] != false {
		t.Fatalf("push response = %v", pushResp)
	}
	var stored string
	if err := json.Unmarshal([]byte(env.queryString(`SELECT value FROM settings WHERE name = ?`, "cookies_content").String), &stored); err != nil {
		t.Fatalf("cookies_content 不是 JSON 字符串: %v", err)
	}
	if stored != strings.TrimSpace(cookieText) {
		t.Fatalf("cookies_content = %q", stored)
	}
	if got := env.queryInt(`SELECT COUNT(*) FROM go_jobs WHERE job_type = 'update_fav_list'`); got != 1 {
		t.Fatalf("有效推送后 update_fav_list 任务数 = %d, want 1", got)
	}
	if checker.calls != 1 {
		t.Fatalf("CheckCookie 调用次数 = %d, want 1", checker.calls)
	}
	if rec := do(http.MethodGet, "/api/cookie/exist", "", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"exist":true`) {
		t.Fatalf("GET exist = %d %s", rec.Code, rec.Body.String())
	}
	// 重放同一请求 → 400（nonce 已使用）
	if rec := do(http.MethodPost, "/api/cookie/push", "application/json", body); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "nonce") {
		t.Fatalf("重放请求 = %d %s", rec.Code, rec.Body.String())
	}
	// 新 nonce 但内容未变 → 200 unchanged，且不重复调用 B 站校验/入队
	unchangedBody, _ := makeCookiePushBody(t, secret, cookieText, pushNow.Unix()+1)
	rec = do(http.MethodPost, "/api/cookie/push", "application/json", unchangedBody)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"unchanged":true`) {
		t.Fatalf("内容未变推送 = %d %s", rec.Code, rec.Body.String())
	}
	if checker.calls != 1 {
		t.Fatalf("unchanged 不应再次 CheckCookie: calls=%d", checker.calls)
	}
	if got := env.queryInt(`SELECT COUNT(*) FROM go_jobs WHERE job_type = 'update_fav_list'`); got != 1 {
		t.Fatalf("unchanged 不应重复入队: %d", got)
	}
	// 缺少 SESSDATA → 400
	noSess := "# Netscape HTTP Cookie File\n.bilibili.com\tTRUE\t/\tFALSE\t0\tbili_jct\tjct-only\n"
	badCookieBody, _ := makeCookiePushBody(t, secret, noSess, pushNow.Unix()+2)
	if rec := do(http.MethodPost, "/api/cookie/push", "application/json", badCookieBody); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "SESSDATA") {
		t.Fatalf("缺 SESSDATA = %d %s", rec.Code, rec.Body.String())
	}
	// Cookie 校验无效 → 保存但 valid=false，且不入队收藏夹同步
	checker.ok = false
	cookieText2 := "# Netscape HTTP Cookie File\n" + strings.ReplaceAll(cookieText, "sess-abc", "sess-new")
	newBody, _ := makeCookiePushBody(t, secret, cookieText2, pushNow.Unix()+3)
	rec = do(http.MethodPost, "/api/cookie/push", "application/json", newBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("无效 Cookie 推送 = %d %s", rec.Code, rec.Body.String())
	}
	pushResp = map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &pushResp)
	if pushResp["success"] != true || pushResp["valid"] != false {
		t.Fatalf("无效 Cookie 响应 = %v", pushResp)
	}
	if checker.calls != 2 {
		t.Fatalf("CheckCookie calls = %d, want 2", checker.calls)
	}
	if got := env.queryInt(`SELECT COUNT(*) FROM go_jobs WHERE job_type = 'update_fav_list'`); got != 1 {
		t.Fatalf("无效 Cookie 不应入队: %d", got)
	}
}

// TestCookieStatusDistinguishesFormatAndSuspended 验证 Cookie 格式内容检查与登录态校验分离：
// 风控暂停时返回 format_valid=true/cookie_count>0/suspended=true 且不调用 B 站校验；
// 恢复后正常返回 logged 结果；真正无效时带 reason。
func TestCookieStatusDistinguishesFormatAndSuspended(t *testing.T) {
	ctx := context.Background()
	env := newSysTestEnv(t, nil)
	checker := &stubCookieChecker{ok: true}
	now := time.Now()
	handler := NewSystemToolsHandler(SystemToolsDeps{
		DB: env.db, Config: env.cfg, Logger: env.logger, CookieChecker: checker,
		Now: func() time.Time { return now },
	})
	router := chi.NewRouter()
	handler.Register(router)
	do := func(method, target, contentType, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	const cookieText = "# Netscape HTTP Cookie File\n" +
		".bilibili.com\tTRUE\t/\tFALSE\t0\tSESSDATA\tsess-status\n" +
		".bilibili.com\tTRUE\t/\tFALSE\t0\tbili_jct\tjct-status\n" +
		".bilibili.com\tTRUE\t/\tFALSE\t0\tDedeUserID\t10002\n"
	if err := storage.NewSettingsRepo(env.db).UpsertPartial(ctx, map[string]any{"cookies_content": cookieText}); err != nil {
		t.Fatal(err)
	}
	cache := queue.NewCacheStore(env.db)
	until := now.Add(2 * time.Hour).Truncate(time.Second)
	if err := cache.SetString(ctx, queue.CacheKeyBilibiliSuspend, strconv.FormatInt(until.Unix(), 10), 2*time.Hour); err != nil {
		t.Fatal(err)
	}

	// 风控暂停：格式有效+内容完整，但未发起登录校验
	rec := do(http.MethodGet, "/api/cookie/status", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("suspended status = %d %s", rec.Code, rec.Body.String())
	}
	var status map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status["format_valid"] != true || status["has_sessdata"] != true || status["suspended"] != true ||
		status["logged"] != false || status["cookie_count"] != float64(3) {
		t.Fatalf("suspended status = %v", status)
	}
	if got, _ := status["suspend_until"].(string); got == "" {
		t.Fatalf("suspended status 缺少 suspend_until: %v", status)
	}
	if checker.calls != 0 {
		t.Fatalf("风控暂停期间不应调用 B 站 CheckCookie: calls=%d", checker.calls)
	}
	// 暂停期间推送新内容：保存成功、格式有效，但 suspended=true 且不入队收藏夹同步
	const secret = "status-push-secret-0123456789"
	if err := os.WriteFile(env.cfg.CookiePushKeyFile, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	newCookieText := strings.Replace(cookieText, "sess-status", "sess-status-new", 1)
	body, _ := makeCookiePushBody(t, secret, newCookieText, now.Unix())
	rec = do(http.MethodPost, "/api/cookie/push", "application/json", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("suspended push = %d %s", rec.Code, rec.Body.String())
	}
	var push map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &push); err != nil {
		t.Fatal(err)
	}
	if push["success"] != true || push["valid"] != false || push["format_valid"] != true ||
		push["cookie_count"] != float64(3) || push["suspended"] != true {
		t.Fatalf("suspended push = %v", push)
	}
	if got := env.queryInt(`SELECT COUNT(*) FROM go_jobs WHERE job_type = 'update_fav_list'`); got != 0 {
		t.Fatalf("风控暂停期间有效 Cookie 不应入队收藏夹同步: %d", got)
	}
	if checker.calls != 0 {
		t.Fatalf("风控暂停推送不应调用 B 站校验: calls=%d", checker.calls)
	}

	// 解除暂停：真正发起校验并返回登录有效
	if err := cache.Delete(ctx, queue.CacheKeyBilibiliSuspend); err != nil {
		t.Fatal(err)
	}
	rec = do(http.MethodGet, "/api/cookie/status", "", "")
	status = map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &status)
	if status["format_valid"] != true || status["suspended"] != false || status["logged"] != true {
		t.Fatalf("recovered status = %v", status)
	}
	if checker.calls != 1 {
		t.Fatalf("恢复后应调用一次 CheckCookie: calls=%d", checker.calls)
	}
	// 登录态真正无效：format_valid 仍为 true，并给出 reason
	checker.ok = false
	rec = do(http.MethodGet, "/api/cookie/status", "", "")
	status = map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &status)
	if status["format_valid"] != true || status["logged"] != false || status["suspended"] != false {
		t.Fatalf("invalid login status = %v", status)
	}
	if reason, _ := status["reason"].(string); !strings.Contains(reason, "未登录") {
		t.Fatalf("invalid login reason = %q", reason)
	}
}

func TestGateAllowsEncryptedCookiePushOnly(t *testing.T) {
	root, _ := newStorageFixture(t)
	keyFile := filepath.Join(t.TempDir(), "api-key.txt")
	if err := os.WriteFile(keyFile, []byte("k-1234567890abcdef\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	apiStub := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = WriteJSON(w, http.StatusOK, map[string]string{"path": r.URL.Path})
	})
	cfg := &config.Config{
		AppKey: "test-key", SSOEnabled: true, SSOClientID: "cid", SSOBasePath: "/mybili",
		APIKeyFile: keyFile, StoragePublicPath: root,
	}
	r := NewRouter(RouterDeps{Cfg: cfg, APIHandler: apiStub})
	// 加密推送端点免 sso_ticket/API Key（handler 内部解密鉴权）
	for _, target := range []string{"/api/cookie/push", "/mybili/api/cookie/push"} {
		rec := doRequest(r, http.MethodPost, target, nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"path":"/api/cookie/push"`) {
			t.Fatalf("无票据 push %s 应直达处理器: %d %s", target, rec.Code, rec.Body.String())
		}
	}
	// 其它 Cookie 接口与推送密钥管理仍要求票据/API Key
	for _, tc := range []struct {
		method, path string
	}{
		{http.MethodGet, "/api/cookie/status"},
		{http.MethodPost, "/api/cookie/upload"},
		{http.MethodGet, "/api/settings/cookie-push-key"},
		{http.MethodPost, "/api/settings/cookie-push-key"},
		{http.MethodPost, "/api/cookie/push/extra"},
	} {
		rec := doRequest(r, tc.method, tc.path, nil)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s = %d, want 401", tc.method, tc.path, rec.Code)
		}
	}
}
