package agent

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/fengzhi09/upagt/internal/manifest"
)

func TestNpmVersion(t *testing.T) {
	v, err := npmVersion([]byte(`{"name":"@openai/codex","version":"0.177.3"}`))
	if err != nil || v != "0.177.3" {
		t.Fatalf("npmVersion = %q, %v", v, err)
	}
	if _, err := npmVersion([]byte(`{"name":"x"}`)); err == nil {
		t.Fatal("缺少 version 字段时应当报错")
	}
}

const orcaFixture = `{
  "tag_name": "v1.4.306",
  "assets": [
    {"browser_download_url": "https://github.com/stablyai/orca/releases/download/v1.4.306/orca-ide_1.4.306_amd64.deb"},
    {"browser_download_url": "https://github.com/stablyai/orca/releases/download/v1.4.306/orca-ide_1.4.306_arm64.deb"},
    {"browser_download_url": "https://github.com/stablyai/orca/releases/download/v1.4.306/orca-macos-x64.dmg"},
    {"browser_download_url": "https://github.com/stablyai/orca/releases/download/v1.4.306/orca-macos-arm64.dmg"},
    {"browser_download_url": "https://github.com/stablyai/orca/releases/download/v1.4.306/orca-windows-setup.exe"},
    {"browser_download_url": "https://github.com/stablyai/orca/releases/download/v1.4.306/orca-windows-setup-arm64.exe"},
    {"browser_download_url": "https://github.com/stablyai/orca/releases/download/v1.4.306/orca-linux-arm64.AppImage"}
  ]
}`

func TestOrcaFromJSONPerPlatform(t *testing.T) {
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
	for _, c := range cases {
		v, url, err := orcaFromJSON([]byte(orcaFixture), c.goos, c.goarch)
		if err != nil {
			t.Fatalf("%s/%s: %v", c.goos, c.goarch, err)
		}
		if v != "v1.4.306" {
			t.Fatalf("%s/%s 版本 = %q", c.goos, c.goarch, v)
		}
		if !strings.HasSuffix(url, c.suffix) {
			t.Errorf("%s/%s 应选中 %s,实际 %s", c.goos, c.goarch, c.suffix, url)
		}
	}
	if _, _, err := orcaFromJSON([]byte(orcaFixture), "plan9", "amd64"); err == nil {
		t.Fatal("没有构建的平台应当报错")
	}
}

const zcodeFixture = `
<a href="https://cdn-zcode.z.ai/zcode/electron/releases/4.1.2/linux-arm64/ZCode-4.1.2-linux-arm64.deb">a</a>
<a href="https://cdn-zcode.z.ai/zcode/electron/releases/4.2.0/linux-arm64/ZCode-4.2.0-linux-arm64.deb">b</a>
<a href="https://cdn-zcode.z.ai/zcode/electron/releases/4.2.0/linux-x64/ZCode-4.2.0-linux-x64.deb">c</a>
<a href="https://cdn-zcode.z.ai/zcode/electron/releases/4.2.0/macos-arm64/ZCode-4.2.0-mac-arm64.dmg">d</a>
<a href="https://cdn-zcode.z.ai/zcode/electron/releases/4.2.0/macos-x64/ZCode-4.2.0-mac-x64.dmg">e</a>
<a href="https://cdn-zcode.z.ai/zcode/electron/releases/4.2.0/windows-arm64/ZCode-4.2.0-win-arm64.exe">f</a>
<a href="https://cdn-zcode.z.ai/zcode/electron/releases/4.2.0/windows-x64/ZCode-4.2.0-win-x64.exe">g</a>
`

func TestZcodeFromHTMLPerPlatform(t *testing.T) {
	cases := []struct {
		goos, goarch, suffix string
	}{
		{"linux", "amd64", "linux-x64/ZCode-4.2.0-linux-x64.deb"},
		{"linux", "arm64", "linux-arm64/ZCode-4.2.0-linux-arm64.deb"},
		{"darwin", "amd64", "macos-x64/ZCode-4.2.0-mac-x64.dmg"},
		{"darwin", "arm64", "macos-arm64/ZCode-4.2.0-mac-arm64.dmg"},
		{"windows", "amd64", "windows-x64/ZCode-4.2.0-win-x64.exe"},
		{"windows", "arm64", "windows-arm64/ZCode-4.2.0-win-arm64.exe"},
	}
	for _, c := range cases {
		v, url, err := zcodeFromHTML([]byte(zcodeFixture), c.goos, c.goarch)
		if err != nil {
			t.Fatalf("%s/%s: %v", c.goos, c.goarch, err)
		}
		if v != "4.2.0" {
			t.Fatalf("%s/%s 应取最大版本,实际 %s", c.goos, c.goarch, v)
		}
		if !strings.HasSuffix(url, c.suffix) {
			t.Errorf("%s/%s 地址应为 %s,实际 %s", c.goos, c.goarch, c.suffix, url)
		}
	}
	if _, _, err := zcodeFromHTML([]byte("<html></html>"), "linux", "arm64"); err == nil {
		t.Fatal("页面没有对应安装包时应当报错")
	}
	if _, _, err := zcodeFromHTML([]byte(zcodeFixture), "plan9", "amd64"); err == nil {
		t.Fatal("没有构建的平台应当报错")
	}
}

func TestSemverState(t *testing.T) {
	cases := []struct {
		cur, latest string
		want        State
	}{
		{"0.177.0", "0.177.3", StateUpgradable},
		{"2.1.301", "2.1.346", StateUpgradable},
		{"2.9.0", "2.10.0", StateUpgradable},
		{"0.2.2-rc.5", "0.2.2-rc.5", StateUpToDate},
		{"0.8.2", "0.8.8", StateUpgradable},
		{"1.4.304", "1.4.306", StateUpgradable},
		{"4.2.0-11320", "4.2.0", StateUpToDate},
		{"0.2.2-rc.5", "0.2.2", StateUpgradable},
		{"1.0.0", "1.0.0-rc.1", StateUpToDate},
		{"codex-cli 0.177.0", "0.177.3", StateUpgradable},
		{"2.1.301 (Claude Code)", "2.1.346", StateUpgradable},
		{"v1.4.304", "v1.4.306", StateUpgradable},
	}
	for _, c := range cases {
		if got := semverState(c.cur, c.latest); got != c.want {
			t.Errorf("semverState(%q, %q) = %v, want %v", c.cur, c.latest, got, c.want)
		}
	}
}

// A version with an epoch compares the epoch first, and the rest of the
// version when the epochs are equal.
func TestSemverStateWithEpoch(t *testing.T) {
	cases := []struct {
		cur, latest string
		want        State
	}{
		{"1:1.2.3", "1:1.2.4", StateUpgradable},
		{"1:1.2.4", "1:1.2.3", StateUpToDate},
		{"1:2.0.0", "2.0.1", StateUpToDate},
		{"2.0.1", "1:2.0.0", StateUpgradable},
		{"1:1.2.3", "1:1.2.3", StateUpToDate},
		{"1.0.0", "1.0.0", StateUpToDate},
		{"1:1.2.3", "1:1.2.3", StateUpToDate},
		{"1:abc", "1:abc", StateUnknown},
		{"1:x.y", "1:a.b", StateUnknown},
		{"abc", "1.0.0", StateUnknown},
	}
	for _, c := range cases {
		if got := semverState(c.cur, c.latest); got != c.want {
			t.Errorf("semverState(%q, %q) = %v, want %v", c.cur, c.latest, got, c.want)
		}
	}
}

// installedVersion has to follow the test hook for the platform, otherwise
// the darwin and windows branches are never reached.
func TestInstalledVersionFollowsPlatform(t *testing.T) {
	ctx := context.Background()
	appName := "upagt-no-such-app"

	bin := t.TempDir()
	script := filepath.Join(bin, "dpkg-query")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho 1.2.3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	old := runtimeGOOS
	t.Cleanup(func() { runtimeGOOS = old })

	runtimeGOOS = func() string { return "darwin" }
	if _, err := installedVersion(ctx, "upagt-no-such-pkg", appName); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("darwin 上没有该应用时应返回 ErrNotInstalled,实际 %v", err)
	}

	runtimeGOOS = func() string { return "windows" }
	if _, err := installedVersion(ctx, "upagt-no-such-pkg", appName); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("windows 上没有该应用时应返回 ErrNotInstalled,实际 %v", err)
	}

	runtimeGOOS = func() string { return "linux" }
	got, err := installedVersion(ctx, "upagt-no-such-pkg", appName)
	if err != nil {
		t.Fatalf("linux 分支应走 dpkg-query: %v", err)
	}
	if got != "1.2.3" {
		t.Fatalf("linux 分支应读到 dpkg-query 的版本,实际 %q", got)
	}
}

func TestProxiedOnlyForGitHubDownloads(t *testing.T) {
	o := Opts{GHProxy: "https://ghfast.top"}
	if got := proxied(o, "https://github.com/x/y.deb"); got != "https://ghfast.top/https://github.com/x/y.deb" {
		t.Fatalf("下载链接应加前缀,实际 %s", got)
	}
	if got := proxied(o, "https://api.github.com/repos/x/y/releases/latest"); got != "https://api.github.com/repos/x/y/releases/latest" {
		t.Fatalf("API 地址不应加前缀,实际 %s", got)
	}
	if got := proxied(Opts{}, "https://github.com/x/y.deb"); got != "https://github.com/x/y.deb" {
		t.Fatalf("未设置代理时不应改动,实际 %s", got)
	}
	if got := proxied(Opts{GHProxy: "https://ghfast.top/"}, "https://github.com/x/y.deb"); got != "https://ghfast.top/https://github.com/x/y.deb" {
		t.Fatalf("代理地址已带斜杠时不应重复,实际 %s", got)
	}
}

func TestRegistryIsSortedAndComplete(t *testing.T) {
	want := []string{"chatgpt", "claude", "claude-desktop", "codex", "comfyui", "comfyui-desktop", "dsh", "kimi", "kimi-desktop", "mcode", "mcode-desktop", "orca", "pi", "zcode"}
	if len(All) != len(want) {
		t.Fatalf("注册表有 %d 个 agent,应为 %d 个", len(All), len(want))
	}
	for i, name := range want {
		if All[i].Name != name {
			t.Fatalf("注册表第 %d 项是 %s,应为 %s", i, All[i].Name, name)
		}
		if a, ok := Lookup(name); !ok || a.Name != name {
			t.Fatalf("Lookup(%s) 失败", name)
		}
	}
	if _, ok := Lookup("hermes"); ok {
		t.Fatal("hermes 不应再出现在注册表里")
	}
}

func TestDesktopAgentsAreRegistered(t *testing.T) {
	for _, name := range []string{"chatgpt", "claude-desktop", "comfyui-desktop", "kimi-desktop", "mcode-desktop"} {
		a, ok := Lookup(name)
		if !ok {
			t.Fatalf("Lookup(%s) 失败", name)
		}
		if a.Current == nil || a.Latest == nil || a.Upgrade == nil {
			t.Fatalf("%s 缺少探测或升级函数", name)
		}
	}
}

// TestChatgptAndClaudeDesktopPlatforms checks that the two apt based
// desktop entries declare six platforms and that the manifest agrees with
// the registry.
func TestChatgptAndClaudeDesktopPlatforms(t *testing.T) {
	m := readManifestFile(t)
	six := []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64", "windows/arm64"}
	for _, name := range []string{"chatgpt", "claude-desktop"} {
		a, ok := Lookup(name)
		if !ok {
			t.Fatalf("找不到 %s", name)
		}
		entry, ok := m.Agents[name]
		if !ok {
			t.Fatalf("agents.json 里没有 %s", name)
		}
		if len(entry.Platforms) != len(six) {
			t.Errorf("%s 在 agents.json 里有 %d 个平台,应为 %d 个", name, len(entry.Platforms), len(six))
		}
		for _, p := range six {
			if ok, _ := m.Supports(name, p); !ok {
				t.Errorf("%s 在 %s 上应当支持", name, p)
			}
		}
		listed := false
		for _, p := range six {
			if p == Platform() {
				listed = true
			}
		}
		if got := a.Supported(Opts{Manifest: m}); got != listed {
			t.Errorf("%s 在 %s 上的 Supported = %v,应为 %v", name, Platform(), got, listed)
		}
	}
}

func TestDesktopAgentAptRepos(t *testing.T) {
	dir := t.TempDir()
	oldEtc, oldKeyring := aptEtcDir, aptKeyringDir
	aptEtcDir = filepath.Join(dir, "etc")
	aptKeyringDir = filepath.Join(dir, "keyrings")
	t.Cleanup(func() { aptEtcDir, aptKeyringDir = oldEtc, oldKeyring })

	repo := claudeDesktopRepo()
	if repo.KeyPath != filepath.Join(aptKeyringDir, "claude-desktop-archive-keyring.asc") {
		t.Errorf("KeyPath = %q", repo.KeyPath)
	}
	if repo.ListPath != filepath.Join(aptEtcDir, "sources.list.d", "claude-desktop.list") {
		t.Errorf("ListPath = %q", repo.ListPath)
	}
	if repo.Package != "claude-desktop" {
		t.Errorf("Package = %q", repo.Package)
	}
	if repo.Fingerprint != "31DDDE24DDFAB679F42D7BD2BAA929FF1A7ECACE" {
		t.Errorf("Fingerprint = %q", repo.Fingerprint)
	}
	if repo.KeyURL != "https://downloads.claude.ai/claude-desktop/key.asc" {
		t.Errorf("KeyURL = %q", repo.KeyURL)
	}
	if chatgptRepo.KeyURL != "" {
		t.Errorf("chatgpt 的 deb 自带签名源,KeyURL 应为空,实际 %q", chatgptRepo.KeyURL)
	}
	if chatgptRepo.Package != "chatgpt" {
		t.Errorf("chatgpt Package = %q", chatgptRepo.Package)
	}
	want := "https://persistent.oaistatic.com/codex-app-prod/linux/deb/dists/stable/main/binary-amd64/Packages"
	if got := aptIndexURL(chatgptRepo, "amd64"); got != want {
		t.Errorf("chatgpt 索引地址 = %q,应为 %q", got, want)
	}
}

// readManifestFile parses the agents.json that ships with the repository.
func readManifestFile(t *testing.T) *manifest.Manifest {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("..", "..", "agents.json"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := manifest.Parse(body)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestRegistryMatchesManifest keeps the registry and the platform matrix from
// drifting apart.
func TestRegistryMatchesManifest(t *testing.T) {
	m := readManifestFile(t)
	for _, a := range All {
		if _, ok := m.Agents[a.Name]; !ok {
			t.Errorf("注册表里的 %s 在 agents.json 里没有条目", a.Name)
		}
	}
	tplOnly := map[string]bool{"agy": true, "antigravity": true}
	for name := range m.Agents {
		if _, ok := Lookup(name); !ok && !tplOnly[name] {
			t.Errorf("agents.json 里的 %s 在注册表里没有条目", name)
		}
	}
}

func TestTemplateOnlyAgentsPlatforms(t *testing.T) {
	m := readManifestFile(t)
	six := []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64", "windows/arm64"}
	for _, p := range six {
		if ok, known := m.Supports("agy", p); !ok || !known {
			t.Errorf("agy 在 %s 上应当支持,实际 %v %v", p, ok, known)
		}
	}
	if len(m.Agents["antigravity"].Platforms) != 2 {
		t.Fatalf("antigravity 应只列 2 个平台,实际 %v", m.Agents["antigravity"].Platforms)
	}
	for _, p := range []string{"linux/amd64", "linux/arm64"} {
		if ok, _ := m.Supports("antigravity", p); !ok {
			t.Errorf("antigravity 在 %s 上应当支持", p)
		}
	}
	for _, p := range []string{"darwin/amd64", "darwin/arm64", "windows/amd64", "windows/arm64"} {
		if ok, _ := m.Supports("antigravity", p); ok {
			t.Errorf("antigravity 在 %s 上应当不支持", p)
		}
	}
	a := Agent{Name: "antigravity"}
	swapPlatform(t, "darwin", "arm64")
	if a.Supported(Opts{Manifest: m}) {
		t.Fatal("模拟 darwin/arm64 时 antigravity 应判为不支持")
	}
	swapPlatform(t, "linux", "arm64")
	if !a.Supported(Opts{Manifest: m}) {
		t.Fatal("linux/arm64 上 antigravity 应判为支持")
	}
}

// TestDownloadDesktopPlatforms checks that the three download desktop entries
// declare the platforms they really ship and that every declared platform
// outside Linux has an install package.
func TestDownloadDesktopPlatforms(t *testing.T) {
	m := readManifestFile(t)
	cases := []struct {
		name        string
		supported   []string
		unsupported []string
	}{
		{
			name:      "chatgpt",
			supported: []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64", "windows/arm64"},
		},
		{
			name:      "claude-desktop",
			supported: []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64", "windows/arm64"},
		},
		{
			name:        "comfyui-desktop",
			supported:   []string{"linux/amd64", "linux/arm64", "darwin/arm64", "windows/amd64", "windows/arm64"},
			unsupported: []string{"darwin/amd64"},
		},
		{
			name:        "kimi-desktop",
			supported:   []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64"},
			unsupported: []string{"windows/arm64"},
		},
		{
			name:        "mcode-desktop",
			supported:   []string{"darwin/amd64", "darwin/arm64", "windows/amd64", "windows/arm64"},
			unsupported: []string{"linux/amd64", "linux/arm64"},
		},
	}
	for _, c := range cases {
		a, ok := Lookup(c.name)
		if !ok {
			t.Fatalf("注册表里找不到 %s", c.name)
		}
		if a.Name != c.name {
			t.Fatalf("Lookup(%s) 返回了 %s", c.name, a.Name)
		}
		entry, ok := m.Agents[c.name]
		if !ok {
			t.Fatalf("agents.json 里没有 %s", c.name)
		}
		if len(entry.Platforms) != len(c.supported) {
			t.Errorf("%s 在 agents.json 里有 %d 个平台,应为 %d 个", c.name, len(entry.Platforms), len(c.supported))
		}
		for _, p := range c.supported {
			if ok, _ := m.Supports(c.name, p); !ok {
				t.Errorf("%s 在 %s 上应当支持", c.name, p)
			}
		}
		for _, p := range c.unsupported {
			if ok, _ := m.Supports(c.name, p); ok {
				t.Errorf("%s 在 %s 上应当不支持", c.name, p)
			}
		}
	}
}

// TestDownloadDesktopAssetsCoverManifest checks that every platform outside
// Linux that the manifest declares has a package in the address table.
func TestDownloadDesktopAssetsCoverManifest(t *testing.T) {
	m := readManifestFile(t)
	for name := range m.Agents {
		entry := m.Agents[name]
		for _, p := range entry.Platforms {
			if strings.HasPrefix(p, "linux/") {
				continue
			}
			parts := strings.SplitN(p, "/", 2)
			if len(parts) != 2 {
				t.Fatalf("平台写法不对: %s", p)
			}
			switch name {
			case "chatgpt":
				if _, _, ok := chatgptDesktopAsset(parts[0], parts[1]); !ok {
					t.Errorf("chatgpt 没有 %s 的安装包", p)
				}
			case "claude-desktop":
				if _, _, ok := claudeDesktopAsset(parts[0], parts[1]); !ok {
					t.Errorf("claude-desktop 没有 %s 的安装包", p)
				}
			case "comfyui-desktop":
				if _, _, ok := comfyDesktopAsset(parts[0], parts[1]); !ok {
					t.Errorf("comfyui-desktop 没有 %s 的安装包", p)
				}
			case "kimi-desktop":
				if _, _, ok := kimiDesktopAsset(parts[0], parts[1]); !ok {
					t.Errorf("kimi-desktop 没有 %s 的安装包", p)
				}
			case "mcode-desktop":
				if _, _, ok := mcodeDesktopAsset(mcodeDesktopBase, "1.0.0", parts[0], parts[1]); !ok {
					t.Errorf("mcode-desktop 没有 %s 的安装包", p)
				}
			}
		}
	}
}

func TestContainsToken(t *testing.T) {
	list := "@deepseek-ai/dsh-subprocess-local,koffi,node-pty"
	if !containsToken(list, "node-pty") || !containsToken(list, "koffi") {
		t.Fatal("应能找到已有条目")
	}
	if containsToken(list, "node") || containsToken(list, "@moonshot-ai/kimi-code") {
		t.Fatal("不应把子串当成条目")
	}
}

func TestUnsupportedPlatformBlocksProbeAndUpgrade(t *testing.T) {
	m := &manifest.Manifest{Agents: map[string]manifest.Entry{
		"codex": {Platforms: []string{"plan9/amd64"}},
	}}
	o := Opts{Manifest: m, Out: io.Discard}
	a, ok := Lookup("codex")
	if !ok {
		t.Fatal("找不到 codex")
	}
	if a.Supported(o) {
		t.Fatal("清单未列出的平台应判为不支持")
	}
	cur, latest, st, err := Evaluate(context.Background(), a, o)
	if err != nil || cur != "" || latest != "" || st != StateUnsupported {
		t.Fatalf("Evaluate = %q %q %v %v,应为空与 StateUnsupported", cur, latest, st, err)
	}
	if err := a.UpgradeChecked(context.Background(), o); err == nil {
		t.Fatal("不支持的平台应拒绝升级")
	}
	if st.String() != "不支持" {
		t.Fatalf("状态文案 = %s", st.String())
	}
}

func TestSupportedPlatformPasses(t *testing.T) {
	m := &manifest.Manifest{Agents: map[string]manifest.Entry{
		"codex": {Platforms: []string{Platform()}},
	}}
	a, _ := Lookup("codex")
	if !a.Supported(Opts{Manifest: m}) {
		t.Fatalf("清单列出的平台 %s 应判为支持", Platform())
	}
	if !a.Supported(Opts{}) {
		t.Fatal("没有清单时应默认可用")
	}
}

func TestInstallAssetDryRun(t *testing.T) {
	ctx := context.Background()
	var buf bytes.Buffer
	o := Opts{DryRun: true, Out: &buf, GHProxy: "https://ghfast.top"}
	if err := installAsset(ctx, o, "https://github.com/x/y.deb"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "https://ghfast.top/https://github.com/x/y.deb") {
		t.Fatalf("deb 下载应带代理前缀:%s", buf.String())
	}
	buf.Reset()
	if err := installAsset(ctx, o, "https://cdn-zcode.z.ai/a/ZCode-4.2.0-win-x64.exe"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "/S") {
		t.Fatalf("exe 应静默安装:%s", buf.String())
	}
	buf.Reset()
	if err := installAsset(ctx, o, "https://cdn-zcode.z.ai/a/ZCode-4.2.0-mac-arm64.dmg"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "hdiutil attach") {
		t.Fatalf("dmg 应挂载后拷贝:%s", buf.String())
	}
	if err := installAsset(ctx, o, "https://x/y.tar.gz"); err == nil {
		t.Fatal("未知类型应报错")
	}
}

func TestActionFor(t *testing.T) {
	cases := []struct {
		state    State
		want     Action
		wantText string
	}{
		{StateUnknown, ActionUnknown, "未知"},
		{StateNotInstalled, ActionInstall, "新装"},
		{StateUpToDate, ActionUpdate, "更新"},
		{StateUpgradable, ActionUpdate, "更新"},
		{StateUnsupported, ActionUnsupported, "不支持"},
	}
	for _, c := range cases {
		got := ActionFor(c.state)
		if got != c.want {
			t.Errorf("ActionFor(%v) = %v, want %v", c.state, got, c.want)
		}
		if got.String() != c.wantText {
			t.Errorf("ActionFor(%v).String() = %q, want %q", c.state, got.String(), c.wantText)
		}
	}
}

func TestMcodeNotInstalledDryRun(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("仅在 linux 验证未安装走 install.sh")
	}
	t.Setenv("PATH", t.TempDir())
	var buf bytes.Buffer
	o := Opts{DryRun: true, Out: &buf}
	if err := mcodeAgent.Upgrade(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "https://filecdn.minimax.chat/public/install.sh") {
		t.Fatalf("linux 未安装 mcode 应打印 install.sh,实际: %s", buf.String())
	}
}

func TestUpgradeVerified(t *testing.T) {
	ctx := context.Background()

	t.Run("probe error", func(t *testing.T) {
		probeErr := errors.New("native binary missing")
		a := Agent{
			Name:    "fake",
			Current: func(context.Context) (string, error) { return "", probeErr },
			Latest:  func(context.Context, Opts) (string, error) { return "2.0.0", nil },
			Upgrade: func(context.Context, Opts) error { return nil },
		}
		err := a.UpgradeVerified(ctx, Opts{Out: io.Discard})
		if err == nil {
			t.Fatal("升级后探测报错时应当返回错误")
		}
		if !errors.Is(err, probeErr) {
			t.Fatalf("应包装原始探测错误,实际: %v", err)
		}
		if !strings.Contains(err.Error(), "升级后版本探测失败") {
			t.Fatalf("错误文案缺少提示,实际: %v", err)
		}
	})

	t.Run("still upgradable", func(t *testing.T) {
		a := Agent{
			Name:    "fake",
			Current: func(context.Context) (string, error) { return "1.0.0", nil },
			Latest:  func(context.Context, Opts) (string, error) { return "2.0.0", nil },
			Upgrade: func(context.Context, Opts) error { return nil },
		}
		err := a.UpgradeVerified(ctx, Opts{Out: io.Discard})
		if err == nil {
			t.Fatal("升级后仍是旧版本时应当返回错误")
		}
		msg := err.Error()
		for _, want := range []string{"1.0.0", "2.0.0", StateUpgradable.String(), "升级命令已返回成功,但版本没有变化"} {
			if !strings.Contains(msg, want) {
				t.Fatalf("错误文案应包含 %q,实际: %s", want, msg)
			}
		}
	})

	t.Run("not installed", func(t *testing.T) {
		a := Agent{
			Name:    "fake",
			Current: func(context.Context) (string, error) { return "", ErrNotInstalled },
			Latest:  func(context.Context, Opts) (string, error) { return "2.0.0", nil },
			Upgrade: func(context.Context, Opts) error { return nil },
		}
		err := a.UpgradeVerified(ctx, Opts{Out: io.Discard})
		if err == nil {
			t.Fatal("升级后仍未安装时应当返回错误")
		}
		msg := err.Error()
		for _, want := range []string{"2.0.0", StateNotInstalled.String(), "升级命令已返回成功,但版本没有变化"} {
			if !strings.Contains(msg, want) {
				t.Fatalf("错误文案应包含 %q,实际: %s", want, msg)
			}
		}
	})

	t.Run("up to date", func(t *testing.T) {
		cur := "1.0.0"
		a := Agent{
			Name:    "fake",
			Current: func(context.Context) (string, error) { return cur, nil },
			Latest:  func(context.Context, Opts) (string, error) { return "2.0.0", nil },
			Upgrade: func(context.Context, Opts) error {
				cur = "2.0.0"
				return nil
			},
		}
		if err := a.UpgradeVerified(ctx, Opts{Out: io.Discard}); err != nil {
			t.Fatalf("升级到最新后应返回 nil,实际: %v", err)
		}
	})

	t.Run("dry run skips verification", func(t *testing.T) {
		probed := false
		a := Agent{
			Name: "fake",
			Current: func(context.Context) (string, error) {
				probed = true
				return "", errors.New("should not probe")
			},
			Latest:  func(context.Context, Opts) (string, error) { return "2.0.0", nil },
			Upgrade: func(context.Context, Opts) error { return nil },
		}
		if err := a.UpgradeVerified(ctx, Opts{DryRun: true, Out: io.Discard}); err != nil {
			t.Fatalf("DryRun 应跳过校验返回 nil,实际: %v", err)
		}
		if probed {
			t.Fatal("DryRun 不应触发升级后版本探测")
		}
	})

	t.Run("unsupported platform", func(t *testing.T) {
		m := &manifest.Manifest{Agents: map[string]manifest.Entry{
			"fake": {Platforms: []string{"plan9/amd64"}},
		}}
		called := false
		a := Agent{
			Name:    "fake",
			Current: func(context.Context) (string, error) { return "2.0.0", nil },
			Latest:  func(context.Context, Opts) (string, error) { return "2.0.0", nil },
			Upgrade: func(context.Context, Opts) error {
				called = true
				return nil
			},
		}
		o := Opts{Manifest: m, Out: io.Discard}
		checkedErr := a.UpgradeChecked(ctx, o)
		verifiedErr := a.UpgradeVerified(ctx, o)
		if verifiedErr == nil || checkedErr == nil || verifiedErr.Error() != checkedErr.Error() {
			t.Fatalf("平台不支持时应返回与 UpgradeChecked 相同的错误: got=%v want=%v", verifiedErr, checkedErr)
		}
		if called {
			t.Fatal("平台不支持时不应执行 Upgrade")
		}
	})

	t.Run("upgrade error short-circuits", func(t *testing.T) {
		upErr := errors.New("install failed")
		probed := false
		a := Agent{
			Name: "fake",
			Current: func(context.Context) (string, error) {
				probed = true
				return "1.0.0", nil
			},
			Latest:  func(context.Context, Opts) (string, error) { return "2.0.0", nil },
			Upgrade: func(context.Context, Opts) error { return upErr },
		}
		err := a.UpgradeVerified(ctx, Opts{Out: io.Discard})
		if !errors.Is(err, upErr) {
			t.Fatalf("Upgrade 出错时应直接返回原错,实际: %v", err)
		}
		if probed {
			t.Fatal("Upgrade 出错时不应触发升级后版本探测")
		}
	})
}

func TestNpmAllowScriptsDryRun(t *testing.T) {
	ctx := context.Background()

	var claudeBuf bytes.Buffer
	if err := claudeAgent.Upgrade(ctx, Opts{DryRun: true, Out: &claudeBuf}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(claudeBuf.String(), "--allow-scripts=@anthropic-ai/claude-code") {
		t.Fatalf("claude 演练命令应包含 --allow-scripts=@anthropic-ai/claude-code,实际: %s", claudeBuf.String())
	}

	var codexBuf bytes.Buffer
	if err := codexAgent.Upgrade(ctx, Opts{DryRun: true, Out: &codexBuf}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(codexBuf.String(), "--allow-scripts") {
		t.Fatalf("codex 演练命令不应包含 --allow-scripts,实际: %s", codexBuf.String())
	}
}

func TestInteractive(t *testing.T) {
	ctx := context.Background()
	binName := func(base string) string {
		if runtime.GOOS == "windows" {
			return base + ".exe"
		}
		return base
	}

	t.Run("mcode installed", func(t *testing.T) {
		dir := evalTempDir(t)
		writeTestFile(t, filepath.Join(dir, binName("mcode")), "#!/bin/sh\nexit 0\n", 0o755)
		t.Setenv("PATH", dir)
		if mcodeAgent.Interactive == nil || !mcodeAgent.Interactive(ctx, Opts{}) {
			t.Fatal("mcode 已安装时 Interactive 应为 true")
		}
		if mcodeAgent.Interactive(ctx, Opts{DryRun: true}) {
			t.Fatal("DryRun 时 mcode 的 Interactive 应为 false")
		}
	})

	t.Run("mcode absent", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		if mcodeAgent.Interactive == nil || mcodeAgent.Interactive(ctx, Opts{}) {
			t.Fatal("mcode 未安装时 Interactive 应为 false")
		}
	})

	t.Run("pi absent", func(t *testing.T) {
		empty := t.TempDir()
		t.Setenv("PATH", empty)
		t.Setenv("HOME", empty)
		t.Setenv("USERPROFILE", empty)
		t.Setenv("PI_MANAGED_INSTALL_ROOT", "")
		t.Setenv("PI_CODING_AGENT_DIR", "")
		if piAgent.Interactive == nil || !piAgent.Interactive(ctx, Opts{}) {
			t.Fatal("pi 未安装时 Interactive 应为 true")
		}
		if piAgent.Interactive(ctx, Opts{DryRun: true}) {
			t.Fatal("DryRun 时 pi 的 Interactive 应为 false")
		}
	})

	t.Run("pi installed", func(t *testing.T) {
		dir := evalTempDir(t)
		writeTestFile(t, filepath.Join(dir, binName("pi")), "#!/bin/sh\nexit 0\n", 0o755)
		t.Setenv("PATH", dir)
		if piAgent.Interactive == nil || piAgent.Interactive(ctx, Opts{}) {
			t.Fatal("pi 已安装时 Interactive 应为 false")
		}
	})
}

func TestRunPassesStdin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 无 cat 命令")
	}
	ctx := context.Background()

	var buf bytes.Buffer
	if err := run(ctx, Opts{In: strings.NewReader("hi"), Out: &buf}, "cat"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "hi") {
		t.Fatalf("run 应把 Opts.In 传给子进程,实际输出: %q", buf.String())
	}

	buf.Reset()
	if err := runShell(ctx, Opts{In: strings.NewReader("shell-hi"), Out: &buf}, "cat"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "shell-hi") {
		t.Fatalf("runShell 应把 Opts.In 传给子进程,实际输出: %q", buf.String())
	}
}

func TestSudoNeedsPassword(t *testing.T) {
	if runtime.GOOS == "windows" {
		if SudoNeedsPassword() {
			t.Fatal("Windows 上 SudoNeedsPassword 应返回 false")
		}
		return
	}

	t.Run("no password needed", func(t *testing.T) {
		dir := evalTempDir(t)
		writeTestFile(t, filepath.Join(dir, "sudo"), "#!/bin/sh\nexit 0\n", 0o755)
		t.Setenv("PATH", dir)
		if SudoNeedsPassword() {
			t.Fatal("sudo -n true 成功时应返回 false")
		}
	})

	t.Run("password needed", func(t *testing.T) {
		dir := evalTempDir(t)
		writeTestFile(t, filepath.Join(dir, "sudo"), "#!/bin/sh\nexit 1\n", 0o755)
		t.Setenv("PATH", dir)
		if !SudoNeedsPassword() {
			t.Fatal("sudo -n true 失败时应返回 true")
		}
	})
}
