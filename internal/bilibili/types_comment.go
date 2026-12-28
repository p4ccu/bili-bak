package bilibili

import "time"

// Comment 是旧版 CommentClient::formatCommentData 的输出结构：
// rpid, oid, mid, uname, avatar, content, like, root, parent, ctime,
// pictures, emotes, is_top。
// RCount 仅用于内部判断是否抓取楼中楼，不参与 JSON 序列化。
type Comment struct {
	Rpid     int64             `json:"rpid"`
	Oid      int64             `json:"oid"`
	Mid      int64             `json:"mid"`
	Uname    string            `json:"uname"`
	Avatar   string            `json:"avatar"`
	Content  string            `json:"content"`
	Like     int               `json:"like"`
	Root     int64             `json:"root"`
	Parent   int64             `json:"parent"`
	Ctime    string            `json:"ctime"`
	Pictures []string          `json:"pictures"`
	Emotes   map[string]string `json:"emotes"`
	IsTop    bool              `json:"is_top"`
	RCount   int               `json:"-"`
}

// CommentCursor 是主评论分页游标。
type CommentCursor struct {
	IsEnd bool   `json:"is_end"`
	Next  string `json:"next"`
}

// CommentMainPage 是主评论单页结果（Top 为置顶评论，Replies 为普通主评论）。
type CommentMainPage struct {
	Replies  []Comment     `json:"replies"`
	Top      *Comment      `json:"top,omitempty"`
	Cursor   CommentCursor `json:"cursor"`
	AllCount int           `json:"all_count,omitempty"`
}

// CommentSubPage 是楼中楼单页结果。
type CommentSubPage struct {
	Replies []Comment `json:"replies"`
	Total   int       `json:"total"`
	Page    int       `json:"page"`
}

// CommentFetchOptions 是 FetchVideoComments 的可选参数。
type CommentFetchOptions struct {
	MinCount           int           // 目标根评论数（默认 20）
	MaxPages           int           // 主评论最多页数（默认 20）
	DisableSubComments bool          // 是否跳过楼中楼抓取
	MaxDuration        time.Duration // 单次抓取时间预算（默认 6 分钟；到点返回已抓取部分）
}
