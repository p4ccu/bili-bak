package bilibili

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
)

// GetVideoInfo 调用 GET /x/web-interface/view 获取视频详情。
// 62002/62004/62012 返回 *VideoStatusError；其它业务码返回包装后的 APIError。
func (c *Client) GetVideoInfo(ctx context.Context, id string) (*VideoInfo, error) {
	bvid, aid := normalizeVideoID(id)
	params := map[string]string{}
	if bvid != "" {
		params["bvid"] = bvid
	} else {
		params["aid"] = aid
	}
	data, err := c.doJSON(ctx, requestSpec{
		host:  c.cfg.APIHost,
		path:  "/x/web-interface/view",
		query: encodeQuery(params),
		auth:  authWeb,
	})
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && isVideoStatusAbnormalCode(apiErr.Code) {
			return nil, &VideoStatusError{Code: apiErr.Code, Message: apiErr.Message}
		}
		return nil, fmt.Errorf("[视频管理] 获取视频信息失败: %w", err)
	}
	if isJSONNull(data) {
		return nil, fmt.Errorf("[视频管理] 获取视频信息失败: 响应为空: %w", ErrInvalidResponse)
	}
	var info VideoInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return nil, fmt.Errorf("[视频管理] 解析视频信息失败: %w", err)
	}
	if info.Pages == nil {
		info.Pages = make([]VideoPart, 0)
	}
	return &info, nil
}

// GetVideoPartFromWbiApi 通过 WBI 签名的 GET /x/web-interface/wbi/view 获取分 P 列表。
func (c *Client) GetVideoPartFromWbiApi(ctx context.Context, id string) ([]VideoPart, error) {
	bvid, aid := normalizeVideoID(id)
	params := map[string]any{"wts": c.nowTime().Unix()}
	if bvid != "" {
		params["bvid"] = bvid
	} else {
		params["aid"] = aid
	}
	query, err := c.wbi.Sign(ctx, params)
	if err != nil {
		return nil, err
	}
	data, err := c.doJSON(ctx, requestSpec{
		host:  c.cfg.APIHost,
		path:  "/x/web-interface/wbi/view",
		query: query,
		auth:  authWeb,
	})
	if err != nil {
		return nil, err
	}
	if isJSONNull(data) {
		return make([]VideoPart, 0), nil
	}
	var payload struct {
		Pages []VideoPart `json:"pages"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("bilibili: 解析视频分片响应失败: %w", err)
	}
	if payload.Pages == nil {
		payload.Pages = make([]VideoPart, 0)
	}
	return payload.Pages, nil
}

// GetVideoPartFromApi 通过普通 view 接口的 data.pages 获取分 P 列表（WBI 失败兜底）。
func (c *Client) GetVideoPartFromApi(ctx context.Context, id string) ([]VideoPart, error) {
	info, err := c.GetVideoInfo(ctx, id)
	if err != nil {
		return nil, err
	}
	if info.Pages == nil {
		return make([]VideoPart, 0), nil
	}
	return info.Pages, nil
}

// GetVideoParts 先走 WBI view，失败后回退普通 view（对应旧版 getVideoParts）。
func (c *Client) GetVideoParts(ctx context.Context, id string) ([]VideoPart, error) {
	if parts, err := c.GetVideoPartFromWbiApi(ctx, id); err == nil {
		return parts, nil
	}
	fallback, fbErr := c.GetVideoPartFromApi(ctx, id)
	if fbErr != nil {
		return nil, fmt.Errorf("[视频分片] 获取视频分片信息失败: %w", fbErr)
	}
	if fallback == nil {
		fallback = make([]VideoPart, 0)
	}
	return fallback, nil
}

// GetVideoTags 获取视频标签；Referer 覆盖为 https://www.bilibili.com/video/{bvid}。
func (c *Client) GetVideoTags(ctx context.Context, bvid string) ([]VideoTag, error) {
	spec := requestSpec{
		host:    c.cfg.APIHost,
		path:    "/x/web-interface/view/detail/tag",
		query:   encodeQuery(map[string]string{"bvid": bvid}),
		auth:    authWeb,
		referer: "https://www.bilibili.com/video/" + bvid,
	}
	data, err := c.doJSON(ctx, spec)
	if err != nil {
		c.log.Warn("[视频标签] 获取视频标签失败", "bvid", bvid, "error", err.Error())
		return nil, err
	}
	tags := make([]VideoTag, 0)
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || trimmed[0] != '[' {
		return tags, nil
	}
	if err := json.Unmarshal(trimmed, &tags); err != nil {
		return nil, fmt.Errorf("bilibili: 解析视频标签响应失败: %w", err)
	}
	return tags, nil
}

// GetAudioInfo 调用 www.bilibili.com/audio/music-service-c/web/song/info 获取音频信息。
func (c *Client) GetAudioInfo(ctx context.Context, sid int64) (*AudioInfo, error) {
	data, err := c.doJSON(ctx, requestSpec{
		host:  c.cfg.WebHost,
		path:  "/audio/music-service-c/web/song/info",
		query: encodeQuery(map[string]string{"sid": strconv.FormatInt(sid, 10)}),
		auth:  authWeb,
	})
	if err != nil {
		return nil, fmt.Errorf("[音频管理] 获取音频信息失败: %w", err)
	}
	if isJSONNull(data) {
		return nil, fmt.Errorf("[音频管理] 获取音频信息失败: 响应为空: %w", ErrInvalidResponse)
	}
	var info AudioInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return nil, fmt.Errorf("[音频管理] 解析音频信息失败: %w", err)
	}
	return &info, nil
}

// GetUpperCard 获取 UP 主卡片信息（data.card）；无 card 返回 (nil, nil)。
func (c *Client) GetUpperCard(ctx context.Context, mid int64) (*UpperCard, error) {
	data, err := c.doJSON(ctx, requestSpec{
		host:  c.cfg.APIHost,
		path:  "/x/web-interface/card",
		query: encodeQuery(map[string]string{"mid": strconv.FormatInt(mid, 10)}),
		auth:  authWeb,
	})
	if err != nil {
		return nil, fmt.Errorf("[UP主管理] 获取UP主卡片失败: %w", err)
	}
	if isJSONNull(data) {
		return nil, nil
	}
	var payload struct {
		Card *UpperCard `json:"card"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("bilibili: 解析 UP 主卡片响应失败: %w", err)
	}
	if payload.Card == nil {
		return nil, nil
	}
	return payload.Card, nil
}
