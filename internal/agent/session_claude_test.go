package agent

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

func claudeTestSession() SessionInfo {
	return SessionInfo{
		ID:    "14f8de47-d2eb-4ff9-95f8-ef89d4a2c97e",
		Label: "异质驾驶决策模型设计",
		kind:  claudeBackground,
		state: claudeWorking,
	}
}

func claudeJSON(t *testing.T) string {
	t.Helper()
	return `[
		{"id":"14f8de47","cwd":"/home/acer09/文档/tsim","kind":"background","startedAt":1792147129682,"sessionId":"14f8de47-d2eb-4ff9-95f8-ef89d4a2c97e","name":"异质驾驶决策模型设计","state":"blocked"},
		{"id":"aaaa1111","cwd":"/tmp/work","kind":"background","startedAt":1,"sessionId":"sid-working","name":"","state":"working"}
	]`
}

func TestClaudeListParsesAgentsJSON(t *testing.T) {
	var gotName string
	var gotArgs []string
	stubSessionCommand(t, func(_ context.Context, name string, args ...string) (cmdResult, error) {
		gotName, gotArgs = name, append([]string(nil), args...)
		return cmdResult{Code: 0, Stdout: claudeJSON(t)}, nil
	})
	sessions, err := claudeAgent.Session.List(context.Background())
	if err != nil {
		t.Fatalf("查会话失败: %v", err)
	}
	if gotName != "claude" || !slices.Equal(gotArgs, []string{"agents", "--json"}) {
		t.Errorf("命令 = %q %q,应为 claude [agents --json]", gotName, gotArgs)
	}
	want := []SessionInfo{
		{ID: "14f8de47-d2eb-4ff9-95f8-ef89d4a2c97e", Label: "异质驾驶决策模型设计", kind: "background", state: "blocked"},
		{ID: "sid-working", Label: "/tmp/work", kind: "background", state: "working"},
	}
	if !slices.Equal(sessions, want) {
		t.Errorf("会话 = %+v,应为 %+v", sessions, want)
	}
}

func TestClaudeListRejectsNonZeroExit(t *testing.T) {
	stubSessionCommand(t, func(context.Context, string, ...string) (cmdResult, error) {
		return cmdResult{Code: 1, Stderr: "no agent view"}, errors.New("exit status 1")
	})
	_, err := claudeAgent.Session.List(context.Background())
	if err == nil {
		t.Fatal("非零退出时应报错")
	}
	if !strings.Contains(err.Error(), "claude agents --json") || !strings.Contains(err.Error(), "no agent view") {
		t.Errorf("错误应含命令与原因,得到 %v", err)
	}
}

func TestClaudeListRejectsNonJSON(t *testing.T) {
	for _, out := range []string{"not json", "null", "{}"} {
		t.Run(out, func(t *testing.T) {
			stubSessionCommand(t, func(context.Context, string, ...string) (cmdResult, error) {
				return cmdResult{Code: 0, Stdout: out}, nil
			})
			if _, err := claudeAgent.Session.List(context.Background()); err == nil {
				t.Fatalf("输出 %q 应报错", out)
			}
		})
	}
}

func TestClaudeInterveneSendsOnlyToWorkingBackgroundOnLinux(t *testing.T) {
	stubGOOS(t, "linux")
	var gotName string
	var gotArgs []string
	stubSessionCommand(t, func(_ context.Context, name string, args ...string) (cmdResult, error) {
		gotName, gotArgs = name, append([]string(nil), args...)
		return cmdResult{Code: 0, Stdout: "Sent your prompt to the background session."}, nil
	})
	s := claudeTestSession()
	if err := claudeAgent.Session.Intervene(context.Background(), s, intervenePrompt); err != nil {
		t.Fatalf("干预失败: %v", err)
	}
	if gotName != "script" {
		t.Errorf("命令 = %q,应为 script", gotName)
	}
	command := "claude --resume '" + s.ID + "' '" + intervenePrompt + "'"
	wantArgs := []string{"-q", "-e", "-c", command, "/dev/null"}
	if !slices.Equal(gotArgs, wantArgs) {
		t.Errorf("参数 = %q,应为 %q", gotArgs, wantArgs)
	}
}

func TestClaudeInterveneUsesBSDScriptOnDarwin(t *testing.T) {
	stubGOOS(t, "darwin")
	var gotName string
	var gotArgs []string
	stubSessionCommand(t, func(_ context.Context, name string, args ...string) (cmdResult, error) {
		gotName, gotArgs = name, append([]string(nil), args...)
		return cmdResult{Code: 0, Stdout: "Sent your prompt to the background session"}, nil
	})
	s := claudeTestSession()
	if err := claudeAgent.Session.Intervene(context.Background(), s, intervenePrompt); err != nil {
		t.Fatalf("干预失败: %v", err)
	}
	if gotName != "script" {
		t.Errorf("命令 = %q,应为 script", gotName)
	}
	wantArgs := []string{"-q", "/dev/null", "claude", "--resume", s.ID, intervenePrompt}
	if !slices.Equal(gotArgs, wantArgs) {
		t.Errorf("参数 = %q,应为 %q", gotArgs, wantArgs)
	}
}

func TestClaudeInterveneRejectsNonBackground(t *testing.T) {
	stubGOOS(t, "linux")
	called := false
	stubSessionCommand(t, func(context.Context, string, ...string) (cmdResult, error) {
		called = true
		return cmdResult{Code: 0, Stdout: claudeSentMarker}, nil
	})
	s := claudeTestSession()
	s.kind = "interactive"
	err := claudeAgent.Session.Intervene(context.Background(), s, intervenePrompt)
	if err == nil || !strings.Contains(err.Error(), "background") {
		t.Fatalf("非 background 会话应报错,得到 %v", err)
	}
	if called {
		t.Error("非 background 会话不应执行命令")
	}
}

func TestClaudeInterveneRejectsNonWorkingState(t *testing.T) {
	stubGOOS(t, "linux")
	for _, state := range []string{"blocked", ""} {
		t.Run("state="+state, func(t *testing.T) {
			called := false
			stubSessionCommand(t, func(context.Context, string, ...string) (cmdResult, error) {
				called = true
				return cmdResult{Code: 0, Stdout: claudeSentMarker}, nil
			})
			s := claudeTestSession()
			s.state = state
			if err := claudeAgent.Session.Intervene(context.Background(), s, intervenePrompt); err == nil {
				t.Fatal("非 working 状态应报错")
			}
			if called {
				t.Error("非 working 状态不应执行命令")
			}
		})
	}
}

func TestClaudeInterveneFailsWhenPromptWasNotSent(t *testing.T) {
	stubGOOS(t, "linux")
	stubSessionCommand(t, func(context.Context, string, ...string) (cmdResult, error) {
		return cmdResult{Code: 1, Stdout: "your prompt was not sent because the session is blocked"}, nil
	})
	err := claudeAgent.Session.Intervene(context.Background(), claudeTestSession(), intervenePrompt)
	if err == nil || !strings.Contains(err.Error(), "提示未被发送") {
		t.Fatalf("was not sent 应报错,得到 %v", err)
	}
}

func TestClaudeInterveneFailsOnNonZeroExit(t *testing.T) {
	stubGOOS(t, "linux")
	stubSessionCommand(t, func(context.Context, string, ...string) (cmdResult, error) {
		return cmdResult{Code: 1, Stderr: "agent view is off"}, errors.New("exit status 1")
	})
	err := claudeAgent.Session.Intervene(context.Background(), claudeTestSession(), intervenePrompt)
	if err == nil || !strings.Contains(err.Error(), "agent view is off") {
		t.Fatalf("非零退出应报错并保留 stderr,得到 %v", err)
	}
}

func TestClaudeInterveneFailsWithoutSuccessMarker(t *testing.T) {
	stubGOOS(t, "linux")
	stubSessionCommand(t, func(context.Context, string, ...string) (cmdResult, error) {
		return cmdResult{Code: 0, Stdout: "resumed session"}, nil
	})
	err := claudeAgent.Session.Intervene(context.Background(), claudeTestSession(), intervenePrompt)
	if err == nil || !strings.Contains(err.Error(), "没有确认提示已发送") {
		t.Fatalf("没有成功标记应报错,得到 %v", err)
	}
}

func TestClaudeInterveneFailsWhenScriptIsMissing(t *testing.T) {
	stubGOOS(t, "linux")
	stubSessionCommand(t, func(context.Context, string, ...string) (cmdResult, error) {
		return cmdResult{Code: -1}, exec.ErrNotFound
	})
	err := claudeAgent.Session.Intervene(context.Background(), claudeTestSession(), intervenePrompt)
	if err == nil || !strings.Contains(err.Error(), "找不到 script 命令") {
		t.Fatalf("找不到 script 应报错,得到 %v", err)
	}
}

func TestClaudeInterveneTimesOut(t *testing.T) {
	stubGOOS(t, "linux")
	old := claudeInterveneTimeout
	claudeInterveneTimeout = 20 * time.Millisecond
	t.Cleanup(func() { claudeInterveneTimeout = old })
	stubSessionCommand(t, func(ctx context.Context, _ string, _ ...string) (cmdResult, error) {
		<-ctx.Done()
		return cmdResult{Code: -1}, ctx.Err()
	})
	err := claudeAgent.Session.Intervene(context.Background(), claudeTestSession(), intervenePrompt)
	if err == nil || !strings.Contains(err.Error(), "超时") {
		t.Fatalf("超时应报错,得到 %v", err)
	}
}

func TestClaudeIdle(t *testing.T) {
	s := claudeTestSession()
	cases := []struct {
		name string
		list string
		want bool
	}{
		{"session gone", `[]`, true},
		{"state changed", `[{"id":"14f8de47","cwd":"/w","kind":"background","startedAt":1,"sessionId":"` + s.ID + `","name":"n","state":"blocked"}]`, true},
		{"still working", `[{"id":"14f8de47","cwd":"/w","kind":"background","startedAt":1,"sessionId":"` + s.ID + `","name":"n","state":"working"}]`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var gotArgs []string
			stubSessionCommand(t, func(_ context.Context, _ string, args ...string) (cmdResult, error) {
				gotArgs = append([]string(nil), args...)
				return cmdResult{Code: 0, Stdout: c.list}, nil
			})
			ok, err := claudeAgent.Session.Idle(context.Background(), s)
			if err != nil {
				t.Fatalf("查询空闲失败: %v", err)
			}
			if ok != c.want {
				t.Errorf("Idle = %v,应为 %v", ok, c.want)
			}
			if !slices.Equal(gotArgs, []string{"agents", "--json"}) {
				t.Errorf("参数 = %q,应为 [agents --json]", gotArgs)
			}
		})
	}
}

func TestClaudeIdlePropagatesListError(t *testing.T) {
	stubSessionCommand(t, func(context.Context, string, ...string) (cmdResult, error) {
		return cmdResult{Code: 1, Stderr: "failed"}, errors.New("exit status 1")
	})
	if _, err := claudeAgent.Session.Idle(context.Background(), claudeTestSession()); err == nil {
		t.Fatal("查询失败时应报错")
	}
}

func TestClaudeResume(t *testing.T) {
	s := claudeTestSession()
	if got, want := claudeAgent.Session.Resume(s), "claude --resume "+s.ID; got != want {
		t.Errorf("恢复命令 = %q,应为 %q", got, want)
	}
}

func TestClaudeSessionWiring(t *testing.T) {
	s := claudeAgent.Session
	if s.List == nil || s.Intervene == nil || s.Idle == nil || s.Resume == nil {
		t.Fatal("claude 会话能力应提供 List、Intervene、Idle、Resume")
	}
	wantPatterns := []string{`(^|/)(claude|claude\.exe)( |$)`, `@anthropic-ai/claude-code/`}
	if !slices.Equal(s.Patterns, wantPatterns) {
		t.Errorf("Patterns = %q,应为 %q", s.Patterns, wantPatterns)
	}
}

// stubGOOS replaces the platform lookup a test needs to choose the script
// syntax.
func stubGOOS(t *testing.T, goos string) {
	t.Helper()
	old := runtimeGOOS
	runtimeGOOS = func() string { return goos }
	t.Cleanup(func() { runtimeGOOS = old })
}
