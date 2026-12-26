package jobs

// 任务 payload 结构体：字段名严格对齐 docs/refactor/rules/04_jobs_cron_ops.md §1.4
// 与 Phase 2 入队端（internal/service/comment_danmaku_service.go 等）。

type downloadVideoPayload struct {
	VideoPartID     int64 `json:"video_part_id"`
	DownloadQueueID int64 `json:"download_queue_id"`
}

type downloadAudioPayload struct {
	VideoID         int64 `json:"video_id"`
	DownloadQueueID int64 `json:"download_queue_id"`
}

type downloadCommentsPayload struct {
	VideoID   int64  `json:"video_id"`
	Limit     *int64 `json:"limit"`
	Sleep     int    `json:"sleep"`
	QueueName string `json:"queue_name"`
}

type downloadDanmakuPayload struct {
	VideoPartID  int64 `json:"video_part_id"`
	DelaySeconds int64 `json:"delay_seconds,omitempty"`
}

type downloadVideoTagsPayload struct {
	VideoID int64 `json:"video_id"`
}

type pullVideoInfoPayload struct {
	BVID    string `json:"bvid,omitempty"`
	VideoID int64  `json:"video_id,omitempty"`
}

type transcodeVideoPayload struct {
	VideoPartID int64  `json:"video_part_id"`
	Mode        string `json:"mode,omitempty"`
}

type downloadCoverPayload struct {
	URL       string `json:"url"`
	Type      string `json:"type"`
	ModelType string `json:"model_type"`
	ModelID   int64  `json:"model_id"`
}

type optimizeImagesPayload struct {
	Type    string `json:"type"`
	ModelID int64  `json:"model_id"`
}

type scanVideoLocalFilePayload struct {
	VideoPartID int64 `json:"video_part_id"`
	Download    bool  `json:"download"`
}
