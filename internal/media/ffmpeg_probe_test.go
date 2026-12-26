package media

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDeviceProbeDetectMode(t *testing.T) {
	dir := t.TempDir()
	nvidia := filepath.Join(dir, "nvidia0")
	dri := filepath.Join(dir, "dri")
	writeFile(t, nvidia)
	if err := os.MkdirAll(dri, 0o755); err != nil {
		t.Fatalf("mkdir dri: %v", err)
	}

	// 两者都存在时 nvenc 优先（PHP 先判断 /dev/nvidia0）
	if got := (DeviceProbe{NvidiaDevice: nvidia, DRIDir: dri}).DetectMode(); got != TranscodeModeNVENC {
		t.Errorf("both present => %q, want nvenc", got)
	}
	if got := (DeviceProbe{NvidiaDevice: filepath.Join(dir, "missing"), DRIDir: dri}).DetectMode(); got != TranscodeModeQSV {
		t.Errorf("dri only => %q, want qsv", got)
	}
	notDir := filepath.Join(dir, "not-a-dir")
	writeFile(t, notDir)
	if got := (DeviceProbe{NvidiaDevice: filepath.Join(dir, "missing"), DRIDir: notDir}).DetectMode(); got != TranscodeModeCPU {
		t.Errorf("dri path is file => %q, want cpu", got)
	}
	if got := (DeviceProbe{NvidiaDevice: filepath.Join(dir, "missing"), DRIDir: filepath.Join(dir, "missing-dri")}).DetectMode(); got != TranscodeModeCPU {
		t.Errorf("none => %q, want cpu", got)
	}
}

func TestResolveTranscodeAllMode(t *testing.T) {
	dir := t.TempDir()
	nvidia := filepath.Join(dir, "nvidia0")
	dri := filepath.Join(dir, "dri")
	writeFile(t, nvidia)
	if err := os.MkdirAll(dri, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	probeNvenc := DeviceProbe{NvidiaDevice: nvidia, DRIDir: dri}
	probeQSV := DeviceProbe{NvidiaDevice: filepath.Join(dir, "no-nvidia"), DRIDir: dri}
	probeNone := DeviceProbe{NvidiaDevice: filepath.Join(dir, "no-nvidia"), DRIDir: filepath.Join(dir, "no-dri")}

	cases := []struct {
		name    string
		option  string
		config  string
		probe   DeviceProbe
		want    string
		wantErr bool
	}{
		{"default cpu ignores config", "cpu", "qsv", probeNvenc, TranscodeModeCPU, false},
		{"explicit qsv ignores config", "qsv", "cpu", probeNvenc, TranscodeModeQSV, false},
		{"explicit nvenc", "nvenc", "cpu", probeNone, TranscodeModeNVENC, false},
		{"auto reads config qsv", "auto", "qsv", probeNvenc, TranscodeModeQSV, false},
		{"auto config auto probes nvenc", "auto", "auto", probeNvenc, TranscodeModeNVENC, false},
		{"auto config auto probes qsv", "auto", "auto", probeQSV, TranscodeModeQSV, false},
		{"auto config auto probes cpu", "auto", "auto", probeNone, TranscodeModeCPU, false},
		{"auto config empty probes cpu", "auto", "", probeNone, TranscodeModeCPU, false},
		{"empty option behaves auto", "", "auto", probeQSV, TranscodeModeQSV, false},
		{"auto config cuda rejected", "auto", "cuda", probeNone, "", true},
		{"unknown option rejected", "rocm", "", probeNone, "", true},
	}
	for _, tc := range cases {
		got, err := ResolveTranscodeAllMode(tc.option, tc.config, tc.probe)
		if tc.wantErr {
			if err == nil {
				t.Errorf("%s: expected error, got %q", tc.name, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: unexpected error %v", tc.name, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
	if DefaultTranscodeAllHWAccel != "cpu" {
		t.Errorf("transcode-all default must remain cpu, got %q", DefaultTranscodeAllHWAccel)
	}
}
