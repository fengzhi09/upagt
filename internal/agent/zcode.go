package agent

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/fengzhi09/upagt/internal/ver"
)

// zcodeSpec returns the CDN directory, architecture token, file suffix and
// extension for a platform.
func zcodeSpec(goos, goarch string) (dir, arch, suffix, ext string, ok bool) {
	switch goos + "/" + goarch {
	case "linux/amd64":
		return "linux", "x64", "linux-x64", "deb", true
	case "linux/arm64":
		return "linux", "arm64", "linux-arm64", "deb", true
	case "darwin/amd64":
		return "macos", "x64", "mac-x64", "dmg", true
	case "darwin/arm64":
		return "macos", "arm64", "mac-arm64", "dmg", true
	case "windows/amd64":
		return "windows", "x64", "win-x64", "exe", true
	case "windows/arm64":
		return "windows", "arm64", "win-arm64", "exe", true
	}
	return "", "", "", "", false
}

// zcodeFromHTML picks the newest release for the platform out of the download
// page and builds its download URL.
func zcodeFromHTML(body []byte, goos, goarch string) (string, string, error) {
	dir, arch, suffix, ext, ok := zcodeSpec(goos, goarch)
	if !ok {
		return "", "", fmt.Errorf("zcode 没有 %s/%s 的构建", goos, goarch)
	}
	re := regexp.MustCompile(fmt.Sprintf(`releases/([0-9][0-9.]*)/%s-%s/ZCode-[0-9][0-9.]*-%s\.%s`, dir, arch, suffix, ext))
	best := ""
	for _, m := range re.FindAllStringSubmatch(string(body), -1) {
		if best == "" {
			best = m[1]
			continue
		}
		if cmp, ok := ver.CompareStrings(best, m[1]); !ok || cmp < 0 {
			best = m[1]
		}
	}
	if best == "" {
		return "", "", errors.New("zcode 页面里没有找到对应平台的安装包地址")
	}
	url := fmt.Sprintf("https://cdn-zcode.z.ai/zcode/electron/releases/%s/%s-%s/ZCode-%s-%s.%s", best, dir, arch, best, suffix, ext)
	return best, url, nil
}

func zcodeRelease(ctx context.Context) (string, string, error) {
	body, err := fetch(ctx, "https://zcode.z.ai/en", "Mozilla/5.0")
	if err != nil {
		return "", "", err
	}
	return zcodeFromHTML(body, runtimeGOOS(), runtimeGOARCH())
}

var zcodeAgent = Agent{
	Name: "zcode",
	Desc: "ZCode(官方 CDN)",
	Current: func(ctx context.Context) (string, error) {
		return installedVersion(ctx, "zcode", "ZCode")
	},
	Latest: func(ctx context.Context, o Opts) (string, error) {
		if v, ok := manifestVersion(o, "zcode"); ok {
			return v, nil
		}
		v, _, err := zcodeRelease(ctx)
		return v, err
	},
	Session: Session{
		Kind:     SessionResumeOnly,
		Patterns: []string{"/opt/ZCode/zcode", `(^|/)zcode-cli( |$)`, excludePrefix + "--type="},
		Why:      whyResumeOnly,
	},
	Upgrade: func(ctx context.Context, o Opts) error {
		url, ok := manifestURL(o, "zcode")
		if !ok {
			_, u, err := zcodeRelease(ctx)
			if err != nil {
				return err
			}
			url = u
		}
		return installAsset(ctx, o, url)
	},
}
