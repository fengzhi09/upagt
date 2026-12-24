package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fengzhi09/upagt/internal/manifest"
)

// gateAgent builds an agent whose upgrade only records that it ran, with the
// given session capability.
func gateAgent(session Session) (Agent, *bool) {
	upgraded := new(bool)
	return Agent{
		Name:    "gated",
		Session: session,
		Upgrade: func(context.Context, Opts) error {
			*upgraded = true
			return nil
		},
	}, upgraded
}

// stubLookup replaces the process lookup and records nothing.
func stubLookup(t *testing.T, fn func(Session) []process) {
	t.Helper()
	old := runningProcessesFn
	runningProcessesFn = fn
	t.Cleanup(func() { runningProcessesFn = old })
}

// fastSettle shrinks the settle timings, so neither a settle timeout nor a
// poll slows a test down.
func fastSettle(t *testing.T, timeout, grace, poll time.Duration) {
	t.Helper()
	oldTimeout, oldGrace, oldPoll := settleTimeout, settleGrace, settlePoll
	t.Cleanup(func() { settleTimeout, settleGrace, settlePoll = oldTimeout, oldGrace, oldPoll })
	settleTimeout, settleGrace, settlePoll = timeout, grace, poll
}

var gateProcs = []process{
	{PID: 4321, Args: "/usr/lib/chatgpt/ChatGPT"},
	{PID: 4322, Args: "/usr/lib/chatgpt/resources/codex app-server"},
}

// gateSessions is the two sessions a reachable agent holds in the gate
// tests.
var gateSessions = []SessionInfo{{ID: "s1", PID: 4322}, {ID: "s2", PID: 4322}}

func listGateSessions(context.Context) ([]SessionInfo, error) {
	return gateSessions, nil
}

func resumeByID(s SessionInfo) string {
	return "gated --resume " + s.ID
}

// A dry run replaces nothing, so the gate neither looks for the agent nor
// stops it, whatever its sessions are.
func TestPrepareUpgradeDryRunPasses(t *testing.T) {
	looked := false
	stubLookup(t, func(Session) []process {
		looked = true
		return gateProcs
	})
	terminated := stubTerminate(t)
	var buf bytes.Buffer
	for _, kind := range []SessionKind{SessionNone, SessionResumeOnly, SessionIntervene} {
		a, upgraded := gateAgent(Session{Kind: kind, Patterns: []string{"/usr/lib/chatgpt"}, Why: whyNone})
		o := Opts{DryRun: true, Out: &buf}
		if err := a.UpgradeChecked(context.Background(), o); err != nil {
			t.Fatalf("%v:演练时应当放行,得到 %v", kind, err)
		}
		if !*upgraded {
			t.Errorf("%v:演练时应继续到升级动作", kind)
		}
	}
	if looked {
		t.Error("演练时不应查找进程")
	}
	if len(*terminated) != 0 {
		t.Error("演练时不应终止进程")
	}
	if buf.String() != "" {
		t.Errorf("演练时闸门不应打印,实际 %q", buf.String())
	}
}

// An agent that is not running is upgraded as before, whether it has
// patterns or not.
func TestPrepareUpgradePassesWhenNotRunning(t *testing.T) {
	stubLookup(t, func(Session) []process { return nil })
	terminated := stubTerminate(t)

	a, upgraded := gateAgent(Session{Kind: SessionNone, Why: whyNone})
	if err := a.UpgradeChecked(context.Background(), Opts{}); err != nil {
		t.Fatalf("没有运行检测模式时应当放行,得到 %v", err)
	}
	if !*upgraded {
		t.Error("没有运行检测模式时应继续到升级动作")
	}

	looked := false
	stubLookup(t, func(Session) []process {
		looked = true
		return nil
	})
	a, upgraded = gateAgent(Session{Kind: SessionResumeOnly, Patterns: []string{"kimi-code/dist"}, Why: whyResumeOnly})
	var buf bytes.Buffer
	if err := a.UpgradeChecked(context.Background(), Opts{Out: &buf}); err != nil {
		t.Fatalf("没有匹配进程时应当放行,得到 %v", err)
	}
	if !*upgraded {
		t.Error("没有匹配进程时应继续到升级动作")
	}
	if !looked {
		t.Error("有运行检测模式时应查找进程")
	}
	if buf.String() != "" {
		t.Errorf("放行时闸门不应打印,实际 %q", buf.String())
	}
	if len(*terminated) != 0 {
		t.Error("没有匹配进程时不应终止进程")
	}
}

// An agent upagt cannot reach while it runs is skipped: the reason and the
// processes are printed, nothing is terminated, nothing is upgraded.
func TestPrepareUpgradeSkipsUnreachableAgent(t *testing.T) {
	stubProcesses(t, gateProcs)
	terminated := stubTerminate(t)
	for _, c := range []struct {
		kind SessionKind
		why  string
	}{
		{SessionNone, whyNone},
		{SessionResumeOnly, whyResumeOnly},
	} {
		var buf bytes.Buffer
		a, upgraded := gateAgent(Session{
			Kind:     c.kind,
			Patterns: []string{"/usr/lib/chatgpt"},
			Why:      c.why,
		})
		err := a.UpgradeChecked(context.Background(), Opts{Out: &buf})
		if !errors.Is(err, ErrSkipped) || errors.Is(err, ErrAborted) {
			t.Errorf("%v:应返回 ErrSkipped,得到 %v", c.kind, err)
		}
		if *upgraded {
			t.Errorf("%v:跳过时不应升级", c.kind)
		}
		if len(*terminated) != 0 {
			t.Errorf("%v:跳过时不应终止进程,实际 %v", c.kind, *terminated)
		}
		want := "跳过 gated:" + c.why
		out := buf.String()
		if !strings.HasPrefix(out, want+"\n") {
			t.Errorf("%v:输出应以 %q 开头,实际:\n%s", c.kind, want, out)
		}
		for _, p := range gateProcs {
			if !strings.Contains(out, fmt.Sprintf("  %d %s\n", p.PID, p.Args)) {
				t.Errorf("%v:输出应列出进程 %d 与命令行,实际:\n%s", c.kind, p.PID, out)
			}
		}
		// The interface shows the error alone, so it has to carry the reason.
		if err == nil || err.Error() != want {
			t.Errorf("%v:错误文案应为 %q,得到 %v", c.kind, want, err)
		}
	}
}

// An agent upagt could reach is not upgraded when its sessions cannot be
// listed: the upgrade is aborted, nothing is terminated.
func TestPrepareUpgradeAbortsWhenListIsMissing(t *testing.T) {
	stubProcesses(t, gateProcs)
	terminated := stubTerminate(t)
	var buf bytes.Buffer
	a, upgraded := gateAgent(Session{Kind: SessionIntervene, Patterns: []string{"/usr/lib/chatgpt"}})
	err := a.UpgradeChecked(context.Background(), Opts{Out: &buf})
	if !errors.Is(err, ErrAborted) || errors.Is(err, ErrSkipped) {
		t.Fatalf("应返回 ErrAborted,得到 %v", err)
	}
	if *upgraded {
		t.Error("中止时不应升级")
	}
	if len(*terminated) != 0 {
		t.Errorf("中止时不应终止进程,实际 %v", *terminated)
	}
	want := "中止 gated:查不了运行中的会话,未终止进程"
	if out := buf.String(); !strings.HasPrefix(out, want+"\n") {
		t.Errorf("输出应以 %q 开头,实际:\n%s", want, out)
	}
	if err.Error() != want {
		t.Errorf("错误文案应为 %q,得到 %q", want, err.Error())
	}
}

// A session listing that fails is not a sign that nothing runs: the upgrade
// is aborted and the error is shown.
func TestPrepareUpgradeAbortsWhenListFails(t *testing.T) {
	stubProcesses(t, gateProcs)
	terminated := stubTerminate(t)
	listErr := errors.New("claude agents --json: exit status 1")
	a, upgraded := gateAgent(Session{
		Kind:     SessionIntervene,
		Patterns: []string{"/usr/lib/chatgpt"},
		List: func(context.Context) ([]SessionInfo, error) {
			return nil, listErr
		},
	})
	var buf bytes.Buffer
	err := a.UpgradeChecked(context.Background(), Opts{Out: &buf})
	if !errors.Is(err, ErrAborted) {
		t.Fatalf("应返回 ErrAborted,得到 %v", err)
	}
	if *upgraded || len(*terminated) != 0 {
		t.Errorf("中止时不应升级或终止进程,upgraded=%v terminated=%v", *upgraded, *terminated)
	}
	want := "中止 gated:查询会话失败:claude agents --json: exit status 1,未终止进程"
	if out := buf.String(); !strings.HasPrefix(out, want+"\n") {
		t.Errorf("输出应以 %q 开头,实际:\n%s", want, out)
	}
}

// Sessions the gate can list but not tell are left alone: nothing is
// terminated and nothing is upgraded.
func TestPrepareUpgradeAbortsWhenInterveneIsMissing(t *testing.T) {
	stubProcesses(t, gateProcs)
	terminated := stubTerminate(t)
	a, upgraded := gateAgent(Session{
		Kind:     SessionIntervene,
		Patterns: []string{"/usr/lib/chatgpt"},
		List:     listGateSessions,
		Idle:     settledIdle,
		Resume:   resumeByID,
	})
	var buf bytes.Buffer
	err := a.UpgradeChecked(context.Background(), Opts{Out: &buf})
	if !errors.Is(err, ErrAborted) {
		t.Fatalf("应返回 ErrAborted,得到 %v", err)
	}
	if *upgraded || len(*terminated) != 0 {
		t.Errorf("中止时不应升级或终止进程,upgraded=%v terminated=%v", *upgraded, *terminated)
	}
	want := "中止 gated:没有能向运行中会话发收尾提示的入口,未终止进程"
	if out := buf.String(); !strings.HasPrefix(out, want+"\n") {
		t.Errorf("输出应以 %q 开头,实际:\n%s", want, out)
	}
}

// An agent the gate can reach has every session told with the fixed prompt,
// waits until they are idle, is terminated and upgraded, and ends with the
// commands that bring the sessions back.
func TestPrepareUpgradeIntervenesWaitsTerminatesAndResumes(t *testing.T) {
	stubProcesses(t, gateProcs)
	terminated := stubTerminate(t)
	fastSettle(t, time.Second, time.Second, time.Millisecond)
	var told []string
	polls := 0
	a := Agent{
		Name: "gated",
		Session: Session{
			Kind:     SessionIntervene,
			Patterns: []string{"/usr/lib/chatgpt"},
			List:     listGateSessions,
			Intervene: func(_ context.Context, s SessionInfo, prompt string) error {
				told = append(told, s.ID+"|"+prompt)
				return nil
			},
			Idle: func(context.Context, SessionInfo) (bool, error) {
				polls++
				// Busy in the first round, idle after.
				return polls > len(gateSessions), nil
			},
			Resume: resumeByID,
		},
		Upgrade: func(_ context.Context, o Opts) error {
			fmt.Fprintln(o.Out, "upgrade ran")
			return nil
		},
	}
	var buf bytes.Buffer
	if err := a.UpgradeChecked(context.Background(), Opts{Out: &buf}); err != nil {
		t.Fatalf("干预成功时应升级,得到 %v", err)
	}
	if want := []string{"s1|" + intervenePrompt, "s2|" + intervenePrompt}; !slices.Equal(told, want) {
		t.Errorf("被通知的会话 = %q,应为 %q", told, want)
	}
	if intervenePrompt != "upagt 即将升级本程序，请保存进度并结束当前回合" {
		t.Errorf("提示词应为用户定下的固定文案,实际 %q", intervenePrompt)
	}
	if polls <= len(gateSessions) {
		t.Errorf("会话空闲前应轮询收尾状态,实际查了 %d 次", polls)
	}
	if !slices.Equal(*terminated, gateProcs) {
		t.Errorf("应终止查到的进程 %v,实际 %v", gateProcs, *terminated)
	}
	want := strings.Join([]string{
		"已向 2 个运行中会话发送收尾提示,等待收尾,最多 1s",
		"已终止 2 个进程:",
		"  4321 /usr/lib/chatgpt/ChatGPT",
		"  4322 /usr/lib/chatgpt/resources/codex app-server",
		"upgrade ran",
		"恢复:gated --resume s1",
		"恢复:gated --resume s2",
		"",
	}, "\n")
	if out := buf.String(); out != want {
		t.Errorf("输出应为:\n%s实际:\n%s", want, out)
	}
}

// A session that cannot be told leaves the agent alone: the upgrade is
// aborted before anything is terminated.
func TestPrepareUpgradeAbortsWhenInterveneFails(t *testing.T) {
	stubProcesses(t, gateProcs)
	terminated := stubTerminate(t)
	refused := errors.New("was not sent: the session is waiting for an answer")
	a, upgraded := gateAgent(Session{
		Kind:     SessionIntervene,
		Patterns: []string{"/usr/lib/chatgpt"},
		List:     listGateSessions,
		Intervene: func(_ context.Context, s SessionInfo, _ string) error {
			if s.ID == "s2" {
				return refused
			}
			return nil
		},
		Idle: func(context.Context, SessionInfo) (bool, error) {
			t.Error("干预失败后不应再等收尾")
			return true, nil
		},
		Resume: resumeByID,
	})
	var buf bytes.Buffer
	err := a.UpgradeChecked(context.Background(), Opts{Out: &buf})
	if !errors.Is(err, ErrAborted) || errors.Is(err, ErrSkipped) {
		t.Fatalf("应返回 ErrAborted,得到 %v", err)
	}
	if *upgraded || len(*terminated) != 0 {
		t.Errorf("中止时不应升级或终止进程,upgraded=%v terminated=%v", *upgraded, *terminated)
	}
	want := "中止 gated:向会话 s2 发送收尾提示失败:was not sent: the session is waiting for an answer,未终止进程"
	out := buf.String()
	if !strings.HasPrefix(out, want+"\n运行中的进程:\n") {
		t.Errorf("输出应以 %q 与进程列表开头,实际:\n%s", want, out)
	}
	if strings.Contains(out, "恢复:") {
		t.Errorf("中止时不应打印恢复命令,实际:\n%s", out)
	}
}

// Sessions that never finish their turn are not terminated: the upgrade is
// aborted when the settle times out.
func TestPrepareUpgradeAbortsWhenSettleTimesOut(t *testing.T) {
	stubProcesses(t, gateProcs)
	terminated := stubTerminate(t)
	fastSettle(t, 30*time.Millisecond, time.Millisecond, 5*time.Millisecond)
	polls := 0
	a, upgraded := gateAgent(Session{
		Kind:      SessionIntervene,
		Patterns:  []string{"/usr/lib/chatgpt"},
		List:      listGateSessions,
		Intervene: func(context.Context, SessionInfo, string) error { return nil },
		Idle: func(context.Context, SessionInfo) (bool, error) {
			polls++
			return false, nil
		},
		Resume: resumeByID,
	})
	var buf bytes.Buffer
	err := a.UpgradeChecked(context.Background(), Opts{Out: &buf})
	if !errors.Is(err, ErrAborted) || errors.Is(err, ErrSkipped) {
		t.Fatalf("应返回 ErrAborted,得到 %v", err)
	}
	if *upgraded || len(*terminated) != 0 {
		t.Errorf("收尾超时不应升级或终止进程,upgraded=%v terminated=%v", *upgraded, *terminated)
	}
	if polls < 2 {
		t.Errorf("超时前应轮询收尾状态,实际查了 %d 次", polls)
	}
	want := "已向 2 个运行中会话发送收尾提示,等待收尾,最多 30ms\n中止 gated:等待会话收尾超时(30ms),未终止进程\n"
	if out := buf.String(); !strings.HasPrefix(out, want) {
		t.Errorf("输出应以 %q 开头,实际:\n%s", want, out)
	}
}

// An idle answer that fails does not mean the session is idle: the upgrade
// is aborted with the error.
func TestPrepareUpgradeAbortsWhenIdleFails(t *testing.T) {
	stubProcesses(t, gateProcs)
	terminated := stubTerminate(t)
	a, upgraded := gateAgent(Session{
		Kind:      SessionIntervene,
		Patterns:  []string{"/usr/lib/chatgpt"},
		List:      listGateSessions,
		Intervene: func(context.Context, SessionInfo, string) error { return nil },
		Idle: func(_ context.Context, s SessionInfo) (bool, error) {
			if s.ID == "s2" {
				return false, errors.New("database is locked")
			}
			return true, nil
		},
		Resume: resumeByID,
	})
	var buf bytes.Buffer
	err := a.UpgradeChecked(context.Background(), Opts{Out: &buf})
	if !errors.Is(err, ErrAborted) {
		t.Fatalf("应返回 ErrAborted,得到 %v", err)
	}
	if *upgraded || len(*terminated) != 0 {
		t.Errorf("中止时不应升级或终止进程,upgraded=%v terminated=%v", *upgraded, *terminated)
	}
	want := "已向 2 个运行中会话发送收尾提示,等待收尾,最多 1m0s\n中止 gated:查询会话 s2 是否空闲失败:database is locked,未终止进程\n"
	if out := buf.String(); !strings.HasPrefix(out, want) {
		t.Errorf("输出应以 %q 开头,实际:\n%s", want, out)
	}
}

// An agent that cannot say whether its sessions are idle gets a fixed grace
// period instead of a poll, then is terminated and upgraded as usual.
func TestPrepareUpgradeWaitsGraceWhenIdleIsUnknown(t *testing.T) {
	stubProcesses(t, gateProcs)
	terminated := stubTerminate(t)
	const grace = 40 * time.Millisecond
	fastSettle(t, time.Second, grace, time.Millisecond)
	a, upgraded := gateAgent(Session{
		Kind:      SessionIntervene,
		Patterns:  []string{"/usr/lib/chatgpt"},
		List:      listGateSessions,
		Intervene: func(context.Context, SessionInfo, string) error { return nil },
		Resume:    resumeByID,
	})
	var buf bytes.Buffer
	start := time.Now()
	if err := a.UpgradeChecked(context.Background(), Opts{Out: &buf}); err != nil {
		t.Fatalf("宽限期过后应升级,得到 %v", err)
	}
	if waited := time.Since(start); waited < grace {
		t.Errorf("Idle 为 nil 时应固定等待 %s,实际 %s", grace, waited)
	}
	if !*upgraded || !slices.Equal(*terminated, gateProcs) {
		t.Errorf("宽限期过后应终止并升级,upgraded=%v terminated=%v", *upgraded, *terminated)
	}
	want := fmt.Sprintf("已向 2 个运行中会话发送收尾提示,查不了是否空闲,固定等待 %s\n", grace)
	if out := buf.String(); !strings.HasPrefix(out, want) {
		t.Errorf("输出应以 %q 开头,实际:\n%s", want, out)
	}
}

// Cancelling the run while the gate waits ends the wait at once; nothing is
// terminated.
func TestPrepareUpgradeAbortsWhenCancelledWhileSettling(t *testing.T) {
	stubProcesses(t, gateProcs)
	terminated := stubTerminate(t)
	a, upgraded := gateAgent(Session{
		Kind:      SessionIntervene,
		Patterns:  []string{"/usr/lib/chatgpt"},
		List:      listGateSessions,
		Intervene: func(context.Context, SessionInfo, string) error { return nil },
		Resume:    resumeByID,
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var buf bytes.Buffer
	start := time.Now()
	err := a.UpgradeChecked(ctx, Opts{Out: &buf})
	if !errors.Is(err, ErrAborted) {
		t.Fatalf("应返回 ErrAborted,得到 %v", err)
	}
	if waited := time.Since(start); waited > time.Second {
		t.Errorf("取消后不应等完宽限期,实际等了 %s", waited)
	}
	if *upgraded || len(*terminated) != 0 {
		t.Errorf("中止时不应升级或终止进程,upgraded=%v terminated=%v", *upgraded, *terminated)
	}
	want := "已向 2 个运行中会话发送收尾提示,查不了是否空闲,固定等待 10s\n中止 gated:等待会话收尾被打断:context canceled,未终止进程\n"
	if out := buf.String(); !strings.HasPrefix(out, want) {
		t.Errorf("输出应以 %q 开头,实际:\n%s", want, out)
	}
}

// A process that refuses to quit fails the upgrade, and nothing says the
// sessions are to be resumed: they were not upgraded away.
func TestPrepareUpgradeAbortsWhenTerminateFails(t *testing.T) {
	stubProcesses(t, gateProcs)
	stubTerminateFailure(t, errors.New("进程 4321 在 5s 内没有退出"))
	fastSettle(t, time.Second, time.Millisecond, time.Millisecond)
	a, upgraded := gateAgent(Session{
		Kind:      SessionIntervene,
		Patterns:  []string{"/usr/lib/chatgpt"},
		List:      listGateSessions,
		Intervene: func(context.Context, SessionInfo, string) error { return nil },
		Idle:      settledIdle,
		Resume:    resumeByID,
	})
	var buf bytes.Buffer
	err := a.UpgradeChecked(context.Background(), Opts{Out: &buf})
	if !errors.Is(err, ErrAborted) || errors.Is(err, ErrSkipped) {
		t.Fatalf("应返回 ErrAborted,得到 %v", err)
	}
	if *upgraded {
		t.Error("终止失败时不应升级")
	}
	want := "已向 2 个运行中会话发送收尾提示,等待收尾,最多 1s\n中止 gated:终止进程失败:进程 4321 在 5s 内没有退出,未升级\n运行中的进程:\n"
	if out := buf.String(); !strings.HasPrefix(out, want) {
		t.Errorf("输出应以 %q 开头,实际:\n%s", want, out)
	}
	if !strings.Contains(buf.String(), "恢复:gated --resume s1") || !strings.Contains(buf.String(), "恢复:gated --resume s2") {
		t.Errorf("终止失败时也应打印恢复命令,实际:\n%s", buf.String())
	}
}

// The resume commands come after the upgrade and only when it succeeded:
// an upgrade that fails leaves the commands unprinted, the way a stop does.
func TestResumeCommandsFollowASuccessfulUpgradeOnly(t *testing.T) {
	stubProcesses(t, gateProcs)
	stubTerminate(t)
	fastSettle(t, time.Second, time.Millisecond, time.Millisecond)
	upgradeErr := errors.New("sudo: a password is required")
	a := Agent{
		Name: "gated",
		Session: Session{
			Kind:      SessionIntervene,
			Patterns:  []string{"/usr/lib/chatgpt"},
			List:      listGateSessions,
			Intervene: func(context.Context, SessionInfo, string) error { return nil },
			Idle:      settledIdle,
			Resume:    resumeByID,
		},
		Upgrade: func(context.Context, Opts) error { return upgradeErr },
	}
	var buf bytes.Buffer
	if err := a.UpgradeChecked(context.Background(), Opts{Out: &buf}); !errors.Is(err, upgradeErr) {
		t.Fatalf("应返回升级的错误,得到 %v", err)
	}
	if out := buf.String(); strings.Contains(out, "恢复:") || !strings.Contains(out, "已终止 2 个进程:") {
		t.Errorf("升级失败时不应打印恢复命令,实际:\n%s", out)
	}
}

// A running agent without sessions has nothing to tell, wait for or resume:
// it is terminated and upgraded straight away.
func TestPrepareUpgradeRunsNoSessionsStraightThrough(t *testing.T) {
	stubProcesses(t, gateProcs)
	terminated := stubTerminate(t)
	a, upgraded := gateAgent(Session{
		Kind:     SessionIntervene,
		Patterns: []string{"/usr/lib/chatgpt"},
		List:     func(context.Context) ([]SessionInfo, error) { return nil, nil },
		Resume:   resumeByID,
	})
	var buf bytes.Buffer
	start := time.Now()
	if err := a.UpgradeChecked(context.Background(), Opts{Out: &buf}); err != nil {
		t.Fatalf("没有会话时应升级,得到 %v", err)
	}
	if waited := time.Since(start); waited > time.Second {
		t.Errorf("没有会话时不应等待,实际等了 %s", waited)
	}
	if !*upgraded || !slices.Equal(*terminated, gateProcs) {
		t.Errorf("没有会话时应终止并升级,upgraded=%v terminated=%v", *upgraded, *terminated)
	}
	want := "已终止 2 个进程:\n  4321 /usr/lib/chatgpt/ChatGPT\n  4322 /usr/lib/chatgpt/resources/codex app-server\n"
	if out := buf.String(); out != want {
		t.Errorf("输出应为 %q,实际 %q", want, out)
	}
}

// The resume commands are printed one per session. A session without one
// gets a single line saying so, after the commands of the others.
func TestResumeLines(t *testing.T) {
	with := func(s SessionInfo) string { return "gated --resume " + s.ID }
	cases := []struct {
		name     string
		resume   func(SessionInfo) string
		note     string
		sessions []SessionInfo
		want     []string
	}{
		{name: "one line per session", resume: with, sessions: gateSessions,
			want: []string{"恢复:gated --resume s1", "恢复:gated --resume s2"}},
		{name: "no resume command", sessions: gateSessions,
			want: []string{"恢复:2 个会话没有恢复命令,upagt 不会自动拉起,请自行重新打开"}},
		{name: "blank resume command", resume: func(SessionInfo) string { return "  " }, sessions: gateSessions,
			want: []string{"恢复:2 个会话没有恢复命令,upagt 不会自动拉起,请自行重新打开"}},
		{name: "some sessions without one", sessions: gateSessions,
			resume: func(s SessionInfo) string {
				if s.ID == "s2" {
					return "gated --resume s2"
				}
				return ""
			},
			want: []string{"恢复:gated --resume s2", "恢复:1 个会话没有恢复命令,upagt 不会自动拉起,请自行重新打开"}},
		{name: "resume note replaces the default hint", sessions: gateSessions, note: "请在面板里恢复",
			want: []string{"恢复:2 个会话没有恢复命令,upagt 不会自动拉起,请在面板里恢复"}},
		{name: "no sessions", resume: with, want: nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := resumeLines(c.resume, c.note, c.sessions); !slices.Equal(got, c.want) {
				t.Errorf("恢复输出 = %q,应为 %q", got, c.want)
			}
		})
	}
}

// The platform check comes first, so an unsupported agent never reaches the
// gate; the gate comes before the upgrade, so a running one never reaches it.
func TestUpgradeCheckedRunsGateBeforeUpgrade(t *testing.T) {
	stubLookup(t, func(Session) []process { return gateProcs })
	a, upgraded := gateAgent(Session{Kind: SessionNone, Patterns: []string{"/usr/lib/chatgpt"}, Why: whyNone})

	m := &manifest.Manifest{Agents: map[string]manifest.Entry{
		"gated": {Platforms: []string{"plan9/amd64"}},
	}}
	err := a.UpgradeChecked(context.Background(), Opts{Manifest: m, Out: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "不支持当前平台") {
		t.Fatalf("平台不支持时应拒绝升级,得到 %v", err)
	}
	if *upgraded {
		t.Error("平台不支持时不应升级")
	}

	if err := a.UpgradeChecked(context.Background(), Opts{Out: io.Discard}); !errors.Is(err, ErrSkipped) {
		t.Fatalf("运行中应被闸门跳过,得到 %v", err)
	}
	if *upgraded {
		t.Error("被闸门跳过时不应升级")
	}

	stubLookup(t, func(Session) []process { return nil })
	if err := a.UpgradeChecked(context.Background(), Opts{Out: io.Discard}); err != nil {
		t.Fatalf("没有运行时应升级,得到 %v", err)
	}
	if !*upgraded {
		t.Error("没有运行时应继续到升级动作")
	}
}

func settledIdle(context.Context, SessionInfo) (bool, error) {
	return true, nil
}

// stubTerminateFailure makes the termination action fail without touching
// any process.
func stubTerminateFailure(t *testing.T, err error) {
	t.Helper()
	old := terminateProcessesFn
	terminateProcessesFn = func([]process) error { return err }
	t.Cleanup(func() { terminateProcessesFn = old })
}

// The processes a driven codex has on a real machine, in the order the
// process table lists them: the wrapper that carries the agent's name
// further along its command line, the agent itself, its helpers, the desktop
// app's own copy of it, and the Electron helpers of that app.
func codexTable() []proc {
	const vendor = "/usr/lib/node_modules/@openai/codex/node_modules/@openai/codex-linux-arm64/vendor/aarch64-unknown-linux-musl/bin/"
	const wrapper = "/opt/Orca/resources/bin/orca-provider-exec"
	wrapped := []string{wrapper, "--cli-input-fd7", "1000", "3000", "session", "stdin-end", "--", "/usr/bin/codex", "-c", "hooks.state={}"}
	return []proc{
		{PID: 210436, Exe: "/usr/lib/chatgpt/resources/codex", Argv: []string{"/usr/lib/chatgpt/resources/codex", "-c", `forced_login_method="chatgpt"`, "exec-server"}},
		{PID: 552486, Exe: wrapper, Argv: wrapped},
		{PID: 552509, Exe: vendor + "codex", Argv: []string{vendor + "codex", "-c", "hooks.state={}", "app-server"}},
		{PID: 552510, Exe: wrapper, Argv: wrapped},
		{PID: 552903, Exe: "/usr/local/bin/uv", Argv: []string{"/usr/local/bin/uv", "tool", "uvx", "--with", "mcp<2", "mcp-server-sqlite", "--db-path", "/home/u/.codex/tmp/mcp-default.sqlite"}},
		{PID: 559075, Exe: vendor + "codex-code-mode-host", Argv: []string{vendor + "codex-code-mode-host", "--listen", "grpc+stdio://"}},
		{PID: 1738614, Exe: "/usr/lib/chatgpt/ChatGPT", Argv: []string{"/usr/lib/chatgpt/ChatGPT"}},
		{PID: 1738626, Exe: "/usr/lib/chatgpt/ChatGPT", Argv: []string{"/usr/lib/chatgpt/ChatGPT", "--type=zygote", "--no-zygote-sandbox"}},
		{PID: 1738795, Exe: "/usr/lib/chatgpt/ChatGPT", Argv: []string{"/usr/lib/chatgpt/ChatGPT", "--type=renderer", "--lang=zh-CN"}},
		{PID: 1738885, Exe: "/usr/lib/chatgpt/resources/codex", Argv: []string{"/usr/lib/chatgpt/resources/codex", "-c", "features.code_mode_host=true", "app-server"}},
	}
}

func pids(procs []process) []int {
	out := make([]int, 0, len(procs))
	for _, p := range procs {
		out = append(out, p.PID)
	}
	return out
}

// tableOf is a process table holding the given processes.
func tableOf(procs ...proc) func() []proc {
	return func() []proc { return procs }
}

func TestMatchProcesses(t *testing.T) {
	t.Run("codex is the agent alone, not its wrapper or the desktop copy", func(t *testing.T) {
		table := append(codexTable(), proc{
			// upagt itself: its second argument names the agent.
			PID: os.Getpid(), Exe: "/home/u/.local/bin/upagt", Argv: []string{"/home/u/.local/bin/upagt", "codex"},
		})
		got := matchProcesses(tableOf(table...), codexAgent.Session)
		if want := []int{552509}; !slices.Equal(pids(got), want) {
			t.Errorf("codex 的进程 = %v,应为 %v", pids(got), want)
		}
		if len(got) == 1 && !strings.HasSuffix(got[0].Args, "codex -c hooks.state={} app-server") {
			t.Errorf("进程应带命令行,实际 %q", got[0].Args)
		}
	})

	t.Run("the desktop copy belongs to the desktop app", func(t *testing.T) {
		got := matchProcesses(codexTable, chatgptAgent.Session)
		if want := []int{210436, 1738614, 1738885}; !slices.Equal(pids(got), want) {
			t.Errorf("chatgpt 的进程 = %v,应为 %v", pids(got), want)
		}
	})

	t.Run("a rewritten title still names the agent", func(t *testing.T) {
		table := []proc{
			{PID: 288391, Exe: "/usr/bin/node", Argv: []string{"zcode-cli"}},
			{PID: 173582, Exe: "/home/u/.minimax-code/bin/minimax-code", Argv: []string{"minimax-code"}},
			{PID: 173587, Exe: "/home/u/.local/share/claude/versions/2.1.348", Argv: []string{"claude"}},
			{PID: 173584, Exe: "/usr/bin/node", Argv: []string{"node", "/usr/lib/node_modules/@moonshot-ai/kimi-code/dist/main.mjs"}},
			{PID: 173585, Exe: "/usr/bin/node", Argv: []string{"node", "/usr/local/lib/node_modules/@deepseek-ai/dsh/lib/bin.js"}},
			{PID: 173586, Exe: "/usr/bin/node", Argv: []string{"node", "/usr/lib/node_modules/@earendil-works/pi-coding-agent/dist/bundle/cli.js"}},
			{PID: 173583, Exe: "/usr/bin/node", Argv: []string{"node", "/usr/lib/node_modules/@anthropic-ai/claude-code/cli.js"}},
		}
		for _, c := range []struct {
			name string
			want []int
		}{{"zcode", []int{288391}}, {"mcode", []int{173582}}, {"claude", []int{173587, 173583}}, {"kimi", []int{173584}}, {"dsh", []int{173585}}, {"pi", []int{173586}}} {
			a, ok := Lookup(c.name)
			if !ok {
				t.Fatalf("注册表里找不到 %s", c.name)
			}
			if got := pids(matchProcesses(tableOf(table...), a.Session)); !slices.Equal(got, c.want) {
				t.Errorf("%s 的进程 = %v,应为 %v", c.name, got, c.want)
			}
		}
	})

	t.Run("an argument that only contains the name is not the agent", func(t *testing.T) {
		table := []proc{
			{PID: 552903, Exe: "/usr/local/bin/uv", Argv: []string{"/usr/local/bin/uv", "tool", "uvx", "--with", "mcp<2", "mcp-server-sqlite", "--db-path", "/home/u/.codex/tmp/mcp-default.sqlite"}},
			{PID: 723009, Exe: "/usr/bin/bash", Argv: []string{"/bin/bash", "-c", "cd /home/u && upagt codex"}},
			{PID: 3208731, Exe: "/opt/Orca/chrome-sandbox", Argv: []string{"/opt/Orca/chrome-sandbox", "/opt/Orca/orca-ide", "--type=zygote"}},
		}
		if got := matchProcesses(tableOf(table...), codexAgent.Session); got != nil {
			t.Errorf("命令行里带 codex 的进程不应算 codex,实际 %v", got)
		}
		// The sandbox host runs the IDE's binary as its first argument, so
		// it is part of the IDE; the editor called orca is not.
		other := []proc{{PID: 1, Exe: "/usr/bin/python3", Argv: []string{"/usr/bin/python3", "/usr/bin/orca"}}}
		if got := matchProcesses(tableOf(other...), orcaAgent.Session); got != nil {
			t.Errorf("GNOME 的 orca 不应算 Orca IDE,实际 %v", got)
		}
	})

	t.Run("exclusion drops the electron helpers", func(t *testing.T) {
		all := []int{210436, 1738614, 1738626, 1738795, 1738885}
		if got := pids(matchProcesses(codexTable, Session{Patterns: []string{"/usr/lib/chatgpt"}})); !slices.Equal(got, all) {
			t.Errorf("不排除时的进程 = %v,应为 %v", got, all)
		}
		got := pids(matchProcesses(codexTable, Session{Patterns: []string{"/usr/lib/chatgpt", excludePrefix + "--type="}}))
		if want := []int{210436, 1738614, 1738885}; !slices.Equal(got, want) {
			t.Errorf("排除 --type= 后的进程 = %v,应为 %v", got, want)
		}
	})

	t.Run("exclusion that matches nothing keeps all", func(t *testing.T) {
		got := matchProcesses(codexTable, Session{Patterns: []string{"/usr/lib/chatgpt/ChatGPT", excludePrefix + "chrome_crashpad_handler"}})
		if want := []int{1738614, 1738626, 1738795}; !slices.Equal(pids(got), want) {
			t.Errorf("进程 = %v,应为 %v", pids(got), want)
		}
	})

	t.Run("no pattern never selects or reads the table", func(t *testing.T) {
		for _, patterns := range [][]string{nil, {""}, {"", excludePrefix + "--type="}} {
			got := matchProcesses(func() []proc {
				t.Errorf("patterns %q 不应读进程表", patterns)
				return codexTable()
			}, Session{Patterns: patterns})
			if got != nil {
				t.Errorf("patterns %q 不应选出进程,实际 %v", patterns, got)
			}
		}
	})

	t.Run("a process without a command line is still listed", func(t *testing.T) {
		table := []proc{{PID: 4321}, {PID: 4322, Exe: "/bin/app"}}
		var buf bytes.Buffer
		got := matchProcesses(tableOf(table...), Session{Patterns: []string{"/bin/app"}})
		if len(got) != 1 || got[0] != (process{PID: 4322, Args: "/bin/app", Exe: "/bin/app"}) {
			t.Errorf("进程 = %v,应为 [{4322 /bin/app /bin/app }]", got)
		}
		printProcesses(&buf, "进程:", []process{{PID: 4321}, {PID: 4322, Args: "/bin/app"}})
		if want := "进程:\n  4321\n  4322 /bin/app\n"; buf.String() != want {
			t.Errorf("进程列表 = %q,应为 %q", buf.String(), want)
		}
		buf.Reset()
		printProcesses(&buf, "进程:", nil)
		if buf.String() != "" {
			t.Errorf("没有进程时不应打印,实际 %q", buf.String())
		}
	})
}

// Only a process that works inside the checkout counts as the ComfyUI
// server: any python program can have a main.py entry.
func TestMatchProcessesCountsOnlyProcessesUnderCwd(t *testing.T) {
	comfy := Session{Patterns: comfyuiAgent.Session.Patterns, Cwd: "/home/u/ComfyUI"}
	table := []proc{
		{PID: 1, Exe: "/usr/bin/python3.12", Argv: []string{"python3", "main.py"}, Cwd: "/home/u/ComfyUI"},
		{PID: 2, Exe: "/usr/bin/python3.12", Argv: []string{"python3", "main.py"}, Cwd: "/home/u/other"},
		{PID: 3, Exe: "/usr/bin/python3.12", Argv: []string{"python3", "main.py"}, Cwd: "/home/u/ComfyUI-other"},
		{PID: 4, Exe: "/usr/bin/python3.12", Argv: []string{"python3", "main.py"}, Cwd: ""},
		{PID: 5, Exe: "/usr/bin/node", Argv: []string{"node", "main.js"}, Cwd: "/home/u/ComfyUI"},
		{PID: 6, Exe: "/home/u/ComfyUI/.venv/bin/python", Argv: []string{"/home/u/ComfyUI/.venv/bin/python", "main.py", "--listen"}, Cwd: "/home/u/ComfyUI/custom_nodes/x"},
		{PID: 7, Exe: "/home/u/.cache/uv/python/cpython-3.12/bin/python3", Argv: []string{"python3", "main.py"}, Cwd: "/home/u/ComfyUI"},
		{PID: 8, Exe: "/usr/bin/python3.12", Argv: []string{"python3", "-u", "main.py"}, Cwd: "/home/u/ComfyUI"},
	}
	if want := []int{1, 6, 7, 8}; !slices.Equal(pids(matchProcesses(tableOf(table...), comfy)), want) {
		t.Errorf("ComfyUI 的进程 = %v,应为 %v", pids(matchProcesses(tableOf(table...), comfy)), want)
	}
	// Without the restriction the same patterns take every python program
	// with a main.py entry, wherever it works.
	if want := []int{1, 2, 3, 4, 6, 7, 8}; !slices.Equal(pids(matchProcesses(tableOf(table...), Session{Patterns: comfy.Patterns})), want) {
		t.Errorf("不限工作目录时的进程 = %v,应为 %v", pids(matchProcesses(tableOf(table...), Session{Patterns: comfy.Patterns})), want)
	}
	// The entry itself restricts to the checkout.
	if comfyuiAgent.Session.Cwd != filepath.Join(homeDir(), "ComfyUI") {
		t.Errorf("comfyui 的 Cwd = %q,应为 ~/ComfyUI", comfyuiAgent.Session.Cwd)
	}
}

// The working directory of a process is reported with its symlinks
// resolved, which matters on macOS where even /tmp is one.
func TestMatchProcessesResolvesSymlinkedCwd(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("建不了符号链接: %v", err)
	}
	table := []proc{
		{PID: 1, Exe: "/usr/bin/python3", Argv: []string{"python3", "main.py"}, Cwd: real},
		{PID: 2, Exe: "/usr/bin/python3", Argv: []string{"python3", "main.py"}, Cwd: filepath.Join(real, "sub")},
	}
	if want := []int{1, 2}; !slices.Equal(pids(matchProcesses(tableOf(table...), Session{Patterns: []string{"main\\.py$"}, Cwd: link})), want) {
		t.Errorf("经符号链接限定工作目录时的进程 = %v,应为 %v", pids(matchProcesses(tableOf(table...), Session{Patterns: []string{"main\\.py$"}, Cwd: link})), want)
	}
}

// Every agent of the registry says what upagt can do about its sessions, and
// the patterns it declares are ones the matcher can use.
func TestSessionCapabilities(t *testing.T) {
	cases := []struct {
		name     string
		kind     SessionKind
		patterns []string
	}{
		// patterns is nil for the agents whose patterns depend on the platform.
		{"chatgpt", SessionIntervene, nil},
		{"claude", SessionIntervene, []string{`(^|/)(claude|claude\.exe)( |$)`, `@anthropic-ai/claude-code/`}},
		{"claude-desktop", SessionNone, nil},
		{"codex", SessionIntervene, []string{`(^|/)codex( |$)`, excludePrefix + `^/usr/lib/chatgpt/`, excludePrefix + `^/Applications/ChatGPT\.app/`}},
		{"comfyui", SessionNone, []string{`(^|/)python[0-9.]*$`, `(^|/)main\.py$`}},
		{"comfyui-desktop", SessionNone, nil},
		{"dsh", SessionResumeOnly, []string{`@deepseek-ai/dsh/lib/bin\.js`}},
		{"kimi", SessionResumeOnly, []string{`kimi-code/dist/main\.mjs`}},
		{"kimi-desktop", SessionNone, nil},
		{"mcode", SessionResumeOnly, []string{`^minimax-code( |$)`}},
		{"mcode-desktop", SessionNone, nil},
		{"orca", SessionIntervene, []string{"/opt/Orca/orca-ide", "orca-agents"}},
		{"pi", SessionResumeOnly, []string{`pi-coding-agent/dist/bundle/cli\.js`}},
		{"zcode", SessionResumeOnly, []string{"/opt/ZCode/zcode", `(^|/)zcode-cli( |$)`, excludePrefix + "--type="}},
	}
	if len(cases) != len(All) {
		t.Fatalf("用例数 %d 与注册表条目数 %d 不一致", len(cases), len(All))
	}
	for i, c := range cases {
		if All[i].Name != c.name {
			t.Errorf("注册表第 %d 项是 %s,用例是 %s", i, All[i].Name, c.name)
		}
		a, ok := Lookup(c.name)
		if !ok {
			t.Fatalf("注册表里找不到 %s", c.name)
		}
		if a.Session.Kind != c.kind {
			t.Errorf("%s 的 Kind = %v,应为 %v", c.name, a.Session.Kind, c.kind)
		}
		why := ""
		switch c.kind {
		case SessionResumeOnly:
			why = whyResumeOnly
		case SessionNone:
			why = whyNone
		}
		if a.Session.Why != why {
			t.Errorf("%s 的 Why = %q,应为 %q", c.name, a.Session.Why, why)
		}
		if c.patterns != nil && !slices.Equal(a.Session.Patterns, c.patterns) {
			t.Errorf("%s 的 Patterns = %q,应为 %q", c.name, a.Session.Patterns, c.patterns)
		}
		if runtime.GOOS == "linux" && !(c.name == "kimi-desktop" && runtime.GOARCH == "arm64") && c.name != "mcode-desktop" && len(a.Session.Patterns) == 0 {
			t.Errorf("%s 在 linux 上没有运行检测模式", c.name)
		}
		for _, p := range a.Session.Patterns {
			if _, err := regexp.Compile(strings.TrimPrefix(p, excludePrefix)); err != nil {
				t.Errorf("%s 的 pattern %q 不是合法的正则: %v", c.name, p, err)
			}
		}
	}
}

// The process table is read from /proc: this process is in it with its
// executable, its command line and its working directory, and so is the
// process that started it.
func TestZcodeExcludesElectronHelpers(t *testing.T) {
	table := []proc{
		{PID: 10, Exe: "/opt/ZCode/zcode", Argv: []string{"/opt/ZCode/zcode"}},
		{PID: 11, Exe: "/opt/ZCode/zcode", Argv: []string{"/opt/ZCode/zcode", "--type=zygote"}},
		{PID: 12, Exe: "/opt/ZCode/zcode", Argv: []string{"/opt/ZCode/zcode", "--type=renderer", "--lang=zh-CN"}},
		{PID: 13, Exe: "/usr/bin/node", Argv: []string{"node", "/usr/local/bin/zcode-cli"}},
	}
	got := matchProcesses(tableOf(table...), zcodeAgent.Session)
	if want := []int{10, 13}; !slices.Equal(pids(got), want) {
		t.Errorf("zcode 进程 = %v,应为 %v", pids(got), want)
	}
}

func TestProcessTableReadsRealProcesses(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("只在 linux 上读 /proc")
	}
	table := processTable()
	byPID := map[int]proc{}
	for _, p := range table {
		byPID[p.PID] = p
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("读不到自己的可执行文件: %v", err)
	}
	self := byPID[os.Getpid()]
	if self.Exe != exe {
		t.Errorf("进程 %d 的可执行文件 = %q,应为 %q", os.Getpid(), self.Exe, exe)
	}
	if len(self.Argv) == 0 || self.Argv[0] != os.Args[0] {
		t.Errorf("进程 %d 的 argv[0] = %q,应为 %q", os.Getpid(), self.Argv, os.Args[0])
	}
	if cwd, err := os.Getwd(); err != nil || self.Cwd != cwd {
		t.Errorf("进程 %d 的工作目录 = %q,应为 %q", os.Getpid(), self.Cwd, cwd)
	}
	parent := byPID[os.Getppid()]
	if len(parent.Argv) == 0 {
		t.Fatalf("进程表里没有父进程 %d", os.Getppid())
	}
}

// An agent upagt was started from is an ancestor of upagt. It is running
// all the same, so it has to count. Only upagt itself is left out, whatever
// its command line says.
func TestMatchProcessesCountsAncestorsButNotSelf(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("只在 linux 上读 /proc")
	}
	table := processTable()
	self, parent := proc{}, proc{}
	for _, p := range table {
		switch p.PID {
		case os.Getpid():
			self = p
		case os.Getppid():
			parent = p
		}
	}
	if len(self.Argv) == 0 || len(parent.Argv) == 0 {
		t.Skip("读不到自己或父进程的命令行")
	}

	named := "^" + regexp.QuoteMeta(self.Argv[0]) + "$"
	for _, p := range matchProcesses(tableOf(table...), Session{Patterns: []string{named}}) {
		if p.PID == os.Getpid() {
			t.Errorf("不应报告 upagt 自身 %d(%s)", p.PID, p.Args)
		}
	}

	// A child of the test carries a unique name in argv[0]. It is neither
	// upagt nor an ancestor, so it has to be found, and it leaves once the
	// pipe it reads from closes.
	marker := fmt.Sprintf("upagt-lookup-test-%d", os.Getpid())
	pipeIn, pipeOut, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command("/bin/sh", "-c", "cat >/dev/null")
	child.Args = []string{marker, "-c", "cat >/dev/null"}
	child.Stdin = pipeIn
	if err := child.Start(); err != nil {
		t.Fatalf("启动子进程失败: %v", err)
	}
	t.Cleanup(func() {
		pipeOut.Close()
		_ = child.Wait()
	})
	procs := matchProcesses(processTable, Session{Patterns: []string{"^" + regexp.QuoteMeta(marker) + "$"}})
	if len(procs) != 1 || procs[0].PID != child.Process.Pid {
		t.Fatalf("应找到子进程 %d,实际 %v", child.Process.Pid, procs)
	}
	if !strings.HasPrefix(procs[0].Args, marker+" ") {
		t.Errorf("进程的命令行应以 %q 开头,实际 %q", marker, procs[0].Args)
	}

	// The parent is selected by the pattern that names it, ancestors not
	// being left out.
	ancestor := matchProcesses(tableOf(table...), Session{Patterns: []string{"^" + regexp.QuoteMeta(parent.Argv[0]) + "$"}})
	if !slices.Contains(pids(ancestor), os.Getppid()) {
		t.Errorf("应报告祖先进程 %d(%s),实际 %v", os.Getppid(), parent.Argv[0], ancestor)
	}
}
