package api

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func randomBase64URL(nBytes int) (string, error) {
	if nBytes < 1 {
		nBytes = 32
	}
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func writeFileAtomic0600(path, content string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("文件路径为空")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return err
	}
	return nil
}

// ensurePasswordFile 读取密码文件；缺失/为空时生成 32 字节 base64url 密码并原子写入（0600）。
func ensurePasswordFile(path string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("密码文件路径为空")
	}
	if data, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(data)) != "" {
		return nil
	}
	secret, err := randomBase64URL(32)
	if err != nil {
		return fmt.Errorf("生成密码失败: %w", err)
	}
	return writeFileAtomic0600(path, secret+"\n")
}

// ensureAPIKeyFile 读取 api-key.txt；缺失/为空时生成 43 字符 base64url 密钥并原子写入（0600）。
func ensureAPIKeyFile(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", ErrAPIKeyNotConfigured
	}
	if data, err := os.ReadFile(path); err == nil {
		if key := strings.TrimSpace(string(data)); key != "" {
			return key, nil
		}
	}
	return rotateAPIKeyFile(path)
}

// rotateAPIKeyFile 生成新 API Key 并原子覆盖文件（0600）。
func rotateAPIKeyFile(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", ErrAPIKeyNotConfigured
	}
	key, err := randomBase64URL(32)
	if err != nil {
		return "", fmt.Errorf("生成 API Key 失败: %w", err)
	}
	if err := writeFileAtomic0600(path, key+"\n"); err != nil {
		return "", fmt.Errorf("写入 API Key 文件失败: %w", err)
	}
	return key, nil
}

func absoluteFilePath(path string) string {
	if abs, err := filepath.Abs(strings.TrimSpace(path)); err == nil {
		return abs
	}
	return strings.TrimSpace(path)
}
