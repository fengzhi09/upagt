// Package agent holds the registry of upgradable agent CLIs.
package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"runtime"

	"github.com/fengzhi09/upagt/internal/manifest"
	"github.com/fengzhi09/upagt/internal/ver"
)

// ErrNotInstalled reports that the agent is absent on this machine.
var ErrNotInstalled = errors.New("未安装")

// State is the comparison between the installed and the latest version.
type State int

const (
	StateUnknown State = iota
	StateNotInstalled
	StateUpToDate
	StateUpgradable
	StateUnsupported
)

// String renders the state for the interface.
func (s State) String() string {
	switch s {
	case StateNotInstalled:
		return "未安装"
	case StateUpToDate:
		return "已是最新"
	case StateUpgradable:
		return "可升级"
	case StateUnsupported:
		return "不支持"
	default:
		return "查询失败"
	}
}

// Action describes what an upgrade invocation will do for an agent.
type Action int

const (
	ActionUnknown Action = iota
	ActionInstall
	ActionUpdate
	ActionUnsupported
)

// String renders the action for the interface.
func (a Action) String() string {
	switch a {
	case ActionInstall:
		return "新装"
	case ActionUpdate:
		return "更新"
	case ActionUnsupported:
		return "不支持"
	default:
		return "未知"
	}
}

// ActionFor maps a probe state to the action upagt will take.
func ActionFor(st State) Action {
	switch st {
	case StateNotInstalled:
		return ActionInstall
	case StateUnsupported:
		return ActionUnsupported
	case StateUpToDate, StateUpgradable:
		return ActionUpdate
	default:
		return ActionUnknown
	}
}

// Opts carries per-run options.
type Opts struct {
	GHProxy  string
	DryRun   bool
	Force    bool
	Manifest *manifest.Manifest
	In       io.Reader
	Out      io.Writer
}

// Agent describes one upgradable CLI.
type Agent struct {
	Name    string
	Desc    string
	Current func(ctx context.Context) (string, error)
	Latest  func(ctx context.Context, o Opts) (string, error)
	Upgrade func(ctx context.Context, o Opts) error
	// Compare overrides the default semantic-version comparison, for agents
	// such as git checkouts whose version is a commit hash.
	Compare func(cur, latest string) State
	// Interactive reports whether upgrading this agent may prompt on the terminal.
	Interactive func(ctx context.Context, o Opts) bool
	// Session says what upagt can do about the sessions of the running
	// agent. The zero value never stops an upgrade.
	Session Session
	// Uninstall, Interrupt and ConfigDir come from the agent's configuration file.
	Uninstall string
	Interrupt string
	ConfigDir string
}

// All is the registry, ordered by name.
var All = []Agent{
	chatgptAgent,
	claudeAgent,
	claudeDesktopAgent,
	codexAgent,
	comfyuiAgent,
	comfyuiDesktopAgent,
	dshAgent,
	kimiAgent,
	kimiDesktopAgent,
	mcodeAgent,
	mcodeDesktopAgent,
	orcaAgent,
	piAgent,
	zcodeAgent,
}

// Lookup finds an agent by its command-line name.
func Lookup(name string) (Agent, bool) {
	for _, a := range All {
		if a.Name == name {
			return a, true
		}
	}
	return Agent{}, false
}

// Platform is the manifest spelling of the running platform.
func Platform() string {
	return manifest.Platform(runtimeGOOS(), runtimeGOARCH())
}

// Supported reports whether the manifest allows this agent on this platform.
// An agent the manifest says nothing about is treated as supported.
func (a Agent) Supported(o Opts) bool {
	ok, _ := o.Manifest.Supports(a.Name, Platform())
	return ok
}

// UpgradeChecked runs the upgrade unless the manifest rules the platform out
// or the session gate stops it because the agent is running. What the gate
// closed is to be resumed by hand, so the gate's resume commands are printed
// once the upgrade went through.
func (a Agent) UpgradeChecked(ctx context.Context, o Opts) error {
	if !a.Supported(o) {
		return fmt.Errorf("%s 不支持当前平台 %s", a.Name, Platform())
	}
	printBackupHints(a, o)
	var resume []string
	if o.Force {
		if !o.DryRun {
			warnForce(o, a)
		}
	} else {
		var err error
		resume, err = prepareUpgradeFn(ctx, a, o)
		if err != nil {
			return err
		}
	}
	if err := a.Upgrade(ctx, o); err != nil {
		return err
	}
	for _, line := range resume {
		fmt.Fprintln(outWriter(o), line)
	}
	return nil
}

// UpgradeVerified runs UpgradeChecked and, unless DryRun is set, re-probes the
// agent to confirm it actually reached the latest version.
func (a Agent) UpgradeVerified(ctx context.Context, o Opts) error {
	if err := a.UpgradeChecked(ctx, o); err != nil {
		return err
	}
	if o.DryRun {
		return nil
	}
	cur, latest, st, err := Evaluate(ctx, a, o)
	if err != nil {
		if errors.Is(err, ErrLatestUnknown) {
			fmt.Fprintf(o.Out, "提示:%s 没有可查询的最新版本接口,已按官方渠道安装最新包,当前版本 %s\n", a.Name, versionOrDash(cur))
			return nil
		}
		return fmt.Errorf("升级后版本探测失败: %w", err)
	}
	if st != StateUpToDate {
		return fmt.Errorf("升级后版本仍是 %s,最新是 %s (%s);升级命令已返回成功,但版本没有变化", versionOrDash(cur), versionOrDash(latest), st)
	}
	return nil
}

func versionOrDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// SudoNeedsPassword reports whether running sudo non-interactively would ask
// for a password. Always returns false on Windows.
func SudoNeedsPassword() bool {
	if runtime.GOOS == "windows" {
		return false
	}
	return exec.Command("sudo", "-n", "true").Run() != nil
}

// Evaluate probes the installed and the latest version and compares them. An
// agent the manifest does not support on this platform short-circuits to
// StateUnsupported without touching the network.
func Evaluate(ctx context.Context, a Agent, o Opts) (cur, latest string, st State, err error) {
	if !a.Supported(o) {
		return "", "", StateUnsupported, nil
	}
	cur, curErr := a.Current(ctx)
	latest, latErr := a.Latest(ctx, o)
	cur, latest = ver.Normalize(cur), ver.Normalize(latest)
	if errors.Is(curErr, ErrNotInstalled) {
		return "", latest, StateNotInstalled, nil
	}
	if curErr != nil {
		return "", latest, StateUnknown, curErr
	}
	if latErr != nil {
		return cur, "", StateUnknown, latErr
	}
	if a.Compare != nil {
		return cur, latest, a.Compare(cur, latest), nil
	}
	return cur, latest, semverState(cur, latest), nil
}

// semverState compares two versions with the epoch and semantic-version
// rules.
func semverState(cur, latest string) State {
	cmp, ok := epochCompare(cur, latest)
	if !ok {
		return StateUnknown
	}
	if cmp < 0 {
		return StateUpgradable
	}
	return StateUpToDate
}

func manifestVersion(o Opts, name string) (string, bool) {
	if o.Manifest == nil {
		return "", false
	}
	e, ok := o.Manifest.Agents[name]
	if !ok || e.Version == "" {
		return "", false
	}
	return e.Version, true
}

func manifestURL(o Opts, name string) (string, bool) {
	if o.Manifest == nil {
		return "", false
	}
	e, ok := o.Manifest.Agents[name]
	if !ok || e.URL == "" {
		return "", false
	}
	return e.URL, true
}
