package bilibili

import (
	"context"
	"time"
)

// FetchVideoComments 抓取视频全部评论（主评论 + 置顶 + 楼中楼），按 rpid 覆盖去重。
//   - 主评论最多 20 页；每页请求后累计根评论数（含置顶）达到 MinCount 即停止；
//   - 从第 2 页起每次请求前等待 1.5–3.5s 随机延迟（不阻塞其他 Worker）；
//   - 主评论/置顶 rcount>0 时抓取楼中楼，每页前等待 1–2s，最多 3 页，异常静默结束当前楼中楼；
//   - 主评论接口返回业务错误时返回 typed error（-412/412 已触发全局熔断）。
func (c *Client) FetchVideoComments(ctx context.Context, oid int64, opts *CommentFetchOptions) ([]Comment, error) {
	minCount := DefaultCommentMinCount
	maxPages := DefaultCommentMaxPages
	disableSubComments := false
	maxDuration := DefaultCommentFetchMaxDuration
	if opts != nil {
		if opts.MinCount > 0 {
			minCount = opts.MinCount
		}
		if opts.MaxPages > 0 {
			maxPages = opts.MaxPages
		}
		disableSubComments = opts.DisableSubComments
		if opts.MaxDuration > 0 {
			maxDuration = opts.MaxDuration
		}
	}

	// 时间预算：评论楼中楼抓取耗时不可控；到点返回已抓取的部分评论并正常结束（避免 30m Job 超时反复重试）。
	fetchCtx := ctx
	var cancel context.CancelFunc
	if maxDuration > 0 {
		fetchCtx, cancel = context.WithTimeout(ctx, maxDuration)
		defer cancel()
	}
	budgetExceeded := func() bool {
		return fetchCtx.Err() != nil && ctx.Err() == nil
	}

	all := make([]Comment, 0)
	index := make(map[int64]int)
	add := func(cm Comment) {
		if idx, ok := index[cm.Rpid]; ok {
			keepTop := all[idx].IsTop || cm.IsTop
			maxRCount := all[idx].RCount
			if cm.RCount > maxRCount {
				maxRCount = cm.RCount
			}
			all[idx] = cm
			all[idx].IsTop = keepTop
			all[idx].RCount = maxRCount
			return
		}
		index[cm.Rpid] = len(all)
		all = append(all, cm)
	}

	next := "0"
	fetchedRootCount := 0
	for page := 1; page <= maxPages; page++ {
		if budgetExceeded() {
			return all, nil
		}
		if page > 1 {
			if err := c.sleepRange(fetchCtx, 1500*time.Millisecond, 3500*time.Millisecond); err != nil {
				if budgetExceeded() {
					return all, nil
				}
				return all, err
			}
		}
		pageResp, err := c.GetCommentMainPage(fetchCtx, oid, next)
		if err != nil {
			if budgetExceeded() {
				return all, nil
			}
			return all, err
		}
		if page == 1 && pageResp.Top != nil {
			top := *pageResp.Top
			add(top)
			fetchedRootCount++
			if !disableSubComments && top.RCount > 0 {
				for _, sub := range c.fetchAllSubCommentsSilent(fetchCtx, oid, top.Rpid) {
					add(sub)
				}
				if budgetExceeded() {
					return all, nil
				}
			}
		}
		for _, reply := range pageResp.Replies {
			if budgetExceeded() {
				return all, nil
			}
			add(reply)
			fetchedRootCount++
			if !disableSubComments && reply.RCount > 0 {
				for _, sub := range c.fetchAllSubCommentsSilent(fetchCtx, oid, reply.Rpid) {
					add(sub)
				}
				if budgetExceeded() {
					return all, nil
				}
			}
		}
		if fetchedRootCount >= minCount {
			break
		}
		if pageResp.Cursor.IsEnd {
			break
		}
		next = pageResp.Cursor.Next
		if next == "" || next == "0" {
			break
		}
	}
	return all, nil
}

// fetchAllSubCommentsSilent 抓取单条主评论的全部楼中楼：
// 每页前 1–2s 随机延迟，最多 3 页；空 replies 或 page*20 >= total 即停止；
// 任意异常静默 break（不向上返回错误），与旧版行为一致。
func (c *Client) fetchAllSubCommentsSilent(ctx context.Context, oid, root int64) []Comment {
	out := make([]Comment, 0)
	for page := 1; page <= DefaultSubCommentMaxPages; page++ {
		if err := c.sleepRange(ctx, time.Second, 2*time.Second); err != nil {
			return out
		}
		resp, err := c.GetSubCommentsPage(ctx, oid, root, page)
		if err != nil {
			return out
		}
		out = append(out, resp.Replies...)
		if len(resp.Replies) == 0 {
			break
		}
		if page*20 >= resp.Total {
			break
		}
	}
	return out
}
