package bilibili

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// 时间预算到点应返回已抓取部分并正常结束（不把内部预算超时当作任务失败）。
func TestFetchVideoCommentsMaxDurationReturnsPartial(t *testing.T) {
	var mainCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/web-interface/nav":
			writeNav(w)
		case "/x/v2/reply/wbi/main":
			mainCalls++
			values := validateWbiQuery(t, r)
			if values.Get("next") == "0" {
				writeJSON(w, `{"code":0,"data":{"replies":[{"rpid":1,"mid":1,"ctime":1700000000,"member":{"uname":"U1"},"content":{"message":"r1"}},{"rpid":2,"mid":2,"ctime":1700000000,"member":{"uname":"U2"},"content":{"message":"r2"}}],"cursor":{"is_end":false,"next":"2"}}}`)
				return
			}
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{})

	start := time.Now()
	comments, err := client.FetchVideoComments(context.Background(), 1001, &CommentFetchOptions{
		MinCount:           100,
		DisableSubComments: true,
		MaxDuration:        80 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("预算到期应正常返回部分结果，err=%v", err)
	}
	if len(comments) != 2 || comments[0].Rpid != 1 {
		t.Fatalf("应保留第一页已抓评论，got=%+v", comments)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("预算未生效，耗时 %v", elapsed)
	}
}
