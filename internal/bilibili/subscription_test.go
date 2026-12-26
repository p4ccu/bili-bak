package bilibili

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestGetSeasonsListParamsAndParse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/polymer/web-space/seasons_archives_list" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		checks := map[string]string{
			"mid": "777", "season_id": "555", "sort_reverse": "false",
			"page_size": "30", "page_num": "2",
		}
		for k, want := range checks {
			if got := q.Get(k); got != want {
				t.Errorf("param %s=%q want %q", k, got, want)
			}
		}
		writeJSON(w, `{"code":0,"message":"0","data":{"aids":[1,2],"archives":[{"aid":1,"bvid":"BV1","title":"A1","pic":"p1","duration":100,"pubdate":1700000000,"ctime":1700000001,"state":0,"stat":{"view":10}},{"aid":2,"bvid":"BV2","title":"A2","duration":200}],"meta":{"category":1,"cover":"cover","description":"desc","mid":777,"name":"Season","ptime":1700000000,"season_id":555,"total":2},"page":{"page_num":2,"page_size":30,"total":2}}}`)
	}))
	defer srv.Close()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{})
	page, err := client.GetSeasonsList(context.Background(), 777, 555, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Aids) != 2 || len(page.Archives) != 2 || page.Archives[0].BVid != "BV1" || page.Archives[0].Stat == nil || page.Archives[0].Stat.View != 10 {
		t.Fatalf("page=%+v", page)
	}
	if page.Meta == nil || page.Meta.Name != "Season" || page.Meta.Total != 2 || page.Page == nil || page.Page.PageNum != 2 {
		t.Fatalf("meta/page=%+v %+v", page.Meta, page.Page)
	}
}

func TestGetSeriesMetaAndList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/x/series/series":
			if q.Get("series_id") != "999" {
				t.Errorf("series_id=%q", q.Get("series_id"))
			}
			writeJSON(w, `{"code":0,"data":{"series":{"id":999,"series_id":999,"mid":777,"name":"SeriesName","title":"SeriesTitle","description":"SeriesDesc","cover":"seriesCover","total":42,"last_updated":1700000000},"archives":[{"aid":3,"bvid":"BV3","title":"S1"}],"page":{"page_num":1,"page_size":30,"total":1}}}`)
		case "/x/series/archives":
			checks := map[string]string{
				"mid": "777", "series_id": "999", "only_normal": "true",
				"sort": "desc", "ps": "30", "pn": "1",
			}
			for k, want := range checks {
				if got := q.Get(k); got != want {
					t.Errorf("param %s=%q want %q", k, got, want)
				}
			}
			writeJSON(w, `{"code":0,"data":{"archives":[{"aid":4,"bvid":"BV4","title":"S2","pic":"p2"}],"page":{"page_num":1,"page_size":30,"total":1}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{})

	meta, err := client.GetSeriesMeta(context.Background(), 999)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Series == nil || meta.Series.ID != 999 || meta.Name != "SeriesName" || meta.Title != "SeriesTitle" || meta.Description != "SeriesDesc" || meta.Cover != "seriesCover" || meta.Total != 42 {
		t.Fatalf("meta=%+v series=%+v", meta, meta.Series)
	}
	if len(meta.Archives) != 1 || meta.Archives[0].Aid != 3 {
		t.Fatalf("meta archives=%+v", meta.Archives)
	}

	page, err := client.GetSeriesList(context.Background(), 777, 999, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Archives) != 1 || page.Archives[0].BVid != "BV4" || page.Page == nil || page.Page.Total != 1 {
		t.Fatalf("page=%+v", page)
	}
}

func TestSubscriptionErrorsPreserveTypedChain(t *testing.T) {
	var mode atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 0:
			writeJSON(w, `{"code":-404,"message":"not found"}`)
		case 1:
			writeJSON(w, `{"code":0,"data":null}`)
		default:
			writeJSON(w, `{"code":-412,"message":"risk"}`)
		}
	}))
	defer srv.Close()
	client, _, _ := newClientForServer(t, srv.URL, testOptions{})

	_, err := client.GetSeasonsList(context.Background(), 1, 2, 1)
	if err == nil || !strings.Contains(err.Error(), "get seasons list failed") || !IsAPIErrorCode(err, -404) {
		t.Fatalf("seasons err=%v", err)
	}
	_, err = client.GetSeriesMeta(context.Background(), 2)
	if err == nil || !strings.Contains(err.Error(), "get series meta failed") || !IsAPIErrorCode(err, -404) {
		t.Fatalf("series meta err=%v", err)
	}
	_, err = client.GetSeriesList(context.Background(), 1, 2, 1)
	if err == nil || !strings.Contains(err.Error(), "get series list failed") || !IsAPIErrorCode(err, -404) {
		t.Fatalf("series list err=%v", err)
	}

	mode.Store(1)
	if _, err := client.GetSeasonsList(context.Background(), 1, 2, 1); !errors.Is(err, ErrInvalidResponse) {
		t.Fatalf("null data err=%v, want ErrInvalidResponse", err)
	}
	if _, err := client.GetSeriesMeta(context.Background(), 2); !errors.Is(err, ErrInvalidResponse) {
		t.Fatalf("null meta err=%v, want ErrInvalidResponse", err)
	}
	if _, err := client.GetSeriesList(context.Background(), 1, 2, 1); !errors.Is(err, ErrInvalidResponse) {
		t.Fatalf("null list err=%v, want ErrInvalidResponse", err)
	}

	mode.Store(2)
	if _, err := client.GetSeasonsList(context.Background(), 1, 2, 1); !IsRiskControl(err) {
		t.Fatalf("risk err=%v", err)
	}
	if !client.Breaker().Open() {
		t.Fatal("412 应打开熔断器")
	}
}
