package media

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/p4ccu/bili-bak/internal/logger"
)

// TranscodeStatus 是移动端转码结果状态。
type TranscodeStatus string

const (
	TranscodeStatusOK                   TranscodeStatus = "ok"
	TranscodeStatusSkippedSourceMissing TranscodeStatus = "skipped_source_missing"
	TranscodeStatusSkippedTargetExists  TranscodeStatus = "skipped_target_exists"
	TranscodeStatusFailed               TranscodeStatus = "failed"
)

// TranscoderOptions 是转码器依赖。
type TranscoderOptions struct {
	FFmpegPath string
	Runner     ProcessRunner
	PublicRoot string
	Logger     *logger.Logger
}

// Transcoder 执行移动端转码（_mobile.mp4）。
type Transcoder struct {
	ffmpegPath string
	runner     ProcessRunner
	publicRoot string
	log        *logger.Logger
}

// NewTranscoder 构造转码器。
func NewTranscoder(opts TranscoderOptions) *Transcoder {
	binary := strings.TrimSpace(opts.FFmpegPath)
	if binary == "" {
		binary = "ffmpeg"
	}
	runner := opts.Runner
	if runner == nil {
		runner = ExecRunner{}
	}
	return &Transcoder{ffmpegPath: binary, runner: runner, publicRoot: opts.PublicRoot, log: opts.Logger}
}

// TranscodeResult 是单次移动端转码结果。
type TranscodeResult struct {
	Status             TranscodeStatus
	SourcePath         string
	TargetPath         string
	TargetRelativePath string
	Args               []string
	Output             string
	ExitCode           int
	Err                error // 仅子进程启动失败/取消/超时
}

// TranscodeMobile 复刻 TranscodeVideoJob 的核心行为：
//   - 源文件不存在 → 跳过；
//   - 目标文件（`{source}_mobile.mp4`）已存在 → 跳过（不重复转码）；
//   - 执行 ffmpeg（失败仅记录日志，不重试、不删除半成品；成功由调用方回写 mobile_download_path）。
//
// mode 默认 cpu；未知 mode 按 cpu 模板（见 BuildFFmpegArgs）。
// attrs 为可选日志附加字段（如 video_id/bvid/title），会 merge 进错误日志。
func (t *Transcoder) TranscodeMobile(ctx context.Context, sourcePath, mode string, cfg TranscodeConfig, attrs ...any) TranscodeResult {
	if strings.TrimSpace(mode) == "" {
		mode = TranscodeModeCPU
	}
	targetPath := MobilePathFromSource(sourcePath)
	result := TranscodeResult{
		SourcePath:         sourcePath,
		TargetPath:         targetPath,
		TargetRelativePath: RelativeFromAbsolute(t.publicRoot, targetPath),
	}
	if !RegularFileExists(sourcePath) {
		result.Status = TranscodeStatusSkippedSourceMissing
		return result
	}
	if _, err := os.Stat(targetPath); err == nil {
		result.Status = TranscodeStatusSkippedTargetExists
		return result
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		result.Status = TranscodeStatusFailed
		result.Err = err
		t.logError("[视频转码] 创建目标目录失败", appendLogAttrs(attrs, "target", targetPath, "error", err)...)
		return result
	}

	args := BuildFFmpegArgs(mode, sourcePath, targetPath, cfg)
	result.Args = args
	out, err := t.runner.Run(ctx, CommandSpec{Name: t.ffmpegPath, Args: args})
	result.Output = out.Output
	result.ExitCode = out.ExitCode
	if err != nil {
		result.Status = TranscodeStatusFailed
		result.Err = err
		t.logError("[视频转码] 视频转码失败", appendLogAttrs(attrs, "source", sourcePath, "mode", mode, "error", err)...)
		return result
	}
	if out.ExitCode != 0 {
		result.Status = TranscodeStatusFailed
		t.logError("[视频转码] 视频转码失败", appendLogAttrs(attrs, "source", sourcePath, "mode", mode, "exit_code", out.ExitCode, "output", out.Output)...)
		return result
	}
	result.Status = TranscodeStatusOK
	return result
}

func (t *Transcoder) logError(msg string, args ...any) {
	if t != nil && t.log != nil {
		t.log.Error(msg, args...)
	}
}
