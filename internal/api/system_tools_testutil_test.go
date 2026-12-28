package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/config"
	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/storage"
)

type sysTestEnv struct {
	t            *testing.T
	dir          string
	cfg          *config.Config
	db           *storage.DBManager
	logger       *logger.Logger
	tickets      *TicketManager
	router       http.Handler
	storageRoot  string
	mainPath     string
	commentsPath string
	markerPath   string
}

func newSysTestEnv(t *testing.T, mutate func(*config.Config)) *sysTestEnv {
	t.Helper()
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "database.sqlite")
	commentsPath := filepath.Join(dir, "comments.sqlite")
	markerPath := filepath.Join(dir, "comments-db-split.json")
	favSubCopyFile(t, filepath.Join("..", "..", "testdata", "database_sample.sqlite"), mainPath)
	favSubCopyFile(t, filepath.Join("..", "..", "testdata", "comments_sample.sqlite"), commentsPath)
	favSubCopyFile(t, filepath.Join("..", "..", "testdata", "comments-db-split.json"), markerPath)

	storageRoot := filepath.Join(dir, "storage")
	appPath := filepath.Join(storageRoot, "app")
	publicPath := filepath.Join(appPath, "public")
	for _, d := range []string{"videos", "images", "danmaku"} {
		if err := os.MkdirAll(filepath.Join(publicPath, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(publicPath, "videos", "sample.mp4"), make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(publicPath, "images", "sample.webp"), make([]byte, 2048), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(storageRoot, "logs"), 0o755); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{
		Port:                  "8081",
		AppKey:                "test-app-key",
		AppTimezone:           "Asia/Shanghai",
		AppVersion:            "1.2.3",
		DBPath:                mainPath,
		CommentsDBPath:        commentsPath,
		CommentsDBMarker:      markerPath,
		StorageAppPath:        appPath,
		StoragePublicPath:     publicPath,
		DanmakuPath:           filepath.Join(publicPath, "danmaku"),
		SSOScope:              "openid profile email",
		SSOTicketTTLHours:     24,
		PasswordLoginTTLHours: 24,
		PasswordLoginFile:     filepath.Join(dir, "password-login.txt"),
		LocalPasswordFile:     filepath.Join(dir, "sso-local-password.txt"),
		APIKeyFile:            filepath.Join(dir, "api-key.txt"),
		CookiePushKeyFile:     filepath.Join(dir, "cookie-push-key.txt"),
	}
	if mutate != nil {
		mutate(cfg)
	}
	db, err := storage.NewDBManager(storage.DBConfig{
		MainPath: cfg.DBPath, CommentsPath: cfg.CommentsDBPath, MarkerPath: cfg.CommentsDBMarker,
	})
	if err != nil {
		t.Fatalf("NewDBManager: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.EnsureOperationalTables(context.Background()); err != nil {
		t.Fatalf("EnsureOperationalTables: %v", err)
	}
	log := logger.New(io.Discard, slog.LevelInfo)
	tickets := NewTicketManager(cfg.AppKey)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	router := NewRouter(RouterDeps{Cfg: cfg, Logger: log, Tickets: tickets, DB: db, Context: ctx})
	return &sysTestEnv{
		t: t, dir: dir, cfg: cfg, db: db, logger: log, tickets: tickets, router: router,
		storageRoot: storageRoot, mainPath: mainPath, commentsPath: commentsPath, markerPath: markerPath,
	}
}

func (e *sysTestEnv) request(method, target, contentType, body string) *httptestResponse {
	return doSysRequest(e.t, e.router, method, target, contentType, body)
}

func (e *sysTestEnv) requestAuthed(method, target, contentType, body string) *httptestResponse {
	e.t.Helper()
	ticket := e.tickets.Make("u-1", "用户", "u@example.com", 24, "")
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.AddCookie(&http.Cookie{Name: TicketCookieName, Value: ticket})
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return &httptestResponse{Code: rec.Code, Header: rec.Header(), Body: rec.Body.Bytes()}
}

type httptestResponse struct {
	Code   int
	Header http.Header
	Body   []byte
}

func (r *httptestResponse) JSON(t *testing.T) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(r.Body, &out); err != nil {
		t.Fatalf("响应不是 JSON 对象: %v body=%s", err, string(r.Body))
	}
	return out
}

func doSysRequest(t *testing.T, h http.Handler, method, target, contentType, body string) *httptestResponse {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return &httptestResponse{Code: rec.Code, Header: rec.Header(), Body: rec.Body.Bytes()}
}

func (e *sysTestEnv) queryInt(query string, args ...any) int64 {
	e.t.Helper()
	var n int64
	if err := e.db.MainRead().QueryRow(query, args...).Scan(&n); err != nil {
		e.t.Fatalf("query %q: %v", query, err)
	}
	return n
}

func waitForCondition(t *testing.T, timeout time.Duration, fn func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return fn()
}

func (e *sysTestEnv) queryString(query string, args ...any) sql.NullString {
	e.t.Helper()
	var s sql.NullString
	if err := e.db.MainRead().QueryRow(query, args...).Scan(&s); err != nil {
		e.t.Fatalf("query %q: %v", query, err)
	}
	return s
}
