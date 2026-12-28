package bilibili

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAppSignKnownVector(t *testing.T) {
	params := map[string]string{
		"vmid":  "42",
		"order": "pubdate",
		"ps":    "20",
		"ts":    "1700000000",
		"aid":   "123",
	}
	wantQuery := "aid=123&appkey=" + DefaultAppKey + "&order=pubdate&ps=20&ts=1700000000&vmid=42"
	const wantSign = "e0d14c8fa0051b1f7d7b2c883b80f41e"
	if got := AppSignedQuery(params, DefaultAppKey, DefaultAppSecret); got != wantQuery+"&sign="+wantSign {
		t.Fatalf("AppSignedQuery=%q", got)
	}
	signed := AppSign(params, DefaultAppKey, DefaultAppSecret)
	if signed["appkey"] != DefaultAppKey || signed["sign"] != wantSign {
		t.Fatalf("AppSign=%v", signed)
	}
	if _, ok := signed["aid"]; !ok || len(signed) != len(params)+2 {
		t.Fatalf("AppSign 不应修改原 map 且应含全部参数: %v", signed)
	}
	if _, mutated := params["sign"]; mutated {
		t.Fatal("AppSign 不应修改入参 map")
	}
}

func TestClientRetriesTransient5xxAndExhausts(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n <= 2 {
			w.WriteHeader(http.StatusInternalServerError)
			writeJSON(w, `{"code":-500,"message":"internal"}`)
			return
		}
		writeNav(w)
	}))
	defer srv.Close()

	client, _, sleeps := newClientForServer(t, srv.URL, testOptions{maxAttempts: 3})
	info, err := client.GetNavInfo(context.Background())
	if err != nil {
		t.Fatalf("重试后仍失败: %v", err)
	}
	if info.Mid != 4242 || calls.Load() != 3 {
		t.Fatalf("info=%+v calls=%d", info, calls.Load())
	}
	gotSleeps := sleeps.Calls()
	if len(gotSleeps) != 2 || gotSleeps[0] != time.Millisecond || gotSleeps[1] != 2*time.Millisecond {
		t.Fatalf("退避 sleeps=%v, want [1ms 2ms]", gotSleeps)
	}

	// 重试耗尽：返回 HTTPError，仅尝试 MaxAttempts 次。
	var failCalls atomic.Int32
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		failCalls.Add(1)
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("bad gateway"))
	}))
	defer failSrv.Close()
	failClient, _, _ := newClientForServer(t, failSrv.URL, testOptions{maxAttempts: 2})
	_, err = failClient.GetNavInfo(context.Background())
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusBadGateway {
		t.Fatalf("err=%v, want HTTPError 502", err)
	}
	if failCalls.Load() != 2 {
		t.Fatalf("fail calls=%d, want 2", failCalls.Load())
	}
	if !strings.Contains(httpErr.BodySnippet, "bad gateway") {
		t.Fatalf("BodySnippet=%q", httpErr.BodySnippet)
	}
}

func TestClientBusinessErrorNotRetried(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNotFound)
		writeJSON(w, `{"code":-404,"message":"啥都木有"}`)
	}))
	defer srv.Close()

	client, _, _ := newClientForServer(t, srv.URL, testOptions{maxAttempts: 3})
	_, err := client.GetNavInfo(context.Background())
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		t.Fatalf("HTTP 404 非风控/Cookie 场景应返回 HTTPError，实际 APIError=%v", apiErr)
	}
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusNotFound {
		t.Fatalf("err=%v, want HTTPError 404", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("4xx 不应重试: calls=%d", calls.Load())
	}

	// HTTP 200 + 业务码 -404：返回 typed APIError 且不重试。
	var bizCalls atomic.Int32
	bizSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bizCalls.Add(1)
		writeJSON(w, `{"code":-404,"message":"啥都木有"}`)
	}))
	defer bizSrv.Close()
	bizClient, _, _ := newClientForServer(t, bizSrv.URL, testOptions{maxAttempts: 3})
	_, err = bizClient.GetNavInfo(context.Background())
	if !IsAPIErrorCode(err, -404) {
		t.Fatalf("err=%v, want APIError -404", err)
	}
	var apiErr2 *APIError
	if !errors.As(err, &apiErr2) || apiErr2.Endpoint != "/x/web-interface/nav" || apiErr2.Message != "啥都木有" {
		t.Fatalf("apiErr=%+v", apiErr2)
	}
	if bizCalls.Load() != 1 {
		t.Fatalf("业务错误不应重试: calls=%d", bizCalls.Load())
	}
}

func TestClientMalformedAndEmptyResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("not-json"))
	}))
	defer srv.Close()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{maxAttempts: 3})
	if _, err := client.GetNavInfo(context.Background()); err == nil {
		t.Fatal("非法 JSON 应报错")
	}

	emptySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer emptySrv.Close()
	emptyClient, _, _ := newClientForServer(t, emptySrv.URL, testOptions{})
	_, err := emptyClient.GetNavInfo(context.Background())
	if !errors.Is(err, ErrInvalidResponse) {
		t.Fatalf("空响应 err=%v, want ErrInvalidResponse", err)
	}
}

func TestClientHTTP404NonJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("not found page"))
	}))
	defer srv.Close()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{})
	_, err := client.GetNavInfo(context.Background())
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusNotFound {
		t.Fatalf("err=%v, want HTTPError 404", err)
	}
	if !strings.Contains(httpErr.Error(), "404") {
		t.Fatalf("err text=%q", httpErr.Error())
	}
}
