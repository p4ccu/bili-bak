package api

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"
)

var paginatorExpectedKeys = []string{
	"current_page", "data", "first_page_url", "from", "last_page", "last_page_url",
	"links", "next_page_url", "path", "per_page", "prev_page_url", "to", "total",
}

// Laravel 11 LengthAwarePaginator::toArray() 顶层字段（docs §1.5 逐项枚举的 13 个键）。
func TestPaginatorExactKeysAndNonNilSlices(t *testing.T) {
	if len(paginatorExpectedKeys) != 13 {
		t.Fatalf("期望键数 = %d, want 13", len(paginatorExpectedKeys))
	}
	p := NewLengthAwarePaginator[int](nil, 0, 20, 1, "/api/videos/1/comments")
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	sort.Strings(paginatorExpectedKeys)
	if strings.Join(keys, ",") != strings.Join(paginatorExpectedKeys, ",") {
		t.Errorf("分页键集合 = %v\nwant %v", keys, paginatorExpectedKeys)
	}
	if string(m["data"]) != "[]" {
		t.Errorf("空 data 必须为 [] 而不是 null: %s", m["data"])
	}
	if string(m["links"]) == "null" {
		t.Errorf("links 不应为 null: %s", m["links"])
	}
	// total=0 时 from/to 为 null
	if string(m["from"]) != "null" || string(m["to"]) != "null" {
		t.Errorf("total=0 时 from/to 应为 null: %s/%s", m["from"], m["to"])
	}
	if p.LastPage != 1 || p.CurrentPage != 1 || p.PerPage != 20 {
		t.Errorf("空结果分页字段 = %+v", p)
	}
}

func TestPaginatorFieldValuesAndLinks(t *testing.T) {
	items := make([]int, 20)
	for i := range items {
		items[i] = i + 1
	}
	p := NewLengthAwarePaginator(items, 45, 20, 2, "/api/videos/1/comments")

	if p.CurrentPage != 2 || p.LastPage != 3 || p.Total != 45 || p.PerPage != 20 {
		t.Fatalf("分页基础字段 = %+v", p)
	}
	if p.From == nil || *p.From != 21 || p.To == nil || *p.To != 40 {
		t.Errorf("from/to = %v/%v, want 21/40", p.From, p.To)
	}
	if p.FirstPageURL != "/api/videos/1/comments?page=1" || p.LastPageURL != "/api/videos/1/comments?page=3" {
		t.Errorf("first/last URL = %s / %s", p.FirstPageURL, p.LastPageURL)
	}
	if p.PrevPageURL == nil || *p.PrevPageURL != "/api/videos/1/comments?page=1" {
		t.Errorf("prev_page_url = %v", p.PrevPageURL)
	}
	if p.NextPageURL == nil || *p.NextPageURL != "/api/videos/1/comments?page=3" {
		t.Errorf("next_page_url = %v", p.NextPageURL)
	}
	if len(p.Links) < 5 {
		t.Fatalf("links 长度 = %d", len(p.Links))
	}
	if p.Links[0].Label != "&laquo; Previous" || p.Links[0].Active || p.Links[0].URL == nil {
		t.Errorf("首个 link = %+v", p.Links[0])
	}
	last := p.Links[len(p.Links)-1]
	if last.Label != "Next &raquo;" || last.Active || last.URL == nil {
		t.Errorf("末个 link = %+v", last)
	}
	activeCount := 0
	for _, l := range p.Links {
		if l.Active {
			activeCount++
			if l.Label != "2" {
				t.Errorf("激活 link = %+v, want page 2", l)
			}
		}
	}
	if activeCount != 1 {
		t.Errorf("active link 数量 = %d, want 1", activeCount)
	}

	// 首页：prev 为 null
	first := NewLengthAwarePaginator(items, 45, 20, 1, "/p")
	if first.PrevPageURL != nil || first.From == nil || *first.From != 1 || first.To == nil || *first.To != 20 {
		t.Errorf("首页分页 = %+v", first)
	}
	// 末页：next 为 null
	lastPage := NewLengthAwarePaginator(items[:5], 45, 20, 3, "/p")
	if lastPage.NextPageURL != nil || lastPage.From == nil || *lastPage.From != 41 || lastPage.To == nil || *lastPage.To != 45 {
		t.Errorf("末页分页 = %+v", lastPage)
	}
}

func TestPaginatorLinksBoundedForHugeTotals(t *testing.T) {
	p := NewLengthAwarePaginator[int](make([]int, 20), 9_400_000, 20, 235_000, "/api/x")
	if p.LastPage != 470_000 {
		t.Fatalf("last_page = %d, want 470000", p.LastPage)
	}
	if len(p.Links) > 20 {
		t.Errorf("大 total 时 links 应保持有界（当前 %d）", len(p.Links))
	}
	hasFirst, hasLast, hasEllipsis := false, false, false
	for _, l := range p.Links {
		switch l.Label {
		case "1":
			hasFirst = true
		case "470000":
			hasLast = true
		case "...":
			hasEllipsis = true
			if l.URL != nil || l.Active {
				t.Errorf("省略号 link 应为 url=null active=false: %+v", l)
			}
		}
	}
	if !hasFirst || !hasLast || !hasEllipsis {
		t.Errorf("links 缺页码/省略号: first=%v last=%v ellipsis=%v links=%+v", hasFirst, hasLast, hasEllipsis, p.Links)
	}
}
