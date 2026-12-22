package agent

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAptIndexURL(t *testing.T) {
	chatgpt := aptRepo{
		URI:       "https://persistent.oaistatic.com/codex-app-prod/linux/deb",
		Suite:     "stable",
		Component: "main",
	}
	got := aptIndexURL(chatgpt, "arm64")
	want := "https://persistent.oaistatic.com/codex-app-prod/linux/deb/dists/stable/main/binary-arm64/Packages"
	if got != want {
		t.Fatalf("aptIndexURL = %q, 期望 %q", got, want)
	}
	claude := aptRepo{
		URI:       "https://downloads.claude.ai/claude-desktop/apt/stable",
		Suite:     "stable",
		Component: "main",
	}
	got = aptIndexURL(claude, "amd64")
	want = "https://downloads.claude.ai/claude-desktop/apt/stable/dists/stable/main/binary-amd64/Packages"
	if got != want {
		t.Fatalf("aptIndexURL = %q, 期望 %q", got, want)
	}
}

const claudePackages = `Package: claude-desktop
Version: 19.9902.0
Architecture: amd64
Filename: pool/main/c/claude-desktop/claude-desktop_19.9902.0_amd64.deb
Size: 100000

Package: claude-desktop
Version: 19.9903.1
Architecture: amd64
Filename: pool/main/c/claude-desktop/claude-desktop_19.9903.1_amd64.deb
Size: 101000

Package: other-package
Version: 99.0.0
Architecture: amd64
Filename: pool/main/o/other-package/other-package_99.0.0_amd64.deb
Size: 1
`

func TestParseAptPackagesTakesNewest(t *testing.T) {
	version, filename, _, err := parseAptPackages([]byte(claudePackages), "claude-desktop")
	if err != nil {
		t.Fatalf("parseAptPackages 报错: %v", err)
	}
	if version != "19.9903.1" {
		t.Fatalf("version = %q, 期望 19.9903.1", version)
	}
	if filename != "pool/main/c/claude-desktop/claude-desktop_19.9903.1_amd64.deb" {
		t.Fatalf("filename = %q", filename)
	}
}

func TestParseAptPackagesIgnoresOtherPackages(t *testing.T) {
	version, filename, _, err := parseAptPackages([]byte(claudePackages), "not-installed")
	if err == nil {
		t.Fatalf("包名不存在时应当报错,得到 version %q", version)
	}
	if !strings.Contains(err.Error(), "not-installed") {
		t.Fatalf("错误信息里应当带包名,得到 %v", err)
	}
	if filename != "" {
		t.Fatalf("出错时 filename 应为空,得到 %q", filename)
	}
}

func TestParseAptPackagesEpochWins(t *testing.T) {
	body := `Package: claude-desktop
Version: 2.0.1
Filename: pool/main/c/claude-desktop/claude-desktop_2.0.1_amd64.deb

Package: claude-desktop
Version: 1:2.0.0
Filename: pool/main/c/claude-desktop/claude-desktop_1%3a2.0.0_amd64.deb
`
	version, filename, _, err := parseAptPackages([]byte(body), "claude-desktop")
	if err != nil {
		t.Fatalf("parseAptPackages 报错: %v", err)
	}
	if version != "1:2.0.0" {
		t.Fatalf("version = %q, 期望 1:2.0.0", version)
	}
	if filename != "pool/main/c/claude-desktop/claude-desktop_1%3a2.0.0_amd64.deb" {
		t.Fatalf("filename = %q", filename)
	}
}

func TestParseAptPackagesUnparsableOnly(t *testing.T) {
	body := `Package: claude-desktop
Version: not-a-version
Filename: pool/main/c/claude-desktop/claude-desktop_not-a-version_amd64.deb
`
	version, filename, _, err := parseAptPackages([]byte(body), "claude-desktop")
	if err == nil {
		t.Fatalf("只有不可解析版本时应当报错,得到 version %q", version)
	}
	if !strings.Contains(err.Error(), "claude-desktop") {
		t.Fatalf("错误信息里应当带包名,得到 %v", err)
	}
	if !strings.Contains(err.Error(), "not-a-version") {
		t.Fatalf("错误信息里应当带解析不了的版本号,得到 %v", err)
	}
	if !strings.Contains(err.Error(), "--manifest") {
		t.Fatalf("错误信息里应当提示可以用 --manifest 覆盖版本,得到 %v", err)
	}
	if filename != "" {
		t.Fatalf("出错时 filename 应为空,得到 %q", filename)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写入 %s 失败: %v", path, err)
	}
}

func TestAptSourceEnabled(t *testing.T) {
	dir := t.TempDir()
	listDir := filepath.Join(dir, "sources.list.d")
	writeFile(t, filepath.Join(listDir, "claude-desktop.list"),
		"deb [arch=amd64 signed-by=/usr/share/keyrings/claude-desktop-archive-keyring.asc] https://downloads.claude.ai/claude-desktop/apt/stable stable main\n")
	if !aptSourceEnabled(dir, "https://downloads.claude.ai/claude-desktop/apt/stable") {
		t.Fatal(".list 里的源应当被认出来")
	}
	if aptSourceEnabled(dir, "https://example.com/other") {
		t.Fatal("uri 不匹配时不应为 true")
	}

	sourcesDir := t.TempDir()
	writeFile(t, filepath.Join(sourcesDir, "sources.list.d", "claude-desktop.sources"),
		"Types: deb\nURIs: https://downloads.claude.ai/claude-desktop/apt/stable\nSuites: stable\n")
	if !aptSourceEnabled(sourcesDir, "https://downloads.claude.ai/claude-desktop/apt/stable") {
		t.Fatal(".sources 里的源应当被认出来")
	}

	saveDir := t.TempDir()
	writeFile(t, filepath.Join(saveDir, "sources.list.d", "claude-desktop.list.save"),
		"deb https://downloads.claude.ai/claude-desktop/apt/stable stable main\n")
	writeFile(t, filepath.Join(saveDir, "sources.list.d", "claude-desktop.list.distUpgrade"),
		"deb https://downloads.claude.ai/claude-desktop/apt/stable stable main\n")
	if aptSourceEnabled(saveDir, "https://downloads.claude.ai/claude-desktop/apt/stable") {
		t.Fatal(".save 与 .distUpgrade 不算已启用")
	}

	commentDir := t.TempDir()
	writeFile(t, filepath.Join(commentDir, "sources.list"),
		"# deb https://downloads.claude.ai/claude-desktop/apt/stable stable main\n")
	if aptSourceEnabled(commentDir, "https://downloads.claude.ai/claude-desktop/apt/stable") {
		t.Fatal("注释行不算已启用")
	}
}

func TestAptSourceLine(t *testing.T) {
	repo := aptRepo{
		URI:       "https://downloads.claude.ai/claude-desktop/apt/stable",
		Suite:     "stable",
		Component: "main",
		KeyPath:   "/usr/share/keyrings/claude-desktop-archive-keyring.asc",
	}
	got := aptSourceLine(repo, "amd64")
	want := "deb [arch=amd64 signed-by=/usr/share/keyrings/claude-desktop-archive-keyring.asc] https://downloads.claude.ai/claude-desktop/apt/stable stable main"
	if got != want {
		t.Fatalf("aptSourceLine = %q, 期望 %q", got, want)
	}
}

func TestFingerprintMatches(t *testing.T) {
	fps := []string{"31DDDE24DDFAB679F42D7BD2BAA929FF1A7ECACE"}
	if !fingerprintMatches(fps, "31DDDE24DDFAB679F42D7BD2BAA929FF1A7ECACE") {
		t.Fatal("指纹命中时应当为 true")
	}
	if fingerprintMatches(fps, "0000000000000000000000000000000000000000") {
		t.Fatal("指纹不命中时应当为 false")
	}
}

func claudeRepo() aptRepo {
	return aptRepo{
		URI:         "https://downloads.claude.ai/claude-desktop/apt/stable",
		Suite:       "stable",
		Component:   "main",
		Package:     "claude-desktop",
		KeyURL:      "https://downloads.claude.ai/claude-desktop/key.asc",
		KeyPath:     "/usr/share/keyrings/claude-desktop-archive-keyring.asc",
		ListPath:    "/etc/apt/sources.list.d/claude-desktop.list",
		Fingerprint: "31DDDE24DDFAB679F42D7BD2BAA929FF1A7ECACE",
	}
}

func TestEnsureAptSourceWithoutKey(t *testing.T) {
	repo := claudeRepo()
	repo.KeyURL = ""
	if err := ensureAptSource(context.Background(), Opts{Out: &bytes.Buffer{}}, repo); err != nil {
		t.Fatalf("没有 key 时应当直接返回,得到 %v", err)
	}
}

func TestEnsureAptSourceAlreadyEnabled(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "sources.list.d", "claude-desktop.list"),
		"deb https://downloads.claude.ai/claude-desktop/apt/stable stable main\n")
	old := aptEtcDir
	aptEtcDir = dir
	defer func() { aptEtcDir = old }()
	if err := ensureAptSource(context.Background(), Opts{Out: &bytes.Buffer{}}, claudeRepo()); err != nil {
		t.Fatalf("源已存在时应当直接返回,得到 %v", err)
	}
}

func TestEnsureAptSourceDryRun(t *testing.T) {
	old := aptEtcDir
	aptEtcDir = t.TempDir()
	defer func() { aptEtcDir = old }()
	oldGpg := gpgFingerprints
	gpgFingerprints = func(path string) ([]string, error) {
		t.Fatalf("DryRun 不该调用 gpgFingerprints,路径 %s", path)
		return nil, nil
	}
	defer func() { gpgFingerprints = oldGpg }()

	var buf bytes.Buffer
	repo := claudeRepo()
	if err := ensureAptSource(context.Background(), Opts{DryRun: true, Out: &buf}, repo); err != nil {
		t.Fatalf("DryRun 应当成功,得到 %v", err)
	}
	out := buf.String()
	for _, want := range []string{
		"$ curl -fL -o <临时文件> " + repo.KeyURL,
		"$ gpg --show-keys --with-colons <临时文件>",
		"$ sudo install -m 0644 <临时文件> " + repo.KeyPath,
		"$ sudo install -m 0644 <临时文件> " + repo.ListPath,
		"# 期望指纹 " + repo.Fingerprint,
		"# 源行 " + aptSourceLine(repo, runtimeGOARCH()),
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("输出里缺少 %q,实际输出:\n%s", want, out)
		}
	}
}

// TestParseAptPackagesSkipsUnparsableVersion checks the rule for a version
// the parser cannot read: it is skipped only when it can be proven older
// than the version that was picked. A newer or an incomparable odd version
// stops the index instead of being dropped without a word.
func TestParseAptPackagesSkipsUnparsableVersion(t *testing.T) {
	t.Run("能证明更旧的怪版本被静默跳过", func(t *testing.T) {
		body := "Package: claude-desktop\nVersion: 0:1.0.0~rc1-1\n" +
			"Filename: pool/main/c/claude-desktop/claude-desktop_0-1.0.0~rc1-1_amd64.deb\n" +
			"\nPackage: claude-desktop\nVersion: 1:1.0.1\n" +
			"Filename: pool/main/c/claude-desktop/claude-desktop_1-1.0.1_amd64.deb\n"
		version, filename, _, err := parseAptPackages([]byte(body), "claude-desktop")
		if err != nil {
			t.Fatalf("能证明更旧的怪版本不该报错: %v", err)
		}
		if version != "1:1.0.1" {
			t.Fatalf("version = %q, 期望 1:1.0.1", version)
		}
		wantFile := "pool/main/c/claude-desktop/claude-desktop_1-1.0.1_amd64.deb"
		if filename != wantFile {
			t.Fatalf("filename = %q, 期望 %q", filename, wantFile)
		}
	})
	t.Run("dpkg 判定更旧的怪版本被静默跳过", func(t *testing.T) {
		if _, err := exec.LookPath("dpkg"); err != nil {
			t.Skipf("本机没有 dpkg,无法证明怪版本更旧: %v", err)
		}
		body := "Package: claude-desktop\nVersion: 1.0.0~rc1-1\n" +
			"Filename: pool/main/c/claude-desktop/claude-desktop_1.0.0~rc1-1_amd64.deb\n" +
			"\nPackage: claude-desktop\nVersion: 1.0.1\n" +
			"Filename: pool/main/c/claude-desktop/claude-desktop_1.0.1_amd64.deb\n"
		version, filename, _, err := parseAptPackages([]byte(body), "claude-desktop")
		if err != nil {
			t.Fatalf("能证明更旧的怪版本不该报错: %v", err)
		}
		if version != "1.0.1" {
			t.Fatalf("version = %q, 期望 1.0.1", version)
		}
		wantFile := "pool/main/c/claude-desktop/claude-desktop_1.0.1_amd64.deb"
		if filename != wantFile {
			t.Fatalf("filename = %q, 期望 %q", filename, wantFile)
		}
	})
	t.Run("更新的怪版本报错", func(t *testing.T) {
		body := "Package: claude-desktop\nVersion: 1.0\n" +
			"Filename: pool/main/c/claude-desktop/claude-desktop_1.0_amd64.deb\n" +
			"\nPackage: claude-desktop\nVersion: 1.2.3.4\n" +
			"Filename: pool/main/c/claude-desktop/claude-desktop_1.2.3.4_amd64.deb\n"
		version, filename, _, err := parseAptPackages([]byte(body), "claude-desktop")
		if err == nil {
			t.Fatalf("更新的怪版本应当报错,得到 version %q", version)
		}
		if !strings.Contains(err.Error(), "1.2.3.4") {
			t.Fatalf("错误信息里应当带解析不了的版本号,得到 %v", err)
		}
		if !strings.Contains(err.Error(), "--manifest") {
			t.Fatalf("错误信息里应当提示可以用 --manifest 覆盖版本,得到 %v", err)
		}
		if filename != "" {
			t.Fatalf("出错时 filename 应为空,得到 %q", filename)
		}
	})
	t.Run("无法比较的怪版本报错", func(t *testing.T) {
		body := "Package: claude-desktop\nVersion: 1.0.1\n" +
			"Filename: pool/main/c/claude-desktop/claude-desktop_1.0.1_amd64.deb\n" +
			"\nPackage: claude-desktop\nVersion: not-a-version\n" +
			"Filename: pool/main/c/claude-desktop/claude-desktop_not-a-version_amd64.deb\n"
		version, filename, _, err := parseAptPackages([]byte(body), "claude-desktop")
		if err == nil {
			t.Fatalf("无法比较的怪版本应当报错,得到 version %q", version)
		}
		if !strings.Contains(err.Error(), "not-a-version") {
			t.Fatalf("错误信息里应当带解析不了的版本号,得到 %v", err)
		}
		if !strings.Contains(err.Error(), "--manifest") {
			t.Fatalf("错误信息里应当提示可以用 --manifest 覆盖版本,得到 %v", err)
		}
		if filename != "" {
			t.Fatalf("出错时 filename 应为空,得到 %q", filename)
		}
	})
	t.Run("危险文件名仍然直接报错", func(t *testing.T) {
		body := "Package: claude-desktop\nVersion: 0:1.0.0~rc1-1\n" +
			"Filename: pool/main/c/claude-desktop/claude-desktop_0-1.0.0~rc1-1_amd64.deb\n" +
			"\nPackage: claude-desktop\nVersion: 1.0.1\n" +
			"Filename: pool/main/c/../../evil.deb\n"
		_, _, _, err := parseAptPackages([]byte(body), "claude-desktop")
		if err == nil {
			t.Fatal("危险的文件名应当报错")
		}
		if !strings.Contains(err.Error(), "..") {
			t.Fatalf("错误信息里应当带文件名,得到 %v", err)
		}
	})
}

// TestParseAptPackagesRejectsUnsafeFilename checks that a pool path that
// could point outside the repository stops the index.
func TestParseAptPackagesRejectsUnsafeFilename(t *testing.T) {
	cases := []struct {
		name string
		file string
	}{
		{"父目录", "pool/main/c/../../evil.deb"},
		{"绝对路径", "/etc/passwd"},
	}
	for _, c := range cases {
		body := "Package: claude-desktop\nVersion: 19.9903.1\nFilename: " + c.file + "\n"
		_, _, _, err := parseAptPackages([]byte(body), "claude-desktop")
		if err == nil {
			t.Errorf("%s: 不安全的文件名应当报错", c.name)
			continue
		}
		if !strings.Contains(err.Error(), c.file) {
			t.Errorf("%s: 错误信息里应当带文件名,得到 %v", c.name, err)
		}
	}
}

// TestParseAptPackagesReturnsSHA256 checks that the checksum of the newest
// version comes out of the index.
func TestParseAptPackagesReturnsSHA256(t *testing.T) {
	body := "Package: claude-desktop\nVersion: 19.9903.1\n" +
		"Filename: pool/main/c/claude-desktop/claude-desktop_19.9903.1_amd64.deb\n" +
		"SHA256: 1111111111111111111111111111111111111111111111111111111111111111\n"
	version, filename, sha, err := parseAptPackages([]byte(body), "claude-desktop")
	if err != nil {
		t.Fatalf("parseAptPackages 报错: %v", err)
	}
	if version != "19.9903.1" {
		t.Fatalf("version = %q", version)
	}
	if filename != "pool/main/c/claude-desktop/claude-desktop_19.9903.1_amd64.deb" {
		t.Fatalf("filename = %q", filename)
	}
	if sha != "1111111111111111111111111111111111111111111111111111111111111111" {
		t.Fatalf("sha256 = %q", sha)
	}
}

// aptDebContent is the payload the pool deb tests download.
const aptDebContent = "deb payload"

// aptIndexWithSHA is a Packages index whose newest version carries the
// checksum of aptDebContent.
const aptIndexWithSHA = "Package: claude-desktop\nVersion: 19.9903.1\nArchitecture: amd64\n" +
	"Filename: pool/main/c/claude-desktop/claude-desktop_19.9903.1_amd64.deb\nSize: 101000\n" +
	"SHA256: 5b257e5b6dfaf5dc8a2ee6f01d444b06b736df4711d619e3fca9bc4e42746ecf\n"

// aptTestRepo is the repository of the pool deb tests. It carries no key, so
// no source is written.
func aptTestRepo() aptRepo {
	repo := claudeRepo()
	repo.KeyURL = ""
	return repo
}

// stubAptInstalledVersion stands in for the dpkg database.
func stubAptInstalledVersion(t *testing.T, version string) {
	t.Helper()
	old := aptInstalledVersion
	aptInstalledVersion = func(ctx context.Context, pkg string) (string, error) {
		if version == "" {
			return "", errors.New("没有安装")
		}
		return version, nil
	}
	t.Cleanup(func() { aptInstalledVersion = old })
}

// stubAptDownload serves one fixed file and counts the downloads.
func stubAptDownload(t *testing.T, content string, downloads *int) {
	t.Helper()
	old := downloadAsFunc
	downloadAsFunc = func(ctx context.Context, url, pattern, ua string, progress func(downloadProgress)) (downloaded, error) {
		if downloads != nil {
			*downloads++
		}
		path := filepath.Join(t.TempDir(), "pkg.deb")
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return downloaded{}, err
		}
		return downloaded{Path: path, Name: "pkg.deb", FinalURL: url}, nil
	}
	t.Cleanup(func() { downloadAsFunc = old })
}

// TestAptInstallPoolDebRejectsWrongSHA256 checks that a deb whose checksum
// does not match the index is not installed.
func TestAptInstallPoolDebRejectsWrongSHA256(t *testing.T) {
	stubAptIndex(t, aptIndexWithSHA)
	stubAptInstalledVersion(t, "")
	stubAptDownload(t, "other payload", nil)
	oldInstall := installDownloadedFunc
	t.Cleanup(func() { installDownloadedFunc = oldInstall })
	installed := false
	installDownloadedFunc = func(ctx context.Context, o Opts, path, kind string) error {
		installed = true
		return nil
	}
	err := aptInstallPoolDeb(context.Background(), Opts{Out: io.Discard}, aptTestRepo())
	if err == nil {
		t.Fatal("校验不符时应当报错")
	}
	if !strings.Contains(err.Error(), "SHA256") {
		t.Fatalf("错误信息里应当提到 SHA256,得到 %v", err)
	}
	if installed {
		t.Error("校验不符时不应安装")
	}
}

// TestAptInstallPoolDebSkipsNewerInstalled checks that a pool deb older than
// the installed package is not downloaded at all.
func TestAptInstallPoolDebSkipsNewerInstalled(t *testing.T) {
	stubAptIndex(t, claudePackages)
	stubAptInstalledVersion(t, "20.0.0")
	downloads := 0
	stubAptDownload(t, aptDebContent, &downloads)
	oldInstall := installDownloadedFunc
	t.Cleanup(func() { installDownloadedFunc = oldInstall })
	installed := false
	installDownloadedFunc = func(ctx context.Context, o Opts, path, kind string) error {
		installed = true
		return nil
	}
	var buf bytes.Buffer
	if err := aptInstallPoolDeb(context.Background(), Opts{Out: &buf}, aptTestRepo()); err != nil {
		t.Fatalf("已装版本更新时应当跳过而不是报错,得到 %v", err)
	}
	if downloads != 0 {
		t.Errorf("已装版本更新时不应下载,实际下载 %d 次", downloads)
	}
	if installed {
		t.Error("已装版本更新时不应安装")
	}
	if !strings.Contains(buf.String(), "跳过") {
		t.Fatalf("输出里应当说明跳过,实际: %s", buf.String())
	}
}

// TestAptInstallPoolDebInstallsOlderInstalled checks that an older installed
// package is upgraded, with and without a checksum in the index.
func TestAptInstallPoolDebInstallsOlderInstalled(t *testing.T) {
	for _, c := range []struct {
		name string
		body string
	}{
		{"索引带校验和", aptIndexWithSHA},
		{"索引没有校验和", claudePackages},
	} {
		stubAptIndex(t, c.body)
		stubAptInstalledVersion(t, "19.0.0")
		downloads := 0
		stubAptDownload(t, aptDebContent, &downloads)
		oldInstall := installDownloadedFunc
		t.Cleanup(func() { installDownloadedFunc = oldInstall })
		var gotKind string
		installDownloadedFunc = func(ctx context.Context, o Opts, path, kind string) error {
			gotKind = kind
			return nil
		}
		if err := aptInstallPoolDeb(context.Background(), Opts{Out: io.Discard}, aptTestRepo()); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if downloads != 1 {
			t.Errorf("%s: 下载了 %d 次,应为 1 次", c.name, downloads)
		}
		if gotKind != "deb" {
			t.Errorf("%s: 安装的 kind = %q,应为 deb", c.name, gotKind)
		}
	}
}

// TestEnsureAptSourceDryRunPrintsUpdate checks that the dry run shows the
// refresh of the source that was just written.
func TestEnsureAptSourceDryRunPrintsUpdate(t *testing.T) {
	old := aptEtcDir
	aptEtcDir = t.TempDir()
	defer func() { aptEtcDir = old }()
	oldGpg := gpgFingerprints
	gpgFingerprints = func(path string) ([]string, error) {
		t.Fatalf("DryRun 不该调用 gpgFingerprints,路径 %s", path)
		return nil, nil
	}
	defer func() { gpgFingerprints = oldGpg }()

	var buf bytes.Buffer
	repo := claudeRepo()
	if err := ensureAptSource(context.Background(), Opts{DryRun: true, Out: &buf}, repo); err != nil {
		t.Fatalf("DryRun 应当成功,得到 %v", err)
	}
	want := "$ sudo apt-get update -o Dir::Etc::sourcelist=" + repo.ListPath +
		" -o Dir::Etc::sourceparts=/dev/null"
	if !strings.Contains(buf.String(), want) {
		t.Fatalf("输出里应当有 %q,实际输出:\n%s", want, buf.String())
	}
}

// TestEnsureAptSourceSkipsUpdate checks that no refresh is printed when
// there is nothing new to write.
func TestEnsureAptSourceSkipsUpdate(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "sources.list.d", "claude-desktop.list"),
		"deb https://downloads.claude.ai/claude-desktop/apt/stable stable main\n")
	old := aptEtcDir
	aptEtcDir = dir
	defer func() { aptEtcDir = old }()
	var buf bytes.Buffer
	if err := ensureAptSource(context.Background(), Opts{DryRun: true, Out: &buf}, claudeRepo()); err != nil {
		t.Fatalf("源已存在时应当直接返回,得到 %v", err)
	}
	if strings.Contains(buf.String(), "apt-get update") {
		t.Fatalf("源已存在时不该刷新索引,实际输出: %s", buf.String())
	}
	buf.Reset()
	repo := claudeRepo()
	repo.KeyURL = ""
	if err := ensureAptSource(context.Background(), Opts{DryRun: true, Out: &buf}, repo); err != nil {
		t.Fatalf("没有 key 时应当直接返回,得到 %v", err)
	}
	if strings.Contains(buf.String(), "apt-get update") {
		t.Fatalf("没有 key 时不该刷新索引,实际输出: %s", buf.String())
	}
}

// stubDpkgCompare replaces the dpkg comparison so a test can drive the
// Debian rules without dpkg.
func stubDpkgCompare(t *testing.T, fn func(ctx context.Context, a, op, b string) (bool, error)) {
	t.Helper()
	old := dpkgCompareVersions
	dpkgCompareVersions = fn
	t.Cleanup(func() { dpkgCompareVersions = old })
}

// TestDebianStateDebianRules checks that the Debian revision number decides,
// so 0.14.6-2 is newer than 0.14.6-1.
func TestDebianStateDebianRules(t *testing.T) {
	if _, err := exec.LookPath("dpkg"); err != nil {
		t.Skipf("本机没有 dpkg,Debian 版本规则无法验证: %v", err)
	}
	cases := []struct {
		name   string
		cur    string
		latest string
		want   State
	}{
		{"修订号更新", "0.14.6-1", "0.14.6-2", StateUpgradable},
		{"已装修订号更新", "0.14.6-2", "0.14.6-1", StateUpToDate},
		{"相同版本", "0.14.6-2", "0.14.6-2", StateUpToDate},
		{"epoch 优先", "1:0.14.6-2", "0.14.6-3", StateUpToDate},
		{"最新版本 epoch 更大", "0.14.6-2", "1:0.14.6-1", StateUpgradable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := debianState(c.cur, c.latest); got != c.want {
				t.Fatalf("debianState(%q, %q) = %v, 期望 %v", c.cur, c.latest, got, c.want)
			}
		})
	}
}

// TestDebianStateWithoutDpkg checks the fallback rules: the epoch decides
// first and a version nobody can read is a failed query.
func TestDebianStateWithoutDpkg(t *testing.T) {
	stubDpkgCompare(t, func(context.Context, string, string, string) (bool, error) {
		return false, errors.New("dpkg 不可用")
	})
	if got := debianState("1:0.14.6-2", "0.14.6-3"); got != StateUpToDate {
		t.Fatalf("epoch 优先时 debianState = %v, 期望已是最新", got)
	}
	if got := debianState("0.14.6-2", "1:0.14.6-1"); got != StateUpgradable {
		t.Fatalf("最新版本 epoch 更大时 debianState = %v, 期望可升级", got)
	}
	if got := debianState("not-a-version", "0.14.6-2"); got != StateUnknown {
		t.Fatalf("解析不了的版本时 debianState = %v, 期望查询失败", got)
	}
}

// TestDebianStateUsesDpkg checks that the dpkg answer decides, even when the
// fallback rules would call the two versions equal.
func TestDebianStateUsesDpkg(t *testing.T) {
	t.Run("dpkg 说更旧", func(t *testing.T) {
		var calls []string
		stubDpkgCompare(t, func(_ context.Context, a, op, b string) (bool, error) {
			calls = append(calls, a+" "+op+" "+b)
			return op == "lt", nil
		})
		if got := debianState("0.14.6-1", "0.14.6-2"); got != StateUpgradable {
			t.Fatalf("debianState = %v, 期望可升级", got)
		}
		if len(calls) != 1 || calls[0] != "0.14.6-1 lt 0.14.6-2" {
			t.Fatalf("应当先问 dpkg 谁更旧,实际调用 %v", calls)
		}
	})
	t.Run("dpkg 说更新", func(t *testing.T) {
		var calls []string
		stubDpkgCompare(t, func(_ context.Context, a, op, b string) (bool, error) {
			calls = append(calls, a+" "+op+" "+b)
			return op == "gt", nil
		})
		if got := debianState("0.14.6-2", "0.14.6-1"); got != StateUpToDate {
			t.Fatalf("debianState = %v, 期望已是最新", got)
		}
		want := []string{"0.14.6-2 lt 0.14.6-1", "0.14.6-2 gt 0.14.6-1"}
		if len(calls) != len(want) {
			t.Fatalf("应当依次问 dpkg 谁更旧谁更新,实际调用 %v", calls)
		}
		for i := range want {
			if calls[i] != want[i] {
				t.Fatalf("第 %d 次调用 = %q, 期望 %q", i, calls[i], want[i])
			}
		}
	})
}

// TestInstallAptPoolDebWithoutSHA256 checks that a missing checksum is
// reported and the deb is installed anyway.
func TestInstallAptPoolDebWithoutSHA256(t *testing.T) {
	cases := []struct {
		name   string
		dryRun bool
	}{
		{"演练", true},
		{"真实安装", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var buf bytes.Buffer
			oldInstall := installDownloadedFunc
			t.Cleanup(func() { installDownloadedFunc = oldInstall })
			installed := false
			installDownloadedFunc = func(ctx context.Context, o Opts, path, kind string) error {
				installed = true
				return nil
			}
			if !c.dryRun {
				stubAptDownload(t, aptDebContent, nil)
			}
			err := installAptPoolDeb(context.Background(), Opts{DryRun: c.dryRun, Out: &buf},
				"https://example.com/pool.deb", "")
			if err != nil {
				t.Fatalf("没有校验和时也应当安装,得到 %v", err)
			}
			if !strings.Contains(buf.String(), "SHA256") {
				t.Fatalf("输出里应当说明索引没有给 SHA256,实际输出:\n%s", buf.String())
			}
			if !strings.Contains(buf.String(), "校验") {
				t.Fatalf("输出里应当说明本次不做校验,实际输出:\n%s", buf.String())
			}
			if !installed {
				t.Fatal("没有校验和时也应当安装")
			}
		})
	}
}

// TestAptAgentsCompareDebianRevision checks that the apt channels compare
// their versions with the Debian rules, so the revision number decides.
func TestAptAgentsCompareDebianRevision(t *testing.T) {
	if _, err := exec.LookPath("dpkg"); err != nil {
		t.Skipf("本机没有 dpkg,Debian 版本规则无法验证: %v", err)
	}
	for _, a := range []Agent{chatgptAgent, claudeDesktopAgent} {
		if a.Compare == nil {
			t.Fatalf("%s 应当设置 Compare", a.Name)
		}
		if got := a.Compare("0.14.6-1", "0.14.6-2"); got != StateUpgradable {
			t.Fatalf("%s 的 Compare 对修订号判成 %v, 期望可升级", a.Name, got)
		}
		if got := a.Compare("0.14.6-2", "0.14.6-1"); got != StateUpToDate {
			t.Fatalf("%s 的 Compare 对修订号判成 %v, 期望已是最新", a.Name, got)
		}
	}
}

// TestComfyDesktopComparePerPlatform checks that the Comfy desktop channel
// uses the Debian rules on Linux and the tag rules on the other platforms.
func TestComfyDesktopComparePerPlatform(t *testing.T) {
	if _, err := exec.LookPath("dpkg"); err != nil {
		t.Skipf("本机没有 dpkg,Debian 版本规则无法验证: %v", err)
	}
	if comfyuiDesktopAgent.Compare == nil {
		t.Fatal("comfyui-desktop 应当设置 Compare")
	}
	swapPlatform(t, "linux", "amd64")
	if got := comfyuiDesktopAgent.Compare("0.14.6-1", "0.14.6-2"); got != StateUpgradable {
		t.Fatalf("Linux 上应当按 Debian 修订号判可升级,实际 %v", got)
	}
	swapPlatform(t, "darwin", "arm64")
	if got := comfyuiDesktopAgent.Compare("1.2.3", "1.2.4"); got != StateUpgradable {
		t.Fatalf("macOS 上应当按 tag 判可升级,实际 %v", got)
	}
}
