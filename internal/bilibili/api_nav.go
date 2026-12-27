package bilibili

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// normalizeVideoID 复刻旧版 BV/AV 判定：
// 以 bv 开头（不区分大小写）→ bvid 原样；否则 aid = str_ireplace('av',”,strtolower(id))。
func normalizeVideoID(id string) (bvid, aid string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", ""
	}
	lower := strings.ToLower(id)
	if strings.HasPrefix(lower, "bv") {
		return id, ""
	}
	return "", strings.ReplaceAll(lower, "av", "")
}

// fetchWbiKeys 通过 nav 接口获取并提取 img_key/sub_key（供 WbiSigner 缓存）。
//
// 与旧版 WbiSigner 一致：不判业务码，只要响应体带 data.wbi_img 就提取 keys。
// B 站在 -101（未登录 / Cookie 过期）时仍会在 data 中返回 wbi_img，若按业务码直接报错，
// 弹幕（seg.so）、评论（reply/wbi/main）与 WBI 分 P 会在未登录/登录态失效时全部失败。
func (c *Client) fetchWbiKeys(ctx context.Context) (string, string, error) {
	info, err := c.getNavInfoForWbi(ctx)
	if err != nil {
		return "", "", err
	}
	if info == nil || info.WbiImg == nil || info.WbiImg.ImgURL == "" || info.WbiImg.SubURL == "" {
		c.log.Warn("无法获取 WBI keys")
		return "", "", ErrWBIKeysUnavailable
	}
	imgKey := ExtractWbiKey(info.WbiImg.ImgURL)
	subKey := ExtractWbiKey(info.WbiImg.SubURL)
	if imgKey == "" || subKey == "" {
		c.log.Warn("无法获取 WBI keys")
		return "", "", ErrWBIKeysUnavailable
	}
	return imgKey, subKey, nil
}

// getNavInfoForWbi 获取 nav 中的 wbi_img（允许业务码 -101：未登录时 data.wbi_img 仍可用）。
// 只解析 wbi_img 字段：nav 的其它字段（money/email_verified 等）发生类型漂移时，
// 不应连带拖垮依赖 WBI 的弹幕/评论/分P 抓取。
// 不用于登录态判断（登录态请用 GetNavInfo / GetCurrentUser / CheckCookie）。
func (c *Client) getNavInfoForWbi(ctx context.Context) (*NavInfo, error) {
	data, err := c.doJSONTolerate(ctx, requestSpec{
		host: c.cfg.APIHost,
		path: "/x/web-interface/nav",
		auth: authWeb,
	}, func(code int) bool { return code == -101 })
	if err != nil {
		return nil, err
	}
	if isJSONNull(data) {
		return &NavInfo{}, nil
	}
	var payload struct {
		WbiImg *WbiImg `json:"wbi_img"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("bilibili: 解析 nav wbi_img 失败: %w", err)
	}
	return &NavInfo{WbiImg: payload.WbiImg}, nil
}

// GetNavInfo 调用 GET /x/web-interface/nav 获取当前登录态与 WBI keys。
func (c *Client) GetNavInfo(ctx context.Context) (*NavInfo, error) {
	data, err := c.doJSON(ctx, requestSpec{
		host: c.cfg.APIHost,
		path: "/x/web-interface/nav",
		auth: authWeb,
	})
	if err != nil {
		return nil, err
	}
	if isJSONNull(data) {
		return &NavInfo{}, nil
	}
	var info NavInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return nil, fmt.Errorf("bilibili: 解析 nav 响应失败: %w", err)
	}
	return &info, nil
}

// GetCurrentUser 获取当前登录用户信息；未登录返回 ErrNotLoggedIn。
func (c *Client) GetCurrentUser(ctx context.Context) (*NavInfo, error) {
	info, err := c.GetNavInfo(ctx)
	if err != nil {
		return nil, err
	}
	if info == nil {
		info = &NavInfo{}
	}
	if !info.IsLogin || info.Mid == 0 {
		return info, ErrNotLoggedIn
	}
	return info, nil
}

// CheckCookie 按旧版专用 UA/Referer 校验 Cookie 有效性（nav.data.isLogin）。
// 业务码 -101 视为无效（false, nil）；其它错误返回 error。
func (c *Client) CheckCookie(ctx context.Context) (bool, error) {
	spec := requestSpec{
		host:      c.cfg.APIHost,
		path:      "/x/web-interface/nav",
		auth:      authWeb,
		userAgent: CheckCookieUserAgent,
		referer:   CheckCookieReferer,
	}
	data, err := c.doJSON(ctx, spec)
	if err != nil {
		if IsCookieExpired(err) {
			c.log.Error("[Cookie] Cookie 过期", "endpoint", spec.path)
			return false, nil
		}
		c.log.Error("[Cookie] Cookie 校验失败", "endpoint", spec.path, "error", err.Error())
		return false, err
	}
	if isJSONNull(data) {
		return false, nil
	}
	var payload struct {
		IsLogin bool `json:"isLogin"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return false, fmt.Errorf("bilibili: 解析 Cookie 校验响应失败: %w", err)
	}
	if !payload.IsLogin {
		c.log.Error("[Cookie] Cookie 过期")
		return false, nil
	}
	return true, nil
}
