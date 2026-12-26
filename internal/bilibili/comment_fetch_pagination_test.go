package bilibili

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func TestFetchVideoCommentsPaginationDedupMinCount(t *testing.T) {
	var navCalls, mainCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/web-interface/nav":
			navCalls.Add(1)
			writeNav(w)
		case "/x/v2/reply/wbi/main":
			mainCalls.Add(1)
			values := validateWbiQuery(t, r)
			if values.Get("oid") != "1001" {
				t.Errorf("oid=%q", values.Get("oid"))
			}
			if values.Get("next") == "0" {
				writeJSON(w, `{"code":0,"data":{"top":{"upper":{"rpid":100,"oid":1001,"mid":1,"ctime":1700000000,"member":{"uname":"Top","avatar":"a"},"content":{"message":"top"}}},"replies":[{"rpid":1,"mid":2,"ctime":1700000000,"member":{"uname":"U1","avatar":"a1"},"content":{"message":"old"}},{"rpid":2,"mid":3,"ctime":1700000000,"member":{"uname":"U2","avatar":"a2"},"content":{"message":"r2"}}],"cursor":{"is_end":false,"next":"2"}}}`)
				return
			}
			if values.Get("next") != "2" {
				t.Errorf("unexpected next=%q", values.Get("next"))
			}
			writeJSON(w, `{"code":0,"data":{"replies":[{"rpid":1,"mid":2,"ctime":1700000000,"member":{"uname":"U1","avatar":"a1"},"content":{"message":"updated"}},{"rpid":3,"mid":4,"ctime":1700000000,"member":{"uname":"U3","avatar":"a3"},"content":{"message":"r3"}}],"cursor":{"is_end":true,"next":"0"}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client, _, sleeps := newClientForServer(t, srv.URL, testOptions{})

	comments, err := client.FetchVideoComments(context.Background(), 1001, &CommentFetchOptions{
		MinCount:           4,
		DisableSubComments: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 4 {
		t.Fatalf("comments=%+v", comments)
	}
	if comments[0].Rpid != 100 || !comments[0].IsTop {
		t.Fatalf("top=%+v", comments[0])
	}
	if comments[1].Rpid != 1 || comments[1].Content != "updated" || comments[1].IsTop {
		t.Fatalf("dedup r1=%+v", comments[1])
	}
	if comments[2].Rpid != 2 || comments[3].Rpid != 3 {
		t.Fatalf("order=%+v", comments)
	}
	if mainCalls.Load() != 2 {
		t.Fatalf("mainCalls=%d, want 2", mainCalls.Load())
	}
	if navCalls.Load() != 1 {
		t.Fatalf("navCalls=%d, want 1（单任务共享缓存 keys）", navCalls.Load())
	}
	got := sleeps.Calls()
	if len(got) != 1 || got[0] != 2500*time.Millisecond {
		t.Fatalf("sleeps=%v, want [2.5s]", got)
	}
}

func TestFetchVideoCommentsStopsAtMinCount(t *testing.T) {
	var mainCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/web-interface/nav":
			writeNav(w)
		case "/x/v2/reply/wbi/main":
			mainCalls.Add(1)
			writeJSON(w, `{"code":0,"data":{"replies":[{"rpid":1,"mid":1,"ctime":1700000000,"member":{"uname":"U1"},"content":{"message":"r1"}},{"rpid":2,"mid":2,"ctime":1700000000,"member":{"uname":"U2"},"content":{"message":"r2"}}],"cursor":{"is_end":false,"next":"2"}}}`)
		}
	}))
	defer srv.Close()
	client, _, sleeps := newClientForServer(t, srv.URL, testOptions{})
	comments, err := client.FetchVideoComments(context.Background(), 1001, &CommentFetchOptions{
		MinCount:           2,
		DisableSubComments: true,
	})
	if err != nil || len(comments) != 2 {
		t.Fatalf("comments=%+v err=%v", comments, err)
	}
	if mainCalls.Load() != 1 {
		t.Fatalf("达到 MinCount 后应停止翻页: calls=%d", mainCalls.Load())
	}
	if len(sleeps.Calls()) != 0 {
		t.Fatalf("不应有翻页 sleep: %v", sleeps.Calls())
	}
}

func TestFetchVideoCommentsMaxPages(t *testing.T) {
	var mainCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/web-interface/nav":
			writeNav(w)
		case "/x/v2/reply/wbi/main":
			n := int(mainCalls.Add(1))
			_ = validateWbiQuery(t, r)
			next := r.URL.Query().Get("next")
			rpid := n * 10
			writeJSON(w, `{"code":0,"data":{"replies":[{"rpid":`+strconv.Itoa(rpid)+`,"mid":1,"ctime":1700000000,"member":{"uname":"U"},"content":{"message":"`+next+`"}}],"cursor":{"is_end":false,"next":"`+strconv.Itoa(n+1)+`"}}}`)
		}
	}))
	defer srv.Close()
	client, _, sleeps := newClientForServer(t, srv.URL, testOptions{})
	comments, err := client.FetchVideoComments(context.Background(), 1001, &CommentFetchOptions{
		MinCount:           1000,
		MaxPages:           2,
		DisableSubComments: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 2 || comments[0].Rpid != 10 || comments[1].Rpid != 20 {
		t.Fatalf("comments=%+v", comments)
	}
	if mainCalls.Load() != 2 {
		t.Fatalf("MaxPages 限制失效: calls=%d", mainCalls.Load())
	}
	if got := sleeps.Calls(); len(got) != 1 || got[0] != 2500*time.Millisecond {
		t.Fatalf("sleeps=%v", got)
	}
}
