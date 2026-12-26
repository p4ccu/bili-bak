// Package cli 实现 mybili 单二进制的 29 条运维子命令注册表与执行器
// （对齐 docs/refactor/rules/04_jobs_cron_ops.md §3）。
//
// 每条命令统一接收 (ctx context.Context, args []string, out io.Writer) error：
//   - 可在终端直接运行（out=os.Stdout），实时打印进度；
//   - 也可被 Web 维护工具箱（/api/system/maintenance/run-command）同步捕获输出，
//     或作为 go_jobs `run_cli_command` 异步任务执行并将输出写入 internal/logger。
package cli

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
)

// CommandInfo 是子命令的只读元信息（用于 help / list 输出与测试断言）。
type CommandInfo struct {
	Name    string
	Summary string
	Usage   string
	Aliases []string
}

// Command 是注册到 Registry 的子命令定义。
type Command struct {
	Name    string
	Summary string
	Usage   string
	Aliases []string
	Run     func(ctx context.Context, args []string, out io.Writer) error
}

// Registry 是 29 条 CLI 运维子命令的注册表与执行器（并发安全、无外部依赖）。
type Registry struct {
	deps Deps

	mu      sync.RWMutex
	cmds    map[string]*Command
	order   []string
	aliases map[string]string
}

// NewRegistry 构造注册表，注册全部 29 条运维子命令（并自动归一化 Deps 路径/仓库）。
func NewRegistry(deps Deps) *Registry {
	r := &Registry{
		deps:    deps.normalize(),
		cmds:    make(map[string]*Command),
		aliases: make(map[string]string),
	}
	r.registerDefaults()
	return r
}

// Deps 返回归一化后的依赖副本（供调用方/测试检视）。
func (r *Registry) Deps() Deps { return r.deps }

func (r *Registry) add(cmd Command) {
	name := strings.TrimSpace(cmd.Name)
	if name == "" || cmd.Run == nil {
		return
	}
	c := cmd
	c.Name = name
	if _, exists := r.cmds[name]; !exists {
		r.order = append(r.order, name)
	}
	r.cmds[name] = &c
	for _, alias := range cmd.Aliases {
		alias = strings.TrimSpace(alias)
		if alias == "" || alias == name {
			continue
		}
		r.aliases[alias] = name
	}
}

func (r *Registry) lookup(name string) (*Command, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	name = strings.TrimSpace(name)
	if cmd, ok := r.cmds[name]; ok {
		return cmd, true
	}
	if canonical, ok := r.aliases[name]; ok {
		cmd, exists := r.cmds[canonical]
		return cmd, exists
	}
	return nil, false
}

// Has 判断命令（含别名）是否存在。
func (r *Registry) Has(name string) bool {
	_, ok := r.lookup(name)
	return ok
}

// Names 返回全部已注册命令的规范名称（注册顺序，29 条）。
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]string(nil), r.order...)
}

// Commands 返回全部命令元信息（按名称排序，便于展示/测试）。
func (r *Registry) Commands() []CommandInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]CommandInfo, 0, len(r.order))
	for _, name := range r.order {
		cmd := r.cmds[name]
		out = append(out, CommandInfo{
			Name:    cmd.Name,
			Summary: cmd.Summary,
			Usage:   cmd.Usage,
			Aliases: append([]string(nil), cmd.Aliases...),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// PrintHelp 打印所有可用子命令名称与中文说明（含内置 help/--help/list）。
func (r *Registry) PrintHelp(w io.Writer) {
	if w == nil {
		return
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	fmt.Fprintf(w, "bili-bak 单二进制运维子命令（共 %d 条）：\n\n", len(r.order))
	for _, name := range r.order {
		cmd := r.cmds[name]
		fmt.Fprintf(w, "  %-34s %s\n", cmd.Name, cmd.Summary)
	}
	fmt.Fprintf(w, "\n内置子命令：help / --help / list（打印本清单）\n")
	fmt.Fprintf(w, "用法：bili-bak <command> [flags...]   或   bili-bak serve（启动常驻服务）\n")
}

// List 打印全部规范子命令名称（每行一条）。
func (r *Registry) List(w io.Writer) {
	if w == nil {
		return
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, name := range r.order {
		fmt.Fprintln(w, name)
	}
}

// Execute 解析并执行一次调用：invocation[0] 为子命令名（支持 help/--help/-h/list），其余为参数。
func (r *Registry) Execute(ctx context.Context, invocation []string, out io.Writer) error {
	if out == nil {
		out = io.Discard
	}
	if len(invocation) == 0 {
		r.PrintHelp(out)
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(invocation[0])) {
	case "list":
		r.List(out)
		return nil
	case "help", "--help", "-h":
		r.PrintHelp(out)
		return nil
	}
	return r.Run(ctx, invocation[0], invocation[1:], out)
}

// Run 执行指定命令（name 支持规范名或别名；args 不含命令名本身）。
func (r *Registry) Run(ctx context.Context, name string, args []string, out io.Writer) error {
	cmd, ok := r.lookup(name)
	if !ok {
		return fmt.Errorf("cli: 未知子命令 %q（使用 --help 查看全部 %d 条子命令）", name, len(r.Names()))
	}
	if out == nil {
		out = io.Discard
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return cmd.Run(ctx, args, out)
}
