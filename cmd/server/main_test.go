package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/config"
	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/storage"
)

func copyTestFile(t *testing.T, src, dst string) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", src, err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		t.Fatalf("写入 %s 失败: %v", dst, err)
	}
}

func setupServerTestEnv(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "database.sqlite")
	commPath := filepath.Join(dir, "comments.sqlite")
	markerPath := filepath.Join(dir, "comments-db-split.json")
	copyTestFile(t, filepath.Join("..", "..", "testdata", "database_sample.sqlite"), mainPath)
	copyTestFile(t, filepath.Join("..", "..", "testdata", "comments_sample.sqlite"), commPath)
	copyTestFile(t, filepath.Join("..", "..", "testdata", "comments-db-split.json"), markerPath)

	appPath := filepath.Join(dir, "storage", "app")
	publicPath := filepath.Join(appPath, "public")
	for _, sub := range []string{"videos", "images", "danmaku", "medias"} {
		if err := os.MkdirAll(filepath.Join(publicPath, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(publicPath, "videos", "sample.mp4"), make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DB_DATABASE", mainPath)
	t.Setenv("COMMENTS_DB_DATABASE", commPath)
	t.Setenv("COMMENTS_DB_MARKER", markerPath)
	t.Setenv("STORAGE_APP_PATH", appPath)
	t.Setenv("STORAGE_PUBLIC_PATH", publicPath)
	t.Setenv("DANMAKU_PATH", filepath.Join(publicPath, "danmaku"))
	t.Setenv("HUMAN_READABLE_DIR", filepath.Join(publicPath, "medias"))
	t.Setenv("APP_TIMEZONE", "Asia/Shanghai")
	t.Setenv("APP_KEY", "test-key")
	t.Setenv("APP_VERSION", "1.0.0-test")
	t.Setenv("PORT", "0")
	t.Setenv("BILIBILI_IGNORE_COOKIES", "true")
	t.Setenv("SSO_ENABLED", "false")
	t.Setenv("PASSWORD_LOGIN_ENABLED", "false")

	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	time.Local = loc
	storage.SetDefaultLocation(loc)
}

func TestRunMainHelpAndList(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := runMain([]string{"--help"}, &out, &errOut); code != 0 {
		t.Fatalf("--help 退出码 = %d, stderr=%s", code, errOut.String())
	}
	for _, want := range []string{"共 29 条", "app:sync-media", "app:transcode-all", "app:api-key", "stats:send"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("--help 输出缺少 %q", want)
		}
	}
	out.Reset()
	if code := runMain([]string{"list"}, &out, &errOut); code != 0 {
		t.Fatalf("list 退出码 = %d, stderr=%s", code, errOut.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 29 {
		t.Errorf("list 行数 = %d, want 29", len(lines))
	}
}

func TestRunMainCLICommandAndExitCode(t *testing.T) {
	setupServerTestEnv(t)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := runMain([]string{"app:calculate-system-stats"}, &out, &errOut); code != 0 {
		t.Fatalf("CLI 命令退出码 = %d, stderr=%s", code, errOut.String())
	}
	db, err := storage.NewDBManager(storage.DBConfig{
		MainPath: cfg.DBPath, CommentsPath: cfg.CommentsDBPath, MarkerPath: cfg.CommentsDBMarker,
	})
	if err != nil {
		t.Fatalf("命令结束后重新打开数据库失败: %v", err)
	}
	defer db.Close()
	var value string
	if err := db.MainRead().QueryRow(`SELECT value FROM go_cache WHERE key = 'stat_favorite_lists'`).Scan(&value); err != nil {
		t.Fatalf("读取统计缓存失败: %v", err)
	}
	if value != "43" {
		t.Errorf("stat_favorite_lists = %q, want 43", value)
	}

	out.Reset()
	errOut.Reset()
	if code := runMain([]string{"no-such-command"}, &out, &errOut); code == 0 {
		t.Errorf("非法子命令应返回非 0 退出码")
	}
}

func TestServeStartupAndGracefulShutdown(t *testing.T) {
	setupServerTestEnv(t)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	log := logger.New(io.Discard, slog.LevelInfo)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan string, 1)
	done := make(chan error, 1)
	baseline := runtime.NumGoroutine()
	go func() { done <- serve(ctx, cfg, log, ready) }()

	var addr string
	select {
	case addr = <-ready:
	case <-time.After(8 * time.Second):
		cancel()
		t.Fatal("serve 未在超时内开始监听")
	}
	client := &http.Client{
		Timeout:   3 * time.Second,
		Transport: &http.Transport{DisableKeepAlives: true},
	}
	resp, err := client.Get("http://" + addr + "/up")
	if err != nil {
		cancel()
		t.Fatalf("GET /up 失败: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "OK" {
		t.Errorf("/up = %d %q", resp.StatusCode, string(body))
	}
	resp, err = client.Get("http://" + addr + "/api/system/info")
	if err != nil {
		cancel()
		t.Fatalf("GET /api/system/info 失败: %v", err)
	}
	var info map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		resp.Body.Close()
		cancel()
		t.Fatalf("解析 /api/system/info 失败: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("/api/system/info status = %d", resp.StatusCode)
	}
	if info["app_version"] != "1.0.0-test" || info["timezone"] != "Asia/Shanghai" {
		t.Errorf("/api/system/info = %v", info)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve 优雅停机返回错误: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("优雅停机超时（可能 goroutine/资源泄漏）")
	}

	// goroutine 泄漏检查（容忍运行时/测试框架的少量常驻 goroutine）
	deadline := time.Now().Add(3 * time.Second)
	for {
		now := runtime.NumGoroutine()
		if now <= baseline+6 {
			break
		}
		if time.Now().After(deadline) {
			t.Errorf("停机后 goroutine 未回落: baseline=%d now=%d", baseline, now)
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
}
