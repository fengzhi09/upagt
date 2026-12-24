package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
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

// runWithStderr is run for a command whose stderr tail must be reported on
// failure: it writes both streams to o.Out and returns stderr.
func runWithStderr(ctx context.Context, o Opts, name string, args ...string) (string, error) {
	fmt.Fprintf(o.Out, "$ %s %s\n", name, strings.Join(args, " "))
	if o.DryRun {
		return "", nil
	}
	cmd := exec.CommandContext(ctx, name, args...)
	if o.In != nil {
		cmd.Stdin = o.In
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if stdout.Len() > 0 {
		o.Out.Write(stdout.Bytes())
	}
	if stderr.Len() > 0 {
		o.Out.Write(stderr.Bytes())
	}
	return stderr.String(), err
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

// downloadProgress is the progress of one download at one moment.
type downloadProgress struct {
	Written int64 // bytes already written to the temporary file
	Total   int64 // total bytes the server declared; -1 when unknown
	Speed   int64 // bytes per second in the latest interval
}

var (
	// downloadStallTimeout is how long a download may go without receiving
	// new bytes before the attempt is cancelled. It is deliberately not an
	// http.Client timeout: a healthy large download can take many minutes.
	downloadStallTimeout = 30 * time.Second
	// downloadRetryBase is the first retry backoff; every retry doubles it.
	downloadRetryBase = 2 * time.Second
	// downloadMaxRetries is how often a failed attempt is retried.
	downloadMaxRetries = 4
	// downloadProgressInterval is the minimum gap between progress reports.
	downloadProgressInterval = time.Second
)

// downloadAsFunc is the file download. It is a variable so a test can count
// how often a file was fetched.
var downloadAsFunc = downloadAs

// download writes a URL to a new temporary file and returns its path.
func download(ctx context.Context, url, pattern string, progress func(downloadProgress)) (string, error) {
	file, err := downloadAsFunc(ctx, url, pattern, "upagt", progress)
	if err != nil {
		return "", err
	}
	return file.Path, nil
}

// downloadAs writes a URL to a new temporary file and describes what was
// served. Servers that serve a different file per User-Agent need the caller
// to pick the agent, and the served file name tells the caller what it got.
// A nil progress callback keeps the download silent.
func downloadAs(ctx context.Context, url, pattern, userAgent string, progress func(downloadProgress)) (downloaded, error) {
	f, err := os.CreateTemp("", pattern)
	if err != nil {
		return downloaded{}, err
	}
	path := f.Name()
	ok := false
	defer func() {
		f.Close()
		if !ok {
			os.Remove(path)
		}
	}()

	reporter := &downloadReporter{progress: progress, interval: downloadProgressInterval}
	var lastErr error
	attempts := downloadMaxRetries + 1
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			delay := downloadRetryBase << (attempt - 1)
			if err := sleepDownloadRetry(ctx, delay); err != nil {
				return downloaded{}, err
			}
		}
		result, retryable, err := downloadAttempt(ctx, f, url, userAgent, reporter)
		if err == nil {
			ok = true
			result.Path = path
			return result, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return downloaded{}, ctx.Err()
		}
		if !retryable {
			return downloaded{}, err
		}
	}
	return downloaded{}, fmt.Errorf("下载失败(已重试 %d 次): %w", downloadMaxRetries, lastErr)
}

// downloadAttempt fetches the file once into f, resuming from the bytes that
// are already there. The second result says whether a failure may be retried.
func downloadAttempt(ctx context.Context, f *os.File, url, userAgent string, reporter *downloadReporter) (downloaded, bool, error) {
	info, err := f.Stat()
	if err != nil {
		return downloaded{}, false, err
	}
	written := info.Size()
	reporter.resetWindow(written, time.Now())

	attemptCtx, cancel := context.WithCancel(ctx)
	stall := downloadStallTimeout
	var stalled atomic.Bool
	activity := make(chan struct{}, 1)
	stopWatch := make(chan struct{})
	watchStopped := make(chan struct{})
	go func() {
		defer close(watchStopped)
		watchDownloadStall(cancel, activity, stopWatch, &stalled, stall)
	}()
	defer func() {
		close(stopWatch)
		<-watchStopped
		cancel()
	}()

	req, err := http.NewRequestWithContext(attemptCtx, http.MethodGet, url, nil)
	if err != nil {
		return downloaded{}, false, err
	}
	req.Header.Set("User-Agent", userAgent)
	if written > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", written))
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return downloaded{}, true, downloadAttemptError(ctx, url, err, &stalled, stall)
	}
	defer resp.Body.Close()
	touchDownloadActivity(activity)
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		total := parseContentRangeTotal(resp.Header.Get("Content-Range"))
		if total >= 0 && written >= total {
			reporter.finish(written, total, time.Now())
			return downloaded{Name: servedFileName(resp, url), FinalURL: responseFinalURL(resp, url)}, true, nil
		}
		if err := f.Truncate(0); err != nil {
			return downloaded{}, false, err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return downloaded{}, false, err
		}
		if total >= 0 {
			return downloaded{}, true, fmt.Errorf("%s: HTTP 416: 服务器总长 %d 字节, 本地已有 %d 字节, 已清空重下", url, total, written)
		}
		return downloaded{}, true, fmt.Errorf("%s: HTTP 416: 缺少 Content-Range 总长, 已清空重下", url)
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return downloaded{}, true, fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}

	startOffset := written
	if resp.StatusCode == http.StatusOK {
		if err := f.Truncate(0); err != nil {
			return downloaded{}, false, err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return downloaded{}, false, err
		}
		written = 0
		startOffset = 0
		reporter.resetWindow(0, time.Now())
	} else if _, err := f.Seek(0, io.SeekEnd); err != nil {
		return downloaded{}, false, err
	}

	total := int64(-1)
	if resp.StatusCode == http.StatusPartialContent {
		total = parseContentRangeTotal(resp.Header.Get("Content-Range"))
		if total < 0 && resp.ContentLength >= 0 {
			total = startOffset + resp.ContentLength
		}
	} else if resp.ContentLength >= 0 {
		total = resp.ContentLength
	}

	buf := make([]byte, 64*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				return downloaded{}, false, werr
			}
			written += int64(n)
			touchDownloadActivity(activity)
			reporter.report(written, total, time.Now())
		}
		if rerr != nil {
			if rerr == io.EOF {
				break
			}
			if ctx.Err() != nil {
				return downloaded{}, false, ctx.Err()
			}
			if stalled.Load() {
				return downloaded{}, true, downloadStalledError(stall)
			}
			return downloaded{}, true, rerr
		}
	}
	if total >= 0 && written < total {
		return downloaded{}, true, fmt.Errorf("下载不完整: 已有 %d / %d 字节", written, total)
	}
	reporter.finish(written, total, time.Now())
	return downloaded{Name: servedFileName(resp, url), FinalURL: responseFinalURL(resp, url)}, true, nil
}

// responseFinalURL is the URL the request landed on after redirects.
func responseFinalURL(resp *http.Response, url string) string {
	if resp.Request != nil && resp.Request.URL != nil {
		return resp.Request.URL.String()
	}
	return url
}

// downloadStalledError reports that no bytes arrived for the stall timeout.
func downloadStalledError(timeout time.Duration) error {
	return fmt.Errorf("下载停滞: 连续 %s 没有收到新数据", timeout)
}

// downloadAttemptError turns a request error into either the stall error or
// the underlying cause.
func downloadAttemptError(ctx context.Context, url string, err error, stalled *atomic.Bool, timeout time.Duration) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if stalled.Load() {
		return downloadStalledError(timeout)
	}
	return fmt.Errorf("%s: %w", url, err)
}

// watchDownloadStall cancels the attempt when activity stops for the stall
// timeout. The timeout covers waiting for headers as well as reading the body.
func watchDownloadStall(cancel context.CancelFunc, activity <-chan struct{}, stop <-chan struct{}, stalled *atomic.Bool, timeout time.Duration) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case <-activity:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(timeout)
		case <-timer.C:
			stalled.Store(true)
			cancel()
			return
		case <-stop:
			return
		}
	}
}

func touchDownloadActivity(activity chan<- struct{}) {
	select {
	case activity <- struct{}{}:
	default:
	}
}

func sleepDownloadRetry(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			return nil
		}
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// parseContentRangeTotal reads the total size from a Content-Range header such
// as "bytes 100-199/200". It returns -1 when the total is unknown.
func parseContentRangeTotal(value string) int64 {
	i := strings.LastIndex(value, "/")
	if i < 0 {
		return -1
	}
	total, err := strconv.ParseInt(strings.TrimSpace(value[i+1:]), 10, 64)
	if err != nil || total < 0 {
		return -1
	}
	return total
}

// downloadReporter throttles progress callbacks and keeps the speed window.
type downloadReporter struct {
	progress    func(downloadProgress)
	interval    time.Duration
	windowStart time.Time
	windowBase  int64
	lastEmit    time.Time
	emitted     bool
}

func (r *downloadReporter) resetWindow(written int64, now time.Time) {
	r.windowStart = now
	r.windowBase = written
}

func (r *downloadReporter) report(written, total int64, now time.Time) {
	if r.progress == nil {
		return
	}
	if r.emitted {
		if now.Sub(r.lastEmit) < r.interval {
			return
		}
	} else if now.Sub(r.windowStart) < r.interval {
		return
	}
	r.emit(written, total, now)
}

func (r *downloadReporter) finish(written, total int64, now time.Time) {
	if r.progress == nil {
		return
	}
	if r.emitted && now.Sub(r.lastEmit) < r.interval {
		return
	}
	r.emit(written, total, now)
}

func (r *downloadReporter) emit(written, total int64, now time.Time) {
	elapsed := now.Sub(r.windowStart)
	var speed int64
	if elapsed > 0 {
		speed = int64(float64(written-r.windowBase) / elapsed.Seconds())
	}
	if speed < 0 {
		speed = 0
	}
	r.progress(downloadProgress{Written: written, Total: total, Speed: speed})
	r.emitted = true
	r.lastEmit = now
	r.windowStart = now
	r.windowBase = written
}

// downloadProgressPrinter returns the callback that prints progress lines to
// o.Out. A nil Out keeps the download silent.
func downloadProgressPrinter(o Opts) func(downloadProgress) {
	if o.Out == nil {
		return nil
	}
	return func(p downloadProgress) {
		fmt.Fprintln(o.Out, formatDownloadProgress(p))
	}
}

// formatDownloadProgress renders one progress line. An unknown total is left
// out, so only the downloaded size and speed remain.
func formatDownloadProgress(p downloadProgress) string {
	var b strings.Builder
	b.WriteString("已下载 ")
	b.WriteString(formatDownloadSize(p.Written))
	if p.Total > 0 {
		percent := p.Written * 100 / p.Total
		if percent > 100 {
			percent = 100
		}
		fmt.Fprintf(&b, " / %s (%d%%)", formatDownloadSize(p.Total), percent)
	}
	b.WriteString(" · ")
	b.WriteString(formatDownloadSpeed(p.Speed))
	return b.String()
}

func formatDownloadSize(n int64) string {
	switch {
	case n >= 1024*1024:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	case n >= 1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func formatDownloadSpeed(speed int64) string {
	if speed < 0 {
		speed = 0
	}
	switch {
	case speed >= 1024*1024:
		return fmt.Sprintf("%.1f MB/s", float64(speed)/(1024*1024))
	case speed >= 1024:
		return fmt.Sprintf("%d KB/s", speed/1024)
	default:
		return fmt.Sprintf("%d B/s", speed)
	}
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
	file, err := downloadAsFunc(ctx, target, "upagt-*.deb", "upagt", downloadProgressPrinter(o))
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
	file, err := downloadAsFunc(ctx, target, "upagt-*.exe", windowsUserAgent, downloadProgressPrinter(o))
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
	file, err := downloadAsFunc(ctx, target, "upagt-*.dmg", macUserAgent, downloadProgressPrinter(o))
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
