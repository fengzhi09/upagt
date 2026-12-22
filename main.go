// Command upagt shows and upgrades the AI agent CLIs installed on this machine.
package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/fengzhi09/upagt/internal/agent"
	"github.com/fengzhi09/upagt/internal/manifest"
	"github.com/fengzhi09/upagt/internal/tui"
)

//go:embed agents.json
var embeddedAgents []byte

var version = "dev"

const defaultGHProxy = "https://ghfast.top/"

// options is the parsed command line. status and all are flags, so their order
// relative to agent names does not matter.
type options struct {
	names       []string
	all         bool
	status      bool
	dryRun      bool
	force       bool
	ghProxy     string
	manifestSrc string
	help        bool
	version     bool
}

func usageText() string {
	names := make([]string, 0, len(agent.All))
	for _, a := range agent.All {
		names = append(names, a.Name)
	}
	return fmt.Sprintf(`upagt — 查看并升级本机的 AI Agent CLI

用法:
  upagt                      进入交互界面,空格勾选要升级的 agent
  upagt all                  升级全部 agent
  upagt <name> [<name>...]   升级指定 agent
  upagt status [name...]     非交互表格:当前版本、最新版本、状态
  upagt all status           同上,status 与 all 都是标志位,顺序无关
  upagt --help               显示本帮助

参数:
  --dry-run              只打印将要执行的命令
  --force                跳过会话闸门直接升级，不干预会话也不终止进程
  --gh-proxy[=URL]       给 GitHub 下载链接加前缀,默认 https://ghfast.top/
  --manifest <URL|文件>  指定清单,覆盖平台支持、最新版本与下载地址
  --version              显示 upagt 版本

可用 agent:
  %s

清单:
  平台支持与可选的版本覆盖来自 agents.json。默认依次尝试
  GitHub raw、Gitee raw,都不可达时用内置默认。
  环境变量 UPAGT_MANIFEST 等价于 --manifest;
  UPAGT_MANIFEST_URLS 用逗号分隔,可改默认来源列表。

示例:
  upagt
  upagt kimi codex
  upagt orca --gh-proxy
  upagt --dry-run all
`, strings.Join(names, "  "))
}

// parseArgs turns the command line into options. Combining all with explicit
// agent names is rejected: it is ambiguous, and silently upgrading everything
// is the wrong reading.
func parseArgs(args []string) (options, error) {
	o := options{manifestSrc: os.Getenv("UPAGT_MANIFEST")}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-h" || a == "--help":
			o.help = true
		case a == "--version":
			o.version = true
		case a == "--dry-run":
			o.dryRun = true
		case a == "--force":
			o.force = true
		case a == "--gh-proxy":
			if i+1 < len(args) && isURL(args[i+1]) {
				i++
				o.ghProxy = args[i]
			} else {
				o.ghProxy = defaultGHProxy
			}
		case strings.HasPrefix(a, "--gh-proxy="):
			o.ghProxy = strings.TrimPrefix(a, "--gh-proxy=")
		case a == "--manifest" || strings.HasPrefix(a, "--manifest="):
			if a == "--manifest" {
				if i+1 >= len(args) {
					return o, fmt.Errorf("--manifest 需要一个 URL 或文件路径")
				}
				i++
				o.manifestSrc = args[i]
			} else {
				o.manifestSrc = strings.TrimPrefix(a, "--manifest=")
			}
		case a == "status":
			o.status = true
		case a == "all":
			o.all = true
		case strings.HasPrefix(a, "-"):
			return o, fmt.Errorf("未知参数: %s", a)
		default:
			o.names = append(o.names, a)
		}
	}
	if o.all && len(o.names) > 0 {
		return o, fmt.Errorf("all 不能与具体 agent 同时使用: %s", strings.Join(o.names, " "))
	}
	return o, nil
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	o, err := parseArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		fmt.Fprintln(os.Stderr, "运行 upagt --help 查看用法。")
		return 2
	}
	if o.help {
		fmt.Print(usageText())
		return 0
	}
	if o.version {
		fmt.Println(version)
		return 0
	}

	opts := agent.Opts{In: os.Stdin, Out: os.Stdout, DryRun: o.dryRun, Force: o.force, GHProxy: o.ghProxy}
	m, err := loadManifest(context.Background(), o.manifestSrc)
	if err != nil {
		fmt.Fprintln(os.Stderr, "读取清单失败:", err)
		return 1
	}
	opts.Manifest = m

	if o.status {
		return showStatus(o.names, o.all, opts)
	}
	if o.all {
		return upgradeAll(agent.All, opts)
	}
	if len(o.names) == 0 {
		return runTUI(opts)
	}
	return upgrade(o.names, opts)
}

// printBanner writes the first line of the run: the version of upagt and
// what it does.
func printBanner(w io.Writer) {
	fmt.Fprintln(w, tui.Banner(version))
}

// loadManifest resolves the manifest: an explicit source wins, otherwise the
// default sources are tried in order over the embedded copy.
func loadManifest(ctx context.Context, explicit string) (*manifest.Manifest, error) {
	base, err := manifest.Parse(embeddedAgents)
	if err != nil {
		base = &manifest.Manifest{Agents: map[string]manifest.Entry{}}
	}
	base.Source = "内置默认"
	if explicit != "" {
		m, err := manifest.Load(ctx, explicit)
		if err != nil {
			return nil, err
		}
		return manifest.Merge(base, m), nil
	}
	sources := manifest.DefaultSources
	if env := os.Getenv("UPAGT_MANIFEST_URLS"); env != "" {
		sources = nil
		for _, s := range strings.Split(env, ",") {
			if s = strings.TrimSpace(s); s != "" {
				sources = append(sources, s)
			}
		}
	}
	return manifest.Fetch(ctx, sources, base), nil
}

func isURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func showStatus(names []string, all bool, opts agent.Opts) int {
	agents := agent.All
	if !all && len(names) > 0 {
		agents = nil
		for _, n := range names {
			a, ok := agent.Lookup(n)
			if !ok {
				unknown(n)
				return 2
			}
			agents = append(agents, a)
		}
	}
	return printStatus(agents, opts)
}

// printStatus prints the version table. An agent whose latest version has no
// query interface shows "最新未知" instead of a failed query: the agent is
// installed, only the newest version cannot be read.
func printStatus(agents []agent.Agent, opts agent.Opts) int {
	printBanner(os.Stdout)
	fmt.Printf("清单: %s\n", opts.Manifest.Source)
	fmt.Printf("%-16s %-22s %-22s %s\n", "NAME", "当前版本", "最新版本", "状态")
	for _, a := range agents {
		cur, latest, st, err := agent.Evaluate(context.Background(), a, opts)
		if err != nil {
			if errors.Is(err, agent.ErrLatestUnknown) {
				fmt.Printf("%-16s %-22s %-22s %s\n", a.Name, orDash(cur), orDash(latest), "最新未知")
				continue
			}
			fmt.Printf("%-16s %-22s %-22s %s (%v)\n", a.Name, orDash(cur), orDash(latest), st, err)
			continue
		}
		fmt.Printf("%-16s %-22s %-22s %s\n", a.Name, orDash(cur), orDash(latest), st)
	}
	return 0
}

// upgradeAll upgrades every agent of the list, minus the ones the
// manifest rules out on this platform. A skipped agent is not a failure: the
// user asked for all of them, not for that one by name.
func upgradeAll(agents []agent.Agent, opts agent.Opts) int {
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	printBanner(opts.Out)
	supported := make([]agent.Agent, 0, len(agents))
	var skipped []string
	for _, a := range agents {
		if !a.Supported(opts) {
			skipped = append(skipped, a.Name)
			continue
		}
		supported = append(supported, a)
	}
	if len(skipped) > 0 {
		fmt.Fprintf(opts.Out, "跳过 %s:当前平台 %s 不支持\n", strings.Join(skipped, " "), agent.Platform())
	}
	return upgradeAgents(supported, opts, true)
}

func upgrade(names []string, opts agent.Opts) int {
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	printBanner(opts.Out)
	agents := make([]agent.Agent, 0, len(names))
	for _, n := range names {
		a, ok := agent.Lookup(n)
		if !ok {
			unknown(n)
			return 2
		}
		agents = append(agents, a)
	}
	return upgradeAgents(agents, opts, false)
}

// stoppedByGate reports whether the error is the session gate leaving a
// running agent alone instead of upgrading it.
func stoppedByGate(err error) bool {
	return errors.Is(err, agent.ErrSkipped) || errors.Is(err, agent.ErrAborted)
}

// upgradeAgents upgrades the agents one after the other. Under all, an agent
// the session gate skipped or aborted is only reported, the same way an
// unsupported platform is: the gate already said why, and the user asked for
// everything, not for that one by name. Named, the same agent is a failure.
func upgradeAgents(agents []agent.Agent, opts agent.Opts, all bool) int {
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	ctx := context.Background()
	failed, skipped := 0, 0
	for _, a := range agents {
		fmt.Fprintf(opts.Out, "\n=== %s ===\n", a.Name)
		cur, latest, st, err := agent.Evaluate(ctx, a, opts)
		if err != nil {
			fmt.Fprintf(opts.Out, "版本查询失败: %v\n", err)
		} else {
			fmt.Fprintf(opts.Out, "%s → %s (%s)\n", orDash(cur), orDash(latest), st)
		}
		fmt.Fprintf(opts.Out, "动作: %s\n", agent.ActionFor(st))
		err = a.UpgradeVerified(ctx, opts)
		if err != nil && all && stoppedByGate(err) {
			skipped++
			continue
		}
		if err != nil {
			fmt.Fprintf(opts.Out, "✗ %s 失败: %v\n", a.Name, err)
			failed++
			continue
		}
		if opts.DryRun {
			fmt.Fprintf(opts.Out, "· %s 演练结束,未执行任何命令\n", a.Name)
			continue
		}
		fmt.Fprintf(opts.Out, "✓ %s 完成\n", a.Name)
	}
	succeeded := len(agents) - failed - skipped
	label := "完成"
	if opts.DryRun {
		label = "演练结束"
	}
	if failed > 0 {
		fmt.Fprintf(opts.Out, "\n%d 个 agent 失败。\n", failed)
		fmt.Fprintf(opts.Out, "%s:成功 %d 个,失败 %d 个,跳过 %d 个\n", label, succeeded, failed, skipped)
		return 1
	}
	fmt.Fprintf(opts.Out, "\n%s:成功 %d 个,失败 %d 个,跳过 %d 个\n", label, succeeded, failed, skipped)
	return 0
}

func unknown(name string) {
	fmt.Fprintf(os.Stderr, "未知 agent: %s\n运行 upagt --help 查看可用项。\n", name)
}

func runTUI(opts agent.Opts) int {
	p := tea.NewProgram(tui.New(agent.All, opts, tui.Banner(version)))
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "界面运行失败:", err)
		return 1
	}
	return 0
}
