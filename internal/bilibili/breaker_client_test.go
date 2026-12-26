package bilibili

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientHTTP412BlocksAndAutoRecovers(t *testing.T) {
	var calls atomic.Int32
	var mode atomic.Int32 // 0=412, 1=ok
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if mode.Load() == 0 {
			w.WriteHeader(http.StatusPreconditionFailed)
			writeJSON(w, `{"code":-412,"message":"risk control"}`)
			return
		}
		writeNav(w)
	}))
	defer srv.Close()

	clock := testClock()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{
		clock: clock,
		breakerCfg: &BreakerConfig{
			BaseCooldown: 30 * time.Second,
			MaxCooldown:  2 * time.Minute,
		},
	})

	_, err := client.GetNavInfo(context.Background())
	var risk *RiskControlError
	if !errors.As(err, &risk) || risk.HTTPStatus != http.StatusPreconditionFailed {
		t.Fatalf("首次 err=%v, want RiskControlError HTTP 412", err)
	}
	if !client.Breaker().Open() {
		t.Fatal("412 后熔断器应打开")
	}
	if got := client.Breaker().Status().Remaining; got != 30*time.Second {
		t.Fatalf("remaining=%v, want 30s", got)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls=%d, want 1", calls.Load())
	}

	// 熔断期间请求被本地拦截，不再触发上游请求。
	_, err = client.GetNavInfo(context.Background())
	var openErr *CircuitOpenError
	if !errors.As(err, &openErr) {
		t.Fatalf("熔断期间 err=%v, want CircuitOpenError", err)
	}
	if openErr.Remaining != 30*time.Second {
		t.Fatalf("CircuitOpenError remaining=%v", openErr.Remaining)
	}
	if calls.Load() != 1 {
		t.Fatalf("熔断期间不应请求上游: calls=%d", calls.Load())
	}

	// 自动恢复：冷却到期后可继续请求并关闭熔断。
	mode.Store(1)
	clock.Advance(30 * time.Second)
	info, err := client.GetNavInfo(context.Background())
	if err != nil {
		t.Fatalf("恢复后请求失败: %v", err)
	}
	if !info.IsLogin || info.Mid != 4242 {
		t.Fatalf("恢复后 nav=%+v", info)
	}
	if calls.Load() != 2 {
		t.Fatalf("恢复后 calls=%d, want 2", calls.Load())
	}
	st := client.Breaker().Status()
	if st.Open || st.Strikes != 0 {
		t.Fatalf("成功请求后应关闭并清零 strikes: %+v", st)
	}
}

func TestClientBusiness412TripsBreakerAnd429Too(t *testing.T) {
	cases := []struct {
		name       string
		statusCode int
		body       string
		wantHTTP   int
		wantCode   int
	}{
		{"business -412", http.StatusOK, `{"code":-412,"message":"risk"}`, 0, -412},
		{"business 412", http.StatusOK, `{"code":412,"message":"risk"}`, 0, 412},
		{"http 429", http.StatusTooManyRequests, `{"code":-509,"message":"too many"}`, http.StatusTooManyRequests, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if tc.statusCode != http.StatusOK {
					w.WriteHeader(tc.statusCode)
				}
				writeJSON(w, tc.body)
			}))
			defer srv.Close()
			client, _, _ := newClientForServer(t, srv.URL, testOptions{
				maxAttempts: 3,
				breakerCfg:  &BreakerConfig{BaseCooldown: time.Minute, MaxCooldown: 4 * time.Minute},
			})
			_, err := client.GetNavInfo(context.Background())
			var risk *RiskControlError
			if !errors.As(err, &risk) {
				t.Fatalf("err=%v, want RiskControlError", err)
			}
			if risk.HTTPStatus != tc.wantHTTP || risk.Code != tc.wantCode {
				t.Fatalf("risk=%+v", risk)
			}
			if calls.Load() != 1 {
				t.Fatalf("风控不应重试: calls=%d", calls.Load())
			}
			if !client.Breaker().Open() {
				t.Fatal("熔断器应打开")
			}
			if _, err := client.GetNavInfo(context.Background()); !IsCircuitOpen(err) {
				t.Fatalf("err=%v, want CircuitOpenError", err)
			}
			if st := client.Breaker().Status(); st.Strikes != 1 || st.Remaining != time.Minute {
				t.Fatalf("状态错误: %+v", st)
			}
			if calls.Load() != 1 {
				t.Fatalf("熔断后不应再请求上游: calls=%d", calls.Load())
			}
		})
	}
}

func TestConcurrent412DoesNotEscalateBreaker(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		time.Sleep(20 * time.Millisecond)
		w.WriteHeader(http.StatusPreconditionFailed)
		writeJSON(w, `{"code":-412,"message":"risk"}`)
	}))
	defer srv.Close()

	client, _, _ := newClientForServer(t, srv.URL, testOptions{
		breakerCfg: &BreakerConfig{BaseCooldown: 30 * time.Second, MaxCooldown: 2 * time.Minute},
	})

	const workers = 6
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _ = client.GetNavInfo(context.Background())
		}()
	}
	close(start)
	wg.Wait()

	st := client.Breaker().Status()
	if !st.Open {
		t.Fatal("并发 412 后熔断器应打开")
	}
	if st.Strikes != 1 {
		t.Fatalf("并发 412 不应多次升级 strikes: %+v", st)
	}
	if st.Remaining != 30*time.Second {
		t.Fatalf("并发 412 冷却应保持基础 30s: %+v", st)
	}
	before := calls.Load()
	if _, err := client.GetNavInfo(context.Background()); !IsCircuitOpen(err) {
		t.Fatalf("err=%v, want CircuitOpenError", err)
	}
	if calls.Load() != before {
		t.Fatalf("熔断后仍有上游请求: %d -> %d", before, calls.Load())
	}
}
