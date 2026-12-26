package api

import (
	"strconv"
)

// PageLink 对应 Laravel Paginator 的 links 元素：{url, label, active}。
type PageLink struct {
	URL    *string `json:"url"`
	Label  string  `json:"label"`
	Active bool    `json:"active"`
}

// LengthAwarePaginator 精确保留 Laravel 11 LengthAwarePaginator JSON 的顶层键：
// current_page, data, first_page_url, from, last_page, last_page_url, links,
// next_page_url, path, per_page, prev_page_url, to, total。
// 注：docs/refactor 中逐项枚举的字段即以上 13 个，与 Laravel 11 toArray() 实际输出一致
// （文档标题所称“14 键”为计数误差，不臆造额外字段以免破坏分页契约）。
type LengthAwarePaginator[T any] struct {
	CurrentPage  int        `json:"current_page"`
	Data         []T        `json:"data"`
	FirstPageURL string     `json:"first_page_url"`
	From         *int       `json:"from"`
	LastPage     int        `json:"last_page"`
	LastPageURL  string     `json:"last_page_url"`
	Links        []PageLink `json:"links"`
	NextPageURL  *string    `json:"next_page_url"`
	Path         string     `json:"path"`
	PerPage      int        `json:"per_page"`
	PrevPageURL  *string    `json:"prev_page_url"`
	To           *int       `json:"to"`
	Total        int        `json:"total"`
}

// NewLengthAwarePaginator 构造分页结构；data 为 nil 时强制初始化为空切片（输出 [] 而非 null）。
func NewLengthAwarePaginator[T any](data []T, total, perPage, currentPage int, path string) LengthAwarePaginator[T] {
	if data == nil {
		data = make([]T, 0)
	}
	if perPage <= 0 {
		perPage = 1
	}
	if currentPage < 1 {
		currentPage = 1
	}
	lastPage := (total + perPage - 1) / perPage
	if lastPage < 1 {
		lastPage = 1
	}

	pageURL := func(page int) string {
		return path + "?page=" + strconv.Itoa(page)
	}

	var prevURL, nextURL *string
	if currentPage > 1 {
		u := pageURL(currentPage - 1)
		prevURL = &u
	}
	if currentPage < lastPage {
		u := pageURL(currentPage + 1)
		nextURL = &u
	}

	var from, to *int
	if total > 0 && len(data) > 0 {
		f := (currentPage-1)*perPage + 1
		t := f + len(data) - 1
		if t > total {
			t = total
		}
		from, to = &f, &t
	}

	links := make([]PageLink, 0, 8)
	links = append(links, PageLink{URL: prevURL, Label: "&laquo; Previous", Active: false})
	for _, page := range paginationPages(currentPage, lastPage) {
		if page == 0 {
			links = append(links, PageLink{URL: nil, Label: "...", Active: false})
			continue
		}
		u := pageURL(page)
		links = append(links, PageLink{URL: &u, Label: strconv.Itoa(page), Active: page == currentPage})
	}
	links = append(links, PageLink{URL: nextURL, Label: "Next &raquo;", Active: false})

	return LengthAwarePaginator[T]{
		CurrentPage:  currentPage,
		Data:         data,
		FirstPageURL: pageURL(1),
		From:         from,
		LastPage:     lastPage,
		LastPageURL:  pageURL(lastPage),
		Links:        links,
		NextPageURL:  nextURL,
		Path:         path,
		PerPage:      perPage,
		PrevPageURL:  prevURL,
		To:           to,
		Total:        total,
	}
}

// paginationPages 生成带省略号（0 表示 "..."）的页码窗口，避免大 total（如千万级评论）产生海量 links。
func paginationPages(current, last int) []int {
	if current > last {
		current = last
	}
	if current < 1 {
		current = 1
	}
	if last <= 9 {
		out := make([]int, 0, last)
		for i := 1; i <= last; i++ {
			out = append(out, i)
		}
		return out
	}
	const radius = 2
	start, end := current-radius, current+radius
	if start < 2 {
		start = 2
		end = 1 + 2*radius + 1
	}
	if end > last-1 {
		end = last - 1
		start = last - 2*radius - 1
	}
	if start < 2 {
		start = 2
	}
	if end > last-1 {
		end = last - 1
	}

	out := []int{1}
	if start > 2 {
		out = append(out, 0)
	}
	for i := start; i <= end; i++ {
		out = append(out, i)
	}
	if end < last-1 {
		out = append(out, 0)
	}
	out = append(out, last)
	return out
}
