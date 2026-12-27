package bilibili

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// nav 在未登录/登录态失效时返回 code=-101，但响应体仍带 data.wbi_img。
const testNavNotLoggedInBody = `{"code":-101,"message":"账号未登录","ttl":1,"data":{` +
	`"isLogin":false,"wbi_img":{` +
	`"img_url":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png",` +
	`"sub_url":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"},` +
	`"ip_region":"CN"}}`

// TestWBISignsWhenNavReturnsNotLoggedIn 回归：旧版 WbiSigner 直接读 data.wbi_img（不判 code），
// Go 侧曾按业务码 -101 丢弃整个响应，导致弹幕（seg.so）、评论（reply/wbi/main）与
// WBI 分 P 在未登录/登录态失效时全部失败（`endpoint=/x/web-interface/nav code=-101`）。
func TestWBISignsWhenNavReturnsNotLoggedIn(t *testing.T) {
	var mu sync.Mutex
	var navHits int
	var signed []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		switch r.URL.Path {
		case "/x/web-interface/nav":
			navHits++
		default:
			signed = append(signed, r.URL.Path+"?"+r.URL.RawQuery)
		}
		mu.Unlock()
		switch r.URL.Path {
		case "/x/web-interface/nav":
			writeJSON(w, testNavNotLoggedInBody)
		case "/x/v2/reply/wbi/main":
			writeJSON(w, `{"code":0,"message":"0","data":{"replies":[],"cursor":{"is_end":true,"next":0},"all_count":0}}`)
		case "/x/v2/dm/wbi/web/seg.so":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write([]byte{})
		case "/x/web-interface/wbi/view":
			writeJSON(w, `{"code":0,"message":"0","data":{"pages":[{"cid":123,"page":1,"part":"P1","duration":10}]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client, _, _ := newClientForServer(t, srv.URL, testOptions{ignoreCookies: true})
	ctx := context.Background()

	page, err := client.GetCommentMainPage(ctx, 80433022, "0")
	if err != nil {
		t.Fatalf("GetCommentMainPage 在 -101 nav 下应可签名成功: %v", err)
	}
	if page == nil || len(page.Replies) != 0 {
		t.Fatalf("评论分页解析异常: %+v", page)
	}

	items, err := client.GetDanmaku(ctx, 137649199, 1)
	if err != nil {
		t.Fatalf("GetDanmaku 在 -101 nav 下应可签名成功: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("空弹幕响应应返回 0 条，得到 %d", len(items))
	}

	parts, err := client.GetVideoPartFromWbiApi(ctx, "BV1GJ411x7h7")
	if err != nil || len(parts) != 1 || parts[0].Cid != 123 {
		t.Fatalf("GetVideoPartFromWbiApi = %+v, err=%v", parts, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if navHits != 1 {
		t.Errorf("nav 应只请求 1 次（WBI keys 有缓存），实际 %d 次", navHits)
	}
	if len(signed) != 3 {
		t.Fatalf("期望 3 条 WBI 签名请求，实际 %v", signed)
	}
	for _, q := range signed {
		if !strings.Contains(q, "w_rid=") || !strings.Contains(q, "wts=") {
			t.Errorf("WBI 请求缺少 w_rid/wts: %s", q)
		}
	}
}

// TestWBIKeysUnavailableWhenNavDataMissing：-101 且 data 为空时仍然失败（不能凭空签名）。
func TestWBIKeysUnavailableWhenNavDataMissing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/x/web-interface/nav" {
			writeJSON(w, `{"code":-101,"message":"账号未登录","data":null}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	client, _, _ := newClientForServer(t, srv.URL, testOptions{ignoreCookies: true})
	_, err := client.GetCommentMainPage(context.Background(), 1, "0")
	if err == nil {
		t.Fatal("nav 无 wbi_img 时评论请求应失败")
	}
	if !errors.Is(err, ErrWBIKeysUnavailable) && !IsCookieExpired(err) {
		t.Fatalf("错误应为 WBI keys 不可用或 Cookie 过期，实际: %v", err)
	}
}

// TestGetNavInfoAndCheckCookieStayStrict：登录态判断仍严格按 -101 处理（不受 WBI 容错影响）。
func TestGetNavInfoAndCheckCookieStayStrict(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/x/web-interface/nav" {
			writeJSON(w, testNavNotLoggedInBody)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	client, _, _ := newClientForServer(t, srv.URL, testOptions{ignoreCookies: true})
	ctx := context.Background()

	if _, err := client.GetNavInfo(ctx); !IsCookieExpired(err) {
		t.Fatalf("GetNavInfo 应返回 -101 APIError，实际: %v", err)
	}
	if _, err := client.GetCurrentUser(ctx); !IsCookieExpired(err) && !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("GetCurrentUser 应返回 Cookie 未登录（-101 或 ErrNotLoggedIn），实际: %v", err)
	}
	logged, err := client.CheckCookie(ctx)
	if err != nil || logged {
		t.Fatalf("CheckCookie 应为 (false, nil)，实际 (%v, %v)", logged, err)
	}
}

// TestGetNavInfoToleratesFloatMoney 回归生产日志：
// bilibili: 解析 nav 响应失败: json: cannot unmarshal number 908.2 into Go struct field NavInfo.money of type int64
// （登录态下 money 是小数，email_verified 也可能是 bool）。
func TestGetNavInfoToleratesFloatMoney(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/x/web-interface/nav" {
			writeJSON(w, `{"code":0,"message":"0","data":{"isLogin":true,"email_verified":true,"face":"f.jpg","mid":42,`+
				`"uname":"tester","money":908.2,"level_info":{"current_level":5},"wbi_img":{`+
				`"img_url":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png",`+
				`"sub_url":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{})
	ctx := context.Background()

	info, err := client.GetNavInfo(ctx)
	if err != nil {
		t.Fatalf("GetNavInfo 解析 float money 失败: %v", err)
	}
	if !info.IsLogin || info.Mid != 42 || info.Money != 908.2 || info.EmailVerified != 1 {
		t.Fatalf("NavInfo 解析异常: %+v", info)
	}
	user, err := client.GetCurrentUser(ctx)
	if err != nil || user == nil || user.Mid != 42 {
		t.Fatalf("GetCurrentUser = %+v, err=%v", user, err)
	}
}

// TestWBIFetchIsolatesNavFieldDrift nav 其它字段类型漂移（解析 NavInfo 会失败）时，
// 只要 wbi_img 可读，弹幕/评论（依赖 WBI）仍必须可用。
func TestWBIFetchIsolatesNavFieldDrift(t *testing.T) {
	const driftedNav = `{"code":-101,"message":"账号未登录","data":{"isLogin":false,"money":"not-a-number",` +
		`"wbi_img":{"img_url":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png",` +
		`"sub_url":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/x/web-interface/nav":
			writeJSON(w, driftedNav)
		case "/x/v2/reply/wbi/main":
			writeJSON(w, `{"code":0,"message":"0","data":{"replies":[],"cursor":{"is_end":true,"next":0},"all_count":0}}`)
		case "/x/v2/dm/wbi/web/seg.so":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write([]byte{})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{ignoreCookies: true})
	ctx := context.Background()

	// 严格 nav 解析仍应报错（不掩盖问题）
	if _, err := client.GetNavInfo(ctx); err == nil {
		t.Fatal("GetNavInfo 应因 money 类型异常报错")
	}
	// WBI 只读 wbi_img → 弹幕/评论不受影响
	if _, err := client.GetCommentMainPage(ctx, 80433022, "0"); err != nil {
		t.Fatalf("nav 字段漂移不应导致评论失败: %v", err)
	}
	if _, err := client.GetDanmaku(ctx, 137649199, 1); err != nil {
		t.Fatalf("nav 字段漂移不应导致弹幕失败: %v", err)
	}
}
