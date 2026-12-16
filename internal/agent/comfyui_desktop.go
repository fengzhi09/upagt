package agent

import (
	"context"
	"fmt"
	"strings"
)

const (
	// comfyDesktopAPIPath is the GitHub release the desktop versions come
	// from. The release assets live on ToDesktop, not on GitHub.
	comfyDesktopAPIPath = "https://api.github.com/repos/Comfy-Org/Comfy-Desktop/releases/latest"
	// comfyDownloadPage is the manual download page for the desktop app.
	comfyDownloadPage = "https://comfy.org/download"
)

// comfyDesktopRepo is the Comfy apt repository. The .deb writes its own
// source file while it installs, so upagt adds no key and no source.
var comfyDesktopRepo = aptRepo{
	URI:       "https://dl.comfy.org/apt",
	Suite:     "stable",
	Component: "main",
	Package:   "comfyui-desktop-2",
}

// comfyDesktopRunningPattern returns the pattern that matches the running
// Comfy Desktop app on the platform, or an empty string when the platform
// has none.
func comfyDesktopRunningPattern(goos string) string {
	switch goos {
	case "linux":
		return "/opt/Comfy Desktop"
	case "darwin":
		return "/Applications/Comfy Desktop.app"
	}
	return ""
}

// comfyDesktopLatest reads the newest desktop version. Linux takes it from
// the apt index, macOS and Windows from the GitHub release tag.
func comfyDesktopLatest(ctx context.Context, o Opts) (string, error) {
	if v, ok := manifestVersion(o, "comfyui-desktop"); ok {
		return v, nil
	}
	if runtimeGOOS() == "linux" {
		body, err := fetch(ctx, aptIndexURL(comfyDesktopRepo, runtimeGOARCH()), "")
		if err != nil {
			return "", err
		}
		v, _, _, err := parseAptPackages(body, comfyDesktopRepo.Package)
		return v, err
	}
	body, err := fetch(ctx, comfyDesktopAPIPath, "")
	if err != nil {
		return "", err
	}
	tag, err := ghLatestTag(body)
	if err != nil {
		return "", err
	}
	return strings.TrimPrefix(tag, "v"), nil
}

// comfyDesktopUpgrade installs the newest desktop build. The file ToDesktop
// serves for the platform is installed as it is, so the big download
// happens once.
func comfyDesktopUpgrade(ctx context.Context, o Opts) error {
	if url, ok := manifestURL(o, "comfyui-desktop"); ok {
		return installAsset(ctx, o, url)
	}
	if runtimeGOOS() == "linux" {
		return aptInstallPoolDeb(ctx, o, comfyDesktopRepo)
	}
	url, kind, ok := comfyDesktopAsset(runtimeGOOS(), runtimeGOARCH())
	if !ok {
		return fmt.Errorf("comfyui-desktop 没有 %s/%s 的安装包", runtimeGOOS(), runtimeGOARCH())
	}
	if err := installURL(ctx, o, url, kind); err != nil {
		return fmt.Errorf("%w,请从 %s 下载", err, comfyDownloadPage)
	}
	return nil
}

var comfyuiDesktopAgent = Agent{
	Name: "comfyui-desktop",
	Desc: "Comfy Desktop(Comfy 官方渠道)",
	Current: func(ctx context.Context) (string, error) {
		return installedVersion(ctx, "comfyui-desktop-2", "Comfy Desktop")
	},
	Latest: func(ctx context.Context, o Opts) (string, error) {
		return comfyDesktopLatest(ctx, o)
	},
	Upgrade: func(ctx context.Context, o Opts) error {
		return comfyDesktopUpgrade(ctx, o)
	},
	// The Linux build comes from the apt repository, the macOS and Windows
	// builds come from a GitHub tag.
	Compare: func(cur, latest string) State {
		if runtimeGOOS() == "linux" {
			return debianState(cur, latest)
		}
		return semverState(cur, latest)
	},
	// Installing the deb needs root, and sudo may ask for a password.
	Interactive: func(ctx context.Context, o Opts) bool {
		return desktopNeedsTerminal(o)
	},
	Session: Session{
		Kind:     SessionNone,
		Patterns: runningPatterns(comfyDesktopRunningPattern(runtimeGOOS())),
		Why:      whyNone,
	},
}
