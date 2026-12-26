package bilibili

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/p4ccu/bili-bak/internal/storage"
)

func TestSettingsCookieProviderAdapter(t *testing.T) {
	src := filepath.Join("..", "..", "testdata", "database_sample.sqlite")
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("读取样本库失败: %v", err)
	}
	tmpDB := filepath.Join(t.TempDir(), "database.sqlite")
	if err := os.WriteFile(tmpDB, data, 0o600); err != nil {
		t.Fatal(err)
	}
	dbm, err := storage.NewDBManager(storage.DBConfig{MainPath: tmpDB})
	if err != nil {
		t.Fatal(err)
	}
	defer dbm.Close()
	repo := storage.NewSettingsRepo(dbm)
	cookieText := "# Netscape HTTP Cookie File\n.bilibili.com\tTRUE\t/\tTRUE\t0\tSESSDATA\tfrom-db\n"
	if err := repo.UpsertPartial(context.Background(), map[string]any{
		string(storage.SettingCookiesContent): cookieText,
	}); err != nil {
		t.Fatal(err)
	}
	provider := NewSettingsCookieProvider(repo)
	content, exists, err := provider.CookieContent(context.Background())
	if err != nil || !exists {
		t.Fatalf("content=%q exists=%v err=%v", content, exists, err)
	}
	if content != cookieText {
		t.Fatalf("解码后内容不匹配:\n got=%q\nwant=%q", content, cookieText)
	}
	cookies, err := ParseNetscapeCookies(content)
	if err != nil || len(cookies) != 1 || cookies[0].Name != "SESSDATA" {
		t.Fatalf("cookies=%+v err=%v", cookies, err)
	}
	var nilProvider *SettingsCookieProvider
	if _, _, err := nilProvider.CookieContent(context.Background()); err == nil {
		t.Fatal("nil provider 应返回错误")
	}
}

func TestCookieContentNotLogged(t *testing.T) {
	const secret = "super-secret-cookie-value"
	provider := StaticCookieProvider("# Netscape HTTP Cookie File\n127.0.0.1\tFALSE\t/\tFALSE\t0\tSESSDATA\t" + secret + "\n")
	var buf bytes.Buffer
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"code":-101,"message":"账号未登录"}`)
	}))
	defer srv.Close()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{
		cookieProvider: provider,
		logger:         bufferLogger(&buf),
	})
	_, err := client.GetNavInfo(context.Background())
	if !IsCookieExpired(err) {
		t.Fatalf("err=%v, want -101", err)
	}
	if strings.Contains(err.Error(), secret) || strings.Contains(buf.String(), secret) {
		t.Fatalf("日志/错误泄露 Cookie: err=%v log=%s", err, buf.String())
	}
}

func TestCookieExpiredNotificationDedupe(t *testing.T) {
	var calls int
	clock := testClock()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"code":-101,"message":"账号未登录"}`)
	}))
	defer srv.Close()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{
		clock: clock,
		onCookieExpired: func(ctx context.Context) {
			calls++
		},
	})
	for i := 0; i < 2; i++ {
		if _, err := client.GetNavInfo(context.Background()); !IsCookieExpired(err) {
			t.Fatalf("err=%v", err)
		}
	}
	if calls != 1 {
		t.Fatalf("24h 内应仅通知一次: calls=%d", calls)
	}
	clock.Advance(CookieExpiredNotifyInterval)
	if _, err := client.GetNavInfo(context.Background()); !IsCookieExpired(err) {
		t.Fatalf("err=%v", err)
	}
	if calls != 2 {
		t.Fatalf("24h 后应再次通知: calls=%d", calls)
	}
	client.ResetCookieExpiredNotification()
	if _, err := client.GetNavInfo(context.Background()); !IsCookieExpired(err) {
		t.Fatalf("err=%v", err)
	}
	if calls != 3 {
		t.Fatalf("Reset 后应立即通知: calls=%d", calls)
	}
}
