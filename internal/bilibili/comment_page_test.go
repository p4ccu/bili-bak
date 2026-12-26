package bilibili

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestGetCommentMainPageMapping(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/web-interface/nav":
			writeNav(w)
		case "/x/v2/reply/wbi/main":
			values := validateWbiQuery(t, r)
			wants := map[string]string{
				"oid": "1001", "type": "1", "mode": "3", "ps": "20",
				"next": "0", "wts": strconv.FormatInt(testFixedTS, 10),
			}
			for k, want := range wants {
				if got := values.Get(k); got != want {
					t.Errorf("param %s=%q want %q", k, got, want)
				}
			}
			writeJSON(w, `{"code":0,"message":"0","data":{"all_count":10,"top":{"upper":{"rpid":9000,"oid":1001,"mid":11,"root":0,"parent":0,"like":99,"ctime":1700000000,"rcount":2,"member":{"uname":"TopUser","avatar":"top-avatar"},"content":{"message":"top msg","pictures":[{"img_src":"https://img/p1"},{"img_src":"https://img/p2"}],"emote":{"e1":{"url":"u1","gif_url":"g1","webp_url":"w1"},"e2":{"url":"u2","gif_url":"g2"},"e3":{"url":"u3"}}}}},"replies":[{"rpid":1,"mid":21,"root":0,"parent":0,"like":5,"ctime":1700000001,"rcount":0,"member":{"uname":"User1","avatar":"a1"},"content":{"message":"reply1"}},{"rpid":2,"oid":1001,"mid":22,"root":0,"parent":0,"like":2,"ctime":1700000002,"member":{"uname":"User2","avatar":"a2"},"content":{"message":"reply2","emote":{}}}],"cursor":{"is_end":false,"next":"2"}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{})

	page, err := client.GetCommentMainPage(context.Background(), 1001, "")
	if err != nil {
		t.Fatal(err)
	}
	if page.Cursor.IsEnd || page.Cursor.Next != "2" || page.AllCount != 10 {
		t.Fatalf("cursor=%+v allCount=%d", page.Cursor, page.AllCount)
	}
	if page.Top == nil {
		t.Fatal("缺少置顶评论")
	}
	top := page.Top
	if top.Rpid != 9000 || !top.IsTop || top.Mid != 11 || top.Uname != "TopUser" || top.Avatar != "top-avatar" || top.Content != "top msg" || top.RCount != 2 {
		t.Fatalf("top=%+v", top)
	}
	if top.Ctime != "2023-11-15 06:13:20" {
		t.Fatalf("top.Ctime=%q, want Asia/Shanghai formatted", top.Ctime)
	}
	if len(top.Pictures) != 2 || top.Pictures[0] != "https://img/p1" {
		t.Fatalf("top.Pictures=%v", top.Pictures)
	}
	if top.Emotes["e1"] != "w1" || top.Emotes["e2"] != "g2" || top.Emotes["e3"] != "u3" {
		t.Fatalf("top.Emotes=%v", top.Emotes)
	}
	if len(page.Replies) != 2 {
		t.Fatalf("replies=%+v", page.Replies)
	}
	r1 := page.Replies[0]
	if r1.Rpid != 1 || r1.Oid != 1001 || r1.IsTop || r1.Ctime != "2023-11-15 06:13:21" {
		t.Fatalf("r1=%+v", r1)
	}
	if r1.Pictures == nil || len(r1.Pictures) != 0 {
		t.Fatalf("r1.Pictures=%#v, want non-nil empty", r1.Pictures)
	}
	if r1.Emotes == nil || len(r1.Emotes) != 0 {
		t.Fatalf("r1.Emotes=%#v, want non-nil empty map", r1.Emotes)
	}
	if page.Replies[1].Oid != 1001 || page.Replies[1].Uname != "User2" {
		t.Fatalf("r2=%+v", page.Replies[1])
	}
}

func TestRawJSONToStringAndEmoteFallback(t *testing.T) {
	cases := map[string]string{
		`"abc"`: "abc",
		`123`:   "123",
		`null`:  "",
		``:      "",
	}
	for input, want := range cases {
		if got := rawJSONToString(json.RawMessage(input)); got != want {
			t.Errorf("rawJSONToString(%q)=%q, want %q", input, got, want)
		}
	}
	if got := pickEmoteURL(rawReplyEmote{URL: "u"}); got != "u" {
		t.Fatalf("pickEmoteURL url=%q", got)
	}
	if got := pickEmoteURL(rawReplyEmote{URL: "u", GifURL: "g"}); got != "g" {
		t.Fatalf("pickEmoteURL gif=%q", got)
	}
	if got := pickEmoteURL(rawReplyEmote{URL: "u", GifURL: "g", WebpURL: "w"}); got != "w" {
		t.Fatalf("pickEmoteURL webp=%q", got)
	}
}
