package agent

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

func resetOrcaRequests(t *testing.T) {
	t.Helper()
	orcaRequests.Lock()
	old := orcaRequests.ids
	orcaRequests.ids = map[string]string{}
	orcaRequests.Unlock()
	t.Cleanup(func() {
		orcaRequests.Lock()
		orcaRequests.ids = old
		orcaRequests.Unlock()
	})
}

func TestOrcaListChatsAndTerminals(t *testing.T) {
	var calls [][]string
	stubSessionCommand(t, func(_ context.Context, name string, args ...string) (cmdResult, error) {
		calls = append(calls, append([]string{name}, args...))
		switch strings.Join(args, " ") {
		case "agent list --json":
			return cmdResult{Code: 0, Stdout: `{"ok":true,"result":{"truncated":false,"agents":[
				{"orcaSessionId":"chat-1","kind":"chat","agent":"claude","workspace":"/w","title":"fix","state":"working"},
				{"orcaSessionId":"chat-2","kind":"chat","agent":"codex","workspace":"/w2","state":"done"},
				{"orcaSessionId":"","kind":"chat","agent":"claude","state":"working"},
				{"kind":"terminal","agent":"codex","state":"working","paneKey":"tab1:leaf1"},
				{"kind":"terminal","agent":"claude","state":"done","paneKey":"tab1:leaf2"},
				{"kind":"terminal","state":"working","paneKey":"tab2:gone"}]}}`}, nil
		case "terminal list --json":
			return cmdResult{Code: 0, Stdout: `{"ok":true,"result":{"terminals":[
				{"handle":"term-1","tabId":"tab1","leafId":"leaf1","connected":true},
				{"handle":"term-2","tabId":"tab1","leafId":"leaf2","connected":true},
				{"handle":"term-gone","tabId":"tab2","leafId":"gone","connected":false}]}}`}, nil
		}
		return cmdResult{Code: 1, Stderr: "unexpected command"}, errors.New("exit status 1")
	})
	sessions, err := orcaAgent.Session.List(context.Background())
	if err != nil {
		t.Fatalf("查会话失败: %v", err)
	}
	want := []SessionInfo{
		{ID: orcaChatID + "chat-1", Label: "claude · /w · fix", quiet: false},
		{ID: orcaChatID + "chat-2", Label: "codex · /w2", quiet: true},
		{ID: "term-1", Label: "codex", quiet: false},
		{ID: "term-2", Label: "claude", quiet: true},
	}
	if !slices.Equal(sessions, want) {
		t.Errorf("会话 = %v,应为 %v", sessions, want)
	}
	terminalLists := 0
	for _, c := range calls {
		if slices.Equal(c, []string{orcaCLI, "terminal", "list", "--json"}) {
			terminalLists++
		}
		if c[0] != orcaCLI {
			t.Errorf("运行了非 orca-ide 命令: %q", c[0])
		}
	}
	if terminalLists != 1 {
		t.Errorf("terminal list 调用了 %d 次,应只调用一次", terminalLists)
	}
}

func TestOrcaListRejectsTruncatedListing(t *testing.T) {
	stubSessionCommand(t, func(_ context.Context, name string, args ...string) (cmdResult, error) {
		if strings.Join(args, " ") != "agent list --json" {
			t.Errorf("截断时不应再查终端列表,却运行了 %s %q", name, args)
		}
		return cmdResult{Code: 0, Stdout: `{"ok":true,"result":{"agents":[],"truncated":true}}`}, nil
	})
	if _, err := orcaAgent.Session.List(context.Background()); err == nil || !strings.Contains(err.Error(), "截断") {
		t.Fatalf("列表截断时应报错,得到 %v", err)
	}
}

func TestOrcaListSkipsDisconnectedTerminal(t *testing.T) {
	stubSessionCommand(t, func(_ context.Context, _ string, args ...string) (cmdResult, error) {
		if strings.Join(args, " ") == "agent list --json" {
			return cmdResult{Code: 0, Stdout: `{"ok":true,"result":{"agents":[{"kind":"terminal","agent":"codex","state":"working","paneKey":"tab1:leaf1"}]}}`}, nil
		}
		return cmdResult{Code: 0, Stdout: `{"ok":true,"result":{"terminals":[{"handle":"term-1","tabId":"tab1","leafId":"leaf1","connected":false}]}}`}, nil
	})
	sessions, err := orcaAgent.Session.List(context.Background())
	if err != nil {
		t.Fatalf("查会话失败: %v", err)
	}
	if len(sessions) != 0 {
		t.Errorf("终端已断时不应返回会话,实际 %v", sessions)
	}
}

func TestOrcaInterveneChatUsesAgentSend(t *testing.T) {
	resetOrcaRequests(t)
	var gotName string
	var gotArgs []string
	stubSessionCommand(t, func(_ context.Context, name string, args ...string) (cmdResult, error) {
		gotName, gotArgs = name, append([]string(nil), args...)
		return cmdResult{Code: 0, Stdout: `{"ok":true,"result":{"receipt":{"requestId":"req-1"}}}`}, nil
	})
	id := orcaChatID + "chat-1"
	if err := orcaAgent.Session.Intervene(context.Background(), SessionInfo{ID: id}, intervenePrompt); err != nil {
		t.Fatalf("干预失败: %v", err)
	}
	if gotName != orcaCLI {
		t.Errorf("命令 = %q,应为 %q", gotName, orcaCLI)
	}
	wantArgs := []string{"agent", "send", id, intervenePrompt, "--json"}
	if !slices.Equal(gotArgs, wantArgs) {
		t.Errorf("参数 = %q,应为 %q", gotArgs, wantArgs)
	}
	orcaRequests.Lock()
	request := orcaRequests.ids[id]
	orcaRequests.Unlock()
	if request != "req-1" {
		t.Errorf("记录的 request ID = %q,应为 req-1", request)
	}
}

func TestOrcaInterveneChatRejectsMissingReceipt(t *testing.T) {
	resetOrcaRequests(t)
	stubSessionCommand(t, func(context.Context, string, ...string) (cmdResult, error) {
		return cmdResult{Code: 0, Stdout: `{"ok":true,"result":{"receipt":{}}}`}, nil
	})
	err := orcaAgent.Session.Intervene(context.Background(), SessionInfo{ID: orcaChatID + "chat-1"}, intervenePrompt)
	if err == nil || !strings.Contains(err.Error(), "request ID") {
		t.Fatalf("没有 request ID 时应报错,得到 %v", err)
	}
}

func TestOrcaInterveneTerminalUsesTerminalSend(t *testing.T) {
	var gotName string
	var gotArgs []string
	stubSessionCommand(t, func(_ context.Context, name string, args ...string) (cmdResult, error) {
		gotName, gotArgs = name, append([]string(nil), args...)
		return cmdResult{Code: 0, Stdout: `{"ok":true,"result":{"send":{"accepted":true}}}`}, nil
	})
	if err := orcaAgent.Session.Intervene(context.Background(), SessionInfo{ID: "term-1"}, intervenePrompt); err != nil {
		t.Fatalf("干预失败: %v", err)
	}
	if gotName != orcaCLI {
		t.Errorf("命令 = %q,应为 %q", gotName, orcaCLI)
	}
	wantArgs := []string{"terminal", "send", "--terminal", "term-1", "--text", intervenePrompt, "--enter", "--json"}
	if !slices.Equal(gotArgs, wantArgs) {
		t.Errorf("参数 = %q,应为 %q", gotArgs, wantArgs)
	}
}

func TestOrcaInterveneTerminalRejectsUnacceptedInput(t *testing.T) {
	stubSessionCommand(t, func(context.Context, string, ...string) (cmdResult, error) {
		return cmdResult{Code: 0, Stdout: `{"ok":true,"result":{"send":{"accepted":false}}}`}, nil
	})
	err := orcaAgent.Session.Intervene(context.Background(), SessionInfo{ID: "term-1"}, intervenePrompt)
	if err == nil || !strings.Contains(err.Error(), "没有接受") {
		t.Fatalf("发送被拒时应报错,得到 %v", err)
	}
}

func TestOrcaIdle(t *testing.T) {
	t.Run("quiet is idle without asking", func(t *testing.T) {
		resetOrcaRequests(t)
		called := false
		stubSessionCommand(t, func(context.Context, string, ...string) (cmdResult, error) {
			called = true
			return cmdResult{Code: 1}, errors.New("should not run")
		})
		ok, err := orcaAgent.Session.Idle(context.Background(), SessionInfo{ID: orcaChatID + "chat-1", quiet: true})
		if err != nil || !ok {
			t.Errorf("quiet 会话应直接算空闲,得到 %v, %v", ok, err)
		}
		if called {
			t.Error("quiet 会话不应调用 orca-ide")
		}
	})

	t.Run("chat turn finished is exit 0", func(t *testing.T) {
		resetOrcaRequests(t)
		id := orcaChatID + "chat-1"
		orcaRequests.Lock()
		orcaRequests.ids[id] = "req-1"
		orcaRequests.Unlock()
		var gotArgs []string
		stubSessionCommand(t, func(_ context.Context, _ string, args ...string) (cmdResult, error) {
			gotArgs = append([]string(nil), args...)
			return cmdResult{Code: 0, Stdout: `{"ok":true,"result":{"status":"done"}}`}, nil
		})
		ok, err := orcaAgent.Session.Idle(context.Background(), SessionInfo{ID: id})
		if err != nil || !ok {
			t.Errorf("退出码 0 应算空闲,得到 %v, %v", ok, err)
		}
		wantArgs := []string{"agent", "wait", "req-1", "--timeout", "60", "--json"}
		if !slices.Equal(gotArgs, wantArgs) {
			t.Errorf("参数 = %q,应为 %q", gotArgs, wantArgs)
		}
	})

	t.Run("chat turn still running is exit 2", func(t *testing.T) {
		resetOrcaRequests(t)
		id := orcaChatID + "chat-1"
		orcaRequests.Lock()
		orcaRequests.ids[id] = "req-1"
		orcaRequests.Unlock()
		stubSessionCommand(t, func(context.Context, string, ...string) (cmdResult, error) {
			return cmdResult{Code: 2, Stdout: `{"ok":true,"result":{"status":"running"}}`}, nil
		})
		ok, err := orcaAgent.Session.Idle(context.Background(), SessionInfo{ID: id})
		if err != nil || ok {
			t.Errorf("退出码 2 应算仍在运行,得到 %v, %v", ok, err)
		}
	})

	t.Run("chat wait failure is an error", func(t *testing.T) {
		resetOrcaRequests(t)
		id := orcaChatID + "chat-1"
		orcaRequests.Lock()
		orcaRequests.ids[id] = "req-1"
		orcaRequests.Unlock()
		stubSessionCommand(t, func(context.Context, string, ...string) (cmdResult, error) {
			return cmdResult{Code: 1, Stdout: `{"ok":true,"result":{"status":"failed","reason":"lost"}}`}, nil
		})
		if _, err := orcaAgent.Session.Idle(context.Background(), SessionInfo{ID: id}); err == nil || !strings.Contains(err.Error(), "跟不了这个回合") {
			t.Fatalf("其余退出码应报错,得到 %v", err)
		}
	})

	t.Run("terminal satisfied is idle", func(t *testing.T) {
		var gotArgs []string
		stubSessionCommand(t, func(_ context.Context, _ string, args ...string) (cmdResult, error) {
			gotArgs = append([]string(nil), args...)
			return cmdResult{Code: 0, Stdout: `{"ok":true,"result":{"wait":{"satisfied":true}}}`}, nil
		})
		ok, err := orcaAgent.Session.Idle(context.Background(), SessionInfo{ID: "term-1"})
		if err != nil || !ok {
			t.Errorf("终端 satisfied 应算空闲,得到 %v, %v", ok, err)
		}
		wantArgs := []string{"terminal", "wait", "--terminal", "term-1", "--for", "tui-idle", "--timeout-ms", "60000", "--json"}
		if !slices.Equal(gotArgs, wantArgs) {
			t.Errorf("参数 = %q,应为 %q", gotArgs, wantArgs)
		}
	})

	t.Run("terminal not satisfied is not idle", func(t *testing.T) {
		stubSessionCommand(t, func(context.Context, string, ...string) (cmdResult, error) {
			return cmdResult{Code: 0, Stdout: `{"ok":true,"result":{"wait":{"satisfied":false}}}`}, nil
		})
		ok, err := orcaAgent.Session.Idle(context.Background(), SessionInfo{ID: "term-1"})
		if err != nil || ok {
			t.Errorf("终端未空闲时应返回 false,得到 %v, %v", ok, err)
		}
	})
}

func TestOrcaSessionResumeNote(t *testing.T) {
	s := orcaAgent.Session
	if got := s.Resume(SessionInfo{ID: "chat-1"}); got != "" {
		t.Errorf("orca 没有恢复命令,得到 %q", got)
	}
	if s.ResumeNote != orcaResumeHint {
		t.Errorf("ResumeNote = %q,应为 %q", s.ResumeNote, orcaResumeHint)
	}
	lines := resumeLines(s.Resume, s.ResumeNote, []SessionInfo{{ID: "chat-1"}})
	want := []string{"恢复:1 个会话没有恢复命令,upagt 不会自动拉起," + orcaResumeHint}
	if !slices.Equal(lines, want) {
		t.Errorf("恢复输出 = %q,应为 %q", lines, want)
	}
	if wantPatterns := []string{"/opt/Orca/orca-ide", "orca-agents"}; !slices.Equal(s.Patterns, wantPatterns) {
		t.Errorf("orca 的 Patterns = %q,应为 %q", s.Patterns, wantPatterns)
	}
}
