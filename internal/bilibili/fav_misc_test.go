package bilibili

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestGetFavResourceListRiskStopsImmediately(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusPreconditionFailed)
		writeJSON(w, `{"code":-412,"message":"risk"}`)
	}))
	defer srv.Close()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{})
	_, err := client.GetFavResourceList(context.Background(), 111, 0)
	if !IsRiskControl(err) {
		t.Fatalf("err=%v, want RiskControlError", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("412 不应忙循环重试，calls=%d", calls.Load())
	}
	if !client.Breaker().Open() {
		t.Fatal("412 后熔断器应打开")
	}
}

func TestGetFavFolderResourcesAndInfo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/x/v3/fav/folder/resources":
			checks := map[string]string{
				"media_id": "321", "pn": "3", "ps": "40", "build": "85900200",
				"c_locale": "en", "device": "phone", "disable_rcmd": "0",
				"mobi_app": "iphone", "platform": "ios", "s_locale": "en",
			}
			for k, want := range checks {
				if got := q.Get(k); got != want {
					t.Errorf("param %s=%q, want %q", k, got, want)
				}
			}
			writeJSON(w, `{"code":0,"data":{"list":[{"id":5,"title":"M","bvid":"BVM"}]}}`)
		case "/x/v3/fav/folder/info":
			if q.Get("media_id") == "999" {
				writeJSON(w, `{"code":0,"data":null}`)
				return
			}
			if q.Get("media_id") == "888" {
				writeJSON(w, `{"code":-404,"message":"not found"}`)
				return
			}
			writeJSON(w, `{"code":0,"data":{"id":321,"mid":7,"title":"Folder","cover":"c","media_count":8,"upper":{"mid":7,"name":"up","face":"f"},"intro":"hello"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client, _, _ := newClientForServer(t, srv.URL, testOptions{})
	list, err := client.GetFavFolderResources(context.Background(), 321, 3)
	if err != nil || len(list) != 1 || list[0].Title != "M" {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	info, err := client.GetFavFolderInfo(context.Background(), 321)
	if err != nil || info == nil || info.Title != "Folder" || info.MediaCount != 8 || info.Upper == nil || info.Upper.Mid != 7 {
		t.Fatalf("info=%+v err=%v", info, err)
	}
	if info, err := client.GetFavFolderInfo(context.Background(), 999); err != nil || info != nil {
		t.Fatalf("data null info=%+v err=%v", info, err)
	}
	if _, err := client.GetFavFolderInfo(context.Background(), 888); !IsAPIErrorCode(err, -404) {
		t.Fatalf("err=%v, want APIError -404", err)
	}
}
