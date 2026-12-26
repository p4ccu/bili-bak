package bilibili

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type rawReplyMember struct {
	Uname  string `json:"uname"`
	Avatar string `json:"avatar"`
}

type rawReplyPicture struct {
	ImgSrc string `json:"img_src"`
}

type rawReplyEmote struct {
	URL     string `json:"url"`
	WebpURL string `json:"webp_url"`
	GifURL  string `json:"gif_url"`
}

type rawReplyContent struct {
	Message  string                   `json:"message"`
	Pictures []rawReplyPicture        `json:"pictures"`
	Emote    map[string]rawReplyEmote `json:"emote"`
}

type rawReply struct {
	Rpid    int64           `json:"rpid"`
	Oid     int64           `json:"oid"`
	Mid     int64           `json:"mid"`
	Root    int64           `json:"root"`
	Parent  int64           `json:"parent"`
	Like    int             `json:"like"`
	Ctime   int64           `json:"ctime"`
	Rcount  int             `json:"rcount"`
	Member  rawReplyMember  `json:"member"`
	Content rawReplyContent `json:"content"`
}

type rawMainData struct {
	Top struct {
		Upper *rawReply `json:"upper"`
	} `json:"top"`
	Replies []rawReply `json:"replies"`
	Cursor  struct {
		IsEnd bool            `json:"is_end"`
		Next  json.RawMessage `json:"next"`
	} `json:"cursor"`
	AllCount int `json:"all_count"`
}

func (c *Client) convertReply(r rawReply, fallbackOID int64, isTop bool) Comment {
	oid := r.Oid
	if oid == 0 {
		oid = fallbackOID
	}
	pictures := make([]string, 0, len(r.Content.Pictures))
	for _, p := range r.Content.Pictures {
		pictures = append(pictures, p.ImgSrc)
	}
	emotes := make(map[string]string, len(r.Content.Emote))
	for key, e := range r.Content.Emote {
		emotes[key] = pickEmoteURL(e)
	}
	return Comment{
		Rpid:     r.Rpid,
		Oid:      oid,
		Mid:      r.Mid,
		Uname:    r.Member.Uname,
		Avatar:   r.Member.Avatar,
		Content:  r.Content.Message,
		Like:     r.Like,
		Root:     r.Root,
		Parent:   r.Parent,
		Ctime:    c.formatCommentTime(r.Ctime),
		Pictures: pictures,
		Emotes:   emotes,
		IsTop:    isTop,
		RCount:   r.Rcount,
	}
}

// pickEmoteURL 按旧版优先级 webp_url > gif_url > url 选择表情地址。
func pickEmoteURL(e rawReplyEmote) string {
	if e.WebpURL != "" {
		return e.WebpURL
	}
	if e.GifURL != "" {
		return e.GifURL
	}
	return e.URL
}

func (c *Client) formatCommentTime(ts int64) string {
	loc := c.loc
	if loc == nil {
		loc = time.FixedZone("CST", 8*60*60)
	}
	return time.Unix(ts, 0).In(loc).Format("2006-01-02 15:04:05")
}

func rawJSONToString(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err == nil {
			return s
		}
		return ""
	}
	return string(trimmed)
}

// GetCommentMainPage 请求主评论单页（GET /x/v2/reply/wbi/main，WBI 签名、mode=3 热度排序）。
func (c *Client) GetCommentMainPage(ctx context.Context, oid int64, next string) (*CommentMainPage, error) {
	if strings.TrimSpace(next) == "" {
		next = "0"
	}
	params := map[string]any{
		"oid":  strconv.FormatInt(oid, 10),
		"type": "1",
		"mode": "3",
		"ps":   "20",
		"next": next,
		"wts":  c.nowTime().Unix(),
	}
	query, err := c.wbi.Sign(ctx, params)
	if err != nil {
		return nil, err
	}
	data, err := c.doJSON(ctx, requestSpec{
		host:  c.cfg.APIHost,
		path:  "/x/v2/reply/wbi/main",
		query: query,
		auth:  authWeb,
	})
	if err != nil {
		c.log.Warn("[视频评论] 获取评论失败", "oid", oid, "next", next, "error", err.Error())
		return nil, err
	}
	page := &CommentMainPage{Replies: make([]Comment, 0)}
	if isJSONNull(data) {
		return page, nil
	}
	var raw rawMainData
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("bilibili: 解析评论主楼响应失败: %w", err)
	}
	if raw.Top.Upper != nil && raw.Top.Upper.Rpid != 0 {
		top := c.convertReply(*raw.Top.Upper, oid, true)
		page.Top = &top
	}
	for _, reply := range raw.Replies {
		page.Replies = append(page.Replies, c.convertReply(reply, oid, false))
	}
	page.Cursor = CommentCursor{
		IsEnd: raw.Cursor.IsEnd,
		Next:  rawJSONToString(raw.Cursor.Next),
	}
	page.AllCount = raw.AllCount
	return page, nil
}

// GetSubCommentsPage 请求楼中楼单页（GET /x/v2/reply/reply）。
// 子评论的 root 统一写为父评论 rpid（与旧版归档口径一致），parent 保留上游值。
func (c *Client) GetSubCommentsPage(ctx context.Context, oid, root int64, page int) (*CommentSubPage, error) {
	if page < 1 {
		page = 1
	}
	query := encodeQuery(map[string]string{
		"oid":  strconv.FormatInt(oid, 10),
		"type": "1",
		"root": strconv.FormatInt(root, 10),
		"ps":   "20",
		"pn":   strconv.Itoa(page),
	})
	data, err := c.doJSON(ctx, requestSpec{
		host:  c.cfg.APIHost,
		path:  "/x/v2/reply/reply",
		query: query,
		auth:  authWeb,
	})
	if err != nil {
		return nil, err
	}
	result := &CommentSubPage{Replies: make([]Comment, 0), Page: page}
	if isJSONNull(data) {
		return result, nil
	}
	var raw struct {
		Replies []rawReply `json:"replies"`
		Page    struct {
			Count int `json:"count"`
		} `json:"page"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("bilibili: 解析楼中楼响应失败: %w", err)
	}
	result.Total = raw.Page.Count
	for _, reply := range raw.Replies {
		comment := c.convertReply(reply, oid, false)
		comment.Root = root
		result.Replies = append(result.Replies, comment)
	}
	return result, nil
}
