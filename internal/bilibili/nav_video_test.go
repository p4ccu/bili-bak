package bilibili

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGetNavInfoAndCurrentUser(t *testing.T) {
	isLogin := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/web-interface/nav" {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, `{"code":0,"data":`+navDataJSON(isLogin)+`}`)
	}))
	defer srv.Close()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{})

	info, err := client.GetNavInfo(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsLogin || info.Mid != 4242 || info.Uname != "tester" || info.WbiImg == nil || ExtractWbiKey(info.WbiImg.ImgURL) != testImgKey {
		t.Fatalf("info=%+v", info)
	}
	user, err := client.GetCurrentUser(context.Background())
	if err != nil || user.Mid != 4242 {
		t.Fatalf("user=%+v err=%v", user, err)
	}

	isLogin = false
	user, err = client.GetCurrentUser(context.Background())
	if !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("err=%v, want ErrNotLoggedIn", err)
	}
	if user == nil {
		t.Fatal("未登录也应返回 nav 信息")
	}
}

func TestCheckCookieDedicatedHeadersAndStates(t *testing.T) {
	var lastHeaders http.Header
	mode := "ok"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastHeaders = r.Header.Clone()
		switch mode {
		case "false":
			writeJSON(w, `{"code":0,"data":{"isLogin":false}}`)
		case "-101":
			writeJSON(w, `{"code":-101,"message":"账号未登录"}`)
		case "-500":
			writeJSON(w, `{"code":-500,"message":"server err"}`)
		default:
			writeJSON(w, `{"code":0,"data":{"isLogin":true,"mid":4242}}`)
		}
	}))
	defer srv.Close()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{})

	ok, err := client.CheckCookie(context.Background())
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if got := lastHeaders.Get("User-Agent"); got != CheckCookieUserAgent {
		t.Fatalf("UA=%q", got)
	}
	if got := lastHeaders.Get("Referer"); got != CheckCookieReferer {
		t.Fatalf("Referer=%q", got)
	}
	if !strings.Contains(lastHeaders.Get("Cookie"), "SESSDATA=sess-secret") {
		t.Fatalf("Cookie=%q", lastHeaders.Get("Cookie"))
	}

	mode = "false"
	if ok, err := client.CheckCookie(context.Background()); err != nil || ok {
		t.Fatalf("isLogin=false: ok=%v err=%v", ok, err)
	}
	mode = "-101"
	if ok, err := client.CheckCookie(context.Background()); err != nil || ok {
		t.Fatalf("-101: ok=%v err=%v", ok, err)
	}
	mode = "-500"
	if ok, err := client.CheckCookie(context.Background()); err == nil || ok {
		t.Fatalf("-500: ok=%v err=%v", ok, err)
	}
}
