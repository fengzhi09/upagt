package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// Claude reports the kind of a session in its agent listing. Only a
	// background session accepts a prompt from another process; resuming an
	// interactive one would take over or fork the user's terminal session.
	claudeBackground = "background"
	// claudeWorking is the only state in which a running session accepts a
	// prompt. Any other state (blocked, waiting for an answer) rejects it.
	claudeWorking = "working"
	// What claude prints when it accepted the prompt for the background
	// session, and when it refused it.
	claudeSentMarker = "Sent your prompt to the background session"
	claudeNotSent    = "was not sent"
)

// claudeInterveneTimeout bounds one prompt delivery, so a session that never
// answers cannot hold the upgrade forever. It is a variable so a test can
// shrink it.
var claudeInterveneTimeout = 60 * time.Second

// claudeAgentSession is one entry of `claude agents --json`.
type claudeListedSession struct {
	ID        string `json:"id"`
	Cwd       string `json:"cwd"`
	Kind      string `json:"kind"`
	StartedAt int64  `json:"startedAt"`
	SessionID string `json:"sessionId"`
	Name      string `json:"name"`
	State     string `json:"state"`
}

// claudeList returns the active sessions claude reports.
func claudeList(ctx context.Context) ([]SessionInfo, error) {
	var raw json.RawMessage
	if err := commandJSON(ctx, &raw, "claude", "agents", "--json"); err != nil {
		return nil, err
	}
	// null is valid JSON but says nothing about the sessions, so it is not a
	// list upagt can act on.
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, errors.New("claude agents --json 返回 null,看不全运行中的会话")
	}
	var listed []claudeListedSession
	if err := json.Unmarshal(raw, &listed); err != nil {
		return nil, fmt.Errorf("claude agents --json 的输出不是会话数组: %w", err)
	}
	sessions := make([]SessionInfo, 0, len(listed))
	for _, c := range listed {
		if c.SessionID == "" {
			return nil, fmt.Errorf("claude agents --json 返回的会话缺少 sessionId")
		}
		label := c.Name
		if label == "" {
			label = c.Cwd
		}
		sessions = append(sessions, SessionInfo{
			ID:    c.SessionID,
			Label: label,
			kind:  c.Kind,
			state: c.State,
		})
	}
	return sessions, nil
}

// claudeIntervene sends the prompt to a running background session through a
// pseudo-terminal, because claude refuses to deliver it from a pipe.
func claudeIntervene(ctx context.Context, s SessionInfo, prompt string) error {
	if s.kind != claudeBackground {
		return fmt.Errorf("会话 %s 的类型是 %q,只有 background 会话能接收提示", sessionName(s), s.kind)
	}
	if s.state != claudeWorking {
		return fmt.Errorf("会话 %s 的状态是 %q,只有 working 状态能接收提示", sessionName(s), s.state)
	}
	name, args, err := claudeScriptArgs(runtimeGOOS(), s.ID, prompt)
	if err != nil {
		return err
	}
	runCtx, cancel := context.WithTimeout(ctx, claudeInterveneTimeout)
	defer cancel()
	res, err := sessionCommandFn(runCtx, name, args...)
	out := res.Stdout + res.Stderr
	if strings.Contains(out, claudeNotSent) {
		return fmt.Errorf("%s: 提示未被发送: %s", commandLine(name, args), strings.TrimSpace(out))
	}
	if runCtx.Err() != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("%s: 投递提示超时(%s)", commandLine(name, args), claudeInterveneTimeout)
		}
		return commandFailure(runCtx, name, args, res, err)
	}
	if err != nil || res.Code != 0 {
		return commandFailure(runCtx, name, args, res, err)
	}
	if !strings.Contains(out, claudeSentMarker) {
		return fmt.Errorf("%s: 没有确认提示已发送: %s", commandLine(name, args), strings.TrimSpace(out))
	}
	return nil
}

// claudeScriptArgs builds the pseudo-terminal command for a platform. Linux
// uses util-linux script, which takes the command as one string; macOS uses
// BSD script, which takes the command and its arguments after the typescript
// file.
func claudeScriptArgs(goos, sessionID, prompt string) (string, []string, error) {
	switch goos {
	case "linux":
		command := "claude --resume " + shellQuote(sessionID) + " " + shellQuote(prompt)
		return "script", []string{"-q", "-e", "-c", command, "/dev/null"}, nil
	case "darwin":
		return "script", []string{"-q", "/dev/null", "claude", "--resume", sessionID, prompt}, nil
	}
	return "", nil, fmt.Errorf("claude 的伪终端干预不支持 %s", goos)
}

// shellQuote quotes one argument for the shell util-linux script runs.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// claudeIdle reports whether the session has finished its turn: it either
// left the agent listing or its state is no longer working.
func claudeIdle(ctx context.Context, s SessionInfo) (bool, error) {
	sessions, err := claudeList(ctx)
	if err != nil {
		return false, err
	}
	for _, cur := range sessions {
		if cur.ID == s.ID && cur.state == claudeWorking {
			return false, nil
		}
	}
	return true, nil
}

// claudeResume is the command that brings a session back. It is printed only;
// upagt never starts it.
func claudeResume(s SessionInfo) string {
	return "claude --resume " + s.ID
}
