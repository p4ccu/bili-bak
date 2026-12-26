package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func (r *Registry) splitExecute(ctx context.Context, mainPath, targetPath, markerPath string, out io.Writer, chunk int, force bool) error {
	if chunk < 1 {
		chunk = 20000
	}
	if fi, err := os.Stat(targetPath); err == nil {
		if fi.IsDir() {
			return fmt.Errorf("目标库路径是目录: %s", targetPath)
		}
		if fi.Size() > 0 && !force {
			return fmt.Errorf("目标库已存在且非空（%s），拒绝覆盖；使用 --force 重建", targetPath)
		}
		for _, p := range []string{targetPath, targetPath + "-wal", targetPath + "-shm"} {
			if rmErr := os.Remove(p); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				return fmt.Errorf("清理旧目标副本失败 %s: %w", p, rmErr)
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		return err
	}
	probe, err := os.OpenFile(targetPath+".tmp", os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("目标目录不可写: %w", err)
	}
	_ = probe.Close()
	_ = os.Remove(targetPath + ".tmp")

	target, err := openSQLite(targetPath, false)
	if err != nil {
		return err
	}
	defer target.Close()
	startAt := r.deps.nowString()
	if err := copySchema(ctx, r.deps.DB.MainWrite(), target, legacyCommentTables, true); err != nil {
		return err
	}
	copied := make(map[string]int64, len(legacyCommentTables))
	for _, t := range legacyCommentTables {
		n, err := copyTableRows(ctx, r.deps.DB.MainWrite(), target, t, chunk)
		if err != nil {
			return err
		}
		copied[t] = n
		if n2, cerr := compensateIncremental(ctx, r.deps.DB.MainWrite(), target, t, startAt); cerr == nil && n2 > 0 {
			copied[t] += n2
		}
	}
	if err := verifyCopiedTables(ctx, r.deps.DB.MainWrite(), target, legacyCommentTables); err != nil {
		return err
	}
	counts := make(map[string]int64, len(legacyCommentTables))
	for _, t := range legacyCommentTables {
		n, err := tableCount(ctx, target, t)
		if err != nil {
			return err
		}
		counts[t] = n
	}
	marker := splitMarker{
		CreatedAt: startAt, Source: mainPath, Target: targetPath,
		Tables: counts, Copied: copied,
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(marker); err != nil {
		return err
	}
	if err := os.WriteFile(markerPath, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("写入分库标记失败: %w", err)
	}
	if _, err := r.deps.DB.RefreshSplitState(); err != nil {
		return err
	}
	fmt.Fprintf(out, "评论分库拆分完成并写入标记 %s：\n", markerPath)
	for _, t := range legacyCommentTables {
		fmt.Fprintf(out, "  %-14s 复制 %d 行 / 校验后 %d 行\n", t, copied[t], counts[t])
	}
	return nil
}
