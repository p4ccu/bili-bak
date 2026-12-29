package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/p4ccu/bili-bak/internal/logger"
)

// DefaultWebPQuality 是旧版 ImageOptimizerTrait::optimizeImage 的默认质量（80）。
const DefaultWebPQuality = 80

// ImageFormat 是图片格式探测结果。
type ImageFormat string

// 图片格式。
const (
	ImageFormatUnknown ImageFormat = ""
	ImageFormatJPEG    ImageFormat = "image/jpeg"
	ImageFormatPNG     ImageFormat = "image/png"
	ImageFormatGIF     ImageFormat = "image/gif"
	ImageFormatWebP    ImageFormat = "image/webp"
	ImageFormatAPNG    ImageFormat = "image/apng"
)

// ImageConverter 抽象图片转 WebP（默认实现调用外部 ffmpeg；测试可注入假转换器）。
type ImageConverter interface {
	ConvertToWebP(ctx context.Context, sourcePath, targetPath string, quality int) error
}

// BuildWebPConvertArgs 构造 ffmpeg 图片转 WebP 参数：
// `-y -i {src} -c:v libwebp -quality {q} {dst}`（quality <= 0 回落 80）。
func BuildWebPConvertArgs(sourcePath, targetPath string, quality int) []string {
	if quality <= 0 {
		quality = DefaultWebPQuality
	}
	return []string{"-y", "-i", sourcePath, "-c:v", "libwebp", "-quality", strconv.Itoa(quality), targetPath}
}

// FFmpegImageConverter 用 ffmpeg（libwebp 编码器）实现图片转 WebP。
type FFmpegImageConverter struct {
	FFmpegPath string
	Runner     ProcessRunner
}

// ConvertToWebP 调用 ffmpeg 转换；非零退出返回错误。
func (c *FFmpegImageConverter) ConvertToWebP(ctx context.Context, sourcePath, targetPath string, quality int) error {
	binary := strings.TrimSpace(c.FFmpegPath)
	if binary == "" {
		binary = "ffmpeg"
	}
	runner := c.Runner
	if runner == nil {
		runner = ExecRunner{}
	}
	res, err := runner.Run(ctx, CommandSpec{Name: binary, Args: BuildWebPConvertArgs(sourcePath, targetPath, quality)})
	if err != nil {
		return fmt.Errorf("media: ffmpeg 图片转换执行失败: %w", err)
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("media: ffmpeg 图片转换失败 (exit %d): %s", res.ExitCode, strings.TrimSpace(res.Output))
	}
	return nil
}

// DetectImageFormat 读取文件头并识别图片格式（对齐 PHP getimagesize + 魔数判定：
// GIF / WebP / PNG（含 APNG acTL 特征）/ JPEG）。
func DetectImageFormat(path string) (ImageFormat, error) {
	f, err := os.Open(path)
	if err != nil {
		return ImageFormatUnknown, err
	}
	defer f.Close()
	head := make([]byte, 1024)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return ImageFormatUnknown, err
	}
	return DetectImageFormatBytes(head[:n]), nil
}

// DetectImageFormatBytes 根据文件头字节识别格式（PNG 在前 1024 字节含 acTL → APNG）。
func DetectImageFormatBytes(b []byte) ImageFormat {
	if len(b) >= 6 && (string(b[:6]) == "GIF87a" || string(b[:6]) == "GIF89a") {
		return ImageFormatGIF
	}
	if len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP" {
		return ImageFormatWebP
	}
	if len(b) >= 8 && bytes.Equal(b[:8], []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}) {
		if bytes.Contains(b, []byte("acTL")) {
			return ImageFormatAPNG
		}
		return ImageFormatPNG
	}
	if len(b) >= 3 && b[0] == 0xff && b[1] == 0xd8 && b[2] == 0xff {
		return ImageFormatJPEG
	}
	return ImageFormatUnknown
}

// ImageOptimizer 复刻 ImageOptimizerTrait::optimizeImage：
//   - 文件缺失/非 JPEG/PNG → 返回原路径；
//   - GIF / WebP / APNG → 跳过转换，返回原路径；
//   - JPEG/PNG → 生成同目录 `{base}.webp`（质量默认 80）；
//   - 转换失败或输出 0 字节 → 清理半成品并返回原路径（记录错误日志）。
type ImageOptimizer struct {
	Converter ImageConverter
	Quality   int
	Logger    *logger.Logger
}

// NewImageOptimizer 构造图片优化器（quality <= 0 时使用 80）。
func NewImageOptimizer(converter ImageConverter, quality int, log *logger.Logger) *ImageOptimizer {
	if quality <= 0 {
		quality = DefaultWebPQuality
	}
	return &ImageOptimizer{Converter: converter, Quality: quality, Logger: log}
}

// NewFFmpegImageOptimizer 构造基于 ffmpeg 的默认优化器。
func NewFFmpegImageOptimizer(ffmpegPath string, runner ProcessRunner, log *logger.Logger) *ImageOptimizer {
	if runner == nil {
		runner = ExecRunner{}
	}
	return NewImageOptimizer(&FFmpegImageConverter{FFmpegPath: ffmpegPath, Runner: runner}, DefaultWebPQuality, log)
}

// Optimize 优化图片并返回最终路径（失败时返回原路径，不返回错误）。
// attrs 为可选日志附加字段（如 video_id/bvid/title），会 merge 进错误日志。
func (o *ImageOptimizer) Optimize(ctx context.Context, sourcePath string, attrs ...any) string {
	if strings.TrimSpace(sourcePath) == "" {
		return sourcePath
	}
	format, err := DetectImageFormat(sourcePath)
	if err != nil {
		return sourcePath
	}
	switch format {
	case ImageFormatJPEG, ImageFormatPNG:
		// 需要转换
	case ImageFormatGIF, ImageFormatWebP, ImageFormatAPNG:
		return sourcePath
	default:
		return sourcePath
	}

	quality := o.Quality
	if quality <= 0 {
		quality = DefaultWebPQuality
	}
	conv := o.Converter
	if conv == nil {
		conv = &FFmpegImageConverter{}
	}
	base := strings.TrimSuffix(filepath.Base(sourcePath), filepath.Ext(sourcePath))
	dir := filepath.Dir(sourcePath)
	target := filepath.Join(dir, base+".webp")

	// 同目录临时文件写入 -> Close -> os.Rename 原子替换：
	//   - 不原地覆盖目标（旧版 root:root 0644 目标在降权后不可写）；
	//   - 转换/校验失败时清理临时文件，不产生半截坏图，也不破坏已有目标；
	//   - 非 root 进程只要父目录可写，即可用 rename 替换只读旧目标。
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(target)+".tmp-*")
	if err != nil {
		args := appendLogAttrs(attrs, "source", sourcePath, "target", target, "error", err)
		o.logError("[图片优化] 图片优化失败", args...)
		return sourcePath
	}
	tmpName := tmp.Name()
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		args := appendLogAttrs(attrs, "source", sourcePath, "target", target, "error", err)
		o.logError("[图片优化] 图片优化失败", args...)
		return sourcePath
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := conv.ConvertToWebP(ctx, sourcePath, tmpName, quality); err != nil {
		args := appendLogAttrs(attrs, "source", sourcePath, "error", err)
		o.logError("[图片优化] 图片优化失败", args...)
		return sourcePath
	}
	fi, err := os.Stat(tmpName)
	if err != nil || fi.Size() <= 0 {
		args := appendLogAttrs(attrs, "source", sourcePath, "target", target)
		o.logError("[图片优化] 图片优化失败: WebP 输出为空", args...)
		return sourcePath
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		args := appendLogAttrs(attrs, "source", sourcePath, "target", target, "error", err)
		o.logError("[图片优化] 图片优化失败", args...)
		return sourcePath
	}
	if err := replaceFileAtomic(tmpName, target); err != nil {
		args := appendLogAttrs(attrs, "source", sourcePath, "target", target, "error", err)
		o.logError("[图片优化] 图片优化失败", args...)
		return sourcePath
	}
	cleanup = false
	return target
}

func (o *ImageOptimizer) logError(msg string, args ...any) {
	if o != nil && o.Logger != nil {
		o.Logger.Error(msg, args...)
	}
}
