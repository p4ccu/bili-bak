package bilibili

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/p4ccu/bili-bak/internal/storage"
)

const maxFavPages = 1000

// GetCreatedFavLists 拉取当前用户创建的全部收藏夹（按 has_more 翻页）。
// 需要 Cookie 中 DedeUserID；缺失返回包装后的 ErrMissingDedeUserID。
func (c *Client) GetCreatedFavLists(ctx context.Context) ([]FavFolder, error) {
	cookies, err := c.loadCookies(ctx)
	if err != nil {
		return nil, fmt.Errorf("[收藏夹管理] 读取 Cookie 失败: %w", err)
	}
	dedeUserID, ok := storage.FindCookie(cookies, "DedeUserID")
	if !ok || strings.TrimSpace(dedeUserID) == "" {
		return nil, fmt.Errorf("[收藏夹管理] %w", ErrMissingDedeUserID)
	}

	out := make([]FavFolder, 0)
	for pn := 1; pn <= maxFavPages; pn++ {
		query := encodeQuery(map[string]string{
			"pn":     strconv.Itoa(pn),
			"ps":     "20",
			"up_mid": strings.TrimSpace(dedeUserID),
		})
		data, err := c.doJSON(ctx, requestSpec{
			host:  c.cfg.APIHost,
			path:  "/x/v3/fav/folder/created/list",
			query: query,
			auth:  authWeb,
		})
		if err != nil {
			return nil, err
		}
		if isJSONNull(data) {
			c.log.Warn("[Cookie] 访问收藏夹列表 API 时 Cookie 无效")
			return make([]FavFolder, 0), nil
		}
		var page struct {
			Count   int         `json:"count"`
			List    []FavFolder `json:"list"`
			HasMore bool        `json:"has_more"`
		}
		if err := json.Unmarshal(data, &page); err != nil {
			return nil, fmt.Errorf("bilibili: 解析收藏夹列表失败: %w", err)
		}
		out = append(out, page.List...)
		if !page.HasMore || len(page.List) == 0 {
			break
		}
	}
	return out, nil
}

// GetFavResourceList 拉取收藏夹视频：
//   - page>0 时只请求该页；
//   - page<=0 时从 1 开始按 has_more 翻页取全部。
//
// 遇到 412/429/-412 时共享熔断器立即打开，本方法不再原地忙循环重试。
func (c *Client) GetFavResourceList(ctx context.Context, mediaID int64, page int) (*FavResourcePage, error) {
	ps := c.cfg.FavVideosPageSize
	if ps <= 0 {
		ps = DefaultFavVideosPageSize
	}
	out := &FavResourcePage{Medias: make([]FavMedia, 0)}
	if page > 0 {
		medias, hasMore, err := c.fetchFavResourcePage(ctx, mediaID, page, ps)
		if err != nil {
			return nil, err
		}
		out.Medias = medias
		out.HasMore = hasMore
		return out, nil
	}
	for pn := 1; pn <= maxFavPages; pn++ {
		medias, hasMore, err := c.fetchFavResourcePage(ctx, mediaID, pn, ps)
		if err != nil {
			return nil, err
		}
		out.Medias = append(out.Medias, medias...)
		out.HasMore = hasMore
		if !hasMore || len(medias) == 0 {
			break
		}
	}
	return out, nil
}

func (c *Client) fetchFavResourcePage(ctx context.Context, mediaID int64, page, ps int) ([]FavMedia, bool, error) {
	query := encodeQuery(map[string]string{
		"media_id": strconv.FormatInt(mediaID, 10),
		"pn":       strconv.Itoa(page),
		"ps":       strconv.Itoa(ps),
		"keyword":  "",
		"order":    "mtime",
		"type":     "0",
		"tid":      "0",
		"platform": "web",
	})
	data, err := c.doJSON(ctx, requestSpec{
		host:  c.cfg.APIHost,
		path:  "/x/v3/fav/resource/list",
		query: query,
		auth:  authWeb,
	})
	if err != nil {
		return nil, false, err
	}
	if isJSONNull(data) {
		return make([]FavMedia, 0), false, nil
	}
	var payload struct {
		Medias  []FavMedia `json:"medias"`
		HasMore bool       `json:"has_more"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, false, fmt.Errorf("bilibili: 解析收藏夹视频列表失败: %w", err)
	}
	if payload.Medias == nil {
		payload.Medias = make([]FavMedia, 0)
	}
	return payload.Medias, payload.HasMore, nil
}

// GetFavFolderResources 调用移动端风格收藏夹资源接口（data.list）。
func (c *Client) GetFavFolderResources(ctx context.Context, mediaID int64, page int) ([]FavMedia, error) {
	if page < 1 {
		page = 1
	}
	ps := c.cfg.FavVideosPageSize
	if ps <= 0 {
		ps = DefaultFavVideosPageSize
	}
	query := encodeQuery(map[string]string{
		"media_id":     strconv.FormatInt(mediaID, 10),
		"pn":           strconv.Itoa(page),
		"ps":           strconv.Itoa(ps),
		"build":        "85900200",
		"c_locale":     "en",
		"device":       "phone",
		"disable_rcmd": "0",
		"mobi_app":     "iphone",
		"platform":     "ios",
		"s_locale":     "en",
	})
	data, err := c.doJSON(ctx, requestSpec{
		host:  c.cfg.APIHost,
		path:  "/x/v3/fav/folder/resources",
		query: query,
		auth:  authWeb,
	})
	if err != nil {
		return nil, err
	}
	out := make([]FavMedia, 0)
	if isJSONNull(data) {
		return out, nil
	}
	var payload struct {
		List []FavMedia `json:"list"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("bilibili: 解析收藏夹资源列表失败: %w", err)
	}
	if payload.List != nil {
		out = payload.List
	}
	return out, nil
}

// GetFavFolderInfo 获取收藏夹详情（data）；业务错误返回 typed error，data 为空返回 nil, nil。
func (c *Client) GetFavFolderInfo(ctx context.Context, mediaID int64) (*FavFolderInfo, error) {
	data, err := c.doJSON(ctx, requestSpec{
		host:  c.cfg.APIHost,
		path:  "/x/v3/fav/folder/info",
		query: encodeQuery(map[string]string{"media_id": strconv.FormatInt(mediaID, 10)}),
		auth:  authWeb,
	})
	if err != nil {
		return nil, err
	}
	if isJSONNull(data) {
		return nil, nil
	}
	var info FavFolderInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return nil, fmt.Errorf("bilibili: 解析收藏夹详情失败: %w", err)
	}
	return &info, nil
}
