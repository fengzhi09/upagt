package agent

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fengzhi09/upagt/internal/config"
	"github.com/fengzhi09/upagt/internal/ver"
)

const kimiDesktopBase = "https://code.kimi.com/kimi-code/desktop"

//go:embed assets/kimi-code-app.sh
var kimiDesktopShellScript string

//go:embed assets/kimi-code.svg
var kimiDesktopIcon string

//go:embed assets/kimi-code-app.desktop.tmpl
var kimiDesktopEntryTemplate string

var kimiDesktopCLILatestURL = "https://code.kimi.com/kimi-code/latest"

var kimiDesktopNow = time.Now

var kimiDesktopSudoNeedsPassword = SudoNeedsPassword

var kimiCLIUpgrade = func(ctx context.Context, o Opts) error {
	return kimiAgent.UpgradeChecked(ctx, o)
}

func kimiDesktopShell(goos, goarch string) bool {
	return goos == "linux" && goarch == "arm64"
}

// kimiDesktopManifest returns the electron-builder manifest that holds the
// version for the platform.
func kimiDesktopManifest(goos string) (string, bool) {
	switch goos {
	case "linux":
		return kimiDesktopBase + "/latest-linux.yml", true
	case "darwin":
		return kimiDesktopBase + "/latest-mac.yml", true
	case "windows":
		return kimiDesktopBase + "/latest.yml", true
	}
	return "", false
}

func kimiCLILatestVersion(ctx context.Context) (string, error) {
	body, err := fetch(ctx, kimiDesktopCLILatestURL, "")
	if err != nil {
		return "", err
	}
	v := strings.TrimSpace(string(body))
	if v == "" {
		return "", errors.New("Kimi CLI 最新版本响应为空")
	}
	return v, nil
}

// kimiDesktopVersion reads the newest version from the platform manifest.
// On linux/arm64 the shell wraps Kimi CLI, so the manifest does not apply.
func kimiDesktopVersion(ctx context.Context, o Opts) (string, error) {
	if kimiDesktopShell(runtimeGOOS(), runtimeGOARCH()) {
		return kimiCLILatestVersion(ctx)
	}
	if v, ok := manifestVersion(o, "kimi-desktop"); ok {
		return v, nil
	}
	url, ok := kimiDesktopManifest(runtimeGOOS())
	if !ok {
		return "", ErrLatestUnknown
	}
	body, err := fetch(ctx, url, "")
	if err != nil {
		return "", err
	}
	return electronVersion(body)
}

// kimiDesktopRunningPattern returns the pattern that matches the running Kimi
// Code app on the platform, or an empty string when the platform has none.
func kimiDesktopRunningPattern(goos, goarch string) string {
	if kimiDesktopShell(goos, goarch) {
		return ""
	}
	switch goos {
	case "linux":
		return "/opt/Kimi Code"
	case "darwin":
		return "/Applications/Kimi Code.app"
	}
	return ""
}

type kimiDesktopPaths struct {
	script  string
	desktop string
	icon    string
}

func kimiDesktopHomePaths() (kimiDesktopPaths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return kimiDesktopPaths{}, fmt.Errorf("找不到用户主目录: %w", err)
	}
	if !filepath.IsAbs(home) {
		if abs, err := filepath.Abs(home); err == nil {
			home = abs
		}
	}
	return kimiDesktopPaths{
		script:  filepath.Join(home, ".local", "bin", "kimi-code-app.sh"),
		desktop: filepath.Join(home, ".local", "share", "applications", "kimi-code-app.desktop"),
		icon:    filepath.Join(home, ".local", "share", "icons", "kimi-code.svg"),
	}, nil
}

func kimiDesktopEntry(script, icon string) string {
	content := strings.ReplaceAll(kimiDesktopEntryTemplate, "{{EXEC}}", script)
	return strings.ReplaceAll(content, "{{ICON}}", icon)
}

func kimiCLICurrent(ctx context.Context) (string, error) {
	if !have("kimi") {
		return "", ErrNotInstalled
	}
	return output(ctx, "kimi", "--version")
}

func kimiDesktopShellCurrent(ctx context.Context) (string, error) {
	paths, err := kimiDesktopHomePaths()
	if err != nil {
		return "", ErrNotInstalled
	}
	for _, p := range []string{paths.script, paths.desktop} {
		if _, err := os.Stat(p); err != nil {
			return "", ErrNotInstalled
		}
	}
	return kimiCLICurrent(ctx)
}

func kimiDesktopBackup(path string, data []byte, perm os.FileMode) (string, error) {
	stamp := kimiDesktopNow().Format("20060102-150405")
	base := path + ".bak-" + stamp
	for n := 1; ; n++ {
		candidate := base
		if n > 1 {
			candidate = fmt.Sprintf("%s-%d", base, n)
		}
		f, err := os.OpenFile(candidate, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return "", fmt.Errorf("备份 %s 到 %s 失败: %w", path, candidate, err)
		}
		if _, err := f.Write(data); err != nil {
			f.Close()
			os.Remove(candidate)
			return "", fmt.Errorf("备份 %s 到 %s 失败: %w", path, candidate, err)
		}
		if err := f.Close(); err != nil {
			os.Remove(candidate)
			return "", fmt.Errorf("备份 %s 到 %s 失败: %w", path, candidate, err)
		}
		return candidate, nil
	}
}

func kimiDesktopWriteFile(path string, data []byte, mode os.FileMode, o Opts) error {
	out := outWriter(o)
	existing, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("读取 %s 失败: %w", path, err)
		}
		if o.DryRun {
			fmt.Fprintf(out, "将新建 %s\n", path)
			return nil
		}
		if err := config.AtomicWriteMode(path, data, mode); err != nil {
			return err
		}
		fmt.Fprintf(out, "新建 %s\n", path)
		return nil
	}
	if bytes.Equal(existing, data) {
		fmt.Fprintf(out, "未变 %s\n", path)
		return nil
	}
	if o.DryRun {
		fmt.Fprintf(out, "将备份 %s\n", path)
		fmt.Fprintf(out, "将覆盖 %s\n", path)
		return nil
	}
	perm := mode
	if info, err := os.Stat(path); err == nil {
		perm = info.Mode().Perm()
	}
	backup, err := kimiDesktopBackup(path, existing, perm)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "备份 %s -> %s\n", path, backup)
	if err := config.AtomicWriteMode(path, data, mode); err != nil {
		return err
	}
	fmt.Fprintf(out, "覆盖 %s\n", path)
	return nil
}

func kimiDesktopShellUpgrade(ctx context.Context, o Opts) error {
	out := outWriter(o)
	if _, ok := manifestURL(o, "kimi-desktop"); ok {
		fmt.Fprintln(out, "arm64 装的是 Kimi CLI 的 web UI 套壳，清单里的 url 不适用，已忽略")
	}
	if _, ok := manifestVersion(o, "kimi-desktop"); ok {
		fmt.Fprintln(out, "arm64 的当前版本与最新版本取 Kimi CLI，清单里的 version 不适用，已忽略")
	}
	if !have("kimi") {
		return errors.New("未找到 kimi:请先安装 Kimi CLI(运行 upagt kimi)")
	}
	paths, err := kimiDesktopHomePaths()
	if err != nil {
		return err
	}
	files := []struct {
		path string
		data []byte
		mode os.FileMode
	}{
		{paths.script, []byte(kimiDesktopShellScript), 0o755},
		{paths.desktop, []byte(kimiDesktopEntry(paths.script, paths.icon)), 0o644},
		{paths.icon, []byte(kimiDesktopIcon), 0o644},
	}
	for _, f := range files {
		if err := kimiDesktopWriteFile(f.path, f.data, f.mode, o); err != nil {
			return err
		}
	}
	cur, curErr := kimiCLICurrent(ctx)
	latest, latestErr := kimiCLILatestVersion(ctx)
	if curErr != nil || latestErr != nil {
		fmt.Fprintln(out, "无法判断 Kimi CLI 是否需要升级,跳过 CLI 升级")
		return nil
	}
	cmp, ok := ver.CompareStrings(cur, latest)
	if !ok {
		fmt.Fprintf(out, "无法判断 Kimi CLI 是否需要升级(当前 %s,最新 %s),跳过 CLI 升级\n", cur, latest)
		return nil
	}
	if cmp < 0 {
		if o.DryRun {
			fmt.Fprintf(out, "将升级 Kimi CLI (%s -> %s)\n", cur, latest)
			return nil
		}
		return kimiCLIUpgrade(ctx, o)
	}
	fmt.Fprintf(out, "Kimi CLI 已是最新 (%s),跳过 CLI 升级\n", cur)
	return nil
}

func kimiDesktopInteractive(ctx context.Context, o Opts) bool {
	if o.DryRun {
		return false
	}
	needs := true
	cur, curErr := kimiCLICurrent(ctx)
	latestCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	latest, latestErr := kimiCLILatestVersion(latestCtx)
	if curErr == nil && latestErr == nil {
		if cmp, ok := ver.CompareStrings(cur, latest); ok && cmp >= 0 {
			needs = false
		}
	}
	return needs && kimiDesktopSudoNeedsPassword()
}

var kimiDesktopAgent = Agent{
	Name: "kimi-desktop",
	Desc: "Kimi Code 桌面端(官方 CDN)",
	Current: func(ctx context.Context) (string, error) {
		if kimiDesktopShell(runtimeGOOS(), runtimeGOARCH()) {
			return kimiDesktopShellCurrent(ctx)
		}
		return installedVersion(ctx, "kimi-code-app", "Kimi Code")
	},
	Latest: func(ctx context.Context, o Opts) (string, error) {
		return kimiDesktopVersion(ctx, o)
	},
	Upgrade: func(ctx context.Context, o Opts) error {
		if kimiDesktopShell(runtimeGOOS(), runtimeGOARCH()) {
			return kimiDesktopShellUpgrade(ctx, o)
		}
		if url, ok := manifestURL(o, "kimi-desktop"); ok {
			return installAsset(ctx, o, url)
		}
		url, kind, ok := kimiDesktopAsset(runtimeGOOS(), runtimeGOARCH())
		if !ok {
			return fmt.Errorf("kimi-desktop 没有 %s/%s 的安装包", runtimeGOOS(), runtimeGOARCH())
		}
		return installURL(ctx, o, url, kind)
	},
	// Installing the deb needs root, and sudo may ask for a password.
	Interactive: func(ctx context.Context, o Opts) bool {
		if kimiDesktopShell(runtimeGOOS(), runtimeGOARCH()) {
			return kimiDesktopInteractive(ctx, o)
		}
		return desktopNeedsTerminal(o)
	},
	Session: Session{
		Kind:     SessionNone,
		Patterns: runningPatterns(kimiDesktopRunningPattern(runtimeGOOS(), runtimeGOARCH())),
		Why:      whyNone,
	},
}
