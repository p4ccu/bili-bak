package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// CommandSpec 描述一次外部子进程调用。
type CommandSpec struct {
	Name string
	Args []string
	Dir  string
	Env  []string // nil 继承父进程环境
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

	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf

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
	res := ProcessResult{Output: buf.String()}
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

// 编译期断言：ExecRunner 满足 ProcessRunner。
var _ ProcessRunner = ExecRunner{}
