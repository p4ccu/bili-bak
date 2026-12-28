package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// CommandSpec 描述一次外部子进程调用。
type CommandSpec struct {
	Name string
	Args []string
	Dir  string
	Env  []string // nil 继承父进程环境
	// OnLine 非空时，子进程输出会按 \r / \n 切分为行实时回调（用于解析 yt-dlp 进度）；
	// 完整输出仍合并保存在 ProcessResult.Output 中。
	OnLine func(line string)
}

// ProcessResult 是子进程执行结果（stdout+stderr 合并捕获，对齐 PHP exec($cmd.' 2>&1')）。
type ProcessResult struct {
	Output   string
	ExitCode int
}

// ProcessRunner 抽象子进程执行，便于测试注入假脚本或桩实现。
type ProcessRunner interface {
	Run(ctx context.Context, spec CommandSpec) (ProcessResult, error)
}

// ExecRunner 是默认实现：exec.CommandContext + Setpgid，取消/超时时向负 PGID 发送信号
// 杀死整个进程组（含子进程），防止僵尸进程（红线 5）。
type ExecRunner struct {
	// WaitDelay 是进程被杀后等待输出管道关闭的上限；<=0 时默认 2s。
	WaitDelay time.Duration
}

// NewProcessGroupAttr 返回设置独立进程组的 SysProcAttr。
func NewProcessGroupAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true}
}

// KillProcessGroup 向进程组（负 PGID）发送信号；进程组已不存在时视为成功。
func KillProcessGroup(pid int, sig syscall.Signal) error {
	if pid <= 0 {
		return nil
	}
	err := syscall.Kill(-pid, sig)
	if err == nil || errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

// Run 执行子进程：
//   - 启动失败/上下文取消/超时返回 error（并保证进程组已被杀）；
//   - 进程正常退出但退出码非 0 时返回 nil error，退出码在 ProcessResult.ExitCode。
func (r ExecRunner) Run(ctx context.Context, spec CommandSpec) (ProcessResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(spec.Name) == "" {
		return ProcessResult{}, errors.New("media: 子进程名称为空")
	}
	cmd := exec.CommandContext(ctx, spec.Name, spec.Args...)
	cmd.Dir = spec.Dir
	cmd.Env = spec.Env
	cmd.SysProcAttr = NewProcessGroupAttr()

	var (
		buf     bytes.Buffer
		lineOut *lineStreamWriter
	)
	if spec.OnLine != nil {
		lineOut = &lineStreamWriter{onLine: spec.OnLine}
		cmd.Stdout = lineOut
		cmd.Stderr = lineOut
	} else {
		cmd.Stdout = &buf
		cmd.Stderr = &buf
	}

	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return KillProcessGroup(cmd.Process.Pid, syscall.SIGKILL)
	}
	delay := r.WaitDelay
	if delay <= 0 {
		delay = 2 * time.Second
	}
	cmd.WaitDelay = delay

	err := cmd.Run()
	res := ProcessResult{}
	if lineOut != nil {
		lineOut.Flush()
		res.Output = lineOut.Output()
	} else {
		res.Output = buf.String()
	}
	if cmd.ProcessState != nil {
		res.ExitCode = cmd.ProcessState.ExitCode()
	}
	if err == nil {
		return res, nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return res, fmt.Errorf("media: 子进程被取消/超时: %w", ctxErr)
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if res.ExitCode == 0 {
			res.ExitCode = exitErr.ExitCode()
		}
		return res, nil
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		// 进程已退出但后代仍占用输出管道：ProcessState 有效，按退出码处理。
		if cmd.ProcessState != nil {
			return res, nil
		}
	}
	return res, fmt.Errorf("media: 子进程启动/执行失败: %w", err)
}

// lineStreamWriter 是并发安全的 io.Writer：保存完整输出并按 \r / \n 切分行实时回调。
type lineStreamWriter struct {
	mu      sync.Mutex
	out     bytes.Buffer
	pending []byte
	onLine  func(string)
}

func (w *lineStreamWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	w.mu.Lock()
	_, _ = w.out.Write(p)
	data := make([]byte, 0, len(w.pending)+len(p))
	data = append(data, w.pending...)
	data = append(data, p...)
	lines := make([]string, 0, 4)
	start := 0
	for i := 0; i < len(data); i++ {
		if data[i] == '\n' || data[i] == '\r' {
			if seg := strings.TrimSpace(string(data[start:i])); seg != "" {
				lines = append(lines, seg)
			}
			start = i + 1
		}
	}
	w.pending = append([]byte(nil), data[start:]...)
	cb := w.onLine
	w.mu.Unlock()
	if cb != nil {
		for _, line := range lines {
			cb(line)
		}
	}
	return len(p), nil
}

func (w *lineStreamWriter) Flush() {
	w.mu.Lock()
	if len(w.pending) == 0 {
		w.mu.Unlock()
		return
	}
	line := strings.TrimSpace(string(w.pending))
	w.pending = nil
	cb := w.onLine
	w.mu.Unlock()
	if cb != nil && line != "" {
		cb(line)
	}
}

func (w *lineStreamWriter) Output() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.out.String()
}

// 编译期断言：ExecRunner 满足 ProcessRunner。
var _ ProcessRunner = ExecRunner{}
