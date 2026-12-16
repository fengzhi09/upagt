package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/fengzhi09/upagt/internal/ver"
)

const (
	orcaAPI  = "https://api.github.com/repos/stablyai/orca/releases/latest"
	orcaRepo = "https://github.com/stablyai/orca.git"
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

// orcaAssetName is the asset file name a release uses for a platform. It lets
// upagt build a download URL without the GitHub API.
func orcaAssetName(tag, goos, goarch string) (string, error) {
	v := strings.TrimPrefix(tag, "v")
	switch goos + "/" + goarch {
	case "linux/amd64":
		return "orca-ide_" + v + "_amd64.deb", nil
	case "linux/arm64":
		return "orca-ide_" + v + "_arm64.deb", nil
	case "darwin/amd64":
		return "orca-macos-x64.dmg", nil
	case "darwin/arm64":
		return "orca-macos-arm64.dmg", nil
	case "windows/amd64":
		return "orca-windows-setup.exe", nil
	case "windows/arm64":
		return "orca-windows-setup-arm64.exe", nil
	}
	return "", fmt.Errorf("orca 没有 %s/%s 的构建", goos, goarch)
}

// orcaAssetURL builds the download URL of a release asset from its tag.
func orcaAssetURL(tag, goos, goarch string) (string, error) {
	name, err := orcaAssetName(tag, goos, goarch)
	if err != nil {
		return "", err
	}
	return "https://github.com/stablyai/orca/releases/download/" + tag + "/" + name, nil
}

// orcaLatestTagFrom picks the newest stable version tag out of git ls-remote
// output. Tags that are not versions and prereleases are ignored, which
// matches what the GitHub API reports as the latest release.
func orcaLatestTagFrom(out string) (string, error) {
	best := ""
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		ref := fields[len(fields)-1]
		if !strings.HasPrefix(ref, "refs/tags/") {
			continue
		}
		tag := strings.TrimPrefix(ref, "refs/tags/")
		if tag == "" || strings.HasSuffix(tag, "^{}") {
			continue
		}
		v, ok := ver.Parse(tag)
		if !ok || v.Pre != "" {
			continue
		}
		if best == "" {
			best = tag
			continue
		}
		if cmp, ok := ver.CompareStrings(best, tag); ok && cmp < 0 {
			best = tag
		}
	}
	if best == "" {
		return "", errors.New("远端没有可用的版本 tag")
	}
	return best, nil
}

func orcaLatestTag(ctx context.Context) (string, error) {
	if !have("git") {
		return "", errors.New("没有 git,GitHub API 不可用时无法查询 orca 版本")
	}
	out, err := output(ctx, "git", "ls-remote", "--tags", "--refs", orcaRepo)
	if err != nil {
		return "", err
	}
	return orcaLatestTagFrom(out)
}

// orcaRelease asks the GitHub API first and falls back to the git tags when
// the API is unreachable or rate limited, which anonymous callers hit easily.
func orcaRelease(ctx context.Context) (string, string, error) {
	body, err := fetch(ctx, orcaAPI, "")
	if err == nil {
		return orcaFromJSON(body, runtimeGOOS(), runtimeGOARCH())
	}
	tag, tagErr := orcaLatestTag(ctx)
	if tagErr != nil {
		return "", "", fmt.Errorf("GitHub API 不可用(%v),git 兜底也失败(%v)", err, tagErr)
	}
	url, urlErr := orcaAssetURL(tag, runtimeGOOS(), runtimeGOARCH())
	if urlErr != nil {
		return "", "", urlErr
	}
	return tag, url, nil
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
		return installAsset(ctx, o, url)
	},
	// Orca is an IDE: the agents it drives keep their sessions, and the
	// orca-ide command can send to them.
	Session: orcaSession([]string{"/opt/Orca/orca-ide", "orca-agents"}),
}
