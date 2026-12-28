package bilibili

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// TestClientSuspendUntilGateBlocksRequests 验证持久化 suspend（进程重启后熔断器已重置场景）
// 仍会在发往上游前拦截请求并返回带 Until 的 CircuitOpenError。
func TestClientSuspendUntilGateBlocksRequests(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	defer srv.Close()

	clock := testClock()
	until := clock.Now().Add(2 * time.Hour)
	client := NewClient(Config{
		APIHost:       srv.URL,
		AppAPIHost:    srv.URL,
		WebHost:       srv.URL,
		HTTPClient:    srv.Client(),
		IgnoreCookies: true,
		Now:           clock.Now,
		LimiterCfg:    &LimiterConfig{RequestsPerSecond: 1000, Burst: 10, Jitter: 0},
		MaxAttempts:   1,
		SuspendUntil: func(ctx context.Context) (time.Time, bool) {
			return until, true
		},
	})
	_, err := client.send(context.Background(), requestSpec{host: srv.URL, path: "/x/test", auth: authApp})
	if err == nil {
		t.Fatal("suspend 期间应拦截请求")
	}
	var openErr *CircuitOpenError
	if !errors.As(err, &openErr) {
		t.Fatalf("应返回 CircuitOpenError, got %T %v", err, err)
	}
	if openErr.Until.Unix() != until.Unix() || openErr.Source != "bilibili:suspend" {
		t.Fatalf("CircuitOpenError=%+v", openErr)
	}
	if hits.Load() != 0 {
		t.Fatalf("suspend 期间不应请求上游，hits=%d", hits.Load())
	}

	// 时钟推进到暂停结束后放行。
	clock.Advance(2*time.Hour + time.Second)
	if _, err := client.send(context.Background(), requestSpec{host: srv.URL, path: "/x/test", auth: authApp}); err != nil {
		t.Fatalf("暂停结束后应允许请求: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("暂停结束后 hits=%d want 1", hits.Load())
	}
}
