package media

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFakeScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatalf("write fake script: %v", err)
	}
	return path
}

func TestYTDLPDownloadWritesCookiesAndArgs(t *testing.T) {
	dir := t.TempDir()
	argsOut := filepath.Join(dir, "args.txt")
	bin := writeFakeScript(t, dir, "yt-dlp-fake", `printf '%s\n' "$@" > "`+argsOut+`"
echo "fake download output"
exit 0`)

	cookieFile := filepath.Join(dir, "storage", "app", "cookie.txt")
	d := NewYTDLP(YTDLPOptions{Binary: bin, CookieFile: cookieFile})
	res, err := d.DownloadVideo(context.Background(), "https://www.bilibili.com/video/BV1xx/", "/tmp/out.mp4", 1, "cookie-content-dummy")
	if err != nil {
		t.Fatalf("DownloadVideo err = %v", err)
	}
	if res.ExitCode != 0 || !res.CookieWritten || res.Args == nil {
		t.Fatalf("unexpected result %+v", res)
	}
	data, err := os.ReadFile(cookieFile)
	if err != nil {
		t.Fatalf("cookie file missing: %v", err)
	}
	if string(data) != "cookie-content-dummy" {
		t.Fatalf("cookie file content = %q", string(data))
	}
	if fi, err := os.Stat(cookieFile); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("cookie file perm = %v, err=%v, want 0600", fi.Mode().Perm(), err)
	}
	rawArgs, err := os.ReadFile(argsOut)
	if err != nil {
		t.Fatalf("read args: %v", err)
	}
	gotArgs := strings.Split(strings.TrimRight(string(rawArgs), "\n"), "\n")
	if strings.Join(gotArgs, "\x00") != strings.Join(res.Args, "\x00") {
		t.Fatalf("invoked args = %#v, want %#v", gotArgs, res.Args)
	}
	if !strings.Contains(res.Output, "fake download output") {
		t.Errorf("output = %q", res.Output)
	}
}

func TestYTDLPIgnoreCookiesSkipsCookieFile(t *testing.T) {
	dir := t.TempDir()
	argsOut := filepath.Join(dir, "args.txt")
	bin := writeFakeScript(t, dir, "yt-dlp-fake", `printf '%s\n' "$@" > "`+argsOut+`"
exit 0`)
	cookieFile := filepath.Join(dir, "cookie.txt")
	d := NewYTDLP(YTDLPOptions{Binary: bin, CookieFile: cookieFile, IgnoreCookies: true})
	res, err := d.DownloadAudio(context.Background(), "https://www.bilibili.com/audio/au123", "/tmp/au123.mp3", "ignored")
	if err != nil {
		t.Fatalf("DownloadAudio err = %v", err)
	}
	if res.CookieWritten {
		t.Error("ignore_cookies=true must not write cookie file")
	}
	if _, err := os.Stat(cookieFile); !os.IsNotExist(err) {
		t.Errorf("cookie file should not exist, stat err = %v", err)
	}
	rawArgs, _ := os.ReadFile(argsOut)
	for _, line := range strings.Split(string(rawArgs), "\n") {
		if strings.HasPrefix(line, "--cookies") {
			t.Fatalf("ignore_cookies=true must omit --cookies, args=%q", rawArgs)
		}
	}
}

func TestYTDLPFailure412Suspends(t *testing.T) {
	dir := t.TempDir()
	bin := writeFakeScript(t, dir, "yt-dlp-412", `echo "ERROR: unable to download: 412 Precondition Failed"
exit 1`)
	suspendedCalled := false
	d := NewYTDLP(YTDLPOptions{
		Binary:     bin,
		CookieFile: filepath.Join(dir, "cookie.txt"),
		OnSuspended: func(context.Context) {
			suspendedCalled = true
		},
	})
	res, err := d.DownloadVideo(context.Background(), "https://www.bilibili.com/video/BV1xx/", "/tmp/out.mp4", 1, "c")
	if err == nil {
		t.Fatal("expected DownloadError")
	}
	var dlErr *DownloadError
	if !errors.As(err, &dlErr) {
		t.Fatalf("err type = %T, want *DownloadError", err)
	}
	if !dlErr.Suspended || !res.Suspended || dlErr.ExitCode != 1 {
		t.Fatalf("dlErr = %+v, res = %+v", dlErr, res)
	}
	if !strings.HasPrefix(err.Error(), "下载异常:\n") {
		t.Errorf("error message = %q", err.Error())
	}
	if !suspendedCalled {
		t.Error("OnSuspended callback not invoked")
	}
}

func TestYTDLPTimeoutKillsProcessGroup(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "shell.pid")
	childFile := filepath.Join(dir, "child.pid")
	bin := writeFakeScript(t, dir, "yt-dlp-slow", `echo $$ > "`+pidFile+`"
sleep 30 &
echo $! > "`+childFile+`"
wait`)

	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	d := NewYTDLP(YTDLPOptions{Binary: bin, IgnoreCookies: true})
	_, err := d.DownloadVideo(ctx, "https://www.bilibili.com/video/BV1xx/", "/tmp/out.mp4", 1, "")
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want context.DeadlineExceeded", err)
	}
	shellPID := readPID(t, pidFile)
	childPID := readPID(t, childFile)
	waitPIDGone(t, shellPID, "yt-dlp shell")
	waitPIDGone(t, childPID, "yt-dlp child")
}
