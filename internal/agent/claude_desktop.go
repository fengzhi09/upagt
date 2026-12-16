package agent

import (
	"context"
	"fmt"
)

// claudeDownloadPage is the official download page of Claude Desktop. The
// redirect links of claude.ai answer with 403 from some networks, so a
// failed download has to point at the page.
const claudeDownloadPage = "https://claude.ai/download"

// claudeDesktopRepo is the Anthropic apt repository for Claude Desktop. The
// paths are read from the package-level directories on every call so a test
// that redirects them also redirects the source and the key.
func claudeDesktopRepo() aptRepo {
	return aptRepo{
		URI:         "https://downloads.claude.ai/claude-desktop/apt/stable",
		Suite:       "stable",
		Component:   "main",
		Package:     "claude-desktop",
		KeyURL:      "https://downloads.claude.ai/claude-desktop/key.asc",
		KeyPath:     aptKeyringDir + "/claude-desktop-archive-keyring.asc",
		ListPath:    aptEtcDir + "/sources.list.d/claude-desktop.list",
		Fingerprint: "31DDDE24DDFAB679F42D7BD2BAA929FF1A7ECACE",
	}
}

var claudeDesktopAgent = Agent{
	Name: "claude-desktop",
	Desc: "Claude Desktop(Anthropic 官方渠道)",
	Current: func(ctx context.Context) (string, error) {
		// The macOS bundle is Claude.app, not Claude Desktop.app.
		return installedVersion(ctx, "claude-desktop", "Claude")
	},
	Latest: func(ctx context.Context, o Opts) (string, error) {
		if v, ok := manifestVersion(o, "claude-desktop"); ok {
			return v, nil
		}
		// macOS and Windows have no interface that reports the newest
		// version.
		if runtimeGOOS() != "linux" {
			return "", ErrLatestUnknown
		}
		repo := claudeDesktopRepo()
		body, err := fetch(ctx, aptIndexURL(repo, runtimeGOARCH()), "")
		if err != nil {
			return "", err
		}
		v, _, _, err := parseAptPackages(body, repo.Package)
		return v, err
	},
	Upgrade: func(ctx context.Context, o Opts) error {
		if url, ok := manifestURL(o, "claude-desktop"); ok {
			return installURL(ctx, o, url, claudeDesktopKind(runtimeGOOS()))
		}
		if runtimeGOOS() == "linux" {
			return aptInstallPoolDeb(ctx, o, claudeDesktopRepo())
		}
		url, kind, ok := claudeDesktopAsset(runtimeGOOS(), runtimeGOARCH())
		if !ok {
			return fmt.Errorf("claude-desktop 没有 %s/%s 的安装包", runtimeGOOS(), runtimeGOARCH())
		}
		if err := installURL(ctx, o, url, kind); err != nil {
			return fmt.Errorf("%w,请从 %s 下载,该地址可能受网络或地区限制", err, claudeDownloadPage)
		}
		return nil
	},
	// The Linux build comes from the apt repository, so the Debian revision
	// number decides which version is newer.
	Compare: func(cur, latest string) State {
		return debianState(cur, latest)
	},
	// Installing the deb needs root, and sudo may ask for a password.
	Interactive: func(ctx context.Context, o Opts) bool {
		return desktopNeedsTerminal(o)
	},
	Session: Session{
		Kind:     SessionNone,
		Patterns: claudeDesktopRunningPatterns(runtimeGOOS()),
		Why:      whyNone,
	},
}

// claudeDesktopRunningPatterns returns the patterns that match the running
// Claude Desktop app on the platform, empty when the platform has none. On
// Linux the Electron helpers are left out: they are children of the main
// process and go away with it.
func claudeDesktopRunningPatterns(goos string) []string {
	switch goos {
	case "linux":
		return []string{"/usr/lib/claude-desktop/claude-desktop", excludePrefix + "--type="}
	case "darwin":
		return []string{"/Applications/Claude.app"}
	}
	return nil
}

// claudeDesktopKind returns the package kind of the platform channel: a deb on
// Linux, a dmg on macOS, an exe installer on Windows.
func claudeDesktopKind(goos string) string {
	switch goos {
	case "darwin":
		return "dmg"
	case "windows":
		return "exe"
	}
	return "deb"
}
