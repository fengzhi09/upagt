package agent

import (
	"bytes"
	"context"
	"io"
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
	want := []string{"claude", "codex", "comfyui", "dsh", "kimi", "mcode", "orca", "pi", "zcode"}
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
