package bilibili

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/storage"
)

func TestBuildCookieHeaderDomainPathExpiry(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	cookies := []storage.NetscapeCookie{
		{Domain: ".bilibili.com", IncludeSubdomains: true, Path: "/", Secure: true, Expires: 0, Name: "SESSDATA", Value: "abc"},
		{Domain: ".bilibili.com", IncludeSubdomains: true, Path: "/x/", Expires: now.Unix() + 10, Name: "bili_jct", Value: "def"},
		{Domain: ".bilibili.com", IncludeSubdomains: true, Path: "/", Expires: now.Unix() - 1, Name: "old", Value: "expired"},
		{Domain: "api.bilibili.com", IncludeSubdomains: false, Path: "/", Name: "hostonly", Value: "h"},
		{Domain: ".other.com", IncludeSubdomains: true, Path: "/", Name: "other", Value: "no"},
		{Domain: ".bilibili.com", IncludeSubdomains: true, Path: "/", Name: "", Value: "skip"},
	}
	got := BuildCookieHeader(cookies, "api.bilibili.com", "/x/v2/reply", now)
	want := "SESSDATA=abc; bili_jct=def; hostonly=h"
	if got != want {
		t.Fatalf("header=%q, want %q", got, want)
	}
	// 路径不匹配时不带 bili_jct；hostonly 不匹配子域。
	got = BuildCookieHeader(cookies, "www.bilibili.com", "/", now)
	if got != "SESSDATA=abc" {
		t.Fatalf("www header=%q", got)
	}
	// 非子域 host-only cookie 不应发给其他子域。
	got = BuildCookieHeader(cookies, "other.bilibili.com", "/", now)
	if strings.Contains(got, "hostonly") {
		t.Fatalf("host-only cookie 泄露到子域: %q", got)
	}
}

func TestParseNetscapeCookiesAndEmptyError(t *testing.T) {
	cookies, err := ParseNetscapeCookies(testCookieContent)
	if err != nil {
		t.Fatal(err)
	}
	if len(cookies) != 3 {
		t.Fatalf("len=%d", len(cookies))
	}
	if v, ok := storage.FindCookie(cookies, "DedeUserID"); !ok || v != "4242" {
		t.Fatalf("DedeUserID=%q ok=%v", v, ok)
	}
	if _, err := ParseNetscapeCookies(""); !errors.Is(err, ErrEmptyCookieContent) {
		t.Fatalf("empty err=%v", err)
	}
	if _, err := ParseNetscapeCookies("0"); !errors.Is(err, ErrEmptyCookieContent) {
		t.Fatalf("\"0\" err=%v", err)
	}
}

func TestClientDynamicCookieHeaders(t *testing.T) {
	var mu sync.Mutex
	var headers []http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		headers = append(headers, r.Header.Clone())
		mu.Unlock()
		writeNav(w)
	}))
	defer srv.Close()

	var muProvider sync.Mutex
	current := testCookieContent
	provider := CookieProviderFunc(func(ctx context.Context) (string, bool, error) {
		muProvider.Lock()
		defer muProvider.Unlock()
		return current, true, nil
	})
	client, _, _ := newClientForServer(t, srv.URL, testOptions{cookieProvider: provider})

	if _, err := client.GetNavInfo(context.Background()); err != nil {
		t.Fatal(err)
	}
	muProvider.Lock()
	current = "# Netscape HTTP Cookie File\n127.0.0.1\tFALSE\t/\tFALSE\t0\tSESSDATA\tnew-sess\n127.0.0.1\tFALSE\t/\tFALSE\t0\tDedeUserID\t9999\n"
	muProvider.Unlock()
	if _, err := client.GetNavInfo(context.Background()); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(headers) != 2 {
		t.Fatalf("requests=%d", len(headers))
	}
	if got := headers[0].Get("Cookie"); got != "SESSDATA=sess-secret; bili_jct=jct-secret; DedeUserID=4242" {
		t.Fatalf("first Cookie=%q", got)
	}
	if got := headers[1].Get("Cookie"); got != "SESSDATA=new-sess; DedeUserID=9999" {
		t.Fatalf("second Cookie=%q（应动态生效）", got)
	}
	if got := headers[0].Get("User-Agent"); got != WebUserAgent {
		t.Fatalf("UA=%q", got)
	}
	if got := headers[0].Get("Referer"); got != WebReferer {
		t.Fatalf("Referer=%q", got)
	}
	for _, h := range headers {
		if h.Get("Cookie") == "" {
			t.Fatal("预期携带 Cookie")
		}
	}
}

func TestClientEmptyCookieIgnoreToggle(t *testing.T) {
	var gotCookie string
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		gotCookie = r.Header.Get("Cookie")
		writeNav(w)
	}))
	defer srv.Close()

	// 默认不忽略：空内容返回 ErrEmptyCookieContent 且不发请求。
	client, _, _ := newClientForServer(t, srv.URL, testOptions{
		cookieProvider: StaticCookieProvider(""),
	})
	if _, err := client.GetNavInfo(context.Background()); !errors.Is(err, ErrEmptyCookieContent) {
		t.Fatalf("err=%v, want ErrEmptyCookieContent", err)
	}
	if calls != 0 {
		t.Fatalf("空 Cookie 不应发起请求: calls=%d", calls)
	}

	// ignore_cookies=true：不携带 Cookie 继续请求。
	ignoreClient, _, _ := newClientForServer(t, srv.URL, testOptions{
		cookieProvider: StaticCookieProvider(""),
		ignoreCookies:  true,
	})
	if _, err := ignoreClient.GetNavInfo(context.Background()); err != nil {
		t.Fatalf("ignore cookies 请求失败: %v", err)
	}
	if calls != 1 || gotCookie != "" {
		t.Fatalf("calls=%d cookie=%q", calls, gotCookie)
	}
}
