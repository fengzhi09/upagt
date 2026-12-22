package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	orcaCLI = "orca-ide"
	// orcaChatID is what names a chat to orca-ide. A terminal agent is named
	// by its terminal handle instead, which is what tells the two apart.
	orcaChatID = "orca_session_id:"
	// orcaDone is the state of an agent whose turn has ended.
	orcaDone = "done"
	// orcaBlocked and orcaWaiting mark an agent that is waiting for a person:
	// a prompt sent then could answer its pending permission or question.
	orcaBlocked = "blocked"
	orcaWaiting = "waiting"
	// orcaResumeHint says where an Orca session is brought back: Orca has
	// no command for it.
	orcaResumeHint = "Orca 没有按会话 id 恢复的 CLI 命令,请在面板 Agent Session History 里 Resume"
	// orcaRuntimeHint turns the runtime_unavailable error into what the user
	// can do about it.
	orcaRuntimeHint = "Orca 运行时不可用（runtime_unavailable）。常见原因是 Orca 桌面版没在运行、读不到运行时元数据；请先启动 Orca 桌面版后再升级。"
)

// orcaEnvelope is the shape of every orca-ide answer: what the command was
// asked for, or the error it ran into.
type orcaEnvelope struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result"`
	Error  *orcaError      `json:"error"`
}

type orcaError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *orcaError) String() string {
	if e.Message != "" {
		return e.Message
	}
	return e.Code
}

// orcaAPIError is an error orca-ide reported in its envelope. The code is kept
// so a caller can act on a specific failure without parsing the message.
type orcaAPIError struct {
	cmd     string
	code    string
	message string
}

func (e *orcaAPIError) Error() string {
	detail := e.message
	if detail == "" {
		detail = e.code
	}
	return fmt.Sprintf("%s: %s", e.cmd, detail)
}

// orcaAsk runs an orca-ide command and unwraps its answer into into. The
// exit status is returned rather than judged: for a wait it is part of the
// answer.
func orcaAsk(ctx context.Context, into any, args ...string) (int, error) {
	res, err := sessionCommandFn(ctx, orcaCLI, args...)
	if res.Code < 0 {
		return res.Code, commandFailure(ctx, orcaCLI, args, res, err)
	}
	var env orcaEnvelope
	if err := decodeJSON(res.Stdout, &env, orcaCLI, args...); err != nil {
		if res.Code != 0 {
			return res.Code, commandFailure(ctx, orcaCLI, args, res, err)
		}
		return res.Code, err
	}
	if !env.OK {
		if env.Error != nil {
			return res.Code, &orcaAPIError{
				cmd:     commandLine(orcaCLI, args),
				code:    env.Error.Code,
				message: env.Error.Message,
			}
		}
		return res.Code, commandFailure(ctx, orcaCLI, args, res, err)
	}
	if into != nil && len(env.Result) > 0 {
		if err := json.Unmarshal(env.Result, into); err != nil {
			return res.Code, fmt.Errorf("%s 的结果读不懂: %w", commandLine(orcaCLI, args), err)
		}
	}
	return res.Code, nil
}

// orcaCall is orcaAsk for a command that has to succeed outright.
func orcaCall(ctx context.Context, into any, args ...string) error {
	code, err := orcaAsk(ctx, into, args...)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("%s: 退出码 %d", commandLine(orcaCLI, args), code)
	}
	return nil
}

// orcaListedAgent is one agent as `orca-ide agent list --json` reports it.
type orcaListedAgent struct {
	OrcaSessionID string `json:"orcaSessionId"`
	Kind          string `json:"kind"`
	Agent         string `json:"agent"`
	State         string `json:"state"`
	Workspace     string `json:"workspace"`
	Title         string `json:"title"`
	// PaneKey is "<tabId>:<leafId>" of the pane the agent runs in.
	PaneKey string `json:"paneKey"`
}

// orcaTerminal is one terminal as `orca-ide terminal list --json` reports it.
type orcaTerminal struct {
	Handle    string `json:"handle"`
	TabID     string `json:"tabId"`
	LeafID    string `json:"leafId"`
	Connected bool   `json:"connected"`
}

// label names an agent the way its user finds it: what runs it, in which
// workspace, and what it is called there.
func (a orcaListedAgent) label() string {
	return strings.Join(nonEmpty(a.Agent, a.Workspace, a.Title), " · ")
}

func nonEmpty(parts ...string) []string {
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return kept
}

// orcaSession is the session capability of Orca IDE: the chats it hosts and
// the agents that run in its terminals.
func orcaSession(patterns []string) Session {
	return Session{
		Kind:       SessionIntervene,
		Patterns:   patterns,
		List:       orcaList,
		Intervene:  orcaIntervene,
		Idle:       orcaIdle,
		Resume:     func(SessionInfo) string { return "" },
		ResumeNote: orcaResumeHint,
	}
}

// orcaList is every agent Orca reports that upagt can reach: a chat by its
// session id, a terminal agent by the handle of the terminal it runs in.
func orcaList(ctx context.Context) ([]SessionInfo, error) {
	var listing struct {
		Agents    []orcaListedAgent `json:"agents"`
		Truncated bool              `json:"truncated"`
	}
	if err := orcaCall(ctx, &listing, "agent", "list", "--json"); err != nil {
		return nil, orcaListError(err)
	}
	// An agent missing from a cut-off list would never be told.
	if listing.Truncated {
		return nil, errors.New("orca-ide agent list 的列表被截断,看不全运行中的 agent")
	}
	var sessions []SessionInfo
	var terminals []orcaTerminal
	known := false
	for _, a := range listing.Agents {
		if a.Kind != "terminal" {
			// A chat has no id until it first reports to Orca.
			if a.OrcaSessionID == "" {
				continue
			}
			sessions = append(sessions, SessionInfo{
				ID:    orcaChatID + a.OrcaSessionID,
				Label: a.label(),
				quiet: a.State == orcaDone,
				state: a.State,
			})
			continue
		}
		if !known {
			var inventory struct {
				Terminals []orcaTerminal `json:"terminals"`
			}
			if err := orcaCall(ctx, &inventory, "terminal", "list", "--json"); err != nil {
				return nil, orcaListError(err)
			}
			terminals, known = inventory.Terminals, true
		}
		// An agent whose terminal is gone has nothing left to tell.
		handle, ok := terminalHandle(a.PaneKey, terminals)
		if !ok {
			continue
		}
		sessions = append(sessions, SessionInfo{
			ID:    handle,
			Label: a.label(),
			quiet: a.State == orcaDone,
			state: a.State,
		})
	}
	return sessions, nil
}

// orcaListError rewrites the failure of a missing Orca runtime into what the
// user can do about it, keeping the original error for diagnosis. Every other
// error is returned unchanged.
func orcaListError(err error) error {
	if err == nil {
		return nil
	}
	unavailable := false
	var apiErr *orcaAPIError
	if errors.As(err, &apiErr) && strings.Contains(apiErr.code, "runtime_unavailable") {
		unavailable = true
	}
	if !unavailable && strings.Contains(err.Error(), "runtime_unavailable") {
		unavailable = true
	}
	if !unavailable {
		return err
	}
	return fmt.Errorf("%s（原始错误：%w）", orcaRuntimeHint, err)
}

// terminalHandle is the handle of the live terminal a pane key names.
func terminalHandle(paneKey string, terminals []orcaTerminal) (string, bool) {
	// Pane keys join tab and leaf with a colon, and a tab id may hold colons
	// of its own, so the leaf is what follows the last one.
	i := strings.LastIndex(paneKey, ":")
	if i < 0 {
		return "", false
	}
	tab, leaf := paneKey[:i], paneKey[i+1:]
	for _, t := range terminals {
		if t.Handle != "" && t.TabID == tab && t.LeafID == leaf && t.Connected {
			return t.Handle, true
		}
	}
	return "", false
}

// orcaIntervene tells a session. A chat takes a message; a terminal agent
// takes orchestration mail, because typing into its terminal could be read
// as the answer to a prompt it is showing. An agent waiting for a person is
// left alone: a message could answer the very question it is asking.
func orcaIntervene(ctx context.Context, s SessionInfo, prompt string) error {
	if s.state == orcaBlocked || s.state == orcaWaiting {
		return fmt.Errorf("会话 %s 的状态是 %q,正在等待人工处理,不发送收尾提示", sessionName(s), s.state)
	}
	if strings.HasPrefix(s.ID, orcaChatID) {
		return orcaSend(ctx, s.ID, prompt)
	}
	return orcaOrchestrationSend(ctx, s.ID, prompt)
}

// orcaRequests remembers, per chat, the request ID orca-ide gave the prompt
// upagt sent. Only the send is told it, and `agent wait` needs it.
var orcaRequests = struct {
	sync.Mutex
	ids map[string]string
}{ids: map[string]string{}}

// orcaSend hands the prompt to a chat. A busy chat queues it behind its turn.
func orcaSend(ctx context.Context, id, prompt string) error {
	var sent struct {
		Receipt struct {
			RequestID string `json:"requestId"`
		} `json:"receipt"`
	}
	if err := orcaCall(ctx, &sent, "agent", "send", id, prompt, "--json"); err != nil {
		return err
	}
	if sent.Receipt.RequestID == "" {
		return errors.New("orca-ide 没有给出 request ID,之后查不了这个回合有没有结束")
	}
	orcaRequests.Lock()
	orcaRequests.ids[id] = sent.Receipt.RequestID
	orcaRequests.Unlock()
	return nil
}

// orcaOrchestrationSend messages a terminal agent by its terminal handle.
// The subject and body both carry the prompt, so whichever one the agent
// reads it gets the whole sentence. The type is question because the default
// status does not wake the agent; only a question or handoff makes it act.
func orcaOrchestrationSend(ctx context.Context, handle, prompt string) error {
	var sent struct {
		MessageID  string   `json:"messageId"`
		MessageIDs []string `json:"messageIds"`
	}
	if err := orcaCall(ctx, &sent, "orchestration", "send", "--to", handle, "--subject", prompt, "--body", prompt, "--type", "question", "--json"); err != nil {
		return err
	}
	if sent.MessageID == "" && len(sent.MessageIDs) == 0 {
		return errors.New("orca-ide 没有确认消息已发送")
	}
	return nil
}

func orcaIdle(ctx context.Context, s SessionInfo) (bool, error) {
	// A session upagt did not tell has no turn of upagt's to wait for.
	if s.quiet {
		return true, nil
	}
	if strings.HasPrefix(s.ID, orcaChatID) {
		return orcaChatIdle(ctx, s)
	}
	return orcaTerminalIdle(ctx, s.ID)
}

// orcaWait is how long one orca-ide wait is given: as long as the gate
// itself is willing to wait, which then cuts the command off when it runs
// out. `agent wait` takes whole seconds, 600 at the most.
func orcaWait() (seconds, millis string) {
	s := max(1, min(600, int(settleTimeout/time.Second)))
	return strconv.Itoa(s), strconv.Itoa(s * 1000)
}

// orcaChatIdle waits for the turn that took upagt's prompt to end. Orca
// answers 0 when it did and 2 when it is still going; anything else means
// it cannot follow the turn, which is not the same as the turn being over.
func orcaChatIdle(ctx context.Context, s SessionInfo) (bool, error) {
	orcaRequests.Lock()
	request := orcaRequests.ids[s.ID]
	orcaRequests.Unlock()
	if request == "" {
		return false, fmt.Errorf("没有向会话 %s 发过提示,查不了它的回合", sessionName(s))
	}
	seconds, _ := orcaWait()
	var waited struct {
		Status  string `json:"status"`
		Reason  string `json:"reason"`
		Message string `json:"message"`
	}
	code, err := orcaAsk(ctx, &waited, "agent", "wait", request, "--timeout", seconds, "--json")
	if err != nil {
		return false, err
	}
	switch code {
	case 0:
		return true, nil
	case 2:
		return false, nil
	}
	why := waited.Status
	if waited.Reason != "" {
		why += "(" + waited.Reason + ")"
	}
	if waited.Message != "" {
		why += ":" + waited.Message
	}
	return false, fmt.Errorf("orca-ide 跟不了这个回合:%s", why)
}

// orcaTerminalIdle waits until the agent in a terminal sits idle.
func orcaTerminalIdle(ctx context.Context, handle string) (bool, error) {
	_, millis := orcaWait()
	var waited struct {
		Wait struct {
			Satisfied bool `json:"satisfied"`
		} `json:"wait"`
	}
	// A condition that did not come true is the answer, not a failure of
	// the command, so the exit status is not judged here.
	if _, err := orcaAsk(ctx, &waited, "terminal", "wait", "--terminal", handle, "--for", "tui-idle", "--timeout-ms", millis, "--json"); err != nil {
		return false, err
	}
	return waited.Wait.Satisfied, nil
}
