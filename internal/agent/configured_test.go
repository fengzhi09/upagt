package agent

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fengzhi09/upagt/internal/config"
	"github.com/fengzhi09/upagt/internal/manifest"
)

func writeCfg(t *testing.T, root string, f config.AgentFile) {
	t.Helper()
	if err := config.WriteAgentFile(config.CustomPath(root, f.Name), f); err != nil {
		t.Fatal(err)
	}
}

func TestEmptyRegistryMatchesBuiltins(t *testing.T) {
	reg, err := LoadRegistry(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(reg.Agents) != len(All) {
		t.Fatalf("got %d agents, want %d", len(reg.Agents), len(All))
	}
	for i, a := range All {
		item := reg.Agents[i]
		if item.Name != a.Name || !item.Enabled || item.ConfigPath != "" || !item.Builtin {
			t.Fatalf("entry %d = %+v, want builtin %s enabled", i, item, a.Name)
		}
	}
	if len(reg.MissingBuiltins) != 0 {
		t.Fatalf("missing = %v", reg.MissingBuiltins)
	}
}

func TestConfiguredUninstallOnlyKeepsBuiltinUpgrade(t *testing.T) {
	root := t.TempDir()
	if err := config.WriteSettings(root, config.NewSettings([]string{"codex"})); err != nil {
		t.Fatal(err)
	}
	writeCfg(t, root, config.AgentFile{Name: "codex", Uninstall: "custom-uninstall"})
	reg, err := LoadRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	item, ok := reg.Lookup("codex")
	if !ok {
		t.Fatal("codex missing")
	}
	if item.Agent.Uninstall != "custom-uninstall" {
		t.Fatalf("uninstall = %q", item.Agent.Uninstall)
	}
	var buf bytes.Buffer
	o := Opts{Out: &buf, DryRun: true, Manifest: &manifest.Manifest{Agents: map[string]manifest.Entry{}}}
	if err := item.Agent.UpgradeChecked(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "npm install -g @openai/codex@latest") {
		t.Fatalf("builtin upgrade should remain, got:\n%s", buf.String())
	}
	if strings.Contains(buf.String(), "custom-uninstall") {
		t.Fatalf("uninstall command must not replace upgrade:\n%s", buf.String())
	}
}

func TestConfiguredCheckOverride(t *testing.T) {
	cases := []struct {
		name    string
		check   string
		want    string
		wantErr error
	}{
		{"first nonempty line", `printf '\n  v9.9.0  \nsecond\n'`, "v9.9.0", nil},
		{"zero empty", "true", "", nil},
		{"nonzero not installed", "printf 'x\\n'; exit 3", "", ErrNotInstalled},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			writeCfg(t, root, config.AgentFile{Name: "demo", Update: "true", Check: c.check})
			reg, err := LoadRegistry(root)
			if err != nil {
				t.Fatal(err)
			}
			item, _ := reg.Lookup("demo")
			got, err := item.Agent.Current(context.Background())
			if c.wantErr != nil {
				if !errors.Is(err, c.wantErr) {
					t.Fatalf("err = %v, want %v", err, c.wantErr)
				}
				return
			}
			if err != nil || got != c.want {
				t.Fatalf("got %q, %v, want %q", got, err, c.want)
			}
		})
	}
}

func TestConfiguredResolutionOrderAndStrictPaths(t *testing.T) {
	root := t.TempDir()
	// no config: customs beats tpls, plus built-ins
	if err := config.WriteAgentFile(config.TplPath(root, "demo"), config.AgentFile{Name: "demo", Desc: "tpl", Update: "tpl"}); err != nil {
		t.Fatal(err)
	}
	if err := config.WriteAgentFile(config.CustomPath(root, "demo"), config.AgentFile{Name: "demo", Desc: "custom", Update: "custom"}); err != nil {
		t.Fatal(err)
	}
	reg, err := LoadRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	item, ok := reg.Lookup("demo")
	if !ok || item.File.Desc != "custom" || item.SourceLabel() != "配置文件" {
		t.Fatalf("custom should beat tpls: %+v", item)
	}
	if _, ok := reg.Lookup("codex"); !ok {
		t.Fatal("built-in should be in the default collection")
	}

	// explicit config path wins
	settings := config.NewSettings([]string{"demo"})
	e := settings.Agents["demo"]
	e.Config = "alt.json"
	settings.Agents["demo"] = e
	if err := config.WriteSettings(root, settings); err != nil {
		t.Fatal(err)
	}
	if err := config.WriteAgentFile(root+"/alt.json", config.AgentFile{Name: "demo", Desc: "alt", Update: "alt"}); err != nil {
		t.Fatal(err)
	}
	reg, err = LoadRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(reg.Agents) != 1 || reg.Agents[0].File.Desc != "alt" {
		t.Fatalf("explicit path should win: %+v", reg.Agents)
	}
	if len(reg.MissingBuiltins) == 0 {
		t.Fatal("missing built-ins should be reported")
	}

	// explicit missing path errors
	e.Config = "missing.json"
	settings.Agents["demo"] = e
	if err := config.WriteSettings(root, settings); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadRegistry(root); err == nil || !strings.Contains(err.Error(), "missing.json") {
		t.Fatalf("missing explicit path err = %v", err)
	}
}

func TestConfiguredInterruptOverride(t *testing.T) {
	root := t.TempDir()
	skipMarker := filepath.Join(root, "interrupt-ran")
	updMarker := filepath.Join(root, "update-ran")
	writeCfg(t, root, config.AgentFile{
		Name:      "demo",
		Update:    "touch '" + updMarker + "'; printf 'UPDATED\\n'",
		Interrupt: "printf 'TAIL\\n' >&2; touch '" + skipMarker + "'; exit 7",
	})
	reg, err := LoadRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := reg.Lookup("demo")
	a.Agent.Latest = func(context.Context, Opts) (string, error) { return "2.0.0", nil }

	oldTable := processTableFn
	t.Cleanup(func() { processTableFn = oldTable })

	// no process: skip and print one line, upgrade still runs
	processTableFn = func() []proc { return nil }
	var buf bytes.Buffer
	o := Opts{Out: &buf, Manifest: &manifest.Manifest{Agents: map[string]manifest.Entry{}}}
	if err := a.Agent.UpgradeChecked(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "跳过中断模板") || !strings.Contains(buf.String(), "UPDATED") {
		t.Fatalf("no process output:\n%s", buf.String())
	}

	// process present and template fails: abort, print command and stderr tail, no upgrade
	if err := os.Remove(updMarker); err != nil {
		t.Fatal(err)
	}
	processTableFn = func() []proc {
		return []proc{{PID: os.Getpid() + 100000, Exe: "/usr/bin/demo", Argv: []string{"demo"}}}
	}
	buf.Reset()
	err = a.Agent.UpgradeChecked(context.Background(), o)
	if !errors.Is(err, ErrAborted) {
		t.Fatalf("err = %v, want ErrAborted", err)
	}
	out := buf.String()
	for _, want := range []string{"exit 7", "TAIL", "stderr 尾部"} {
		if !strings.Contains(out, want) {
			t.Errorf("failure output missing %q:\n%s", want, out)
		}
	}
	if _, err := os.Stat(updMarker); !os.IsNotExist(err) {
		t.Fatalf("upgrade must not run after interrupt failure: %v\n%s", err, out)
	}

	// --force skips template and does not stop processes
	buf.Reset()
	o.Force = true
	if err := a.Agent.UpgradeChecked(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "TAIL") || !strings.Contains(buf.String(), "UPDATED") {
		t.Fatalf("force output:\n%s", buf.String())
	}

	// --dry-run prints only and does not execute
	if err := os.Remove(skipMarker); err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	o.Force = false
	o.DryRun = true
	if err := a.Agent.UpgradeChecked(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	out = buf.String()
	if !strings.Contains(out, "interrupt-ran") || !strings.Contains(out, "update-ran") {
		t.Fatalf("dry-run should print both commands:\n%s", out)
	}
	if _, err := os.Stat(skipMarker); !os.IsNotExist(err) {
		t.Fatalf("dry-run must not execute template: %v", err)
	}
}

func TestConfiguredInterruptSuccessRunsBeforeUpgradeAndDisabledRegistry(t *testing.T) {
	root := t.TempDir()
	writeCfg(t, root, config.AgentFile{
		Name:      "demo",
		Update:    "printf 'UPDATED\\n'",
		Interrupt: "printf 'INTERRUPTED\\n'",
	})
	settings := config.NewSettings([]string{"demo"})
	e := settings.Agents["demo"]
	e.Enabled = false
	settings.Agents["demo"] = e
	if err := config.WriteSettings(root, settings); err != nil {
		t.Fatal(err)
	}
	reg, err := LoadRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(reg.EnabledAgents()) != 0 || len(reg.DisabledNames()) != 1 {
		t.Fatalf("enabled=%v disabled=%v", reg.EnabledAgents(), reg.DisabledNames())
	}
	a, _ := reg.Lookup("demo")
	oldTable := processTableFn
	processTableFn = func() []proc {
		return []proc{{PID: os.Getpid() + 100000, Exe: "/usr/bin/demo", Argv: []string{"demo"}}}
	}
	t.Cleanup(func() { processTableFn = oldTable })
	var buf bytes.Buffer
	o := Opts{Out: &buf, Manifest: &manifest.Manifest{Agents: map[string]manifest.Entry{}}}
	if err := a.Agent.UpgradeChecked(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	i, j := strings.Index(out, "INTERRUPTED"), strings.Index(out, "UPDATED")
	if i < 0 || j < 0 || i > j {
		t.Fatalf("interrupt should run before upgrade:\n%s", out)
	}
}

func TestPureConfigLatestUnknown(t *testing.T) {
	root := t.TempDir()
	writeCfg(t, root, config.AgentFile{Name: "demo", Update: "true", Check: "true"})
	reg, err := LoadRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	item, _ := reg.Lookup("demo")
	o := Opts{Manifest: &manifest.Manifest{Agents: map[string]manifest.Entry{}}}
	_, _, _, err = Evaluate(context.Background(), item.Agent, o)
	if !errors.Is(err, ErrLatestUnknown) {
		t.Fatalf("err = %v, want ErrLatestUnknown", err)
	}
}
func TestTemplateFieldFallbackAndOverride(t *testing.T) {
	root := t.TempDir()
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
	reg, err := LoadRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	item, ok := reg.Lookup("zz")
	if !ok {
		t.Fatal("zz missing")
	}
	if item.File.Update != "printf 'TPL-UPDATE\\n'" || item.Sources["update"] != "模板" {
		t.Fatalf("update should come from template: %+v sources=%v", item.File, item.Sources)
	}
	if item.File.Check != "printf 'tpl-check\\n'" || item.Sources["check"] != "模板" {
		t.Fatalf("check should come from template: %+v sources=%v", item.File, item.Sources)
	}
	if item.File.Desc != "custom-desc" || item.Sources["desc"] != "配置文件" {
		t.Fatalf("desc should come from customs: %+v sources=%v", item.File, item.Sources)
	}
	if item.SourceLabel() != "模板+配置文件" {
		t.Fatalf("source label = %q", item.SourceLabel())
	}
	var buf bytes.Buffer
	o := Opts{Out: &buf, DryRun: true, Manifest: &manifest.Manifest{Agents: map[string]manifest.Entry{}}}
	if err := item.Agent.Upgrade(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "TPL-UPDATE") {
		t.Fatalf("upgrade should use template update:\n%s", buf.String())
	}

	if err := config.WriteAgentFile(config.CustomPath(root, "zz"), config.AgentFile{
		Name: "zz", Desc: "custom-desc", Update: "printf 'CUSTOM-UPDATE\\n'",
	}); err != nil {
		t.Fatal(err)
	}
	reg, err = LoadRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	item, _ = reg.Lookup("zz")
	if item.File.Update != "printf 'CUSTOM-UPDATE\\n'" || item.Sources["update"] != "配置文件" {
		t.Fatalf("override update should win: %+v sources=%v", item.File, item.Sources)
	}
	if item.File.Check != "printf 'tpl-check\\n'" || item.Sources["check"] != "模板" {
		t.Fatalf("template check should remain: %+v sources=%v", item.File, item.Sources)
	}
}

func TestDryRunInterruptMatchesNoProcessSkip(t *testing.T) {
	root := t.TempDir()
	interruptMarker := filepath.Join(root, "interrupt-ran")
	if err := config.WriteAgentFile(config.CustomPath(root, "demo"), config.AgentFile{
		Name:      "demo",
		Update:    "printf 'UPDATED\\n'",
		Interrupt: "touch '" + interruptMarker + "'; printf 'TPL\\n'",
	}); err != nil {
		t.Fatal(err)
	}
	reg, err := LoadRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	item, _ := reg.Lookup("demo")
	item.Agent.Latest = func(context.Context, Opts) (string, error) { return "2.0.0", nil }
	oldTable := processTableFn
	t.Cleanup(func() { processTableFn = oldTable })
	processTableFn = func() []proc { return nil }
	o := Opts{Out: &bytes.Buffer{}, Manifest: &manifest.Manifest{Agents: map[string]manifest.Entry{}}}
	var realBuf bytes.Buffer
	o.Out = &realBuf
	if err := item.Agent.UpgradeChecked(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	var dryBuf bytes.Buffer
	o.Out = &dryBuf
	o.DryRun = true
	if err := item.Agent.UpgradeChecked(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	want := "未发现运行中的 demo 进程,跳过中断模板"
	for name, out := range map[string]string{"real": realBuf.String(), "dry": dryBuf.String()} {
		if !strings.Contains(out, want) {
			t.Fatalf("%s missing skip line:\n%s", name, out)
		}
		if strings.Contains(out, "interrupt-ran") || strings.Contains(out, "TPL") {
			t.Fatalf("%s printed template command:\n%s", name, out)
		}
	}
	if _, err := os.Stat(interruptMarker); !os.IsNotExist(err) {
		t.Fatalf("interrupt template must not execute in dry-run: %v", err)
	}
}
