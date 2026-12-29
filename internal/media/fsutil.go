package media

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// appendLogAttrs 返回 base 追加 extra 后的新切片（供 media 包结构化日志附加视频上下文）。
func appendLogAttrs(base []any, extra ...any) []any {
	out := make([]any, 0, len(base)+len(extra))
	out = append(out, base...)
	out = append(out, extra...)
	return out
}

// WriteFileAtomic 原子替换写入文件（同目录临时文件 + rename）：
// 解决旧版容器遗留的 root 属主只读文件（0644 root:root）在降权后的可写目录中直接覆盖报
// permission denied 的问题（目录具备写权限且无粘滞位时 rename 可替换任意属主文件）。
// 失败时清理临时文件，不改动目标文件内容。
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	tmp, err := os.CreateTemp(dir, "."+base+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := replaceFileAtomic(tmpName, path); err != nil {
		return fmt.Errorf("media: 原子写入 %s 失败: %w", path, err)
	}
	cleanup = false
	return nil
}

// replaceFileAtomic 用同目录临时文件原子替换目标文件：
// 优先直接 rename（Unix 在目录可写时可替换任意属主/只读文件）；
// 个别共享文件系统 rename 覆盖失败时退回“先删除旧目标再重命名”。
// 调用方负责在失败时清理临时文件。
func replaceFileAtomic(tmpPath, target string) error {
	if err := os.Rename(tmpPath, target); err == nil {
		return nil
	}
	if removeErr := os.Remove(target); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
		return fmt.Errorf("media: 原子替换 %s 失败: %w", target, removeErr)
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return fmt.Errorf("media: 原子替换 %s 失败: %w", target, err)
	}
	return nil
}
