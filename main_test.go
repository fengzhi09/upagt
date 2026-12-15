package main

import (
	"bytes"
	"context"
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
		code := upgradeAgents([]agent.Agent{okAgent, staleAgent, unsupAgent}, agent.Opts{Manifest: m, Out: &buf})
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
		code := upgradeAgents([]agent.Agent{a}, agent.Opts{Out: &buf})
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
		code := upgradeAgents([]agent.Agent{a}, agent.Opts{DryRun: true, Out: &buf})
		if code != 0 {
			t.Fatalf("演练全部通过时退出码应为 0,实际 %d", code)
		}
		out := buf.String()
		if !strings.Contains(out, "演练结束:成功 1 个,失败 0 个") {
			t.Fatalf("演练模式结尾应打印演练结束汇总,实际:\n%s", out)
		}
	})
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
