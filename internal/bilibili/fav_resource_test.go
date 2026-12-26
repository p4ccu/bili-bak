package bilibili

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGetFavResourceListPaginationAndParams(t *testing.T) {
	var pages []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/v3/fav/resource/list" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		if q.Get("media_id") != "111" || q.Get("order") != "mtime" || q.Get("type") != "0" || q.Get("tid") != "0" || q.Get("platform") != "web" {
			t.Errorf("query 参数不符: %s", r.URL.RawQuery)
		}
		if !q.Has("keyword") {
			t.Errorf("应保留空 keyword 参数: %s", r.URL.RawQuery)
		}
		if q.Get("ps") != "40" {
			t.Errorf("ps=%q, want 40", q.Get("ps"))
		}
		pages = append(pages, q.Get("pn"))
		if q.Get("pn") == "1" {
			writeJSON(w, `{"code":0,"message":"0","data":{"has_more":true,"medias":[{"id":1001,"type":2,"title":"V1","cover":"c1","intro":"i1","page":2,"duration":120,"bvid":"BV1xx","pubtime":1700000000,"fav_time":1700000200,"ctime":1700000000,"upper":{"mid":9,"name":"UP"},"cnt_info":{"play":10,"danmaku":2,"like":3}}]}}`)
			return
		}
		writeJSON(w, `{"code":0,"message":"0","data":{"has_more":false,"medias":[{"id":1002,"title":"V2","bvid":"BV2xx"}]}}`)
	}))
	defer srv.Close()

	client, _, _ := newClientForServer(t, srv.URL, testOptions{})
	res, err := client.GetFavResourceList(context.Background(), 111, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Medias) != 2 || res.Medias[0].ID != 1001 || res.Medias[1].ID != 1002 {
		t.Fatalf("res=%+v", res)
	}
	if res.Medias[0].BVid != "BV1xx" || res.Medias[0].Upper == nil || res.Medias[0].Upper.Mid != 9 || res.Medias[0].CntInfo == nil || res.Medias[0].CntInfo.Play != 10 {
		t.Fatalf("media0=%+v", res.Medias[0])
	}
	if strings.Join(pages, ",") != "1,2" || res.HasMore {
		t.Fatalf("pages=%v hasMore=%v", pages, res.HasMore)
	}

	pages = nil
	one, err := client.GetFavResourceList(context.Background(), 111, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0] != "2" || len(one.Medias) != 1 || one.Medias[0].ID != 1002 {
		t.Fatalf("单页结果=%+v pages=%v", one, pages)
	}

	customSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("ps"); got != "25" {
			t.Errorf("ps=%q, want 25", got)
		}
		writeJSON(w, `{"code":0,"data":{"has_more":false,"medias":[]}}`)
	}))
	defer customSrv.Close()
	customClient, _, _ := newClientForServer(t, customSrv.URL, testOptions{favPageSize: 25})
	if _, err := customClient.GetFavResourceList(context.Background(), 222, 1); err != nil {
		t.Fatal(err)
	}
}
