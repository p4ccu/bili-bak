package bilibili

import (
	"context"
	"strconv"
)

// GetDanmaku 拉取指定 cid 的全部弹幕分段并解析 protobuf。
//
// 分段数严格按 ceil(duration/360) 计算（duration<=0 时返回空切片、不发请求）；
// 每段请求 GET /x/v2/dm/wbi/web/seg.so（WBI 签名，参数 type=1, oid=cid,
// segment_index=i, web_location=1315873, wts=now）；分段请求不重试（由上层 Job 重试）。
// 返回切片始终非 nil；各分段按顺序合并，去重由落盘层负责。
func (c *Client) GetDanmaku(ctx context.Context, cid int64, duration int) ([]Danmaku, error) {
	out := make([]Danmaku, 0)
	if duration <= 0 {
		return out, nil
	}
	segmentCount := (duration + DanmakuSegmentDuration - 1) / DanmakuSegmentDuration
	for i := 1; i <= segmentCount; i++ {
		params := map[string]any{
			"type":          "1",
			"oid":           strconv.FormatInt(cid, 10),
			"segment_index": strconv.Itoa(i),
			"web_location":  "1315873",
			"wts":           c.nowTime().Unix(),
		}
		query, err := c.wbi.Sign(ctx, params)
		if err != nil {
			return nil, err
		}
		body, err := c.doBinary(ctx, requestSpec{
			host:    c.cfg.APIHost,
			path:    "/x/v2/dm/wbi/web/seg.so",
			query:   query,
			auth:    authWeb,
			noRetry: true,
		})
		if err != nil {
			return nil, err
		}
		items, err := ParseDanmakuProtobuf(body)
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	return out, nil
}
