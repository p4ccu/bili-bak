package bilibili

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestGetUpVideosAppSignatureAndHeaders(t *testing.T) {
	var mu sync.Mutex
	var rawQueries []string
	var headers []http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/v2/space/archive/cursor" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		rawQueries = append(rawQueries, r.URL.RawQuery)
		headers = append(headers, r.Header.Clone())
		mu.Unlock()
		q := r.URL.Query()
		if q.Get("aid") == "" {
			writeJSON(w, `{"code":0,"message":"0","data":{"has_next":true,"item":[{"aid":1,"bvid":"BV1","param":"12345","title":"T1","duration":10},{"aid":2,"bvid":"BV2","param":"67890","title":"T2","duration":20}]}}`)
			return
		}
		writeJSON(w, `{"code":0,"message":"0","data":{"has_next":false,"item":[]}}`)
	}))
	defer srv.Close()

	zeroReader := bytes.NewReader(make([]byte, 128))
	client, _, _ := newClientForServer(t, srv.URL, testOptions{randReader: zeroReader})

	page, err := client.GetUpVideos(context.Background(), 777, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !page.HasNext || len(page.List) != 2 || page.List[0].Param != "12345" || page.LastAid == nil || *page.LastAid != 67890 {
		t.Fatalf("page=%+v lastAid=%v", page, page.LastAid)
	}

	page2, err := client.GetUpVideos(context.Background(), 777, 67890)
	if err != nil {
		t.Fatal(err)
	}
	if page2.HasNext || len(page2.List) != 0 || page2.LastAid != nil {
		t.Fatalf("page2=%+v lastAid=%v", page2, page2.LastAid)
	}

	wantFirst := AppSignedQuery(map[string]string{
		"vmid": "777", "order": "pubdate", "ps": "20", "ts": strconv.FormatInt(testFixedTS, 10),
	}, DefaultAppKey, DefaultAppSecret)
	wantSecond := AppSignedQuery(map[string]string{
		"vmid": "777", "order": "pubdate", "ps": "20", "ts": strconv.FormatInt(testFixedTS, 10), "aid": "67890",
	}, DefaultAppKey, DefaultAppSecret)
	mu.Lock()
	defer mu.Unlock()
	if len(rawQueries) != 2 || rawQueries[0] != wantFirst || rawQueries[1] != wantSecond {
		t.Fatalf("raw queries:\n got=%v\nwant=[%s %s]", rawQueries, wantFirst, wantSecond)
	}
	h := headers[0]
	if h.Get("Cookie") != "" {
		t.Fatalf("APP 请求不应携带 Cookie: %q", h.Get("Cookie"))
	}
	checks := map[string]string{
		"User-Agent": AppUserAgent,
		"Buvid":      "XY" + strings.Repeat("0", 32),
		"Display-ID": "MAC-" + strings.Repeat("0", 12),
		"Device-ID":  strings.Repeat("0", 40),
		"Channel":    "AppStore",
		"App-Key":    "iphone",
		"Env":        "prod",
	}
	for k, want := range checks {
		if got := h.Get(k); got != want {
			t.Errorf("header %s=%q, want %q", k, got, want)
		}
	}
}

func TestGetUpVideosRandomHeadersAndErrors(t *testing.T) {
	var mu sync.Mutex
	var buvids []string
	var deviceIDs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		buvids = append(buvids, r.Header.Get("Buvid"))
		deviceIDs = append(deviceIDs, r.Header.Get("Device-ID"))
		mu.Unlock()
		if r.URL.Query().Get("vmid") == "404" {
			writeJSON(w, `{"code":-404,"message":"啥都木有"}`)
			return
		}
		writeJSON(w, `{"code":0,"data":{"has_next":false,"item":null}}`)
	}))
	defer srv.Close()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{})
	if _, err := client.GetUpVideos(context.Background(), 1, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := client.GetUpVideos(context.Background(), 2, 0); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	gotBuvids := append([]string(nil), buvids...)
	gotDeviceIDs := append([]string(nil), deviceIDs...)
	mu.Unlock()
	if len(gotBuvids) != 2 || len(gotDeviceIDs) != 2 {
		t.Fatalf("requests=%d", len(gotBuvids))
	}
	if gotBuvids[0] == gotBuvids[1] || gotDeviceIDs[0] == gotDeviceIDs[1] {
		t.Fatalf("随机设备头应每次不同: %v %v", gotBuvids, gotDeviceIDs)
	}
	if !strings.HasPrefix(gotBuvids[0], "XY") || len(gotBuvids[0]) != 34 {
		t.Fatalf("Buvid=%q", gotBuvids[0])
	}
	if len(gotDeviceIDs[0]) != 40 {
		t.Fatalf("Device-ID=%q", gotDeviceIDs[0])
	}

	_, err := client.GetUpVideos(context.Background(), 404, 0)
	if err == nil || !strings.Contains(err.Error(), "[UP主管理] 获取UP主视频失败") {
		t.Fatalf("err=%v", err)
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != -404 {
		t.Fatalf("err chain 丢失 APIError: %v", err)
	}
}
