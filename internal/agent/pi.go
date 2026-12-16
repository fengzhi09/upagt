package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// piPkg is the npm package behind the pi command.
const piPkg = "@earendil-works/pi-coding-agent"

type piInstallKind string

const (
	piAbsent  piInstallKind = "absent"
	piManaged piInstallKind = "managed"
	piNPM     piInstallKind = "npm"
	piOther   piInstallKind = "other"
)

type piInstall struct {
	Kind   piInstallKind
	Entry  string
	Prefix string
	Global bool
}

func piManagedRoot(markerPath string) (scope, entry string, ok bool) {
	data, err := os.ReadFile(markerPath)
	if err != nil {
		return "", "", false
	}
	var m struct {
		Entrypoint struct {
			Path string `json:"path"`
		} `json:"entrypoint"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return "", "", false
	}
	entry = strings.TrimSpace(m.Entrypoint.Path)
	if entry == "" {
		return "", "", false
	}
	entry = filepath.Clean(entry)
	if !piFileExists(entry) {
		return "", "", false
	}
	dir := filepath.Dir(filepath.Clean(markerPath))
	if filepath.Base(dir) == "install" {
		scope = dir
	}
	return scope, entry, true
}

func piUnder(path, scope string) bool {
	if scope == "" {
		return false
	}
	path = filepath.Clean(path)
	scope = filepath.Clean(scope)
	if path == scope {
		return true
	}
	sep := string(filepath.Separator)
	if strings.HasSuffix(scope, sep) {
		return strings.HasPrefix(path, scope)
	}
	return strings.HasPrefix(path, scope+sep)
}

func piFindManaged(start, exe, resolved string) (string, bool) {
	cleanExe := filepath.Clean(exe)
	cleanResolved := filepath.Clean(resolved)
	cur := start
	for {
		for _, marker := range []string{
			filepath.Join(cur, "install", "managed-install.json"),
			filepath.Join(cur, "managed-install.json"),
		} {
			scope, entry, ok := piManagedRoot(marker)
			if !ok {
				continue
			}
			if cleanExe == entry || cleanResolved == entry || (scope != "" && piUnder(cleanResolved, scope)) {
				return entry, true
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return "", false
}

func piInstallFor(exe, goos string) piInstall {
	if exe == "" {
		return piInstall{Kind: piAbsent}
	}

	resolved, err := filepath.EvalSymlinks(exe)
	if err != nil {
		resolved = exe
	}

	entryDir := filepath.Dir(exe)
	resolvedDir := filepath.Dir(resolved)
	if entry, ok := piFindManaged(entryDir, exe, resolved); ok {
		return piInstall{Kind: piManaged, Entry: entry}
	}
	if resolvedDir != entryDir {
		if entry, ok := piFindManaged(resolvedDir, exe, resolved); ok {
			return piInstall{Kind: piManaged, Entry: entry}
		}
	}

	if goos == "windows" && piDirExists(filepath.Join(entryDir, "node_modules", filepath.FromSlash(piPkg))) {
		return piInstall{Kind: piNPM, Entry: exe, Prefix: entryDir, Global: true}
	}

	sep := string(filepath.Separator)
	marker := sep + "node_modules" + sep
	idx := strings.LastIndex(resolved, marker)
	if idx <= 0 {
		return piInstall{Kind: piOther, Entry: exe}
	}
	pkgPrefix := filepath.FromSlash(piPkg) + sep
	if !strings.HasPrefix(resolved[idx+len(marker):], pkgPrefix) {
		return piInstall{Kind: piOther, Entry: exe}
	}

	base := resolved[:idx]
	realEntryDir := entryDir
	if real, err := filepath.EvalSymlinks(entryDir); err == nil {
		realEntryDir = real
	}
	switch {
	case filepath.Base(base) == "lib":
		return piInstall{Kind: piNPM, Entry: exe, Prefix: filepath.Dir(base), Global: true}
	case goos == "windows" && realEntryDir == base:
		return piInstall{Kind: piNPM, Entry: exe, Prefix: base, Global: true}
	case realEntryDir == filepath.Join(base, "node_modules", ".bin"):
		return piInstall{Kind: piNPM, Entry: exe, Prefix: base, Global: false}
	default:
		return piInstall{Kind: piOther, Entry: exe}
	}
}

func piLocate() piInstall {
	if exe, err := exec.LookPath("pi"); err == nil {
		return piInstallFor(exe, runtimeGOOS())
	}
	var markers []string
	if root := os.Getenv("PI_MANAGED_INSTALL_ROOT"); root != "" {
		markers = append(markers, filepath.Join(root, "managed-install.json"))
	}
	if dir := os.Getenv("PI_CODING_AGENT_DIR"); dir != "" {
		markers = append(markers, filepath.Join(dir, "install", "managed-install.json"))
	}
	home := os.Getenv("HOME")
	if home == "" {
		home = homeDir()
	}
	if home != "" {
		markers = append(markers, filepath.Join(home, ".pi", "agent", "install", "managed-install.json"))
	}
	for _, m := range markers {
		if _, entry, ok := piManagedRoot(m); ok {
			return piInstall{Kind: piManaged, Entry: entry}
		}
	}
	return piInstall{Kind: piAbsent}
}

func piFileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func piDirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func piNpmArgs(prefix string, global bool) []string {
	args := []string{"install"}
	if global {
		args = append(args, "-g")
	}
	if prefix != "" {
		args = append(args, "--prefix", prefix)
	}
	return append(args, piPkg+"@latest")
}

func piPrefixWritable(prefix string) bool {
	if prefix == "" {
		return false
	}
	dir, err := os.MkdirTemp(prefix, ".upagt-")
	if err != nil {
		return false
	}
	_ = os.RemoveAll(dir)
	return true
}

var piAgent = Agent{
	Name: "pi",
	Desc: "Pi(官方 pi.dev/install.sh / pi update)",
	Current: func(ctx context.Context) (string, error) {
		ins := piLocate()
		if ins.Kind == piAbsent {
			return "", ErrNotInstalled
		}
		return output(ctx, ins.Entry, "--version")
	},
	Latest: func(ctx context.Context, o Opts) (string, error) {
		if v, ok := manifestVersion(o, "pi"); ok {
			return v, nil
		}
		return npmLatest(ctx, piPkg)
	},
	Interactive: func(ctx context.Context, o Opts) bool { return !o.DryRun && piLocate().Kind == piAbsent },
	Session: Session{
		Kind:     SessionResumeOnly,
		Patterns: []string{`pi-coding-agent/dist/bundle/cli\.js`},
		Why:      whyResumeOnly,
	},
	Upgrade: func(ctx context.Context, o Opts) error {
		ins := piLocate()
		switch ins.Kind {
		case piAbsent:
			if runtimeGOOS() == "windows" {
				return run(ctx, o, "powershell", "-NoProfile", "-Command", "irm https://pi.dev/install.ps1 | iex")
			}
			return runShell(ctx, o, "curl -fsSL https://pi.dev/install.sh | sh")
		case piManaged:
			return run(ctx, o, ins.Entry, "update")
		case piNPM:
			args := piNpmArgs(ins.Prefix, ins.Global)
			if runtimeGOOS() == "windows" {
				return run(ctx, o, "cmd", append([]string{"/c", "npm"}, args...)...)
			}
			if o.DryRun {
				if ins.Global {
					fmt.Fprintln(o.Out, "提示:前缀不可写时会改用 sudo。")
				}
				return run(ctx, o, "npm", args...)
			}
			if piPrefixWritable(ins.Prefix) {
				return run(ctx, o, "npm", args...)
			}
			if !ins.Global {
				return fmt.Errorf("前缀 %s 不可写,upagt 不会用 sudo 往本地目录里安装;请自行修正权限或改用官方安装脚本", ins.Prefix)
			}
			return run(ctx, o, "sudo", append([]string{"npm"}, args...)...)
		default:
			fmt.Fprintln(o.Out, "提示:这个 pi 不是官方托管安装也不是 npm 安装,pi update 可能无法自更新。")
			return run(ctx, o, ins.Entry, "update")
		}
	},
}
