// Package config 加载 mybili Go 后端运行所需的环境变量，语义对齐旧版
// Laravel .env / config/*.php（见 docs/refactor/api_contract.md §1、§4 与
// docs/refactor/rules/04_jobs_cron_ops.md §4.4.2）。
package config

import (
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

// Config 是进程启动时一次性加载的只读配置快照。
type Config struct {
	Port        string
	AppKey      string
	AppTimezone string
	AppVersion  string

	DBPath           string
	CommentsDBPath   string
	CommentsDBMarker string

	StoragePublicPath string
	StorageAppPath    string
	DanmakuPath       string
	HumanReadableDir  string

	// WebsiteID 对应 config('app.website_id')（APP_WEBSITE_ID）；
	// 仅当 settings.usage_analytics_enabled == "on" 时才会注入 umami 脚本。
	WebsiteID string

	// Authentik OIDC SSO（config/sso.php）。
	SSOEnabled               bool
	SSOIssuer                string
	SSOClientID              string
	SSOClientSecret          string
	SSORedirectURI           string
	SSOPostLogoutRedirectURI string
	SSOScope                 string
	SSOTicketTTLHours        int
	SSOBasePath              string

	// 隐藏本地登录（SSO 降级应急通道）：密码保存在 sso-local-password.txt。
	LocalPasswordFile string
	// LocalLoginPassword 对应任务约定的 LOCAL_LOGIN_PASSWORD；旧版 §4.4.2 以
	// sso-local-password.txt 文件为准，本字段仅作显式运维覆盖预留（Phase 2 使用）。
	LocalLoginPassword string

	// 密码登录门禁（config/password_login.php）。
	PasswordLoginEnabled  bool
	PasswordLoginFile     string
	PasswordLoginTTLHours int
	PasswordLoginBasePath string

	// APIKeyFile 对应 API_KEY_FILE，默认为主库同目录 api-key.txt。
	APIKeyFile string
	// CookiePushKeyFile 对应 COOKIE_PUSH_KEY_FILE，默认为主库同目录 cookie-push-key.txt。
	// 用于 POST /api/cookie/push 的 AES-256-GCM 共享密钥（用户可在设置页自定义/轮换）。
	CookiePushKeyFile string
}

// Load 读取环境变量并返回配置快照；非法数值回退默认值。
func Load() (*Config, error) {
	dbPath := envTrimmed("DB_DATABASE", filepath.Join("database", "database.sqlite"))
	dbDir := filepath.Dir(dbPath)

	storageApp := envTrimmed("STORAGE_APP_PATH", filepath.Join("storage", "app"))
	storagePublic := envTrimmed("STORAGE_PUBLIC_PATH", filepath.Join(storageApp, "public"))

	redirectURI := envTrimmed("SSO_REDIRECT_URI", "")
	ssoBasePath := DeriveBasePathFromRedirectURI(redirectURI)
	if raw, ok := os.LookupEnv("SSO_BASE_PATH"); ok && strings.TrimSpace(raw) != "" {
		ssoBasePath = NormalizeBasePath(raw)
	}

	issuer := strings.TrimRight(strings.TrimSpace(envString("SSO_ISSUER", "")), "/")
	if issuer != "" {
		issuer += "/"
	}

	cfg := &Config{
		Port:             envTrimmed("PORT", "8081"),
		AppKey:           os.Getenv("APP_KEY"),
		AppTimezone:      envTrimmed("APP_TIMEZONE", "Asia/Shanghai"),
		AppVersion:       envTrimmed("APP_VERSION", "1.0.0"),
		DBPath:           dbPath,
		CommentsDBPath:   envTrimmed("COMMENTS_DB_DATABASE", filepath.Join(dbDir, "comments.sqlite")),
		CommentsDBMarker: envTrimmed("COMMENTS_DB_MARKER", filepath.Join(dbDir, "comments-db-split.json")),

		StorageAppPath:    storageApp,
		StoragePublicPath: storagePublic,
		DanmakuPath:       envTrimmed("DANMAKU_PATH", filepath.Join(storagePublic, "danmaku")),
		HumanReadableDir:  envTrimmed("HUMAN_READABLE_DIR", filepath.Join(storagePublic, "medias")),
		WebsiteID:         envTrimmed("APP_WEBSITE_ID", ""),

		SSOEnabled:               laravelLooseBool(os.Getenv("SSO_ENABLED")),
		SSOIssuer:                issuer,
		SSOClientID:              envString("SSO_CLIENT_ID", ""),
		SSOClientSecret:          os.Getenv("SSO_CLIENT_SECRET"),
		SSORedirectURI:           redirectURI,
		SSOPostLogoutRedirectURI: envTrimmed("SSO_POST_LOGOUT_REDIRECT_URI", ""),
		SSOScope:                 envTrimmed("SSO_SCOPE", "openid profile email"),
		SSOTicketTTLHours:        envPositiveInt("SSO_TICKET_TTL_HOURS", 24),
		SSOBasePath:              ssoBasePath,
		LocalPasswordFile:        envTrimmed("SSO_LOCAL_PASSWORD_FILE", filepath.Join(dbDir, "sso-local-password.txt")),
		LocalLoginPassword:       os.Getenv("LOCAL_LOGIN_PASSWORD"),

		PasswordLoginEnabled:  phpFilterBool(os.Getenv("PASSWORD_LOGIN_ENABLED")),
		PasswordLoginFile:     envTrimmed("PASSWORD_LOGIN_FILE", filepath.Join(dbDir, "password-login.txt")),
		PasswordLoginTTLHours: envPositiveInt("PASSWORD_LOGIN_TTL_HOURS", 24),
		PasswordLoginBasePath: NormalizeBasePath(os.Getenv("PASSWORD_LOGIN_BASE_PATH")),

		APIKeyFile:        envTrimmed("API_KEY_FILE", filepath.Join(dbDir, "api-key.txt")),
		CookiePushKeyFile: envTrimmed("COOKIE_PUSH_KEY_FILE", filepath.Join(dbDir, "cookie-push-key.txt")),
	}

	return cfg, nil
}

// BasePath 是旧版 SsoUrl::base() 的等价实现（红线 6）：
//   - SSO_ENABLED 为真时取 SSO_BASE_PATH（未配置则由 SSO_REDIRECT_URI 推导）；
//   - 否则 PASSWORD_LOGIN_ENABLED 为真时取 PASSWORD_LOGIN_BASE_PATH；
//   - 两者皆关时强制返回空串（即使环境残留 SSO_BASE_PATH，避免根部署白屏）。
func (c *Config) BasePath() string {
	if c == nil {
		return ""
	}
	if c.SSOEnabled {
		return NormalizeBasePath(c.SSOBasePath)
	}
	if c.PasswordLoginEnabled {
		return NormalizeBasePath(c.PasswordLoginBasePath)
	}
	return ""
}

// WithBase 等价 SsoUrl::to($path)：base + "/" + ltrim(path, "/")。
func (c *Config) WithBase(p string) string {
	base := c.BasePath()
	p = strings.TrimLeft(strings.TrimSpace(p), "/")
	return base + "/" + p
}

// AuthRedirectPath 是未登录时的统一跳转目标：
// SSO 开启（即使同时开启密码登录）优先 /auth/sso/redirect，否则 /auth/login；
// 两开关都关时返回空串（门禁不启用）。
func (c *Config) AuthRedirectPath() string {
	if c == nil {
		return ""
	}
	if c.SSOEnabled {
		return c.WithBase("auth/sso/redirect")
	}
	if c.PasswordLoginEnabled {
		return c.WithBase("auth/login")
	}
	return ""
}

// NormalizeBasePath 规范化子路径前缀：去空白、去尾斜杠、补前导斜杠并折叠重复斜杠；
// "/" 或空串返回 ""（根部署）。
func NormalizeBasePath(p string) string {
	p = strings.TrimSpace(p)
	p = strings.TrimRight(p, "/")
	if p == "" {
		return ""
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	p = path.Clean(p)
	if p == "/" || p == "." {
		return ""
	}
	return p
}

// DeriveBasePathFromRedirectURI 从 SSO_REDIRECT_URI 的路径剥掉
// `/auth/sso/callback` 推导子路径前缀（config/sso.php:3-9 语义）。
func DeriveBasePathFromRedirectURI(uri string) string {
	uri = strings.TrimSpace(uri)
	if uri == "" {
		return ""
	}
	u, err := url.Parse(uri)
	if err != nil {
		return ""
	}
	const suffix = "/auth/sso/callback"
	if !strings.HasSuffix(u.Path, suffix) {
		return ""
	}
	return NormalizeBasePath(strings.TrimSuffix(u.Path, suffix))
}

// laravelLooseBool 复刻 config/sso.php 的“裸 env() + (bool) 强转”：
// Laravel env() 会把 "false"/"(false)" 转 false、"null" 转 nil、"empty" 转 ""，
// 之后 PHP (bool) 仅把 ""/"0" 及上述假值视为 false；像 "off"/"no" 这类非空字符串
// 在 PHP 中为真（见 api/04_system_tools.md §0.3 第 16 条）。
func laravelLooseBool(v string) bool {
	switch strings.ToLower(v) {
	case "", "0", "false", "(false)", "null", "empty":
		return false
	default:
		return true
	}
}

// phpFilterBool 复刻 filter_var($v, FILTER_VALIDATE_BOOLEAN)：
// 仅 "1"/"true"/"on"/"yes"（大小写不敏感）为真，其余（含 "off"/"no"）为假。
func phpFilterBool(v string) bool {
	switch strings.ToLower(v) {
	case "1", "true", "on", "yes":
		return true
	default:
		return false
	}
}

func envString(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func envTrimmed(key, def string) string {
	if v := strings.TrimSpace(envString(key, def)); v != "" {
		return v
	}
	return def
}

func envPositiveInt(key string, def int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return def
	}
	return n
}
