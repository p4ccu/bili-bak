package storage

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestGetCommentDownloadConfigMergesDefaults(t *testing.T) {
	repo, m := openSettingsRepo(t)
	ctx := context.Background()

	def := DefaultCommentDownloadConfig()
	if !def.AutoUpdate || def.Percent != 3 || def.Incremental != 20 || def.Sleep != 0 {
		t.Fatalf("默认值错误: %+v", def)
	}

	// 样本：percent=1（覆盖默认 3），incremental=20、auto_update=true 同默认
	cfg, err := repo.GetCommentDownloadConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.AutoUpdate || cfg.Percent != 1 || cfg.Incremental != 20 || cfg.Limit != 0 || cfg.MaxVideos != 0 || cfg.Interval != 0 || cfg.Sleep != 0 {
		t.Errorf("样本配置 = %+v", cfg)
	}

	// 局部更新：仅 percent/sleep 变化，缺省字段保持默认（incremental=20, auto_update=true）
	if err := repo.UpsertPartial(ctx, map[string]any{
		string(SettingCommentDownloadConfig): map[string]any{"percent": 5, "sleep": 2},
	}); err != nil {
		t.Fatal(err)
	}
	cfg, err = repo.GetCommentDownloadConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Percent != 5 || cfg.Sleep != 2 || !cfg.AutoUpdate || cfg.Incremental != 20 || cfg.Limit != 0 {
		t.Errorf("合并后配置 = %+v", cfg)
	}

	// 行缺失 → 默认值
	if _, err := m.MainWrite().ExecContext(ctx, `DELETE FROM settings WHERE name='comment_download_config'`); err != nil {
		t.Fatal(err)
	}
	cfg, err = repo.GetCommentDownloadConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cfg != def {
		t.Errorf("缺失时 = %+v, want defaults %+v", cfg, def)
	}

	// 空数组 [] → 默认值（PHP 空数组访问字段等价 null）
	if _, err := m.MainWrite().ExecContext(ctx,
		`INSERT INTO settings (name, value, created_at, updated_at) VALUES ('comment_download_config', '[]', '2026-01-01', '2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	cfg, err = repo.GetCommentDownloadConfig(ctx)
	if err != nil || cfg != def {
		t.Errorf("空数组时 = %+v, %v; want defaults", cfg, err)
	}

	// 损坏 JSON → 显式错误（不静默降级）
	if _, err := m.MainWrite().ExecContext(ctx,
		`UPDATE settings SET value='not-json' WHERE name='comment_download_config'`); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetCommentDownloadConfig(ctx); err == nil {
		t.Error("损坏的 comment_download_config 应返回错误")
	}
}

func TestCookiesContentTwoLayerDecodeAndNetscapeParse(t *testing.T) {
	repo, _ := openSettingsRepo(t)
	ctx := context.Background()

	netscape := "# Netscape HTTP Cookie File\n" +
		".bilibili.com\tTRUE\t/\tTRUE\t1893456000\tSESSDATA\tsess-val\n" +
		".bilibili.com\tFALSE\t/\tFALSE\t0\tDedeUserID\t4242\n" +
		".bilibili.com\tFALSE\t/\tFALSE\tabc\tbili_jct\tjct-val\n"

	if err := repo.UpsertPartial(ctx, map[string]any{string(SettingCookiesContent): netscape}); err != nil {
		t.Fatal(err)
	}

	// 二层解码：settings.value JSON 字符串 → Netscape 原文
	raw, exists, err := repo.GetRaw(ctx, SettingCookiesContent)
	if err != nil || !exists {
		t.Fatalf("GetRaw(cookies_content) = %s,%v,%v", raw, exists, err)
	}
	if !strings.HasPrefix(string(raw), `"`) || strings.Contains(string(raw), "\n") {
		t.Errorf("cookies_content 必须是单行 JSON 字符串（换行被转义）: %s", raw)
	}
	content, ok, err := repo.GetCookiesContent(ctx)
	if err != nil || !ok || content != netscape {
		t.Fatalf("GetCookiesContent 二次解码失败: ok=%v err=%v", ok, err)
	}

	cookies, err := ParseCookiesNetscape(content)
	if err != nil {
		t.Fatalf("ParseCookiesNetscape 失败: %v", err)
	}
	if len(cookies) != 3 {
		t.Fatalf("解析出 %d 条 Cookie, want 3: %+v", len(cookies), cookies)
	}
	first := cookies[0]
	if first.Domain != ".bilibili.com" || !first.IncludeSubdomains || first.Path != "/" ||
		!first.Secure || first.Expires != 1893456000 || first.Name != "SESSDATA" || first.Value != "sess-val" {
		t.Errorf("首条 Cookie = %+v", first)
	}
	if cookies[2].Expires != 0 || cookies[2].Secure {
		t.Errorf("非法 expiry 应解析为 0 且 secure=false: %+v", cookies[2])
	}
	if v, ok := FindCookie(cookies, "DedeUserID"); !ok || v != "4242" {
		t.Errorf("FindCookie(DedeUserID) = %q, %v", v, ok)
	}
	if _, ok := FindCookie(cookies, "missing"); ok {
		t.Error("不存在的 Cookie 应返回 false")
	}
}

func TestParseCookiesNetscapeSkipsInvalidLines(t *testing.T) {
	content := strings.Join([]string{
		"",          // 空行
		"# comment", // 注释
		"#HttpOnly_.bilibili.com\tTRUE\t/\tFALSE\t0\tSESSDATA\tshould-skip", // 以 # 开头 → 跳过
		".bilibili.com\tTRUE\t/",                             // tab 数 < 6 → 跳过
		".bilibili.com\tTRUE\t/\tTRUE\t100\tA\tB\textra-col", // 多余列忽略
	}, "\n")
	cookies, err := ParseCookiesNetscape(content)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(cookies) != 1 || cookies[0].Name != "A" || cookies[0].Value != "B" || cookies[0].Expires != 100 {
		t.Errorf("解析结果 = %+v", cookies)
	}

	for _, empty := range []string{"", "0"} {
		if _, err := ParseCookiesNetscape(empty); !errors.Is(err, ErrEmptyCookieContent) {
			t.Errorf("空内容 %q 应返回 ErrEmptyCookieContent, got %v", empty, err)
		}
	}
	// 只有注释/空行 → 空切片而非错误
	cookies, err = ParseCookiesNetscape("# only comment\n\n")
	if err != nil || len(cookies) != 0 {
		t.Errorf("仅注释应返回空切片, got %+v, %v", cookies, err)
	}
}
