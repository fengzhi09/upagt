package tui

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/fengzhi09/upagt/internal/agent"
	"github.com/fengzhi09/upagt/internal/setting"
)

func escKey() tea.KeyPressMsg {
	return tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape})
}

func backspaceKey() tea.KeyPressMsg {
	return tea.KeyPressMsg(tea.Key{Code: tea.KeyBackspace})
}

func typeText(m Model, s string) Model {
	for _, r := range s {
		next, _ := m.Update(letter(r))
		m = next.(Model)
	}
	return m
}

func runSlash(t *testing.T, m Model, command string) (Model, tea.Cmd) {
	t.Helper()
	next, _ := m.Update(letter('/'))
	m = next.(Model)
	m = typeText(m, command)
	next, cmd := m.Update(enter())
	return next.(Model), cmd
}

func normalizeOutputLines(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimRight(line, " \t\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func rowNames(m Model) []string {
	names := make([]string, 0, len(m.rows))
	for _, r := range m.rows {
		names = append(names, r.name)
	}
	return names
}

func hasRow(m Model, name string) bool {
	for _, r := range m.rows {
		if r.name == name {
			return true
		}
	}
	return false
}

func TestSlashCommandInputLifecycle(t *testing.T) {
	m := testModel()
	next, cmd := m.Update(letter('/'))
	m = next.(Model)
	if !m.inputOpen {
		t.Fatal("按 / 应进入命令输入行")
	}
	if cmd != nil {
		t.Fatal("进入输入行不应返回命令")
	}
	last := viewLines(m)[len(viewLines(m))-1]
	if !strings.Contains(last, "命令>") || !strings.Contains(last, "/") {
		t.Fatalf("底部应显示输入提示,实际 %q", last)
	}
	m = typeText(m, "setting")
	if m.input != "/setting" {
		t.Fatalf("输入内容应为 /setting,实际 %q", m.input)
	}

	beforeCursor := m.cursor
	beforeSelection := m.rows[0].selected
	for _, msg := range []tea.KeyPressMsg{space(), letter('a'), letter('r'), letter('q'), tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}), tea.KeyPressMsg(tea.Key{Code: tea.KeyUp})} {
		next, cmd = m.Update(msg)
		m = next.(Model)
		if cmd != nil {
			t.Fatalf("输入行存在时按键 %v 不应触发命令", msg)
		}
		if m.running {
			t.Fatal("输入行存在时不应开始升级")
		}
	}
	if m.cursor != beforeCursor || m.rows[0].selected != beforeSelection {
		t.Fatal("输入行存在时表格按键不应生效")
	}
	if !strings.HasSuffix(m.input, " arq") {
		t.Fatalf("空格、a、r、q 应作为输入字符,实际 %q", m.input)
	}

	next, _ = m.Update(backspaceKey())
	m = next.(Model)
	if strings.HasSuffix(m.input, "q") {
		t.Fatalf("backspace 应删除最后一个字符,实际 %q", m.input)
	}
	next, _ = m.Update(escKey())
	m = next.(Model)
	if m.inputOpen || m.input != "" {
		t.Fatal("esc 应取消输入行并清空输入")
	}
	last = viewLines(m)[len(viewLines(m))-1]
	if !strings.HasPrefix(last, "↑/↓ 移动") {
		t.Fatalf("取消输入行后应恢复按键提示,实际 %q", last)
	}
	next, _ = m.Update(space())
	if !next.(Model).rows[0].selected {
		t.Fatal("取消输入行后表格按键应恢复")
	}
}

func TestSlashSettingListMatchesCLI(t *testing.T) {
	t.Setenv("UPAGT_HOME", t.TempDir())
	m := New(nil, agent.Opts{Out: io.Discard}, Banner("test"))
	m.pending = 0

	m, cmd := runSlash(t, m, "setting")
	if cmd != nil {
		t.Fatal("list 不应返回命令")
	}
	var cli bytes.Buffer
	res := setting.Execute([]string{"list"}, &cli, &cli)
	if res.ExitCode != 0 {
		t.Fatalf("CLI setting list 退出码 = %d", res.ExitCode)
	}
	got := normalizeOutputLines(strings.Join(m.log, "\n"))
	want := normalizeOutputLines(cli.String())
	if got != want {
		t.Fatalf("/setting 输出应与 CLI 一致\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	if !strings.Contains(got, "NAME") || !strings.Contains(got, "开关") {
		t.Fatalf("日志区应包含列表表头:\n%s", got)
	}
}

func TestSlashSettingSubcommandsAndReload(t *testing.T) {
	t.Setenv("UPAGT_HOME", t.TempDir())
	m := New(nil, agent.Opts{Out: io.Discard}, Banner("test"))
	m.pending = 0

	m, _ = runSlash(t, m, "setting add demo --desc Demo --update true")
	if !hasRow(m, "demo") {
		t.Fatalf("add 后表格应出现 demo,实际 %v", rowNames(m))
	}
	if len(m.log) == 0 || !strings.Contains(strings.Join(m.log, "\n"), "setting add demo") {
		t.Fatalf("add 成功日志区应有输出,实际 %v", m.log)
	}

	m, _ = runSlash(t, m, "setting show demo")
	logText := strings.Join(m.log, "\n")
	for _, want := range []string{"name: demo", "enabled: 开启", "desc: Demo", "config_file:"} {
		if !strings.Contains(logText, want) {
			t.Fatalf("show 输出缺少 %q:\n%s", want, logText)
		}
	}

	m, _ = runSlash(t, m, "setting disable demo")
	if hasRow(m, "demo") {
		t.Fatalf("disable 后表格不应包含 demo,实际 %v", rowNames(m))
	}
	if !strings.Contains(strings.Join(m.log, "\n"), "setting disable demo") {
		t.Fatalf("disable 成功日志区应有输出,实际 %v", m.log)
	}

	m, _ = runSlash(t, m, "setting enable demo")
	if !hasRow(m, "demo") {
		t.Fatalf("enable 后表格应重新出现 demo,实际 %v", rowNames(m))
	}

	for i := range m.rows {
		if m.rows[i].name == "demo" {
			m.rows[i].state = agent.StateUpgradable
			m.rows[i].cur = "1.0.0"
		}
	}
	beforeNames := strings.Join(rowNames(m), ",")
	m, _ = runSlash(t, m, "setting add demo --config-dir ~/.demo")
	if strings.Join(rowNames(m), ",") != beforeNames {
		t.Fatalf("修改 config_dir 不应改变表格条目: before %s after %v", beforeNames, rowNames(m))
	}
	for _, r := range m.rows {
		if r.name == "demo" && (r.state != agent.StateUpgradable || r.cur != "1.0.0") {
			t.Fatalf("修改 config_dir 不应重置已有行状态: %+v", r)
		}
	}

	m, _ = runSlash(t, m, "setting remove demo")
	if hasRow(m, "demo") {
		t.Fatalf("remove 后表格不应包含 demo,实际 %v", rowNames(m))
	}
	if !strings.Contains(strings.Join(m.log, "\n"), "已从总配置删除条目 demo") {
		t.Fatalf("remove 应在日志区输出结果,实际 %v", m.log)
	}

	m, _ = runSlash(t, m, "setting add demo --update true")
	beforeRows := rowNames(m)
	m.reloadAgents = func() ([]agent.Agent, error) { return nil, errors.New("boom") }
	m, _ = runSlash(t, m, "setting disable demo")
	if strings.Join(rowNames(m), ",") != strings.Join(beforeRows, ",") {
		t.Fatalf("重新加载失败时表格应保持原样: before %v after %v", beforeRows, rowNames(m))
	}
	if !strings.Contains(strings.Join(m.log, "\n"), "重新加载配置失败: boom") {
		t.Fatalf("重新加载失败应在日志区打印错误,实际 %v", m.log)
	}
}

func TestSlashSettingSyncLocalRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git 不可用")
	}
	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = repo
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "test")
	if err := os.MkdirAll(filepath.Join(repo, "tpls"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "tpls", "demo.json"), []byte("{\n  \"name\": \"demo\",\n  \"update\": \"true\"\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "-A")
	runGit("commit", "-m", "init")

	home := t.TempDir()
	t.Setenv("UPAGT_HOME", home)
	m := New(nil, agent.Opts{Out: io.Discard}, Banner("test"))
	m.pending = 0
	url := "file://" + filepath.ToSlash(repo)
	m, _ = runSlash(t, m, "setting sync --repo "+url+" --dir tpls --ref main")
	logText := strings.Join(m.log, "\n")
	for _, want := range []string{"repo: " + url, "ref: main", "commit:", "新增: demo.json"} {
		if !strings.Contains(logText, want) {
			t.Fatalf("sync 输出缺少 %q:\n%s", want, logText)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "tpls", "demo.json")); err != nil {
		t.Fatalf("sync 应写入 tpls/demo.json: %v", err)
	}
	if !hasRow(m, "demo") {
		t.Fatalf("sync 后表格应包含新条目 demo,实际 %v", rowNames(m))
	}
}

func TestSlashUnknownAndUsageAndNoUpgrade(t *testing.T) {
	t.Setenv("UPAGT_HOME", t.TempDir())
	m := testModel()
	called := false
	m.runUpgrade = func(context.Context, agent.Agent, agent.Opts) error {
		called = true
		return nil
	}
	m.execFn = func(tea.ExecCommand, tea.ExecCallback) tea.Cmd {
		called = true
		return nil
	}

	m, cmd := runSlash(t, m, "foo")
	if cmd != nil || m.running || called {
		t.Fatal("/foo 不应触发升级或返回命令")
	}
	if !strings.Contains(strings.Join(m.log, "\n"), "未知命令") {
		t.Fatalf("/foo 应打印未知命令,实际 %v", m.log)
	}

	beforeLog := len(m.log)
	m.log = nil
	m, cmd = runSlash(t, m, "setting bogus")
	if cmd != nil || m.running || called {
		t.Fatal("/setting bogus 不应触发升级或返回命令")
	}
	logText := strings.Join(m.log, "\n")
	for _, want := range []string{"未知 setting 子命令: bogus", "用法:", "upagt setting"} {
		if !strings.Contains(logText, want) {
			t.Fatalf("未知子命令应打印用法及错误,缺少 %q:\n%s", want, logText)
		}
	}
	_ = beforeLog

	m.log = nil
	m, cmd = runSlash(t, m, "uninstall alpha")
	if cmd != nil || m.running || called {
		t.Fatal("斜杠卸载命令不应触发卸载或升级")
	}
	if !strings.Contains(strings.Join(m.log, "\n"), "未知命令") {
		t.Fatalf("/uninstall 应作为未知命令处理,实际 %v", m.log)
	}

	// While a row is selected, enter in the command input must run the
	// command instead of starting an upgrade.
	m = testModel()
	m.rows[0].selected = true
	m.runUpgrade = func(context.Context, agent.Agent, agent.Opts) error {
		called = true
		return nil
	}
	m, _ = runSlash(t, m, "setting list")
	if m.running || called {
		t.Fatal("输入行回车不应触发升级")
	}
}

func TestSlashHelpPrintsUsage(t *testing.T) {
	t.Setenv("UPAGT_HOME", t.TempDir())
	m := New(nil, agent.Opts{Out: io.Discard}, Banner("test"))
	m.pending = 0
	m, cmd := runSlash(t, m, "setting --help")
	if cmd != nil || m.running {
		t.Fatal("/setting --help 不应退出或开始升级")
	}
	logText := strings.Join(m.log, "\n")
	if !strings.Contains(logText, "用法:") || !strings.Contains(logText, "upagt setting") {
		t.Fatalf("/setting --help 应打印用法:\n%s", logText)
	}
}

func TestLaunchUpgradeUsesTableAgents(t *testing.T) {
	t.Setenv("UPAGT_HOME", t.TempDir())
	t.Run("table pure-config agent upgrades", func(t *testing.T) {
		called := false
		stub := agent.Agent{
			Name: "demo",
			Upgrade: func(context.Context, agent.Opts) error {
				called = true
				return nil
			},
		}
		m := New([]agent.Agent{stub}, agent.Opts{Out: io.Discard, DryRun: true}, Banner("test"))
		m.pending = 0
		next, _ := m.Update(space())
		m = next.(Model)
		if !m.rows[0].selected {
			t.Fatal("空格应勾选 demo")
		}
		next, cmd := m.Update(enter())
		m = next.(Model)
		if cmd == nil {
			t.Fatal("按回车应返回升级命令")
		}
		for steps := 0; cmd != nil && steps < 100; steps++ {
			msg := cmd()
			if msg == nil {
				break
			}
			var nextCmd tea.Cmd
			next, nextCmd = m.Update(msg)
			m = next.(Model)
			cmd = nextCmd
			if _, ok := msg.(upgradeMsg); ok {
				cmd = nil
				break
			}
		}
		if !called {
			t.Fatal("升级应调用表格里的桩条目 Upgrade")
		}
		joined := strings.Join(m.log, "\n")
		if strings.Contains(joined, "未知 agent") {
			t.Fatalf("不应报未知 agent: %v", m.log)
		}
		if !strings.Contains(joined, "· demo") || !strings.Contains(joined, "演练结束") {
			t.Fatalf("结果应显示 demo 演练结束: %v", m.log)
		}
	})
	t.Run("name not in table still unknown", func(t *testing.T) {
		called := false
		m := New([]agent.Agent{{Name: "demo", Upgrade: func(context.Context, agent.Opts) error {
			called = true
			return nil
		}}}, agent.Opts{Out: io.Discard, DryRun: true}, Banner("test"))
		m.pending = 0
		_, cmd := m.launchUpgrade("ghost")
		if cmd == nil {
			t.Fatal("未知 agent 应返回消息命令")
		}
		msg, ok := cmd().(upgradeMsg)
		if !ok {
			t.Fatalf("应返回 upgradeMsg,实际 %T", msg)
		}
		if msg.err == nil || !strings.Contains(msg.err.Error(), "未知 agent: ghost") {
			t.Fatalf("错误应包含 未知 agent: ghost,实际 %v", msg.err)
		}
		if called {
			t.Fatal("不存在的名字不应触发升级")
		}
	})
}
