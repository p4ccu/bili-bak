package bilibili

// PageInfo 是合集/系列/收藏夹等分页接口的 page 元数据。
type PageInfo struct {
	PageNum  int   `json:"page_num"`
	PageSize int   `json:"page_size"`
	Total    int64 `json:"total"`
}

// ArchiveVideo 是合集/系列/UP 投稿列表中的稿件条目。
type ArchiveVideo struct {
	Aid         int64      `json:"aid"`
	BVid        string     `json:"bvid"`
	Title       string     `json:"title"`
	Pic         string     `json:"pic"`
	Cover       string     `json:"cover"`
	Duration    int        `json:"duration"`
	Pubdate     int64      `json:"pubdate"`
	Ctime       int64      `json:"ctime"`
	State       FlexInt    `json:"state"`
	Videos      int        `json:"videos"`
	Tid         int        `json:"tid"`
	Tname       string     `json:"tname"`
	Description string     `json:"description"`
	Stat        *VideoStat `json:"stat"`
}

// SeasonMeta 是 seasons_archives_list 的 meta。
type SeasonMeta struct {
	Category    int    `json:"category"`
	Cover       string `json:"cover"`
	Description string `json:"description"`
	Mid         int64  `json:"mid"`
	Name        string `json:"name"`
	Ptime       int64  `json:"ptime"`
	SeasonID    int64  `json:"season_id"`
	Total       int64  `json:"total"`
}

// SeasonsArchivesPage 对应 GET /x/polymer/web-space/seasons_archives_list 的 data。
type SeasonsArchivesPage struct {
	Aids     []int64        `json:"aids"`
	Archives []ArchiveVideo `json:"archives"`
	Meta     *SeasonMeta    `json:"meta"`
	Page     *PageInfo      `json:"page"`
}

// SeriesInfo 是系列元数据（兼容 data.series.id / series_id 等字段命名）。
type SeriesInfo struct {
	ID          int64   `json:"id"`
	SeriesID    int64   `json:"series_id"`
	Mid         int64   `json:"mid"`
	Name        string  `json:"name"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Cover       string  `json:"cover"`
	Total       int64   `json:"total"`
	Ctime       int64   `json:"ctime"`
	Mtime       int64   `json:"mtime"`
	State       FlexInt `json:"state"`
	Creator     string  `json:"creator"`
	LastUpdated int64   `json:"last_updated"`
}

// SeriesMeta 对应 GET /x/series/series 的 data。
// 同时兼容 data.series 嵌套与字段直接平铺两种响应形态。
type SeriesMeta struct {
	Series      *SeriesInfo    `json:"series"`
	ID          int64          `json:"id"`
	SeriesID    int64          `json:"series_id"`
	Mid         int64          `json:"mid"`
	Name        string         `json:"name"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	Cover       string         `json:"cover"`
	Total       int64          `json:"total"`
	Ctime       int64          `json:"ctime"`
	Mtime       int64          `json:"mtime"`
	State       FlexInt        `json:"state"`
	LastUpdated int64          `json:"last_updated"`
	Archives    []ArchiveVideo `json:"archives"`
	Page        *PageInfo      `json:"page"`
}

// SeriesArchivesPage 对应 GET /x/series/archives 的 data。
type SeriesArchivesPage struct {
	Series   *SeriesInfo    `json:"series"`
	Archives []ArchiveVideo `json:"archives"`
	Page     *PageInfo      `json:"page"`
}

// UpArchiveVideo 是 APP 空间投稿 cursor 接口的 data.item 元素。
type UpArchiveVideo struct {
	Aid      int64      `json:"aid"`
	BVid     string     `json:"bvid"`
	Param    string     `json:"param"`
	URI      string     `json:"uri"`
	Title    string     `json:"title"`
	Pic      string     `json:"pic"`
	Cover    string     `json:"cover"`
	Duration int        `json:"duration"`
	Pubdate  int64      `json:"pubdate"`
	PubTime  int64      `json:"pub_time"`
	Ctime    int64      `json:"ctime"`
	State    FlexInt    `json:"state"` // 上游可能是 0/1 或 true/false
	Videos   int        `json:"videos"`
	Tid      int        `json:"tid"`
	Tname    string     `json:"tname"`
	Author   string     `json:"author"`
	Stat     *VideoStat `json:"stat"`
}

// UpVideoCursorPage 对应 GET /x/v2/space/archive/cursor 处理后的结果
// （{has_next, list, last_aid}，无 item 时 LastAid 为 nil）。
type UpVideoCursorPage struct {
	HasNext bool             `json:"has_next"`
	List    []UpArchiveVideo `json:"list"`
	LastAid *int64           `json:"last_aid"`
}
