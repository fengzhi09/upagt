package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

// ErrLatestUnknown reports that a channel has no latest-version interface to
// query, so upagt cannot compare the installed version against a remote one.
var ErrLatestUnknown = errors.New("这个渠道没有可查询的最新版本接口")

// electronVersion reads the top-level version field of an electron-builder
// latest*.yml manifest. The value may be quoted.
func electronVersion(body []byte) (string, error) {
	for _, line := range strings.Split(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n") {
		if line == "" || line[0] == ' ' || line[0] == '\t' {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(key) != "version" {
			continue
		}
		v := strings.TrimSpace(value)
		v = strings.Trim(v, "'\"")
		v = strings.TrimSpace(v)
		if v == "" {
			return "", errors.New("清单里的 version 字段是空的")
		}
		return v, nil
	}
	return "", errors.New("清单里没有 version 字段")
}

// checkDownloadKind verifies that the server really served the file type the
// channel expects, so a wrong User-Agent cannot install an AppImage as a dmg.
// The download link of the desktop app carries no file extension, so the
// check looks at the file name the server offered.
func checkDownloadKind(kind, servedName, finalURL string) error {
	for _, name := range []string{servedName, finalURL} {
		if i := strings.IndexAny(name, "?#"); i >= 0 {
			name = name[:i]
		}
		if i := strings.LastIndex(name, "/"); i >= 0 {
			name = name[i+1:]
		}
		if name != "" && strings.HasSuffix(strings.ToLower(name), "."+kind) {
			return nil
		}
	}
	return fmt.Errorf("下载到的文件不是 %s 格式", kind)
}

// desktopNeedsTerminal reports whether installing a desktop app needs the
// terminal: installing the deb needs root, and sudo may ask for a password.
func desktopNeedsTerminal(o Opts) bool {
	return !o.DryRun && SudoNeedsPassword()
}

// runningPatterns turns the one pattern a platform has for a desktop app
// into a pattern list, so a platform without the app has nothing to look for.
func runningPatterns(pattern string) []string {
	if pattern == "" {
		return nil
	}
	return []string{pattern}
}

// installMsix downloads an MSIX package and registers it with the Windows
// package manager.
func installMsix(ctx context.Context, o Opts, url string) error {
	target := proxied(o, url)
	fmt.Fprintf(o.Out, "$ curl -fL -o <临时文件>.msix %s\n", target)
	if o.DryRun {
		return installDownloadedFunc(ctx, o, "<临时文件>.msix", "msix")
	}
	file, err := downloadAsFunc(ctx, target, "upagt-*.msix", "upagt", downloadProgressPrinter(o))
	if err != nil {
		return err
	}
	defer os.Remove(file.Path)
	if err := checkDownloadKind("msix", file.Name, file.FinalURL); err != nil {
		return err
	}
	return installDownloadedFunc(ctx, o, file.Path, "msix")
}

// appxVersion reads the version of an MSIX package installed for the user.
// A package installed from an MSIX often has no DisplayVersion in the
// uninstall registry, so the package list is the reliable source.
func appxVersion(ctx context.Context, name string) (string, error) {
	out, err := output(ctx, "powershell", "-NoProfile", "-Command",
		"Get-AppxPackage -Name "+name+" | Select-Object -ExpandProperty Version")
	if err != nil || out == "" {
		return "", ErrNotInstalled
	}
	return out, nil
}

// ghLatestTag reads the tag of the latest GitHub release.
func ghLatestTag(body []byte) (string, error) {
	var rel ghRelease
	if err := json.Unmarshal(body, &rel); err != nil {
		return "", err
	}
	if rel.TagName == "" {
		return "", errors.New("GitHub 响应缺少 tag_name")
	}
	return rel.TagName, nil
}

// comfyDesktopAsset returns the download link and the package kind for the
// platform. The link is the same for every platform because ToDesktop picks
// the file from the User-Agent of the request.
func comfyDesktopAsset(goos, goarch string) (url, kind string, ok bool) {
	switch goos + "/" + goarch {
	case "darwin/arm64":
		return "https://dl.todesktop.com/241130tqe9q3y", "dmg", true
	case "windows/amd64", "windows/arm64":
		return "https://dl.todesktop.com/241130tqe9q3y", "exe", true
	}
	return "", "", false
}

// chatgptDesktopAsset returns the download link and the package kind for the
// platform. macOS ships one universal dmg, Windows an MSIX per architecture.
func chatgptDesktopAsset(goos, goarch string) (url, kind string, ok bool) {
	switch goos + "/" + goarch {
	case "darwin/amd64", "darwin/arm64":
		return "https://persistent.oaistatic.com/codex-app-prod/ChatGPT.dmg", "dmg", true
	case "windows/amd64":
		return "https://persistent.oaistatic.com/codex-app-prod/ChatGPT-x64.msix", "msix", true
	case "windows/arm64":
		return "https://persistent.oaistatic.com/codex-app-prod/ChatGPT-arm64.msix", "msix", true
	}
	return "", "", false
}

// claudeDesktopAsset returns the download link and the package kind for the
// platform. The links carry no file name, so the kind has to be given
// explicitly.
func claudeDesktopAsset(goos, goarch string) (url, kind string, ok bool) {
	switch goos + "/" + goarch {
	case "darwin/amd64", "darwin/arm64":
		return "https://claude.ai/api/desktop/darwin/universal/dmg/latest/redirect", "dmg", true
	case "windows/amd64":
		return "https://claude.ai/api/desktop/win32/x64/setup/latest/redirect", "exe", true
	case "windows/arm64":
		return "https://claude.ai/api/desktop/win32/arm64/setup/latest/redirect", "exe", true
	}
	return "", "", false
}

// kimiDesktopAsset returns the download link and the package kind for the
// platform. The links carry no version, the CDN always serves the newest
// build.
func kimiDesktopAsset(goos, goarch string) (url, kind string, ok bool) {
	const base = "https://code.kimi.com/kimi-code/desktop"
	switch goos + "/" + goarch {
	case "linux/amd64":
		return base + "/download/KimiCode-linux-amd64.deb", "deb", true
	case "darwin/amd64":
		return base + "/download/KimiCode-mac-x64.dmg", "dmg", true
	case "darwin/arm64":
		return base + "/download/KimiCode-mac-arm64.dmg", "dmg", true
	case "windows/amd64":
		return base + "/download/KimiCode-win-x64.exe", "exe", true
	}
	return "", "", false
}

// mcodeDesktopAsset returns the download link and the package kind for the
// platform. The file names carry the version, and a space in a file name has
// to be percent encoded.
func mcodeDesktopAsset(base, version, goos, goarch string) (url, kind string, ok bool) {
	switch goos + "/" + goarch {
	case "darwin/amd64":
		return base + "/MiniMax%20Code-" + version + ".dmg", "dmg", true
	case "darwin/arm64":
		return base + "/MiniMax%20Code-" + version + "-arm64.dmg", "dmg", true
	case "windows/amd64":
		return base + "/MiniMax%20Code%20Setup%20" + version + "-x64.exe", "exe", true
	case "windows/arm64":
		return base + "/MiniMax%20Code%20Setup%20" + version + "-arm64.exe", "exe", true
	}
	return "", "", false
}
