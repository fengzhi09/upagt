package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/fengzhi09/upagt/internal/agent"
	"github.com/fengzhi09/upagt/internal/config"
	"github.com/fengzhi09/upagt/internal/manifest"
)

func TestParseArgsSettingRules(t *testing.T) {
	ok := [][]string{{"setting", "list"}, {"setting", "add", "demo", "--update", "x"}, {"--manifest", "a.json", "setting", "list"}}
	for _, args := range ok {
		o, err := parseArgs(args)
		if err != nil || !o.setting {
			t.Fatalf("%v: o=%+v err=%v", args, o, err)
		}
	}
	bad := [][]string{
		{"all", "setting", "list"},
		{"status", "setting", "list"},
		{"setting", "list", "status"},
		{"--dry-run", "setting", "list"},
		{"--force", "setting", "list"},
		{"--gh-proxy", "setting", "list"},
		{"codex", "setting", "list"},
	}
	for _, args := range bad {
		if _, err := parseArgs(args); err == nil {
			// setting list status is rejected by setting parsing, not parseArgs
			if len(args) > 2 && args[0] == "setting" && args[1] == "list" {
				if _, err := parseSettingArgs(args[1:]); err == nil {
					t.Fatalf("%v should be rejected", args)
				}
				continue
			}
			t.Fatalf("%v should be rejected", args)
		}
	}
}

func TestSettingHelpListsSubcommands(t *testing.T) {
	u := usageText()
	out := captureStdout(t, func() {
		if code := runSetting([]string{"--help"}); code != 0 {
			t.Fatalf("help exit code = %d", code)
		}
	})
	for _, sub := range []string{"list", "show", "add", "remove", "enable", "disable"} {
		if !strings.Contains(u, "setting "+sub) && !strings.Contains(u, sub) {
			t.Errorf("global help missing %s", sub)
		}
		if !strings.Contains(out, "setting "+sub) && !strings.Contains(out, sub) {
			t.Errorf("setting help missing %s", sub)
		}
	}
}

func TestSettingCommandsLifecycle(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)

	out := captureStderr(t, func() {
		if code := runSetting([]string{"add", "demo", "--desc", "Demo", "--update", "printf 'u\\n'", "--check", "printf '1.2.3\\n'", "--uninstall", "echo rm", "--interrupt", "echo i", "--config-dir", "~/.demo"}); code != 0 {
			t.Fatalf("add exit = %d", code)
		}
	})
	if out != "" {
		t.Fatalf("unexpected stderr: %q", out)
	}
	customPath := filepath.Join(root, "customs", "demo.json")
	first, err := os.ReadFile(customPath)
	if err != nil {
		t.Fatal(err)
	}
	// repeated add is byte-identical
	captureStderr(t, func() {
		if code := runSetting([]string{"add", "demo", "--desc", "Demo", "--update", "printf 'u\\n'", "--check", "printf '1.2.3\\n'", "--uninstall", "echo rm", "--interrupt", "echo i", "--config-dir", "~/.demo"}); code != 0 {
			t.Fatalf("repeat add exit = %d", code)
		}
	})
	second, _ := os.ReadFile(customPath)
	if string(first) != string(second) {
		t.Fatal("add is not idempotent")
	}
	cfgBefore, _ := os.ReadFile(config.SettingsPath(root))
	if !strings.Contains(string(cfgBefore), `"demo"`) || !strings.Contains(string(cfgBefore), `"codex"`) {
		t.Fatalf("settings should contain demo and all built-ins:\n%s", cfgBefore)
	}

	// show
	showOut := captureStdout(t, func() {
		if code := runSetting([]string{"show", "demo"}); code != 0 {
			t.Fatalf("show exit = %d", code)
		}
	})
	for _, want := range []string{"Demo", "printf 'u", "echo rm", "echo i", "~/.demo", "配置文件"} {
		if !strings.Contains(showOut, want) {
			t.Errorf("show missing %q:\n%s", want, showOut)
		}
	}

	// add overrides only provided fields, preserving the rest
	captureStderr(t, func() {
		if code := runSetting([]string{"add", "demo", "--check", "printf '2.0.0\\n'"}); code != 0 {
			t.Fatalf("merge add exit = %d", code)
		}
	})
	merged, err := config.ReadAgentFile(customPath, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if merged.Desc != "Demo" || merged.Update == "" || merged.Check != "printf '2.0.0\\n'" || merged.Uninstall != "echo rm" || merged.ConfigDir != "~/.demo" {
		t.Fatalf("merge kept wrong fields: %+v", merged)
	}

	// list includes override fields
	listOut := captureStdout(t, func() {
		if code := runSetting([]string{"list"}); code != 0 {
			t.Fatalf("list exit = %d", code)
		}
	})
	if !strings.Contains(listOut, "覆盖字段") || !strings.Contains(listOut, "desc,update,check,uninstall,interrupt,config_dir") {
		t.Fatalf("list output:\n%s", listOut)
	}

	// disable / enable built-in
	captureStderr(t, func() {
		if code := runSetting([]string{"disable", "codex"}); code != 0 {
			t.Fatalf("disable exit = %d", code)
		}
	})
	cfg, _, err := config.LoadSettings(root)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Agents["codex"].Enabled {
		t.Fatal("codex should be disabled")
	}
	if !cfg.Agents["demo"].Enabled {
		t.Fatal("other entries must stay enabled")
	}
	showOut = captureStdout(t, func() {
		runSetting([]string{"show", "codex"})
	})
	if !strings.Contains(showOut, "关闭") {
		t.Fatalf("disabled show:\n%s", showOut)
	}
	captureStderr(t, func() {
		if code := runSetting([]string{"enable", "codex"}); code != 0 {
			t.Fatalf("enable exit = %d", code)
		}
	})
	cfg, _, _ = config.LoadSettings(root)
	if !cfg.Agents["codex"].Enabled {
		t.Fatal("codex should be enabled")
	}

	// remove non-builtin deletes file and key
	captureStderr(t, func() {
		if code := runSetting([]string{"remove", "demo"}); code != 0 {
			t.Fatalf("remove exit = %d", code)
		}
	})
	if _, err := os.Stat(customPath); !os.IsNotExist(err) {
		t.Fatalf("customs file should be deleted: %v", err)
	}
	cfg, _, _ = config.LoadSettings(root)
	if _, ok := cfg.Agents["demo"]; ok {
		t.Fatal("non-builtin key should be removed from settings")
	}

	// remove built-in deletes custom file but keeps settings key
	if err := config.WriteAgentFile(config.CustomPath(root, "codex"), config.AgentFile{Name: "codex", Check: "printf '1.0.0'"}); err != nil {
		t.Fatal(err)
	}
	captureStderr(t, func() {
		if code := runSetting([]string{"remove", "codex"}); code != 0 {
			t.Fatalf("remove codex exit = %d", code)
		}
	})
	if _, err := os.Stat(config.CustomPath(root, "codex")); !os.IsNotExist(err) {
		t.Fatal("customs codex file should be deleted")
	}
	cfg, _, _ = config.LoadSettings(root)
	if _, ok := cfg.Agents["codex"]; !ok {
		t.Fatal("built-in key should remain in settings")
	}
}

func TestSettingErrorsWriteNothing(t *testing.T) {
	t.Run("add without fields", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv("UPAGT_HOME", root)
		code := 0
		captureStderr(t, func() { code = runSetting([]string{"add", "demo", "--update", "true"}) })
		if code != 0 {
			t.Fatalf("valid add exit = %d", code)
		}
		root2 := t.TempDir()
		t.Setenv("UPAGT_HOME", root2)
		captureStderr(t, func() { code = runSetting([]string{"add", "demo"}) })
		if code == 0 {
			t.Fatalf("missing field should fail")
		}
		if _, err := os.Stat(config.SettingsPath(root2)); !os.IsNotExist(err) {
			t.Fatal("settings must not be written")
		}
		if _, err := os.Stat(config.CustomPath(root2, "demo")); !os.IsNotExist(err) {
			t.Fatal("custom file must not be written")
		}
	})
	t.Run("pure config requires update", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv("UPAGT_HOME", root)
		code := 0
		captureStderr(t, func() { code = runSetting([]string{"add", "demo", "--check", "true"}) })
		if code != 1 {
			t.Fatalf("exit = %d, want 1", code)
		}
		if _, err := os.Stat(config.SettingsPath(root)); !os.IsNotExist(err) {
			t.Fatal("settings must not be written")
		}
		if _, err := os.Stat(config.CustomPath(root, "demo")); !os.IsNotExist(err) {
			t.Fatal("custom file must not be written")
		}
	})
	t.Run("malformed existing custom file", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv("UPAGT_HOME", root)
		if err := os.MkdirAll(filepath.Join(root, "customs"), 0o755); err != nil {
			t.Fatal(err)
		}
		custom := config.CustomPath(root, "demo")
		if err := os.WriteFile(custom, []byte(`{"bogus":1}`), 0o644); err != nil {
			t.Fatal(err)
		}
		code := 0
		captureStderr(t, func() { code = runSetting([]string{"add", "demo", "--update", "true"}) })
		if code != 1 {
			t.Fatalf("exit = %d, want 1", code)
		}
		if _, err := os.Stat(config.SettingsPath(root)); !os.IsNotExist(err) {
			t.Fatal("settings must not be written")
		}
		got, _ := os.ReadFile(custom)
		if string(got) != `{"bogus":1}` {
			t.Fatalf("malformed file was overwritten: %s", got)
		}
	})
	t.Run("malformed settings blocks writes", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv("UPAGT_HOME", root)
		if err := os.WriteFile(config.SettingsPath(root), []byte(`{"unknown":1}`), 0o644); err != nil {
			t.Fatal(err)
		}
		code := 0
		captureStderr(t, func() { code = runSetting([]string{"disable", "codex"}) })
		if code != 1 {
			t.Fatalf("exit = %d, want 1", code)
		}
		got, _ := os.ReadFile(config.SettingsPath(root))
		if string(got) != `{"unknown":1}` {
			t.Fatalf("settings changed: %s", got)
		}
	})
}

func TestSettingsWriteIdempotentAndNoTempLeft(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	captureStderr(t, func() {
		if code := runSetting([]string{"disable", "codex"}); code != 0 {
			t.Fatalf("disable exit = %d", code)
		}
	})
	first, err := os.ReadFile(config.SettingsPath(root))
	if err != nil {
		t.Fatal(err)
	}
	captureStderr(t, func() {
		if code := runSetting([]string{"disable", "codex"}); code != 0 {
			t.Fatalf("repeat disable exit = %d", code)
		}
	})
	second, _ := os.ReadFile(config.SettingsPath(root))
	if string(first) != string(second) {
		t.Fatal("repeated settings write is not byte-identical")
	}
	if !strings.Contains(string(first), `"enabled": false`) || !strings.Contains(string(first), `"enabled": true`) {
		t.Fatalf("settings missing enabled values:\n%s", first)
	}
	temps, err := filepath.Glob(filepath.Join(root, ".upagt-*.tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if len(temps) != 0 {
		t.Fatalf("temporary files left behind: %v", temps)
	}
}

func TestSettingListMissingBuiltinsHint(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	cfg := config.NewSettings([]string{"codex"})
	if err := config.WriteSettings(root, cfg); err != nil {
		t.Fatal(err)
	}
	out := captureStdout(t, func() {
		if code := runSetting([]string{"list"}); code != 0 {
			t.Fatalf("list exit = %d", code)
		}
	})
	if !strings.Contains(out, "未列入总配置的内置条目") || !strings.Contains(out, "kimi") {
		t.Fatalf("missing builtins hint not printed:\n%s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "chatgpt") || strings.HasPrefix(line, "kimi") {
			t.Fatalf("unlisted builtin should not be a row:\n%s", out)
		}
	}
}

func TestDisabledSemanticsInMain(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	if err := config.WriteSettings(root, &config.Settings{Version: 1, Agents: map[string]config.SettingsEntry{
		"demo": {Enabled: false},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := config.WriteAgentFile(config.CustomPath(root, "demo"), config.AgentFile{
		Name: "demo", Update: "printf 'UPDATED\\n'", Check: "printf '1.0.0\\n'",
	}); err != nil {
		t.Fatal(err)
	}
	reg, err := agent.LoadRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	m := &manifest.Manifest{Agents: map[string]manifest.Entry{}, Source: "测试清单"}

	var buf bytes.Buffer
	opts := agent.Opts{Out: &buf, DryRun: true, Manifest: m}
	if code := upgradeAllRegistry(reg, opts); code != 0 {
		t.Fatalf("all exit = %d", code)
	}
	if !strings.Contains(buf.String(), "跳过 demo:已在总配置中关闭") {
		t.Fatalf("all skipped line missing:\n%s", buf.String())
	}
	if strings.Contains(buf.String(), "=== demo ===") {
		t.Fatal("disabled agent must not run under all")
	}

	buf.Reset()
	if code := upgradeNamedRegistry(reg, []string{"demo"}, opts); code != 0 {
		t.Fatalf("named exit = %d, out:\n%s", code, buf.String())
	}
	if !strings.Contains(buf.String(), "该条目已在总配置中关闭，按名称执行") || !strings.Contains(buf.String(), "=== demo ===") {
		t.Fatalf("named disabled output:\n%s", buf.String())
	}

	statusOut := captureStdout(t, func() {
		printStatus(reg.EnabledAgents(), opts)
	})
	if statusOut != "" && strings.Contains(statusOut, "demo") {
		t.Fatalf("disabled agent must not appear in status list:\n%s", statusOut)
	}
	namedOut := captureStdout(t, func() {
		if code := showStatusRegistry(reg, []string{"demo"}, false, opts); code != 0 {
			t.Fatalf("status named exit = %d", code)
		}
	})
	if !strings.Contains(namedOut, "demo") {
		t.Fatalf("named status should show disabled agent:\n%s", namedOut)
	}
}
func TestSettingTemplateFallbackShowRemove(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	if err := config.WriteSettings(root, &config.Settings{Version: 1, Agents: map[string]config.SettingsEntry{
		"zz": {Enabled: true},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := config.WriteAgentFile(config.TplPath(root, "zz"), config.AgentFile{
		Name: "zz", Desc: "tpl-desc", Update: "printf 'TPL-UPDATE\\n'", Check: "printf 'tpl-check\\n'",
	}); err != nil {
		t.Fatal(err)
	}
	if err := config.WriteAgentFile(config.CustomPath(root, "zz"), config.AgentFile{
		Name: "zz", Desc: "custom-desc",
	}); err != nil {
		t.Fatal(err)
	}
	showOut := captureStdout(t, func() {
		if code := runSetting([]string{"show", "zz"}); code != 0 {
			t.Fatalf("show exit = %d", code)
		}
	})
	for _, want := range []string{"TPL-UPDATE", "[模板]", "custom-desc", "[配置文件]", "tpl-check"} {
		if !strings.Contains(showOut, want) {
			t.Errorf("show missing %q:\n%s", want, showOut)
		}
	}
	listOut := captureStdout(t, func() {
		if code := runSetting([]string{"list"}); code != 0 {
			t.Fatalf("list exit = %d", code)
		}
	})
	if !strings.Contains(listOut, "模板+配置文件") {
		t.Fatalf("list should show combined source:\n%s", listOut)
	}
	removeOut := captureStdout(t, func() {
		if code := runSetting([]string{"remove", "zz"}); code != 0 {
			t.Fatalf("remove exit = %d", code)
		}
	})
	if !strings.Contains(removeOut, "回落") || !strings.Contains(removeOut, "模板") {
		t.Fatalf("remove should report fallback:\n%s", removeOut)
	}
	if _, err := os.Stat(config.CustomPath(root, "zz")); !os.IsNotExist(err) {
		t.Fatalf("customs file should be deleted: %v", err)
	}
	cfg, _, err := config.LoadSettings(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg.Agents["zz"]; !ok {
		t.Fatal("templated entry key should remain in settings")
	}
	listOut = captureStdout(t, func() {
		if code := runSetting([]string{"list"}); code != 0 {
			t.Fatalf("list exit = %d", code)
		}
	})
	for _, line := range strings.Split(listOut, "\n") {
		if strings.HasPrefix(line, "zz ") && strings.Contains(line, "模板") {
			return
		}
	}
	t.Fatalf("after remove list should show template source:\n%s", listOut)
}

func TestSettingRemovePureConfigDeletesKey(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	if err := config.WriteSettings(root, &config.Settings{Version: 1, Agents: map[string]config.SettingsEntry{
		"zz": {Enabled: true},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := config.WriteAgentFile(config.CustomPath(root, "zz"), config.AgentFile{
		Name: "zz", Update: "printf 'u\\n'",
	}); err != nil {
		t.Fatal(err)
	}
	captureStdout(t, func() {
		if code := runSetting([]string{"remove", "zz"}); code != 0 {
			t.Fatalf("remove exit = %d", code)
		}
	})
	cfg, _, err := config.LoadSettings(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg.Agents["zz"]; ok {
		t.Fatal("pure config key should be removed")
	}
}

func TestSettingRemoveUnknownAgent(t *testing.T) {
	t.Run("empty home writes nothing", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv("UPAGT_HOME", root)
		code := 0
		errOut := captureStderr(t, func() {
			code = runSetting([]string{"remove", "nosuch"})
		})
		if code != 2 || !strings.Contains(errOut, "未知 agent: nosuch") {
			t.Fatalf("exit=%d stderr=%q", code, errOut)
		}
		if _, err := os.Stat(config.SettingsPath(root)); !os.IsNotExist(err) {
			t.Fatalf("config.json must not be created: %v", err)
		}
	})

	t.Run("existing settings unchanged", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv("UPAGT_HOME", root)
		if err := config.WriteSettings(root, &config.Settings{Version: 1, Agents: map[string]config.SettingsEntry{
			"codex": {Enabled: true},
		}}); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(config.SettingsPath(root))
		if err != nil {
			t.Fatal(err)
		}
		code := 0
		errOut := captureStderr(t, func() {
			code = runSetting([]string{"remove", "nosuch"})
		})
		if code != 2 || !strings.Contains(errOut, "未知 agent: nosuch") {
			t.Fatalf("exit=%d stderr=%q", code, errOut)
		}
		after, err := os.ReadFile(config.SettingsPath(root))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Fatalf("settings changed:\nbefore=%s\nafter=%s", before, after)
		}
	})

	t.Run("customs demo still removed", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv("UPAGT_HOME", root)
		if err := config.WriteSettings(root, &config.Settings{Version: 1, Agents: map[string]config.SettingsEntry{
			"demo": {Enabled: true},
		}}); err != nil {
			t.Fatal(err)
		}
		if err := config.WriteAgentFile(config.CustomPath(root, "demo"), config.AgentFile{
			Name: "demo", Update: "true",
		}); err != nil {
			t.Fatal(err)
		}
		out := captureStdout(t, func() {
			if code := runSetting([]string{"remove", "demo"}); code != 0 {
				t.Fatalf("remove exit = %d", code)
			}
		})
		if !strings.Contains(out, "已从总配置删除条目 demo") {
			t.Fatalf("unexpected output: %q", out)
		}
		if _, err := os.Stat(config.CustomPath(root, "demo")); !os.IsNotExist(err) {
			t.Fatalf("customs file should be deleted: %v", err)
		}
		cfg, _, err := config.LoadSettings(root)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := cfg.Agents["demo"]; ok {
			t.Fatal("demo key should be removed")
		}
	})
}

func TestSettingMissingConfigHints(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	if err := config.WriteSettings(root, &config.Settings{Version: 1, Agents: map[string]config.SettingsEntry{
		"codex": {Enabled: true},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := config.WriteAgentFile(config.CustomPath(root, "zz"), config.AgentFile{Name: "zz", Update: "true"}); err != nil {
		t.Fatal(err)
	}
	if err := config.WriteAgentFile(config.TplPath(root, "yy"), config.AgentFile{Name: "yy", Update: "true"}); err != nil {
		t.Fatal(err)
	}
	out := captureStdout(t, func() {
		if code := runSetting([]string{"list"}); code != 0 {
			t.Fatalf("list exit = %d", code)
		}
	})
	for _, want := range []string{"未列入总配置的内置条目:", "kimi", "未列入总配置的配置文件条目:", "zz (customs)", "yy (tpls)"} {
		if !strings.Contains(out, want) {
			t.Errorf("list missing %q:\n%s", want, out)
		}
	}
	reg, err := agent.LoadRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	var allBuf bytes.Buffer
	opts := agent.Opts{Out: &allBuf, DryRun: true, Manifest: &manifest.Manifest{Agents: map[string]manifest.Entry{}}}
	upgradeAllRegistry(reg, opts)
	if !strings.Contains(allBuf.String(), "zz (customs)") || !strings.Contains(allBuf.String(), "yy (tpls)") {
		t.Errorf("all should print missing config hints at end:\n%s", allBuf.String())
	}
	statusOut := captureStdout(t, func() {
		showStatusRegistry(reg, nil, false, opts)
	})
	if !strings.Contains(statusOut, "zz (customs)") || !strings.Contains(statusOut, "yy (tpls)") {
		t.Errorf("status should print missing config hints at end:\n%s", statusOut)
	}
}

func TestSettingEnableAddsUnlistedBuiltin(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	if err := config.WriteSettings(root, &config.Settings{Version: 1, Agents: map[string]config.SettingsEntry{
		"codex": {Enabled: true},
	}}); err != nil {
		t.Fatal(err)
	}
	captureStderr(t, func() {
		if code := runSetting([]string{"enable", "kimi"}); code != 0 {
			t.Fatalf("enable exit = %d", code)
		}
	})
	cfg, _, err := config.LoadSettings(root)
	if err != nil {
		t.Fatal(err)
	}
	entry, ok := cfg.Agents["kimi"]
	if !ok || !entry.Enabled || entry.Config != "" {
		t.Fatalf("kimi entry = %+v ok=%v", entry, ok)
	}
	if _, err := os.Stat(config.CustomsDir(root)); !os.IsNotExist(err) {
		t.Fatalf("enable must not create customs dir: %v", err)
	}
	code := 0
	errOut := captureStderr(t, func() {
		code = runSetting([]string{"enable", "no-such-agent"})
	})
	if code != 2 || !strings.Contains(errOut, "未知 agent") {
		t.Fatalf("unknown enable code=%d out=%q", code, errOut)
	}
}

func TestSettingAddRollbackOnSettingsFailure(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires non-root unix directory permissions")
	}
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	if err := config.WriteSettings(root, &config.Settings{Version: 1, Agents: map[string]config.SettingsEntry{
		"zz": {Enabled: true},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := config.WriteAgentFile(config.CustomPath(root, "zz"), config.AgentFile{
		Name: "zz", Desc: "old", Update: "true",
	}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(config.CustomPath(root, "zz"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
	code := 0
	errOut := captureStderr(t, func() { code = runSetting([]string{"add", "zz", "--desc", "new"}) })
	if code != 1 {
		t.Fatalf("add exit = %d, want 1", code)
	}
	if !strings.Contains(errOut, "创建临时文件失败") {
		t.Fatalf("settings write should fail after custom write: %q", errOut)
	}
	after, err := os.ReadFile(config.CustomPath(root, "zz"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("custom file not restored:\nbefore=%s\nafter=%s", before, after)
	}
}

func TestSettingAddRollbackDeletesNewCustom(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires non-root unix directory permissions")
	}
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	if err := config.WriteSettings(root, &config.Settings{Version: 1, Agents: map[string]config.SettingsEntry{
		"codex": {Enabled: true},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(config.CustomsDir(root), 0o755); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadDir(config.CustomsDir(root))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
	code := 0
	errOut := captureStderr(t, func() { code = runSetting([]string{"add", "demo", "--update", "true"}) })
	if code != 1 {
		t.Fatalf("add exit = %d, want 1, stderr=%q", code, errOut)
	}
	if !strings.Contains(errOut, "创建临时文件失败") {
		t.Fatalf("settings write should fail after custom write: %q", errOut)
	}
	after, err := os.ReadDir(config.CustomsDir(root))
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != len(after) {
		t.Fatalf("customs dir changed: before=%v after=%v", before, after)
	}
	if _, err := os.Stat(config.CustomPath(root, "demo")); !os.IsNotExist(err) {
		t.Fatalf("custom file should be removed: %v", err)
	}
}

func TestSettingMissingUpdateWarning(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	if err := config.WriteSettings(root, &config.Settings{Version: 1, Agents: map[string]config.SettingsEntry{
		"zz": {Enabled: true},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := config.WriteAgentFile(config.CustomPath(root, "zz"), config.AgentFile{
		Name: "zz", Desc: "no update",
	}); err != nil {
		t.Fatal(err)
	}
	listOut := captureStdout(t, func() {
		if code := runSetting([]string{"list"}); code != 0 {
			t.Fatalf("list exit = %d", code)
		}
	})
	if !strings.Contains(listOut, "警告") || !strings.Contains(listOut, "zz") || !strings.Contains(listOut, "缺少 update") || !strings.Contains(listOut, "升级会失败") {
		t.Fatalf("list missing update warning:\n%s", listOut)
	}
	showOut := captureStdout(t, func() {
		if code := runSetting([]string{"show", "zz"}); code != 0 {
			t.Fatalf("show exit = %d", code)
		}
	})
	if !strings.Contains(showOut, "警告") || !strings.Contains(showOut, "zz") || !strings.Contains(showOut, "缺少 update") {
		t.Fatalf("show missing update warning:\n%s", showOut)
	}
}

func TestSettingRemoveFallbackWritesNothing(t *testing.T) {
	t.Run("empty home builtin remove creates no settings", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv("UPAGT_HOME", root)
		out := captureStdout(t, func() {
			if code := runSetting([]string{"remove", "codex"}); code != 0 {
				t.Fatalf("remove exit = %d", code)
			}
		})
		if !strings.Contains(out, "回落到内置") {
			t.Fatalf("unexpected output: %q", out)
		}
		if _, err := os.Stat(config.SettingsPath(root)); !os.IsNotExist(err) {
			t.Fatalf("config.json must not be created: %v", err)
		}
	})
	t.Run("existing settings bytes unchanged", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv("UPAGT_HOME", root)
		if err := config.WriteSettings(root, &config.Settings{Version: 1, Agents: map[string]config.SettingsEntry{
			"codex": {Enabled: true},
		}}); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(config.SettingsPath(root))
		if err != nil {
			t.Fatal(err)
		}
		out := captureStdout(t, func() {
			if code := runSetting([]string{"remove", "codex"}); code != 0 {
				t.Fatalf("remove exit = %d", code)
			}
		})
		if !strings.Contains(out, "回落到内置") {
			t.Fatalf("unexpected output: %q", out)
		}
		after, err := os.ReadFile(config.SettingsPath(root))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Fatalf("settings changed:\nbefore=%s\nafter=%s", before, after)
		}
	})
}
