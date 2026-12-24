package agent

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fengzhi09/upagt/internal/manifest"
)

func writeKimiTestFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func stubKimiBinary(t *testing.T, version string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "kimi")
	writeKimiTestFile(t, path, "#!/bin/sh\necho '"+version+"'\n", 0o755)
	t.Setenv("PATH", dir)
}

func stubKimiLatestURL(t *testing.T, url string) {
	t.Helper()
	old := kimiDesktopCLILatestURL
	kimiDesktopCLILatestURL = url
	t.Cleanup(func() { kimiDesktopCLILatestURL = old })
}

func stubKimiLatestServer(t *testing.T, status int, body string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	stubKimiLatestURL(t, srv.URL)
}

func stubKimiUpgrade(t *testing.T, fn func(context.Context, Opts) error) *int {
	t.Helper()
	old := kimiCLIUpgrade
	called := 0
	kimiCLIUpgrade = func(ctx context.Context, o Opts) error {
		called++
		if fn != nil {
			return fn(ctx, o)
		}
		return nil
	}
	t.Cleanup(func() { kimiCLIUpgrade = old })
	return &called
}

func TestKimiDesktopShell(t *testing.T) {
	if !kimiDesktopShell("linux", "arm64") {
		t.Fatal("linux/arm64 应走套壳分支")
	}
	for _, p := range [][2]string{{"linux", "amd64"}, {"darwin", "arm64"}, {"darwin", "amd64"}, {"windows", "arm64"}, {"windows", "amd64"}} {
		if kimiDesktopShell(p[0], p[1]) {
			t.Errorf("%s/%s 不应走套壳分支", p[0], p[1])
		}
	}
	if got := kimiDesktopRunningPattern("linux", "amd64"); got != "/opt/Kimi Code" {
		t.Errorf("linux/amd64 pattern = %q", got)
	}
	if got := kimiDesktopRunningPattern("linux", "arm64"); got != "" {
		t.Errorf("linux/arm64 pattern = %q,应为空", got)
	}
}

func TestKimiDesktopShellCurrent(t *testing.T) {
	ctx := context.Background()
	swapPlatform(t, "linux", "arm64")

	t.Run("files missing", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		stubKimiBinary(t, "2.11.0")
		if _, err := kimiDesktopAgent.Current(ctx); !errors.Is(err, ErrNotInstalled) {
			t.Fatalf("文件缺失应返回 ErrNotInstalled,实际 %v", err)
		}
	})

	t.Run("script only", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		stubKimiBinary(t, "2.11.0")
		writeKimiTestFile(t, filepath.Join(home, ".local", "bin", "kimi-code-app.sh"), "x", 0o755)
		if _, err := kimiDesktopAgent.Current(ctx); !errors.Is(err, ErrNotInstalled) {
			t.Fatalf("缺 desktop 应返回 ErrNotInstalled,实际 %v", err)
		}
	})

	t.Run("desktop only", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		stubKimiBinary(t, "2.11.0")
		writeKimiTestFile(t, filepath.Join(home, ".local", "share", "applications", "kimi-code-app.desktop"), "x", 0o644)
		if _, err := kimiDesktopAgent.Current(ctx); !errors.Is(err, ErrNotInstalled) {
			t.Fatalf("缺 script 应返回 ErrNotInstalled,实际 %v", err)
		}
	})

	t.Run("kimi missing", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("PATH", t.TempDir())
		writeKimiTestFile(t, filepath.Join(home, ".local", "bin", "kimi-code-app.sh"), "x", 0o755)
		writeKimiTestFile(t, filepath.Join(home, ".local", "share", "applications", "kimi-code-app.desktop"), "x", 0o644)
		if _, err := kimiDesktopAgent.Current(ctx); !errors.Is(err, ErrNotInstalled) {
			t.Fatalf("kimi 不在 PATH 应返回 ErrNotInstalled,实际 %v", err)
		}
	})

	t.Run("all present", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		stubKimiBinary(t, "2.11.0")
		writeKimiTestFile(t, filepath.Join(home, ".local", "bin", "kimi-code-app.sh"), "x", 0o755)
		writeKimiTestFile(t, filepath.Join(home, ".local", "share", "applications", "kimi-code-app.desktop"), "x", 0o644)
		v, err := kimiDesktopAgent.Current(ctx)
		if err != nil {
			t.Fatalf("Current 失败: %v", err)
		}
		if v != "2.11.0" {
			t.Fatalf("Current = %q,应为 2.11.0", v)
		}
	})
}

func TestKimiDesktopShellLatest(t *testing.T) {
	ctx := context.Background()
	swapPlatform(t, "linux", "arm64")
	o := Opts{Out: io.Discard}

	t.Run("manifest version ignored on arm64", func(t *testing.T) {
		stubKimiLatestServer(t, http.StatusOK, "2.11.0\n")
		m := &manifest.Manifest{Agents: map[string]manifest.Entry{
			"kimi-desktop": {Version: "9.9.9"},
		}}
		v, err := kimiDesktopAgent.Latest(ctx, Opts{Out: io.Discard, Manifest: m})
		if err != nil || v != "2.11.0" {
			t.Fatalf("Latest = %q %v,应为 CLI 最新版本 2.11.0", v, err)
		}
	})

	t.Run("cli latest url", func(t *testing.T) {
		stubKimiLatestServer(t, http.StatusOK, " 2.11.0\n")
		v, err := kimiDesktopAgent.Latest(ctx, o)
		if err != nil || v != "2.11.0" {
			t.Fatalf("Latest = %q %v,应为 2.11.0", v, err)
		}
	})

	t.Run("empty body", func(t *testing.T) {
		stubKimiLatestServer(t, http.StatusOK, "  \n")
		if v, err := kimiDesktopAgent.Latest(ctx, o); err == nil {
			t.Fatalf("空响应应报错,实际返回 %q", v)
		}
	})
}

func TestKimiDesktopWriteFile(t *testing.T) {
	oldNow := kimiDesktopNow
	kimiDesktopNow = func() time.Time { return time.Date(2026, 12, 24, 21, 33, 0, 0, time.Local) }
	t.Cleanup(func() { kimiDesktopNow = oldNow })

	dir := t.TempDir()
	path := filepath.Join(dir, "app.sh")
	stamp := "20261224-213300"

	t.Run("new file", func(t *testing.T) {
		var buf bytes.Buffer
		if err := kimiDesktopWriteFile(path, []byte("v1"), 0o755, Opts{Out: &buf}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(buf.String(), "新建 "+path) {
			t.Fatalf("输出应包含新建行,实际 %q", buf.String())
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != "v1" {
			t.Fatalf("文件内容 = %q %v", data, err)
		}
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o755 {
			t.Fatalf("权限 = %v %v,应为 0755", info.Mode().Perm(), err)
		}
	})

	t.Run("unchanged", func(t *testing.T) {
		var buf bytes.Buffer
		if err := kimiDesktopWriteFile(path, []byte("v1"), 0o755, Opts{Out: &buf}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(buf.String(), "未变 "+path) {
			t.Fatalf("输出应包含未变行,实际 %q", buf.String())
		}
		backups, _ := filepath.Glob(path + ".bak-*")
		if len(backups) != 0 {
			t.Fatalf("内容相同不应备份,实际 %v", backups)
		}
	})

	t.Run("backup suffix", func(t *testing.T) {
		for i, data := range []string{"v2", "v3", "v4"} {
			var buf bytes.Buffer
			if err := kimiDesktopWriteFile(path, []byte(data), 0o755, Opts{Out: &buf}); err != nil {
				t.Fatal(err)
			}
			want := path + ".bak-" + stamp
			if i == 1 {
				want += "-2"
			}
			if i == 2 {
				want += "-3"
			}
			if !strings.Contains(buf.String(), "备份 "+path+" -> "+want) || !strings.Contains(buf.String(), "覆盖 "+path) {
				t.Fatalf("第 %d 次覆盖输出不对: %q", i+1, buf.String())
			}
		}
		for name, want := range map[string]string{
			path + ".bak-" + stamp:        "v1",
			path + ".bak-" + stamp + "-2": "v2",
			path + ".bak-" + stamp + "-3": "v3",
		} {
			data, err := os.ReadFile(name)
			if err != nil || string(data) != want {
				t.Errorf("备份 %s = %q %v,应为 %q", name, data, err, want)
			}
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != "v4" {
			t.Fatalf("当前文件 = %q %v", data, err)
		}
	})

	t.Run("dry run", func(t *testing.T) {
		fresh := filepath.Join(dir, "fresh.sh")
		var buf bytes.Buffer
		if err := kimiDesktopWriteFile(fresh, []byte("x"), 0o755, Opts{DryRun: true, Out: &buf}); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(fresh); !os.IsNotExist(err) {
			t.Fatalf("演练不应写入新文件: %v", err)
		}
		if !strings.Contains(buf.String(), "将新建 "+fresh) {
			t.Fatalf("演练输出缺少将新建: %q", buf.String())
		}
		buf.Reset()
		if err := kimiDesktopWriteFile(path, []byte("changed"), 0o755, Opts{DryRun: true, Out: &buf}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(buf.String(), "将备份 "+path) || !strings.Contains(buf.String(), "将覆盖 "+path) {
			t.Fatalf("演练输出缺少将备份/将覆盖: %q", buf.String())
		}
		data, _ := os.ReadFile(path)
		if string(data) != "v4" {
			t.Fatalf("演练不应覆盖原文件,实际 %q", data)
		}
		backups, _ := filepath.Glob(path + ".bak-*")
		if len(backups) != 3 {
			t.Fatalf("演练不应新增备份,实际 %v", backups)
		}
	})
}

func TestKimiDesktopShellUpgradeDryRun(t *testing.T) {
	ctx := context.Background()
	swapPlatform(t, "linux", "arm64")
	home := t.TempDir()
	t.Setenv("HOME", home)
	stubKimiBinary(t, "2.10.0")
	stubKimiLatestServer(t, http.StatusOK, "2.11.0\n")
	calls := stubKimiUpgrade(t, nil)
	m := &manifest.Manifest{Agents: map[string]manifest.Entry{
		"kimi-desktop": {URL: "https://example.com/KimiCode-linux-amd64.deb"},
	}}
	var buf bytes.Buffer
	if err := kimiDesktopAgent.Upgrade(ctx, Opts{DryRun: true, Out: &buf, Manifest: m}); err != nil {
		t.Fatalf("演练不应失败: %v", err)
	}
	if *calls != 0 {
		t.Fatalf("演练不应调用 CLI 升级,调用了 %d 次", *calls)
	}
	for _, p := range []string{
		filepath.Join(home, ".local", "bin", "kimi-code-app.sh"),
		filepath.Join(home, ".local", "share", "applications", "kimi-code-app.desktop"),
		filepath.Join(home, ".local", "share", "icons", "kimi-code.svg"),
	} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("演练不应创建 %s: %v", p, err)
		}
	}
	out := buf.String()
	for _, want := range []string{
		"arm64 装的是 Kimi CLI 的 web UI 套壳，清单里的 url 不适用，已忽略",
		"将新建 " + filepath.Join(home, ".local", "bin", "kimi-code-app.sh"),
		"将新建 " + filepath.Join(home, ".local", "share", "applications", "kimi-code-app.desktop"),
		"将新建 " + filepath.Join(home, ".local", "share", "icons", "kimi-code.svg"),
		"将升级 Kimi CLI",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("演练输出缺少 %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "apt-get") {
		t.Errorf("arm64 不应走 apt: %s", out)
	}
}

func TestKimiDesktopShellUpgradeCallingCLI(t *testing.T) {
	ctx := context.Background()
	swapPlatform(t, "linux", "arm64")

	t.Run("cli behind upgrades", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		stubKimiBinary(t, "2.10.0")
		stubKimiLatestServer(t, http.StatusOK, "2.11.0\n")
		calls := stubKimiUpgrade(t, nil)
		var buf bytes.Buffer
		if err := kimiDesktopAgent.Upgrade(ctx, Opts{Out: &buf}); err != nil {
			t.Fatal(err)
		}
		if *calls != 1 {
			t.Fatalf("CLI 落后时应调用一次升级链路,实际 %d 次", *calls)
		}
		paths := kimiDesktopPaths{
			script:  filepath.Join(home, ".local", "bin", "kimi-code-app.sh"),
			desktop: filepath.Join(home, ".local", "share", "applications", "kimi-code-app.desktop"),
			icon:    filepath.Join(home, ".local", "share", "icons", "kimi-code.svg"),
		}
		want := []struct {
			path string
			data string
			mode os.FileMode
		}{
			{paths.script, kimiDesktopShellScript, 0o755},
			{paths.desktop, kimiDesktopEntry(paths.script, paths.icon), 0o644},
			{paths.icon, kimiDesktopIcon, 0o644},
		}
		for _, w := range want {
			data, err := os.ReadFile(w.path)
			if err != nil {
				t.Fatalf("读取 %s 失败: %v", w.path, err)
			}
			if string(data) != w.data {
				t.Errorf("%s 内容不对", w.path)
			}
			info, err := os.Stat(w.path)
			if err != nil || info.Mode().Perm() != w.mode {
				t.Errorf("%s 权限 = %v %v,应为 %v", w.path, info.Mode().Perm(), err, w.mode)
			}
		}
		desktop, _ := os.ReadFile(paths.desktop)
		if !strings.Contains(string(desktop), "Exec="+paths.script) || !strings.Contains(string(desktop), "Icon="+paths.icon) {
			t.Errorf("desktop 路径不对: %s", desktop)
		}
		if strings.Contains(string(desktop), "/home/acer09") {
			t.Errorf("desktop 不应写死用户名: %s", desktop)
		}
	})

	t.Run("cli up to date skips", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		stubKimiBinary(t, "2.11.0")
		stubKimiLatestServer(t, http.StatusOK, "2.11.0\n")
		calls := stubKimiUpgrade(t, nil)
		var buf bytes.Buffer
		if err := kimiDesktopAgent.Upgrade(ctx, Opts{Out: &buf}); err != nil {
			t.Fatal(err)
		}
		if *calls != 0 {
			t.Fatalf("CLI 已是最新不应调用升级链路,实际 %d 次", *calls)
		}
		if !strings.Contains(buf.String(), "跳过 CLI 升级") {
			t.Errorf("输出应说明跳过 CLI 升级: %s", buf.String())
		}
		if _, err := os.Stat(filepath.Join(home, ".local", "bin", "kimi-code-app.sh")); err != nil {
			t.Errorf("套壳文件应已写入: %v", err)
		}
	})

	t.Run("cli upgrade gate error returned after files written", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		stubKimiBinary(t, "2.10.0")
		stubKimiLatestServer(t, http.StatusOK, "2.11.0\n")
		stubKimiUpgrade(t, func(context.Context, Opts) error { return errors.New("运行中的 kimi 阻止升级") })
		err := kimiDesktopAgent.Upgrade(ctx, Opts{Out: io.Discard})
		if err == nil || !strings.Contains(err.Error(), "阻止升级") {
			t.Fatalf("应返回闸门错误,实际 %v", err)
		}
		if _, statErr := os.Stat(filepath.Join(home, ".local", "bin", "kimi-code-app.sh")); statErr != nil {
			t.Errorf("闸门失败时套壳文件应已写好: %v", statErr)
		}
	})

	t.Run("manifest version larger ignored", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		stubKimiBinary(t, "2.11.0")
		stubKimiLatestServer(t, http.StatusOK, "2.11.0\n")
		calls := stubKimiUpgrade(t, nil)
		m := &manifest.Manifest{Agents: map[string]manifest.Entry{
			"kimi-desktop": {Version: "9.9.9"},
		}}
		var buf bytes.Buffer
		if err := kimiDesktopAgent.Upgrade(ctx, Opts{Out: &buf, Manifest: m}); err != nil {
			t.Fatal(err)
		}
		if *calls != 0 {
			t.Fatalf("清单 version 较大不应触发 CLI 升级,实际 %d 次", *calls)
		}
		if !strings.Contains(buf.String(), "version 不适用，已忽略") {
			t.Errorf("输出应说明清单 version 不适用: %s", buf.String())
		}
	})

	t.Run("manifest version smaller ignored", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		stubKimiBinary(t, "2.10.0")
		stubKimiLatestServer(t, http.StatusOK, "2.11.0\n")
		calls := stubKimiUpgrade(t, nil)
		m := &manifest.Manifest{Agents: map[string]manifest.Entry{
			"kimi-desktop": {Version: "1.0.0"},
		}}
		var buf bytes.Buffer
		if err := kimiDesktopAgent.Upgrade(ctx, Opts{Out: &buf, Manifest: m}); err != nil {
			t.Fatal(err)
		}
		if *calls != 1 {
			t.Fatalf("清单 version 较小不应掩盖 CLI 落后,应调用一次升级,实际 %d 次", *calls)
		}
		if !strings.Contains(buf.String(), "version 不适用，已忽略") {
			t.Errorf("输出应说明清单 version 不适用: %s", buf.String())
		}
	})

	t.Run("probe failure does not fail upgrade", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		stubKimiBinary(t, "2.11.0")
		stubKimiLatestServer(t, http.StatusInternalServerError, "boom")
		calls := stubKimiUpgrade(t, nil)
		var buf bytes.Buffer
		if err := kimiDesktopAgent.Upgrade(ctx, Opts{Out: &buf}); err != nil {
			t.Fatalf("探测失败不应导致升级失败: %v", err)
		}
		if *calls != 0 {
			t.Fatalf("探测失败不应调用 CLI 升级,实际 %d 次", *calls)
		}
		if !strings.Contains(buf.String(), "无法判断") {
			t.Errorf("应打印无法判断的一行: %s", buf.String())
		}
	})
}

func TestKimiDesktopShellInteractive(t *testing.T) {
	ctx := context.Background()
	swapPlatform(t, "linux", "arm64")
	oldSudo := kimiDesktopSudoNeedsPassword
	t.Cleanup(func() { kimiDesktopSudoNeedsPassword = oldSudo })

	sudo := true
	kimiDesktopSudoNeedsPassword = func() bool { return sudo }

	t.Run("dry run false", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		stubKimiBinary(t, "2.10.0")
		stubKimiLatestServer(t, http.StatusOK, "2.11.0\n")
		if kimiDesktopAgent.Interactive(ctx, Opts{DryRun: true, Out: io.Discard}) {
			t.Fatal("演练时不应要终端")
		}
	})

	t.Run("up to date false", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		stubKimiBinary(t, "2.11.0")
		stubKimiLatestServer(t, http.StatusOK, "2.11.0\n")
		if kimiDesktopAgent.Interactive(ctx, Opts{Out: io.Discard}) {
			t.Fatal("CLI 已是最新时 Interactive 应为 false")
		}
	})

	t.Run("manifest version ignored", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		stubKimiBinary(t, "2.11.0")
		stubKimiLatestServer(t, http.StatusOK, "2.11.0\n")
		m := &manifest.Manifest{Agents: map[string]manifest.Entry{
			"kimi-desktop": {Version: "9.9.9"},
		}}
		if kimiDesktopAgent.Interactive(ctx, Opts{Out: io.Discard, Manifest: m}) {
			t.Fatal("清单 version 不应影响 arm64 判定:CLI 已是最新应为 false")
		}
	})

	t.Run("behind true when sudo needs password", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		stubKimiBinary(t, "2.10.0")
		stubKimiLatestServer(t, http.StatusOK, "2.11.0\n")
		if !kimiDesktopAgent.Interactive(ctx, Opts{Out: io.Discard}) {
			t.Fatal("CLI 落后且需要 sudo 密码时应为 true")
		}
	})

	t.Run("behind false when sudo does not need password", func(t *testing.T) {
		sudo = false
		defer func() { sudo = true }()
		t.Setenv("HOME", t.TempDir())
		stubKimiBinary(t, "2.10.0")
		stubKimiLatestServer(t, http.StatusOK, "2.11.0\n")
		if kimiDesktopAgent.Interactive(ctx, Opts{Out: io.Discard}) {
			t.Fatal("不需要 sudo 密码时 Interactive 应为 false")
		}
	})

	t.Run("probe failure true", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		stubKimiBinary(t, "2.11.0")
		stubKimiLatestServer(t, http.StatusInternalServerError, "boom")
		if !kimiDesktopAgent.Interactive(ctx, Opts{Out: io.Discard}) {
			t.Fatal("探测不出且需要 sudo 密码时应为 true")
		}
	})

	t.Run("probe timeout true", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		stubKimiBinary(t, "2.11.0")
		block := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-block:
			}
		}))
		t.Cleanup(func() {
			close(block)
			srv.Close()
		})
		stubKimiLatestURL(t, srv.URL)
		start := time.Now()
		if !kimiDesktopAgent.Interactive(ctx, Opts{Out: io.Discard}) {
			t.Fatal("探测超时且需要 sudo 密码时应为 true")
		}
		if elapsed := time.Since(start); elapsed > 10*time.Second {
			t.Fatalf("探测应在短限时内返回,实际耗时 %v", elapsed)
		}
	})
}

func TestKimiDesktopShellScriptSyntax(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash 不可用")
	}
	if strings.Contains(kimiDesktopShellScript, "/home/acer09") {
		t.Fatal("嵌入脚本不应写死用户名")
	}
	for _, want := range []string{"$HOME", "XDG_STATE_HOME", "kimi web"} {
		if !strings.Contains(kimiDesktopShellScript, want) {
			t.Errorf("脚本应包含 %q", want)
		}
	}
	path := filepath.Join(t.TempDir(), "kimi-code-app.sh")
	if err := os.WriteFile(path, []byte(kimiDesktopShellScript), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("bash", "-n", path).CombinedOutput()
	if err != nil {
		t.Fatalf("bash -n 失败: %v\n%s", err, out)
	}
}
