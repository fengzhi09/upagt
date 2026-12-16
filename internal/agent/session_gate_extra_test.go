package agent

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

// A session with no turn in progress is not sent a prompt, but is still
// waited for and resumed like any other.
func TestPrepareUpgradeSkipsPromptForQuietSession(t *testing.T) {
	stubProcesses(t, gateProcs)
	terminated := stubTerminate(t)
	fastSettle(t, time.Second, time.Millisecond, time.Millisecond)
	sessions := []SessionInfo{{ID: "q1", quiet: true}}
	called := false
	a, upgraded := gateAgent(Session{
		Kind:      SessionIntervene,
		Patterns:  []string{"/usr/lib/chatgpt"},
		List:      func(context.Context) ([]SessionInfo, error) { return sessions, nil },
		Intervene: func(context.Context, SessionInfo, string) error { called = true; return nil },
		Idle:      settledIdle,
		Resume:    resumeByID,
	})
	var buf bytes.Buffer
	if err := a.UpgradeChecked(context.Background(), Opts{Out: &buf}); err != nil {
		t.Fatalf("没有进行中的回合时应继续升级,得到 %v", err)
	}
	if called {
		t.Error("quiet 会话不应收到收尾提示")
	}
	if !*upgraded || !slices.Equal(*terminated, gateProcs) {
		t.Errorf("应终止并升级,upgraded=%v terminated=%v", *upgraded, *terminated)
	}
	wantPrefix := "没有向任何会话发送收尾提示(1 个会话没有进行中的回合),等待收尾,最多 1s\n"
	if out := buf.String(); !strings.HasPrefix(out, wantPrefix) {
		t.Errorf("输出应以 %q 开头,实际:\n%s", wantPrefix, out)
	}
	if out := buf.String(); !strings.Contains(out, "恢复:gated --resume q1") {
		t.Errorf("输出应包含恢复命令,实际:\n%s", out)
	}
}

// When only some sessions have no turn in progress, the others are told and
// the count of skipped prompts is printed.
func TestPrepareUpgradeReportsQuietSessions(t *testing.T) {
	stubProcesses(t, gateProcs)
	stubTerminate(t)
	fastSettle(t, time.Second, time.Millisecond, time.Millisecond)
	sessions := []SessionInfo{{ID: "s1"}, {ID: "q1", quiet: true}}
	var told []string
	a, _ := gateAgent(Session{
		Kind:     SessionIntervene,
		Patterns: []string{"/usr/lib/chatgpt"},
		List:     func(context.Context) ([]SessionInfo, error) { return sessions, nil },
		Intervene: func(_ context.Context, s SessionInfo, _ string) error {
			told = append(told, s.ID)
			return nil
		},
		Idle:   settledIdle,
		Resume: resumeByID,
	})
	var buf bytes.Buffer
	if err := a.UpgradeChecked(context.Background(), Opts{Out: &buf}); err != nil {
		t.Fatalf("应继续升级,得到 %v", err)
	}
	if want := []string{"s1"}; !slices.Equal(told, want) {
		t.Errorf("被通知的会话 = %q,应为 %q", told, want)
	}
	wantPrefix := "已向 1 个运行中会话发送收尾提示,另有 1 个会话没有进行中的回合,未发送,等待收尾,最多 1s\n"
	if out := buf.String(); !strings.HasPrefix(out, wantPrefix) {
		t.Errorf("输出应以 %q 开头,实际:\n%s", wantPrefix, out)
	}
}

// A quiet session with no Intervene entry still passes: there is nothing to
// send it.
func TestPrepareUpgradeQuietOnlyNeedsNoIntervene(t *testing.T) {
	stubProcesses(t, gateProcs)
	stubTerminate(t)
	fastSettle(t, time.Second, time.Millisecond, time.Millisecond)
	a, upgraded := gateAgent(Session{
		Kind:     SessionIntervene,
		Patterns: []string{"/usr/lib/chatgpt"},
		List:     func(context.Context) ([]SessionInfo, error) { return []SessionInfo{{ID: "q1", quiet: true}}, nil },
		Idle:     settledIdle,
	})
	var buf bytes.Buffer
	if err := a.UpgradeChecked(context.Background(), Opts{Out: &buf}); err != nil {
		t.Fatalf("全部 quiet 时不应中止,得到 %v", err)
	}
	if !*upgraded {
		t.Error("应继续升级")
	}
}

// The processes are grabbed again after the settle wait, because an id that
// left in the meantime may now belong to another program.
func TestPrepareUpgradeRegrabsProcessesBeforeTerminate(t *testing.T) {
	stubTerminate(t)
	first := gateProcs
	second := []process{{PID: 9876, Args: "/usr/bin/gated", Exe: "/usr/bin/gated", Argv0: "gated"}}
	calls := 0
	var seen []int
	old := runningProcessesFn
	t.Cleanup(func() { runningProcessesFn = old })
	runningProcessesFn = func(Session) []process {
		calls++
		if calls == 1 {
			return first
		}
		return second
	}
	a, upgraded := gateAgent(Session{
		Kind:     SessionIntervene,
		Patterns: []string{"/usr/bin/gated"},
		List:     func(context.Context) ([]SessionInfo, error) { return nil, nil },
	})
	oldTerm := terminateProcessesFn
	t.Cleanup(func() { terminateProcessesFn = oldTerm })
	terminateProcessesFn = func(procs []process) error {
		for _, p := range procs {
			seen = append(seen, p.PID)
		}
		return nil
	}
	var buf bytes.Buffer
	if err := a.UpgradeChecked(context.Background(), Opts{Out: &buf}); err != nil {
		t.Fatalf("应升级,得到 %v", err)
	}
	if calls < 2 {
		t.Errorf("终止前应重抓进程,实际查了 %d 次", calls)
	}
	if want := []int{9876}; !slices.Equal(seen, want) {
		t.Errorf("终止的进程 = %v,应为重抓后的 %v", seen, want)
	}
	if !*upgraded || !strings.Contains(buf.String(), "已终止 1 个进程:") {
		t.Errorf("输出应列出重抓后的进程,实际:\n%s", buf.String())
	}
}

// Another upagt instance names the agent it upgrades in its own command
// line, and must not make that agent look like it is running.
func TestIsUpagtAndMatchExcludesOtherUpagtInstances(t *testing.T) {
	u1 := proc{PID: 1, Exe: "/home/u/.local/bin/upagt", Argv: []string{"/home/u/.local/bin/upagt", "codex"}}
	u2 := proc{PID: 2, Exe: "", Argv: []string{"upagt", "codex"}}
	real := proc{PID: 3, Exe: "/usr/bin/codex", Argv: []string{"codex"}}
	if !isUpagt(u1) || !isUpagt(u2) {
		t.Errorf("其它 upagt 实例应被识别: %v %v", isUpagt(u1), isUpagt(u2))
	}
	if isUpagt(real) {
		t.Error("codex 不应被当作 upagt")
	}
	got := matchProcesses(tableOf(u1, u2, real), codexAgent.Session)
	if want := []int{3}; !slices.Equal(pids(got), want) {
		t.Errorf("选出的进程 = %v,应为 %v", pids(got), want)
	}
}

func TestProcessReusedAndSameProgram(t *testing.T) {
	oldRow := processRowFn
	t.Cleanup(func() { processRowFn = oldRow })
	grabbed := process{PID: 10, Exe: "/usr/bin/codex", Argv0: "codex"}
	cases := []struct {
		name string
		row  proc
		ok   bool
		want bool
	}{
		{"gone process is not reused", proc{}, false, false},
		{"same executable is the same program", proc{PID: 10, Exe: "/usr/bin/codex", Argv: []string{"codex"}}, true, false},
		{"other executable is reused", proc{PID: 10, Exe: "/usr/bin/other", Argv: []string{"other"}}, true, true},
		{"same argv0 when exe is unreadable", proc{PID: 10, Argv: []string{"codex"}}, true, false},
		{"other argv0 when exe is unreadable", proc{PID: 10, Argv: []string{"other"}}, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			processRowFn = func(pid int) (proc, bool) {
				if pid != 10 {
					t.Errorf("查了 PID %d,应为 10", pid)
				}
				return c.row, c.ok
			}
			p := grabbed
			if !c.ok {
				p = process{PID: 10, Exe: "", Argv0: "codex"}
			}
			if c.name == "same argv0 when exe is unreadable" || c.name == "other argv0 when exe is unreadable" {
				p = process{PID: 10, Argv0: "codex"}
			}
			if got := processReused(p); got != c.want {
				t.Errorf("processReused = %v,应为 %v", got, c.want)
			}
		})
	}
}

// Every id is checked before the first signal, so one whose PID has been
// reused leaves all the others running too.
func TestTerminateProcessesRejectsReusedPID(t *testing.T) {
	oldSignal, oldAlive, oldReused := signalTermFn, processAliveFn, processReusedFn
	t.Cleanup(func() { signalTermFn, processAliveFn, processReusedFn = oldSignal, oldAlive, oldReused })
	signalled := 0
	signalTermFn = func(int) error { signalled++; return nil }
	processAliveFn = func(int) bool { return false }
	processReusedFn = func(p process) bool { return p.PID == 2 }
	procs := []process{{PID: 1, Exe: "/usr/bin/codex"}, {PID: 2, Exe: "/usr/bin/codex"}}
	err := terminateProcesses(procs)
	if err == nil {
		t.Fatal("PID 被复用时应当报错")
	}
	if !strings.Contains(err.Error(), "终止失败") || !strings.Contains(err.Error(), "2") {
		t.Errorf("错误应说明 PID 2 被复用,得到 %v", err)
	}
	if signalled != 0 {
		t.Errorf("发现复用后不应向任何进程发信号,实际发了 %d 次", signalled)
	}
}
