package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// --force bypasses the session gate entirely: the gate is never called, the
// agent upgrades even when the gate would skip or abort it, and the warning
// names the running processes that were ignored.
func TestForceSkipsSessionGate(t *testing.T) {
	cases := []struct {
		name string
		kind SessionKind
		why  string
	}{
		{"none", SessionNone, whyNone},
		{"resume only", SessionResumeOnly, whyResumeOnly},
		{"intervene with failing list", SessionIntervene, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			stubProcesses(t, gateProcs)
			terminated := stubTerminate(t)

			oldGate := prepareUpgradeFn
			gateCalls := 0
			prepareUpgradeFn = func(context.Context, Agent, Opts) ([]string, error) {
				gateCalls++
				return nil, ErrSkipped
			}
			t.Cleanup(func() { prepareUpgradeFn = oldGate })

			listCalls, interveneCalls, idleCalls := 0, 0, 0
			a, upgraded := gateAgent(Session{
				Kind:     c.kind,
				Patterns: []string{"/usr/lib/chatgpt"},
				Why:      c.why,
				List: func(context.Context) ([]SessionInfo, error) {
					listCalls++
					return nil, errors.New("--force 下不应查询会话")
				},
				Intervene: func(context.Context, SessionInfo, string) error {
					interveneCalls++
					return nil
				},
				Idle: func(context.Context, SessionInfo) (bool, error) {
					idleCalls++
					return true, nil
				},
			})
			var buf bytes.Buffer
			if err := a.UpgradeChecked(context.Background(), Opts{Out: &buf, Force: true}); err != nil {
				t.Fatalf("--force 下应直接升级,得到 %v", err)
			}
			if !*upgraded {
				t.Error("--force 下应执行升级")
			}
			if gateCalls != 0 {
				t.Errorf("--force 下不应调用会话闸门,实际调用 %d 次", gateCalls)
			}
			if listCalls != 0 || interveneCalls != 0 || idleCalls != 0 {
				t.Errorf("--force 下不应调用会话能力,list=%d intervene=%d idle=%d", listCalls, interveneCalls, idleCalls)
			}
			if len(*terminated) != 0 {
				t.Errorf("--force 下不应终止任何进程,实际 %v", *terminated)
			}
			out := buf.String()
			lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
			if len(lines) != 1 || !strings.HasPrefix(lines[0], "警告:") {
				t.Fatalf("--force 应打印一行警告,实际:\n%s", out)
			}
			for _, p := range gateProcs {
				want := fmt.Sprintf("%d %s", p.PID, p.Args)
				if !strings.Contains(lines[0], want) {
					t.Errorf("警告行应包含被忽略的进程 %q,实际 %q", want, lines[0])
				}
			}
		})
	}
}

func TestForceWarnsWhenNoProcessIsRunning(t *testing.T) {
	stubLookup(t, func(Session) []process { return nil })
	terminated := stubTerminate(t)
	oldGate := prepareUpgradeFn
	gateCalls := 0
	prepareUpgradeFn = func(context.Context, Agent, Opts) ([]string, error) {
		gateCalls++
		return nil, ErrSkipped
	}
	t.Cleanup(func() { prepareUpgradeFn = oldGate })

	a, upgraded := gateAgent(Session{Kind: SessionIntervene, Patterns: []string{"/usr/lib/chatgpt"}})
	var buf bytes.Buffer
	if err := a.UpgradeChecked(context.Background(), Opts{Out: &buf, Force: true}); err != nil {
		t.Fatalf("--force 下应直接升级,得到 %v", err)
	}
	if !*upgraded || gateCalls != 0 || len(*terminated) != 0 {
		t.Errorf("upgraded=%v gateCalls=%d terminated=%v", *upgraded, gateCalls, *terminated)
	}
	if out := buf.String(); !strings.Contains(out, "警告:") || !strings.Contains(out, "--force") || !strings.Contains(out, "跳过会话闸门") {
		t.Errorf("没有运行中的进程时也应打印警告行,实际 %q", out)
	}
}

// --dry-run already skips the gate, so adding --force keeps the behavior
// unchanged and prints no warning.
func TestForceWithDryRunKeepsDryRunBehavior(t *testing.T) {
	stubProcesses(t, gateProcs)
	terminated := stubTerminate(t)
	a, upgraded := gateAgent(Session{
		Kind:     SessionIntervene,
		Patterns: []string{"/usr/lib/chatgpt"},
		List: func(context.Context) ([]SessionInfo, error) {
			return nil, errors.New("演练不应查询会话")
		},
	})
	var buf bytes.Buffer
	if err := a.UpgradeChecked(context.Background(), Opts{Out: &buf, DryRun: true, Force: true}); err != nil {
		t.Fatalf("演练应放行,得到 %v", err)
	}
	if !*upgraded {
		t.Error("演练应继续到升级动作")
	}
	if len(*terminated) != 0 {
		t.Errorf("演练不应终止进程,实际 %v", *terminated)
	}
	if buf.String() != "" {
		t.Errorf("dry-run 加 --force 行为应与 dry-run 相同,实际输出 %q", buf.String())
	}
}
