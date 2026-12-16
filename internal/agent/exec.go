package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func have(bin string) bool {
	_, err := exec.LookPath(bin)
	return err == nil
}

// output runs a command and returns its trimmed stdout.
func output(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// run prints the command and executes it unless Opts.DryRun is set.
func run(ctx context.Context, o Opts, name string, args ...string) error {
	fmt.Fprintf(o.Out, "$ %s %s\n", name, strings.Join(args, " "))
	if o.DryRun {
		return nil
	}
	cmd := exec.CommandContext(ctx, name, args...)
	if o.In != nil {
		cmd.Stdin = o.In
	}
	cmd.Stdout = o.Out
	cmd.Stderr = o.Out
	return cmd.Run()
}

// runShell prints and executes a shell pipeline.
func runShell(ctx context.Context, o Opts, script string) error {
	fmt.Fprintf(o.Out, "$ sh -c %q\n", script)
	if o.DryRun {
		return nil
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", script)
	if o.In != nil {
		cmd.Stdin = o.In
	}
	cmd.Stdout = o.Out
	cmd.Stderr = o.Out
	return cmd.Run()
}

var httpClient = &http.Client{Timeout: 60 * time.Second}

// The download links of some desktop apps serve a different file per
// User-Agent, so a download has to look like the system it installs on.
const (
	macUserAgent     = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Safari/605.1.15"
	windowsUserAgent = "Wget/1.21.4"
)

// fetch reads a URL as text. An empty userAgent sends "upagt".
func fetch(ctx context.Context, url, userAgent string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if userAgent == "" {
		userAgent = "upagt"
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

// downloaded describes one file that was fetched.
type downloaded struct {
	// Path is the temporary file the body was written to.
	Path string
	// Name is the file name the server offered, from the Content-Disposition
	// header or from the URL path.
	Name string
	// FinalURL is the URL the request landed on after redirects.
	FinalURL string
}

// downloadAsFunc is the file download. It is a variable so a test can count
// how often a file was fetched.
var downloadAsFunc = downloadAs

// download writes a URL to a new temporary file and returns its path.
func download(ctx context.Context, url, pattern string) (string, error) {
	file, err := downloadAsFunc(ctx, url, pattern, "upagt")
	if err != nil {
		return "", err
	}
	return file.Path, nil
}

// downloadAs writes a URL to a new temporary file and describes what was
// served. Servers that serve a different file per User-Agent need the caller
// to pick the agent, and the served file name tells the caller what it got.
func downloadAs(ctx context.Context, url, pattern, userAgent string) (downloaded, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return downloaded{}, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return downloaded{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return downloaded{}, fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	f, err := os.CreateTemp("", pattern)
	if err != nil {
		return downloaded{}, err
	}
	defer f.Close()
	if _, err := io.Copy(f, resp.Body); err != nil {
		os.Remove(f.Name())
		return downloaded{}, err
	}
	final := resp.Request.URL.String()
	return downloaded{Path: f.Name(), Name: servedFileName(resp, url), FinalURL: final}, nil
}

// servedFileName returns the file name the server offered. A server that
// serves one link for several files names them in the Content-Disposition
// header, because the URL itself stays the same.
func servedFileName(resp *http.Response, url string) string {
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		if _, params, err := mime.ParseMediaType(cd); err == nil {
			if name := params["filename"]; name != "" {
				return name
			}
		}
	}
	if i := strings.LastIndex(url, "/"); i >= 0 {
		return url[i+1:]
	}
	return url
}

// proxied prefixes a GitHub download URL with the configured proxy. API URLs
// are left alone because public proxies reject api.github.com.
func proxied(o Opts, url string) string {
	if o.GHProxy == "" || !strings.HasPrefix(url, "https://github.com/") {
		return url
	}
	proxy := o.GHProxy
	if !strings.HasSuffix(proxy, "/") {
		proxy += "/"
	}
	return proxy + url
}

// installDownloadedFunc installs a file that is already on disk. It is a
// variable so a test can keep the real installer from running.
var installDownloadedFunc = installDownloaded

// installDownloaded installs a file that was already downloaded.
func installDownloaded(ctx context.Context, o Opts, path, kind string) error {
	switch kind {
	case "deb":
		if o.DryRun {
			fmt.Fprintf(o.Out, "$ sudo apt-get install -y --allow-downgrades %s\n", path)
			return nil
		}
		return run(ctx, o, "sudo", "apt-get", "install", "-y", "--allow-downgrades", path)
	case "dmg":
		if o.DryRun {
			fmt.Fprintf(o.Out, "$ hdiutil attach -nobrowse -quiet %s\n", path)
			fmt.Fprintf(o.Out, "$ cp -R <挂载点>/*.app /Applications\n")
			fmt.Fprintf(o.Out, "$ hdiutil detach <挂载点>\n")
			return nil
		}
		return installDownloadedDmg(ctx, o, path)
	case "exe":
		if o.DryRun {
			fmt.Fprintf(o.Out, "$ %s /S\n", path)
			return nil
		}
		return run(ctx, o, path, "/S")
	case "msix":
		if o.DryRun {
			fmt.Fprintf(o.Out, "$ powershell -NoProfile -Command \"Add-AppxPackage -Path %s\"\n", path)
			return nil
		}
		return run(ctx, o, "powershell", "-NoProfile", "-Command", fmt.Sprintf("Add-AppxPackage -Path '%s'", path))
	}
	return fmt.Errorf("不知道如何安装 %s 类型的文件", kind)
}

// installURL installs a package of the given kind. The kind says what the
// file is, because some download links carry no usable file extension.
func installURL(ctx context.Context, o Opts, url, kind string) error {
	switch kind {
	case "deb":
		return installDeb(ctx, o, url)
	case "dmg":
		return installMacDmg(ctx, o, url)
	case "exe":
		return installWindowsExe(ctx, o, url)
	case "msix":
		return installMsix(ctx, o, url)
	}
	return fmt.Errorf("不知道如何安装 %s 类型的文件 %s", kind, url)
}

// installAsset picks the installer for the asset by its file extension.
func installAsset(ctx context.Context, o Opts, url string) error {
	switch {
	case strings.HasSuffix(url, ".deb"):
		return installURL(ctx, o, url, "deb")
	case strings.HasSuffix(url, ".dmg"):
		return installURL(ctx, o, url, "dmg")
	case strings.HasSuffix(url, ".exe"):
		return installURL(ctx, o, url, "exe")
	}
	return fmt.Errorf("不知道如何安装 %s", url)
}

// installDeb downloads a .deb and installs it with apt so dependencies resolve.
func installDeb(ctx context.Context, o Opts, url string) error {
	target := proxied(o, url)
	fmt.Fprintf(o.Out, "$ curl -fL -o <临时文件>.deb %s\n", target)
	if o.DryRun {
		return installDownloadedFunc(ctx, o, "<临时文件>.deb", "deb")
	}
	file, err := downloadAsFunc(ctx, target, "upagt-*.deb", "upagt")
	if err != nil {
		return err
	}
	defer os.Remove(file.Path)
	if err := checkDownloadKind("deb", file.Name, file.FinalURL); err != nil {
		return err
	}
	return installDownloadedFunc(ctx, o, file.Path, "deb")
}

// installWindowsExe downloads an NSIS installer and runs it silently.
func installWindowsExe(ctx context.Context, o Opts, url string) error {
	target := proxied(o, url)
	fmt.Fprintf(o.Out, "$ curl -fL -o <临时文件>.exe %s\n", target)
	if o.DryRun {
		return installDownloadedFunc(ctx, o, "<临时文件>.exe", "exe")
	}
	file, err := downloadAsFunc(ctx, target, "upagt-*.exe", windowsUserAgent)
	if err != nil {
		return err
	}
	defer os.Remove(file.Path)
	if err := checkDownloadKind("exe", file.Name, file.FinalURL); err != nil {
		return err
	}
	return installDownloadedFunc(ctx, o, file.Path, "exe")
}

// installMacDmg downloads a disk image and installs the app bundle it holds.
func installMacDmg(ctx context.Context, o Opts, url string) error {
	target := proxied(o, url)
	fmt.Fprintf(o.Out, "$ curl -fL -o <临时文件>.dmg %s\n", target)
	if o.DryRun {
		return installDownloadedFunc(ctx, o, "<临时文件>.dmg", "dmg")
	}
	file, err := downloadAsFunc(ctx, target, "upagt-*.dmg", macUserAgent)
	if err != nil {
		return err
	}
	defer os.Remove(file.Path)
	if err := checkDownloadKind("dmg", file.Name, file.FinalURL); err != nil {
		return err
	}
	return installDownloadedFunc(ctx, o, file.Path, "dmg")
}

// installDownloadedDmg mounts a disk image, copies the app bundle into
// /Applications and detaches the image again.
func installDownloadedDmg(ctx context.Context, o Opts, path string) error {
	out, err := output(ctx, "hdiutil", "attach", "-nobrowse", "-quiet", path)
	if err != nil {
		return fmt.Errorf("挂载 dmg 失败: %w", err)
	}
	fields := strings.Fields(out)
	if len(fields) == 0 {
		return fmt.Errorf("hdiutil 没有返回挂载点")
	}
	mount := fields[len(fields)-1]
	defer output(ctx, "hdiutil", "detach", mount)
	apps, err := filepath.Glob(filepath.Join(mount, "*.app"))
	if err != nil || len(apps) == 0 {
		return fmt.Errorf("%s 里没有 .app", mount)
	}
	if err := run(ctx, o, "cp", "-R", apps[0], "/Applications"); err != nil {
		return run(ctx, o, "sudo", "cp", "-R", apps[0], "/Applications")
	}
	return nil
}

// process is one running process that matched a pattern.
type process struct {
	// PID is the process id.
	PID int
	// Args is the command line of the process.
	Args string
	// Exe is the executable and Argv0 the name the process was started
	// under, both as they were when the process was grabbed. They tell it
	// from whatever owns its id by the time it is signaled.
	Exe   string
	Argv0 string
}

// terminateTimeout is how long a terminated process may take to leave.
var terminateTimeout = 5 * time.Second

// terminateProcessesFn is the termination action. It is a variable so a
// test can replace it and never kill a real process.
var terminateProcessesFn = terminateProcesses

// signalTermFn asks a process to quit. It is a variable so a test can
// replace it.
var signalTermFn = signalTerm

// processAliveFn reports whether a process still runs. It is a variable so
// a test can replace it.
var processAliveFn = processAlive

// processRowFn looks a process up in the process table. It is a variable so
// a test can replace it.
var processRowFn = processRow

// processReusedFn reports whether the id of a grabbed process has passed to
// another program since. It is a variable so a test can replace it.
var processReusedFn = processReused

func processRow(pid int) (proc, bool) {
	for _, p := range processTableFn() {
		if p.PID == pid {
			return p, true
		}
	}
	return proc{}, false
}

// processReused reports whether the id of a grabbed process now belongs to
// another program. A process that has left is not reused: there is nothing
// left to signal, and signaling its id fails harmlessly.
func processReused(p process) bool {
	row, ok := processRowFn(p.PID)
	return ok && !sameProgram(p, row)
}

// sameProgram tells whether a grabbed process and a table row are the same
// program. The executable decides wherever both sides have one; a process
// whose executable cannot be read is known by the name it was started
// under.
func sameProgram(p process, row proc) bool {
	if p.Exe != "" && row.Exe != "" {
		return p.Exe == row.Exe
	}
	return p.Argv0 != "" && p.Argv0 == firstArg(row.Argv)
}

// terminateProcesses asks the processes to quit and waits until they are
// gone. It never kills: a process that ignores the request fails the
// install instead of being forced out. Every id is checked before the first
// signal, so one that has been reused leaves the others running too.
func terminateProcesses(procs []process) error {
	for _, p := range procs {
		if processReusedFn(p) {
			return fmt.Errorf("终止失败:进程 %d 已不是抓取时的那个程序(可能 PID 被复用),未终止它", p.PID)
		}
	}
	for _, p := range procs {
		if err := signalTermFn(p.PID); err != nil {
			return fmt.Errorf("终止 %d 失败: %w", p.PID, err)
		}
	}
	deadline := time.Now().Add(terminateTimeout)
	for {
		alive := false
		for _, p := range procs {
			if processAliveFn(p.PID) {
				alive = true
				break
			}
		}
		if !alive {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("终止失败:进程在 %s 内没有退出", terminateTimeout)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// signalTerm asks a process to quit. It never sends SIGKILL, so an app
// that wants to save its state still can.
func signalTerm(pid int) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	err = p.Signal(syscall.SIGTERM)
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}

// processAlive reports whether a process still runs.
func processAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return p.Signal(syscall.Signal(0)) == nil
}

func binaryVersion(bin string) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		if !have(bin) {
			return "", ErrNotInstalled
		}
		return output(ctx, bin, "--version")
	}
}

// installedVersion reads the version of a packaged desktop app. Linux reads
// the dpkg database, macOS the app bundle and Windows the uninstall registry.
func installedVersion(ctx context.Context, linuxPkg, appName string) (string, error) {
	switch runtimeGOOS() {
	case "linux":
		out, err := output(ctx, "dpkg-query", "-W", "-f=${Version}", linuxPkg)
		if err != nil {
			return "", ErrNotInstalled
		}
		return out, nil
	case "darwin":
		plist := "/Applications/" + appName + ".app/Contents/Info.plist"
		if _, err := os.Stat(plist); err != nil {
			return "", ErrNotInstalled
		}
		return output(ctx, "defaults", "read", plist, "CFBundleShortVersionString")
	case "windows":
		return windowsDisplayVersion(ctx, appName)
	}
	return "", ErrNotInstalled
}

func windowsDisplayVersion(ctx context.Context, appName string) (string, error) {
	roots := []string{
		`HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall`,
		`HKLM\Software\Microsoft\Windows\CurrentVersion\Uninstall`,
	}
	for _, root := range roots {
		out, err := output(ctx, "reg", "query", root, "/s", "/f", appName)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(out, "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "DisplayVersion") {
				continue
			}
			if i := strings.LastIndex(line, "    "); i >= 0 {
				return strings.TrimSpace(line[i:]), nil
			}
		}
	}
	return "", ErrNotInstalled
}
