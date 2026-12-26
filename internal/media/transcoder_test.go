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

func TestTranscoderSkipsMissingSourceAndExistingTarget(t *testing.T) {
	dir := t.TempDir()
	transcoder := NewTranscoder(TranscoderOptions{FFmpegPath: "/nonexistent/ffmpeg", PublicRoot: dir})
	cfg := DefaultTranscodeConfig()

	src := filepath.Join(dir, "videos", "123.part12345.mp4")
	res := transcoder.TranscodeMobile(context.Background(), src, TranscodeModeCPU, cfg)
	if res.Status != TranscodeStatusSkippedSourceMissing {
		t.Fatalf("missing source status = %q", res.Status)
	}
	if res.TargetRelativePath != "videos/123.part12345_mobile.mp4" {
		t.Errorf("target relative = %q", res.TargetRelativePath)
	}

	writeFile(t, src)
	writeFile(t, MobilePathFromSource(src))
	res = transcoder.TranscodeMobile(context.Background(), src, TranscodeModeCPU, cfg)
	if res.Status != TranscodeStatusSkippedTargetExists {
		t.Fatalf("existing target status = %q", res.Status)
	}
}

func TestTranscoderSuccessUsesCPUDefault(t *testing.T) {
	dir := t.TempDir()
	argsOut := filepath.Join(dir, "args.txt")
	ffmpeg := writeFakeScript(t, dir, "ffmpeg-fake", `for a in "$@"; do last="$a"; done
printf '%s\n' "$@" > "`+argsOut+`"
echo "fake transcode output"
echo fake > "$last"
exit 0`)

	publicRoot := filepath.Join(dir, "public")
	src := filepath.Join(publicRoot, "videos", "123.part12345.mp4")
	writeFile(t, src)
	transcoder := NewTranscoder(TranscoderOptions{FFmpegPath: ffmpeg, PublicRoot: publicRoot})

	cfg := TranscodeConfig{Quality: 26, Preset: "veryfast"}
	res := transcoder.TranscodeMobile(context.Background(), src, "", cfg)
	if res.Status != TranscodeStatusOK {
		t.Fatalf("status = %q, err = %v, output = %q", res.Status, res.Err, res.Output)
	}
	if res.TargetPath != filepath.Join(publicRoot, "videos", "123.part12345_mobile.mp4") {
		t.Errorf("target path = %q", res.TargetPath)
	}
	if res.TargetRelativePath != "videos/123.part12345_mobile.mp4" {
		t.Errorf("target relative = %q", res.TargetRelativePath)
	}
	if !RegularFileExists(res.TargetPath) {
		t.Errorf("target file not created")
	}
	raw, err := os.ReadFile(argsOut)
	if err != nil {
		t.Fatalf("read args: %v", err)
	}
	gotArgs := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	wantArgs := BuildFFmpegArgs(TranscodeModeCPU, src, res.TargetPath, cfg)
	if strings.Join(gotArgs, "\x00") != strings.Join(wantArgs, "\x00") {
		t.Fatalf("args = %#v, want %#v", gotArgs, wantArgs)
	}
}

func TestTranscoderFailureLogsAndKeepsPartial(t *testing.T) {
	dir := t.TempDir()
	ffmpeg := writeFakeScript(t, dir, "ffmpeg-fail", `for a in "$@"; do last="$a"; done
echo partial > "$last"
echo "transcode failed output"
exit 1`)
	publicRoot := filepath.Join(dir, "public")
	src := filepath.Join(publicRoot, "videos", "123.part12345.mp4")
	writeFile(t, src)
	transcoder := NewTranscoder(TranscoderOptions{FFmpegPath: ffmpeg, PublicRoot: publicRoot})

	res := transcoder.TranscodeMobile(context.Background(), src, TranscodeModeQSV, DefaultTranscodeConfig())
	if res.Status != TranscodeStatusFailed {
		t.Fatalf("status = %q, want failed", res.Status)
	}
	if res.ExitCode != 1 || !strings.Contains(res.Output, "transcode failed output") {
		t.Errorf("unexpected result %+v", res)
	}
	if res.Err != nil {
		t.Errorf("non-zero exit should be logged only, Err = %v", res.Err)
	}
	// 半成品不删除（现状保留）
	if !RegularFileExists(res.TargetPath) {
		t.Error("partial target should not be removed (legacy behavior)")
	}
	if !strings.Contains(strings.Join(res.Args, " "), "-hwaccel qsv") {
		t.Errorf("qsv args missing hwaccel: %v", res.Args)
	}
}

func TestTranscoderTimeoutKillsProcessGroup(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "shell.pid")
	childFile := filepath.Join(dir, "child.pid")
	ffmpeg := writeFakeScript(t, dir, "ffmpeg-slow", `echo $$ > "`+pidFile+`"
sleep 30 &
echo $! > "`+childFile+`"
wait`)
	publicRoot := filepath.Join(dir, "public")
	src := filepath.Join(publicRoot, "videos", "123.part12345.mp4")
	writeFile(t, src)
	transcoder := NewTranscoder(TranscoderOptions{FFmpegPath: ffmpeg, PublicRoot: publicRoot})

	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	res := transcoder.TranscodeMobile(ctx, src, TranscodeModeCPU, DefaultTranscodeConfig())
	if res.Status != TranscodeStatusFailed {
		t.Fatalf("status = %q, want failed", res.Status)
	}
	if !errors.Is(res.Err, context.DeadlineExceeded) {
		t.Fatalf("Err = %v, want context.DeadlineExceeded", res.Err)
	}
	shellPID := readPID(t, pidFile)
	childPID := readPID(t, childFile)
	waitPIDGone(t, shellPID, "ffmpeg shell")
	waitPIDGone(t, childPID, "ffmpeg child")
}
