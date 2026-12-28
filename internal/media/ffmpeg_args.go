package media

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

const (
	// HWAccelAuto / HWAccelCPU / HWAccelCUDA / HWAccelQSV 对应 transcode_config.hwaccel。
	HWAccelAuto = "auto"
	HWAccelCPU  = "cpu"
	HWAccelCUDA = "cuda"
	HWAccelQSV  = "qsv"

	// TranscodeModeCPU / TranscodeModeQSV / TranscodeModeNVENC 是实际 ffmpeg 模板模式。
	TranscodeModeCPU   = "cpu"
	TranscodeModeQSV   = "qsv"
	TranscodeModeNVENC = "nvenc"

	// DefaultTranscodeQuality / DefaultTranscodePreset 对齐 SettingsController 预设。
	DefaultTranscodeQuality = 26
	DefaultTranscodePreset  = "veryfast"

	// DefaultTranscodeAllHWAccel 是 app:transcode-all 的 --hwaccel 默认值：
	// 审计决策 15：保持现网 cpu（只有显式 --hwaccel=auto 才读 transcode_config/探测）。
	DefaultTranscodeAllHWAccel = "cpu"

	// DefaultNvidiaDevice / DefaultDRIDir 是设备探测路径。
	DefaultNvidiaDevice = "/dev/nvidia0"
	DefaultDRIDir       = "/dev/dri"
)

// TranscodeConfig 对应 settings.transcode_config。
type TranscodeConfig struct {
	Hwaccel string `json:"hwaccel"`
	Quality int    `json:"quality"`
	Preset  string `json:"preset"`
}

// DefaultTranscodeConfig 返回预设默认值 {auto, 26, veryfast}。
func DefaultTranscodeConfig() TranscodeConfig {
	return TranscodeConfig{Hwaccel: HWAccelAuto, Quality: DefaultTranscodeQuality, Preset: DefaultTranscodePreset}
}

// ParseTranscodeConfig 从 settings 解码值合并默认值。
// hwaccel/quality/preset 缺失或类型非法时保留默认（quality 允许 0）。
func ParseTranscodeConfig(raw map[string]any) TranscodeConfig {
	cfg := DefaultTranscodeConfig()
	if raw == nil {
		return cfg
	}
	if v, ok := raw["hwaccel"].(string); ok && strings.TrimSpace(v) != "" {
		cfg.Hwaccel = strings.ToLower(strings.TrimSpace(v))
	}
	if v, ok := asInt64(raw["quality"]); ok {
		cfg.Quality = int(v)
	}
	if v, ok := raw["preset"].(string); ok && strings.TrimSpace(v) != "" {
		cfg.Preset = strings.TrimSpace(v)
	}
	return cfg
}

var x264Presets = map[string]struct{}{
	"ultrafast": {}, "veryfast": {}, "faster": {}, "fast": {}, "medium": {}, "slow": {},
}

// qsvOrCPUPreset 复刻 x264Presets 白名单（QSV/CPU 共用）：不在白名单回落 veryfast。
func qsvOrCPUPreset(preset string) string {
	if _, ok := x264Presets[preset]; ok {
		return preset
	}
	return DefaultTranscodePreset
}

// nvencPreset 复刻 `/^p[1-7]$/`：不在白名单回落 p4。
func nvencPreset(preset string) string {
	if len(preset) == 2 && preset[0] == 'p' && preset[1] >= '1' && preset[1] <= '7' {
		return preset
	}
	return "p4"
}

// BuildFFmpegArgs 精确构造 ffmpeg 转码参数（不含可执行文件名 "ffmpeg"，含 `-y`）：
//   - nvenc: -y -hwaccel cuda -i {src} -c:v h264_nvenc -preset {p1-7|p4} -cq {q} -c:a aac -b:a 128k -movflags +faststart {dst}
//   - qsv:   -y -hwaccel qsv -i {src} -c:v h264_qsv -global_quality {q} -preset {x264白名单|veryfast} -c:a aac -b:a 128k -movflags +faststart {dst}
//   - cpu:   -y -i {src} -c:v libx264 -crf {q} -preset {x264白名单|veryfast} -c:a aac -b:a 128k -movflags +faststart {dst}
//
// 未知 mode 按 cpu 模板（对齐 PHP buildCommand 的 default 分支）。
func BuildFFmpegArgs(mode, source, target string, cfg TranscodeConfig) []string {
	quality := strconv.Itoa(cfg.Quality)
	// iOS 兼容：H.264 + AAC-LC 立体声 + yuv420p + moov 前置（+faststart）。
	audioTail := []string{"-c:a", "aac", "-b:a", "128k", "-ac", "2", "-movflags", "+faststart", target}
	switch mode {
	case TranscodeModeNVENC:
		args := []string{"-y", "-hwaccel", "cuda", "-i", source,
			"-c:v", "h264_nvenc", "-preset", nvencPreset(cfg.Preset), "-cq", quality, "-pix_fmt", "yuv420p"}
		return append(args, audioTail...)
	case TranscodeModeQSV:
		args := []string{"-y", "-hwaccel", "qsv", "-i", source,
			"-c:v", "h264_qsv", "-global_quality", quality, "-preset", qsvOrCPUPreset(cfg.Preset), "-pix_fmt", "yuv420p"}
		return append(args, audioTail...)
	default:
		args := []string{"-y", "-i", source,
			"-c:v", "libx264", "-crf", quality, "-preset", qsvOrCPUPreset(cfg.Preset), "-pix_fmt", "yuv420p"}
		return append(args, audioTail...)
	}
}

// DeviceProbe 探测可用硬件加速设备（可注入路径以便测试）。
type DeviceProbe struct {
	NvidiaDevice string // 默认 /dev/nvidia0
	DRIDir       string // 默认 /dev/dri
}

// DefaultDeviceProbe 返回系统默认探测路径。
func DefaultDeviceProbe() DeviceProbe {
	return DeviceProbe{NvidiaDevice: DefaultNvidiaDevice, DRIDir: DefaultDRIDir}
}

// DetectMode 复刻 TranscodeAllVideos::detectMode：
// file_exists('/dev/nvidia0') → nvenc；is_dir('/dev/dri') → qsv；否则 cpu。
func (p DeviceProbe) DetectMode() string {
	nvidia := p.NvidiaDevice
	if nvidia == "" {
		nvidia = DefaultNvidiaDevice
	}
	if _, err := os.Stat(nvidia); err == nil {
		return TranscodeModeNVENC
	}
	dri := p.DRIDir
	if dri == "" {
		dri = DefaultDRIDir
	}
	if fi, err := os.Stat(dri); err == nil && fi.IsDir() {
		return TranscodeModeQSV
	}
	return TranscodeModeCPU
}

// ResolveTranscodeAllMode 复刻 TranscodeAllVideos 的 mode 解析（审计决策 15）：
//   - hwaccelOption 为 "cpu"（默认）/qsv/nvenc 时直接使用，不读取 transcode_config；
//   - 仅当 hwaccelOption 为 "auto"（或空串，等价 PHP 的 `$opt ?: 'auto'`）时读取配置；
//   - 配置为 auto/空 → 设备探测；配置为 cuda 等非法值 → 报错（对齐 PHP in: cpu,qsv,nvenc 校验）。
func ResolveTranscodeAllMode(hwaccelOption, configHwaccel string, probe DeviceProbe) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(hwaccelOption))
	if mode == "" {
		mode = HWAccelAuto
	}
	if mode == HWAccelAuto {
		cfg := strings.ToLower(strings.TrimSpace(configHwaccel))
		if cfg == "" || cfg == HWAccelAuto {
			mode = probe.DetectMode()
		} else {
			mode = cfg
		}
	}
	switch mode {
	case TranscodeModeCPU, TranscodeModeQSV, TranscodeModeNVENC:
		return mode, nil
	default:
		return "", fmt.Errorf("media: 不支持的转码加速模式 %q（可选 cpu/qsv/nvenc）", mode)
	}
}
