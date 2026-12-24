package agent

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fengzhi09/upagt/internal/manifest"
)

func TestElectronVersion(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"plain", "version: 1.7.0\nfiles:\n  - url: KimiCode-linux-amd64.deb\n", "1.7.0"},
		{"single quoted", "version: '3.1.26'\npath: a.dmg\n", "3.1.26"},
		{"double quoted", "version: \"3.1.26\"\npath: a.dmg\n", "3.1.26"},
		{"windows manifest", "version: 1.7.0\nreleaseDate: '2025-01-01T00:00:00.000Z'\nsha512: abc\n", "1.7.0"},
		{"no version field", "path: a.dmg\nsha512: abc\n", ""},
		{"indented version is not top level", "files:\n  version: 9.9.9\n", ""},
		{"empty value", "version:\n", ""},
	}
	for _, c := range cases {
		got, err := electronVersion([]byte(c.body))
		if c.want == "" {
			if err == nil {
				t.Errorf("%s: 应当报错,实际得到 %q", c.name, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got != c.want {
			t.Errorf("%s: electronVersion = %q,应为 %q", c.name, got, c.want)
		}
	}
}

func TestComfyDesktopAsset(t *testing.T) {
	cases := []struct {
		goos, goarch, url, kind string
		ok                      bool
	}{
		{"darwin", "arm64", "https://dl.todesktop.com/241130tqe9q3y", "dmg", true},
		{"windows", "amd64", "https://dl.todesktop.com/241130tqe9q3y", "exe", true},
		{"windows", "arm64", "https://dl.todesktop.com/241130tqe9q3y", "exe", true},
		{"linux", "amd64", "", "", false},
		{"linux", "arm64", "", "", false},
		{"darwin", "amd64", "", "", false},
	}
	for _, c := range cases {
		url, kind, ok := comfyDesktopAsset(c.goos, c.goarch)
		if ok != c.ok {
			t.Errorf("comfyDesktopAsset(%s/%s) ok = %v,应为 %v", c.goos, c.goarch, ok, c.ok)
			continue
		}
		if !ok {
			continue
		}
		if url != c.url || kind != c.kind {
			t.Errorf("comfyDesktopAsset(%s/%s) = %q %q,应为 %q %q", c.goos, c.goarch, url, kind, c.url, c.kind)
		}
	}
}

func TestKimiDesktopAsset(t *testing.T) {
	const base = "https://code.kimi.com/kimi-code/desktop"
	cases := []struct {
		goos, goarch, url, kind string
		ok                      bool
	}{
		{"linux", "amd64", base + "/download/KimiCode-linux-amd64.deb", "deb", true},
		{"darwin", "amd64", base + "/download/KimiCode-mac-x64.dmg", "dmg", true},
		{"darwin", "arm64", base + "/download/KimiCode-mac-arm64.dmg", "dmg", true},
		{"windows", "amd64", base + "/download/KimiCode-win-x64.exe", "exe", true},
		{"linux", "arm64", "", "", false},
		{"windows", "arm64", "", "", false},
	}
	for _, c := range cases {
		url, kind, ok := kimiDesktopAsset(c.goos, c.goarch)
		if ok != c.ok {
			t.Errorf("kimiDesktopAsset(%s/%s) ok = %v,应为 %v", c.goos, c.goarch, ok, c.ok)
			continue
		}
		if !ok {
			continue
		}
		if url != c.url || kind != c.kind {
			t.Errorf("kimiDesktopAsset(%s/%s) = %q %q,应为 %q %q", c.goos, c.goarch, url, kind, c.url, c.kind)
		}
	}
}

func TestMcodeDesktopAsset(t *testing.T) {
	const base = "https://filecdn.minimax.chat/public/minimax-agent-prod/release"
	cases := []struct {
		goos, goarch, url, kind string
		ok                      bool
	}{
		{"darwin", "amd64", base + "/MiniMax%20Code-3.1.26.dmg", "dmg", true},
		{"darwin", "arm64", base + "/MiniMax%20Code-3.1.26-arm64.dmg", "dmg", true},
		{"windows", "amd64", base + "/MiniMax%20Code%20Setup%203.1.26-x64.exe", "exe", true},
		{"windows", "arm64", base + "/MiniMax%20Code%20Setup%203.1.26-arm64.exe", "exe", true},
		{"linux", "amd64", "", "", false},
		{"linux", "arm64", "", "", false},
	}
	for _, c := range cases {
		url, kind, ok := mcodeDesktopAsset(base, "3.1.26", c.goos, c.goarch)
		if ok != c.ok {
			t.Errorf("mcodeDesktopAsset(%s/%s) ok = %v,应为 %v", c.goos, c.goarch, ok, c.ok)
			continue
		}
		if !ok {
			continue
		}
		if url != c.url || kind != c.kind {
			t.Errorf("mcodeDesktopAsset(%s/%s) = %q %q,应为 %q %q", c.goos, c.goarch, url, kind, c.url, c.kind)
		}
	}
}

func TestInstallURLDryRun(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		kind string
		want string
	}{
		{"deb", "apt-get install"},
		{"dmg", "hdiutil attach"},
		{"exe", "/S"},
		{"msix", "Add-AppxPackage"},
	}
	for _, c := range cases {
		var buf bytes.Buffer
		if err := installURL(ctx, Opts{DryRun: true, Out: &buf}, "https://example.com/a", c.kind); err != nil {
			t.Fatalf("%s: %v", c.kind, err)
		}
		if !strings.Contains(buf.String(), c.want) {
			t.Errorf("%s 应打印 %s,实际: %s", c.kind, c.want, buf.String())
		}
	}
	var buf bytes.Buffer
	if err := installURL(ctx, Opts{DryRun: true, Out: &buf}, "https://example.com/a", "tar.gz"); err == nil {
		t.Fatal("不认识的 kind 应当报错")
	}
}

func TestCheckDownloadKind(t *testing.T) {
	if err := checkDownloadKind("dmg", "Comfy Desktop 1.2.5 - arm64.dmg", "https://dl.todesktop.com/241130tqe9q3y"); err != nil {
		t.Fatalf("服务器给的文件名以 dmg 结尾时应通过: %v", err)
	}
	if err := checkDownloadKind("exe", "Comfy Desktop Setup 1.2.5 - Build 2612089j3jd34zh.exe", "https://dl.todesktop.com/241130tqe9q3y"); err != nil {
		t.Fatalf("服务器给的文件名以 exe 结尾时应通过: %v", err)
	}
	if err := checkDownloadKind("dmg", "Comfy Desktop Setup 1.2.5 - Build 2612089j3jd34zh.exe", "https://dl.todesktop.com/241130tqe9q3y"); err == nil {
		t.Fatal("文件类型不符时应当报错")
	}
	if err := checkDownloadKind("dmg", "", "https://dl.comfy.org/Comfy-1.2.5-arm64.dmg?token=1"); err != nil {
		t.Fatalf("带查询参数的地址应通过: %v", err)
	}
	if err := checkDownloadKind("dmg", "", "https://dl.todesktop.com/241130tqe9q3y"); err == nil {
		t.Fatal("地址与文件名都没有后缀时应当报错")
	}
}

func TestServedFileName(t *testing.T) {
	resp := &http.Response{Header: http.Header{}}
	resp.Header.Set("Content-Disposition", "attachment; filename=\"Comfy Desktop 1.2.5 - arm64.dmg\"")
	if got := servedFileName(resp, "https://dl.todesktop.com/241130tqe9q3y"); got != "Comfy Desktop 1.2.5 - arm64.dmg" {
		t.Fatalf("servedFileName = %q", got)
	}
	resp.Header.Del("Content-Disposition")
	if got := servedFileName(resp, "https://cdn.kimi.com/kimi-code/desktop/download/KimiCode-linux-amd64.deb"); got != "KimiCode-linux-amd64.deb" {
		t.Fatalf("没有 Content-Disposition 时应取 URL 末段,实际 %q", got)
	}
}

func TestDesktopUpgradeUsesManifestURL(t *testing.T) {
	swapPlatform(t, "linux", "amd64")
	m := &manifest.Manifest{Agents: map[string]manifest.Entry{
		"kimi-desktop":  {URL: "https://example.com/KimiCode-linux-amd64.deb"},
		"mcode-desktop": {URL: "https://example.com/MiniMax%20Code-3.1.26.dmg"},
	}}
	ctx := context.Background()
	var buf bytes.Buffer
	o := Opts{DryRun: true, Out: &buf, Manifest: m}
	if err := kimiDesktopAgent.Upgrade(ctx, o); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "apt-get install") {
		t.Fatalf("清单给出的 deb 应走 apt 安装,实际: %s", buf.String())
	}
	buf.Reset()
	if err := mcodeDesktopAgent.Upgrade(ctx, o); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "hdiutil attach") {
		t.Fatalf("清单给出的 dmg 应走挂载安装,实际: %s", buf.String())
	}
}

func TestUpgradeVerifiedLatestUnknown(t *testing.T) {
	a := Agent{
		Name:    "fake",
		Current: func(context.Context) (string, error) { return "1.0.0", nil },
		Latest:  func(context.Context, Opts) (string, error) { return "", ErrLatestUnknown },
		Upgrade: func(context.Context, Opts) error { return nil },
	}
	var buf bytes.Buffer
	if err := a.UpgradeVerified(context.Background(), Opts{Out: &buf}); err != nil {
		t.Fatalf("没有版本接口时不应算失败,实际: %v", err)
	}
	out := buf.String()
	for _, want := range []string{"没有可查询的最新版本接口", "已按官方渠道安装最新包", "1.0.0"} {
		if !strings.Contains(out, want) {
			t.Fatalf("提示应包含 %q,实际: %s", want, out)
		}
	}
}

func TestUpgradeVerifiedKeepsOtherProbeErrors(t *testing.T) {
	latestErr := errors.New("network down")
	a := Agent{
		Name:    "fake",
		Current: func(context.Context) (string, error) { return "1.0.0", nil },
		Latest:  func(context.Context, Opts) (string, error) { return "", latestErr },
		Upgrade: func(context.Context, Opts) error { return nil },
	}
	err := a.UpgradeVerified(context.Background(), Opts{Out: io.Discard})
	if err == nil {
		t.Fatal("普通探测错误仍应报错")
	}
	if !errors.Is(err, latestErr) {
		t.Fatalf("应包装原始探测错误,实际: %v", err)
	}
}

func TestChatgptDesktopAsset(t *testing.T) {
	cases := []struct {
		goos, goarch, url, kind string
		ok                      bool
	}{
		{"darwin", "amd64", "https://persistent.oaistatic.com/codex-app-prod/ChatGPT.dmg", "dmg", true},
		{"darwin", "arm64", "https://persistent.oaistatic.com/codex-app-prod/ChatGPT.dmg", "dmg", true},
		{"windows", "amd64", "https://persistent.oaistatic.com/codex-app-prod/ChatGPT-x64.msix", "msix", true},
		{"windows", "arm64", "https://persistent.oaistatic.com/codex-app-prod/ChatGPT-arm64.msix", "msix", true},
		{"linux", "amd64", "", "", false},
		{"linux", "arm64", "", "", false},
	}
	for _, c := range cases {
		url, kind, ok := chatgptDesktopAsset(c.goos, c.goarch)
		if ok != c.ok {
			t.Errorf("chatgptDesktopAsset(%s/%s) ok = %v,应为 %v", c.goos, c.goarch, ok, c.ok)
			continue
		}
		if !ok {
			continue
		}
		if url != c.url || kind != c.kind {
			t.Errorf("chatgptDesktopAsset(%s/%s) = %q %q,应为 %q %q", c.goos, c.goarch, url, kind, c.url, c.kind)
		}
	}
}

func TestClaudeDesktopAsset(t *testing.T) {
	cases := []struct {
		goos, goarch, url, kind string
		ok                      bool
	}{
		{"darwin", "amd64", "https://claude.ai/api/desktop/darwin/universal/dmg/latest/redirect", "dmg", true},
		{"darwin", "arm64", "https://claude.ai/api/desktop/darwin/universal/dmg/latest/redirect", "dmg", true},
		{"windows", "amd64", "https://claude.ai/api/desktop/win32/x64/setup/latest/redirect", "exe", true},
		{"windows", "arm64", "https://claude.ai/api/desktop/win32/arm64/setup/latest/redirect", "exe", true},
		{"linux", "amd64", "", "", false},
		{"linux", "arm64", "", "", false},
	}
	for _, c := range cases {
		url, kind, ok := claudeDesktopAsset(c.goos, c.goarch)
		if ok != c.ok {
			t.Errorf("claudeDesktopAsset(%s/%s) ok = %v,应为 %v", c.goos, c.goarch, ok, c.ok)
			continue
		}
		if !ok {
			continue
		}
		if url != c.url || kind != c.kind {
			t.Errorf("claudeDesktopAsset(%s/%s) = %q %q,应为 %q %q", c.goos, c.goarch, url, kind, c.url, c.kind)
		}
	}
}

func TestAppxVersionWithoutPowerShell(t *testing.T) {
	if _, err := appxVersion(context.Background(), "OpenAI.Codex"); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("没有 powershell 时应返回 ErrNotInstalled,实际: %v", err)
	}
}

func TestInstallDownloadedDryRun(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		kind string
		want string
	}{
		{"deb", "apt-get install"},
		{"dmg", "hdiutil attach"},
		{"exe", "/S"},
		{"msix", "Add-AppxPackage"},
	}
	for _, c := range cases {
		var buf bytes.Buffer
		if err := installDownloaded(ctx, Opts{DryRun: true, Out: &buf}, "/tmp/upagt-file."+c.kind, c.kind); err != nil {
			t.Fatalf("%s: %v", c.kind, err)
		}
		if !strings.Contains(buf.String(), c.want) {
			t.Errorf("%s 应打印 %s,实际: %s", c.kind, c.want, buf.String())
		}
	}
	var buf bytes.Buffer
	if err := installDownloaded(ctx, Opts{DryRun: true, Out: &buf}, "/tmp/upagt-file.tar.gz", "tar.gz"); err == nil {
		t.Fatal("不认识的 kind 应当报错")
	}
}

// TestInstallDryRunText locks the printed plan of the four installers, so the
// refactor into installDownloaded does not change a printed line.
func TestInstallDryRunText(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		run  func(Opts) error
		want string
	}{
		{
			name: "deb",
			run:  func(o Opts) error { return installDeb(ctx, o, "https://example.com/a.deb") },
			want: "$ curl -fL -o <临时文件>.deb https://example.com/a.deb\n" +
				"$ sudo apt-get install -y --allow-downgrades <临时文件>.deb\n",
		},
		{
			name: "dmg",
			run:  func(o Opts) error { return installMacDmg(ctx, o, "https://example.com/a.dmg") },
			want: "$ curl -fL -o <临时文件>.dmg https://example.com/a.dmg\n" +
				"$ hdiutil attach -nobrowse -quiet <临时文件>.dmg\n" +
				"$ cp -R <挂载点>/*.app /Applications\n" +
				"$ hdiutil detach <挂载点>\n",
		},
		{
			name: "exe",
			run:  func(o Opts) error { return installWindowsExe(ctx, o, "https://example.com/a.exe") },
			want: "$ curl -fL -o <临时文件>.exe https://example.com/a.exe\n" +
				"$ <临时文件>.exe /S\n",
		},
		{
			name: "msix",
			run:  func(o Opts) error { return installMsix(ctx, o, "https://example.com/a.msix") },
			want: "$ curl -fL -o <临时文件>.msix https://example.com/a.msix\n" +
				"$ powershell -NoProfile -Command \"Add-AppxPackage -Path <临时文件>.msix\"\n",
		},
	}
	for _, c := range cases {
		var buf bytes.Buffer
		if err := c.run(Opts{DryRun: true, Out: &buf}); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if buf.String() != c.want {
			t.Errorf("%s 的演练输出变了:\n实际: %q\n应为: %q", c.name, buf.String(), c.want)
		}
	}
}

// swapPlatform makes the process look like it runs on another platform for
// the rest of the test.
func swapPlatform(t *testing.T, goos, goarch string) {
	t.Helper()
	oldGOOS, oldGOARCH := runtimeGOOS, runtimeGOARCH
	t.Cleanup(func() { runtimeGOOS, runtimeGOARCH = oldGOOS, oldGOARCH })
	runtimeGOOS = func() string { return goos }
	runtimeGOARCH = func() string { return goarch }
}

// roundTripFunc turns a function into an http.RoundTripper.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// stubAptIndex answers every request with one apt Packages index, so the apt
// channels can be read without touching the network.
func stubAptIndex(t *testing.T, body string) {
	t.Helper()
	old := httpClient
	httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     http.Header{},
			Request:    req,
		}, nil
	})}
	t.Cleanup(func() { httpClient = old })
}

func TestChatgptLatestPerPlatform(t *testing.T) {
	ctx := context.Background()
	stubAptIndex(t, "Package: chatgpt\nVersion: 1.2.3\nArchitecture: amd64\n"+
		"Filename: pool/main/c/chatgpt/chatgpt_1.2.3_amd64.deb\nSize: 100000\n")
	swapPlatform(t, "linux", "amd64")
	v, err := chatgptAgent.Latest(ctx, Opts{Out: io.Discard})
	if err != nil {
		t.Fatalf("linux 分支应读到 apt 索引: %v", err)
	}
	if v != "1.2.3" {
		t.Fatalf("linux 分支 Latest = %q,应为 1.2.3", v)
	}
	for _, goos := range []string{"darwin", "windows"} {
		swapPlatform(t, goos, "amd64")
		v, err := chatgptAgent.Latest(ctx, Opts{Out: io.Discard})
		if !errors.Is(err, ErrLatestUnknown) {
			t.Errorf("%s: Latest 应返回 ErrLatestUnknown,实际 %q %v", goos, v, err)
		}
		if v != "" {
			t.Errorf("%s: Latest 应返回空版本,实际 %q", goos, v)
		}
	}
}

func TestClaudeDesktopLatestPerPlatform(t *testing.T) {
	ctx := context.Background()
	stubAptIndex(t, "Package: claude-desktop\nVersion: 19.9903.1\nArchitecture: amd64\n"+
		"Filename: pool/main/c/claude-desktop/claude-desktop_19.9903.1_amd64.deb\nSize: 101000\n")
	swapPlatform(t, "linux", "amd64")
	v, err := claudeDesktopAgent.Latest(ctx, Opts{Out: io.Discard})
	if err != nil {
		t.Fatalf("linux 分支应读到 apt 索引: %v", err)
	}
	if v != "19.9903.1" {
		t.Fatalf("linux 分支 Latest = %q,应为 19.9903.1", v)
	}
	for _, goos := range []string{"darwin", "windows"} {
		swapPlatform(t, goos, "amd64")
		v, err := claudeDesktopAgent.Latest(ctx, Opts{Out: io.Discard})
		if !errors.Is(err, ErrLatestUnknown) {
			t.Errorf("%s: Latest 应返回 ErrLatestUnknown,实际 %q %v", goos, v, err)
		}
		if v != "" {
			t.Errorf("%s: Latest 应返回空版本,实际 %q", goos, v)
		}
	}
}

func TestChatgptUpgradePerPlatform(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		goos, goarch, url, want string
	}{
		{"darwin", "amd64", "https://persistent.oaistatic.com/codex-app-prod/ChatGPT.dmg", "hdiutil attach"},
		{"darwin", "arm64", "https://persistent.oaistatic.com/codex-app-prod/ChatGPT.dmg", "hdiutil attach"},
		{"windows", "amd64", "https://persistent.oaistatic.com/codex-app-prod/ChatGPT-x64.msix", "Add-AppxPackage"},
		{"windows", "arm64", "https://persistent.oaistatic.com/codex-app-prod/ChatGPT-arm64.msix", "Add-AppxPackage"},
	}
	for _, c := range cases {
		swapPlatform(t, c.goos, c.goarch)
		var buf bytes.Buffer
		if err := chatgptAgent.Upgrade(ctx, Opts{DryRun: true, Out: &buf}); err != nil {
			t.Fatalf("%s/%s: %v", c.goos, c.goarch, err)
		}
		out := buf.String()
		if !strings.Contains(out, c.url) {
			t.Errorf("%s/%s 应下载 %s,实际: %s", c.goos, c.goarch, c.url, out)
		}
		if !strings.Contains(out, c.want) {
			t.Errorf("%s/%s 应打印 %s,实际: %s", c.goos, c.goarch, c.want, out)
		}
	}
}

func TestClaudeDesktopUpgradePerPlatform(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		goos, goarch, url, want string
	}{
		{"darwin", "amd64", "https://claude.ai/api/desktop/darwin/universal/dmg/latest/redirect", "hdiutil attach"},
		{"darwin", "arm64", "https://claude.ai/api/desktop/darwin/universal/dmg/latest/redirect", "hdiutil attach"},
		{"windows", "amd64", "https://claude.ai/api/desktop/win32/x64/setup/latest/redirect", "/S"},
		{"windows", "arm64", "https://claude.ai/api/desktop/win32/arm64/setup/latest/redirect", "/S"},
	}
	for _, c := range cases {
		swapPlatform(t, c.goos, c.goarch)
		var buf bytes.Buffer
		if err := claudeDesktopAgent.Upgrade(ctx, Opts{DryRun: true, Out: &buf}); err != nil {
			t.Fatalf("%s/%s: %v", c.goos, c.goarch, err)
		}
		out := buf.String()
		if !strings.Contains(out, c.url) {
			t.Errorf("%s/%s 应下载 %s,实际: %s", c.goos, c.goarch, c.url, out)
		}
		if !strings.Contains(out, c.want) {
			t.Errorf("%s/%s 应打印 %s,实际: %s", c.goos, c.goarch, c.want, out)
		}
	}
}

// TestComfyDesktopUpgradeDownloadsOnce checks that the macOS and Windows
// channels fetch the big file a single time and install that very file.
func TestComfyDesktopUpgradeDownloadsOnce(t *testing.T) {
	cases := []struct {
		goos, goarch, kind, served string
	}{
		{"darwin", "arm64", "dmg", "Comfy Desktop 1.2.5 - arm64.dmg"},
		{"windows", "amd64", "exe", "Comfy Desktop Setup 1.2.5 - Build 2612089j3jd34zh.exe"},
	}
	for _, c := range cases {
		goos, goarch, kind, served := c.goos, c.goarch, c.kind, c.served
		oldDownload, oldInstall := downloadAsFunc, installDownloadedFunc
		t.Cleanup(func() { downloadAsFunc, installDownloadedFunc = oldDownload, oldInstall })
		swapPlatform(t, goos, goarch)
		downloads := 0
		var gotPath, gotKind string
		downloadAsFunc = func(ctx context.Context, url, pattern, ua string, progress func(downloadProgress)) (downloaded, error) {
			downloads++
			return downloaded{Path: "/tmp/upagt-comfy-1", Name: served, FinalURL: url}, nil
		}
		installDownloadedFunc = func(ctx context.Context, o Opts, path, k string) error {
			gotPath, gotKind = path, k
			return nil
		}
		if err := comfyuiDesktopAgent.Upgrade(context.Background(), Opts{Out: io.Discard}); err != nil {
			t.Fatalf("%s/%s: %v", goos, goarch, err)
		}
		if downloads != 1 {
			t.Errorf("%s/%s 下载了 %d 次,应为 1 次", goos, goarch, downloads)
		}
		if gotPath != "/tmp/upagt-comfy-1" {
			t.Errorf("%s/%s 装的不是下载到的文件:%q", goos, goarch, gotPath)
		}
		if gotKind != kind {
			t.Errorf("%s/%s 安装的 kind = %q,应为 %q", goos, goarch, gotKind, kind)
		}
	}
}

// TestComfyDesktopUpgradeRejectsWrongFileKind checks that a file of the wrong
// type is not installed and that the manual download page is named.
func TestComfyDesktopUpgradeRejectsWrongFileKind(t *testing.T) {
	oldDownload, oldInstall := downloadAsFunc, installDownloadedFunc
	t.Cleanup(func() { downloadAsFunc, installDownloadedFunc = oldDownload, oldInstall })
	swapPlatform(t, "darwin", "arm64")
	downloadAsFunc = func(ctx context.Context, url, pattern, ua string, progress func(downloadProgress)) (downloaded, error) {
		return downloaded{Path: "/tmp/upagt-comfy-1", Name: "Comfy Desktop 1.2.5 - arm64.AppImage", FinalURL: url}, nil
	}
	installed := false
	installDownloadedFunc = func(ctx context.Context, o Opts, path, kind string) error {
		installed = true
		return nil
	}
	err := comfyuiDesktopAgent.Upgrade(context.Background(), Opts{Out: io.Discard})
	if err == nil {
		t.Fatal("文件类型不符时应当报错")
	}
	if !strings.Contains(err.Error(), comfyDownloadPage) {
		t.Errorf("报错应给出下载页 %s,实际: %v", comfyDownloadPage, err)
	}
	if installed {
		t.Error("文件类型不符时不应安装")
	}
}

// stubProcesses makes the process lookup report the given processes,
// whatever the agent's patterns are.
func stubProcesses(t *testing.T, procs []process) {
	t.Helper()
	old := runningProcessesFn
	runningProcessesFn = func(Session) []process { return procs }
	t.Cleanup(func() { runningProcessesFn = old })
}

// stubTerminate replaces the termination action, so no test ever signals a
// real process. It returns the slice the action was called with.
func stubTerminate(t *testing.T) *[]process {
	t.Helper()
	old := terminateProcessesFn
	called := &[]process{}
	terminateProcessesFn = func(procs []process) error {
		*called = append(*called, procs...)
		return nil
	}
	t.Cleanup(func() { terminateProcessesFn = old })
	return called
}

// TestTerminateProcessesFailsWhenProcessStays checks that a process which
// ignores the request fails the install instead of being killed.
func TestTerminateProcessesFailsWhenProcessStays(t *testing.T) {
	oldSignal, oldAlive, oldTimeout := signalTermFn, processAliveFn, terminateTimeout
	oldReused := processReusedFn
	t.Cleanup(func() {
		signalTermFn, processAliveFn, terminateTimeout = oldSignal, oldAlive, oldTimeout
		processReusedFn = oldReused
	})
	processReusedFn = func(process) bool { return false }
	signalled := 0
	signalTermFn = func(int) error {
		signalled++
		return nil
	}
	processAliveFn = func(int) bool { return true }
	terminateTimeout = 20 * time.Millisecond

	err := terminateProcesses([]process{{PID: 4321, Args: "/usr/lib/chatgpt/ChatGPT"}})
	if err == nil {
		t.Fatal("进程没有退出时应当报错")
	}
	if !strings.Contains(err.Error(), "终止失败") {
		t.Fatalf("错误应当说明终止失败,得到 %v", err)
	}
	if signalled == 0 {
		t.Error("应当先发过终止信号")
	}
}

// TestTerminateProcessesSucceedsWhenProcessLeaves checks that an app which
// leaves lets the install continue.
func TestTerminateProcessesSucceedsWhenProcessLeaves(t *testing.T) {
	oldSignal, oldAlive, oldReused := signalTermFn, processAliveFn, processReusedFn
	t.Cleanup(func() { signalTermFn, processAliveFn, processReusedFn = oldSignal, oldAlive, oldReused })
	processReusedFn = func(process) bool { return false }
	signalTermFn = func(int) error { return nil }
	processAliveFn = func(int) bool { return false }
	if err := terminateProcesses([]process{{PID: 4321, Args: "/usr/lib/chatgpt/ChatGPT"}}); err != nil {
		t.Fatalf("进程退出后应当继续,得到 %v", err)
	}
}

// TestDesktopNeedsTerminal checks that a desktop app needs the terminal
// exactly when sudo is going to ask for a password, never in a dry run.
func TestDesktopNeedsTerminal(t *testing.T) {
	if desktopNeedsTerminal(Opts{DryRun: true}) {
		t.Error("演练时不应要终端")
	}
	if got, want := desktopNeedsTerminal(Opts{}), SudoNeedsPassword(); got != want {
		t.Errorf("非演练时是否要终端 = %v,应为 %v", got, want)
	}
}

// TestRunningAppPatterns checks the patterns of every desktop channel.
func TestRunningAppPatterns(t *testing.T) {
	cases := []struct {
		name    string
		pattern func(string) []string
		linux   []string
		darwin  []string
	}{
		{"chatgpt", chatgptRunningPatterns,
			[]string{"/usr/lib/chatgpt/ChatGPT", "/usr/lib/chatgpt/resources/codex", "!--type="},
			[]string{"/Applications/ChatGPT.app"}},
		{"claude-desktop", claudeDesktopRunningPatterns,
			[]string{"/usr/lib/claude-desktop/claude-desktop", "!--type="},
			[]string{"/Applications/Claude.app"}},
		{"comfyui-desktop", func(goos string) []string { return runningPatterns(comfyDesktopRunningPattern(goos)) },
			[]string{"/opt/Comfy Desktop"}, []string{"/Applications/Comfy Desktop.app"}},
		{"kimi-desktop", func(goos string) []string { return runningPatterns(kimiDesktopRunningPattern(goos, "amd64")) },
			[]string{"/opt/Kimi Code"}, []string{"/Applications/Kimi Code.app"}},
		{"mcode-desktop", func(goos string) []string { return runningPatterns(mcodeDesktopRunningPattern(goos)) },
			nil, []string{"/Applications/MiniMax Code.app"}},
	}
	for _, c := range cases {
		for goos, want := range map[string][]string{"linux": c.linux, "darwin": c.darwin} {
			if got := c.pattern(goos); !slices.Equal(got, want) {
				t.Errorf("%s 的 %s pattern = %q,应为 %q", c.name, goos, got, want)
			}
		}
		if got := c.pattern("windows"); got != nil {
			t.Errorf("%s 的 windows pattern 应为空,得到 %q", c.name, got)
		}
	}
	if got := runningPatterns(kimiDesktopRunningPattern("linux", "arm64")); got != nil {
		t.Errorf("kimi-desktop 的 linux/arm64 pattern 应为空,得到 %q", got)
	}
}

// TestInstallURLChecksDownloadedKind checks that a file of another type than
// the channel expects is not installed.
func TestInstallURLChecksDownloadedKind(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/app.dmg" {
			w.Header().Set("Content-Disposition", "attachment; filename=\"Comfy Desktop 1.2.5 - arm64.dmg\"")
		} else {
			w.Header().Set("Content-Disposition", "attachment; filename=\"Comfy Desktop 1.2.5 - arm64.exe\"")
		}
		io.WriteString(w, "payload")
	}))
	defer srv.Close()
	oldInstall := installDownloadedFunc
	t.Cleanup(func() { installDownloadedFunc = oldInstall })
	var gotKind string
	installDownloadedFunc = func(ctx context.Context, o Opts, path, kind string) error {
		gotKind = kind
		return nil
	}
	if err := installURL(context.Background(), Opts{Out: io.Discard}, srv.URL+"/app.dmg", "dmg"); err != nil {
		t.Fatalf("文件名正确时应当安装,得到 %v", err)
	}
	if gotKind != "dmg" {
		t.Fatalf("安装的 kind = %q,应为 dmg", gotKind)
	}
	gotKind = ""
	err := installURL(context.Background(), Opts{Out: io.Discard}, srv.URL+"/app.exe", "dmg")
	if err == nil {
		t.Fatal("文件类型不符时应当报错")
	}
	if gotKind != "" {
		t.Error("文件类型不符时不应安装")
	}
}

// TestDesktopChannelsDownloadOnce checks that the desktop channels fetch the
// file a single time and install that very file.
func TestDesktopChannelsDownloadOnce(t *testing.T) {
	cases := []struct {
		name  string
		agent Agent
	}{
		{"chatgpt", chatgptAgent},
		{"claude-desktop", claudeDesktopAgent},
		{"comfyui-desktop", comfyuiDesktopAgent},
		{"kimi-desktop", kimiDesktopAgent},
	}
	oldDownload, oldInstall := downloadAsFunc, installDownloadedFunc
	t.Cleanup(func() { downloadAsFunc, installDownloadedFunc = oldDownload, oldInstall })
	for _, c := range cases {
		swapPlatform(t, "darwin", "arm64")
		downloads, installs := 0, 0
		var gotPath string
		downloadAsFunc = func(ctx context.Context, url, pattern, ua string, progress func(downloadProgress)) (downloaded, error) {
			downloads++
			return downloaded{Path: "/tmp/upagt-one", Name: "app.dmg", FinalURL: url}, nil
		}
		installDownloadedFunc = func(ctx context.Context, o Opts, path, kind string) error {
			installs++
			gotPath = path
			return nil
		}
		if err := c.agent.Upgrade(context.Background(), Opts{Out: io.Discard}); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if downloads != 1 {
			t.Errorf("%s 下载了 %d 次,应为 1 次", c.name, downloads)
		}
		if installs != 1 {
			t.Errorf("%s 安装了 %d 次,应为 1 次", c.name, installs)
		}
		if gotPath != "/tmp/upagt-one" {
			t.Errorf("%s 装的不是下载到的文件:%q", c.name, gotPath)
		}
	}
}

// TestClaudeDesktopErrorNamesDownloadPage checks that a failed download of
// the macOS or Windows build points at the official download page.
func TestClaudeDesktopErrorNamesDownloadPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	oldDownload := downloadAsFunc
	t.Cleanup(func() { downloadAsFunc = oldDownload })
	downloadAsFunc = func(ctx context.Context, url, pattern, ua string, progress func(downloadProgress)) (downloaded, error) {
		_, err := fetch(ctx, srv.URL, ua)
		return downloaded{}, err
	}
	for _, goos := range []string{"darwin", "windows"} {
		swapPlatform(t, goos, "arm64")
		err := claudeDesktopAgent.Upgrade(context.Background(), Opts{Out: io.Discard})
		if err == nil {
			t.Fatalf("%s: 403 时应当报错", goos)
		}
		if !strings.Contains(err.Error(), claudeDownloadPage) {
			t.Errorf("%s: 报错应给出下载页 %s,实际: %v", goos, claudeDownloadPage, err)
		}
		if !strings.Contains(err.Error(), "403") {
			t.Errorf("%s: 报错应保留原始的 403,实际: %v", goos, err)
		}
	}
}
