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

func TestGetVideoInfoParsingAndStatusErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/web-interface/view" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		switch {
		case q.Get("bvid") == "BV1good":
			writeJSON(w, `{"code":0,"data":{"aid":100,"bvid":"BV1good","videos":2,"tid":17,"tname":"单机","copyright":1,"pic":"cover.jpg","title":"Title","pubdate":1700000000,"ctime":1700000001,"desc":"Desc","state":0,"duration":321,"cid":555,"owner":{"mid":42,"name":"UP","face":"face.jpg"},"stat":{"view":1234,"danmaku":12,"reply":34,"favorite":5,"coin":6,"share":7,"like":89},"pages":[{"cid":555,"page":1,"from":"vupload","part":"P1","duration":100,"vid":"","weblink":"","dimension":{"width":1920,"height":1080,"rotate":0},"first_frame":"ff.jpg"},{"cid":556,"page":2,"part":"P2","duration":221}],"festival_jump_url":"https://www.bilibili.com/festival/x"}}`)
		case q.Get("aid") == "62002" || q.Get("bvid") == "BV62002":
			writeJSON(w, `{"code":62002,"message":"稿件不可见"}`)
		case q.Get("aid") == "62004":
			writeJSON(w, `{"code":62004,"message":"稿件审核中"}`)
		case q.Get("aid") == "62012":
			writeJSON(w, `{"code":62012,"message":"仅UP主可见"}`)
		case q.Get("aid") == "404":
			writeJSON(w, `{"code":-404,"message":"啥都木有"}`)
		case q.Get("aid") == "412":
			writeJSON(w, `{"code":-412,"message":"risk"}`)
		default:
			t.Errorf("unexpected query: %s", r.URL.RawQuery)
			writeJSON(w, `{"code":-400,"message":"bad"}`)
		}
	}))
	defer srv.Close()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{})

	info, err := client.GetVideoInfo(context.Background(), "BV1good")
	if err != nil {
		t.Fatal(err)
	}
	if info.Aid != 100 || info.Bvid != "BV1good" || info.Title != "Title" || info.Desc != "Desc" || info.Duration != 321 || info.Videos != 2 || info.Tname != "单机" || info.FestivalJumpURL == "" {
		t.Fatalf("info=%+v", info)
	}
	if info.Owner == nil || info.Owner.Mid != 42 || info.Stat == nil || info.Stat.View != 1234 || info.Stat.Reply != 34 {
		t.Fatalf("owner/stat=%+v %+v", info.Owner, info.Stat)
	}
	if len(info.Pages) != 2 || info.Pages[0].Cid != 555 || info.Pages[0].Dimension == nil || info.Pages[0].Dimension.Width != 1920 || info.Pages[0].FirstFrame == nil || *info.Pages[0].FirstFrame != "ff.jpg" {
		t.Fatalf("pages=%+v", info.Pages)
	}

	for _, code := range []int{62002, 62004, 62012} {
		_, err := client.GetVideoInfo(context.Background(), "av"+strconv.Itoa(code))
		var statusErr *VideoStatusError
		if !errors.As(err, &statusErr) || statusErr.Code != code || !IsVideoStatusError(err) {
			t.Fatalf("code=%d err=%v", code, err)
		}
		var apiErr *APIError
		if errors.As(err, &apiErr) {
			t.Fatalf("code=%d 不应同时为 APIError: %+v", code, apiErr)
		}
	}

	_, err = client.GetVideoInfo(context.Background(), "av404")
	if !IsAPIErrorCode(err, -404) || !strings.Contains(err.Error(), "[视频管理] 获取视频信息失败") {
		t.Fatalf("404 err=%v", err)
	}

	_, err = client.GetVideoInfo(context.Background(), "av412")
	if !IsRiskControl(err) {
		t.Fatalf("412 err=%v", err)
	}
	if !client.Breaker().Open() {
		t.Fatal("-412 应打开熔断器")
	}
}
