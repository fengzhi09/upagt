package agent

import (
	"context"
	"fmt"
)

// chatgptRepo is the OpenAI apt repository that ships the ChatGPT desktop
// app, which is also the Codex desktop app. The .deb configures its own
// signing source while it installs, so upagt writes no source and leaves
// KeyURL empty.
var chatgptRepo = aptRepo{
	URI:       "https://persistent.oaistatic.com/codex-app-prod/linux/deb",
	Suite:     "stable",
	Component: "main",
	Package:   "chatgpt",
}

// chatgptMSIXName is the package name the MSIX build registers under.
const chatgptMSIXName = "OpenAI.Codex"

var chatgptAgent = Agent{
	Name: "chatgpt",
	Desc: "ChatGPT 桌面版(OpenAI 官方渠道)",
	Current: func(ctx context.Context) (string, error) {
		// The MSIX build leaves no uninstall entry, so the package list is
		// the only place its version shows up.
		if runtimeGOOS() == "windows" {
			if v, err := appxVersion(ctx, chatgptMSIXName); err == nil {
				return v, nil
			}
		}
		return installedVersion(ctx, "chatgpt", "ChatGPT")
	},
	Latest: func(ctx context.Context, o Opts) (string, error) {
		if v, ok := manifestVersion(o, "chatgpt"); ok {
			return v, nil
		}
		// macOS and Windows have no interface that reports the newest
		// version.
		if runtimeGOOS() != "linux" {
			return "", ErrLatestUnknown
		}
		body, err := fetch(ctx, aptIndexURL(chatgptRepo, runtimeGOARCH()), "")
		if err != nil {
			return "", err
		}
		v, _, _, err := parseAptPackages(body, chatgptRepo.Package)
		return v, err
	},
	Upgrade: func(ctx context.Context, o Opts) error {
		if url, ok := manifestURL(o, "chatgpt"); ok {
			return installURL(ctx, o, url, chatgptKind(runtimeGOOS()))
		}
		if runtimeGOOS() == "linux" {
			return aptInstallPoolDeb(ctx, o, chatgptRepo)
		}
		url, kind, ok := chatgptDesktopAsset(runtimeGOOS(), runtimeGOARCH())
		if !ok {
			return fmt.Errorf("chatgpt 没有 %s/%s 的安装包", runtimeGOOS(), runtimeGOARCH())
		}
		return installURL(ctx, o, url, kind)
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
	Session: codexSession(chatgptRunningPatterns(runtimeGOOS())),
}

// chatgptRunningPatterns returns the patterns that match the running ChatGPT
// app on the platform, empty when the platform has none. On Linux the codex
// servers bundled with the app are part of it, while the Electron helpers
// are left out: they are children of the main process and go away with it.
func chatgptRunningPatterns(goos string) []string {
	switch goos {
	case "linux":
		return []string{"/usr/lib/chatgpt/ChatGPT", "/usr/lib/chatgpt/resources/codex", excludePrefix + "--type="}
	case "darwin":
		return []string{"/Applications/ChatGPT.app"}
	}
	return nil
}

// chatgptKind returns the package kind of the platform channel: a deb on
// Linux, a dmg on macOS, an MSIX package on Windows.
func chatgptKind(goos string) string {
	switch goos {
	case "darwin":
		return "dmg"
	case "windows":
		return "msix"
	}
	return "deb"
}
