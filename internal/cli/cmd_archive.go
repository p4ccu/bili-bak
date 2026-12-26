package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func (r *Registry) cmdArchiveLegacyComments(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("app:archive-legacy-comments", flag.ContinueOnError)
	fs.SetOutput(out)
	status := fs.Bool("status", false, "只读报告归档/分库状态")
	execute := fs.Bool("execute", false, "归档主库旧评论三表到独立 SQLite")
	drop := fs.Bool("drop", false, "归档校验通过后删除主库旧表并 VACUUM（需与 --execute 同用）")
	archivePath := fs.String("archive", "", "归档文件路径（默认主库同目录 comments-legacy-archive-YYYYmmdd-His.sqlite）")
	restore := fs.Bool("restore", false, "从归档恢复主库旧表")
	fromPath := fs.String("from", "", "恢复来源归档文件路径（与 --restore 联用）")
	chunk := fs.Int("chunk", 20000, "复制分块大小")
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	if err := rejectPositional(fs); err != nil {
		return err
	}
	if *drop && !*execute {
		return errors.New("--drop 必须与 --execute 同用（校验通过后才删除旧表）")
	}
	actions := 0
	for _, b := range []bool{*status, *execute, *restore} {
		if b {
			actions++
		}
	}
	if actions == 0 {
		return errors.New("app:archive-legacy-comments 必须指定 --status / --execute / --restore 之一")
	}
	if actions > 1 {
		return errors.New("app:archive-legacy-comments 的 --status / --execute / --restore 只能选择一个")
	}
	mainPath, targetPath, markerPath := r.deps.DB.Paths()
	_, markerErr := os.Stat(markerPath)
	active := markerErr == nil
	if *status {
		return r.archiveStatus(ctx, mainPath, targetPath, markerPath, active, out)
	}
	if *restore {
		return r.archiveRestore(ctx, strings.TrimSpace(*fromPath), out, *chunk)
	}
	return r.archiveExecute(ctx, mainPath, strings.TrimSpace(*archivePath), out, *chunk, *drop)
}

func (r *Registry) archiveStatus(ctx context.Context, mainPath, targetPath, markerPath string, active bool, out io.Writer) error {
	fmt.Fprintf(out, "旧评论表归档状态：\n  主库：%s\n  目标库：%s\n  标记（%s）：%v\n", mainPath, targetPath, markerPath, active)
	for _, t := range legacyCommentTables {
		ok, err := tableExists(ctx, r.deps.DB.MainRead(), t)
		if err != nil {
			return err
		}
		if !ok {
			fmt.Fprintf(out, "  主库旧表 %-14s 不存在（可能已归档删除）\n", t)
			continue
		}
		n, err := tableCount(ctx, r.deps.DB.MainRead(), t)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "  主库旧表 %-14s %d 行\n", t, n)
	}
	if fi, err := os.Stat(targetPath); err != nil || fi.IsDir() {
		fmt.Fprintln(out, "  评论库文件不存在")
		return nil
	}
	target, err := openSQLite(targetPath, false)
	if err != nil {
		return err
	}
	defer target.Close()
	for _, t := range legacyCommentTables {
		ok, err := tableExists(ctx, target, t)
		if err != nil {
			return err
		}
		if !ok {
			fmt.Fprintf(out, "  评论库表 %-14s 不存在\n", t)
			continue
		}
		n, err := tableCount(ctx, target, t)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "  评论库表 %-14s %d 行\n", t, n)
	}
	return nil
}

// archiveGate 归档硬闸门：拆分激活 + 评论库行数与主库旧表逐表一致。
func (r *Registry) archiveGate(ctx context.Context) error {
	if !r.deps.DB.SplitActive() {
		return errors.New("评论分库未激活（comments-db-split.json 不存在），拒绝归档主库旧表")
	}
	_, targetPath, _ := r.deps.DB.Paths()
	if fi, err := os.Stat(targetPath); err != nil || fi.IsDir() {
		return fmt.Errorf("评论库文件不可用: %s", targetPath)
	}
	target, err := openSQLite(targetPath, false)
	if err != nil {
		return err
	}
	defer target.Close()
	for _, t := range legacyCommentTables {
		mainExists, err := tableExists(ctx, r.deps.DB.MainRead(), t)
		if err != nil {
			return err
		}
		if !mainExists {
			return fmt.Errorf("主库旧表 %s 不存在，无法归档", t)
		}
		targetExists, err := tableExists(ctx, target, t)
		if err != nil {
			return err
		}
		if !targetExists {
			return fmt.Errorf("评论库缺少表 %s，无法校验", t)
		}
		mainCount, err := tableCount(ctx, r.deps.DB.MainRead(), t)
		if err != nil {
			return err
		}
		targetCount, err := tableCount(ctx, target, t)
		if err != nil {
			return err
		}
		if mainCount != targetCount {
			return fmt.Errorf("归档闸门拒绝：%s 行数不一致（主库旧表 %d，评论库 %d）", t, mainCount, targetCount)
		}
	}
	return nil
}

func (r *Registry) archiveRestore(ctx context.Context, from string, out io.Writer, chunk int) error {
	if from == "" {
		return errors.New("--restore 需要同时提供 --from=<归档文件路径>")
	}
	abs, err := filepath.Abs(from)
	if err != nil {
		return err
	}
	if fi, err := os.Stat(abs); err != nil || fi.IsDir() {
		return fmt.Errorf("归档文件不存在或不可读: %s", abs)
	}
	if chunk < 1 {
		chunk = 20000
	}
	archive, err := openSQLite(abs, false)
	if err != nil {
		return err
	}
	defer archive.Close()
	mainWrite := r.deps.DB.MainWrite()
	restored := make(map[string]int64, len(legacyCommentTables))
	for _, t := range legacyCommentTables {
		ok, err := tableExists(ctx, archive, t)
		if err != nil {
			return err
		}
		if !ok {
			fmt.Fprintf(out, "归档中未含表 %s，跳过\n", t)
			continue
		}
		mainExists, err := tableExists(ctx, r.deps.DB.MainRead(), t)
		if err != nil {
			return err
		}
		if !mainExists {
			if err := copySchema(ctx, archive, mainWrite, []string{t}, false); err != nil {
				return err
			}
		}
		n, err := copyTableRows(ctx, archive, mainWrite, t, chunk)
		if err != nil {
			return err
		}
		restored[t] = n
	}
	for _, t := range legacyCommentTables {
		if n, ok := restored[t]; ok {
			fmt.Fprintf(out, "已从归档 %s 恢复主库旧表 %-14s %d 行\n", abs, t, n)
		}
	}
	return nil
}
