package agent

import (
	"context"
	"runtime"
)

var mcodeAgent = Agent{
	Name:    "mcode",
	Desc:    "MiniMax Code(官方 install.sh / mcode update)",
	Current: binaryVersion("mcode"),
	Latest: func(ctx context.Context, o Opts) (string, error) {
		if v, ok := manifestVersion(o, "mcode"); ok {
			return v, nil
		}
		return npmLatest(ctx, "@minimax-ai/code")
	},
	Interactive: func(ctx context.Context, o Opts) bool { return !o.DryRun && have("mcode") },
	Session: Session{
		Kind:     SessionResumeOnly,
		Patterns: []string{`^minimax-code( |$)`},
		Why:      whyResumeOnly,
	},
	Upgrade: func(ctx context.Context, o Opts) error {
		if !have("mcode") {
			if runtime.GOOS == "windows" {
				return run(ctx, o, "powershell", "-NoProfile", "-Command", "irm https://filecdn.minimax.chat/public/install.ps1 | iex")
			}
			return runShell(ctx, o, "curl -fsSL https://filecdn.minimax.chat/public/install.sh | bash")
		}
		return run(ctx, o, "mcode", "update")
	},
}
