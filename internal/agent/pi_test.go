package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fengzhi09/upagt/internal/manifest"
)

func TestPiIsRegistered(t *testing.T) {
	a, ok := Lookup("pi")
	if !ok {
		t.Fatal("注册表里应有 pi")
	}
	if a.Desc == "" {
		t.Fatal("pi 缺少描述")
	}
}

func TestPiLatestUsesManifestVersion(t *testing.T) {
	m := &manifest.Manifest{Agents: map[string]manifest.Entry{
		"pi": {Version: "9.9.9"},
	}}
	a, _ := Lookup("pi")
	v, err := a.Latest(context.Background(), Opts{Manifest: m})
	if err != nil || v != "9.9.9" {
		t.Fatalf("Latest = %q, %v,应返回清单里的 9.9.9", v, err)
	}
}

func evalTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return real
	}
	return dir
}

func writeTestFile(t *testing.T, path, content string, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
}

func symlinkTestFile(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func assertNoUpagtTemp(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".upagt-") {
			t.Fatalf("前缀目录 %s 不应残留临时条目 %q", dir, e.Name())
		}
	}
}

func writePiManagedMarker(t *testing.T, markerPath, entryPath string) {
	t.Helper()
	data, err := json.Marshal(struct {
		Entrypoint struct {
			Path string `json:"path"`
		} `json:"entrypoint"`
	}{
		Entrypoint: struct {
			Path string `json:"path"`
		}{Path: entryPath},
	})
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, markerPath, string(data)+"\n", 0o644)
}

func makePiManaged(t *testing.T) (exe, binDir string) {
	t.Helper()
	root := evalTempDir(t)
	binDir = filepath.Join(root, "bin")
	exe = filepath.Join(binDir, "pi")
	writeTestFile(t, exe, "#!/bin/sh\nexit 0\n", 0o755)
	writePiManagedMarker(t, filepath.Join(root, "install", "managed-install.json"), exe)
	return exe, binDir
}

func makePiNPMGlobalAt(t *testing.T, entrySubdir string) (exe, entryDir, prefix string) {
	t.Helper()
	prefix = evalTempDir(t)
	target := filepath.Join(prefix, "lib", "node_modules", "@earendil-works", "pi-coding-agent", "dist", "bundle", "cli.js")
	writeTestFile(t, target, "#!/usr/bin/env node\n", 0o755)
	entryDir = filepath.Join(prefix, entrySubdir)
	exe = filepath.Join(entryDir, "pi")
	symlinkTestFile(t, target, exe)
	return exe, entryDir, prefix
}

func makePiNPMLocal(t *testing.T) (exe, prefix string) {
	t.Helper()
	prefix = evalTempDir(t)
	target := filepath.Join(prefix, "node_modules", "@earendil-works", "pi-coding-agent", "dist", "bundle", "cli.js")
	writeTestFile(t, target, "#!/usr/bin/env node\n", 0o755)
	exe = filepath.Join(prefix, "node_modules", ".bin", "pi")
	symlinkTestFile(t, target, exe)
	return exe, prefix
}

func TestPiInstallFor(t *testing.T) {
	t.Run("absent", func(t *testing.T) {
		got := piInstallFor("", "linux")
		if got.Kind != piAbsent || got.Prefix != "" || got.Global {
			t.Fatalf("piInstallFor(\"\", \"linux\") = %+v, want absent", got)
		}
	})

	t.Run("managed", func(t *testing.T) {
		exe, _ := makePiManaged(t)
		got := piInstallFor(exe, "linux")
		if got.Kind != piManaged || got.Entry != exe || got.Prefix != "" || got.Global {
			t.Fatalf("piInstallFor(%q, linux) = %+v, want managed with Entry %q, empty Prefix and Global=false", exe, got, exe)
		}
	})

	t.Run("managed via extra symlink", func(t *testing.T) {
		target, _ := makePiManaged(t)
		otherDir := evalTempDir(t)
		exe := filepath.Join(otherDir, "pi")
		symlinkTestFile(t, target, exe)

		got := piInstallFor(exe, "linux")
		if got.Kind != piManaged || got.Entry != target || got.Prefix != "" || got.Global {
			t.Fatalf("piInstallFor(%q, linux) = %+v, want managed with Entry %q, empty Prefix and Global=false", exe, got, target)
		}
	})

	t.Run("managed release bin", func(t *testing.T) {
		root := evalTempDir(t)
		entry := filepath.Join(root, "bin", "pi")
		writeTestFile(t, entry, "#!/bin/sh\nexit 0\n", 0o755)
		writePiManagedMarker(t, filepath.Join(root, "install", "managed-install.json"), entry)
		exe := filepath.Join(root, "install", "releases", "1.10.0", "node_modules", ".bin", "pi")
		writeTestFile(t, exe, "#!/bin/sh\nexit 0\n", 0o755)

		got := piInstallFor(exe, "linux")
		if got.Kind != piManaged || got.Entry != entry || got.Prefix != "" || got.Global {
			t.Fatalf("piInstallFor(%q, linux) = %+v, want managed with Entry %q, empty Prefix and Global=false", exe, got, entry)
		}
	})

	t.Run("managed symlink to deep release cli.js", func(t *testing.T) {
		root := evalTempDir(t)
		entry := filepath.Join(root, "bin", "pi")
		writeTestFile(t, entry, "#!/bin/sh\nexit 0\n", 0o755)
		writePiManagedMarker(t, filepath.Join(root, "install", "managed-install.json"), entry)
		cliJS := filepath.Join(root, "install", "releases", "1.10.0", "node_modules", "@earendil-works", "pi-coding-agent", "dist", "bundle", "cli.js")
		writeTestFile(t, cliJS, "#!/usr/bin/env node\n", 0o755)
		otherDir := evalTempDir(t)
		exe := filepath.Join(otherDir, "pi")
		symlinkTestFile(t, cliJS, exe)

		got := piInstallFor(exe, "linux")
		if got.Kind != piManaged || got.Entry != entry || got.Prefix != "" || got.Global {
			t.Fatalf("piInstallFor(%q, linux) = %+v, want managed with Entry %q, empty Prefix and Global=false", exe, got, entry)
		}
	})

	t.Run("unrelated ancestor managed marker", func(t *testing.T) {
		root := evalTempDir(t)
		otherEntry := filepath.Join(root, "bin", "other-pi")
		writeTestFile(t, otherEntry, "#!/bin/sh\nexit 0\n", 0o755)
		writePiManagedMarker(t, filepath.Join(root, "install", "managed-install.json"), otherEntry)
		exe := filepath.Join(root, "tools", "bin", "pi")
		writeTestFile(t, exe, "#!/bin/sh\nexit 0\n", 0o755)

		got := piInstallFor(exe, "linux")
		if got.Kind == piManaged {
			t.Fatalf("piInstallFor(%q, linux) = %+v, must not be managed for unrelated ancestor marker", exe, got)
		}
		if got.Kind != piOther || got.Entry != exe || got.Prefix != "" || got.Global {
			t.Fatalf("piInstallFor(%q, linux) = %+v, want other with Entry %q", exe, got, exe)
		}
	})

	t.Run("posix global in bin", func(t *testing.T) {
		exe, _, prefix := makePiNPMGlobalAt(t, "bin")
		got := piInstallFor(exe, "linux")
		if got.Kind != piNPM || got.Prefix != prefix || !got.Global {
			t.Fatalf("piInstallFor(%q, linux) = %+v, want npm with Prefix %q and Global=true", exe, got, prefix)
		}
	})

	t.Run("posix global in tools", func(t *testing.T) {
		exe, _, prefix := makePiNPMGlobalAt(t, "tools")
		got := piInstallFor(exe, "linux")
		if got.Kind != piNPM || got.Prefix != prefix || !got.Global {
			t.Fatalf("piInstallFor(%q, linux) = %+v, want npm with Prefix %q and Global=true", exe, got, prefix)
		}
	})

	t.Run("self symlink to global prefix", func(t *testing.T) {
		home := evalTempDir(t)
		sysPrefix := evalTempDir(t)
		target := filepath.Join(sysPrefix, "lib", "node_modules", "@earendil-works", "pi-coding-agent", "dist", "bundle", "cli.js")
		writeTestFile(t, target, "#!/usr/bin/env node\n", 0o755)
		exe := filepath.Join(home, "bin", "pi")
		symlinkTestFile(t, target, exe)

		got := piInstallFor(exe, "linux")
		if got.Kind != piNPM || got.Prefix != sysPrefix || !got.Global {
			t.Fatalf("piInstallFor(%q, linux) = %+v, want npm with Prefix %q and Global=true", exe, got, sysPrefix)
		}
	})

	t.Run("local prefix", func(t *testing.T) {
		exe, prefix := makePiNPMLocal(t)
		got := piInstallFor(exe, "linux")
		if got.Kind != piNPM || got.Prefix != prefix || got.Global {
			t.Fatalf("piInstallFor(%q, linux) = %+v, want npm with Prefix %q and Global=false", exe, got, prefix)
		}
	})

	t.Run("windows global", func(t *testing.T) {
		prefix := evalTempDir(t)
		target := filepath.Join(prefix, "node_modules", "@earendil-works", "pi-coding-agent", "dist", "bundle", "cli.js")
		writeTestFile(t, target, "#!/usr/bin/env node\n", 0o755)
		exe := filepath.Join(prefix, "pi.cmd")
		symlinkTestFile(t, target, exe)

		got := piInstallFor(exe, "windows")
		if got.Kind != piNPM || got.Prefix != prefix || !got.Global {
			t.Fatalf("piInstallFor(%q, windows) = %+v, want npm with Prefix %q and Global=true", exe, got, prefix)
		}
	})

	t.Run("windows global cmd shim", func(t *testing.T) {
		prefix := evalTempDir(t)
		writeTestFile(t, filepath.Join(prefix, "node_modules", "@earendil-works", "pi-coding-agent", "dist", "bundle", "cli.js"), "#!/usr/bin/env node\n", 0o755)
		exe := filepath.Join(prefix, "pi.cmd")
		writeTestFile(t, exe, "@echo off\r\n", 0o644)

		got := piInstallFor(exe, "windows")
		if got.Kind != piNPM || got.Prefix != prefix || !got.Global {
			t.Fatalf("piInstallFor(%q, windows) = %+v, want npm with Prefix %q and Global=true", exe, got, prefix)
		}
	})

	t.Run("windows cmd shim layout on linux", func(t *testing.T) {
		prefix := evalTempDir(t)
		writeTestFile(t, filepath.Join(prefix, "node_modules", "@earendil-works", "pi-coding-agent", "dist", "bundle", "cli.js"), "#!/usr/bin/env node\n", 0o755)
		exe := filepath.Join(prefix, "pi.cmd")
		writeTestFile(t, exe, "@echo off\r\n", 0o644)

		got := piInstallFor(exe, "linux")
		if got.Kind != piOther || got.Prefix != "" || got.Global {
			t.Fatalf("piInstallFor(%q, linux) = %+v, want other", exe, got)
		}
	})

	t.Run("posix sibling node_modules", func(t *testing.T) {
		prefix := evalTempDir(t)
		target := filepath.Join(prefix, "node_modules", "@earendil-works", "pi-coding-agent", "dist", "bundle", "cli.js")
		writeTestFile(t, target, "#!/usr/bin/env node\n", 0o755)

		linkExe := filepath.Join(prefix, "pi")
		symlinkTestFile(t, target, linkExe)
		if got := piInstallFor(linkExe, "linux"); got.Kind != piOther || got.Prefix != "" || got.Global {
			t.Fatalf("piInstallFor(%q, linux) = %+v, want other", linkExe, got)
		}

		plainPrefix := evalTempDir(t)
		writeTestFile(t, filepath.Join(plainPrefix, "node_modules", "@earendil-works", "pi-coding-agent", "dist", "bundle", "cli.js"), "#!/usr/bin/env node\n", 0o755)
		plainExe := filepath.Join(plainPrefix, "pi")
		writeTestFile(t, plainExe, "#!/bin/sh\nexit 0\n", 0o755)
		if got := piInstallFor(plainExe, "linux"); got.Kind != piOther || got.Prefix != "" || got.Global {
			t.Fatalf("piInstallFor(%q, linux) = %+v, want other", plainExe, got)
		}
	})

	t.Run("other package with same binary name", func(t *testing.T) {
		prefix := evalTempDir(t)
		target := filepath.Join(prefix, "lib", "node_modules", "@mariozechner", "pi-coding-agent", "dist", "cli.js")
		writeTestFile(t, target, "#!/usr/bin/env node\n", 0o755)
		exe := filepath.Join(prefix, "bin", "pi")
		symlinkTestFile(t, target, exe)

		got := piInstallFor(exe, "linux")
		if got.Kind != piOther || got.Prefix != "" || got.Global {
			t.Fatalf("piInstallFor(%q, linux) = %+v, want other", exe, got)
		}
	})

	t.Run("plain executable", func(t *testing.T) {
		dir := evalTempDir(t)
		exe := filepath.Join(dir, "pi")
		writeTestFile(t, exe, "#!/bin/sh\nexit 0\n", 0o755)
		got := piInstallFor(exe, "linux")
		if got.Kind != piOther || got.Prefix != "" || got.Global {
			t.Fatalf("piInstallFor(%q, linux) = %+v, want other", exe, got)
		}
	})

	t.Run("bin without node_modules", func(t *testing.T) {
		root := evalTempDir(t)
		exe := filepath.Join(root, "bin", "pi")
		writeTestFile(t, exe, "#!/bin/sh\nexit 0\n", 0o755)
		got := piInstallFor(exe, "linux")
		if got.Kind != piOther || got.Prefix != "" || got.Global {
			t.Fatalf("piInstallFor(%q, linux) = %+v, want other", exe, got)
		}
	})
}

func TestPiNpmArgs(t *testing.T) {
	wantGlobalWithPrefix := []string{"install", "-g", "--prefix", "/opt/node", "@earendil-works/pi-coding-agent@latest"}
	if got := piNpmArgs("/opt/node", true); !slices.Equal(got, wantGlobalWithPrefix) {
		t.Fatalf("piNpmArgs(/opt/node, true) = %q, want %q", got, wantGlobalWithPrefix)
	}

	wantGlobalNoPrefix := []string{"install", "-g", "@earendil-works/pi-coding-agent@latest"}
	if got := piNpmArgs("", true); !slices.Equal(got, wantGlobalNoPrefix) {
		t.Fatalf("piNpmArgs(\"\", true) = %q, want %q", got, wantGlobalNoPrefix)
	}

	wantLocalWithPrefix := []string{"install", "--prefix", "/opt/node", "@earendil-works/pi-coding-agent@latest"}
	if got := piNpmArgs("/opt/node", false); !slices.Equal(got, wantLocalWithPrefix) {
		t.Fatalf("piNpmArgs(/opt/node, false) = %q, want %q", got, wantLocalWithPrefix)
	}

	wantLocalNoPrefix := []string{"install", "@earendil-works/pi-coding-agent@latest"}
	if got := piNpmArgs("", false); !slices.Equal(got, wantLocalNoPrefix) {
		t.Fatalf("piNpmArgs(\"\", false) = %q, want %q", got, wantLocalNoPrefix)
	}
}

func TestPiPrefixWritable(t *testing.T) {
	if piPrefixWritable("") {
		t.Fatal("空前缀不应判为可写")
	}
	if !piPrefixWritable(t.TempDir()) {
		t.Fatal("临时目录应判为可写")
	}
	if piPrefixWritable(filepath.Join(t.TempDir(), "missing")) {
		t.Fatal("不存在的目录不应判为可写")
	}
}

func TestPiCurrent(t *testing.T) {
	a, _ := Lookup("pi")

	t.Run("managed outside PATH", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Windows 无法直接执行 #!/bin/sh 入口脚本")
		}
		emptyPath := t.TempDir()
		home := evalTempDir(t)
		t.Setenv("PATH", emptyPath)
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		t.Setenv("PI_MANAGED_INSTALL_ROOT", "")
		t.Setenv("PI_CODING_AGENT_DIR", "")

		entry := filepath.Join(home, ".pi", "agent", "bin", "pi")
		writeTestFile(t, entry, "#!/bin/sh\necho 1.10.0\n", 0o755)
		writePiManagedMarker(t, filepath.Join(home, ".pi", "agent", "install", "managed-install.json"), entry)

		v, err := a.Current(context.Background())
		if errors.Is(err, ErrNotInstalled) {
			t.Fatalf("HOME 下存在托管安装时不应返回 ErrNotInstalled: %v", err)
		}
		if err != nil || v != "1.10.0" {
			t.Fatalf("Current = %q, %v, want \"1.10.0\", nil", v, err)
		}
	})

	t.Run("absent", func(t *testing.T) {
		empty := t.TempDir()
		t.Setenv("PATH", empty)
		t.Setenv("HOME", empty)
		t.Setenv("USERPROFILE", empty)
		t.Setenv("PI_MANAGED_INSTALL_ROOT", "")
		t.Setenv("PI_CODING_AGENT_DIR", "")

		v, err := a.Current(context.Background())
		if !errors.Is(err, ErrNotInstalled) || v != "" {
			t.Fatalf("Current = %q, %v, want \"\", ErrNotInstalled", v, err)
		}
	})
}

func TestPiUpgradeDryRun(t *testing.T) {
	a, _ := Lookup("pi")

	t.Run("managed", func(t *testing.T) {
		exe, binDir := makePiManaged(t)
		t.Setenv("PATH", binDir)
		var buf bytes.Buffer
		if err := a.Upgrade(context.Background(), Opts{DryRun: true, Out: &buf}); err != nil {
			t.Fatal(err)
		}
		out := buf.String()
		if !strings.Contains(out, exe+" update") || !strings.Contains(out, "pi update") {
			t.Fatalf("托管安装应运行 %s update:%s", exe, out)
		}
		if strings.Contains(out, "提示:") {
			t.Fatalf("托管安装不应输出提示:%s", out)
		}
	})

	t.Run("managed release bin", func(t *testing.T) {
		root := evalTempDir(t)
		entry := filepath.Join(root, "bin", "pi")
		writeTestFile(t, entry, "#!/bin/sh\nexit 0\n", 0o755)
		writePiManagedMarker(t, filepath.Join(root, "install", "managed-install.json"), entry)
		exe := filepath.Join(root, "install", "releases", "1.10.0", "node_modules", ".bin", "pi")
		writeTestFile(t, exe, "#!/bin/sh\nexit 0\n", 0o755)

		t.Setenv("PATH", filepath.Dir(exe))
		var buf bytes.Buffer
		if err := a.Upgrade(context.Background(), Opts{DryRun: true, Out: &buf}); err != nil {
			t.Fatal(err)
		}
		out := buf.String()
		if !strings.Contains(out, entry+" update") {
			t.Fatalf("从 release .bin 启动时应运行标记入口 %s update:%s", entry, out)
		}
		if strings.Contains(out, exe+" update") {
			t.Fatalf("从 release .bin 启动时不应运行 release 内部入口 %s update:%s", exe, out)
		}
		if strings.Contains(out, "提示:") {
			t.Fatalf("托管安装不应输出提示:%s", out)
		}
	})

	t.Run("npm global", func(t *testing.T) {
		_, binDir, prefix := makePiNPMGlobalAt(t, "bin")
		past := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
		if err := os.Chtimes(prefix, past, past); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", binDir)
		var buf bytes.Buffer
		if err := a.Upgrade(context.Background(), Opts{DryRun: true, Out: &buf}); err != nil {
			t.Fatal(err)
		}
		out := buf.String()
		if !strings.Contains(out, "npm install -g --prefix") {
			t.Fatalf("全局 npm 安装应运行 npm install -g --prefix:%s", out)
		}
		if !strings.Contains(out, "--prefix "+prefix) {
			t.Fatalf("全局 npm 安装应携带前缀 %s:%s", prefix, out)
		}
		if !strings.Contains(out, piPkg+"@latest") {
			t.Fatalf("全局 npm 安装应包含包名:%s", out)
		}
		if runtime.GOOS != "windows" {
			hint := "提示:前缀不可写时会改用 sudo。"
			hintIdx := strings.Index(out, hint)
			cmdIdx := strings.Index(out, "npm install -g --prefix")
			if hintIdx < 0 || cmdIdx < hintIdx {
				t.Fatalf("DryRun 应先打印 sudo 提示再输出 npm 命令:%s", out)
			}
			if strings.Contains(out, "sudo npm") {
				t.Fatalf("DryRun 不应调用 piPrefixWritable 切换为 sudo npm:%s", out)
			}
		}
		assertNoUpagtTemp(t, prefix)
		info, err := os.Stat(prefix)
		if err != nil {
			t.Fatal(err)
		}
		if !info.ModTime().Equal(past) {
			t.Fatalf("DryRun 不应写入前缀目录 %s: mtime changed from %v to %v", prefix, past, info.ModTime())
		}
	})

	t.Run("npm local prefix", func(t *testing.T) {
		exe, prefix := makePiNPMLocal(t)
		past := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
		if err := os.Chtimes(prefix, past, past); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", filepath.Dir(exe))
		var buf bytes.Buffer
		if err := a.Upgrade(context.Background(), Opts{DryRun: true, Out: &buf}); err != nil {
			t.Fatal(err)
		}
		out := buf.String()
		if !strings.Contains(out, "npm install --prefix") {
			t.Fatalf("npm 本地前缀安装应运行 npm install --prefix:%s", out)
		}
		if strings.Contains(out, "-g") {
			t.Fatalf("npm 本地前缀安装不应携带 -g:%s", out)
		}
		if !strings.Contains(out, "--prefix "+prefix) {
			t.Fatalf("npm 本地前缀安装应携带前缀 %s:%s", prefix, out)
		}
		if !strings.Contains(out, piPkg+"@latest") {
			t.Fatalf("npm 本地前缀安装应包含包名:%s", out)
		}
		if strings.Contains(out, "提示:前缀不可写时会改用 sudo。") {
			t.Fatalf("本地前缀 DryRun 不应打印 sudo 提示:%s", out)
		}
		if strings.Contains(out, "sudo npm") {
			t.Fatalf("DryRun 不应调用 piPrefixWritable 切换为 sudo npm:%s", out)
		}
		assertNoUpagtTemp(t, prefix)
		info, err := os.Stat(prefix)
		if err != nil {
			t.Fatal(err)
		}
		if !info.ModTime().Equal(past) {
			t.Fatalf("DryRun 不应写入前缀目录 %s: mtime changed from %v to %v", prefix, past, info.ModTime())
		}
	})

	t.Run("absent", func(t *testing.T) {
		empty := t.TempDir()
		t.Setenv("PATH", empty)
		t.Setenv("HOME", empty)
		t.Setenv("USERPROFILE", empty)
		t.Setenv("PI_MANAGED_INSTALL_ROOT", "")
		t.Setenv("PI_CODING_AGENT_DIR", "")
		var buf bytes.Buffer
		if err := a.Upgrade(context.Background(), Opts{DryRun: true, Out: &buf}); err != nil {
			t.Fatal(err)
		}
		want := "install.sh"
		if runtime.GOOS == "windows" {
			want = "install.ps1"
		}
		if !strings.Contains(buf.String(), want) {
			t.Fatalf("未安装时应运行官方安装脚本:%s", buf.String())
		}
	})

	t.Run("other", func(t *testing.T) {
		dir := evalTempDir(t)
		exe := filepath.Join(dir, "pi")
		writeTestFile(t, exe, "#!/bin/sh\nexit 0\n", 0o755)
		t.Setenv("PATH", dir)
		var buf bytes.Buffer
		if err := a.Upgrade(context.Background(), Opts{DryRun: true, Out: &buf}); err != nil {
			t.Fatal(err)
		}
		out := buf.String()
		hint := "提示:这个 pi 不是官方托管安装也不是 npm 安装,pi update 可能无法自更新。"
		hintIdx := strings.Index(out, hint)
		if hintIdx < 0 {
			t.Fatalf("其它安装应先打印提示:%s", out)
		}
		afterHint := out[hintIdx+len(hint):]
		if !strings.Contains(afterHint, exe+" update") || !strings.Contains(afterHint, "pi update") {
			t.Fatalf("其它安装提示后应运行 %s update:%s", exe, out)
		}
	})
}

func TestPiUpgradeReadOnlyPrefix(t *testing.T) {
	a, _ := Lookup("pi")

	t.Run("local prefix readonly refuses sudo", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root 下权限位不生效")
		}
		if runtime.GOOS == "windows" {
			t.Skip("Windows 无 POSIX 目录权限位与 sudo 分支")
		}
		exe, prefix := makePiNPMLocal(t)
		if err := os.Chmod(prefix, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(prefix, 0o755) })
		t.Setenv("PATH", filepath.Dir(exe))

		var buf bytes.Buffer
		err := a.Upgrade(context.Background(), Opts{Out: &buf})
		if err == nil {
			t.Fatalf("本地前缀不可写时应返回错误,输出:%s", buf.String())
		}
		if errors.Is(err, exec.ErrNotFound) {
			t.Fatalf("本地前缀不可写应在调用外部命令前直接报错,实际错误:%v", err)
		}
		wantErr := "前缀 " + prefix + " 不可写,upagt 不会用 sudo 往本地目录里安装;请自行修正权限或改用官方安装脚本"
		if err.Error() != wantErr {
			t.Fatalf("错误信息 = %q, want %q", err.Error(), wantErr)
		}
		if strings.Contains(buf.String(), "sudo") {
			t.Fatalf("本地前缀不可写时输出不应包含 sudo:%s", buf.String())
		}
	})

	t.Run("global prefix readonly uses sudo", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root 下权限位不生效")
		}
		if runtime.GOOS == "windows" {
			t.Skip("Windows 无 POSIX 目录权限位与 sudo 分支")
		}
		_, binDir, prefix := makePiNPMGlobalAt(t, "bin")
		if err := os.Chmod(prefix, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(prefix, 0o755) })
		t.Setenv("PATH", binDir)

		var buf bytes.Buffer
		err := a.Upgrade(context.Background(), Opts{Out: &buf})
		if !errors.Is(err, exec.ErrNotFound) {
			t.Fatalf("受限 PATH 下尝试调用 sudo 应返回 ErrNotFound,实际 err=%v,输出:%s", err, buf.String())
		}
		out := buf.String()
		if !strings.Contains(out, "sudo npm install -g --prefix") {
			t.Fatalf("全局前缀不可写时应使用 sudo npm install -g --prefix:%s", out)
		}
		if !strings.Contains(out, "--prefix "+prefix) {
			t.Fatalf("全局前缀不可写时应携带前缀 %s:%s", prefix, out)
		}
		if !strings.Contains(out, piPkg+"@latest") {
			t.Fatalf("全局前缀不可写时应包含包名:%s", out)
		}
	})
}
