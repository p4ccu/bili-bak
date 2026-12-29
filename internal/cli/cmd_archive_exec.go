package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func (r *Registry) archiveExecute(ctx context.Context, mainPath, archiveOpt string, out io.Writer, chunk int, drop bool) error {
	if err := r.archiveGate(ctx); err != nil {
		return err
	}
	if chunk < 1 {
		chunk = 20000
	}
	archivePath := archiveOpt
	if archivePath == "" {
		archivePath = filepath.Join(filepath.Dir(mainPath),
			"comments-legacy-archive-"+r.deps.Now().In(storageLocation()).Format("20060102-150405")+".sqlite")
	}
	abs, err := filepath.Abs(archivePath)
	if err != nil {
		return err
	}
	if _, err := os.Stat(abs); err == nil {
		return fmt.Errorf("归档文件已存在，拒绝覆盖: %s", abs)
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return err
	}
	archive, err := openSQLite(abs, false)
	if err != nil {
		return err
	}
	defer archive.Close()
	mainWrite := r.deps.DB.MainWrite()
	if err := copySchema(ctx, mainWrite, archive, legacyCommentTables, false); err != nil {
		return err
	}
	copied := make(map[string]int64, len(legacyCommentTables))
	for _, t := range legacyCommentTables {
		n, err := copyTableRows(ctx, mainWrite, archive, t, chunk)
		if err != nil {
			return err
		}
		copied[t] = n
	}
	if err := verifyCopiedTables(ctx, mainWrite, archive, legacyCommentTables); err != nil {
		return err
	}
	fmt.Fprintf(out, "旧评论三表已归档到 %s：\n", abs)
	for _, t := range legacyCommentTables {
		fmt.Fprintf(out, "  %-14s %d 行（校验通过）\n", t, copied[t])
	}
	if !drop {
		fmt.Fprintln(out, "未指定 --drop，主库旧表保持不动")
		return nil
	}
	for _, t := range legacyCommentTables {
		if _, err := mainWrite.ExecContext(ctx, `DROP TABLE IF EXISTS `+quoteIdent(t)); err != nil {
			return fmt.Errorf("删除主库旧表 %s 失败: %w", t, err)
		}
	}
	var busy, logFrames, checkpointed int64
	if err := mainWrite.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).
		Scan(&busy, &logFrames, &checkpointed); err != nil {
		return fmt.Errorf("WAL checkpoint 失败: %w", err)
	}
	if busy != 0 {
		return fmt.Errorf("WAL checkpoint 未完成（busy=%d, log=%d, checkpointed=%d），跳过 VACUUM 以免 SQLITE_BUSY", busy, logFrames, checkpointed)
	}
	if _, err := mainWrite.ExecContext(ctx, `VACUUM`); err != nil {
		return fmt.Errorf("VACUUM 失败: %w", err)
	}
	fmt.Fprintln(out, "已删除主库旧表 comments / comment_users / emotes，并完成 WAL checkpoint + VACUUM")
	return nil
}
