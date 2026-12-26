package media

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestExecRunnerCapturesOutputAndExitCode(t *testing.T) {
	runner := ExecRunner{}
	res, err := runner.Run(context.Background(), CommandSpec{
		Name: "sh",
		Args: []string{"-c", `echo hello; echo err 1>&2`},
	})
	if err != nil {
		t.Fatalf("Run err = %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("exit code = %d, want 0", res.ExitCode)
	}
	if !strings.Contains(res.Output, "hello") || !strings.Contains(res.Output, "err") {
		t.Fatalf("combined output = %q, want both stdout and stderr", res.Output)
	}

	res, err = runner.Run(context.Background(), CommandSpec{
		Name: "sh",
		Args: []string{"-c", `echo boom; exit 3`},
	})
	if err != nil {
		t.Fatalf("non-zero exit should not be an error, got %v", err)
	}
	if res.ExitCode != 3 {
		t.Fatalf("exit code = %d, want 3", res.ExitCode)
	}
	if !strings.Contains(res.Output, "boom") {
		t.Fatalf("output = %q, want to contain boom", res.Output)
	}
}

func TestExecRunnerStartFailure(t *testing.T) {
	runner := ExecRunner{}
	if _, err := runner.Run(context.Background(), CommandSpec{Name: "/nonexistent/binary-xyz"}); err == nil {
		t.Fatal("expected start failure error for missing binary")
	}
}

func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func readPID(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		data, err := os.ReadFile(path)
		if err == nil {
			if pid, perr := strconv.Atoi(strings.TrimSpace(string(data))); perr == nil && pid > 0 {
				return pid
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("读取 pid 文件超时 %s: %v", path, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func waitPIDGone(t *testing.T, pid int, label string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for pidAlive(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("%s 进程 %d 仍存活（进程组未被清理）", label, pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestExecRunnerTimeoutKillsProcessGroup(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "shell.pid")
	childFile := filepath.Join(dir, "child.pid")
	script := `echo $$ > "$1"; sleep 30 & echo $! > "$2"; wait`

	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()

	start := time.Now()
	res, err := ExecRunner{}.Run(ctx, CommandSpec{
		Name: "sh",
		Args: []string{"-c", script, "sh", pidFile, childFile},
	})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("expected timeout error, got result %+v", res)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("timeout took too long: %v", elapsed)
	}

	shellPID := readPID(t, pidFile)
	childPID := readPID(t, childFile)
	waitPIDGone(t, shellPID, "shell")
	waitPIDGone(t, childPID, "child")
}

func TestExecRunnerContextCancelKillsProcessGroup(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "shell.pid")
	script := `echo $$ > "$1"; sleep 30`

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := ExecRunner{}.Run(ctx, CommandSpec{
			Name: "sh",
			Args: []string{"-c", script, "sh", pidFile},
		})
		done <- err
	}()

	pid := waitForPIDFile(pidFile, 3*time.Second)
	if pid <= 0 {
		cancel()
		t.Fatal("进程未写出 pid 文件")
	}
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("等待被取消的子进程退出超时")
	}
	waitPIDGone(t, pid, "shell")
}

func waitForPIDFile(path string, timeout time.Duration) int {
	deadline := time.Now().Add(timeout)
	for {
		if data, err := os.ReadFile(path); err == nil {
			if pid, perr := strconv.Atoi(strings.TrimSpace(string(data))); perr == nil && pid > 0 {
				return pid
			}
		}
		if time.Now().After(deadline) {
			return 0
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestKillProcessGroupNoSuchGroup(t *testing.T) {
	if err := KillProcessGroup(99999999, syscall.SIGKILL); err != nil {
		t.Fatalf("unknown group should be ignored, got %v", err)
	}
	if err := KillProcessGroup(0, syscall.SIGKILL); err != nil {
		t.Fatalf("non-positive pid should be ignored, got %v", err)
	}
}
