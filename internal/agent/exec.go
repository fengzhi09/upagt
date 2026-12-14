package agent

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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

// download writes a URL to a new temporary file and returns its path.
func download(ctx context.Context, url, pattern string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "upagt")
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	f, err := os.CreateTemp("", pattern)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := io.Copy(f, resp.Body); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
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

// installAsset picks the installer for the asset by its file extension.
func installAsset(ctx context.Context, o Opts, url string) error {
	switch {
	case strings.HasSuffix(url, ".deb"):
		return installDeb(ctx, o, url)
	case strings.HasSuffix(url, ".dmg"):
		return installMacDmg(ctx, o, url)
	case strings.HasSuffix(url, ".exe"):
		return installWindowsExe(ctx, o, url)
	}
	return fmt.Errorf("不知道如何安装 %s", url)
}

// installDeb downloads a .deb and installs it with apt so dependencies resolve.
func installDeb(ctx context.Context, o Opts, url string) error {
	target := proxied(o, url)
	fmt.Fprintf(o.Out, "$ curl -fL -o <临时文件>.deb %s\n", target)
	fmt.Fprintf(o.Out, "$ sudo apt-get install -y --allow-downgrades <临时文件>.deb\n")
	if o.DryRun {
		return nil
	}
	path, err := download(ctx, target, "upagt-*.deb")
	if err != nil {
		return err
	}
	defer os.Remove(path)
	return run(ctx, o, "sudo", "apt-get", "install", "-y", "--allow-downgrades", path)
}

// installWindowsExe downloads an NSIS installer and runs it silently.
func installWindowsExe(ctx context.Context, o Opts, url string) error {
	target := proxied(o, url)
	fmt.Fprintf(o.Out, "$ curl -fL -o <临时文件>.exe %s\n", target)
	fmt.Fprintf(o.Out, "$ <临时文件>.exe /S\n")
	if o.DryRun {
		return nil
	}
	path, err := download(ctx, target, "upagt-*.exe")
	if err != nil {
		return err
	}
	defer os.Remove(path)
	return run(ctx, o, path, "/S")
}

// installMacDmg mounts a disk image, copies the app bundle into /Applications
// and detaches the image again.
func installMacDmg(ctx context.Context, o Opts, url string) error {
	target := proxied(o, url)
	fmt.Fprintf(o.Out, "$ curl -fL -o <临时文件>.dmg %s\n", target)
	fmt.Fprintf(o.Out, "$ hdiutil attach -nobrowse -quiet <临时文件>.dmg\n")
	fmt.Fprintf(o.Out, "$ cp -R <挂载点>/*.app /Applications\n")
	fmt.Fprintf(o.Out, "$ hdiutil detach <挂载点>\n")
	if o.DryRun {
		return nil
	}
	path, err := download(ctx, target, "upagt-*.dmg")
	if err != nil {
		return err
	}
	defer os.Remove(path)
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

func processRunning(pattern string) bool {
	return exec.Command("pgrep", "-f", pattern).Run() == nil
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
	switch runtime.GOOS {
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
