package bilibili

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestEncWbiKnownVectors(t *testing.T) {
	if got := MixinKey(testImgKey, testSubKey); got != testMixin {
		t.Fatalf("MixinKey = %q, want %q", got, testMixin)
	}

	tests := []struct {
		name   string
		params map[string]any
		want   string
	}{
		{
			name: "comments page params",
			params: map[string]any{
				"oid":  "123456",
				"type": "1",
				"mode": "3",
				"ps":   "20",
				"next": "0",
				"wts":  1700000000,
			},
			want: "mode=3&next=0&oid=123456&ps=20&type=1&wts=1700000000&w_rid=b7dfb8ec66ef73c4341634e75741a185",
		},
		{
			name: "filter special chars and tilde encoding",
			params: map[string]any{
				"foo": "114",
				"bar": "514",
				"zab": "1919810",
				"wts": 1700000000,
				"msg": "hi there!~*'()",
			},
			want: "bar=514&foo=114&msg=hi+there%7E&wts=1700000000&zab=1919810&w_rid=1e2db882bee00f38dfadd48e98fe5ac4",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := EncWbi(tc.params, testImgKey, testSubKey); got != tc.want {
				t.Fatalf("EncWbi()=\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

func TestWbiHelpers(t *testing.T) {
	if got := ExtractWbiKey(testImgURL); got != testImgKey {
		t.Fatalf("ExtractWbiKey(img)=%q", got)
	}
	if got := ExtractWbiKey(testSubURL); got != testSubKey {
		t.Fatalf("ExtractWbiKey(sub)=%q", got)
	}
	if got := ExtractWbiKey("abc"); got != "" {
		t.Fatalf("ExtractWbiKey(short)=%q", got)
	}
	if got := ExtractWbiKey("https://x/y/abcd.png?x=1"); got != "abcd.png" {
		t.Fatalf("ExtractWbiKey(query)=%q", got)
	}
	if got := FilterWbiValue("a!b'c(d)e*f"); got != "abcdef" {
		t.Fatalf("FilterWbiValue=%q", got)
	}
	if got := FilterWbiValue("ok_值-1.2"); got != "ok_值-1.2" {
		t.Fatalf("FilterWbiValue unicode=%q", got)
	}
	if got := phpQueryEscape("a b~!*'()中"); got != "a+b%7E%21%2A%27%28%29%E4%B8%AD" {
		t.Fatalf("phpQueryEscape=%q", got)
	}
	if got := wbiValueString(true); got != "1" {
		t.Fatalf("wbiValueString(true)=%q", got)
	}
	if got := wbiValueString(false); got != "" {
		t.Fatalf("wbiValueString(false)=%q", got)
	}
	if got := wbiValueString(nil); got != "" {
		t.Fatalf("wbiValueString(nil)=%q", got)
	}
}

func TestWbiSignerCacheCoalesceAndInvalidate(t *testing.T) {
	var navCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/web-interface/nav" {
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		navCount.Add(1)
		// 放大并发窗口以验证 singleflight 合并。
		time.Sleep(30 * time.Millisecond)
		writeNav(w)
	}))
	defer srv.Close()

	clock := testClock()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{clock: clock, wbiTTL: time.Hour})

	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	results := make(chan string, workers)
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			query, err := client.WBI().Sign(context.Background(), map[string]any{
				"oid": "1",
				"wts": clock.Now().Unix(),
			})
			if err != nil {
				errs <- err
				return
			}
			results <- query
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	close(results)
	for err := range errs {
		t.Fatalf("并发 Sign 失败: %v", err)
	}
	var first string
	for q := range results {
		if first == "" {
			first = q
		} else if q != first {
			t.Fatalf("并发结果不一致: %q vs %q", q, first)
		}
	}
	if got := navCount.Load(); got != 1 {
		t.Fatalf("并发首次获取 nav 次数=%d, want 1", got)
	}
	if !client.WBI().Cached() {
		t.Fatal("应命中缓存")
	}

	// 缓存有效期内再次 Sign 不再请求 nav。
	if _, err := client.WBI().Sign(context.Background(), map[string]any{"oid": "2"}); err != nil {
		t.Fatal(err)
	}
	if got := navCount.Load(); got != 1 {
		t.Fatalf("缓存期内 nav 次数=%d, want 1", got)
	}

	// Invalidate 后强制刷新。
	client.WBI().Invalidate()
	if client.WBI().Cached() {
		t.Fatal("Invalidate 后不应命中缓存")
	}
	if _, err := client.WBI().Sign(context.Background(), map[string]any{"oid": "3"}); err != nil {
		t.Fatal(err)
	}
	if got := navCount.Load(); got != 2 {
		t.Fatalf("Invalidate 后 nav 次数=%d, want 2", got)
	}

	// TTL 到期后重新获取。
	clock.Advance(2 * time.Hour)
	if _, err := client.WBI().Sign(context.Background(), map[string]any{"oid": "4"}); err != nil {
		t.Fatal(err)
	}
	if got := navCount.Load(); got != 3 {
		t.Fatalf("TTL 过期后 nav 次数=%d, want 3", got)
	}
}

func TestWbiSignerMissingKeys(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		writeJSON(w, `{"code":0,"message":"0","data":{"isLogin":true,"mid":1,"wbi_img":null}}`)
	}))
	defer srv.Close()

	client, _, _ := newClientForServer(t, srv.URL, testOptions{})
	_, err := client.WBI().Sign(context.Background(), map[string]any{"oid": "1"})
	if !errors.Is(err, ErrWBIKeysUnavailable) {
		t.Fatalf("err=%v, want ErrWBIKeysUnavailable", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("nav calls=%d, want 1", got)
	}
	if strings.Contains(err.Error(), "sess-secret") {
		t.Fatalf("错误信息泄露 Cookie: %v", err)
	}
}

func TestExtractWbiKeyQueryBehavior(t *testing.T) {
	// 与 PHP substr($url, strrpos($url,'/')+1, -4) 一致：不解析 query，直接截去末尾 4 字节。
	if got := ExtractWbiKey("https://x/y/abcd.png?x=1"); got != "abcd.png?x=1"[:len("abcd.png?x=1")-4] {
		t.Fatalf("ExtractWbiKey query=%q", got)
	}
}
