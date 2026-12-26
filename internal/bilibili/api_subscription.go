package bilibili

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

const (
	seasonsPageSize  = 30
	seriesPageSize   = 30
	upVideosPageSize = 20
)

// GetSeasonsList 获取 UP 主合集（seasons）分页内容。
// 对应 GET /x/polymer/web-space/seasons_archives_list；失败时返回包含
// "get seasons list failed" 前缀的 typed error 链。
func (c *Client) GetSeasonsList(ctx context.Context, mid, seasonID int64, page int) (*SeasonsArchivesPage, error) {
	if page < 1 {
		page = 1
	}
	query := encodeQuery(map[string]string{
		"mid":          strconv.FormatInt(mid, 10),
		"season_id":    strconv.FormatInt(seasonID, 10),
		"sort_reverse": "false",
		"page_size":    strconv.Itoa(seasonsPageSize),
		"page_num":     strconv.Itoa(page),
	})
	data, err := c.doJSON(ctx, requestSpec{
		host:  c.cfg.APIHost,
		path:  "/x/polymer/web-space/seasons_archives_list",
		query: query,
		auth:  authWeb,
	})
	if err != nil {
		return nil, fmt.Errorf("get seasons list failed: %w", err)
	}
	if isJSONNull(data) {
		return nil, fmt.Errorf("get seasons list failed: %w", ErrInvalidResponse)
	}
	var result SeasonsArchivesPage
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("get seasons list failed: %w", err)
	}
	if result.Archives == nil {
		result.Archives = make([]ArchiveVideo, 0)
	}
	if result.Aids == nil {
		result.Aids = make([]int64, 0)
	}
	return &result, nil
}

// GetSeriesMeta 获取系列（series）元数据（GET /x/series/series）。
func (c *Client) GetSeriesMeta(ctx context.Context, seriesID int64) (*SeriesMeta, error) {
	data, err := c.doJSON(ctx, requestSpec{
		host:  c.cfg.APIHost,
		path:  "/x/series/series",
		query: encodeQuery(map[string]string{"series_id": strconv.FormatInt(seriesID, 10)}),
		auth:  authWeb,
	})
	if err != nil {
		return nil, fmt.Errorf("get series meta failed: %w", err)
	}
	if isJSONNull(data) {
		return nil, fmt.Errorf("get series meta failed: %w", ErrInvalidResponse)
	}
	var meta SeriesMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, fmt.Errorf("get series meta failed: %w", err)
	}
	if meta.Archives == nil {
		meta.Archives = make([]ArchiveVideo, 0)
	}
	if meta.Series != nil && meta.Name == "" {
		meta.Name = meta.Series.Name
		meta.Title = meta.Series.Title
		meta.Description = meta.Series.Description
		meta.Cover = meta.Series.Cover
		meta.Total = meta.Series.Total
	}
	return &meta, nil
}

// GetSeriesList 获取系列（series）分页投稿（GET /x/series/archives）。
func (c *Client) GetSeriesList(ctx context.Context, mid, seriesID int64, page int) (*SeriesArchivesPage, error) {
	if page < 1 {
		page = 1
	}
	query := encodeQuery(map[string]string{
		"mid":         strconv.FormatInt(mid, 10),
		"series_id":   strconv.FormatInt(seriesID, 10),
		"only_normal": "true",
		"sort":        "desc",
		"ps":          strconv.Itoa(seriesPageSize),
		"pn":          strconv.Itoa(page),
	})
	data, err := c.doJSON(ctx, requestSpec{
		host:  c.cfg.APIHost,
		path:  "/x/series/archives",
		query: query,
		auth:  authWeb,
	})
	if err != nil {
		return nil, fmt.Errorf("get series list failed: %w", err)
	}
	if isJSONNull(data) {
		return nil, fmt.Errorf("get series list failed: %w", ErrInvalidResponse)
	}
	var result SeriesArchivesPage
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("get series list failed: %w", err)
	}
	if result.Archives == nil {
		result.Archives = make([]ArchiveVideo, 0)
	}
	return &result, nil
}

// GetUpVideos 通过 APP 空间投稿 cursor 接口获取 UP 主视频列表。
// 使用 APP 签名（appkey+ksort+md5(query+appSecret)）与随机设备头，不携带 Cookie。
// 返回值 last_aid 取最后一个 item.param 的整数值；无 item 时为 nil。
func (c *Client) GetUpVideos(ctx context.Context, mid, offsetAid int64) (*UpVideoCursorPage, error) {
	params := map[string]string{
		"vmid":  strconv.FormatInt(mid, 10),
		"order": "pubdate",
		"ps":    strconv.Itoa(upVideosPageSize),
		"ts":    strconv.FormatInt(c.nowTime().Unix(), 10),
	}
	if offsetAid > 0 {
		params["aid"] = strconv.FormatInt(offsetAid, 10)
	}
	query := AppSignedQuery(params, c.cfg.AppKey, c.cfg.AppSecret)
	data, err := c.doJSON(ctx, requestSpec{
		host:  c.cfg.AppAPIHost,
		path:  "/x/v2/space/archive/cursor",
		query: query,
		auth:  authApp,
	})
	if err != nil {
		return nil, fmt.Errorf("[UP主管理] 获取UP主视频失败: %w", err)
	}
	result := &UpVideoCursorPage{List: make([]UpArchiveVideo, 0)}
	if isJSONNull(data) {
		return result, nil
	}
	var payload struct {
		HasNext bool             `json:"has_next"`
		Item    []UpArchiveVideo `json:"item"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("[UP主管理] 解析UP主视频响应失败: %w", err)
	}
	result.HasNext = payload.HasNext
	if payload.Item != nil {
		result.List = payload.Item
	}
	if len(result.List) > 0 {
		last := result.List[len(result.List)-1]
		lastAid := parseLeadingInt64(last.Param)
		result.LastAid = &lastAid
	}
	return result, nil
}

// parseLeadingInt64 复刻 PHP intval() 对字符串的宽松解析：
// 取前导可选正负号与连续数字；无可解析数字返回 0。
func parseLeadingInt64(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	sign := int64(1)
	i := 0
	if s[0] == '+' || s[0] == '-' {
		if s[0] == '-' {
			sign = -1
		}
		i++
	}
	start := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == start {
		return 0
	}
	n, err := strconv.ParseInt(s[start:i], 10, 64)
	if err != nil {
		return 0
	}
	return sign * n
}
