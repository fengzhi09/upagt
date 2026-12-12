package agent

import (
	"context"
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
	Prefix string
	Global bool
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
	if piHasManagedMarker(entryDir) || (resolvedDir != entryDir && piHasManagedMarker(resolvedDir)) {
		return piInstall{Kind: piManaged}
	}

	if goos == "windows" && piDirExists(filepath.Join(entryDir, "node_modules", filepath.FromSlash(piPkg))) {
		return piInstall{Kind: piNPM, Prefix: entryDir, Global: true}
	}

	sep := string(filepath.Separator)
	marker := sep + "node_modules" + sep
	idx := strings.LastIndex(resolved, marker)
	if idx <= 0 {
		return piInstall{Kind: piOther}
	}
	pkgPrefix := filepath.FromSlash(piPkg) + sep
	if !strings.HasPrefix(resolved[idx+len(marker):], pkgPrefix) {
		return piInstall{Kind: piOther}
	}

	base := resolved[:idx]
	realEntryDir := entryDir
	if real, err := filepath.EvalSymlinks(entryDir); err == nil {
		realEntryDir = real
	}
	switch {
	case filepath.Base(base) == "lib":
		return piInstall{Kind: piNPM, Prefix: filepath.Dir(base), Global: true}
	case goos == "windows" && realEntryDir == base:
		return piInstall{Kind: piNPM, Prefix: base, Global: true}
	case realEntryDir == filepath.Join(base, "node_modules", ".bin"):
		return piInstall{Kind: piNPM, Prefix: base, Global: false}
	default:
		return piInstall{Kind: piOther}
	}
}

func piHasManagedMarker(start string) bool {
	cur := start
	for range 6 {
		if piFileExists(filepath.Join(cur, "install", "managed-install.json")) ||
			piFileExists(filepath.Join(cur, "managed-install.json")) {
			return true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return false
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
	Name:    "pi",
	Desc:    "Pi(官方 pi.dev/install.sh / pi update)",
	Current: binaryVersion("pi"),
	Latest: func(ctx context.Context, o Opts) (string, error) {
		if v, ok := manifestVersion(o, "pi"); ok {
			return v, nil
		}
		return npmLatest(ctx, piPkg)
	},
	Upgrade: func(ctx context.Context, o Opts) error {
		ins := piInstall{Kind: piAbsent}
		if exe, err := exec.LookPath("pi"); err == nil {
			ins = piInstallFor(exe, runtimeGOOS())
		}
		switch ins.Kind {
		case piAbsent:
			if runtimeGOOS() == "windows" {
				return run(ctx, o, "powershell", "-NoProfile", "-Command", "irm https://pi.dev/install.ps1 | iex")
			}
			return runShell(ctx, o, "curl -fsSL https://pi.dev/install.sh | sh")
		case piManaged:
			return run(ctx, o, "pi", "update")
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
			return run(ctx, o, "pi", "update")
		}
	},
}
