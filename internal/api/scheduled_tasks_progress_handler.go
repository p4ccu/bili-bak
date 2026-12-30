package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// SchedulerSnapshotProvider 是调度器运行态快照接口（*queue.Scheduler 满足）。
type SchedulerSnapshotProvider interface {
	Snapshot() []queue.TaskState
}

type scheduledTaskProgressSummary struct {
	Total      int `json:"total"`
	Enabled    int `json:"enabled"`
	Running    int `json:"running"`
	FailedLast int `json:"failed_last"`
}

type scheduledTaskProgressJSON struct {
	Key                string  `json:"key"`
	Name               string  `json:"name"`
	Description        string  `json:"description"`
	Enabled            bool    `json:"enabled"`
	Frequency          string  `json:"frequency"`
	Time               string  `json:"time"`
	Cron               string  `json:"cron"`
	WithoutOverlapping bool    `json:"without_overlapping"`
	GateSetting        string  `json:"gate_setting"`
	CurrentStatus      string  `json:"current_status"`
	Running            bool    `json:"running"`
	StartedAt          *string `json:"started_at"`
	ElapsedMs          *int64  `json:"elapsed_ms"`
	NextRun            *string `json:"next_run"`
	NextRunInSeconds   *int64  `json:"next_run_in_seconds"`
	LastStatus         string  `json:"last_status"`
	LastMessage        string  `json:"last_message"`
	LastRunAt          *string `json:"last_run_at"`
	LastFinishedAt     *string `json:"last_finished_at"`
	LastDurationMs     int64   `json:"last_duration_ms"`
	RunCount           int64   `json:"run_count"`
	SuccessCount       int64   `json:"success_count"`
	FailureCount       int64   `json:"failure_count"`
}

type scheduledTasksProgressResponse struct {
	Now                string                       `json:"now"`
	Timezone           string                       `json:"timezone"`
	SchedulerAvailable bool                         `json:"scheduler_available"`
	Summary            scheduledTaskProgressSummary `json:"summary"`
	Tasks              []scheduledTaskProgressJSON  `json:"tasks"`
}

func formatScheduledTime(t time.Time, loc *time.Location) *string {
	if t.IsZero() {
		return nil
	}
	if loc == nil {
		loc = storage.DefaultLocation()
	}
	v := t.In(loc).Format("2006-01-02 15:04:05")
	return &v
}

// scheduledTasksProgress 处理 GET /api/system/scheduled-tasks/progress：
// 返回 18 项定时任务的当前运行状态、最近执行结果、周期与下次执行时间。
func (h *SystemToolsHandler) scheduledTasksProgress(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.sys == nil {
		writeServerError(w)
		return
	}
	res, err := h.sys.GetScheduledTasks(r.Context())
	if err != nil {
		writeServerError(w)
		return
	}
	now := h.now()
	loc := storage.DefaultLocation()
	tz := ""
	if h.cfg != nil {
		tz = strings.TrimSpace(h.cfg.AppTimezone)
	}
	if tz == "" && loc != nil {
		tz = loc.String()
	}

	snapshots := map[string]queue.TaskState{}
	available := false
	if h.scheduler != nil {
		if provider, ok := h.scheduler.(SchedulerSnapshotProvider); ok {
			available = true
			for _, st := range provider.Snapshot() {
				snapshots[st.Key] = st
			}
		}
	}

	tasks := make([]scheduledTaskProgressJSON, 0, len(res.Tasks))
	summary := scheduledTaskProgressSummary{Total: len(res.Tasks)}
	for _, t := range res.Tasks {
		item := scheduledTaskProgressJSON{
			Key:           t.Key,
			Name:          t.Name,
			Description:   t.Description,
			Enabled:       t.Current.Enabled,
			Frequency:     t.Current.Frequency,
			Time:          t.Current.Time,
			CurrentStatus: queue.TaskStatusIdle,
			LastStatus:    queue.TaskStatusIdle,
		}
		item.Cron = t.Current.Cron
		if item.Cron == "" {
			if cronExpr, err := queue.CronFor(t.Current.Frequency, t.Current.Time); err == nil {
				item.Cron = cronExpr
			}
		}
		if st, ok := snapshots[t.Key]; ok {
			item.Enabled = st.Enabled
			if st.Frequency != "" {
				item.Frequency = st.Frequency
			}
			if st.Time != "" {
				item.Time = st.Time
			}
			if st.Cron != "" {
				item.Cron = st.Cron
			}
			item.WithoutOverlapping = st.WithoutOverlapping
			item.GateSetting = st.GateSetting
			item.Running = st.Running
			item.StartedAt = formatScheduledTime(st.StartedAt, loc)
			if st.Running && !st.StartedAt.IsZero() {
				elapsed := now.Sub(st.StartedAt).Milliseconds()
				if elapsed < 0 {
					elapsed = 0
				}
				item.ElapsedMs = &elapsed
			}
			if !st.NextRun.IsZero() {
				item.NextRun = formatScheduledTime(st.NextRun, loc)
				secs := int64(st.NextRun.Sub(now).Seconds())
				if secs < 0 {
					secs = 0
				}
				item.NextRunInSeconds = &secs
			}
			if st.LastStatus != "" {
				item.LastStatus = st.LastStatus
			}
			item.LastMessage = st.LastMessage
			item.LastRunAt = formatScheduledTime(st.LastRunAt, loc)
			item.LastFinishedAt = formatScheduledTime(st.LastFinishedAt, loc)
			item.LastDurationMs = st.LastDuration.Milliseconds()
			item.RunCount = st.RunCount
			item.SuccessCount = st.SuccessCount
			item.FailureCount = st.FailureCount
		}
		switch {
		case !item.Enabled:
			item.CurrentStatus = "disabled"
		case item.Running:
			item.CurrentStatus = queue.TaskStatusRunning
		default:
			item.CurrentStatus = queue.TaskStatusIdle
		}
		if item.Enabled {
			summary.Enabled++
		}
		if item.Running {
			summary.Running++
		}
		if item.LastStatus == queue.TaskStatusFailed {
			summary.FailedLast++
		}
		tasks = append(tasks, item)
	}

	nowText := now.In(loc).Format("2006-01-02 15:04:05")
	_ = WriteJSON(w, http.StatusOK, scheduledTasksProgressResponse{
		Now:                nowText,
		Timezone:           tz,
		SchedulerAvailable: available,
		Summary:            summary,
		Tasks:              tasks,
	})
}
