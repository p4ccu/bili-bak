package bilibili

// FavFolder 是收藏夹创建列表项（created/list 的 data.list[]）。
type FavFolder struct {
	ID         int64     `json:"id"`
	FID        int64     `json:"fid"`
	Mid        int64     `json:"mid"`
	Attr       int       `json:"attr"`
	Title      string    `json:"title"`
	Cover      string    `json:"cover"`
	MediaCount int       `json:"media_count"`
	Ctime      int64     `json:"ctime"`
	Mtime      int64     `json:"mtime"`
	State      FlexInt   `json:"state"`
	Upper      *UserInfo `json:"upper"`
}

// FavFolderInfo 是收藏夹详情（folder/info 的 data）。
type FavFolderInfo struct {
	ID         int64     `json:"id"`
	FID        int64     `json:"fid"`
	Mid        int64     `json:"mid"`
	Attr       int       `json:"attr"`
	Title      string    `json:"title"`
	Cover      string    `json:"cover"`
	CoverType  int       `json:"cover_type"`
	MediaCount int       `json:"media_count"`
	Ctime      int64     `json:"ctime"`
	Mtime      int64     `json:"mtime"`
	State      FlexInt   `json:"state"`
	Upper      *UserInfo `json:"upper"`
	Intro      string    `json:"intro"`
}

// FavMediaCntInfo 是收藏夹视频的计数信息。
type FavMediaCntInfo struct {
	Play    int64 `json:"play"`
	Danmaku int64 `json:"danmaku"`
	Collect int64 `json:"collect"`
	Share   int64 `json:"share"`
	Like    int64 `json:"like"`
	Reply   int64 `json:"reply"`
}

// FavMedia 是收藏夹内的视频条目（resource/list 的 data.medias[]）。
type FavMedia struct {
	ID       int64            `json:"id"`
	Type     int              `json:"type"`
	Title    string           `json:"title"`
	Cover    string           `json:"cover"`
	Intro    string           `json:"intro"`
	Page     int              `json:"page"`
	Duration int              `json:"duration"`
	Upper    *UserInfo        `json:"upper"`
	Attr     int              `json:"attr"`
	CntInfo  *FavMediaCntInfo `json:"cnt_info"`
	Link     string           `json:"link"`
	Ctime    int64            `json:"ctime"`
	Pubtime  int64            `json:"pubtime"`
	FavTime  int64            `json:"fav_time"`
	BVid     string           `json:"bvid"`
	BvID     string           `json:"bv_id"`
}

// FavResourcePage 是收藏夹视频列表一页（或全部分页汇总）结果。
type FavResourcePage struct {
	Medias  []FavMedia `json:"medias"`
	HasMore bool       `json:"has_more"`
}
