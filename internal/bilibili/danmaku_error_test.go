package bilibili

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestGetDanmakuErrors(t *testing.T) {
	t.Run("missing WBI keys", func(t *testing.T) {
		var segCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/x/web-interface/nav":
				writeJSON(w, `{"code":0,"data":{"isLogin":true,"mid":1,"wbi_img":null}}`)
			case "/x/v2/dm/wbi/web/seg.so":
				segCalls.Add(1)
				t.Error("缺 WBI keys 不应请求 seg.so")
			}
		}))
		defer srv.Close()
		client, _, _ := newClientForServer(t, srv.URL, testOptions{})
		if _, err := client.GetDanmaku(context.Background(), 12345, 360); !errors.Is(err, ErrWBIKeysUnavailable) {
			t.Fatalf("err=%v, want ErrWBIKeysUnavailable", err)
		}
		if segCalls.Load() != 0 {
			t.Fatalf("segCalls=%d", segCalls.Load())
		}
	})

	t.Run("HTTP 412 trips breaker", func(t *testing.T) {
		var segCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/x/web-interface/nav":
				writeNav(w)
			case "/x/v2/dm/wbi/web/seg.so":
				segCalls.Add(1)
				w.WriteHeader(http.StatusPreconditionFailed)
				writeJSON(w, `{"code":-412,"message":"risk"}`)
			}
		}))
		defer srv.Close()
		client, _, _ := newClientForServer(t, srv.URL, testOptions{maxAttempts: 3})
		if _, err := client.GetDanmaku(context.Background(), 12345, 360); !IsRiskControl(err) {
			t.Fatalf("err=%v, want RiskControlError", err)
		}
		if !client.Breaker().Open() {
			t.Fatal("412 应打开熔断器")
		}
		if segCalls.Load() != 1 {
			t.Fatalf("segCalls=%d, want 1", segCalls.Load())
		}
	})

	t.Run("seg no retry on 500", func(t *testing.T) {
		var segCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/x/web-interface/nav":
				writeNav(w)
			case "/x/v2/dm/wbi/web/seg.so":
				segCalls.Add(1)
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte("server error"))
			}
		}))
		defer srv.Close()
		client, _, _ := newClientForServer(t, srv.URL, testOptions{maxAttempts: 3})
		var httpErr *HTTPError
		if _, err := client.GetDanmaku(context.Background(), 12345, 360); !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusInternalServerError {
			t.Fatalf("err=%v, want HTTPError 500", err)
		}
		if segCalls.Load() != 1 {
			t.Fatalf("弹幕分段不应重试: calls=%d", segCalls.Load())
		}
	})

	t.Run("seg JSON business error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/x/web-interface/nav":
				writeNav(w)
			case "/x/v2/dm/wbi/web/seg.so":
				writeJSON(w, `{"code":-404,"message":"nope"}`)
			}
		}))
		defer srv.Close()
		client, _, _ := newClientForServer(t, srv.URL, testOptions{})
		if _, err := client.GetDanmaku(context.Background(), 12345, 360); !IsAPIErrorCode(err, -404) {
			t.Fatalf("err=%v, want APIError -404", err)
		}
	})

	t.Run("malformed protobuf", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/x/web-interface/nav":
				writeNav(w)
			case "/x/v2/dm/wbi/web/seg.so":
				_, _ = w.Write([]byte{0x0a, 0x05, 0x01})
			}
		}))
		defer srv.Close()
		client, _, _ := newClientForServer(t, srv.URL, testOptions{})
		if _, err := client.GetDanmaku(context.Background(), 12345, 360); err == nil {
			t.Fatal("损坏 protobuf 应返回错误")
		}
	})
}
