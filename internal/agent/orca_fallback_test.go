package agent

import (
	"strings"
	"testing"
)

func TestOrcaAssetURLPerPlatform(t *testing.T) {
	cases := []struct {
		goos, goarch, suffix string
	}{
		{"linux", "amd64", "orca-ide_1.4.306_amd64.deb"},
		{"linux", "arm64", "orca-ide_1.4.306_arm64.deb"},
		{"darwin", "amd64", "orca-macos-x64.dmg"},
		{"darwin", "arm64", "orca-macos-arm64.dmg"},
		{"windows", "amd64", "orca-windows-setup.exe"},
		{"windows", "arm64", "orca-windows-setup-arm64.exe"},
	}
	const prefix = "https://github.com/stablyai/orca/releases/download/v1.4.306/"
	for _, c := range cases {
		url, err := orcaAssetURL("v1.4.306", c.goos, c.goarch)
		if err != nil {
			t.Fatalf("%s/%s: %v", c.goos, c.goarch, err)
		}
		if url != prefix+c.suffix {
			t.Errorf("%s/%s 地址 = %s,应为 %s", c.goos, c.goarch, url, prefix+c.suffix)
		}
	}
	if _, err := orcaAssetURL("v1.4.306", "plan9", "amd64"); err == nil {
		t.Fatal("没有构建的平台应当报错")
	}
}

func TestOrcaLatestTagFromSkipsPrereleases(t *testing.T) {
	out := strings.Join([]string{
		"aaa\trefs/tags/v1.4.306",
		"bbb\trefs/tags/v1.5.0-rc.1",
	}, "\n")
	tag, err := orcaLatestTagFrom(out)
	if err != nil || tag != "v1.4.306" {
		t.Fatalf("tag = %q, %v;应跳过预发布", tag, err)
	}
}

func TestOrcaLatestTagFrom(t *testing.T) {
	out := strings.Join([]string{
		"aaa	refs/tags/v1.4.304",
		"bbb	refs/tags/v1.4.306",
		"ccc	refs/tags/v1.4.306^{}",
		"ddd	refs/tags/nightly",
		"eee	refs/heads/main",
	}, "\n")
	tag, err := orcaLatestTagFrom(out)
	if err != nil || tag != "v1.4.306" {
		t.Fatalf("tag = %q, %v", tag, err)
	}
	if _, err := orcaLatestTagFrom(""); err == nil {
		t.Fatal("没有 tag 时应当报错")
	}
	if _, err := orcaLatestTagFrom("aaa	refs/tags/nightly"); err == nil {
		t.Fatal("只有非版本 tag 时应当报错")
	}
}
