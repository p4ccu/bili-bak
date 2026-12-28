package media

import (
	"strings"
	"testing"
)

func TestBuildFFmpegArgsTemplates(t *testing.T) {
	src := "/app/storage/app/public/videos/123.part12345.mp4"
	dst := "/app/storage/app/public/videos/123.part12345_mobile.mp4"
	cases := []struct {
		name string
		mode string
		cfg  TranscodeConfig
		want []string
	}{
		{
			name: "cpu default",
			mode: TranscodeModeCPU,
			cfg:  TranscodeConfig{Quality: 26, Preset: "veryfast"},
			want: []string{"-y", "-i", src, "-c:v", "libx264", "-crf", "26", "-preset", "veryfast", "-pix_fmt", "yuv420p",
				"-c:a", "aac", "-b:a", "128k", "-ac", "2", "-movflags", "+faststart", dst},
		},
		{
			name: "qsv",
			mode: TranscodeModeQSV,
			cfg:  TranscodeConfig{Quality: 26, Preset: "veryfast"},
			want: []string{"-y", "-hwaccel", "qsv", "-i", src, "-c:v", "h264_qsv",
				"-global_quality", "26", "-preset", "veryfast", "-pix_fmt", "yuv420p",
				"-c:a", "aac", "-b:a", "128k", "-ac", "2", "-movflags", "+faststart", dst},
		},
		{
			name: "nvenc",
			mode: TranscodeModeNVENC,
			cfg:  TranscodeConfig{Quality: 30, Preset: "p5"},
			want: []string{"-y", "-hwaccel", "cuda", "-i", src, "-c:v", "h264_nvenc",
				"-preset", "p5", "-cq", "30", "-pix_fmt", "yuv420p",
				"-c:a", "aac", "-b:a", "128k", "-ac", "2", "-movflags", "+faststart", dst},
		},
		{
			name: "qsv rejects p preset",
			mode: TranscodeModeQSV,
			cfg:  TranscodeConfig{Quality: 24, Preset: "p5"},
			want: []string{"-y", "-hwaccel", "qsv", "-i", src, "-c:v", "h264_qsv",
				"-global_quality", "24", "-preset", "veryfast", "-pix_fmt", "yuv420p",
				"-c:a", "aac", "-b:a", "128k", "-ac", "2", "-movflags", "+faststart", dst},
		},
		{
			name: "cpu keeps ultrafast",
			mode: TranscodeModeCPU,
			cfg:  TranscodeConfig{Quality: 20, Preset: "ultrafast"},
			want: []string{"-y", "-i", src, "-c:v", "libx264", "-crf", "20", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
				"-c:a", "aac", "-b:a", "128k", "-ac", "2", "-movflags", "+faststart", dst},
		},
		{
			name: "nvenc rejects veryfast",
			mode: TranscodeModeNVENC,
			cfg:  TranscodeConfig{Quality: 26, Preset: "veryfast"},
			want: []string{"-y", "-hwaccel", "cuda", "-i", src, "-c:v", "h264_nvenc",
				"-preset", "p4", "-cq", "26", "-pix_fmt", "yuv420p",
				"-c:a", "aac", "-b:a", "128k", "-ac", "2", "-movflags", "+faststart", dst},
		},
		{
			name: "unknown mode falls back to cpu",
			mode: "weird",
			cfg:  TranscodeConfig{Quality: 26, Preset: "slow"},
			want: []string{"-y", "-i", src, "-c:v", "libx264", "-crf", "26", "-preset", "slow", "-pix_fmt", "yuv420p",
				"-c:a", "aac", "-b:a", "128k", "-ac", "2", "-movflags", "+faststart", dst},
		},
	}
	for _, tc := range cases {
		got := BuildFFmpegArgs(tc.mode, src, dst, tc.cfg)
		if strings.Join(got, "\x00") != strings.Join(tc.want, "\x00") {
			t.Errorf("%s:\n got  %#v\n want %#v", tc.name, got, tc.want)
		}
	}
}

func TestParseTranscodeConfig(t *testing.T) {
	def := ParseTranscodeConfig(nil)
	if def.Hwaccel != "auto" || def.Quality != 26 || def.Preset != "veryfast" {
		t.Fatalf("default config = %+v", def)
	}
	cfg := ParseTranscodeConfig(map[string]any{
		"hwaccel": "QSV",
		"quality": float64(30),
		"preset":  "fast",
	})
	if cfg.Hwaccel != "qsv" || cfg.Quality != 30 || cfg.Preset != "fast" {
		t.Fatalf("parsed config = %+v", cfg)
	}
	// quality 0 是合法值（min:0）
	zero := ParseTranscodeConfig(map[string]any{"quality": float64(0)})
	if zero.Quality != 0 {
		t.Fatalf("quality 0 should be preserved, got %+v", zero)
	}
	// 非法类型保留默认
	bad := ParseTranscodeConfig(map[string]any{"quality": "abc", "preset": "", "hwaccel": ""})
	if bad.Quality != 26 || bad.Preset != "veryfast" || bad.Hwaccel != "auto" {
		t.Fatalf("bad types config = %+v", bad)
	}
}
