package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"
)

func (r *Registry) cmdPasswordLogin(ctx context.Context, args []string, out io.Writer) error {
	_ = ctx
	fs := flag.NewFlagSet("app:password-login", flag.ContinueOnError)
	fs.SetOutput(out)
	setVal := fs.String("set", "", "设置新的访问密码（至少 8 位，禁止换行）")
	rotate := fs.Bool("rotate", false, "生成并轮换访问密码")
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	if err := rejectPositional(fs); err != nil {
		return err
	}
	if *rotate && strings.TrimSpace(*setVal) != "" {
		return errors.New("--set 与 --rotate 不能同时使用")
	}
	path := r.deps.Config.PasswordLoginFile
	if strings.TrimSpace(path) == "" {
		return errors.New("PASSWORD_LOGIN_FILE 未配置")
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if !r.deps.Config.PasswordLoginEnabled {
		fmt.Fprintln(out, "提示：PASSWORD_LOGIN_ENABLED 未开启，/auth/login 入口当前不可用（密码文件仍可维护）。")
	}
	switch {
	case *rotate:
		secret, err := rotatePasswordFile(path)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "已轮换密码登录访问密码（%s）：%s\n", path, secret)
		return nil
	case strings.TrimSpace(*setVal) != "":
		trimmed := strings.TrimSpace(*setVal)
		if err := validateSecretValue(trimmed, 8, "访问密码"); err != nil {
			return err
		}
		if err := writeFileAtomic0600(path, trimmed+"\n"); err != nil {
			return err
		}
		fmt.Fprintf(out, "已设置密码登录访问密码（%s）\n", path)
		return nil
	default:
		if err := ensurePasswordFile(path); err != nil {
			return err
		}
		secret, err := readSecretFile(path)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "当前密码登录访问密码（%s）：%s\n入口：%s\n", path, secret, r.deps.Config.WithBase("auth/login"))
		return nil
	}
}

func validateSecretValue(value string, minLen int, label string) error {
	if len(value) < minLen {
		return fmt.Errorf("%s 至少 %d 位", label, minLen)
	}
	if strings.ContainsAny(value, "\r\n") {
		return fmt.Errorf("%s 不能包含换行", label)
	}
	return nil
}

func (r *Registry) cmdSSOLocalPassword(ctx context.Context, args []string, out io.Writer) error {
	_ = ctx
	fs := flag.NewFlagSet("app:sso-local-password", flag.ContinueOnError)
	fs.SetOutput(out)
	rotate := fs.Bool("rotate", false, "生成并轮换本地应急登录密码")
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	if err := rejectPositional(fs); err != nil {
		return err
	}
	path := r.deps.Config.LocalPasswordFile
	if strings.TrimSpace(path) == "" {
		return errors.New("SSO_LOCAL_PASSWORD_FILE 未配置")
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	entry := r.deps.Config.WithBase("auth/local") + "?local=true"
	if *rotate {
		secret, err := rotatePasswordFile(path)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "已轮换 SSO 本地应急登录密码（%s）：%s\n入口：%s\n", path, secret, entry)
		return nil
	}
	if err := ensurePasswordFile(path); err != nil {
		return err
	}
	secret, err := readSecretFile(path)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "当前 SSO 本地应急登录密码（%s）：%s\n入口：%s\n", path, secret, entry)
	return nil
}

func (r *Registry) cmdAPIKey(ctx context.Context, args []string, out io.Writer) error {
	_ = ctx
	fs := flag.NewFlagSet("app:api-key", flag.ContinueOnError)
	fs.SetOutput(out)
	setVal := fs.String("set", "", "设置新的 API Key（至少 16 位，禁止换行）")
	rotate := fs.Bool("rotate", false, "生成并轮换 API Key")
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	if err := rejectPositional(fs); err != nil {
		return err
	}
	if *rotate && strings.TrimSpace(*setVal) != "" {
		return errors.New("--set 与 --rotate 不能同时使用")
	}
	path := r.deps.Config.APIKeyFile
	if strings.TrimSpace(path) == "" {
		return errors.New("API_KEY_FILE 未配置")
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	var key string
	var err error
	switch {
	case *rotate:
		key, err = rotateAPIKeyFile(path)
	case strings.TrimSpace(*setVal) != "":
		trimmed := strings.TrimSpace(*setVal)
		if verr := validateSecretValue(trimmed, 16, "API Key"); verr != nil {
			return verr
		}
		if werr := writeFileAtomic0600(path, trimmed+"\n"); werr != nil {
			return werr
		}
		key = trimmed
	default:
		key, err = ensureAPIKeyFile(path)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "接口 API Key（%s）：%s\n说明：仅 /api/cookie* 接口接受 API Key（X-API-Key / Bearer / apikey 参数）。\n", path, key)
	return nil
}
