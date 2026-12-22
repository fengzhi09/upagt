package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/fengzhi09/upagt/internal/agent"
	"github.com/fengzhi09/upagt/internal/manifest"
)

func TestParseArgsTreatsStatusAndAllAsFlags(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		status  bool
		all     bool
		dryRun  bool
		names   []string
		wantErr bool
	}{
		{name: "status", args: []string{"status"}, status: true},
		{name: "all", args: []string{"all"}, all: true},
		{name: "all then status", args: []string{"all", "status"}, status: true, all: true},
		{name: "status then all", args: []string{"status", "all"}, status: true, all: true},
		{name: "dry run all status", args: []string{"--dry-run", "all", "status"}, status: true, all: true, dryRun: true},
		{name: "names", args: []string{"kimi", "codex"}, names: []string{"kimi", "codex"}},
		{name: "status with name", args: []string{"status", "kimi"}, status: true, names: []string{"kimi"}},
		{name: "all with name is rejected", args: []string{"all", "codex"}, wantErr: true},
		{name: "all status with name is rejected", args: []string{"all", "status", "codex"}, wantErr: true},
		{name: "unknown flag", args: []string{"--nope"}, wantErr: true},
		{name: "manifest without value", args: []string{"--manifest"}, wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o, err := parseArgs(c.args)
			if c.wantErr {
				if err == nil {
					t.Fatal("应当报错")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if o.status != c.status || o.all != c.all || o.dryRun != c.dryRun {
				t.Fatalf("status=%v all=%v dryRun=%v,应为 %v %v %v", o.status, o.all, o.dryRun, c.status, c.all, c.dryRun)
			}
			if strings.Join(o.names, ",") != strings.Join(c.names, ",") {
				t.Fatalf("names = %v,应为 %v", o.names, c.names)
			}
		})
	}
}

func TestParseArgsProxyAndManifest(t *testing.T) {
	o, err := parseArgs([]string{"--gh-proxy", "https://mirror.example/", "orca"})
	if err != nil || o.ghProxy != "https://mirror.example/" || len(o.names) != 1 {
		t.Fatalf("ghProxy=%q names=%v err=%v", o.ghProxy, o.names, err)
	}
	o, err = parseArgs([]string{"--gh-proxy=https://mirror.example", "orca"})
	if err != nil || o.ghProxy != "https://mirror.example" {
		t.Fatalf("ghProxy=%q err=%v", o.ghProxy, err)
	}
	o, err = parseArgs([]string{"--manifest", "/tmp/agents.json"})
	if err != nil || o.manifestSrc != "/tmp/agents.json" {
		t.Fatalf("manifestSrc=%q err=%v", o.manifestSrc, err)
	}
	o, err = parseArgs([]string{"--manifest=/tmp/other.json"})
	if err != nil || o.manifestSrc != "/tmp/other.json" {
		t.Fatalf("manifestSrc=%q err=%v", o.manifestSrc, err)
	}
}

func TestUsageListsEveryAgent(t *testing.T) {
	u := usageText()
	for _, a := range agent.All {
		if !strings.Contains(u, a.Name) {
			t.Fatalf("帮助里缺少 %s", a.Name)
		}
	}
}

func TestUpgradeAgentsSummaryAndVerification(t *testing.T) {
	t.Run("mixed success and verification failure", func(t *testing.T) {
		okCur := "1.0.0"
		okAgent := agent.Agent{
			Name:    "ok-agent",
			Current: func(context.Context) (string, error) { return okCur, nil },
			Latest:  func(context.Context, agent.Opts) (string, error) { return "2.0.0", nil },
			Upgrade: func(context.Context, agent.Opts) error {
				okCur = "2.0.0"
				return nil
			},
		}
		staleAgent := agent.Agent{
			Name:    "stale-agent",
			Current: func(context.Context) (string, error) { return "1.0.0", nil },
			Latest:  func(context.Context, agent.Opts) (string, error) { return "2.0.0", nil },
			Upgrade: func(context.Context, agent.Opts) error { return nil },
		}
		unsupAgent := agent.Agent{
			Name:    "unsup-agent",
			Current: func(context.Context) (string, error) { return "1.0.0", nil },
			Latest:  func(context.Context, agent.Opts) (string, error) { return "2.0.0", nil },
			Upgrade: func(context.Context, agent.Opts) error { return nil },
		}
		m := &manifest.Manifest{Agents: map[string]manifest.Entry{
			"unsup-agent": {Platforms: []string{"plan9/amd64"}},
		}}
		var buf bytes.Buffer
		code := upgradeAgents([]agent.Agent{okAgent, staleAgent, unsupAgent}, agent.Opts{Manifest: m, Out: &buf}, false)
		if code != 1 {
			t.Fatalf("有失败项时退出码应为 1,实际 %d,输出:\n%s", code, buf.String())
		}
		out := buf.String()
		for _, want := range []string{"动作: 更新", "动作: 不支持", "2 个 agent 失败。", "完成:成功 1 个,失败 2 个"} {
			if !strings.Contains(out, want) {
				t.Fatalf("输出应包含 %q,实际:\n%s", want, out)
			}
		}
	})

	t.Run("all succeeded", func(t *testing.T) {
		a := agent.Agent{
			Name:    "ok-agent",
			Current: func(context.Context) (string, error) { return "2.0.0", nil },
			Latest:  func(context.Context, agent.Opts) (string, error) { return "2.0.0", nil },
			Upgrade: func(context.Context, agent.Opts) error { return nil },
		}
		var buf bytes.Buffer
		code := upgradeAgents([]agent.Agent{a}, agent.Opts{Out: &buf}, false)
		if code != 0 {
			t.Fatalf("全部成功时退出码应为 0,实际 %d", code)
		}
		if !strings.Contains(buf.String(), "完成:成功 1 个,失败 0 个") {
			t.Fatalf("全部成功时也应打印明确结果行,实际:\n%s", buf.String())
		}
	})

	t.Run("dry run summary", func(t *testing.T) {
		a := agent.Agent{
			Name:    "dry-agent",
			Current: func(context.Context) (string, error) { return "1.0.0", nil },
			Latest:  func(context.Context, agent.Opts) (string, error) { return "2.0.0", nil },
			Upgrade: func(context.Context, agent.Opts) error { return nil },
		}
		var buf bytes.Buffer
		code := upgradeAgents([]agent.Agent{a}, agent.Opts{DryRun: true, Out: &buf}, false)
		if code != 0 {
			t.Fatalf("演练全部通过时退出码应为 0,实际 %d", code)
		}
		out := buf.String()
		if !strings.Contains(out, "演练结束:成功 1 个,失败 0 个") {
			t.Fatalf("演练模式结尾应打印演练结束汇总,实际:\n%s", out)
		}
	})
}

// The banner is the first line of every mode: the version and what upagt
// does.
func TestBannerIsTheFirstLine(t *testing.T) {
	want := "upagt " + version + " · 查看并升级本机的 AI Agent CLI 与官方桌面版"

	t.Run("status", func(t *testing.T) {
		a := agent.Agent{
			Name:    "banner-agent",
			Current: func(context.Context) (string, error) { return "1.0.0", nil },
			Latest:  func(context.Context, agent.Opts) (string, error) { return "2.0.0", nil },
		}
		m := &manifest.Manifest{Agents: map[string]manifest.Entry{}, Source: "测试清单"}
		out := captureStdout(t, func() {
			printStatus([]agent.Agent{a}, agent.Opts{Manifest: m})
		})
		first := strings.SplitN(out, "\n", 2)[0]
		if first != want {
			t.Fatalf("status 的第一行 = %q,应为 %q", first, want)
		}
		if !strings.Contains(first, version) {
			t.Fatalf("status 的第一行应当含版本号 %q,实际 %q", version, first)
		}
	})

	t.Run("all", func(t *testing.T) {
		a := agent.Agent{
			Name:    "banner-agent",
			Current: func(context.Context) (string, error) { return "1.0.0", nil },
			Latest:  func(context.Context, agent.Opts) (string, error) { return "2.0.0", nil },
			Upgrade: func(context.Context, agent.Opts) error { return nil },
		}
		m := &manifest.Manifest{Agents: map[string]manifest.Entry{}}
		var buf bytes.Buffer
		upgradeAll([]agent.Agent{a}, agent.Opts{Manifest: m, Out: &buf, DryRun: true})
		first := strings.SplitN(buf.String(), "\n", 2)[0]
		if first != want {
			t.Fatalf("非交互升级的第一行 = %q,应为 %q", first, want)
		}
	})

	t.Run("named agent", func(t *testing.T) {
		var buf bytes.Buffer
		captureStderr(t, func() {
			upgrade([]string{"没有这个-agent"}, agent.Opts{Out: &buf})
		})
		first := strings.SplitN(buf.String(), "\n", 2)[0]
		if first != want {
			t.Fatalf("非交互升级的第一行 = %q,应为 %q", first, want)
		}
	})
}

// The banner has to come before the line that says which agents are
// skipped.
func TestBannerComesBeforeSkippedLine(t *testing.T) {
	unsup := agent.Agent{
		Name:    "unsup-agent",
		Current: func(context.Context) (string, error) { return "1.0.0", nil },
		Latest:  func(context.Context, agent.Opts) (string, error) { return "2.0.0", nil },
	}
	m := &manifest.Manifest{Agents: map[string]manifest.Entry{
		"unsup-agent": {Platforms: []string{"plan9/amd64"}},
	}}
	var buf bytes.Buffer
	upgradeAll([]agent.Agent{unsup}, agent.Opts{Manifest: m, Out: &buf, DryRun: true})
	lines := strings.Split(buf.String(), "\n")
	if len(lines) < 2 {
		t.Fatalf("输出应当至少有横幅与跳过两行,实际:\n%s", buf.String())
	}
	if !strings.Contains(lines[0], version) {
		t.Fatalf("第一行应当是横幅,实际 %q", lines[0])
	}
	if !strings.Contains(lines[1], "跳过") {
		t.Fatalf("第二行应当是跳过提示,实际 %q", lines[1])
	}
}

// --kill-running is gone: upagt never terminates a running agent on its own,
// so the flag has nothing left to switch on and must not be accepted.
func TestKillRunningIsGone(t *testing.T) {
	if _, err := parseArgs([]string{"--kill-running", "chatgpt"}); err == nil {
		t.Fatal("--kill-running 已删除,应当作为未知参数报错")
	}
	if strings.Contains(usageText(), "--kill-running") {
		t.Fatal("帮助里不应再出现 --kill-running")
	}
}

// The session gate stops an agent that is running. Under all that is a
// report, the same way an unsupported platform is: the agent is neither a
// success nor a failure, and the summary counts it as skipped.
func TestUpgradeAllDoesNotCountGateStopAsFailure(t *testing.T) {
	stopped := func(name string, stop error) agent.Agent {
		return agent.Agent{
			Name:    name,
			Current: func(context.Context) (string, error) { return "1.0.0", nil },
			Latest:  func(context.Context, agent.Opts) (string, error) { return "2.0.0", nil },
			Upgrade: func(context.Context, agent.Opts) error {
				return fmt.Errorf("%w %s:原因", stop, name)
			},
		}
	}
	okAgent := func(name string) agent.Agent {
		return agent.Agent{
			Name:    name,
			Current: func(context.Context) (string, error) { return "2.0.0", nil },
			Latest:  func(context.Context, agent.Opts) (string, error) { return "2.0.0", nil },
			Upgrade: func(context.Context, agent.Opts) error { return nil },
		}
	}
	t.Run("gate stops are skipped", func(t *testing.T) {
		var buf bytes.Buffer
		agents := []agent.Agent{stopped("skipped-agent", agent.ErrSkipped), stopped("aborted-agent", agent.ErrAborted), okAgent("ok-agent")}
		code := upgradeAgents(agents, agent.Opts{Out: &buf}, true)
		if code != 0 {
			t.Fatalf("all 不应把闸门停下计入失败,退出码应为 0,实际 %d,输出:\n%s", code, buf.String())
		}
		out := buf.String()
		// The reason itself is printed by the gate inside the agent package;
		// here the agent only returns the stop, so nothing may call it a failure.
		if strings.Contains(out, "✗") || strings.Contains(out, "个 agent 失败。") {
			t.Fatalf("闸门停下的 agent 不应打印失败,实际:\n%s", out)
		}
		if !strings.Contains(out, "完成:成功 1 个,失败 0 个,跳过 2 个") {
			t.Fatalf("闸门停下的 agent 应计为跳过,实际:\n%s", out)
		}
	})

	t.Run("a real failure next to a gate stop", func(t *testing.T) {
		broken := agent.Agent{
			Name:    "broken-agent",
			Current: func(context.Context) (string, error) { return "1.0.0", nil },
			Latest:  func(context.Context, agent.Opts) (string, error) { return "2.0.0", nil },
			Upgrade: func(context.Context, agent.Opts) error { return errors.New("boom") },
		}
		var buf bytes.Buffer
		agents := []agent.Agent{broken, stopped("skipped-agent", agent.ErrSkipped), okAgent("ok-agent")}
		code := upgradeAgents(agents, agent.Opts{Out: &buf}, true)
		if code != 1 {
			t.Fatalf("有真正失败的条目时退出码应为 1,实际 %d,输出:\n%s", code, buf.String())
		}
		if out := buf.String(); !strings.Contains(out, "完成:成功 1 个,失败 1 个,跳过 1 个") {
			t.Fatalf("汇总应分开计成功、失败与跳过,实际:\n%s", out)
		}
	})
}

// An agent named explicitly is one the user asked for, so the same stop is a
// failure, the same way an unsupported platform is; nothing counts as
// skipped then.
func TestUpgradeNamedGateStopFails(t *testing.T) {
	for _, stop := range []error{agent.ErrSkipped, agent.ErrAborted} {
		a := agent.Agent{
			Name:    "stopped-agent",
			Current: func(context.Context) (string, error) { return "1.0.0", nil },
			Latest:  func(context.Context, agent.Opts) (string, error) { return "2.0.0", nil },
			Upgrade: func(context.Context, agent.Opts) error {
				return fmt.Errorf("%w stopped-agent:原因", stop)
			},
		}
		var buf bytes.Buffer
		code := upgradeAgents([]agent.Agent{a}, agent.Opts{Out: &buf}, false)
		if code != 1 {
			t.Fatalf("%v:显式点名时退出码应为 1,实际 %d,输出:\n%s", stop, code, buf.String())
		}
		out := buf.String()
		if !strings.Contains(out, "✗ stopped-agent 失败: "+stop.Error()+" stopped-agent:原因") {
			t.Fatalf("%v:输出应说明该 agent 失败及原因,实际:\n%s", stop, out)
		}
		if !strings.Contains(out, "1 个 agent 失败。") || !strings.Contains(out, "完成:成功 0 个,失败 1 个,跳过 0 个") {
			t.Fatalf("%v:显式点名的 agent 应计为失败,实际:\n%s", stop, out)
		}
	}
}

// captureStdout collects what the function prints on the standard output.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	collected := make(chan string, 1)
	go func() {
		var b bytes.Buffer
		io.Copy(&b, r)
		collected <- b.String()
	}()
	fn()
	w.Close()
	os.Stdout = old
	return <-collected
}

// captureStderr collects what the function prints on the standard error.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	collected := make(chan string, 1)
	go func() {
		var b bytes.Buffer
		io.Copy(&b, r)
		collected <- b.String()
	}()
	fn()
	w.Close()
	os.Stderr = old
	return <-collected
}

// "all" must not fail for good because the manifest has no entry for the current platform.
func TestUpgradeAllSkipsUnsupportedAgents(t *testing.T) {
	cur := "1.0.0"
	okAgent := agent.Agent{
		Name:    "ok-agent",
		Current: func(context.Context) (string, error) { return cur, nil },
		Latest:  func(context.Context, agent.Opts) (string, error) { return "2.0.0", nil },
		Upgrade: func(context.Context, agent.Opts) error { cur = "2.0.0"; return nil },
	}
	unsupAgent := agent.Agent{
		Name:    "unsup-agent",
		Current: func(context.Context) (string, error) { return "1.0.0", nil },
		Latest:  func(context.Context, agent.Opts) (string, error) { return "2.0.0", nil },
		Upgrade: func(context.Context, agent.Opts) error { return nil },
	}
	m := &manifest.Manifest{Agents: map[string]manifest.Entry{
		"unsup-agent": {Platforms: []string{"plan9/amd64"}},
	}}
	var buf bytes.Buffer
	code := upgradeAll([]agent.Agent{okAgent, unsupAgent}, agent.Opts{Manifest: m, Out: &buf})
	if code != 0 {
		t.Fatalf("all 跳过不支持的条目后退出码应为 0,实际 %d,输出:\n%s", code, buf.String())
	}
	out := buf.String()
	if !strings.Contains(out, "跳过 unsup-agent") {
		t.Fatalf("输出应说明跳过了哪些 agent,实际:\n%s", out)
	}
	if strings.Contains(out, "unsup-agent 失败") {
		t.Fatalf("跳过的 agent 不应计为失败,实际:\n%s", out)
	}
	if strings.Contains(out, "=== unsup-agent ===") {
		t.Fatalf("跳过的 agent 不应被升级,实际:\n%s", out)
	}
	if !strings.Contains(out, "完成:成功 1 个,失败 0 个") {
		t.Fatalf("汇总只应统计真正处理的 agent,实际:\n%s", out)
	}
}

// An agent named explicitly still reports the error and counts as a failure.
func TestUpgradeNamedUnsupportedAgentStillFails(t *testing.T) {
	m := &manifest.Manifest{Agents: map[string]manifest.Entry{
		"kimi-desktop": {Platforms: []string{"plan9/amd64"}},
	}}
	var buf bytes.Buffer
	code := upgrade([]string{"kimi-desktop"}, agent.Opts{Manifest: m, Out: &buf, DryRun: true})
	if code != 1 {
		t.Fatalf("显式点名不支持的 agent 时退出码应为 1,实际 %d,输出:\n%s", code, buf.String())
	}
	out := buf.String()
	if !strings.Contains(out, "不支持当前平台") {
		t.Fatalf("输出应说明该 agent 不支持当前平台,实际:\n%s", out)
	}
	if !strings.Contains(out, "失败 1 个") {
		t.Fatalf("显式点名的 agent 应计为失败,实际:\n%s", out)
	}
}

// When the latest version cannot be read, the status column says the latest
// is unknown, not that the query failed.
func TestPrintStatusShowsLatestUnknown(t *testing.T) {
	a := agent.Agent{
		Name:    "chatgpt",
		Current: func(context.Context) (string, error) { return "1.2.3", nil },
		Latest:  func(context.Context, agent.Opts) (string, error) { return "", agent.ErrLatestUnknown },
	}
	m := &manifest.Manifest{Agents: map[string]manifest.Entry{}, Source: "测试清单"}
	out := captureStdout(t, func() {
		printStatus([]agent.Agent{a}, agent.Opts{Manifest: m})
	})
	if !strings.Contains(out, "最新未知") {
		t.Fatalf("最新版本未知的 agent 应显示最新未知,实际:\n%s", out)
	}
	if strings.Contains(out, "查询失败") {
		t.Fatalf("最新版本未知的 agent 不应显示查询失败,实际:\n%s", out)
	}
	if !strings.Contains(out, "1.2.3") {
		t.Fatalf("最新版本未知时仍应显示已安装版本,实际:\n%s", out)
	}
}

func TestParseArgsForce(t *testing.T) {
	cases := []struct {
		name  string
		args  []string
		force bool
		all   bool
		dry   bool
		names []string
	}{
		{name: "force with all", args: []string{"--force", "all"}, force: true, all: true},
		{name: "force with name", args: []string{"orca", "--force"}, force: true, names: []string{"orca"}},
		{name: "force with dry run", args: []string{"--dry-run", "--force"}, force: true, dry: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o, err := parseArgs(c.args)
			if err != nil {
				t.Fatal(err)
			}
			if o.force != c.force || o.all != c.all || o.dryRun != c.dry {
				t.Fatalf("force=%v all=%v dryRun=%v,应为 %v %v %v", o.force, o.all, o.dryRun, c.force, c.all, c.dry)
			}
			if strings.Join(o.names, ",") != strings.Join(c.names, ",") {
				t.Fatalf("names = %v,应为 %v", o.names, c.names)
			}
		})
	}
}

func TestUsageMentionsForce(t *testing.T) {
	u := usageText()
	if !strings.Contains(u, "--force") {
		t.Fatal("帮助里应出现 --force")
	}
	if !strings.Contains(u, "跳过会话闸门") {
		t.Fatalf("帮助应说明 --force 的作用,实际:\n%s", u)
	}
}

func TestForcePropagatesInNamedAndAllModes(t *testing.T) {
	for _, all := range []bool{false, true} {
		name := "named"
		if all {
			name = "all"
		}
		t.Run(name, func(t *testing.T) {
			cur := "1.0.0"
			sawForce := false
			a := agent.Agent{
				Name:    "force-agent",
				Current: func(context.Context) (string, error) { return cur, nil },
				Latest:  func(context.Context, agent.Opts) (string, error) { return "2.0.0", nil },
				Upgrade: func(_ context.Context, o agent.Opts) error {
					sawForce = o.Force
					cur = "2.0.0"
					return nil
				},
			}
			m := &manifest.Manifest{Agents: map[string]manifest.Entry{}}
			var buf bytes.Buffer
			opts := agent.Opts{Manifest: m, Out: &buf, Force: true}
			var code int
			if all {
				code = upgradeAll([]agent.Agent{a}, opts)
			} else {
				code = upgradeAgents([]agent.Agent{a}, opts, false)
			}
			if code != 0 {
				t.Fatalf("退出码应为 0,实际 %d,输出:\n%s", code, buf.String())
			}
			if !sawForce {
				t.Error("--force 应传到升级动作")
			}
		})
	}
}
