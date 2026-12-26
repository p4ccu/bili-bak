package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/go-chi/chi/v5"
)

type countingScheduler struct{ calls int }

func (c *countingScheduler) Reload(context.Context) error { c.calls++; return nil }

func TestSettingsSaveReloadsSchedulerWhenScheduledTasksChanged(t *testing.T) {
	env := newSysTestEnv(t, nil)
	reloader := &countingScheduler{}
	h := NewSystemToolsHandler(SystemToolsDeps{DB: env.db, Config: env.cfg, Logger: env.logger, Scheduler: reloader})
	r := chi.NewRouter()
	h.Register(r)
	payload := fullSettingsPayload()
	body, _ := json.Marshal(payload)
	rec := doSysRequest(t, r, http.MethodPost, "/api/settings", "application/json", string(body))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST settings = %d %s", rec.Code, rec.Body)
	}
	if reloader.calls != 1 {
		t.Fatalf("scheduler reload calls=%d want 1", reloader.calls)
	}
	// 不带 scheduled_tasks 的保存不触发 Reload
	delete(payload, "scheduled_tasks")
	body, _ = json.Marshal(payload)
	rec = doSysRequest(t, r, http.MethodPost, "/api/settings", "application/json", string(body))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST settings without scheduled_tasks = %d %s", rec.Code, rec.Body)
	}
	if reloader.calls != 1 {
		t.Fatalf("scheduler reload calls=%d after unchanged payload, want 1", reloader.calls)
	}
}
