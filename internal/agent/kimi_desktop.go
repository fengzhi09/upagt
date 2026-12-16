package agent

import (
	"context"
	"fmt"
)

const kimiDesktopBase = "https://code.kimi.com/kimi-code/desktop"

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

// kimiDesktopVersion reads the newest version from the platform manifest.
func kimiDesktopVersion(ctx context.Context, o Opts) (string, error) {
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
func kimiDesktopRunningPattern(goos string) string {
	switch goos {
	case "linux":
		return "/opt/Kimi Code"
	case "darwin":
		return "/Applications/Kimi Code.app"
	}
	return ""
}

var kimiDesktopAgent = Agent{
	Name: "kimi-desktop",
	Desc: "Kimi Code 桌面端(官方 CDN)",
	Current: func(ctx context.Context) (string, error) {
		return installedVersion(ctx, "kimi-code-app", "Kimi Code")
	},
	Latest: func(ctx context.Context, o Opts) (string, error) {
		return kimiDesktopVersion(ctx, o)
	},
	Upgrade: func(ctx context.Context, o Opts) error {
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
		return desktopNeedsTerminal(o)
	},
	Session: Session{
		Kind:     SessionNone,
		Patterns: runningPatterns(kimiDesktopRunningPattern(runtimeGOOS())),
		Why:      whyNone,
	},
}
