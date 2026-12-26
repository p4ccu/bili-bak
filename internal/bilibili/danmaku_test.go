package bilibili

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
)

func TestGetDanmakuSegmentsOrderAndHeaders(t *testing.T) {
	var navCalls, segCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/web-interface/nav":
			navCalls.Add(1)
			writeNav(w)
		case "/x/v2/dm/wbi/web/seg.so":
			segCalls.Add(1)
			values := validateWbiQuery(t, r)
			checks := map[string]string{
				"type": "1", "oid": "12345", "web_location": "1315873",
				"wts": strconv.FormatInt(testFixedTS, 10),
			}
			for k, want := range checks {
				if got := values.Get(k); got != want {
					t.Errorf("param %s=%q, want %q", k, got, want)
				}
			}
			if got := r.Header.Get("Cookie"); got != "SESSDATA=sess-secret; bili_jct=jct-secret; DedeUserID=4242" {
				t.Errorf("Cookie=%q", got)
			}
			if got := r.Header.Get("User-Agent"); got != WebUserAgent {
				t.Errorf("UA=%q", got)
			}
			if got := r.Header.Get("Referer"); got != WebReferer {
				t.Errorf("Referer=%q", got)
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			switch values.Get("segment_index") {
			case "1":
				_, _ = w.Write(makeSegReply(
					makeElem(11, 100, 1, 16777215, []byte("one"), true, true),
					makeElem(12, 200, 1, 16777215, []byte("two"), true, true),
				))
			case "2":
				_, _ = w.Write(makeSegReply(
					makeElem(13, 300, 4, 255, []byte("three"), true, true),
				))
			default:
				t.Errorf("unexpected segment_index=%q", values.Get("segment_index"))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{})

	items, err := client.GetDanmaku(context.Background(), 12345, 720)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("items=%+v", items)
	}
	wantIDs := []int64{11, 12, 13}
	for i, want := range wantIDs {
		if items[i].ID != want {
			t.Fatalf("items[%d].ID=%d, want %d", i, items[i].ID, want)
		}
	}
	if items[2].Progress != 300 || items[2].Mode != 4 || items[2].Color != 255 || items[2].Content != "three" {
		t.Fatalf("items[2]=%+v", items[2])
	}
	if navCalls.Load() != 1 || segCalls.Load() != 2 {
		t.Fatalf("navCalls=%d segCalls=%d, want 1/2", navCalls.Load(), segCalls.Load())
	}

	// duration=0 → ceil(0/360)=0，不发任何请求，返回非 nil 空切片。
	empty, err := client.GetDanmaku(context.Background(), 12345, 0)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty=%#v err=%v", empty, err)
	}
	if segCalls.Load() != 2 || navCalls.Load() != 1 {
		t.Fatalf("duration=0 不应发请求: nav=%d seg=%d", navCalls.Load(), segCalls.Load())
	}

	// duration=361 → ceil(361/360)=2 段；WBI keys 复用缓存，nav 仍只请求一次。
	if items, err := client.GetDanmaku(context.Background(), 12345, 361); err != nil || len(items) != 3 {
		t.Fatalf("361 items=%d err=%v", len(items), err)
	}
	if navCalls.Load() != 1 || segCalls.Load() != 4 {
		t.Fatalf("navCalls=%d segCalls=%d, want 1/4", navCalls.Load(), segCalls.Load())
	}
}
