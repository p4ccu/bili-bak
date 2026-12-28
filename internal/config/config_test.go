package config

import "testing"

var configEnvKeys = []string{
	"PORT", "APP_KEY", "APP_TIMEZONE", "APP_WEBSITE_ID",
	"DB_DATABASE", "COMMENTS_DB_DATABASE", "COMMENTS_DB_MARKER",
	"STORAGE_PUBLIC_PATH", "STORAGE_APP_PATH", "DANMAKU_PATH", "HUMAN_READABLE_DIR",
	"SSO_ENABLED", "SSO_ISSUER", "SSO_CLIENT_ID", "SSO_CLIENT_SECRET",
	"SSO_REDIRECT_URI", "SSO_POST_LOGOUT_REDIRECT_URI", "SSO_SCOPE",
	"SSO_TICKET_TTL_HOURS", "SSO_BASE_PATH", "SSO_LOCAL_PASSWORD_FILE", "LOCAL_LOGIN_PASSWORD",
	"PASSWORD_LOGIN_ENABLED", "PASSWORD_LOGIN_FILE", "PASSWORD_LOGIN_TTL_HOURS",
	"PASSWORD_LOGIN_BASE_PATH", "API_KEY_FILE", "COOKIE_PUSH_KEY_FILE",
}

func resetEnv(t *testing.T) {
	t.Helper()
	for _, k := range configEnvKeys {
		t.Setenv(k, "")
	}
}

func TestLoadDefaults(t *testing.T) {
	resetEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	checks := []struct {
		name string
		got  string
		want string
	}{
		{"Port", cfg.Port, "8081"},
		{"AppTimezone", cfg.AppTimezone, "Asia/Shanghai"},
		{"DBPath", cfg.DBPath, "database/database.sqlite"},
		{"CommentsDBPath", cfg.CommentsDBPath, "database/comments.sqlite"},
		{"CommentsDBMarker", cfg.CommentsDBMarker, "database/comments-db-split.json"},
		{"StorageAppPath", cfg.StorageAppPath, "storage/app"},
		{"StoragePublicPath", cfg.StoragePublicPath, "storage/app/public"},
		{"DanmakuPath", cfg.DanmakuPath, "storage/app/public/danmaku"},
		{"HumanReadableDir", cfg.HumanReadableDir, "storage/app/public/medias"},
		{"LocalPasswordFile", cfg.LocalPasswordFile, "database/sso-local-password.txt"},
		{"PasswordLoginFile", cfg.PasswordLoginFile, "database/password-login.txt"},
		{"APIKeyFile", cfg.APIKeyFile, "database/api-key.txt"},
		{"CookiePushKeyFile", cfg.CookiePushKeyFile, "database/cookie-push-key.txt"},
		{"SSOScope", cfg.SSOScope, "openid profile email"},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
	if cfg.SSOTicketTTLHours != 24 || cfg.PasswordLoginTTLHours != 24 {
		t.Errorf("TTL defaults = %d/%d, want 24/24", cfg.SSOTicketTTLHours, cfg.PasswordLoginTTLHours)
	}
	if cfg.SSOEnabled || cfg.PasswordLoginEnabled {
		t.Error("SSOEnabled / PasswordLoginEnabled 默认必须为 false")
	}
	if base := cfg.BasePath(); base != "" {
		t.Errorf("BasePath() = %q, want empty", base)
	}
	if got := cfg.AuthRedirectPath(); got != "" {
		t.Errorf("AuthRedirectPath() = %q, want empty", got)
	}

	// 两者皆关时即使环境残留 SSO_BASE_PATH 也必须返回空串（红线 6）
	t.Setenv("SSO_BASE_PATH", "/mybili")
	t.Setenv("PASSWORD_LOGIN_BASE_PATH", "/pw")
	cfg, _ = Load()
	if base := cfg.BasePath(); base != "" {
		t.Errorf("两开关都关时 BasePath() = %q, want empty（红线 6）", base)
	}
}

func TestLoadOverrides(t *testing.T) {
	resetEnv(t)
	t.Setenv("PORT", "9090")
	t.Setenv("APP_KEY", "base64:rawKeyMaterial==")
	t.Setenv("APP_TIMEZONE", "UTC")
	t.Setenv("APP_WEBSITE_ID", "site-1")
	t.Setenv("DB_DATABASE", "/data/database.sqlite")
	t.Setenv("STORAGE_APP_PATH", "/app/storage/app")
	t.Setenv("STORAGE_PUBLIC_PATH", "/app/storage/app/public")
	t.Setenv("DANMAKU_PATH", "/custom/danmaku")
	t.Setenv("HUMAN_READABLE_DIR", "/app/storage/app/public/medias")
	t.Setenv("SSO_ISSUER", "https://nas.example/application/o/mybili")
	t.Setenv("SSO_CLIENT_ID", "cid")
	t.Setenv("SSO_CLIENT_SECRET", "csecret")
	t.Setenv("SSO_POST_LOGOUT_REDIRECT_URI", "https://nas.example/logout")
	t.Setenv("SSO_SCOPE", "openid email")
	t.Setenv("SSO_TICKET_TTL_HOURS", "48")
	t.Setenv("LOCAL_LOGIN_PASSWORD", "local-pass")
	t.Setenv("PASSWORD_LOGIN_TTL_HOURS", "12")
	t.Setenv("PASSWORD_LOGIN_FILE", "/data/pw.txt")
	t.Setenv("API_KEY_FILE", "/data/api.txt")
	t.Setenv("COOKIE_PUSH_KEY_FILE", "/data/cookie-push.txt")
	t.Setenv("COMMENTS_DB_MARKER", "/data/marker.json")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != "9090" || cfg.AppKey != "base64:rawKeyMaterial==" {
		t.Errorf("port/key = %q/%q", cfg.Port, cfg.AppKey)
	}
	if cfg.AppTimezone != "UTC" || cfg.WebsiteID != "site-1" {
		t.Errorf("tz/website = %q/%q", cfg.AppTimezone, cfg.WebsiteID)
	}
	if cfg.CommentsDBPath != "/data/comments.sqlite" || cfg.CommentsDBMarker != "/data/marker.json" {
		t.Errorf("comments db/marker = %q/%q", cfg.CommentsDBPath, cfg.CommentsDBMarker)
	}
	if cfg.DanmakuPath != "/custom/danmaku" || cfg.HumanReadableDir != "/app/storage/app/public/medias" {
		t.Errorf("danmaku/human = %q/%q", cfg.DanmakuPath, cfg.HumanReadableDir)
	}
	if cfg.SSOIssuer != "https://nas.example/application/o/mybili/" {
		t.Errorf("SSOIssuer = %q, want trailing slash", cfg.SSOIssuer)
	}
	if cfg.SSOScope != "openid email" || cfg.SSOClientID != "cid" || cfg.SSOClientSecret != "csecret" {
		t.Errorf("sso scope/id/secret mismatch: %q %q %q", cfg.SSOScope, cfg.SSOClientID, cfg.SSOClientSecret)
	}
	if cfg.SSOTicketTTLHours != 48 || cfg.PasswordLoginTTLHours != 12 {
		t.Errorf("ttl = %d/%d", cfg.SSOTicketTTLHours, cfg.PasswordLoginTTLHours)
	}
	if cfg.PasswordLoginFile != "/data/pw.txt" || cfg.APIKeyFile != "/data/api.txt" || cfg.CookiePushKeyFile != "/data/cookie-push.txt" {
		t.Errorf("files = %q/%q/%q", cfg.PasswordLoginFile, cfg.APIKeyFile, cfg.CookiePushKeyFile)
	}
	if cfg.LocalPasswordFile != "/data/sso-local-password.txt" || cfg.LocalLoginPassword != "local-pass" {
		t.Errorf("local password = %q/%q", cfg.LocalPasswordFile, cfg.LocalLoginPassword)
	}
}

func TestBasePathResolution(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"sso-explicit-base", map[string]string{"SSO_ENABLED": "true", "SSO_BASE_PATH": "/mybili/"}, "/mybili"},
		{"sso-base-without-leading-slash", map[string]string{"SSO_ENABLED": "true", "SSO_BASE_PATH": "mybili"}, "/mybili"},
		{
			"sso-base-derived-from-redirect-uri",
			map[string]string{"SSO_ENABLED": "true", "SSO_REDIRECT_URI": "https://nas.example/mybili/auth/sso/callback"},
			"/mybili",
		},
		{
			"sso-root-redirect-derives-empty",
			map[string]string{"SSO_ENABLED": "true", "SSO_REDIRECT_URI": "https://nas.example/auth/sso/callback"},
			"",
		},
		{
			"explicit-sso-base-overrides-redirect-uri",
			map[string]string{
				"SSO_ENABLED":      "true",
				"SSO_BASE_PATH":    "/explicit",
				"SSO_REDIRECT_URI": "https://nas.example/derived/auth/sso/callback",
			},
			"/explicit",
		},
		{
			"sso-wins-over-password-login",
			map[string]string{
				"SSO_ENABLED":              "true",
				"SSO_BASE_PATH":            "/sso",
				"PASSWORD_LOGIN_ENABLED":   "true",
				"PASSWORD_LOGIN_BASE_PATH": "/pw",
			},
			"/sso",
		},
		{
			"password-login-only",
			map[string]string{
				"PASSWORD_LOGIN_ENABLED":   "true",
				"PASSWORD_LOGIN_BASE_PATH": "/pw/",
				"SSO_REDIRECT_URI":         "https://nas.example/ignored/auth/sso/callback",
			},
			"/pw",
		},
		{"password-login-root", map[string]string{"PASSWORD_LOGIN_ENABLED": "yes", "PASSWORD_LOGIN_BASE_PATH": "/"}, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetEnv(t)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			cfg, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.BasePath(); got != tc.want {
				t.Errorf("BasePath() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAuthRedirectPath(t *testing.T) {
	cfg := &Config{SSOEnabled: true, SSOBasePath: "/mybili", PasswordLoginEnabled: true, PasswordLoginBasePath: "/pw"}
	if got := cfg.AuthRedirectPath(); got != "/mybili/auth/sso/redirect" {
		t.Errorf("SSO 开启时 redirect = %q, want /mybili/auth/sso/redirect（优先 SSO）", got)
	}

	cfg = &Config{PasswordLoginEnabled: true, PasswordLoginBasePath: "/pw"}
	if got := cfg.AuthRedirectPath(); got != "/pw/auth/login" {
		t.Errorf("仅密码登录 redirect = %q, want /pw/auth/login", got)
	}

	cfg = &Config{PasswordLoginEnabled: true}
	if got := cfg.AuthRedirectPath(); got != "/auth/login" {
		t.Errorf("根部署 redirect = %q, want /auth/login", got)
	}

	if got := (&Config{}).AuthRedirectPath(); got != "" {
		t.Errorf("门禁全关 redirect = %q, want empty", got)
	}
}

func TestBooleanParsingQuirks(t *testing.T) {
	ssoCases := map[string]bool{
		"": false, "0": false, "false": false, "FALSE": false, "(false)": false,
		"null": false, "empty": false,
		"true": true, "1": true, "on": true, "yes": true, "off": true, "no": true,
	}
	for raw, want := range ssoCases {
		resetEnv(t)
		t.Setenv("SSO_ENABLED", raw)
		cfg, _ := Load()
		if cfg.SSOEnabled != want {
			t.Errorf("SSO_ENABLED=%q => %v, want %v（裸 env + (bool)）", raw, cfg.SSOEnabled, want)
		}
	}

	pwCases := map[string]bool{
		"": false, "0": false, "false": false, "off": false, "no": false, "garbage": false,
		"1": true, "true": true, "TRUE": true, "on": true, "yes": true, "Yes": true,
	}
	for raw, want := range pwCases {
		resetEnv(t)
		t.Setenv("PASSWORD_LOGIN_ENABLED", raw)
		cfg, _ := Load()
		if cfg.PasswordLoginEnabled != want {
			t.Errorf("PASSWORD_LOGIN_ENABLED=%q => %v, want %v（filter_var）", raw, cfg.PasswordLoginEnabled, want)
		}
	}
}

func TestIntFallbacks(t *testing.T) {
	for _, raw := range []string{"0", "-1", "abc", ""} {
		resetEnv(t)
		t.Setenv("SSO_TICKET_TTL_HOURS", raw)
		t.Setenv("PASSWORD_LOGIN_TTL_HOURS", raw)
		cfg, _ := Load()
		if cfg.SSOTicketTTLHours != 24 || cfg.PasswordLoginTTLHours != 24 {
			t.Errorf("TTL raw=%q => %d/%d, want fallback 24/24", raw, cfg.SSOTicketTTLHours, cfg.PasswordLoginTTLHours)
		}
	}
}

func TestNormalizeBasePathAndDerive(t *testing.T) {
	norm := map[string]string{
		"": "", "/": "", "   ": "", "mybili": "/mybili", "/mybili": "/mybili",
		"/mybili/": "/mybili", " /a//b/ ": "/a/b",
	}
	for in, want := range norm {
		if got := NormalizeBasePath(in); got != want {
			t.Errorf("NormalizeBasePath(%q) = %q, want %q", in, got, want)
		}
	}

	derive := map[string]string{
		"": "",
		"https://nas.example/mybili/auth/sso/callback":  "/mybili",
		"https://nas.example/auth/sso/callback":         "",
		"https://nas.example/mybili/auth/sso/callback/": "",
		"/sub/path/auth/sso/callback":                   "/sub/path",
		"::bad-url":                                     "",
	}
	for in, want := range derive {
		if got := DeriveBasePathFromRedirectURI(in); got != want {
			t.Errorf("DeriveBasePathFromRedirectURI(%q) = %q, want %q", in, got, want)
		}
	}
}
