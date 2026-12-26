package bilibili

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGetVideoTagsRefererAndErrors(t *testing.T) {
	var seenReferer string
	mode := "ok"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/web-interface/view/detail/tag" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("bvid") != "BV1tags" {
			t.Errorf("bvid=%q", r.URL.Query().Get("bvid"))
		}
		seenReferer = r.Header.Get("Referer")
		switch mode {
		case "null":
			writeJSON(w, `{"code":0,"data":null}`)
		case "object":
			writeJSON(w, `{"code":0,"data":{"foo":1}}`)
		case "error":
			writeJSON(w, `{"code":-404,"message":"nope"}`)
		default:
			writeJSON(w, `{"code":0,"data":[{"tag_id":7,"tag_name":"TagA","cover":"c","content":"x","short_content":"xs","type":0,"state":0,"ctime":1700000000}]}`)
		}
	}))
	defer srv.Close()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{})

	tags, err := client.GetVideoTags(context.Background(), "BV1tags")
	if err != nil || len(tags) != 1 || tags[0].TagID != 7 || tags[0].TagName != "TagA" {
		t.Fatalf("tags=%+v err=%v", tags, err)
	}
	if seenReferer != "https://www.bilibili.com/video/BV1tags" {
		t.Fatalf("Referer=%q", seenReferer)
	}

	mode = "null"
	tags, err = client.GetVideoTags(context.Background(), "BV1tags")
	if err != nil || tags == nil || len(tags) != 0 {
		t.Fatalf("null tags=%#v err=%v", tags, err)
	}
	mode = "object"
	tags, err = client.GetVideoTags(context.Background(), "BV1tags")
	if err != nil || tags == nil || len(tags) != 0 {
		t.Fatalf("non-array tags=%#v err=%v", tags, err)
	}
	mode = "error"
	if _, err := client.GetVideoTags(context.Background(), "BV1tags"); !IsAPIErrorCode(err, -404) {
		t.Fatalf("err=%v, want APIError -404", err)
	}
}

func TestGetAudioInfoAndUpperCard(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/audio/music-service-c/web/song/info":
			if q.Get("sid") == "999" {
				writeJSON(w, `{"code":-404,"message":"not found"}`)
				return
			}
			if q.Get("sid") != "888" {
				t.Errorf("sid=%q", q.Get("sid"))
			}
			writeJSON(w, `{"code":0,"data":{"sid":888,"id":888,"title":"Song","cover":"c","author":"A","duration":245,"type":1,"state":0,"ctime":1700000000,"ptime":1700000001,"schema":"orig"}}`)
		case "/x/web-interface/card":
			switch q.Get("mid") {
			case "999":
				writeJSON(w, `{"code":-404,"message":"no card"}`)
			case "777":
				writeJSON(w, `{"code":0,"data":{}}`)
			default:
				if q.Get("mid") != "42" {
					t.Errorf("mid=%q", q.Get("mid"))
				}
				writeJSON(w, `{"code":0,"data":{"card":{"mid":42,"name":"UP","face":"f","fans":100,"attention":7,"sign":"hello","sex":"保密","rank":3,"spacesta":0,"archive_count":5,"like_num":6,"level_info":{"current_level":6,"current_min":0,"current_exp":1,"next_exp":2},"official_verify":{"type":0,"desc":"none"}}}}`)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{})

	audio, err := client.GetAudioInfo(context.Background(), 888)
	if err != nil || audio.SID != 888 || audio.Title != "Song" || audio.Duration != 245 || audio.Author != "A" {
		t.Fatalf("audio=%+v err=%v", audio, err)
	}
	if _, err := client.GetAudioInfo(context.Background(), 999); !IsAPIErrorCode(err, -404) || !strings.Contains(err.Error(), "[音频管理] 获取音频信息失败") {
		t.Fatalf("audio err=%v", err)
	}

	card, err := client.GetUpperCard(context.Background(), 42)
	if err != nil || card == nil || card.Mid != 42 || card.Name != "UP" || card.Fans != 100 || card.Sign != "hello" || card.LevelInfo == nil || card.LevelInfo.CurrentLevel != 6 || card.OfficialVerify == nil {
		t.Fatalf("card=%+v err=%v", card, err)
	}
	if card, err := client.GetUpperCard(context.Background(), 777); err != nil || card != nil {
		t.Fatalf("missing card=%+v err=%v", card, err)
	}
	if _, err := client.GetUpperCard(context.Background(), 999); !IsAPIErrorCode(err, -404) || !strings.Contains(err.Error(), "[UP主管理] 获取UP主卡片失败") {
		t.Fatalf("card err=%v", err)
	}
}

func TestNormalizeVideoID(t *testing.T) {
	cases := []struct {
		in       string
		wantBvid string
		wantAid  string
	}{
		{"BV1abcXYZ", "BV1abcXYZ", ""},
		{"bv1abc", "bv1abc", ""},
		{"av12345", "", "12345"},
		{"AV12345", "", "12345"},
		{"12345", "", "12345"},
		{" av987 ", "", "987"},
		{"", "", ""},
	}
	for _, tc := range cases {
		bvid, aid := normalizeVideoID(tc.in)
		if bvid != tc.wantBvid || aid != tc.wantAid {
			t.Errorf("normalizeVideoID(%q)=(%q,%q), want (%q,%q)", tc.in, bvid, aid, tc.wantBvid, tc.wantAid)
		}
	}
}
