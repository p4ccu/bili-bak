package cli

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"math"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// parseArgs 解析命令参数；返回 help=true 表示触发 -h/--help（调用方应直接返回 nil）。
func parseArgs(fs *flag.FlagSet, args []string) (help bool, err error) {
	err = fs.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("参数解析失败: %w", err)
	}
	return false, nil
}

// rejectPositional 拒绝意外位置参数（无位置参数的命令使用）。
func rejectPositional(fs *flag.FlagSet) error {
	if fs.NArg() > 0 {
		return fmt.Errorf("不支持的位置参数: %s", strings.Join(fs.Args(), " "))
	}
	return nil
}

// optionalPositionalInt64 解析最多 1 个可选位置参数（如 video_id）；非法返回错误。
func optionalPositionalInt64(fs *flag.FlagSet, name string) (int64, bool, error) {
	if fs.NArg() == 0 {
		return 0, false, nil
	}
	if fs.NArg() > 1 {
		return 0, false, fmt.Errorf("位置参数过多: %s", strings.Join(fs.Args(), " "))
	}
	raw := strings.TrimSpace(fs.Arg(0))
	if raw == "" {
		return 0, false, nil
	}
	n, err := parseInt64Loose(raw)
	if err != nil || n <= 0 {
		return 0, false, fmt.Errorf("%s 必须为正整数: %q", name, raw)
	}
	return n, true, nil
}

func visitedFlags(fs *flag.FlagSet) map[string]bool {
	out := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { out[f.Name] = true })
	return out
}

func parseOptionalInt64(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	return parseInt64Loose(s)
}

// maxExactFloatInt 是 float64 可精确表示整数的上界（2^53），超界一律拒绝以免静默丢精度。
const maxExactFloatInt = 1 << 53

// parseInt64Loose 解析整数字符串：
//   - 十进制整数（可带正负号）直接解析；
//   - 兼容 JS/PHP 把大整数写成浮点（如 JSON 数字 "1.24416686e+08"、"124416686.0"）的场景，
//     仅接受「数学上等于 int64 整数且在 float64 精确范围内」的值，等价 PHP 的 (int) 语义；
//   - "1.5"、"abc" 等非整数一律报错，避免静默向下取整。
func parseInt64Loose(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n, nil
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil &&
		!math.IsNaN(f) && !math.IsInf(f, 0) &&
		f == math.Trunc(f) && math.Abs(f) <= maxExactFloatInt {
		return int64(f), nil
	}
	return 0, fmt.Errorf("非法整数: %q", s)
}

// openSQLite 打开额外 SQLite 文件（分库拆分/归档用）；相对路径转为绝对路径。
func openSQLite(path string, foreignKeys bool) (*sql.DB, error) {
	abs, err := filepath.Abs(strings.TrimSpace(path))
	if err != nil {
		return nil, err
	}
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	if foreignKeys {
		q.Add("_pragma", "foreign_keys(1)")
	} else {
		q.Add("_pragma", "foreign_keys(0)")
	}
	dsn := (&url.URL{Scheme: "file", Path: filepath.ToSlash(abs), RawQuery: q.Encode()}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("打开 SQLite %s 失败: %w", abs, err)
	}
	return db, nil
}

// dirSize 统计目录下普通文件总字节数（等价 du -sb 的字节和）。
func dirSize(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil || entry == nil || entry.IsDir() {
			return nil
		}
		if fi, statErr := entry.Info(); statErr == nil && fi.Mode().IsRegular() {
			total += fi.Size()
		}
		return nil
	})
	return total
}
