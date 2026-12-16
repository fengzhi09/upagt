package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

var comfyDir = filepath.Join(homeDir(), "ComfyUI")

func homeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

func isGitRepo(dir string) bool {
	if dir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

func shortSHA(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

var comfyuiAgent = Agent{
	Name: "comfyui",
	Desc: "ComfyUI(git)",
	Current: func(ctx context.Context) (string, error) {
		if !isGitRepo(comfyDir) {
			return "", ErrNotInstalled
		}
		return output(ctx, "git", "-C", comfyDir, "rev-parse", "--short", "HEAD")
	},
	Latest: func(ctx context.Context, o Opts) (string, error) {
		if v, ok := manifestVersion(o, "comfyui"); ok {
			return v, nil
		}
		if !isGitRepo(comfyDir) {
			return "", ErrNotInstalled
		}
		out, err := output(ctx, "git", "-C", comfyDir, "ls-remote", "origin", "HEAD")
		if err != nil {
			return "", err
		}
		fields := strings.Fields(out)
		if len(fields) == 0 {
			return "", errors.New("git ls-remote 没有输出")
		}
		return shortSHA(fields[0]), nil
	},
	Compare: func(cur, latest string) State {
		if cur == latest {
			return StateUpToDate
		}
		return StateUpgradable
	},
	Upgrade: func(ctx context.Context, o Opts) error {
		if !isGitRepo(comfyDir) {
			return run(ctx, o, "git", "clone", "https://github.com/comfyanonymous/ComfyUI", comfyDir)
		}
		return run(ctx, o, "git", "-C", comfyDir, "pull")
	},
	Session: Session{
		Kind: SessionNone,
		// The server is usually started from inside the checkout as
		// "python main.py", which leaves the checkout out of the command
		// line. The working directory is what tells it from any other
		// python program with a main.py entry.
		Patterns: []string{`(^|/)python[0-9.]*$`, `(^|/)main\.py$`},
		Cwd:      comfyDir,
		Why:      whyNone,
	},
}
