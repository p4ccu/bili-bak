package media

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/p4ccu/bili-bak/internal/logger"
)

// YTDLPOptions 是下载器依赖。
type YTDLPOptions struct {
	Binary        string // 默认 "yt-dlp"（现网可配置为 yt-dlp_linux 的绝对路径）
	CookieFile    string // storage/app/cookie.txt 路径
	IgnoreCookies bool   // true 时不写 Cookie 文件、不传 --cookies
	Runner        ProcessRunner
	Logger        *logger.Logger
	// OnSuspended 在失败输出包含 "412" 时回调（用于触发全局 412 熔断）。
	OnSuspended func(ctx context.Context)
}

// YTDLP 是 yt-dlp 下载器。
type YTDLP struct {
	opts   YTDLPOptions
	runner ProcessRunner
}

// NewYTDLP 构造下载器。
func NewYTDLP(opts YTDLPOptions) *YTDLP {
	if strings.TrimSpace(opts.Binary) == "" {
		opts.Binary = DefaultYTDLPBinary
	}
	runner := opts.Runner
	if runner == nil {
		runner = ExecRunner{}
	}
	return &YTDLP{opts: opts, runner: runner}
}

// DownloadRequest 是一次下载请求。
type DownloadRequest struct {
	Kind           DownloadKind
	URL            string
	SavePath       string
	Page           int    // 仅视频使用；音频固定 --playlist-items 1
	CookiesContent string // settings.cookies_content 原文（Netscape 文本）
}

// DownloadResult 是下载结果（含实际参数，便于审计与测试）。
type DownloadResult struct {
	Args          []string
	CookieFile    string
	CookieWritten bool
	Output        string
	ExitCode      int
	Suspended     bool
}

// DownloadVideo 下载视频分 P。
func (d *YTDLP) DownloadVideo(ctx context.Context, url, savePath string, page int, cookiesContent string) (DownloadResult, error) {
	return d.Download(ctx, DownloadRequest{
		Kind: DownloadKindVideo, URL: url, SavePath: savePath, Page: page, CookiesContent: cookiesContent,
	})
}

// DownloadAudio 下载音频。
func (d *YTDLP) DownloadAudio(ctx context.Context, url, savePath, cookiesContent string) (DownloadResult, error) {
	return d.Download(ctx, DownloadRequest{
		Kind: DownloadKindAudio, URL: url, SavePath: savePath, CookiesContent: cookiesContent,
	})
}

// Download 执行 yt-dlp：
//  1. ignore_cookies=false 时把 cookies_content 写入临时 storage/app/cookie.txt（0600）并传 --cookies=；
//  2. 按 Kind 选择视频/音频参数模板；
//  3. 进程非零退出时若输出包含 "412" 标记 Suspended 并回调 OnSuspended；
//  4. 返回 *DownloadError（kind/exit/output/suspended）。
func (d *YTDLP) Download(ctx context.Context, req DownloadRequest) (DownloadResult, error) {
	var res DownloadResult
	if strings.TrimSpace(req.URL) == "" || strings.TrimSpace(req.SavePath) == "" {
		return res, errors.New("media: 下载 URL 与保存路径不能为空")
	}
	if req.Kind == "" {
		req.Kind = DownloadKindVideo
	}

	cookieFile := strings.TrimSpace(d.opts.CookieFile)
	if !d.opts.IgnoreCookies {
		if cookieFile == "" {
			return res, errors.New("media: ignore_cookies 未开启但缺少 cookie.txt 路径")
		}
		if err := writeCookieFile(cookieFile, req.CookiesContent); err != nil {
			return res, err
		}
		res.CookieFile = cookieFile
		res.CookieWritten = true
	}

	var args []string
	switch req.Kind {
	case DownloadKindAudio:
		args = BuildYTDLPAudioArgs(req.URL, req.SavePath, cookieFile, d.opts.IgnoreCookies)
	default:
		args = BuildYTDLPVideoArgs(req.URL, req.SavePath, req.Page, cookieFile, d.opts.IgnoreCookies)
	}
	res.Args = args

	out, err := d.runner.Run(ctx, CommandSpec{Name: d.opts.Binary, Args: args})
	res.Output = out.Output
	res.ExitCode = out.ExitCode
	if err != nil {
		return res, fmt.Errorf("media: yt-dlp 执行失败: %w", err)
	}
	if out.ExitCode != 0 {
		suspended := strings.Contains(out.Output, "412")
		res.Suspended = suspended
		if suspended && d.opts.Logger != nil {
			d.opts.Logger.Error("[媒体下载] yt-dlp 输出包含 412，疑似风控暂停", "kind", string(req.Kind), "exit_code", out.ExitCode)
		}
		if suspended && d.opts.OnSuspended != nil {
			d.opts.OnSuspended(ctx)
		}
		return res, &DownloadError{Kind: req.Kind, ExitCode: out.ExitCode, Output: out.Output, Suspended: suspended}
	}
	return res, nil
}

// writeCookieFile 原子写入临时 Cookie 文件（内容覆盖写，权限 0600；目录不存在则创建）。
func writeCookieFile(path, content string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("media: 创建 Cookie 目录失败: %w", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		return fmt.Errorf("media: 写入临时 Cookie 文件失败: %w", err)
	}
	return nil
}
