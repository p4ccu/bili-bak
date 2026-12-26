package bilibili

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFetchVideoCommentsMainErrors(t *testing.T) {
	t.Run("risk control", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/x/web-interface/nav":
				writeNav(w)
			case "/x/v2/reply/wbi/main":
				writeJSON(w, `{"code":-412,"message":"risk"}`)
			}
		}))
		defer srv.Close()
		client, _, _ := newClientForServer(t, srv.URL, testOptions{})
		comments, err := client.FetchVideoComments(context.Background(), 1, nil)
		if !IsRiskControl(err) {
			t.Fatalf("err=%v, want RiskControlError", err)
		}
		if comments == nil || len(comments) != 0 {
			t.Fatalf("comments=%#v, want non-nil empty", comments)
		}
		if !client.Breaker().Open() {
			t.Fatal("-412 应打开熔断器")
		}
	})

	t.Run("api error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/x/web-interface/nav":
				writeNav(w)
			case "/x/v2/reply/wbi/main":
				writeJSON(w, `{"code":-404,"message":"啥都木有"}`)
			}
		}))
		defer srv.Close()
		client, _, _ := newClientForServer(t, srv.URL, testOptions{})
		_, err := client.FetchVideoComments(context.Background(), 1, nil)
		if !IsAPIErrorCode(err, -404) {
			t.Fatalf("err=%v, want APIError -404", err)
		}
	})
}
