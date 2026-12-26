package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
)

type splitMarker struct {
	CreatedAt string           `json:"created_at"`
	Source    string           `json:"source"`
	Target    string           `json:"target"`
	Tables    map[string]int64 `json:"tables"`
	Copied    map[string]int64 `json:"copied"`
}

func (r *Registry) cmdSplitCommentsDB(ctx context.Context, args []string, out io.Writer) error {
	if err := r.deps.requireDB(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("app:split-comments-db", flag.ContinueOnError)
	fs.SetOutput(out)
	status := fs.Bool("status", false, "只读报告主库旧表/目标库/标记状态")
	execute := fs.Bool("execute", false, "复制三表到 comments.sqlite + 校验 + 写 marker")
	rollback := fs.Bool("rollback", false, "仅删除分库标记（不删除 comments.sqlite）")
	chunk := fs.Int("chunk", 20000, "复制分块大小")
	force := fs.Bool("force", false, "强制重建目标库 / 强制回滚")
	if help, err := parseArgs(fs, args); err != nil {
		return err
	} else if help {
		return nil
	}
	if err := rejectPositional(fs); err != nil {
		return err
	}
	actions := 0
	for _, b := range []bool{*status, *execute, *rollback} {
		if b {
			actions++
		}
	}
	if actions == 0 {
		return errors.New("app:split-comments-db 必须指定 --status / --execute / --rollback 之一")
	}
	if actions > 1 {
		return errors.New("app:split-comments-db 的 --status / --execute / --rollback 只能选择一个")
	}
	mainPath, targetPath, markerPath := r.deps.DB.Paths()
	_, markerErr := os.Stat(markerPath)
	active := markerErr == nil
	switch {
	case *rollback:
		return r.splitRollback(ctx, markerPath, out, *force)
	case *status:
		return r.splitStatus(ctx, mainPath, targetPath, markerPath, active, out)
	default:
		return r.splitExecute(ctx, mainPath, targetPath, markerPath, out, *chunk, *force)
	}
}

func (r *Registry) splitRollback(ctx context.Context, markerPath string, out io.Writer, force bool) error {
	missing := make([]string, 0)
	for _, t := range legacyCommentTables {
		ok, err := tableExists(ctx, r.deps.DB.MainRead(), t)
		if err != nil {
			return err
		}
		if !ok {
			missing = append(missing, t)
		}
	}
	if len(missing) > 0 && !force {
		return fmt.Errorf("主库旧表已不存在（%v，可能已执行 --drop），拒绝回滚；如需强制请加 --force", missing)
	}
	if err := os.Remove(markerPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("删除分库标记失败: %w", err)
	}
	if _, err := r.deps.DB.RefreshSplitState(); err != nil {
		return err
	}
	fmt.Fprintf(out, "已回滚评论分库路由：删除标记 %s（comments.sqlite 未删除）\n", markerPath)
	return nil
}

func (r *Registry) splitStatus(ctx context.Context, mainPath, targetPath, markerPath string, active bool, out io.Writer) error {
	fmt.Fprintf(out, "评论分库状态：\n  主库：%s\n  目标库：%s\n  标记（%s）：%v\n", mainPath, targetPath, markerPath, active)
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
	if fi, err := os.Stat(targetPath); err != nil {
		fmt.Fprintf(out, "  目标库文件不存在\n")
		return nil
	} else if fi.IsDir() {
		return fmt.Errorf("目标库路径是目录: %s", targetPath)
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
			fmt.Fprintf(out, "  目标库表 %-14s 不存在\n", t)
			continue
		}
		n, err := tableCount(ctx, target, t)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "  目标库表 %-14s %d 行\n", t, n)
	}
	return nil
}
