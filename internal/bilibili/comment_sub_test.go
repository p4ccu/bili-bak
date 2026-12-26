package bilibili

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestFetchVideoCommentsSubCommentsAndSilentErrors(t *testing.T) {
	var subCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/web-interface/nav":
			writeNav(w)
		case "/x/v2/reply/wbi/main":
			validateWbiQuery(t, r)
			writeJSON(w, `{"code":0,"data":{"top":{"upper":{"rpid":100,"oid":1001,"mid":1,"ctime":1700000000,"rcount":1,"member":{"uname":"Top"},"content":{"message":"top"}}},"replies":[{"rpid":1,"mid":2,"ctime":1700000000,"rcount":25,"member":{"uname":"U1"},"content":{"message":"r1"}},{"rpid":2,"mid":3,"ctime":1700000000,"rcount":5,"member":{"uname":"U2"},"content":{"message":"r2"}}],"cursor":{"is_end":true,"next":"0"}}}`)
		case "/x/v2/reply/reply":
			subCalls.Add(1)
			q := r.URL.Query()
			if q.Get("oid") != "1001" || q.Get("type") != "1" || q.Get("ps") != "20" {
				t.Errorf("sub query 不符: %s", r.URL.RawQuery)
			}
			root := q.Get("root")
			page := q.Get("pn")
			switch root {
			case "100":
				writeJSON(w, `{"code":0,"data":{"page":{"count":1},"replies":[{"rpid":101,"mid":9,"parent":1234,"ctime":1700000000,"member":{"uname":"SubTop"},"content":{"message":"sub of top"}}]}}`)
			case "1":
				if page == "1" {
					writeJSON(w, `{"code":0,"data":{"page":{"count":25},"replies":[{"rpid":11,"mid":9,"parent":1,"ctime":1700000000,"member":{"uname":"Sub1"},"content":{"message":"sub 11"}}]}}`)
					return
				}
				writeJSON(w, `{"code":0,"data":{"page":{"count":25},"replies":[{"rpid":12,"mid":9,"parent":1,"ctime":1700000000,"member":{"uname":"Sub2"},"content":{"message":"sub 12"}}]}}`)
			case "2":
				// 楼中楼异常应静默 break，不影响整体结果。
				writeJSON(w, `{"code":-500,"message":"sub failed"}`)
			default:
				t.Errorf("unexpected root=%q", root)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client, _, sleeps := newClientForServer(t, srv.URL, testOptions{})

	comments, err := client.FetchVideoComments(context.Background(), 1001, &CommentFetchOptions{MinCount: 100})
	if err != nil {
		t.Fatalf("楼中楼失败不应向上报错: %v", err)
	}
	if len(comments) != 6 {
		t.Fatalf("comments len=%d: %s", len(comments), debugCommentList(comments))
	}
	wantOrder := []int64{100, 101, 1, 11, 12, 2}
	for i, want := range wantOrder {
		if comments[i].Rpid != want {
			t.Fatalf("order[%d]=%d, want %d; all=%s", i, comments[i].Rpid, want, debugCommentList(comments))
		}
	}
	if comments[0].IsTop != true || comments[0].Root != 0 {
		t.Fatalf("top=%+v", comments[0])
	}
	for _, c := range comments[1:] {
		if c.IsTop {
			t.Fatalf("子评论/普通评论不应置顶: %+v", c)
		}
	}
	if comments[1].Root != 100 || comments[3].Root != 1 || comments[4].Root != 1 {
		t.Fatalf("子评论 root 应强制为父 rpid: %+v", comments)
	}
	if comments[1].Parent != 1234 {
		t.Fatalf("子评论 parent 应保留上游值: %+v", comments[1])
	}
	if comments[3].Parent != 1 {
		t.Fatalf("sub11 parent=%d", comments[3].Parent)
	}
	// 4 次 sleep：top sub p1 + r1 sub p1 + r1 sub p2 + r2 sub p1（失败前仍等待）均为 1.5s。
	got := sleeps.Calls()
	if len(got) != 4 {
		t.Fatalf("sleeps=%v, want 4 entries", got)
	}
	for i, d := range got {
		if d != 1500*time.Millisecond {
			t.Fatalf("sleeps[%d]=%v, want 1.5s", i, d)
		}
	}
	if subCalls.Load() != 4 {
		t.Fatalf("subCalls=%d, want 4", subCalls.Load())
	}
}

func TestGetSubCommentsPageRootOverride(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/v2/reply/reply" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		if q.Get("root") != "777" || q.Get("pn") != "2" || q.Get("ps") != "20" || q.Get("type") != "1" {
			t.Errorf("query=%s", r.URL.RawQuery)
		}
		writeJSON(w, `{"code":0,"data":{"page":{"count":2},"replies":[{"rpid":5,"root":0,"parent":777,"ctime":1700000000,"member":{"uname":"S"},"content":{"message":"m"}}]}}`)
	}))
	defer srv.Close()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{})
	page, err := client.GetSubCommentsPage(context.Background(), 1001, 777, 2)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || page.Page != 2 || len(page.Replies) != 1 {
		t.Fatalf("page=%+v", page)
	}
	if page.Replies[0].Root != 777 || page.Replies[0].Parent != 777 || page.Replies[0].Oid != 1001 {
		t.Fatalf("reply=%+v", page.Replies[0])
	}
}

func debugCommentList(comments []Comment) string {
	out := ""
	for _, c := range comments {
		out += fmt.Sprintf("{rpid:%d root:%d parent:%d top:%v} ", c.Rpid, c.Root, c.Parent, c.IsTop)
	}
	return out
}
