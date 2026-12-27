package bilibili

import "encoding/json"

// UserInfo 是 B 站通用的用户/UP 主信息子结构（owner/upper/card）。
type UserInfo struct {
	Mid  int64  `json:"mid"`
	Name string `json:"name"`
	Face string `json:"face"`
}

// Dimension 是视频分 P 尺寸信息。
type Dimension struct {
	Width  int `json:"width"`
	Height int `json:"height"`
	Rotate int `json:"rotate"`
}

// VideoPart 是视频分 P 元数据（对应 getVideoParts 的映射字段）。
type VideoPart struct {
	Cid        int64      `json:"cid"`
	Page       int        `json:"page"`
	From       string     `json:"from"`
	Part       string     `json:"part"`
	Duration   int        `json:"duration"`
	Vid        string     `json:"vid"`
	Weblink    string     `json:"weblink"`
	Dimension  *Dimension `json:"dimension"`
	FirstFrame *string    `json:"first_frame"`
}

// VideoStat 是视频统计数据。
type VideoStat struct {
	Aid        int64  `json:"aid"`
	View       int64  `json:"view"`
	Danmaku    int64  `json:"danmaku"`
	Reply      int64  `json:"reply"`
	Favorite   int64  `json:"favorite"`
	Coin       int64  `json:"coin"`
	Share      int64  `json:"share"`
	NowRank    int64  `json:"now_rank"`
	HisRank    int64  `json:"his_rank"`
	Like       int64  `json:"like"`
	Dislike    int64  `json:"dislike"`
	Evaluation string `json:"evaluation"`
	Vt         int64  `json:"vt"`
}

// VideoInfo 对应 GET /x/web-interface/view 的 data 主体。
type VideoInfo struct {
	Aid               int64           `json:"aid"`
	Bvid              string          `json:"bvid"`
	Videos            int             `json:"videos"`
	Tid               int             `json:"tid"`
	Tname             string          `json:"tname"`
	Copyright         int             `json:"copyright"`
	Pic               string          `json:"pic"`
	Title             string          `json:"title"`
	Pubdate           int64           `json:"pubdate"`
	Ctime             int64           `json:"ctime"`
	Desc              string          `json:"desc"`
	DescV2            json.RawMessage `json:"desc_v2"`
	State             FlexInt         `json:"state"`
	Duration          int             `json:"duration"`
	MissionID         int64           `json:"mission_id"`
	Rights            json.RawMessage `json:"rights"`
	Owner             *UserInfo       `json:"owner"`
	Stat              *VideoStat      `json:"stat"`
	Dynamic           string          `json:"dynamic"`
	Cid               int64           `json:"cid"`
	Dimension         *Dimension      `json:"dimension"`
	Pages             []VideoPart     `json:"pages"`
	IsUnionVideo      FlexInt         `json:"is_union_video"`      // 上游可能返回 true/false
	IsUpowerExclusive FlexInt         `json:"is_upower_exclusive"` // 上游可能返回 true/false
	FestivalJumpURL   string          `json:"festival_jump_url"`
	RedirectURL       string          `json:"redirect_url"`
}

// VideoTag 对应 GET /x/web-interface/view/detail/tag 的 data 元素。
type VideoTag struct {
	TagID        int64   `json:"tag_id"`
	TagName      string  `json:"tag_name"`
	TagType      string  `json:"tag_type"`
	JumpURL      string  `json:"jump_url"`
	Cover        string  `json:"cover"`
	Content      string  `json:"content"`
	ShortContent string  `json:"short_content"`
	Type         int     `json:"type"`
	State        FlexInt `json:"state"`
	Ctime        int64   `json:"ctime"`
}

// NavInfo 对应 GET /x/web-interface/nav 的 data。
// 注意：登录态下 B 站 `money` 会返回小数（如 908.2），故用 float64；
// `email_verified` 可能是 0/1 也可能是 bool，用 FlexInt 容错。
type NavInfo struct {
	IsLogin       bool            `json:"isLogin"`
	EmailVerified FlexInt         `json:"email_verified"`
	Face          string          `json:"face"`
	Mid           int64           `json:"mid"`
	Uname         string          `json:"uname"`
	Money         float64         `json:"money"`
	LevelInfo     json.RawMessage `json:"level_info"`
	WbiImg        *WbiImg         `json:"wbi_img"`
}

// WbiImg 是 nav.data.wbi_img。
type WbiImg struct {
	ImgURL string `json:"img_url"`
	SubURL string `json:"sub_url"`
}

// LevelInfo 是 UP 主卡片等级信息。
type LevelInfo struct {
	CurrentLevel int `json:"current_level"`
	CurrentMin   int `json:"current_min"`
	CurrentExp   int `json:"current_exp"`
	NextExp      int `json:"next_exp"`
}

// OfficialVerify 是 UP 主认证信息。
type OfficialVerify struct {
	Type int    `json:"type"`
	Desc string `json:"desc"`
}

// UpperCard 对应 GET /x/web-interface/card 的 data.card。
type UpperCard struct {
	Mid            int64           `json:"mid"`
	Name           string          `json:"name"`
	Face           string          `json:"face"`
	Fans           int64           `json:"fans"`
	Attention      int64           `json:"attention"`
	Sign           string          `json:"sign"`
	Sex            string          `json:"sex"`
	Rank           int             `json:"rank"`
	LevelInfo      *LevelInfo      `json:"level_info"`
	OfficialVerify *OfficialVerify `json:"official_verify"`
	Spacesta       int             `json:"spacesta"`
	ArchiveCount   int64           `json:"archive_count"`
	LikeNum        int64           `json:"like_num"`
}

// AudioInfo 对应音频信息接口的 data。
type AudioInfo struct {
	SID      int64   `json:"sid"`
	ID       int64   `json:"id"`
	Title    string  `json:"title"`
	Cover    string  `json:"cover"`
	Author   string  `json:"author"`
	Duration int     `json:"duration"`
	Type     int     `json:"type"`
	State    FlexInt `json:"state"`
	Ctime    int64   `json:"ctime"`
	Ptime    int64   `json:"ptime"`
	Schema   string  `json:"schema"`
}
