package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/p4ccu/bili-bak/internal/service"
)

// downloadQueueTasks 处理 GET /api/download-queue/tasks：
// 按分类（danmaku/comments/cover/transcode）分页返回 go_jobs 任务进度与状态统计。
func (h *SystemToolsHandler) downloadQueueTasks(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.queue == nil {
		writeServerError(w)
		return
	}
	category := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("category")))
	if category == "" {
		category = "danmaku"
	}
	if _, ok := service.JobTaskCategoryTypes(category); !ok {
		writeAbortJSON(w, http.StatusBadRequest)
		return
	}
	statusRaw := strings.TrimSpace(r.URL.Query().Get("status"))
	if statusRaw == "" {
		statusRaw = "pending,running"
	}
	var statuses []string
	if statusRaw != "all" {
		statuses = append(statuses, statusRaw)
	}
	page := 1
	if v, ok := firstQueryValue(r.URL.Query(), "page"); ok {
		page = phpAtoi(v)
	}
	perPage := 30
	if v, ok := firstQueryValue(r.URL.Query(), "per_page"); ok {
		perPage = phpAtoi(v)
	}
	res, err := h.queue.ListJobTasks(r.Context(), category, statuses, page, perPage)
	if errors.Is(err, service.ErrUnknownJobTaskCategory) {
		writeAbortJSON(w, http.StatusBadRequest)
		return
	}
	if err != nil {
		writeServerError(w)
		return
	}
	if res.List == nil {
		res.List = make([]service.JobTaskItem, 0)
	}
	_ = WriteJSON(w, http.StatusOK, res)
}
