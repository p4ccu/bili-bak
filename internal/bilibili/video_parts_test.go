package bilibili

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestGetVideoPartsWBIAndFallback(t *testing.T) {
	wbiCalls := 0
	viewCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/web-interface/nav":
			writeNav(w)
		case "/x/web-interface/wbi/view":
			wbiCalls++
			values := validateWbiQuery(t, r)
			if values.Get("bvid") != "BV1abc" {
				t.Errorf("bvid=%q", values.Get("bvid"))
			}
			if values.Get("wts") != strconv.FormatInt(testFixedTS, 10) {
				t.Errorf("wts=%q", values.Get("wts"))
			}
			writeJSON(w, `{"code":0,"data":{"pages":[{"cid":11,"page":1,"from":"vupload","part":"P1","duration":60,"vid":"v","weblink":"https://www.bilibili.com/video/BV1abc?p=1","dimension":{"width":1280,"height":720,"rotate":0},"first_frame":"https://i0.hdslb.com/f.jpg"}]}}`)
		case "/x/web-interface/view":
			viewCalls++
			if r.URL.Query().Get("bvid") != "BV1abc" {
				t.Errorf("view bvid=%q", r.URL.Query().Get("bvid"))
			}
			writeJSON(w, `{"code":0,"data":{"aid":1,"pages":[{"cid":22,"page":1,"part":"Fallback","duration":10}]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{})

	parts, err := client.GetVideoParts(context.Background(), "BV1abc")
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 1 || parts[0].Cid != 11 || parts[0].Part != "P1" || parts[0].Duration != 60 || parts[0].Dimension == nil || parts[0].FirstFrame == nil {
		t.Fatalf("parts=%+v", parts)
	}
	if wbiCalls != 1 || viewCalls != 0 {
		t.Fatalf("wbiCalls=%d viewCalls=%d", wbiCalls, viewCalls)
	}

	// WBI 失败、普通 view 成功时回退。
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/web-interface/nav":
			writeNav(w)
		case "/x/web-interface/wbi/view":
			writeJSON(w, `{"code":-500,"message":"wbi err"}`)
		case "/x/web-interface/view":
			writeJSON(w, `{"code":0,"data":{"aid":1,"pages":[{"cid":22,"page":1,"part":"Fallback","duration":10}]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv2.Close()
	client2, _, _ := newClientForServer(t, srv2.URL, testOptions{})
	parts, err = client2.GetVideoParts(context.Background(), "BV1abc")
	if err != nil || len(parts) != 1 || parts[0].Cid != 22 || parts[0].Part != "Fallback" {
		t.Fatalf("fallback parts=%+v err=%v", parts, err)
	}

	// WBI 与回退均失败：返回包装后的错误。
	srv3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/web-interface/nav":
			writeNav(w)
		case "/x/web-interface/wbi/view", "/x/web-interface/view":
			writeJSON(w, `{"code":-500,"message":"err"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv3.Close()
	client3, _, _ := newClientForServer(t, srv3.URL, testOptions{})
	if _, err := client3.GetVideoParts(context.Background(), "BV1abc"); err == nil || !strings.Contains(err.Error(), "[视频分片] 获取视频分片信息失败") {
		t.Fatalf("both fail err=%v", err)
	}
}

func TestGetVideoPartFromWbiAidNormalizationAndMissingKeys(t *testing.T) {
	var gotAid string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/web-interface/nav":
			writeNav(w)
		case "/x/web-interface/wbi/view":
			values := validateWbiQuery(t, r)
			gotAid = values.Get("aid")
			writeJSON(w, `{"code":0,"data":{"pages":[]}}`)
		}
	}))
	defer srv.Close()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{})
	parts, err := client.GetVideoPartFromWbiApi(context.Background(), "av12345")
	if err != nil || len(parts) != 0 {
		t.Fatalf("parts=%+v err=%v", parts, err)
	}
	if gotAid != "12345" {
		t.Fatalf("aid=%q", gotAid)
	}

	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"code":0,"data":{"isLogin":true,"mid":1,"wbi_img":null}}`)
	}))
	defer badSrv.Close()
	badClient, _, _ := newClientForServer(t, badSrv.URL, testOptions{})
	if _, err := badClient.GetVideoPartFromWbiApi(context.Background(), "BV1"); !errors.Is(err, ErrWBIKeysUnavailable) {
		t.Fatalf("err=%v, want ErrWBIKeysUnavailable", err)
	}
}
