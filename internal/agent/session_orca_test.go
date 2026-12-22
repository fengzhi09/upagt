package agent

import (
	"bytes"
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
		{ID: orcaChatID + "chat-1", Label: "claude · /w · fix", quiet: false, state: "working"},
		{ID: orcaChatID + "chat-2", Label: "codex · /w2", quiet: true, state: "done"},
		{ID: "term-1", Label: "codex", quiet: false, state: "working"},
		{ID: "term-2", Label: "claude", quiet: true, state: "done"},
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

func TestOrcaInterveneTerminalUsesOrchestrationSend(t *testing.T) {
	var gotName string
	var gotArgs []string
	stubSessionCommand(t, func(_ context.Context, name string, args ...string) (cmdResult, error) {
		gotName, gotArgs = name, append([]string(nil), args...)
		return cmdResult{Code: 0, Stdout: `{"ok":true,"result":{"messageId":"msg-1"}}`}, nil
	})
	if err := orcaAgent.Session.Intervene(context.Background(), SessionInfo{ID: "term-1"}, intervenePrompt); err != nil {
		t.Fatalf("干预失败: %v", err)
	}
	if gotName != orcaCLI {
		t.Errorf("命令 = %q,应为 %q", gotName, orcaCLI)
	}
	wantArgs := []string{"orchestration", "send", "--to", "term-1", "--subject", intervenePrompt, "--body", intervenePrompt, "--type", "question", "--json"}
	if !slices.Equal(gotArgs, wantArgs) {
		t.Errorf("参数 = %q,应为 %q", gotArgs, wantArgs)
	}
}

func TestOrcaOrchestrationSendTypeQuestionPosition(t *testing.T) {
	var gotArgs []string
	stubSessionCommand(t, func(_ context.Context, _ string, args ...string) (cmdResult, error) {
		gotArgs = append([]string(nil), args...)
		return cmdResult{Code: 0, Stdout: `{"ok":true,"result":{"messageId":"msg-1"}}`}, nil
	})
	if err := orcaOrchestrationSend(context.Background(), "term-1", intervenePrompt); err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	body, typ, jsonFlag := -1, -1, -1
	for i := 0; i < len(gotArgs)-1; i++ {
		switch gotArgs[i] {
		case "--body":
			body = i
		case "--type":
			typ = i
		}
	}
	for i, a := range gotArgs {
		if a == "--json" {
			jsonFlag = i
		}
	}
	if typ < 0 || gotArgs[typ+1] != "question" {
		t.Fatalf("参数 %q 缺少 --type question", gotArgs)
	}
	if !(body >= 0 && body < typ && typ+1 < jsonFlag) {
		t.Errorf("--type question 应位于 --body 之后、--json 之前,参数 = %q", gotArgs)
	}
}

func TestOrcaInterveneTerminalRejectsFailedSend(t *testing.T) {
	cases := []struct {
		name string
		res  cmdResult
		err  error
		want string
	}{
		{"non-zero exit", cmdResult{Code: 1, Stderr: "no_active_sender_terminal: Could not determine the calling terminal"}, errors.New("exit status 1"), "no_active_sender_terminal"},
		{"refused with error JSON", cmdResult{Code: 1, Stdout: `{"ok":false,"error":{"code":"invalid_argument","message":"recipient refused"}}`}, errors.New("exit status 1"), "recipient refused"},
		{"error JSON with zero exit", cmdResult{Code: 0, Stdout: `{"ok":false,"error":{"code":"refused","message":"message refused"}}`}, nil, "message refused"},
		{"output is not JSON", cmdResult{Code: 0, Stdout: "not json"}, nil, "不是 JSON"},
		{"missing message id", cmdResult{Code: 0, Stdout: `{"ok":true,"result":{}}`}, nil, "没有确认"},
		{"missing result", cmdResult{Code: 0, Stdout: `{"ok":true}`}, nil, "没有确认"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			stubSessionCommand(t, func(context.Context, string, ...string) (cmdResult, error) {
				return c.res, c.err
			})
			err := orcaAgent.Session.Intervene(context.Background(), SessionInfo{ID: "term-1"}, intervenePrompt)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("失败路径应报错且包含 %q,得到 %v", c.want, err)
			}
		})
	}
}

func TestOrcaInterveneRejectsSessionsWaitingForPerson(t *testing.T) {
	cases := []struct {
		name  string
		id    string
		state string
	}{
		{"chat blocked", orcaChatID + "chat-1", orcaBlocked},
		{"chat waiting", orcaChatID + "chat-1", orcaWaiting},
		{"terminal blocked", "term-1", orcaBlocked},
		{"terminal waiting", "term-1", orcaWaiting},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ran := false
			stubSessionCommand(t, func(context.Context, string, ...string) (cmdResult, error) {
				ran = true
				return cmdResult{Code: 0, Stdout: `{"ok":true,"result":{"messageId":"msg-1"}}`}, nil
			})
			err := orcaAgent.Session.Intervene(context.Background(), SessionInfo{ID: c.id, state: c.state}, intervenePrompt)
			if err == nil || !strings.Contains(err.Error(), c.state) || !strings.Contains(err.Error(), "等待人工处理") {
				t.Fatalf("等待人工处理的会话应拒绝发送,得到 %v", err)
			}
			if ran {
				t.Error("等待人工处理的会话不应调用 orca-ide")
			}
		})
	}
}

func TestTerminalHandleSplitsPaneKeyAtLastColon(t *testing.T) {
	terminals := []orcaTerminal{
		{Handle: "term-1", TabID: "tab:with:colon", LeafID: "leaf1", Connected: true},
		{Handle: "term-2", TabID: "tab", LeafID: "leaf2", Connected: true},
	}
	if got, ok := terminalHandle("tab:with:colon:leaf1", terminals); !ok || got != "term-1" {
		t.Errorf("paneKey 应按最后一个冒号切分,得到 %q, %v", got, ok)
	}
	if got, ok := terminalHandle("tab:leaf2", terminals); !ok || got != "term-2" {
		t.Errorf("普通 paneKey 应匹配,得到 %q, %v", got, ok)
	}
	if _, ok := terminalHandle("nocolon", terminals); ok {
		t.Error("没有冒号的 paneKey 不应匹配")
	}
}

func TestOrcaListKeepsQuietForDoneOnly(t *testing.T) {
	stubSessionCommand(t, func(_ context.Context, _ string, args ...string) (cmdResult, error) {
		if strings.Join(args, " ") == "agent list --json" {
			return cmdResult{Code: 0, Stdout: `{"ok":true,"result":{"agents":[
				{"orcaSessionId":"chat-1","kind":"chat","agent":"codex","state":"done"},
				{"orcaSessionId":"chat-2","kind":"chat","agent":"codex","state":"blocked"},
				{"orcaSessionId":"chat-3","kind":"chat","agent":"codex","state":"waiting"},
				{"kind":"terminal","agent":"codex","state":"done","paneKey":"tab1:leaf1"},
				{"kind":"terminal","agent":"codex","state":"blocked","paneKey":"tab1:leaf2"},
				{"kind":"terminal","agent":"codex","state":"waiting","paneKey":"tab1:leaf3"}]}}`}, nil
		}
		return cmdResult{Code: 0, Stdout: `{"ok":true,"result":{"terminals":[
			{"handle":"term-1","tabId":"tab1","leafId":"leaf1","connected":true},
			{"handle":"term-2","tabId":"tab1","leafId":"leaf2","connected":true},
			{"handle":"term-3","tabId":"tab1","leafId":"leaf3","connected":true}]}}`}, nil
	})
	sessions, err := orcaAgent.Session.List(context.Background())
	if err != nil {
		t.Fatalf("查会话失败: %v", err)
	}
	want := []SessionInfo{
		{ID: orcaChatID + "chat-1", Label: "codex", quiet: true, state: "done"},
		{ID: orcaChatID + "chat-2", Label: "codex", quiet: false, state: "blocked"},
		{ID: orcaChatID + "chat-3", Label: "codex", quiet: false, state: "waiting"},
		{ID: "term-1", Label: "codex", quiet: true, state: "done"},
		{ID: "term-2", Label: "codex", quiet: false, state: "blocked"},
		{ID: "term-3", Label: "codex", quiet: false, state: "waiting"},
	}
	if !slices.Equal(sessions, want) {
		t.Errorf("会话 = %v,应为 %v", sessions, want)
	}
}

func TestOrcaBlockedOrWaitingSessionAbortsUpgrade(t *testing.T) {
	cases := []struct {
		name  string
		state string
		chat  bool
	}{
		{"chat blocked", orcaBlocked, true},
		{"chat waiting", orcaWaiting, true},
		{"terminal blocked", orcaBlocked, false},
		{"terminal waiting", orcaWaiting, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			stubProcesses(t, gateProcs)
			terminated := stubTerminate(t)
			sent := false
			stubSessionCommand(t, func(_ context.Context, name string, args ...string) (cmdResult, error) {
				line := name + " " + strings.Join(args, " ")
				switch {
				case strings.HasSuffix(line, "agent list --json"):
					if c.chat {
						return cmdResult{Code: 0, Stdout: `{"ok":true,"result":{"agents":[{"orcaSessionId":"chat-1","kind":"chat","agent":"codex","workspace":"w","title":"t","state":"` + c.state + `"}]}}`}, nil
					}
					return cmdResult{Code: 0, Stdout: `{"ok":true,"result":{"agents":[{"kind":"terminal","agent":"codex","state":"` + c.state + `","paneKey":"tab1:leaf1"}]}}`}, nil
				case strings.HasSuffix(line, "terminal list --json"):
					return cmdResult{Code: 0, Stdout: `{"ok":true,"result":{"terminals":[{"handle":"term-1","tabId":"tab1","leafId":"leaf1","connected":true}]}}`}, nil
				}
				sent = true
				return cmdResult{Code: 0, Stdout: `{"ok":true,"result":{"messageId":"msg-1"}}`}, nil
			})
			upgraded := false
			a := Agent{
				Name:    "orca",
				Session: orcaAgent.Session,
				Upgrade: func(context.Context, Opts) error {
					upgraded = true
					return nil
				},
			}
			var buf bytes.Buffer
			err := a.UpgradeChecked(context.Background(), Opts{Out: &buf})
			if !errors.Is(err, ErrAborted) || errors.Is(err, ErrSkipped) {
				t.Fatalf("应返回 ErrAborted,得到 %v", err)
			}
			if upgraded || len(*terminated) != 0 {
				t.Errorf("中止时不应升级或终止进程,upgraded=%v terminated=%v", upgraded, *terminated)
			}
			if sent {
				t.Error("等待人工处理时不应发送任何消息")
			}
			if out := buf.String(); !strings.Contains(out, "等待人工处理") || !strings.Contains(out, "未终止进程") {
				t.Errorf("输出应说明等待人工处理且未终止,实际:\n%s", out)
			}
		})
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

func TestOrcaListRewritesRuntimeUnavailable(t *testing.T) {
	raw := "runtime metadata is missing"
	stubSessionCommand(t, func(context.Context, string, ...string) (cmdResult, error) {
		return cmdResult{
			Code:   1,
			Stdout: `{"ok":false,"error":{"code":"runtime_unavailable","message":"runtime metadata is missing"}}`,
		}, errors.New("exit status 1")
	})
	_, err := orcaAgent.Session.List(context.Background())
	if err == nil {
		t.Fatal("Orca 运行时不可用时应报错")
	}
	msg := err.Error()
	for _, want := range []string{
		"Orca 运行时不可用",
		"runtime_unavailable",
		"常见原因",
		"启动 Orca 桌面版",
		"原始错误",
		"orca-ide agent list --json",
		raw,
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("错误提示应包含 %q,实际 %q", want, msg)
		}
	}
}

func TestOrcaListKeepsOtherErrors(t *testing.T) {
	stubSessionCommand(t, func(context.Context, string, ...string) (cmdResult, error) {
		return cmdResult{
			Code:   1,
			Stdout: `{"ok":false,"error":{"code":"invalid_argument","message":"bad terminal"}}`,
		}, errors.New("exit status 1")
	})
	_, err := orcaAgent.Session.List(context.Background())
	if err == nil {
		t.Fatal("orca-ide 报错时应返回错误")
	}
	if got, want := err.Error(), "orca-ide agent list --json: bad terminal"; got != want {
		t.Errorf("其它错误不应改写,得到 %q,应为 %q", got, want)
	}
	if strings.Contains(err.Error(), "Orca 运行时不可用") {
		t.Errorf("其它错误不应出现运行时不可用提示: %v", err)
	}
}
