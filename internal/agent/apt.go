package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/fengzhi09/upagt/internal/ver"
)

// aptRepo describes one apt repository upagt can install a package from.
type aptRepo struct {
	URI         string
	Suite       string
	Component   string
	Package     string
	KeyURL      string
	KeyPath     string
	ListPath    string
	Fingerprint string
}

// aptEtcDir and aptKeyringDir are variables so tests can point them at a
// temporary directory instead of the real system directories.
var (
	aptEtcDir     = "/etc/apt"
	aptKeyringDir = "/usr/share/keyrings"
)

// aptIndexURL returns the Packages index of one architecture of a repository.
func aptIndexURL(repo aptRepo, goarch string) string {
	return repo.URI + "/dists/" + repo.Suite + "/" + repo.Component + "/binary-" + goarch + "/Packages"
}

// splitEpoch splits a Debian version into its epoch and the rest.
func splitEpoch(version string) (int, string) {
	i := strings.Index(version, ":")
	if i < 0 {
		return 0, version
	}
	n, err := strconv.Atoi(version[:i])
	if err != nil {
		return 0, version[i+1:]
	}
	return n, version[i+1:]
}

// dpkgCompareVersions asks dpkg whether the Debian version a compares to b
// with the operator op holds. dpkg exits 0 when the comparison holds and 1
// when it does not; any other exit code means dpkg could not answer. It is a
// variable so a test can stand in for dpkg.
var dpkgCompareVersions = func(ctx context.Context, a, op, b string) (bool, error) {
	err := exec.CommandContext(ctx, "dpkg", "--compare-versions", a, op, b).Run()
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if exitErr.ExitCode() == 1 {
			return false, nil
		}
		return false, fmt.Errorf("dpkg 比较版本失败: %w", err)
	}
	return false, fmt.Errorf("dpkg 不可用: %w", err)
}

// debianVersionShape reports whether the string can be a Debian version.
// dpkg answers "not less than" for a broken version instead of failing, so
// two broken versions would look equal without this check.
func debianVersionShape(version string) bool {
	rest := version
	if i := strings.IndexByte(version, ':'); i >= 0 {
		if i == 0 {
			return false
		}
		for _, r := range version[:i] {
			if r < '0' || r > '9' {
				return false
			}
		}
		rest = version[i+1:]
	}
	if rest == "" || rest[0] < '0' || rest[0] > '9' {
		return false
	}
	for _, r := range rest {
		switch {
		case r >= '0' && r <= '9':
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r == '.' || r == '+' || r == '~' || r == '-':
		default:
			return false
		}
	}
	return true
}

// debianCompare orders two Debian versions. dpkg knows the Debian rules for
// epochs, revisions and tildes, so it decides first. The epoch and
// semantic-version rules are the fallback for a machine without dpkg.
func debianCompare(a, b string) (int, bool) {
	if !debianVersionShape(a) || !debianVersionShape(b) {
		return epochCompare(a, b)
	}
	less, err := dpkgCompareVersions(context.Background(), a, "lt", b)
	if err != nil {
		return epochCompare(a, b)
	}
	if less {
		return -1, true
	}
	greater, err := dpkgCompareVersions(context.Background(), a, "gt", b)
	if err != nil {
		return epochCompare(a, b)
	}
	if greater {
		return 1, true
	}
	return 0, true
}

// epochCompare orders two versions with the epoch and semantic-version
// rules. A larger epoch is always newer, whatever the rest says.
func epochCompare(a, b string) (int, bool) {
	aEpoch, aRest := splitEpoch(a)
	bEpoch, bRest := splitEpoch(b)
	if aEpoch != bEpoch {
		if aEpoch < bEpoch {
			return -1, true
		}
		return 1, true
	}
	return ver.CompareStrings(aRest, bRest)
}

// debianState compares an installed package version with the newest one in
// the index. The Debian revision number decides, so 0.14.6-2 is newer than
// 0.14.6-1.
func debianState(cur, latest string) State {
	cmp, ok := debianCompare(cur, latest)
	if !ok {
		return StateUnknown
	}
	if cmp < 0 {
		return StateUpgradable
	}
	return StateUpToDate
}

// parseAptPackages returns the newest version of pkg in a Packages index, the
// pool filename of that version and the SHA256 checksum of the file. A
// version that cannot be parsed is skipped only when it can be proven older
// than the picked version; a newer odd version stops the index instead of
// being dropped silently.
func parseAptPackages(body []byte, pkg string) (version, filename, sha256 string, err error) {
	text := strings.ReplaceAll(string(body), "\r\n", "\n")
	bestVersion := ""
	bestFile := ""
	bestSHA := ""
	var unparsable []string
	for _, para := range strings.Split(text, "\n\n") {
		fields := map[string]string{}
		for _, line := range strings.Split(para, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			name, value, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			fields[name] = strings.TrimSpace(value)
		}
		if fields["Package"] != pkg {
			continue
		}
		v := fields["Version"]
		file := fields["Filename"]
		if v == "" {
			continue
		}
		_, rest := splitEpoch(v)
		if _, ok := ver.Parse(rest); !ok {
			unparsable = append(unparsable, v)
			continue
		}
		if file == "" {
			continue
		}
		if err := checkAptFilename(file); err != nil {
			return "", "", "", fmt.Errorf("索引里 %s 的版本 %s: %w", pkg, v, err)
		}
		sha := strings.ToLower(fields["SHA256"])
		if bestVersion == "" {
			bestVersion, bestFile, bestSHA = v, file, sha
			continue
		}
		if cmp, ok := debianCompare(v, bestVersion); ok && cmp > 0 {
			bestVersion, bestFile, bestSHA = v, file, sha
		}
	}
	if bestVersion == "" {
		if len(unparsable) > 0 {
			return "", "", "", fmt.Errorf("索引里 %s 的版本 %q 解析不了,可以用 --manifest 覆盖版本", pkg, unparsable[0])
		}
		return "", "", "", fmt.Errorf("索引里没有 %s 的可用版本", pkg)
	}
	for _, v := range unparsable {
		cmp, ok := debianCompare(v, bestVersion)
		if ok && cmp < 0 {
			continue
		}
		reason := "无法与 " + bestVersion + " 比较"
		switch {
		case ok && cmp > 0:
			reason = "比 " + bestVersion + " 新"
		case ok:
			reason = "与 " + bestVersion + " 相同"
		}
		return "", "", "", fmt.Errorf("索引里 %s 的版本 %q 解析不了(%s),可以用 --manifest 覆盖版本", pkg, v, reason)
	}
	return bestVersion, bestFile, bestSHA, nil
}

// checkAptFilename rejects a pool path that could point outside the pool
// directory of the repository.
func checkAptFilename(name string) error {
	if strings.HasPrefix(name, "/") {
		return fmt.Errorf("文件名 %q 不是相对路径", name)
	}
	if strings.Contains(name, "..") {
		return fmt.Errorf("文件名 %q 含 ..", name)
	}
	return nil
}

// aptSourceEnabled reports whether a source line for uri is already present
// in the apt configuration.
func aptSourceEnabled(etcDir, uri string) bool {
	files := []string{filepath.Join(etcDir, "sources.list")}
	entries, err := os.ReadDir(filepath.Join(etcDir, "sources.list.d"))
	if err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			if !strings.HasSuffix(name, ".list") && !strings.HasSuffix(name, ".sources") {
				continue
			}
			files = append(files, filepath.Join(etcDir, "sources.list.d", name))
		}
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			if strings.Contains(line, uri) {
				return true
			}
		}
	}
	return false
}

// aptSourceLine renders the one-line source entry of a repository.
func aptSourceLine(repo aptRepo, goarch string) string {
	return "deb [arch=" + goarch + " signed-by=" + repo.KeyPath + "] " + repo.URI + " " + repo.Suite + " " + repo.Component
}

// fingerprintMatches reports whether want is one of the fingerprints.
func fingerprintMatches(fps []string, want string) bool {
	for _, fp := range fps {
		if fp == want {
			return true
		}
	}
	return false
}

// gpgFingerprints reads the fingerprints of a key file. It is a variable so
// tests can replace it without invoking gpg.
var gpgFingerprints = func(path string) ([]string, error) {
	out, err := exec.Command("gpg", "--show-keys", "--with-colons", path).Output()
	if err != nil {
		return nil, err
	}
	var fps []string
	for _, line := range strings.Split(string(out), "\n") {
		if !strings.HasPrefix(line, "fpr:") {
			continue
		}
		fields := strings.Split(line, ":")
		if len(fields) < 10 {
			continue
		}
		fps = append(fps, fields[9])
	}
	return fps, nil
}

// ensureAptSource makes sure the repository of repo is configured. A package
// that ships its own source needs no key, so an empty KeyURL means nothing to
// do.
func ensureAptSource(ctx context.Context, o Opts, repo aptRepo) error {
	if repo.KeyURL == "" {
		return nil
	}
	if aptSourceEnabled(aptEtcDir, repo.URI) {
		return nil
	}
	if o.DryRun {
		fmt.Fprintf(o.Out, "$ curl -fL -o <临时文件> %s\n", repo.KeyURL)
		fmt.Fprintf(o.Out, "$ gpg --show-keys --with-colons <临时文件>\n")
		fmt.Fprintf(o.Out, "$ sudo install -m 0644 <临时文件> %s\n", repo.KeyPath)
		fmt.Fprintf(o.Out, "$ sudo install -m 0644 <临时文件> %s\n", repo.ListPath)
		fmt.Fprintf(o.Out, "# 期望指纹 %s\n", repo.Fingerprint)
		fmt.Fprintf(o.Out, "# 源行 %s\n", aptSourceLine(repo, runtimeGOARCH()))
		return aptSourceUpdate(ctx, o, repo)
	}
	keyTmp, err := download(ctx, repo.KeyURL, "upagt-apt-key-*.asc", downloadProgressPrinter(o))
	if err != nil {
		return fmt.Errorf("下载 apt key 失败: %w", err)
	}
	defer os.Remove(keyTmp)
	fps, err := gpgFingerprints(keyTmp)
	if err != nil {
		return fmt.Errorf("无法校验 %s 的指纹: %w", repo.KeyURL, err)
	}
	if !fingerprintMatches(fps, repo.Fingerprint) {
		return fmt.Errorf("key 指纹不符,期望 %s,实际 %s", repo.Fingerprint, strings.Join(fps, ","))
	}
	if err := run(ctx, o, "sudo", "install", "-m", "0644", keyTmp, repo.KeyPath); err != nil {
		return err
	}
	listTmp, err := os.CreateTemp("", "upagt-apt-list-*.list")
	if err != nil {
		return err
	}
	defer os.Remove(listTmp.Name())
	if _, err := listTmp.WriteString(aptSourceLine(repo, runtimeGOARCH()) + "\n"); err != nil {
		listTmp.Close()
		return err
	}
	if err := listTmp.Close(); err != nil {
		return err
	}
	if err := run(ctx, o, "sudo", "install", "-m", "0644", listTmp.Name(), repo.ListPath); err != nil {
		return err
	}
	return aptSourceUpdate(ctx, o, repo)
}

// aptSourceUpdate refreshes only the source that was just written, so the
// package list of that source is available without touching the others.
func aptSourceUpdate(ctx context.Context, o Opts, repo aptRepo) error {
	return run(ctx, o, "sudo", "apt-get", "update",
		"-o", "Dir::Etc::sourcelist="+repo.ListPath,
		"-o", "Dir::Etc::sourceparts=/dev/null")
}

// aptInstalledVersion reads the version of an installed package. It is a
// variable so a test can stand in for the dpkg database.
var aptInstalledVersion = func(ctx context.Context, pkg string) (string, error) {
	return output(ctx, "dpkg-query", "-W", "-f=${Version}", pkg)
}

// aptInstallPoolDeb installs the newest pool deb of a repository package.
func aptInstallPoolDeb(ctx context.Context, o Opts, repo aptRepo) error {
	if err := ensureAptSource(ctx, o, repo); err != nil {
		return err
	}
	body, err := fetch(ctx, aptIndexURL(repo, runtimeGOARCH()), "")
	if err != nil {
		return fmt.Errorf("读取 %s 索引失败: %w", repo.Package, err)
	}
	version, filename, sha256, err := parseAptPackages(body, repo.Package)
	if err != nil {
		return err
	}
	fmt.Fprintf(o.Out, "%s 最新版本 %s\n", repo.Package, version)
	// An older pool deb over a newer installed package is a downgrade, so
	// the installed version decides whether anything is downloaded at all.
	if installed, err := aptInstalledVersion(ctx, repo.Package); err == nil && installed != "" {
		switch debianState(installed, version) {
		case StateUpToDate:
			fmt.Fprintf(o.Out, "%s 已装版本 %s 不比 %s 旧,跳过本次安装\n", repo.Package, installed, version)
			return nil
		case StateUnknown:
			fmt.Fprintf(o.Out, "%s 已装版本 %s 与 %s 无法比较,跳过本次安装\n", repo.Package, installed, version)
			return nil
		}
	}
	return installAptPoolDeb(ctx, o, repo.URI+"/"+filename, sha256)
}

// installAptPoolDeb downloads a pool deb, checks its checksum and installs it
// with apt so the dependencies resolve.
func installAptPoolDeb(ctx context.Context, o Opts, url, wantSHA string) error {
	fmt.Fprintf(o.Out, "$ curl -fL -o <临时文件>.deb %s\n", url)
	if wantSHA == "" {
		fmt.Fprintf(o.Out, "警告:索引没有给 SHA256,本次不做校验\n")
	}
	if o.DryRun {
		if wantSHA != "" {
			fmt.Fprintf(o.Out, "# 期望 SHA256 %s\n", wantSHA)
		}
		return installDownloadedFunc(ctx, o, "<临时文件>.deb", "deb")
	}
	file, err := downloadAsFunc(ctx, url, "upagt-*.deb", "upagt", downloadProgressPrinter(o))
	if err != nil {
		return err
	}
	defer os.Remove(file.Path)
	if wantSHA != "" {
		got, err := fileSHA256(file.Path)
		if err != nil {
			return err
		}
		if got != wantSHA {
			return fmt.Errorf("下载的 deb 校验不符,期望 SHA256 %s,实际 %s", wantSHA, got)
		}
	}
	return installDownloadedFunc(ctx, o, file.Path, "deb")
}

// fileSHA256 returns the SHA256 checksum of a file.
func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
