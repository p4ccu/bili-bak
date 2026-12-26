package bilibili

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestGetCreatedFavListsPagination(t *testing.T) {
	var pns []string
	var upMids []string
	var pageSizes []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/v3/fav/folder/created/list" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		pns = append(pns, q.Get("pn"))
		upMids = append(upMids, q.Get("up_mid"))
		pageSizes = append(pageSizes, q.Get("ps"))
		if q.Get("up_mid") != "4242" {
			t.Errorf("up_mid=%q", q.Get("up_mid"))
		}
		if !strings.Contains(r.Header.Get("Cookie"), "DedeUserID=4242") {
			t.Errorf("Cookie 缺失: %q", r.Header.Get("Cookie"))
		}
		if q.Get("pn") == "1" {
			writeJSON(w, `{"code":0,"message":"0","data":{"count":2,"has_more":true,"list":[{"id":11,"fid":11,"mid":4242,"attr":0,"title":"Fav One","cover":"https://i0.hdslb.com/bfs/archive/a.jpg","media_count":3,"ctime":1700000000,"mtime":1700000100,"state":0,"upper":{"mid":4242,"name":"up","face":"f"}}]}}`)
			return
		}
		writeJSON(w, `{"code":0,"message":"0","data":{"count":2,"has_more":false,"list":[{"id":22,"title":"Fav Two","cover":"c2","media_count":0,"ctime":1,"mtime":2}]}}`)
	}))
	defer srv.Close()

	client, _, _ := newClientForServer(t, srv.URL, testOptions{})
	lists, err := client.GetCreatedFavLists(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(lists) != 2 {
		t.Fatalf("lists=%+v", lists)
	}
	if lists[0].ID != 11 || lists[0].Title != "Fav One" || lists[0].MediaCount != 3 || lists[0].Upper == nil || lists[0].Upper.Name != "up" {
		t.Fatalf("first=%+v", lists[0])
	}
	if lists[1].ID != 22 || lists[1].Title != "Fav Two" {
		t.Fatalf("second=%+v", lists[1])
	}
	if strings.Join(pns, ",") != "1,2" || strings.Join(upMids, ",") != "4242,4242" || strings.Join(pageSizes, ",") != "20,20" {
		t.Fatalf("pns=%v up_mids=%v ps=%v", pns, upMids, pageSizes)
	}
}

func TestGetCreatedFavListsEdgeCases(t *testing.T) {
	t.Run("missing DedeUserID", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			writeJSON(w, `{"code":0,"data":[]}`)
		}))
		defer srv.Close()
		cookie := "# Netscape HTTP Cookie File\n127.0.0.1\tFALSE\t/\tFALSE\t0\tSESSDATA\tx\n"
		client, _, _ := newClientForServer(t, srv.URL, testOptions{cookieProvider: StaticCookieProvider(cookie)})
		_, err := client.GetCreatedFavLists(context.Background())
		if !errors.Is(err, ErrMissingDedeUserID) {
			t.Fatalf("err=%v, want ErrMissingDedeUserID", err)
		}
		if calls.Load() != 0 {
			t.Fatalf("缺 DedeUserID 不应请求上游: %d", calls.Load())
		}
	})

	t.Run("data null logs invalid cookie", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, `{"code":0,"message":"0","data":null}`)
		}))
		defer srv.Close()
		var buf bytes.Buffer
		client, _, _ := newClientForServer(t, srv.URL, testOptions{logger: bufferLogger(&buf)})
		lists, err := client.GetCreatedFavLists(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if lists == nil || len(lists) != 0 {
			t.Fatalf("lists=%#v, want non-nil empty", lists)
		}
		if !strings.Contains(buf.String(), "访问收藏夹列表 API 时 Cookie 无效") {
			t.Fatalf("缺少告警日志: %s", buf.String())
		}
	})

	t.Run("api code error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, `{"code":-101,"message":"未登录"}`)
		}))
		defer srv.Close()
		client, _, _ := newClientForServer(t, srv.URL, testOptions{})
		_, err := client.GetCreatedFavLists(context.Background())
		if !IsCookieExpired(err) {
			t.Fatalf("err=%v, want -101", err)
		}
	})
}
