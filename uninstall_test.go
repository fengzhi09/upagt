package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/fengzhi09/upagt/internal/agent"
	"github.com/fengzhi09/upagt/internal/config"
)

func writeTestAgent(t *testing.T, root, name string, af config.AgentFile, enabled bool) {
	t.Helper()
	af.Name = name
	if err := config.WriteAgentFile(config.CustomPath(root, name), af); err != nil {
		t.Fatal(err)
	}
	s, err := settingsForWrite(root)
	if err != nil {
		t.Fatal(err)
	}
	s.Agents[name] = config.SettingsEntry{Enabled: enabled}
	if err := config.WriteSettings(root, s); err != nil {
		t.Fatal(err)
	}
}

func TestCreateBackupFiltersEntries(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "cfg")
	for _, d := range []string{"sub", "cache", "node_modules", "logs"} {
		if err := os.MkdirAll(filepath.Join(src, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "sub", "b.txt"), []byte("world"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "big.bin"), bytes.Repeat([]byte("x"), maxBackupFileSize+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "secret.txt"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "secret.txt"), filepath.Join(src, "link.txt")); err != nil {
		t.Fatal(err)
	}
	for p, content := range map[string]string{
		"cache/c.txt": "c", "node_modules/p.js": "p", "logs/x.log": "l",
		"x.sqlite": "s", "y.log": "log", "z.db": "d",
	} {
		if err := os.WriteFile(filepath.Join(src, filepath.FromSlash(p)), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(base, "out", "demo.tar.gz")
	var out bytes.Buffer
	if err := createBackup(src, target, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "打包文件数: 2") || !strings.Contains(out.String(), "跳过文件数: 5") {
		t.Fatalf("unexpected backup summary:\n%s", out.String())
	}
	pkgInfo, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if pkgInfo.Mode().Perm() != 0o600 {
		t.Fatalf("backup package mode = %o, want 600", pkgInfo.Mode().Perm())
	}
	f, err := os.Open(target)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	got := map[string]string{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if hdr.Mode&0o777 != 0o600 {
			t.Fatalf("entry %s mode = %o, want 600", hdr.Name, hdr.Mode&0o777)
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		got[hdr.Name] = string(b)
	}
	if len(got) != 2 || got["a.txt"] != "hello" || got["sub/b.txt"] != "world" {
		t.Fatalf("unexpected archive contents: %v", got)
	}
}

func TestCreateBackupExcludesCredentialFiles(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "cfg")
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	keep := []string{"config.toml", "config.yaml", "config.json", "settings.json", "notes.txt", "sub/data.txt"}
	for _, name := range keep {
		if err := os.WriteFile(filepath.Join(src, filepath.FromSlash(name)), []byte("keep:"+name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	excluded := []string{
		// 精确名
		"auth.json", "AUTH.JSON", "Server.Token", "server.token",
		".credentials.yaml", "credentials.json",
		// 扩展名
		"tls.key", "cert.pem", "agent.env", "client.p12", "bundle.pfx",
		// 子串
		"my-secret.txt", "credential-cache.dat", "db-password.txt", "passwd.conf", "sub/apitoken.txt",
	}
	for _, name := range excluded {
		if err := os.WriteFile(filepath.Join(src, filepath.FromSlash(name)), []byte("TOP-SECRET-VALUE"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(base, "out", "demo.tar.gz")
	var out bytes.Buffer
	got, err := createBackupWithPath(src, target, &out)
	if err != nil {
		t.Fatal(err)
	}
	if got != target {
		t.Fatalf("backup path = %q, want %q", got, target)
	}
	if !strings.Contains(out.String(), "打包文件数: 6") || !strings.Contains(out.String(), "跳过文件数: 16") ||
		!strings.Contains(out.String(), "跳过凭据文件数: 16") {
		t.Fatalf("unexpected backup summary:\n%s", out.String())
	}
	pkgInfo, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if pkgInfo.Mode().Perm() != 0o600 {
		t.Fatalf("backup package mode = %o, want 600", pkgInfo.Mode().Perm())
	}
	f, err := os.Open(target)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	entries := map[string]string{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if hdr.Mode&0o777 != 0o600 {
			t.Fatalf("entry %s mode = %o, want 600", hdr.Name, hdr.Mode&0o777)
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "TOP-SECRET-VALUE") {
			t.Fatalf("credential content leaked into %s", hdr.Name)
		}
		entries[hdr.Name] = string(b)
	}
	if len(entries) != len(keep) {
		t.Fatalf("archive entries = %v", entries)
	}
	for _, name := range keep {
		if entries[name] != "keep:"+name {
			t.Fatalf("missing or altered entry %s: %v", name, entries)
		}
	}
}

func TestUninstallFlowAndEnableFlag(t *testing.T) {
	t.Run("success disables entry and creates backup", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv("UPAGT_HOME", root)
		cfgDir := filepath.Join(t.TempDir(), "cfg")
		if err := os.MkdirAll(cfgDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cfgDir, "f.txt"), []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
		writeTestAgent(t, root, "demo", config.AgentFile{Update: "true", Check: "echo 1.0.0", Uninstall: "printf U", ConfigDir: cfgDir}, true)
		out := captureStdout(t, func() {
			if code := runUninstall([]string{"demo"}, false, false); code != 0 {
				t.Fatalf("exit = %d", code)
			}
		})
		if !strings.Contains(out, "备份完成:") || !strings.Contains(out, "已关闭 demo:") {
			t.Fatalf("unexpected output:\n%s", out)
		}
		if strings.Index(out, "备份完成:") > strings.Index(out, "$ sh -c printf U") {
			t.Fatalf("backup must run before uninstall:\n%s", out)
		}
		s, exists, err := config.LoadSettings(root)
		if err != nil || !exists {
			t.Fatalf("settings: %v %v", exists, err)
		}
		if s.Agents["demo"].Enabled {
			t.Fatal("demo should be disabled")
		}
		matches, _ := filepath.Glob(filepath.Join(root, "backups", "demo-*.tar.gz"))
		if len(matches) != 1 {
			t.Fatalf("backups = %v", matches)
		}
	})

	t.Run("failure leaves enable unchanged", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv("UPAGT_HOME", root)
		writeTestAgent(t, root, "demo", config.AgentFile{Update: "true", Check: "echo 1.0.0", Uninstall: "exit 3"}, true)
		out := captureStdout(t, func() {
			if code := runUninstall([]string{"--no-backup", "demo"}, false, false); code != 1 {
				t.Fatalf("exit = %d", code)
			}
		})
		if strings.Contains(out, "已关闭") {
			t.Fatalf("failed uninstall must not print disabled notice:\n%s", out)
		}
		s, _, err := config.LoadSettings(root)
		if err != nil {
			t.Fatal(err)
		}
		if !s.Agents["demo"].Enabled {
			t.Fatal("enable changed on failure")
		}
	})

	t.Run("dry run prints plan and changes nothing", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv("UPAGT_HOME", root)
		cfgDir := filepath.Join(t.TempDir(), "cfg")
		if err := os.MkdirAll(cfgDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cfgDir, "f.txt"), []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(t.TempDir(), "ran")
		writeTestAgent(t, root, "demo", config.AgentFile{Update: "true", Check: "echo 1.0.0", Uninstall: "touch " + marker, ConfigDir: cfgDir}, true)
		out := captureStdout(t, func() {
			if code := runUninstall([]string{"--dry-run", "demo"}, false, false); code != 0 {
				t.Fatalf("exit = %d", code)
			}
		})
		if !strings.Contains(out, "备份计划: 将打包 1 个文件 ->") || !strings.Contains(out, filepath.Join(root, "backups")) {
			t.Fatalf("missing plan:\n%s", out)
		}
		if _, err := os.Stat(marker); err == nil {
			t.Fatal("uninstall command executed in dry run")
		}
		if _, err := os.Stat(filepath.Join(root, "backups")); err == nil {
			t.Fatal("dry run created backups dir")
		}
		s, _, err := config.LoadSettings(root)
		if err != nil || !s.Agents["demo"].Enabled {
			t.Fatalf("dry run changed enable: %+v %v", s, err)
		}
	})

	t.Run("missing config dir skips backup", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv("UPAGT_HOME", root)
		writeTestAgent(t, root, "demo", config.AgentFile{Update: "true", Check: "echo 1.0.0", Uninstall: "true", ConfigDir: filepath.Join(root, "absent")}, true)
		out := captureStdout(t, func() {
			if code := runUninstall([]string{"demo"}, false, false); code != 0 {
				t.Fatalf("exit = %d", code)
			}
		})
		if !strings.Contains(out, "跳过备份: 配置目录不存在") {
			t.Fatalf("missing notice:\n%s", out)
		}
		if _, err := os.Stat(filepath.Join(root, "backups")); err == nil {
			t.Fatal("backup dir should not exist")
		}
	})

	t.Run("missing uninstall command does not stop later entries", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv("UPAGT_HOME", root)
		writeTestAgent(t, root, "aaa", config.AgentFile{Update: "true", Check: "echo 1.0.0"}, true)
		writeTestAgent(t, root, "bbb", config.AgentFile{Update: "true", Check: "echo 1.0.0", Uninstall: "true"}, true)
		out := captureStdout(t, func() {
			if code := runUninstall([]string{"--no-backup", "aaa", "bbb"}, false, false); code != 1 {
				t.Fatalf("exit = %d", code)
			}
		})
		if !strings.Contains(out, "upagt setting add aaa --uninstall") {
			t.Fatalf("missing hint:\n%s", out)
		}
		s, _, _ := config.LoadSettings(root)
		if s.Agents["bbb"].Enabled {
			t.Fatal("later entry should be disabled")
		}
	})
}

func TestUninstallRejectsAllAndUnknown(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	if code := runUninstall([]string{"all"}, false, false); code != 2 {
		t.Fatalf("all exit = %d", code)
	}
	if code := runUninstall([]string{"nosuch"}, false, false); code != 2 {
		t.Fatalf("unknown exit = %d", code)
	}
}

func TestBackupArchivesNewestFirst(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	dir := filepath.Join(root, "backups")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"demo-20250101-000000.tar.gz", "demo-20260101-000000.tar.gz"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := agent.BackupArchives("demo")
	if len(got) != 2 || !strings.Contains(got[0], "20260101") || !strings.Contains(got[1], "20250101") {
		t.Fatalf("order = %v", got)
	}
}

func readBackupEntries(t *testing.T, path string) map[string]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	got := map[string]string{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		got[hdr.Name] = string(b)
	}
	return got
}

func TestCreateBackupNeverOverwritesExistingPackage(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "cfg")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "f.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(base, "backups", "demo-20260101-000000.tar.gz")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("OLD-READONLY"), 0o444); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	got, err := createBackupWithPath(src, target, &out)
	if err != nil {
		t.Fatalf("existing package must not cause error: %v", err)
	}
	want := filepath.Join(base, "backups", "demo-20260101-000000-2.tar.gz")
	if got != want {
		t.Fatalf("second package = %q, want %q", got, want)
	}
	if old, _ := os.ReadFile(target); string(old) != "OLD-READONLY" {
		t.Fatalf("existing package overwritten: %q", old)
	}
	if files := readBackupEntries(t, got); files["f.txt"] != "hello" {
		t.Fatalf("new archive contents = %v", files)
	}
	got3, err := createBackupWithPath(src, target, &out)
	if err != nil {
		t.Fatal(err)
	}
	if got3 != filepath.Join(base, "backups", "demo-20260101-000000-3.tar.gz") {
		t.Fatalf("third package = %q", got3)
	}
}

func TestCreateBackupZeroFilesDoesNotCreateArchive(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "cfg")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, size := range map[string]int{
		"big1.bin": maxBackupFileSize + 1,
		"big2.bin": maxBackupFileSize + 2,
		"skip.log": maxBackupFileSize + 3,
		"x.sqlite": 10,
		"tiny.txt": maxBackupFileSize + 4,
	} {
		if err := os.WriteFile(filepath.Join(src, name), bytes.Repeat([]byte("x"), size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(base, "backups", "demo-20260101-000000.tar.gz")
	var out bytes.Buffer
	if err := createBackup(src, target, &out); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	if !strings.Contains(s, "没有可打包的文件（全部被排除或超过 1 MiB）") {
		t.Fatalf("missing empty notice:\n%s", s)
	}
	if strings.Contains(s, "备份完成") {
		t.Fatalf("must not report completion:\n%s", s)
	}
	for _, name := range []string{"tiny.txt", "skip.log", "big2.bin"} {
		if !strings.Contains(s, name) {
			t.Fatalf("largest skipped file %s missing:\n%s", name, s)
		}
	}
	if strings.Contains(s, "big1.bin") {
		t.Fatalf("should list only largest three:\n%s", s)
	}
	if _, err := os.Stat(target); err == nil {
		t.Fatal("empty archive must not be created")
	}
	if _, err := os.Stat(filepath.Dir(target)); err == nil {
		t.Fatal("backups directory must not be created")
	}
	var plan bytes.Buffer
	if err := planBackup(src, target, &plan); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan.String(), "将打包 0 个文件") || !strings.Contains(plan.String(), "没有可打包的文件") {
		t.Fatalf("unexpected dry-run plan:\n%s", plan.String())
	}
}

func TestUninstallBackupFollowsRootSymlinkOnly(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	base := t.TempDir()
	realDir := filepath.Join(base, "real")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realDir, "ok.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(base, "outside.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(realDir, "link.txt")); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(base, "cfg-link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}
	writeTestAgent(t, root, "demo", config.AgentFile{Update: "true", Check: "echo 1.0.0", Uninstall: "true", ConfigDir: linkDir}, true)
	out := captureStdout(t, func() {
		if code := runUninstall([]string{"demo"}, false, false); code != 0 {
			t.Fatalf("exit = %d", code)
		}
	})
	if !strings.Contains(out, "配置目录是符号链接，已解析为 "+realDir) {
		t.Fatalf("missing symlink notice:\n%s", out)
	}
	matches, _ := filepath.Glob(filepath.Join(root, "backups", "demo-*.tar.gz"))
	if len(matches) != 1 {
		t.Fatalf("backups = %v", matches)
	}
	files := readBackupEntries(t, matches[0])
	if files["ok.txt"] != "ok" {
		t.Fatalf("archive contents = %v", files)
	}
	if _, ok := files["link.txt"]; ok {
		t.Fatalf("internal symlink must be skipped: %v", files)
	}
}

func TestUninstallFailurePrintsRetainedBackup(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	cfgDir := filepath.Join(t.TempDir(), "cfg")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "f.txt"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeTestAgent(t, root, "demo", config.AgentFile{Update: "true", Check: "echo 1.0.0", Uninstall: "exit 3", ConfigDir: cfgDir}, true)
	out := captureStdout(t, func() {
		if code := runUninstall([]string{"demo"}, false, false); code != 1 {
			t.Fatalf("exit = %d", code)
		}
	})
	matches, _ := filepath.Glob(filepath.Join(root, "backups", "demo-*.tar.gz"))
	if len(matches) != 1 {
		t.Fatalf("backups = %v", matches)
	}
	info, err := os.Stat(matches[0])
	if err != nil {
		t.Fatalf("backup removed on failure: %v", err)
	}
	want := "已保留备份: " + matches[0] + "（" + strconv.FormatInt(info.Size(), 10) + " 字节）"
	if !strings.Contains(out, want) {
		t.Fatalf("missing retained backup line %q:\n%s", want, out)
	}
}

func TestUninstallEmptyCommandDoesNotPrintEmptyCommandLine(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	writeTestAgent(t, root, "demo", config.AgentFile{Update: "true", Check: "echo 1.0.0"}, true)
	out := captureStdout(t, func() {
		if code := runUninstall([]string{"demo"}, false, false); code != 1 {
			t.Fatalf("exit = %d", code)
		}
	})
	if strings.Contains(out, "卸载命令: ") {
		t.Fatalf("printed empty uninstall command line:\n%s", out)
	}
	if !strings.Contains(out, "upagt setting add demo --uninstall") {
		t.Fatalf("missing fix hint:\n%s", out)
	}
}

func TestNoBackupWinsOverDryRunAndHelpDocumentsIt(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	cfgDir := filepath.Join(t.TempDir(), "cfg")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "f.txt"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "ran")
	writeTestAgent(t, root, "demo", config.AgentFile{Update: "true", Check: "echo 1.0.0", Uninstall: "touch " + marker, ConfigDir: cfgDir}, true)
	out := captureStdout(t, func() {
		if code := runUninstall([]string{"--no-backup", "--dry-run", "demo"}, false, false); code != 0 {
			t.Fatalf("exit = %d", code)
		}
	})
	if strings.Contains(out, "备份计划") || strings.Contains(out, "备份完成") {
		t.Fatalf("--no-backup must win over --dry-run:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(root, "backups")); err == nil {
		t.Fatal("backups dir created despite --no-backup")
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("dry-run executed uninstall command")
	}
	for _, help := range []string{usageText(), uninstallUsageText()} {
		if !strings.Contains(help, "--no-backup") || !strings.Contains(help, "--dry-run") || !strings.Contains(help, "为准") || !strings.Contains(help, "不打印备份计划") {
			t.Fatalf("help does not document priority:\n%s", help)
		}
	}
}

func credentialListLines(out string) []string {
	const heading = "  跳过的凭据文件:\n"
	i := strings.Index(out, heading)
	if i < 0 {
		return nil
	}
	rest := out[i+len(heading):]
	var lines []string
	for _, line := range strings.Split(rest, "\n") {
		if !strings.HasPrefix(line, "    ") {
			break
		}
		lines = append(lines, strings.TrimPrefix(line, "    "))
	}
	return lines
}

func TestCreateBackupDirectoryNamesDoNotTriggerCredentialExclusion(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "cfg")
	names := []string{
		"tokenizer-cache/weights.txt",
		"secret-config/app.toml",
		"credentials/passwords/data.json",
	}
	for _, name := range names {
		p := filepath.Join(src, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("keep:"+name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(base, "out", "demo.tar.gz")
	var out bytes.Buffer
	if _, err := createBackupWithPath(src, target, &out); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	if !strings.Contains(s, "打包文件数: 3") || !strings.Contains(s, "跳过凭据文件数: 0\n") {
		t.Fatalf("unexpected backup summary:\n%s", s)
	}
	if lines := credentialListLines(s); len(lines) != 0 {
		t.Fatalf("directory names must not add credential files: %v", lines)
	}
	entries := readBackupEntries(t, target)
	for _, name := range names {
		if entries[name] != "keep:"+name {
			t.Fatalf("missing or altered entry %s: %v", name, entries)
		}
	}
}

func TestCreateBackupNonRegularFilesNotCountedAsCredentials(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fifo requires unix")
	}
	base := t.TempDir()
	src := filepath.Join(base, "cfg")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("keep.txt", filepath.Join(src, "secret-link")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(src, "token.fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(base, "out", "demo.tar.gz")
	var out bytes.Buffer
	if _, err := createBackupWithPath(src, target, &out); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	if !strings.Contains(s, "打包文件数: 1") || !strings.Contains(s, "跳过文件数: 2") ||
		!strings.Contains(s, "跳过凭据文件数: 0\n") {
		t.Fatalf("unexpected backup summary:\n%s", s)
	}
	if lines := credentialListLines(s); len(lines) != 0 {
		t.Fatalf("non-regular files must not be listed as credentials: %v", lines)
	}
	var plan bytes.Buffer
	if err := planBackup(src, target, &plan); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan.String(), "跳过凭据文件数 0)") || strings.Contains(plan.String(), "跳过的凭据文件:") {
		t.Fatalf("unexpected plan:\n%s", plan.String())
	}
}

func TestCreateBackupZeroCredentialsPrintsCountOnly(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "cfg")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "f.txt"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(base, "out", "demo.tar.gz")
	var out bytes.Buffer
	if _, err := createBackupWithPath(src, target, &out); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	if !strings.Contains(s, "  跳过凭据文件数: 0\n") {
		t.Fatalf("missing zero credential count:\n%s", s)
	}
	if strings.Contains(s, "  跳过的凭据文件:") {
		t.Fatalf("must not print credential heading when count is zero:\n%s", s)
	}
}

func TestCreateBackupListsExcludedCredentialFilesSortedWithoutContent(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "cfg")
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	excluded := []string{".credentials.yaml", "AUTH.JSON", "sub/apitoken.txt", "tls.key"}
	for _, name := range excluded {
		p := filepath.Join(src, filepath.FromSlash(name))
		if err := os.WriteFile(p, []byte("TOP-SECRET-VALUE"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(base, "out", "demo.tar.gz")
	var out bytes.Buffer
	if _, err := createBackupWithPath(src, target, &out); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	if !strings.Contains(s, "  跳过凭据文件数: 4\n") {
		t.Fatalf("unexpected credential count:\n%s", s)
	}
	if strings.Contains(s, "TOP-SECRET-VALUE") {
		t.Fatalf("credential content leaked into output:\n%s", s)
	}
	want := []string{".credentials.yaml", "AUTH.JSON", "sub/apitoken.txt", "tls.key"}
	got := credentialListLines(s)
	if len(got) != len(want) {
		t.Fatalf("credential list = %v, want %v\n%s", got, want, s)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("credential list = %v, want %v", got, want)
		}
	}
	countIdx := strings.Index(s, "  跳过凭据文件数: 4\n")
	headingIdx := strings.Index(s, "  跳过的凭据文件:\n")
	if countIdx < 0 || headingIdx < countIdx {
		t.Fatalf("credential list must follow count line:\n%s", s)
	}
}

func TestCreateBackupCredentialListSortedWhenWalkOrderDiffers(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "cfg")
	if err := os.MkdirAll(filepath.Join(src, "a-token"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "a-token.txt"), []byte("TOP-SECRET-VALUE"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "a-token", "c.token"), []byte("TOP-SECRET-VALUE"), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(base, "out", "demo.tar.gz")
	var out bytes.Buffer
	got, err := createBackupWithPath(src, target, &out)
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Fatalf("backup path = %q, want empty", got)
	}
	s := out.String()
	if !strings.Contains(s, "  跳过凭据文件数: 2\n") {
		t.Fatalf("missing credential count:\n%s", s)
	}
	want := []string{"a-token.txt", "a-token/c.token"}
	lines := credentialListLines(s)
	if len(lines) != len(want) {
		t.Fatalf("credential list = %v, want %v\n%s", lines, want, s)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("credential list = %v, want %v", lines, want)
		}
	}
	if _, err := os.Stat(target); err == nil {
		t.Fatal("empty archive must not be created")
	}
}

func TestUninstallDryRunListsCredentialFilesWithoutCreatingArchive(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	cfgDir := filepath.Join(t.TempDir(), "cfg")
	if err := os.MkdirAll(filepath.Join(cfgDir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "notes.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"auth.json", "sub/tls.key"} {
		p := filepath.Join(cfgDir, filepath.FromSlash(name))
		if err := os.WriteFile(p, []byte("TOP-SECRET-VALUE"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	marker := filepath.Join(t.TempDir(), "ran")
	writeTestAgent(t, root, "demo", config.AgentFile{Update: "true", Check: "echo 1.0.0", Uninstall: "touch " + marker, ConfigDir: cfgDir}, true)
	out := captureStdout(t, func() {
		if code := runUninstall([]string{"--dry-run", "demo"}, false, false); code != 0 {
			t.Fatalf("exit = %d", code)
		}
	})
	if !strings.Contains(out, "备份计划: 将打包 1 个文件 ->") || !strings.Contains(out, "跳过凭据文件数 2)") {
		t.Fatalf("plan missing credential count:\n%s", out)
	}
	if strings.Contains(out, "TOP-SECRET-VALUE") {
		t.Fatalf("credential content leaked into plan:\n%s", out)
	}
	want := []string{"auth.json", "sub/tls.key"}
	got := credentialListLines(out)
	if len(got) != len(want) {
		t.Fatalf("plan credential list = %v, want %v\n%s", got, want, out)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("plan credential list = %v, want %v", got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "backups")); err == nil {
		t.Fatal("dry run must not create backups dir")
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("dry run executed uninstall command")
	}
}

func TestUninstallHelpDocumentsBackupPermissionsAndCredentials(t *testing.T) {
	help := uninstallUsageText()
	for _, want := range []string{
		"0600", "不保留原文件权限", "config.toml", "config.yaml", "config.json", "settings.json",
		"secret/credential/password/passwd/token", "列出被排除的凭据文件名", "不打印内容", "单独留存",
		"--dry-run 查看被排除的凭据文件列表", "自行复制留存",
	} {
		if !strings.Contains(help, want) {
			t.Fatalf("help missing %q:\n%s", want, help)
		}
	}
}
