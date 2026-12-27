package bilibili

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFlexIntUnmarshal(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    FlexInt
		wantErr bool
	}{
		{"int-zero", `0`, 0, false},
		{"int-one", `1`, 1, false},
		{"int-negative", `-1`, -1, false},
		{"int-large", `124416686`, 124416686, false},
		{"float-integral", `1.0`, 1, false},
		{"float-truncated", `1.9`, 1, false},
		{"bool-true", `true`, 1, false},
		{"bool-false", `false`, 0, false},
		{"string-int", `"12"`, 12, false},
		{"string-true", `"true"`, 1, false},
		{"string-false-upper", `"FALSE"`, 0, false},
		{"string-empty", `""`, 0, false},
		{"string-float", `"1.0"`, 1, false},
		{"null", `null`, 0, false},
		{"string-garbage", `"abc"`, 0, true},
		{"object", `{}`, 0, true},
		{"array", `[]`, 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got FlexInt = 99
			err := json.Unmarshal([]byte(tc.raw), &got)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("FlexInt(%s) 应报错，实际得 %d", tc.raw, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("FlexInt(%s) 失败: %v", tc.raw, err)
			}
			if got != tc.want {
				t.Fatalf("FlexInt(%s) = %d, want %d", tc.raw, got, tc.want)
			}
		})
	}
}

// TestFlexIntMarshalStaysInteger 确保容错解析不改变线上字段类型（仍输出 0/1 整数）。
func TestFlexIntMarshalStaysInteger(t *testing.T) {
	out, err := json.Marshal(FlexInt(1))
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "1" {
		t.Fatalf("FlexInt(1) 序列化 = %s, want 1", out)
	}
}

// TestGetUpVideosToleratesBoolState 回归生产日志：
// [UP主管理] 解析UP主视频响应失败: json: cannot unmarshal bool into Go struct field UpArchiveVideo.item.state of type int
func TestGetUpVideosToleratesBoolState(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/v2/space/archive/cursor" {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, `{"code":0,"message":"0","data":{"has_next":true,"item":[`+
			`{"aid":124416686,"bvid":"BV1a","param":"124416686","title":"T1","duration":10,"state":true,"stat":{"view":321}},`+
			`{"aid":953972086,"bvid":"BV1b","param":"953972086","title":"T2","duration":20,"state":false},`+
			`{"aid":3,"bvid":"BV1c","param":"3","title":"T3","duration":30,"state":0}`+
			`]}}`)
	}))
	defer srv.Close()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{})

	page, err := client.GetUpVideos(context.Background(), 777, 0)
	if err != nil {
		t.Fatalf("GetUpVideos 解析 bool state 失败: %v", err)
	}
	if len(page.List) != 3 {
		t.Fatalf("item 数 = %d, want 3", len(page.List))
	}
	if page.List[0].State != 1 || page.List[1].State != 0 || page.List[2].State != 0 {
		t.Fatalf("state 解析 = %d/%d/%d, want 1/0/0", page.List[0].State, page.List[1].State, page.List[2].State)
	}
	if page.List[0].Aid != 124416686 || page.List[0].Stat == nil || page.List[0].Stat.View != 321 {
		t.Fatalf("其余字段解析异常: %+v", page.List[0])
	}
	if page.LastAid == nil || *page.LastAid != 3 {
		t.Fatalf("last_aid = %v, want 3", page.LastAid)
	}
}

// TestGetVideoInfoToleratesBoolFlags 回归生产日志：
// [视频管理] 解析视频信息失败: json: cannot unmarshal bool into Go struct field VideoInfo.is_upower_exclusive of type int
func TestGetVideoInfoToleratesBoolFlags(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/web-interface/view" {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, `{"code":0,"data":{"aid":100,"bvid":"BV1bool","videos":1,"tid":17,"tname":"单机",`+
			`"title":"Title","pubdate":1700000000,"state":true,"duration":321,`+
			`"is_union_video":true,"is_upower_exclusive":true,"cid":555,`+
			`"owner":{"mid":42,"name":"UP"},"stat":{"view":1234},"pages":[{"cid":555,"page":1,"part":"P1","duration":100}]}}`)
	}))
	defer srv.Close()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{})

	info, err := client.GetVideoInfo(context.Background(), "BV1bool")
	if err != nil {
		t.Fatalf("GetVideoInfo 解析 bool 标记失败: %v", err)
	}
	if info.State != 1 || info.IsUnionVideo != 1 || info.IsUpowerExclusive != 1 {
		t.Fatalf("bool 标记解析 = state:%d union:%d upower:%d, want 1/1/1",
			info.State, info.IsUnionVideo, info.IsUpowerExclusive)
	}
	if info.Aid != 100 || len(info.Pages) != 1 || info.Pages[0].Cid != 555 {
		t.Fatalf("其余字段解析异常: %+v", info)
	}
}
