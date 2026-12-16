package agent

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// stubProcOpenFiles replaces the open-file lookup, so a test never reads a
// real process's file descriptors.
func stubProcOpenFiles(t *testing.T, fn func(int) ([]string, error)) {
	t.Helper()
	old := procOpenFilesFn
	procOpenFilesFn = fn
	t.Cleanup(func() { procOpenFilesFn = old })
}

// stubSessionCommand replaces the CLI runner, so a test never runs codex or
// orca-ide for real.
func stubSessionCommand(t *testing.T, fn func(context.Context, string, ...string) (cmdResult, error)) {
	t.Helper()
	old := sessionCommandFn
	sessionCommandFn = fn
	t.Cleanup(func() { sessionCommandFn = old })
}

const (
	codexUUID1 = "11111111-1111-1111-1111-111111111111"
	codexUUID2 = "22222222-2222-2222-2222-222222222222"
)

func TestCodexListFindsThreadsFromOpenFiles(t *testing.T) {
	var looked Session
	stubLookup(t, func(s Session) []process {
		looked = s
		return []process{{PID: 101, Exe: "/usr/bin/codex", Argv0: "codex"}, {PID: 102, Exe: "/usr/bin/codex", Argv0: "codex"}}
	})
	stubProcOpenFiles(t, func(pid int) ([]string, error) {
		switch pid {
		case 101:
			return []string{
				"/home/u/.codex/thread-writer-locks/" + codexUUID1 + ".lock",
				"/home/u/.codex/sessions/2026/12/16/rollout-2026-12-16T10-00-00-" + codexUUID1 + ".jsonl",
				"/dev/null",
			}, nil
		case 102:
			return []string{
				"/home/u/.codex/sessions/2026/12/15/rollout-2026-12-15T09-00-00-" + codexUUID2 + ".jsonl",
			}, nil
		}
		return nil, errors.New("unexpected pid")
	})
	sessions, err := codexAgent.Session.List(context.Background())
	if err != nil {
		t.Fatalf("查会话失败: %v", err)
	}
	want := []SessionInfo{{ID: codexUUID1, PID: 101}, {ID: codexUUID2, PID: 102}}
	if !slices.Equal(sessions, want) {
		t.Errorf("会话 = %v,应为 %v", sessions, want)
	}
	if !slices.Equal(looked.Patterns, codexAgent.Session.Patterns) {
		t.Errorf("List 查找进程用的模式 = %q,应为条目模式 %q", looked.Patterns, codexAgent.Session.Patterns)
	}
}

func TestCodexListReportsUnreadableOpenFiles(t *testing.T) {
	stubLookup(t, func(Session) []process { return []process{{PID: 7, Exe: "/usr/bin/codex"}} })
	stubProcOpenFiles(t, func(int) ([]string, error) { return nil, errors.New("permission denied") })
	_, err := codexAgent.Session.List(context.Background())
	if err == nil {
		t.Fatal("读不到进程打开的文件时应报错")
	}
	if !strings.Contains(err.Error(), "7") || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("错误应说明进程号与原因,得到 %v", err)
	}
}

func TestCodexInterveneRunsQueue(t *testing.T) {
	var gotName string
	var gotArgs []string
	stubSessionCommand(t, func(_ context.Context, name string, args ...string) (cmdResult, error) {
		gotName, gotArgs = name, append([]string(nil), args...)
		return cmdResult{Code: 0}, nil
	})
	if err := codexAgent.Session.Intervene(context.Background(), SessionInfo{ID: codexUUID1}, intervenePrompt); err != nil {
		t.Fatalf("干预失败: %v", err)
	}
	if gotName != "codex" {
		t.Errorf("命令 = %q,应为 codex", gotName)
	}
	wantArgs := []string{"queue", "--thread", codexUUID1, "--message", intervenePrompt}
	if !slices.Equal(gotArgs, wantArgs) {
		t.Errorf("参数 = %q,应为 %q", gotArgs, wantArgs)
	}
}

func TestCodexInterveneFailsWhenCommandIsMissing(t *testing.T) {
	stubSessionCommand(t, func(context.Context, string, ...string) (cmdResult, error) {
		return cmdResult{Code: -1}, exec.ErrNotFound
	})
	err := codexAgent.Session.Intervene(context.Background(), SessionInfo{ID: codexUUID1}, intervenePrompt)
	if err == nil {
		t.Fatal("找不到 codex 命令时应报错")
	}
	if !strings.Contains(err.Error(), "找不到 codex 命令") {
		t.Errorf("错误应说明找不到 codex 命令,得到 %v", err)
	}
}

func TestCodexInterveneFailsOnNonZeroExit(t *testing.T) {
	stubSessionCommand(t, func(context.Context, string, ...string) (cmdResult, error) {
		return cmdResult{Code: 1, Stderr: "thread not found"}, errors.New("exit status 1")
	})
	err := codexAgent.Session.Intervene(context.Background(), SessionInfo{ID: codexUUID1}, intervenePrompt)
	if err == nil {
		t.Fatal("命令退出码非零时应报错")
	}
	if !strings.Contains(err.Error(), "thread not found") || !strings.Contains(err.Error(), "--thread "+codexUUID1) {
		t.Errorf("错误应保留命令与 stderr,得到 %v", err)
	}
}

func TestCodexSessionResumeAndIdle(t *testing.T) {
	s := codexAgent.Session
	if got, want := s.Resume(SessionInfo{ID: codexUUID1}), "codex resume "+codexUUID1; got != want {
		t.Errorf("恢复命令 = %q,应为 %q", got, want)
	}
	if s.Idle != nil {
		t.Error("codex 没有收尾查询,Idle 应为 nil")
	}
}
