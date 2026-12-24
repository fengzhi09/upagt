package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fengzhi09/upagt/internal/config"
	"github.com/fengzhi09/upagt/internal/manifest"
)

func loadAntigravityUpdate(t *testing.T) string {
	t.Helper()
	file, err := config.ReadAgentFile(filepath.Join("tpls", "antigravity.json"), "antigravity")
	if err != nil {
		t.Fatal(err)
	}
	return file.Update
}

func scriptPrefix(t *testing.T, script, marker string) string {
	t.Helper()
	idx := strings.Index(script, marker)
	if idx < 0 {
		t.Fatalf("script missing marker %q", marker)
	}
	return script[:idx+len(marker)]
}

func writeStub(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func runShell(t *testing.T, script, path, home string) (int, string, string) {
	t.Helper()
	cmd := exec.Command("sh", "-c", script)
	cmd.Env = []string{"PATH=" + path + ":" + os.Getenv("PATH"), "HOME=" + home}
	var out, errOut bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	err := cmd.Run()
	if err == nil {
		return 0, out.String(), errOut.String()
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode(), out.String(), errOut.String()
	}
	t.Fatalf("run shell: %v", err)
	return 0, "", ""
}

func TestAntigravityTplScriptShapeAndNote(t *testing.T) {
	file, err := config.ReadAgentFile(filepath.Join("tpls", "antigravity.json"), "antigravity")
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"-printf", "rm -rf /opt/Antigravity", "/linux-arm/Antigravity"} {
		if strings.Contains(file.Update, forbidden) {
			t.Errorf("update must not contain %q", forbidden)
		}
	}
	for _, want := range []string{
		"uname -m",
		"linux-x64",
		"linux-arm",
		`find "$t/unpack" -maxdepth 2 -type f -name antigravity | head -n 1`,
		`s=$(dirname "$b")`,
		`[ -x "$b" ]`,
		`case "$install_dir" in`,
		`sudo rm -rf "$install_dir"`,
	} {
		if !strings.Contains(file.Update, want) {
			t.Errorf("update missing %q", want)
		}
	}
	for _, want := range []string{"只适用于 Linux", "macOS 与 Windows", "sudo", "没有官方校验和", "不校验完整性"} {
		if !strings.Contains(file.Note, want) {
			t.Errorf("note missing %q: %s", want, file.Note)
		}
	}
}

func TestAntigravityTplArchAndURLResolution(t *testing.T) {
	update := loadAntigravityUpdate(t)
	resolved := scriptPrefix(t, update, ": upagt:resolved")
	urlPrefix := scriptPrefix(t, update, ": upagt:url")

	cases := []struct {
		uname string
		pkg   string
	}{
		{"x86_64", "linux-x64"},
		{"amd64", "linux-x64"},
		{"aarch64", "linux-arm"},
		{"arm64", "linux-arm"},
	}
	for _, c := range cases {
		stub := t.TempDir()
		writeStub(t, stub, "uname", "printf '%s\\n' '"+c.uname+"'")
		script := resolved + "\nprintf 'PKG=%s\\n' \"$pkg\""
		code, out, errOut := runShell(t, script, stub, t.TempDir())
		if code != 0 || !strings.Contains(out, "PKG="+c.pkg) {
			t.Errorf("uname=%s: code=%d out=%q err=%q", c.uname, code, out, errOut)
		}
	}

	stub := t.TempDir()
	writeStub(t, stub, "uname", "printf '%s\\n' riscv64")
	marker := filepath.Join(t.TempDir(), "curl-called")
	writeStub(t, stub, "curl", "touch '"+marker+"'; exit 0")
	code, _, errOut := runShell(t, urlPrefix+"\nprintf 'URL=%s\\n' \"$u\"", stub, t.TempDir())
	if code == 0 || !strings.Contains(errOut, "不支持的架构") || !strings.Contains(errOut, "riscv64") {
		t.Fatalf("riscv64 should fail with reason: code=%d stderr=%q", code, errOut)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("riscv64 must not reach curl")
	}

	for _, c := range cases {
		stub := t.TempDir()
		writeStub(t, stub, "uname", "printf '%s\\n' '"+c.uname+"'")
		writeStub(t, stub, "curl", "cat <<'EOF'\nhttps://storage.googleapis.com/antigravity-public/antigravity-hub/2.35.0-123456/linux-x64/Antigravity.tar.gz\nhttps://storage.googleapis.com/antigravity-public/antigravity-hub/2.35.0-123456/linux-arm/Antigravity.tar.gz\nEOF")
		script := urlPrefix + "\nprintf 'URL=%s\\n' \"$u\""
		code, out, errOut := runShell(t, script, stub, t.TempDir())
		want := "URL=https://storage.googleapis.com/antigravity-public/antigravity-hub/2.35.0-123456/" + c.pkg + "/Antigravity.tar.gz"
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("uname=%s: code=%d out=%q err=%q, want %q", c.uname, code, out, errOut, want)
		}
	}
}

func TestAntigravityTplInstallDirResolutionAndSafety(t *testing.T) {
	update := loadAntigravityUpdate(t)
	resolved := scriptPrefix(t, update, ": upagt:resolved")
	script := resolved + "\nprintf 'DIR=%s\\n' \"$install_dir\""

	t.Run("symlink target directory", func(t *testing.T) {
		home := t.TempDir()
		installDir := filepath.Join(home, "custominstall", "bin")
		if err := os.MkdirAll(installDir, 0o755); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(installDir, "antigravity")
		writeFile(t, target, "elf")
		if err := os.MkdirAll(filepath.Join(home, ".local", "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(home, ".local", "bin", "antigravity")); err != nil {
			t.Fatal(err)
		}
		stub := t.TempDir()
		writeStub(t, stub, "uname", "printf '%s\\n' x86_64")
		code, out, errOut := runShell(t, script, stub, home)
		wantDir, err := filepath.EvalSymlinks(installDir)
		if err != nil {
			t.Fatal(err)
		}
		if code != 0 || !strings.Contains(out, "DIR="+wantDir+"\n") {
			t.Fatalf("code=%d out=%q err=%q, want dir %s", code, out, errOut, wantDir)
		}
	})

	t.Run("fallback install dir", func(t *testing.T) {
		stub := t.TempDir()
		writeStub(t, stub, "uname", "printf '%s\\n' x86_64")
		code, out, errOut := runShell(t, script, stub, t.TempDir())
		if code != 0 || !strings.Contains(out, "DIR=/opt/Antigravity\n") {
			t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
		}
	})

	unsafe := []struct {
		name     string
		readlink string
		emptyDir bool
	}{
		{"root", "/", false},
		{"usr", "/usr/antigravity", false},
		{"opt", "/opt/Antigravity-old", false},
		{"home", "__HOME__/x", false},
		{"empty", "/tmp/somewhere/antigravity", true},
	}
	for _, c := range unsafe {
		t.Run("reject "+c.name, func(t *testing.T) {
			home := t.TempDir()
			target := filepath.Join(home, "real-antigravity")
			writeFile(t, target, "elf")
			if err := os.MkdirAll(filepath.Join(home, ".local", "bin"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(home, ".local", "bin", "antigravity")); err != nil {
				t.Fatal(err)
			}
			sentinel := filepath.Join(home, "keep-me")
			writeFile(t, sentinel, "keep")
			marker := filepath.Join(t.TempDir(), "deleted")
			stub := t.TempDir()
			writeStub(t, stub, "uname", "printf '%s\\n' x86_64")
			linkOut := strings.ReplaceAll(c.readlink, "__HOME__", home)
			writeStub(t, stub, "readlink", "printf '%s\\n' '"+linkOut+"'")
			if c.emptyDir {
				writeStub(t, stub, "dirname", "printf '\\n'")
			}
			writeStub(t, stub, "rm", "touch '"+marker+"'; exit 1")
			writeStub(t, stub, "sudo", "touch '"+marker+"'; exit 1")
			code, out, errOut := runShell(t, script, stub, home)
			if code == 0 {
				t.Fatalf("unsafe dir should fail: out=%q err=%q", out, errOut)
			}
			if !strings.Contains(errOut, "安装目录不安全") {
				t.Errorf("stderr missing reason: %q", errOut)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatal("rm or sudo was invoked")
			}
			if _, err := os.Stat(sentinel); err != nil {
				t.Fatalf("sentinel removed: %v", err)
			}
		})
	}
}

func TestEmbeddedManifestTemplateOnlyEntriesAndMerge(t *testing.T) {
	base, err := manifest.Parse(embeddedAgents)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := base.Agents["agy"]; !ok {
		t.Fatal("agents.json missing agy")
	}
	ant := base.Agents["antigravity"]
	if strings.Join(ant.Platforms, ",") != "linux/amd64,linux/arm64" {
		t.Fatalf("antigravity platforms = %v", ant.Platforms)
	}
	if ok, _ := base.Supports("antigravity", "darwin/arm64"); ok {
		t.Fatal("antigravity must not support darwin/arm64")
	}
	if ok, _ := base.Supports("antigravity", "linux/arm64"); !ok {
		t.Fatal("antigravity must support linux/arm64")
	}
	remote, err := manifest.Parse([]byte(`{"agents":{"codex":{"version":"9.9.9"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	merged := manifest.Merge(base, remote)
	for _, name := range []string{"agy", "antigravity"} {
		if _, ok := merged.Agents[name]; !ok {
			t.Errorf("merge dropped %s when remote manifest omits it", name)
		}
	}
	if merged.Agents["codex"].Version != "9.9.9" {
		t.Fatal("remote override should still apply")
	}
}
