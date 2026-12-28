package media

import (
	"context"
	"math"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseYTDLPProgressLine(t *testing.T) {
	cases := []struct {
		line   string
		pct    float64
		speed  int64
		wantOK bool
	}{
		{
			line: "[download]  12.3% of  10.00MiB at  1.23MiB/s ETA 00:12",
			pct:  12.3, speed: 1289748, wantOK: true,
		},
		{
			line: "[download]   0.0% of ~ 10.00MiB at Unknown B/s ETA Unknown (frag 0/10)",
			pct:  0, speed: 0, wantOK: true,
		},
		{
			line: "[download] 100% of 5.00MiB in 00:03",
			pct:  100, speed: 0, wantOK: true,
		},
		{
			line: "[download]  45.6% of 100.00MiB at  512.00KiB/s ETA 00:10",
			pct:  45.6, speed: 512 * 1024, wantOK: true,
		},
		{
			line: "[info] Destination: /tmp/x.mp4", wantOK: false,
		},
	}
	for _, tc := range cases {
		pct, speed, ok := ParseYTDLPProgressLine(tc.line)
		if ok != tc.wantOK {
			t.Fatalf("%q: ok=%v want %v", tc.line, ok, tc.wantOK)
		}
		if !tc.wantOK {
			continue
		}
		if math.Abs(pct-tc.pct) > 0.001 {
			t.Errorf("%q: pct=%v want %v", tc.line, pct, tc.pct)
		}
		if tc.speed == 0 {
			if speed != 0 {
				t.Errorf("%q: speed=%d want 0", tc.line, speed)
			}
		} else if math.Abs(float64(speed-tc.speed)) > 2 {
			t.Errorf("%q: speed=%d want ~%d", tc.line, speed, tc.speed)
		}
	}
}

func TestExecRunnerOnLineStreaming(t *testing.T) {
	var lines []string
	res, err := ExecRunner{}.Run(context.Background(), CommandSpec{
		Name: "sh",
		Args: []string{"-c", `printf 'hello\r[download] 50.0%% of 10MiB at 1.00MiB/s\rworld\nfinal'`},
		OnLine: func(line string) {
			lines = append(lines, line)
		},
	})
	if err != nil {
		t.Fatalf("Run err: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("exit=%d", res.ExitCode)
	}
	joined := strings.Join(lines, "\n")
	for _, want := range []string{"hello", "[download] 50.0% of 10MiB at 1.00MiB/s", "world", "final"} {
		if !strings.Contains(joined, want) {
			t.Errorf("OnLine 缺少 %q; lines=%v", want, lines)
		}
	}
	if !strings.Contains(res.Output, "final") || !strings.Contains(res.Output, "hello") {
		t.Errorf("Output 应保留完整输出, got %q", res.Output)
	}
}

func TestYTDLPDownloadReportsProgressToTracker(t *testing.T) {
	dir := t.TempDir()
	tracker := NewDownloadProgressTracker()
	var observed []DownloadProgress
	runner := runnerFunc(func(ctx context.Context, spec CommandSpec) (ProcessResult, error) {
		if spec.OnLine == nil {
			return ProcessResult{ExitCode: 1, Output: "no OnLine callback"}, nil
		}
		spec.OnLine("[download]  12.3% of  10.00MiB at  1.23MiB/s ETA 00:12")
		spec.OnLine("[download]  55.0% of  10.00MiB at  2.00MiB/s ETA 00:03")
		if p, ok := tracker.Get(77); ok {
			observed = append(observed, p)
		}
		return ProcessResult{ExitCode: 0, Output: "done"}, nil
	})
	yt := NewYTDLP(YTDLPOptions{
		Binary: "yt-dlp", CookieFile: filepath.Join(dir, "cookie.txt"), IgnoreCookies: true,
		Runner: runner, Progress: tracker,
	})
	_, err := yt.Download(context.Background(), DownloadRequest{
		Kind: DownloadKindVideo, URL: "https://example.com/v", SavePath: filepath.Join(dir, "out.mp4"),
		Page: 1, TrackKey: 77,
	})
	if err != nil {
		t.Fatalf("Download err: %v", err)
	}
	if len(observed) != 1 {
		t.Fatalf("应观察到 1 次进度快照, got %v", observed)
	}
	if math.Abs(observed[0].Percent-55.0) > 0.001 || math.Abs(float64(observed[0].Speed-int64(2*1024*1024))) > 2 {
		t.Fatalf("进度快照错误: %+v", observed[0])
	}
	if _, ok := tracker.Get(77); ok {
		t.Fatal("下载结束后应清理进度条目")
	}
}

type runnerFunc func(ctx context.Context, spec CommandSpec) (ProcessResult, error)

func (f runnerFunc) Run(ctx context.Context, spec CommandSpec) (ProcessResult, error) {
	return f(ctx, spec)
}
