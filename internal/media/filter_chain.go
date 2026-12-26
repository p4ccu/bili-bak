package media

import "time"

// DownloadFilterInput 是过滤链的输入（来自视频 / 分 P / 关联 / 设置）。
type DownloadFilterInput struct {
	Title                 string
	FavTime               int64 // Unix 秒
	PubTime               int64 // Unix 秒
	FavoriteIDs           []int64
	SubscriptionIDs       []int64
	TotalDuration         int   // 视频总时长（秒）
	PartDuration          int   // 分 P 时长（秒）
	Page                  int   // 分 P 序号
	SizeBytes             int64 // 文件大小（字节）
	SizeKnown             bool  // 是否已获得大小（拿不到时不得误排除）
	MultiPartitionSetting string
	Now                   time.Time
}

// FilterDecision 是过滤结果：命中时 Excluded=true 并给出原因（规则键名）。
type FilterDecision struct {
	Excluded bool
	Reason   string
}

const (
	FilterReasonFavTime           = "fav_time_exclude"
	FilterReasonFav               = "fav_exclude"
	FilterReasonName              = "name_exclude"
	FilterReasonDurationVideo     = "duration_video_exclude"
	FilterReasonDurationVideoPart = "duration_video_part_exclude"
	FilterReasonSize              = "size_exclude"
	FilterReasonMultiPartition    = "multi_partition_download_enabled"
)

// CheckPreEnqueue 是下载入队前的过滤链（审计决策 2/3）：
// 顺序：fav_time → fav → name（提前至入队前）→ duration_video → duration_video_part → size（大小可得时）。
// name_exclude 未配置时不阻断入队（记录告警并继续，保留执行期兜底）。
func (e *FilterEngine) CheckPreEnqueue(in DownloadFilterInput) FilterDecision {
	if e.ShouldExcludeByFavTime(in.FavTime, in.PubTime, in.Now) {
		return FilterDecision{Excluded: true, Reason: FilterReasonFavTime}
	}
	if e.ShouldExcludeByVideo(in.FavoriteIDs, in.SubscriptionIDs) {
		return FilterDecision{Excluded: true, Reason: FilterReasonFav}
	}
	if excluded, err := e.ShouldExcludeByName(in.Title); err != nil {
		e.logWarn("[过滤] name_exclude 未配置，跳过入队前名称过滤", "error", err)
	} else if excluded {
		return FilterDecision{Excluded: true, Reason: FilterReasonName}
	}
	if e.ShouldExcludeByDuration(in.TotalDuration) {
		return FilterDecision{Excluded: true, Reason: FilterReasonDurationVideo}
	}
	if e.ShouldExcludeByDurationPart(in.PartDuration) {
		return FilterDecision{Excluded: true, Reason: FilterReasonDurationVideoPart}
	}
	if in.SizeKnown && e.ShouldExcludeBySize(in.SizeBytes) {
		return FilterDecision{Excluded: true, Reason: FilterReasonSize}
	}
	return FilterDecision{}
}

// CheckExecution 是下载执行期的兜底过滤链：
// 顺序：name（执行期兜底）→ multi_partition（仅 page > 1 生效）→ size（大小可得时）。
// 对应对齐 PHP 执行期不重复检查 fav/fav_time/duration 的现状。
func (e *FilterEngine) CheckExecution(in DownloadFilterInput) FilterDecision {
	if excluded, err := e.ShouldExcludeByName(in.Title); err != nil {
		e.logWarn("[过滤] name_exclude 未配置，跳过执行期名称过滤", "error", err)
	} else if excluded {
		return FilterDecision{Excluded: true, Reason: FilterReasonName}
	}
	if in.Page > 1 && !e.multiPartitionEnabled(in.MultiPartitionSetting) {
		return FilterDecision{Excluded: true, Reason: FilterReasonMultiPartition}
	}
	if in.SizeKnown && e.ShouldExcludeBySize(in.SizeBytes) {
		return FilterDecision{Excluded: true, Reason: FilterReasonSize}
	}
	return FilterDecision{}
}

// multiPartitionEnabled 对齐 PHP 设置缺省值 "on"：
// 未提供设置（空串）视为默认 on；显式值严格比较 "on"。
func (e *FilterEngine) multiPartitionEnabled(setting string) bool {
	if setting == "" {
		return true
	}
	return IsMultiPartitionEnabled(setting)
}
