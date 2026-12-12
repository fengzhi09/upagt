package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
)

type ghRelease struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

// orcaPattern is the asset name pattern for a platform, empty when Orca has no
// build for it.
func orcaPattern(goos, goarch string) string {
	switch goos + "/" + goarch {
	case "linux/amd64":
		return `orca-ide_.*_amd64.deb`
	case "linux/arm64":
		return `orca-ide_.*_arm64.deb`
	case "darwin/amd64":
		return `orca-macos-x64.dmg`
	case "darwin/arm64":
		return `orca-macos-arm64.dmg`
	case "windows/amd64":
		return `orca-windows-setup.exe`
	case "windows/arm64":
		return `orca-windows-setup-arm64.exe`
	}
	return ""
}

// orcaFromJSON picks the version and the asset for the platform out of a
// GitHub releases document.
func orcaFromJSON(body []byte, goos, goarch string) (string, string, error) {
	pattern := orcaPattern(goos, goarch)
	if pattern == "" {
		return "", "", fmt.Errorf("orca 没有 %s/%s 的构建", goos, goarch)
	}
	var rel ghRelease
	if err := json.Unmarshal(body, &rel); err != nil {
		return "", "", err
	}
	if rel.TagName == "" {
		return "", "", fmt.Errorf("GitHub 响应缺少 tag_name")
	}
	re := regexp.MustCompile(pattern)
	for _, a := range rel.Assets {
		if re.MatchString(a.BrowserDownloadURL) {
			return rel.TagName, a.BrowserDownloadURL, nil
		}
	}
	return "", "", fmt.Errorf("release %s 没有 %s/%s 的资产", rel.TagName, goos, goarch)
}

func orcaRelease(ctx context.Context) (string, string, error) {
	body, err := fetch(ctx, "https://api.github.com/repos/stablyai/orca/releases/latest", "")
	if err != nil {
		return "", "", err
	}
	return orcaFromJSON(body, runtimeGOOS(), runtimeGOARCH())
}

var orcaAgent = Agent{
	Name: "orca",
	Desc: "Orca IDE(GitHub release)",
	Current: func(ctx context.Context) (string, error) {
		return installedVersion(ctx, "orca-ide", "Orca")
	},
	Latest: func(ctx context.Context, o Opts) (string, error) {
		if v, ok := manifestVersion(o, "orca"); ok {
			return v, nil
		}
		v, _, err := orcaRelease(ctx)
		return v, err
	},
	Upgrade: func(ctx context.Context, o Opts) error {
		url, ok := manifestURL(o, "orca")
		if !ok {
			_, u, err := orcaRelease(ctx)
			if err != nil {
				return err
			}
			url = u
		}
		if runtimeGOOS() != "windows" && processRunning("/opt/Orca/orca-ide") {
			fmt.Fprintln(o.Out, "提示:Orca 正在运行,安装完成后需要重启应用。")
		}
		return installAsset(ctx, o, url)
	},
}
