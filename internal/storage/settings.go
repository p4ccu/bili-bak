package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// SettingKey 对应旧版 app/Enums/SettingKey.php 的全部 24 个配置键（已确认按 24 项建模）。
type SettingKey string

const (
	SettingFavoriteSyncEnabled           SettingKey = "favorite_sync_enabled"
	SettingVideoDownloadEnabled          SettingKey = "video_download_enabled"
	SettingDanmakuDownloadEnabled        SettingKey = "danmaku_download_enabled"
	SettingMultiPartitionDownloadEnabled SettingKey = "multi_partition_download_enabled"
	SettingHumanReadableNameEnabled      SettingKey = "human_readable_name_enabled"
	SettingDownloadCommentsEnabled       SettingKey = "download_comments_enabled"
	SettingTranscodeVideoEnabled         SettingKey = "transcode_video_enabled"
	SettingUsageAnalyticsEnabled         SettingKey = "usage_analytics_enabled"

	SettingTelegramBotEnabled SettingKey = "telegram_bot_enabled"
	SettingTelegramBotToken   SettingKey = "telegram_bot_token"
	SettingTelegramChatID     SettingKey = "telegram_chat_id"
	SettingTelegramBotAPIURL  SettingKey = "telegram_bot_api_url"
	SettingMailEnabled        SettingKey = "mail_enabled"

	SettingFavExclude               SettingKey = "fav_exclude"
	SettingNameExclude              SettingKey = "name_exclude"
	SettingSizeExclude              SettingKey = "size_exclude"
	SettingDurationVideoExclude     SettingKey = "duration_video_exclude"
	SettingDurationVideoPartExclude SettingKey = "duration_video_part_exclude"
	SettingFavTimeExclude           SettingKey = "fav_time_exclude"

	SettingScheduledTasks        SettingKey = "scheduled_tasks"
	SettingCommentDownloadConfig SettingKey = "comment_download_config"
	SettingTranscodeConfig       SettingKey = "transcode_config"
	SettingMailConfig            SettingKey = "mail_config"

	SettingCookiesContent    SettingKey = "cookies_content"
	SettingInstalledDatetime SettingKey = "installed_datetime"
)

// SettingKeys 是全部 25 个 SettingKey（原 24 项 + 新增 mail_enabled）。
var SettingKeys = []SettingKey{
	SettingFavoriteSyncEnabled, SettingVideoDownloadEnabled, SettingDanmakuDownloadEnabled,
	SettingMultiPartitionDownloadEnabled, SettingHumanReadableNameEnabled, SettingDownloadCommentsEnabled,
	SettingTranscodeVideoEnabled, SettingUsageAnalyticsEnabled,
	SettingTelegramBotEnabled, SettingTelegramBotToken, SettingTelegramChatID, SettingTelegramBotAPIURL,
	SettingMailEnabled,
	SettingFavExclude, SettingNameExclude, SettingSizeExclude,
	SettingDurationVideoExclude, SettingDurationVideoPartExclude, SettingFavTimeExclude,
	SettingScheduledTasks, SettingCommentDownloadConfig, SettingTranscodeConfig, SettingMailConfig,
	SettingCookiesContent, SettingInstalledDatetime,
}

// presetKeys 是 GET /api/settings 预设返回的 23 个键（排除 cookies_content / installed_datetime）。
var presetKeys = []SettingKey{
	SettingFavoriteSyncEnabled, SettingVideoDownloadEnabled, SettingDanmakuDownloadEnabled,
	SettingMultiPartitionDownloadEnabled, SettingHumanReadableNameEnabled, SettingDownloadCommentsEnabled,
	SettingTranscodeVideoEnabled, SettingUsageAnalyticsEnabled,
	SettingTelegramBotEnabled, SettingTelegramBotToken, SettingTelegramChatID, SettingTelegramBotAPIURL,
	SettingMailEnabled,
	SettingFavExclude, SettingNameExclude, SettingSizeExclude,
	SettingDurationVideoExclude, SettingDurationVideoPartExclude, SettingFavTimeExclude,
	SettingScheduledTasks, SettingCommentDownloadConfig, SettingTranscodeConfig, SettingMailConfig,
}

var settingKeySet = func() map[SettingKey]struct{} {
	m := make(map[SettingKey]struct{}, len(SettingKeys))
	for _, k := range SettingKeys {
		m[k] = struct{}{}
	}
	return m
}()

// IsSettingKey 判断 key 是否属于 24 个已知 SettingKey。
func IsSettingKey(key SettingKey) bool {
	_, ok := settingKeySet[key]
	return ok
}

// DefaultPresets 返回 23 个预设键的默认值（对应 SettingsController::getSettings 的 $presets）。
// 每次调用返回全新结构，避免调用方修改污染默认值。
func DefaultPresets() map[string]any {
	return map[string]any{
		string(SettingFavoriteSyncEnabled):           "on",
		string(SettingVideoDownloadEnabled):          "on",
		string(SettingDanmakuDownloadEnabled):        "on",
		string(SettingMultiPartitionDownloadEnabled): "on",
		string(SettingHumanReadableNameEnabled):      "on",
		string(SettingDownloadCommentsEnabled):       "on",
		string(SettingTranscodeVideoEnabled):         "off",
		string(SettingUsageAnalyticsEnabled):         "off",

		string(SettingTelegramBotEnabled): "off",
		string(SettingTelegramBotToken):   "",
		string(SettingTelegramChatID):     "",
		string(SettingTelegramBotAPIURL):  "",
		string(SettingMailEnabled):        "off",

		string(SettingFavExclude):               map[string]any{"enabled": false, "selected": []any{}},
		string(SettingNameExclude):              map[string]any{"contains": "", "regex": "", "type": "off"},
		string(SettingSizeExclude):              map[string]any{"custom_size": 0, "type": "off"},
		string(SettingDurationVideoExclude):     map[string]any{"custom_duration": 0, "type": "off"},
		string(SettingDurationVideoPartExclude): map[string]any{"custom_duration": 0, "type": "off"},
		string(SettingFavTimeExclude):           map[string]any{"custom_date": "", "type": "off"},

		string(SettingScheduledTasks): []any{},
		string(SettingCommentDownloadConfig): map[string]any{
			"auto_update": true, "percent": 3, "incremental": 20,
			"limit": 0, "max_videos": 0, "interval": 0, "sleep": 0,
		},
		string(SettingTranscodeConfig): map[string]any{"hwaccel": "auto", "quality": 26, "preset": "veryfast"},
		string(SettingMailConfig): map[string]any{
			"host": "", "port": 465, "username": "", "password": "",
			"encryption": "ssl", "from_address": "", "from_name": "mybili", "to": "",
		},
	}
}

// SettingsRepo 是 settings 表（始终位于主库）的读写仓库。
// 所有写入强制 json.Marshal、读取强制 json.Unmarshal，禁止写裸文本。
type SettingsRepo struct {
	db  *DBManager
	now func() time.Time
}

// NewSettingsRepo 构造 settings 仓库。
func NewSettingsRepo(db *DBManager) *SettingsRepo {
	return &SettingsRepo{db: db, now: time.Now}
}

// SetClock 注入时钟（测试用）。
func (r *SettingsRepo) SetClock(now func() time.Time) {
	if now != nil {
		r.now = now
	}
}

// GetAllPresets 返回 23 个预设键与 DB 真值合并后的结果。
// 复刻 PHP 真值语义：只有 DB 值为 PHP truthy 时才覆盖预设默认值
// （null、""、"0"、0、false、[]、{} 都保持预设）。
//
// mail_enabled 向后兼容：DB 尚无该键时，若 mail_config 已配置有效 SMTP Host 与
// 发件人/收件人，则默认返回 "on"，避免升级后静默关闭存量邮件通知；否则 "off"。
func (r *SettingsRepo) GetAllPresets(ctx context.Context) (map[string]any, error) {
	all, err := r.loadAll(ctx)
	if err != nil {
		return nil, err
	}
	presets := DefaultPresets()
	for _, key := range presetKeys {
		raw, ok := all[string(key)]
		if !ok {
			continue
		}
		v := decodeSettingJSON(raw)
		if phpTruthy(v) {
			presets[string(key)] = v
		}
	}
	if _, hasMailEnabled := all[string(SettingMailEnabled)]; !hasMailEnabled {
		if MailEnabledDefaultFromConfig(presets[string(SettingMailConfig)]) {
			presets[string(SettingMailEnabled)] = "on"
		}
	}
	return presets, nil
}

// MailEnabledDefaultFromConfig 判断缺失 mail_enabled 时存量配置的兼容默认值：
// mail_config 含非空 host 且（非空 from_address 或非空 to）→ 默认视为启用。
func MailEnabledDefaultFromConfig(mailConfig any) bool {
	m, ok := mailConfig.(map[string]any)
	if !ok {
		return false
	}
	host := settingMapString(m, "host")
	sender := settingMapString(m, "from_address")
	recipient := settingMapString(m, "to")
	return host != "" && (sender != "" || recipient != "")
}

func settingMapString(m map[string]any, key string) string {
	if s, ok := m[key].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func (r *SettingsRepo) loadAll(ctx context.Context) (map[string]json.RawMessage, error) {
	rows, err := r.db.mainRead.QueryContext(ctx, `SELECT name, value FROM settings`)
	if err != nil {
		return nil, fmt.Errorf("storage: 读取 settings 失败: %w", err)
	}
	defer rows.Close()

	out := make(map[string]json.RawMessage)
	for rows.Next() {
		var name string
		var value sql.NullString
		if err := rows.Scan(&name, &value); err != nil {
			return nil, fmt.Errorf("storage: 扫描 settings 行失败: %w", err)
		}
		if value.Valid {
			out[name] = json.RawMessage(value.String)
		} else {
			out[name] = json.RawMessage("null")
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: 遍历 settings 失败: %w", err)
	}
	return out, nil
}

// GetRaw 返回指定键在 DB 中的原始 JSON 文本（不解析）；不存在时 exists=false。
func (r *SettingsRepo) GetRaw(ctx context.Context, key SettingKey) (json.RawMessage, bool, error) {
	var value sql.NullString
	err := r.db.mainRead.QueryRowContext(ctx, `SELECT value FROM settings WHERE name = ?`, string(key)).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("storage: 读取 setting %s 失败: %w", key, err)
	}
	if !value.Valid {
		return json.RawMessage("null"), true, nil
	}
	return json.RawMessage(value.String), true, nil
}

// Get 返回指定键 JSON 解码后的值。exists 表示行存在且值非 NULL。
// 非法 JSON 与 Laravel json cast 一致视作 null（不报错）。
func (r *SettingsRepo) Get(ctx context.Context, key SettingKey) (any, bool, error) {
	raw, exists, err := r.GetRaw(ctx, key)
	if err != nil || !exists {
		return nil, false, err
	}
	v := decodeSettingJSON(raw)
	if v == nil {
		return nil, false, nil
	}
	return v, true, nil
}

// GetString 读取 JSON 字符串形态的配置（开关、token、cookies_content 等）。
// 非法 JSON 与 Laravel json cast（json_decode 返回 null）一致按缺失处理。
func (r *SettingsRepo) GetString(ctx context.Context, key SettingKey) (string, bool, error) {
	raw, exists, err := r.GetRaw(ctx, key)
	if err != nil || !exists {
		return "", false, err
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", false, nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return "", false, nil
	}
	return s, true, nil
}

// GetCookiesContent 读取 cookies_content 的二次解码结果：
// settings.value → JSON 字符串 → Netscape Cookie 文本原文。
func (r *SettingsRepo) GetCookiesContent(ctx context.Context) (string, bool, error) {
	return r.GetString(ctx, SettingCookiesContent)
}

func decodeSettingJSON(raw []byte) any {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}
	var v any
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return nil
	}
	return v
}

// UpsertPartial 仅更新/插入 values 中出现的键（未出现的键保持原值不动）。
// 写入值强制 JSON 编码（字符串带双引号，如 "on"）；未知 SettingKey 返回错误。
func (r *SettingsRepo) UpsertPartial(ctx context.Context, values map[string]any) error {
	if len(values) == 0 {
		return nil
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		if !IsSettingKey(SettingKey(k)) {
			return fmt.Errorf("storage: 未知 setting 键 %q", k)
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)

	tx, err := r.db.mainWrite.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("storage: 开启 settings 写事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	now := r.now().In(DefaultLocation()).Format("2006-01-02 15:04:05")
	for _, k := range keys {
		encoded, err := marshalSettingValue(values[k])
		if err != nil {
			return fmt.Errorf("storage: 编码 setting %s 失败: %w", k, err)
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO settings (name, value, created_at, updated_at)
			VALUES (?, ?, ?, ?)
			ON CONFLICT(name) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
			k, string(encoded), now, now)
		if err != nil {
			return fmt.Errorf("storage: 写入 setting %s 失败: %w", k, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("storage: 提交 settings 写事务失败: %w", err)
	}
	return nil
}

// marshalSettingValue 强制 JSON 编码（不转义 HTML 字符，与 PHP json_encode 一致）。
func marshalSettingValue(v any) ([]byte, error) {
	if raw, ok := v.(json.RawMessage); ok {
		trimmed := bytes.TrimSpace(raw)
		if !json.Valid(trimmed) {
			return nil, errors.New("非法 JSON")
		}
		return trimmed, nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// CommentDownloadConfig 是 comment_download_config 的统一消费结构（调度器与 API 共用）。
type CommentDownloadConfig struct {
	AutoUpdate  bool `json:"auto_update"`
	Percent     int  `json:"percent"`
	Incremental int  `json:"incremental"`
	Limit       int  `json:"limit"`
	MaxVideos   int  `json:"max_videos"`
	Interval    int  `json:"interval"`
	Sleep       int  `json:"sleep"`
}

// DefaultCommentDownloadConfig 是已确认的统一默认值（incremental=20/auto_update=true/percent=3）。
func DefaultCommentDownloadConfig() CommentDownloadConfig {
	return CommentDownloadConfig{
		AutoUpdate:  true,
		Percent:     3,
		Incremental: 20,
	}
}

// commentDownloadConfigPatch 用指针区分「字段缺省」与「零值」，实现 DB 配置与默认值合并。
type commentDownloadConfigPatch struct {
	AutoUpdate  *bool `json:"auto_update"`
	Percent     *int  `json:"percent"`
	Incremental *int  `json:"incremental"`
	Limit       *int  `json:"limit"`
	MaxVideos   *int  `json:"max_videos"`
	Interval    *int  `json:"interval"`
	Sleep       *int  `json:"sleep"`
}

// GetCommentDownloadConfig 读取 comment_download_config 并与默认值合并：
// 缺失/NULL/空数组 → 默认值（incremental=20, auto_update=true, percent=3）；非法 JSON 返回错误。
func (r *SettingsRepo) GetCommentDownloadConfig(ctx context.Context) (CommentDownloadConfig, error) {
	cfg := DefaultCommentDownloadConfig()

	raw, exists, err := r.GetRaw(ctx, SettingCommentDownloadConfig)
	if err != nil {
		return cfg, err
	}
	if !exists {
		return cfg, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte("[]")) {
		return cfg, nil
	}

	var patch commentDownloadConfigPatch
	if err := json.Unmarshal(trimmed, &patch); err != nil {
		return cfg, fmt.Errorf("storage: 解析 comment_download_config 失败: %w", err)
	}
	if patch.AutoUpdate != nil {
		cfg.AutoUpdate = *patch.AutoUpdate
	}
	if patch.Percent != nil {
		cfg.Percent = *patch.Percent
	}
	if patch.Incremental != nil {
		cfg.Incremental = *patch.Incremental
	}
	if patch.Limit != nil {
		cfg.Limit = *patch.Limit
	}
	if patch.MaxVideos != nil {
		cfg.MaxVideos = *patch.MaxVideos
	}
	if patch.Interval != nil {
		cfg.Interval = *patch.Interval
	}
	if patch.Sleep != nil {
		cfg.Sleep = *patch.Sleep
	}
	return cfg, nil
}

// phpTruthy 复刻 PHP 布尔真值：null、false、0、0.0、""、"0"、空数组/空对象为假。
func phpTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != "" && x != "0"
	case float64:
		return x != 0
	case int:
		return x != 0
	case int64:
		return x != 0
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	default:
		return true
	}
}

// ErrEmptyCookieContent 对应 parse_netscape_cookie_content 的空内容异常。
var ErrEmptyCookieContent = errors.New("Cookie 内容不能为空")

// NetscapeCookie 是 Netscape 7 列 Cookie 行解析结果。
type NetscapeCookie struct {
	Domain            string
	IncludeSubdomains bool
	Path              string
	Secure            bool
	Expires           int64
	Name              string
	Value             string
}

// ParseCookiesNetscape 按旧版 parse_netscape_cookie_content 规则解析 Netscape 文本：
//   - 空内容（"" 或 "0"）返回 ErrEmptyCookieContent，由调用方按 BILIBILI_IGNORE_COOKIES 决定；
//   - 逐行 trim；跳过空行、以 "#" 开头（含 "#HttpOnly_"）与 tab 数 < 6 的行；
//   - 7 列：domain, flag, path, secure, expiry, name, value（多余列忽略）。
func ParseCookiesNetscape(content string) ([]NetscapeCookie, error) {
	if content == "" || content == "0" {
		return nil, ErrEmptyCookieContent
	}
	var out []NetscapeCookie
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.Count(line, "\t") < 6 {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 7 {
			continue
		}
		expires, _ := strconv.ParseInt(strings.TrimSpace(parts[4]), 10, 64)
		out = append(out, NetscapeCookie{
			Domain:            parts[0],
			IncludeSubdomains: parts[1] == "TRUE",
			Path:              parts[2],
			Secure:            parts[3] == "TRUE",
			Expires:           expires,
			Name:              parts[5],
			Value:             parts[6],
		})
	}
	return out, nil
}

// FindCookie 按名称查找首个 Cookie 值（如 DedeUserID）。
func FindCookie(cookies []NetscapeCookie, name string) (string, bool) {
	for _, c := range cookies {
		if c.Name == name {
			return c.Value, true
		}
	}
	return "", false
}
