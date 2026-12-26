package bilibili

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/storage"
)

// ErrEmptyCookieContent 对应 parse_netscape_cookie_content 的空内容异常。
// 与 storage.ErrEmptyCookieContent 保持同一错误值，便于 errors.Is 判断。
var ErrEmptyCookieContent = storage.ErrEmptyCookieContent

// CookieProvider 是动态 Cookie 提供者：每次 Web 请求前读取 Netscape Cookie 文本。
// 实现应返回 settings.cookies_content 经 JSON 解码后的文本（非 DB 原始 JSON）。
type CookieProvider interface {
	CookieContent(ctx context.Context) (content string, exists bool, err error)
}

// CookieProviderFunc 把函数适配为 CookieProvider（测试或自定义场景使用）。
type CookieProviderFunc func(ctx context.Context) (string, bool, error)

// CookieContent 实现 CookieProvider。
func (f CookieProviderFunc) CookieContent(ctx context.Context) (string, bool, error) {
	if f == nil {
		return "", false, nil
	}
	return f(ctx)
}

// StaticCookieProvider 返回固定 Netscape Cookie 文本的提供者。
func StaticCookieProvider(content string) CookieProvider {
	return CookieProviderFunc(func(context.Context) (string, bool, error) {
		return content, content != "", nil
	})
}

// SettingsCookieProvider 将 storage.SettingsRepo 适配为 CookieProvider：
// 内部调用 GetCookiesContent（settings.value JSON 解码后的 Netscape 文本）。
type SettingsCookieProvider struct {
	repo *storage.SettingsRepo
}

// NewSettingsCookieProvider 构造基于 SettingsRepo 的动态 Cookie 提供者。
func NewSettingsCookieProvider(repo *storage.SettingsRepo) *SettingsCookieProvider {
	return &SettingsCookieProvider{repo: repo}
}

// CookieContent 实现 CookieProvider。
func (p *SettingsCookieProvider) CookieContent(ctx context.Context) (string, bool, error) {
	if p == nil || p.repo == nil {
		return "", false, errors.New("bilibili: SettingsCookieProvider 未初始化 SettingsRepo")
	}
	return p.repo.GetCookiesContent(ctx)
}

// ParseNetscapeCookies 复用 storage 的 Netscape 7 列解析实现。
// 空内容返回 ErrEmptyCookieContent，由调用方按 IgnoreCookies 决定是否忽略。
func ParseNetscapeCookies(content string) ([]storage.NetscapeCookie, error) {
	return storage.ParseCookiesNetscape(content)
}

// BuildCookieHeader 按 Netscape Cookie 列表构造 Cookie 请求头：
//   - 过滤域名不匹配、路径不匹配与已过期 Cookie；
//   - 保留原始顺序，以 "; " 连接；
//   - 跳过空名称项；expires<=0 视为会话 Cookie。
func BuildCookieHeader(cookies []storage.NetscapeCookie, host, path string, now time.Time) string {
	if len(cookies) == 0 {
		return ""
	}
	nowUnix := now.Unix()
	headerHost := strings.ToLower(strings.TrimSpace(host))
	if path == "" {
		path = "/"
	}
	parts := make([]string, 0, len(cookies))
	for _, cookie := range cookies {
		name := strings.TrimSpace(cookie.Name)
		if name == "" {
			continue
		}
		if !cookieDomainMatches(cookie, headerHost) {
			continue
		}
		if !cookiePathMatches(cookie.Path, path) {
			continue
		}
		if cookie.Expires > 0 && cookie.Expires <= nowUnix {
			continue
		}
		parts = append(parts, name+"="+cookie.Value)
	}
	return strings.Join(parts, "; ")
}

func cookieDomainMatches(cookie storage.NetscapeCookie, host string) bool {
	if host == "" {
		return true
	}
	rawDomain := strings.TrimSpace(strings.ToLower(cookie.Domain))
	domainWide := strings.HasPrefix(rawDomain, ".")
	domain := strings.TrimPrefix(rawDomain, ".")
	if domain == "" {
		return true
	}
	if host == domain {
		return true
	}
	if domainWide || cookie.IncludeSubdomains {
		return strings.HasSuffix(host, "."+domain)
	}
	return false
}

func cookiePathMatches(cookiePath, requestPath string) bool {
	if cookiePath == "" {
		cookiePath = "/"
	}
	if cookiePath == "/" {
		return true
	}
	if requestPath == cookiePath {
		return true
	}
	if !strings.HasPrefix(requestPath, "/") {
		requestPath = "/" + requestPath
	}
	trimmed := strings.TrimSuffix(cookiePath, "/")
	return requestPath == trimmed || strings.HasPrefix(requestPath, trimmed+"/")
}

// formatCookieError 包装 Cookie 读取错误（保留 ErrEmptyCookieContent 的错误链）。
func formatCookieError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrEmptyCookieContent) {
		return fmt.Errorf("bilibili: %w", err)
	}
	return fmt.Errorf("bilibili: 读取 Cookie 失败: %w", err)
}
