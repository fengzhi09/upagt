package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
)

// npmVersion extracts the version field from a registry "latest" document.
func npmVersion(body []byte) (string, error) {
	var doc struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return "", err
	}
	if doc.Version == "" {
		return "", fmt.Errorf("npm 响应缺少 version 字段")
	}
	return doc.Version, nil
}

func npmLatest(ctx context.Context, pkg string) (string, error) {
	body, err := fetch(ctx, "https://registry.npmjs.org/"+pkg+"/latest", "")
	if err != nil {
		return "", err
	}
	return npmVersion(body)
}

// npmUpgrade installs the package globally. Windows has no sudo and needs the
// shell to resolve npm.cmd.
func npmUpgrade(ctx context.Context, o Opts, pkg string, allowScripts []string) error {
	args := []string{"install", "-g", pkg + "@latest"}
	if len(allowScripts) > 0 {
		args = append(args, "--allow-scripts="+strings.Join(allowScripts, ","))
	}
	if runtime.GOOS == "windows" {
		return run(ctx, o, "cmd", append([]string{"/c", "npm"}, args...)...)
	}
	return run(ctx, o, "sudo", append([]string{"npm"}, args...)...)
}

// npmAgent builds an agent installed through a global npm package.
func npmAgent(name, desc, bin, pkg string, allowScripts []string, pre func(ctx context.Context, o Opts) error) Agent {
	return Agent{
		Name:    name,
		Desc:    desc,
		Current: binaryVersion(bin),
		Latest: func(ctx context.Context, o Opts) (string, error) {
			if v, ok := manifestVersion(o, name); ok {
				return v, nil
			}
			return npmLatest(ctx, pkg)
		},
		Upgrade: func(ctx context.Context, o Opts) error {
			if pre != nil {
				if err := pre(ctx, o); err != nil {
					return err
				}
			}
			return npmUpgrade(ctx, o, pkg, allowScripts)
		},
	}
}

var claudeAgent = npmAgent("claude", "Claude Code(npm @anthropic-ai/claude-code)", "claude", "@anthropic-ai/claude-code", []string{"@anthropic-ai/claude-code"}, nil)

var codexAgent = npmAgent("codex", "OpenAI Codex CLI(npm @openai/codex)", "codex", "@openai/codex", nil, nil)

var dshAgent = npmAgent("dsh", "DeepSeek Harness(npm @deepseek-ai/dsh)", "dsh", "@deepseek-ai/dsh", nil, nil)

var kimiAgent = npmAgent("kimi", "Kimi Code CLI(npm @moonshot-ai/kimi-code)", "kimi", "@moonshot-ai/kimi-code", nil, ensureKimiAllowScripts)

// ensureKimiAllowScripts adds the packages whose install scripts npm would
// otherwise ask about interactively to the user-level allow-scripts list.
func ensureKimiAllowScripts(ctx context.Context, o Opts) error {
	if !have("npm") {
		return nil
	}
	current, err := output(ctx, "npm", "config", "get", "allow-scripts", "--location=user")
	if err != nil || current == "undefined" {
		current = ""
	}
	merged := current
	for _, pkg := range []string{"@moonshot-ai/kimi-code", "node-pty"} {
		if !containsToken(merged, pkg) {
			if merged != "" {
				merged += ","
			}
			merged += pkg
		}
	}
	if merged == current {
		return nil
	}
	return run(ctx, o, "npm", "config", "set", "allow-scripts="+merged, "--location=user")
}

func containsToken(list, token string) bool {
	for _, item := range strings.Split(list, ",") {
		if strings.TrimSpace(item) == token {
			return true
		}
	}
	return false
}
