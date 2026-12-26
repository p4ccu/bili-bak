package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/storage"
)

const umamiEndpoint = "https://api-gateway.umami.dev/api/send"

func (r *Registry) cmdStatsSend(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("stats:send", flag.ContinueOnError)
	fs.SetOutput(out)
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	if err := rejectPositional(fs); err != nil {
		return err
	}
	if r.deps.Settings == nil {
		fmt.Fprintln(out, "跳过使用统计上报：settings 未初始化")
		return nil
	}
	v, ok, err := r.deps.Settings.GetString(ctx, storage.SettingUsageAnalyticsEnabled)
	if err != nil {
		return err
	}
	if !ok || !strings.EqualFold(strings.TrimSpace(v), "on") {
		fmt.Fprintln(out, "usage_analytics_enabled 未开启（非 on），跳过使用统计上报")
		return nil
	}
	websiteID := strings.TrimSpace(r.deps.Config.WebsiteID)
	if websiteID == "" {
		fmt.Fprintln(out, "APP_WEBSITE_ID 未配置，跳过使用统计上报")
		return nil
	}
	visitorID := ""
	if r.deps.Cache != nil {
		if cached, ok, cerr := r.deps.Cache.GetString(ctx, "umami_anonymous_id"); cerr == nil && ok {
			visitorID = cached
		}
	}
	if visitorID == "" {
		hexID, gerr := randomHex(16)
		if gerr != nil {
			return gerr
		}
		visitorID = hexID
		if r.deps.Cache != nil {
			_ = r.deps.Cache.SetString(ctx, "umami_anonymous_id", visitorID, 365*24*time.Hour)
		}
	}
	payload := map[string]any{
		"type": "event",
		"payload": map[string]any{
			"website": websiteID, "hostname": "mybili", "url": "/stats:send",
			"referrer": "", "title": "mybili usage statistics",
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, umamiEndpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "mybili/"+r.deps.Config.AppVersion+" (visitor="+visitorID+")")
	client := r.deps.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		r.deps.logWarn("使用统计上报失败", "error", err)
		fmt.Fprintf(out, "使用统计上报失败（非致命）：%v\n", err)
		return nil
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 {
		r.deps.logWarn("使用统计上报返回非 2xx", "status", resp.StatusCode)
		fmt.Fprintf(out, "使用统计上报返回状态码 %d\n", resp.StatusCode)
		return nil
	}
	fmt.Fprintln(out, "使用统计已上报")
	return nil
}

func (r *Registry) cmdScheduledRateLimitStatus(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("scheduled-rate-limit:status", flag.ContinueOnError)
	fs.SetOutput(out)
	resetKey := fs.String("reset", "", "重置指定锁键（删除 go_locks 行）")
	list := fs.Bool("list", false, "列出 go_locks 全部锁")
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	if err := rejectPositional(fs); err != nil {
		return err
	}
	db := r.deps.DB
	if key := strings.TrimSpace(*resetKey); key != "" {
		res, err := db.MainWrite().ExecContext(ctx, `DELETE FROM go_locks WHERE key = ?`, key)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		fmt.Fprintf(out, "已重置锁键 %q：删除 %d 行\n", key, n)
		return nil
	}
	if *list {
		rows, err := db.MainRead().QueryContext(ctx,
			`SELECT key, owner, expires_at, acquired_at FROM go_locks ORDER BY key`)
		if err != nil {
			return err
		}
		defer rows.Close()
		count := 0
		for rows.Next() {
			var key, owner, acquiredAt string
			var expiresAt int64
			if err := rows.Scan(&key, &owner, &expiresAt, &acquiredAt); err != nil {
				return err
			}
			count++
			fmt.Fprintf(out, "  %-40s owner=%s expires_at=%d acquired_at=%s\n", key, owner, expiresAt, acquiredAt)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if count == 0 {
			fmt.Fprintln(out, "go_locks 当前为空")
		}
		return nil
	}
	var total int64
	if err := db.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM go_locks`).Scan(&total); err != nil {
		return err
	}
	fmt.Fprintf(out, "Legacy 限流状态（go_locks）：共 %d 条锁；使用 --list 查看明细或 --reset=<key> 重置（Go 新调度不依赖旧版限流队列）\n", total)
	return nil
}

func (r *Registry) cmdUpgradeRedisToSQLite(ctx context.Context, args []string, out io.Writer) error {
	_ = ctx
	fs := flag.NewFlagSet("app:upgrade-redis-to-sqlite", flag.ContinueOnError)
	fs.SetOutput(out)
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	if err := rejectPositional(fs); err != nil {
		return err
	}
	fmt.Fprintln(out, "Go 单二进制已原生使用 SQLite（go_jobs/go_cache/go_locks），无需执行旧版 Redis→SQLite 升级命令。")
	fmt.Fprintln(out, "settings.installed_datetime 保持原值；如需标记已升级可手工更新该 setting（JSON 字符串）。")
	return nil
}
