package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/fengzhi09/upagt/internal/agent"
	"github.com/fengzhi09/upagt/internal/config"
)

func runSettingWithOutput(t *testing.T, args []string) (int, string, string) {
	t.Helper()
	var code int
	var stderr string
	stdout := captureStdout(t, func() {
		stderr = captureStderr(t, func() {
			code = runSetting(args)
		})
	})
	return code, stdout, stderr
}

func runTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func initTestRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git 不可用")
	}
	dir := t.TempDir()
	runTestGit(t, dir, "init", "-b", "main")
	runTestGit(t, dir, "config", "user.email", "test@example.com")
	runTestGit(t, dir, "config", "user.name", "test")
	return dir
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func commitAll(t *testing.T, repo, msg string) {
	t.Helper()
	runTestGit(t, repo, "add", "-A")
	runTestGit(t, repo, "commit", "-m", msg)
}

func snapshotDir(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return out
		}
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = data
	}
	return out
}

func sameSnapshot(a, b map[string][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if string(b[k]) != string(v) {
			return false
		}
	}
	return true
}

func TestSettingSyncBasicAndSettingsLinkage(t *testing.T) {
	repo := initTestRepo(t)
	tplsRepo := filepath.Join(repo, "tpls")
	writeFile(t, filepath.Join(tplsRepo, "demo.json"), "{\n  \"name\": \"demo\",\n  \"update\": \"printf 'V1-UPDATE\\\\n'\",\n  \"uninstall\": \"echo V1-UNINSTALL\",\n  \"note\": \"v1 note\"\n}\n")
	writeFile(t, filepath.Join(tplsRepo, "codex.json"), "{\n  \"name\": \"codex\",\n  \"uninstall\": \"echo OLD-UNINSTALL\"\n}\n")
	writeFile(t, filepath.Join(tplsRepo, "readme.txt"), "not json")
	writeFile(t, filepath.Join(tplsRepo, "nested", "ignored.json"), "{\n  \"name\": \"ignored\",\n  \"update\": \"true\"\n}\n")
	if err := os.Symlink(filepath.Join(tplsRepo, "demo.json"), filepath.Join(tplsRepo, "link.json")); err != nil {
		t.Fatal(err)
	}
	commitAll(t, repo, "init")
	wantDemo, err := os.ReadFile(filepath.Join(tplsRepo, "demo.json"))
	if err != nil {
		t.Fatal(err)
	}
	wantCodex, err := os.ReadFile(filepath.Join(tplsRepo, "codex.json"))
	if err != nil {
		t.Fatal(err)
	}
	shortHash := runTestGit(t, repo, "rev-parse", "--short", "HEAD")

	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	if err := config.WriteSettings(root, &config.Settings{Version: 1, Agents: map[string]config.SettingsEntry{
		"codex": {Enabled: false, Config: "customs/codex.json"},
	}}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, config.CustomPath(root, "demo"), "{\"name\":\"demo\",\"desc\":\"CUSTOM-BYTES\"}\n")
	writeFile(t, filepath.Join(root, "customs", "codex.json"), "{\"name\":\"codex\",\"update\":\"true\"}\n")
	beforeCustoms := snapshotDir(t, config.CustomsDir(root))

	url := "file://" + filepath.ToSlash(repo)
	code, out, errOut := runSettingWithOutput(t, []string{"sync", "--repo", url, "--dir", "tpls", "--ref", "main"})
	if code != 0 {
		t.Fatalf("sync exit=%d stderr=%s", code, errOut)
	}
	for _, want := range []string{url, "ref: main", "commit: " + shortHash, "新增: codex.json demo.json", "跳过: link.json nested readme.txt", "V1-UPDATE", "V1-UNINSTALL", "提醒: tpls 里的命令会在升级和卸载时执行，请确认来源可信。"} {
		if !strings.Contains(out, want) {
			t.Errorf("sync output missing %q:\n%s", want, out)
		}
	}
	gotDemo, err := os.ReadFile(filepath.Join(root, "tpls", "demo.json"))
	if err != nil || !bytes.Equal(gotDemo, wantDemo) {
		t.Fatalf("demo tpl mismatch: %v %q", err, gotDemo)
	}
	gotCodex, err := os.ReadFile(filepath.Join(root, "tpls", "codex.json"))
	if err != nil || !bytes.Equal(gotCodex, wantCodex) {
		t.Fatalf("codex tpl mismatch: %v", err)
	}
	for _, unwanted := range []string{"link.json", "readme.txt", "nested"} {
		if _, err := os.Stat(filepath.Join(root, "tpls", unwanted)); !os.IsNotExist(err) {
			t.Errorf("%s should not be copied: %v", unwanted, err)
		}
	}
	if !sameSnapshot(beforeCustoms, snapshotDir(t, config.CustomsDir(root))) {
		t.Fatal("customs changed by sync")
	}
	cfg, exists, err := config.LoadSettings(root)
	if err != nil || !exists {
		t.Fatalf("settings load: exists=%v err=%v", exists, err)
	}
	if cfg.TplsSource == nil || cfg.TplsSource.Repo != url || cfg.TplsSource.Dir != "tpls" || cfg.TplsSource.Ref != "main" {
		t.Fatalf("tpls_source = %+v", cfg.TplsSource)
	}
	if entry, ok := cfg.Agents["demo"]; !ok || !entry.Enabled || entry.Config != "" {
		t.Fatalf("demo entry = %+v ok=%v", entry, ok)
	}
	if entry := cfg.Agents["codex"]; entry.Enabled || entry.Config != "customs/codex.json" {
		t.Fatalf("codex entry changed: %+v", entry)
	}

	// 修改源：更新 demo、删除 codex、新增 zz
	writeFile(t, filepath.Join(tplsRepo, "demo.json"), "{\n  \"name\": \"demo\",\n  \"update\": \"printf 'V2-UPDATE\\\\n'\",\n  \"note\": \"v2\"\n}\n")
	if err := os.Remove(filepath.Join(tplsRepo, "codex.json")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(tplsRepo, "zz.json"), "{\n  \"name\": \"zz\",\n  \"update\": \"echo ZZ\",\n  \"check\": \"echo ZZ-CHECK\"\n}\n")
	commitAll(t, repo, "update")

	code, out, errOut = runSettingWithOutput(t, []string{"sync"})
	if code != 0 {
		t.Fatalf("second sync exit=%d stderr=%s", code, errOut)
	}
	for _, want := range []string{"更新: demo.json", "删除: codex.json", "新增: zz.json", "V2-UPDATE", "ZZ-CHECK", "总配置新增条目: zz"} {
		if !strings.Contains(out, want) {
			t.Errorf("second sync output missing %q:\n%s", want, out)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "tpls", "codex.json")); !os.IsNotExist(err) {
		t.Fatal("deleted source file should disappear from tpls")
	}
	cfg, _, err = config.LoadSettings(root)
	if err != nil {
		t.Fatal(err)
	}
	if entry := cfg.Agents["codex"]; entry.Enabled || entry.Config != "customs/codex.json" {
		t.Fatalf("existing codex entry changed: %+v", entry)
	}
	if entry, ok := cfg.Agents["zz"]; !ok || !entry.Enabled || entry.Config != "" {
		t.Fatalf("zz entry = %+v ok=%v", entry, ok)
	}
	if !sameSnapshot(beforeCustoms, snapshotDir(t, config.CustomsDir(root))) {
		t.Fatal("customs changed by second sync")
	}
}

func TestSettingSyncNoSettingsCreatesConfig(t *testing.T) {
	repo := initTestRepo(t)
	writeFile(t, filepath.Join(repo, "tpls", "demo.json"), "{\n  \"name\": \"demo\",\n  \"update\": \"echo DEMO\"\n}\n")
	commitAll(t, repo, "init")
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	writeFile(t, config.CustomPath(root, "mine"), "{\"name\":\"mine\",\"update\":\"echo MINE\"}\n")
	url := "file://" + filepath.ToSlash(repo)
	code, out, errOut := runSettingWithOutput(t, []string{"sync", "--repo", url, "--dir", "tpls", "--ref", "main"})
	if code != 0 {
		t.Fatalf("sync exit=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(out, "总配置不存在，已新建") {
		t.Fatalf("created line missing:\n%s", out)
	}
	if !strings.Contains(out, "跳过: 无") {
		t.Fatalf("skip line missing:\n%s", out)
	}
	if strings.Contains(out, "来源: 默认仓库") {
		t.Fatalf("explicit repo must not print default source:\n%s", out)
	}
	cfg, exists, err := config.LoadSettings(root)
	if err != nil || !exists {
		t.Fatalf("settings load: exists=%v err=%v", exists, err)
	}
	if cfg.TplsSource == nil || cfg.TplsSource.Repo != url || cfg.TplsSource.Dir != "tpls" || cfg.TplsSource.Ref != "main" {
		t.Fatalf("tpls_source = %+v", cfg.TplsSource)
	}
	wantNames := append(agent.BuiltinNames(), "demo", "mine")
	sort.Strings(wantNames)
	if len(cfg.Agents) != len(wantNames) {
		t.Fatalf("agents = %d, want %d: %v", len(cfg.Agents), len(wantNames), cfg.Agents)
	}
	for _, name := range wantNames {
		entry, ok := cfg.Agents[name]
		if !ok || !entry.Enabled || entry.Config != "" {
			t.Errorf("entry %s = %+v ok=%v", name, entry, ok)
		}
	}
	// 第二次不带参数同步，必须沿用刚才记录的来源，不能回落到默认仓库。
	code, out, errOut = runSettingWithOutput(t, []string{"sync"})
	if code != 0 {
		t.Fatalf("second sync exit=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(out, "repo: "+url) {
		t.Fatalf("second sync did not use recorded source:\n%s", out)
	}
	if strings.Contains(out, "来源: 默认仓库") {
		t.Fatalf("second sync must not print default source:\n%s", out)
	}
}

func TestSettingSyncDefaultSourceLine(t *testing.T) {
	repo := initTestRepo(t)
	writeFile(t, filepath.Join(repo, "tpls", "demo.json"), "{\n  \"name\": \"demo\",\n  \"update\": \"echo DEMO\"\n}\n")
	commitAll(t, repo, "init")
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	gitConfig := filepath.Join(t.TempDir(), "gitconfig")
	url := "file://" + filepath.ToSlash(repo)
	writeFile(t, gitConfig, "[url \""+url+"\"]\n\tinsteadOf = "+defaultTplsRepo+"\n")
	t.Setenv("GIT_CONFIG_GLOBAL", gitConfig)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	code, out, errOut := runSettingWithOutput(t, []string{"sync"})
	if code != 0 {
		t.Fatalf("sync exit=%d stderr=%s", code, errOut)
	}
	want := "来源: 默认仓库 " + defaultTplsRepo + "（可用 --repo 或 tpls_source 改）"
	if !strings.Contains(out, want) {
		t.Fatalf("default source line missing:\n%s", out)
	}
	cfg, exists, err := config.LoadSettings(root)
	if err != nil || !exists {
		t.Fatalf("settings load: exists=%v err=%v", exists, err)
	}
	if cfg.TplsSource == nil || cfg.TplsSource.Repo != defaultTplsRepo || cfg.TplsSource.Dir != defaultTplsDir || cfg.TplsSource.Ref != defaultTplsRef {
		t.Fatalf("tpls_source = %+v", cfg.TplsSource)
	}
	code, out, errOut = runSettingWithOutput(t, []string{"sync"})
	if code != 0 {
		t.Fatalf("second sync exit=%d stderr=%s", code, errOut)
	}
	if strings.Contains(out, "来源: 默认仓库") {
		t.Fatalf("second sync uses tpls_source and must not print default line:\n%s", out)
	}
}

func TestSettingSyncTplsPathIsFile(t *testing.T) {
	repo := initTestRepo(t)
	writeFile(t, filepath.Join(repo, "tpls", "demo.json"), "{\n  \"name\": \"demo\",\n  \"update\": \"true\"\n}\n")
	commitAll(t, repo, "init")
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	tplsPath := config.TplsDir(root)
	writeFile(t, tplsPath, "not a directory\n")
	url := "file://" + filepath.ToSlash(repo)
	code, _, errOut := runSettingWithOutput(t, []string{"sync", "--repo", url})
	if code == 0 {
		t.Fatal("sync should fail when tpls is a file")
	}
	if !strings.Contains(errOut, "tpls 路径 "+tplsPath+" 不是目录，请先移走该文件") {
		t.Fatalf("unexpected error: %s", errOut)
	}
	if data, err := os.ReadFile(tplsPath); err != nil || string(data) != "not a directory\n" {
		t.Fatalf("tpls file changed: %q %v", data, err)
	}
}

func TestSettingSyncValidationFailureKeepsTpls(t *testing.T) {
	repo := initTestRepo(t)
	writeFile(t, filepath.Join(repo, "tpls", "good.json"), "{\n  \"name\": \"good\",\n  \"update\": \"echo NEW\"\n}\n")
	writeFile(t, filepath.Join(repo, "tpls", "bad.json"), "{\"name\":\"bad\",\"bogusField\":1}\n")
	commitAll(t, repo, "init")
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	writeFile(t, config.TplPath(root, "keep"), "{\"name\":\"keep\",\"update\":\"echo KEEP\"}\n")
	before := snapshotDir(t, config.TplsDir(root))
	url := "file://" + filepath.ToSlash(repo)
	code, _, errOut := runSettingWithOutput(t, []string{"sync", "--repo", url})
	if code == 0 {
		t.Fatal("invalid template should fail sync")
	}
	for _, want := range []string{"bad.json", "bogusField"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("error missing %q: %s", want, errOut)
		}
	}
	if !sameSnapshot(before, snapshotDir(t, config.TplsDir(root))) {
		t.Fatal("tpls changed after failed validation")
	}
	if _, err := os.Stat(config.SettingsPath(root)); !os.IsNotExist(err) {
		t.Fatal("settings must not be created on failed sync")
	}
}

func TestSettingSyncRejectsEscapingDir(t *testing.T) {
	repo := initTestRepo(t)
	writeFile(t, filepath.Join(repo, "tpls", "demo.json"), "{\n  \"name\": \"demo\",\n  \"update\": \"true\"\n}\n")
	commitAll(t, repo, "init")
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	url := "file://" + filepath.ToSlash(repo)
	for _, dir := range []string{"../..", "/etc"} {
		code, _, errOut := runSettingWithOutput(t, []string{"sync", "--repo", url, "--dir", dir})
		if code == 0 || !strings.Contains(errOut, "源目录") {
			t.Fatalf("dir %q should be rejected: code=%d stderr=%s", dir, code, errOut)
		}
	}
	if _, err := os.Stat(config.TplsDir(root)); !os.IsNotExist(err) {
		t.Fatal("tpls must not be created for invalid dir")
	}
}

func TestSettingSyncGitMissing(t *testing.T) {
	repo := initTestRepo(t)
	writeFile(t, filepath.Join(repo, "tpls", "demo.json"), "{\n  \"name\": \"demo\",\n  \"update\": \"true\"\n}\n")
	commitAll(t, repo, "init")
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	writeFile(t, config.TplPath(root, "keep"), "{\"name\":\"keep\",\"update\":\"true\"}\n")
	before := snapshotDir(t, config.TplsDir(root))
	empty := t.TempDir()
	t.Setenv("PATH", empty)
	code, _, errOut := runSettingWithOutput(t, []string{"sync", "--repo", "file://" + filepath.ToSlash(repo)})
	if code == 0 || !strings.Contains(errOut, "git") {
		t.Fatalf("missing git should fail with hint: code=%d stderr=%s", code, errOut)
	}
	if !sameSnapshot(before, snapshotDir(t, config.TplsDir(root))) {
		t.Fatal("tpls changed when git missing")
	}
}

func TestRepoTplsFilesStrictAndComplete(t *testing.T) {
	names := config.FileNames("tpls")
	want := []string{
		"agy", "antigravity", "chatgpt", "claude", "claude-desktop", "codex",
		"comfyui", "comfyui-desktop", "dsh", "kimi", "kimi-desktop",
		"mcode", "mcode-desktop", "orca", "pi", "zcode",
	}
	sort.Strings(want)
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("tpls names = %v, want %v", names, want)
	}
	for _, name := range names {
		file, err := config.ReadAgentFile(filepath.Join("tpls", name+".json"), name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if file.Note == "" {
			t.Errorf("%s missing note", name)
		}
		if _, builtin := agent.Builtin(name); builtin {
			if file.Update != "" || file.Check != "" {
				t.Errorf("%s builtin update/check must stay empty", name)
			}
		}
	}
	for _, name := range []string{"comfyui", "comfyui-desktop", "kimi-desktop", "mcode-desktop"} {
		file, err := config.ReadAgentFile(filepath.Join("tpls", name+".json"), name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !strings.Contains(file.Note, "有意留空") {
			t.Errorf("%s note must explain intentionally empty fields: %q", name, file.Note)
		}
	}
}

func TestSettingListOverrideColumnAndSourceDash(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	if err := config.WriteSettings(root, &config.Settings{Version: 1, Agents: map[string]config.SettingsEntry{
		"zz":    {Enabled: true},
		"ghost": {Enabled: true},
	}}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, config.TplPath(root, "zz"), "{\n  \"name\": \"zz\",\n  \"desc\": \"tpl-desc\",\n  \"update\": \"echo TPL\",\n  \"note\": \"tpl-note\"\n}\n")
	code, out, errOut := runSettingWithOutput(t, []string{"list"})
	if code != 0 {
		t.Fatalf("list exit=%d stderr=%s", code, errOut)
	}
	foundZZ := false
	foundGhost := false
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if strings.HasPrefix(line, "zz ") {
			foundZZ = true
			if fields[len(fields)-1] != "-" {
				t.Errorf("template-only row override col = %q, want -\n%s", fields[len(fields)-1], line)
			}
		}
		if strings.HasPrefix(line, "ghost ") {
			foundGhost = true
			if len(fields) < 3 || fields[2] != "-" {
				t.Errorf("ghost source col should be -, line: %s", line)
			}
		}
	}
	if !foundZZ || !foundGhost {
		t.Fatalf("rows missing zz=%v ghost=%v:\n%s", foundZZ, foundGhost, out)
	}
	// customs 里非空字段显示在覆盖字段列，show 仍逐字段标来源与 note
	writeFile(t, config.CustomPath(root, "zz"), "{\n  \"name\": \"zz\",\n  \"desc\": \"custom-desc\"\n}\n")
	code, out, _ = runSettingWithOutput(t, []string{"list"})
	if code != 0 {
		t.Fatal("list failed")
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "zz ") && !strings.HasSuffix(strings.TrimSpace(line), " desc") {
			t.Errorf("override column should only list desc: %s", line)
		}
	}
	code, showOut, errOut := runSettingWithOutput(t, []string{"show", "zz"})
	if code != 0 {
		t.Fatalf("show exit=%d stderr=%s", code, errOut)
	}
	for _, want := range []string{"custom-desc [配置文件]", "TPL [模板]", "tpl-note [模板]"} {
		if !strings.Contains(showOut, want) {
			t.Errorf("show missing %q:\n%s", want, showOut)
		}
	}
}

func TestSettingShowUnlistedEntryAndNamedUpgradeUnknown(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	if err := config.WriteSettings(root, &config.Settings{Version: 1, Agents: map[string]config.SettingsEntry{
		"codex": {Enabled: true},
	}}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, config.TplPath(root, "zz"), "{\n  \"name\": \"zz\",\n  \"update\": \"echo ZZ-UPDATE\",\n  \"note\": \"unlisted note\"\n}\n")
	code, showOut, errOut := runSettingWithOutput(t, []string{"show", "zz"})
	if code != 0 {
		t.Fatalf("show unlisted exit=%d stderr=%s", code, errOut)
	}
	for _, want := range []string{"ZZ-UPDATE", "unlisted note", "该条目未列入总配置，用 upagt setting enable zz 纳入"} {
		if !strings.Contains(showOut, want) {
			t.Errorf("unlisted show missing %q:\n%s", want, showOut)
		}
	}
	_, listOut, _ := runSettingWithOutput(t, []string{"list"})
	if !strings.Contains(listOut, "用 upagt setting enable <name> 纳入") {
		t.Fatalf("list missing guidance:\n%s", listOut)
	}
	reg, err := agent.LoadRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	opts := agent.Opts{Out: &buf, DryRun: true}
	var upgradeCode int
	upgradeErr := captureStderr(t, func() {
		upgradeCode = upgradeNamedRegistry(reg, []string{"zz"}, opts)
	})
	if upgradeCode != 2 || !strings.Contains(upgradeErr, "未知 agent") {
		t.Fatalf("named upgrade unlisted: code=%d stderr=%s", upgradeCode, upgradeErr)
	}
}

func TestSettingBothCorruptFilesErrors(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	if err := config.WriteSettings(root, &config.Settings{Version: 1, Agents: map[string]config.SettingsEntry{
		"zz": {Enabled: true},
	}}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, config.TplPath(root, "zz"), "{\"bogusTplField\":1}\n")
	writeFile(t, config.CustomPath(root, "zz"), "{\"bogusCustomField\":1}\n")
	code, _, errOut := runSettingWithOutput(t, []string{"list"})
	if code == 0 {
		t.Fatal("list should fail when both files corrupt")
	}
	for _, want := range []string{"bogusTplField", "bogusCustomField"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("error missing %q:\n%s", want, errOut)
		}
	}
}
