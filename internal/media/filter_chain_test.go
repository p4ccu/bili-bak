package media

import "testing"

func TestFilterChains(t *testing.T) {
	cfg := ParseFiltersConfig(map[string]any{
		"name_exclude":                map[string]any{"type": "contains", "contains": "付费"},
		"size_exclude":                map[string]any{"type": "custom", "custom_size": float64(1)},
		"duration_video_exclude":      map[string]any{"type": "30min"},
		"duration_video_part_exclude": map[string]any{"type": "custom", "custom_duration": float64(20)},
		"fav_time_exclude":            map[string]any{"type": "off"},
		"fav_exclude":                 map[string]any{"enabled": true, "selected": []any{float64(7)}},
	})
	eng := NewFilterEngine(cfg, FilterEngineOptions{})

	base := DownloadFilterInput{
		Title: "正常视频", Page: 1, TotalDuration: 100, PartDuration: 100,
		MultiPartitionSetting: "on",
	}

	// 入队前：fav_exclude
	in := base
	in.FavoriteIDs = []int64{7}
	if d := eng.CheckPreEnqueue(in); !d.Excluded || d.Reason != FilterReasonFav {
		t.Errorf("pre-enqueue fav decision = %+v", d)
	}
	// 入队前：name_exclude（提前至入队前）
	in = base
	in.Title = "付费教程"
	if d := eng.CheckPreEnqueue(in); !d.Excluded || d.Reason != FilterReasonName {
		t.Errorf("pre-enqueue name decision = %+v", d)
	}
	// 入队前：duration_video
	in = base
	in.TotalDuration = 1801
	if d := eng.CheckPreEnqueue(in); !d.Excluded || d.Reason != FilterReasonDurationVideo {
		t.Errorf("pre-enqueue duration decision = %+v", d)
	}
	// 入队前：duration_video_part
	in = base
	in.PartDuration = 1201
	if d := eng.CheckPreEnqueue(in); !d.Excluded || d.Reason != FilterReasonDurationVideoPart {
		t.Errorf("pre-enqueue duration part decision = %+v", d)
	}
	// 入队前：size（大小可得时）
	in = base
	in.SizeKnown = true
	in.SizeBytes = 2 * megabyte
	if d := eng.CheckPreEnqueue(in); !d.Excluded || d.Reason != FilterReasonSize {
		t.Errorf("pre-enqueue size decision = %+v", d)
	}
	// 大小未知时不得误排除
	in.SizeKnown = false
	if d := eng.CheckPreEnqueue(in); d.Excluded {
		t.Errorf("unknown size must not exclude: %+v", d)
	}
	if d := eng.CheckPreEnqueue(base); d.Excluded {
		t.Errorf("base should pass pre-enqueue: %+v", d)
	}

	// 执行期：name 兜底
	execIn := base
	execIn.Title = "付费教程"
	if d := eng.CheckExecution(execIn); !d.Excluded || d.Reason != FilterReasonName {
		t.Errorf("execution name decision = %+v", d)
	}
	// 执行期：multi_partition 仅 page > 1 生效
	execIn = base
	execIn.Page = 2
	execIn.MultiPartitionSetting = "off"
	if d := eng.CheckExecution(execIn); !d.Excluded || d.Reason != FilterReasonMultiPartition {
		t.Errorf("execution multi-part decision = %+v", d)
	}
	execIn.Page = 1
	if d := eng.CheckExecution(execIn); d.Excluded {
		t.Errorf("page 1 must not be blocked by multi-part off: %+v", d)
	}
	execIn = base
	execIn.Page = 2
	execIn.MultiPartitionSetting = "on"
	if d := eng.CheckExecution(execIn); d.Excluded {
		t.Errorf("multi-part on must pass page 2: %+v", d)
	}
	modeledOnDefault := execIn
	modeledOnDefault.MultiPartitionSetting = ""
	if d := eng.CheckExecution(modeledOnDefault); d.Excluded {
		t.Errorf("empty setting defaults to on: %+v", d)
	}
	// 执行期 size
	execIn = base
	execIn.SizeKnown = true
	execIn.SizeBytes = 2 * megabyte
	if d := eng.CheckExecution(execIn); !d.Excluded || d.Reason != FilterReasonSize {
		t.Errorf("execution size decision = %+v", d)
	}
}

func TestPreEnqueueMissingNameConfigDoesNotBlock(t *testing.T) {
	eng := NewFilterEngine(FiltersConfig{}, FilterEngineOptions{})
	in := DownloadFilterInput{Title: "任意标题", Page: 1, MultiPartitionSetting: "on"}
	if d := eng.CheckPreEnqueue(in); d.Excluded {
		t.Errorf("missing name_exclude must not block enqueue: %+v", d)
	}
	if d := eng.CheckExecution(in); d.Excluded {
		t.Errorf("missing name_exclude must not block execution: %+v", d)
	}
}
