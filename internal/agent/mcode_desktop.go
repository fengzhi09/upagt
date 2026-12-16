package agent

import (
	"context"
	"fmt"
)

const mcodeDesktopBase = "https://filecdn.minimax.chat/public/minimax-agent-prod/release"

// mcodeDesktopManifest returns the electron-builder manifest that holds the
// version for the platform.
func mcodeDesktopManifest(goos string) (string, bool) {
	switch goos {
	case "windows":
		return mcodeDesktopBase + "/latest.yml", true
	case "darwin":
		return mcodeDesktopBase + "/latest-mac.yml", true
	}
	return "", false
}

// mcodeDesktopVersion reads the newest version from the platform manifest.
func mcodeDesktopVersion(ctx context.Context, o Opts) (string, error) {
	if v, ok := manifestVersion(o, "mcode-desktop"); ok {
		return v, nil
	}
	url, ok := mcodeDesktopManifest(runtimeGOOS())
	if !ok {
		return "", ErrLatestUnknown
	}
	body, err := fetch(ctx, url, "")
	if err != nil {
		return "", err
	}
	return electronVersion(body)
}

// mcodeDesktopRunningPattern returns the pattern that matches the running
// MiniMax Code app on the platform, or an empty string when the platform has
// none.
func mcodeDesktopRunningPattern(goos string) string {
	switch goos {
	case "darwin":
		return "/Applications/MiniMax Code.app"
	}
	return ""
}

var mcodeDesktopAgent = Agent{
	Name: "mcode-desktop",
	Desc: "MiniMax Code 桌面版(官方 CDN)",
	Current: func(ctx context.Context) (string, error) {
		return installedVersion(ctx, "minimax-code-desktop", "MiniMax Code")
	},
	Latest: func(ctx context.Context, o Opts) (string, error) {
		return mcodeDesktopVersion(ctx, o)
	},
	Upgrade: func(ctx context.Context, o Opts) error {
		if url, ok := manifestURL(o, "mcode-desktop"); ok {
			return installAsset(ctx, o, url)
		}
		version, err := mcodeDesktopVersion(ctx, o)
		if err != nil {
			return err
		}
		url, kind, ok := mcodeDesktopAsset(mcodeDesktopBase, version, runtimeGOOS(), runtimeGOARCH())
		if !ok {
			return fmt.Errorf("mcode-desktop 没有 %s/%s 的安装包", runtimeGOOS(), runtimeGOARCH())
		}
		return installURL(ctx, o, url, kind)
	},
	// The installer may need root, and sudo may ask for a password.
	Interactive: func(ctx context.Context, o Opts) bool {
		return desktopNeedsTerminal(o)
	},
	Session: Session{
		Kind:     SessionNone,
		Patterns: runningPatterns(mcodeDesktopRunningPattern(runtimeGOOS())),
		Why:      whyNone,
	},
}
