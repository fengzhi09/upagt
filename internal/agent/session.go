package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// SessionKind says what upagt can do about the sessions of a running agent.
type SessionKind int

const (
	// SessionNone means the agent has no session upagt could reach.
	SessionNone SessionKind = iota
	// SessionResumeOnly means a session can be resumed by its id, but a
	// running one cannot be sent anything.
	SessionResumeOnly
	// SessionIntervene means a running session can be sent a prompt, and a
	// session can be resumed by its id.
	SessionIntervene
)

// SessionInfo is one session of a running agent.
type SessionInfo struct {
	// ID is the session id; the resume command is built from it.
	ID string
	// PID is the process that holds the session, 0 when it is unknown.
	PID int
	// Label is shown to the user, for example the working directory or a name.
	Label string
	// quiet is set only for a session with no turn in progress: sending it a
	// prompt would start a new turn. It is waited for and resumed like any
	// other. A session that cannot take the prompt is an Intervene error, not
	// quiet.
	quiet bool
	// kind and state are what the agent's listing reported for the session
	// (claude fills both, orca fills state); they decide whether it can be
	// sent a prompt at all.
	kind, state string
}

// Session is what upagt can do about the sessions of a running agent.
type Session struct {
	Kind SessionKind
	// Patterns select the running agent. Each is matched against the
	// executable path and the first two arguments of a process, each on its
	// own and never against the rest of the command line: that is where a
	// wrapper carries the name of the agent it drives. No pattern means the
	// agent is not looked for. A pattern that starts with excludePrefix
	// removes the processes it matches instead of selecting them.
	Patterns []string
	// Cwd, when set, counts only the processes whose working directory is
	// inside this path.
	Cwd string
	// Why is the reason printed when the upgrade is skipped. It is read for
	// every Kind but SessionIntervene.
	Why string
	// List returns the sessions the running agent holds; nil means the agent
	// has no way to list them.
	List      func(ctx context.Context) ([]SessionInfo, error)
	Intervene func(ctx context.Context, s SessionInfo, prompt string) error
	// Idle reports whether a session has finished its turn; nil means it
	// cannot be told.
	Idle func(ctx context.Context, s SessionInfo) (bool, error)
	// Resume is the command that brings a session back; an empty string means
	// there is none.
	Resume func(s SessionInfo) string
	// ResumeNote replaces, for the sessions that have no resume command,
	// the line that tells the user to reopen them: an agent may have another
	// place where its sessions come back.
	ResumeNote string
}

// excludePrefix turns a pattern into an exclusion. Unlike a selecting
// pattern it is matched against the whole command line, because the helper
// processes of an Electron app differ from their main process only in an
// argument further along.
const excludePrefix = "!"

// The reasons printed for an agent upagt has to leave running. They are
// shared because the cause is the same for every agent of a kind.
const (
	whyResumeOnly = "没有能向运行中会话发指令的 CLI/ACP 入口,为免丢会话不终止它"
	whyNone       = "没有可干预的会话入口"
)

// ErrSkipped and ErrAborted are the two ways the session gate stops an
// upgrade. ErrSkipped means the running agent cannot be reached at all, so
// upagt never touches it; ErrAborted means upagt tried to get its sessions
// ready and did not get as far as the upgrade.
var (
	ErrSkipped = errors.New("跳过")
	ErrAborted = errors.New("中止")
)

// intervenePrompt is the prompt the gate sends to every running session
// before upagt terminates its agent.
const intervenePrompt = "upagt 即将升级本程序，请保存进度并结束当前回合"

// How long the gate gives the sessions to finish their turn. They are
// variables so a test can shrink them.
var (
	// settleTimeout bounds the polling of an agent that can say whether its
	// sessions are idle.
	settleTimeout = 60 * time.Second
	// settleGrace is the fixed wait for an agent that cannot say so.
	settleGrace = 10 * time.Second
	// settlePoll is how often the gate asks.
	settlePoll = 500 * time.Millisecond
)

// prepareUpgrade is the session gate in front of an upgrade. Replacing the
// program of a running agent loses its sessions, so upagt looks for the
// running processes first and, when it finds any, skips the agent or gets its
// sessions ready to be resumed. It returns the lines to print once the
// upgrade went through. A dry run replaces nothing, so it passes.
// prepareUpgradeFn is the session gate. It is a variable so a test can check
// that --force never calls the gate.
var prepareUpgradeFn = prepareUpgrade

// warnForce prints one line before --force skips the session gate, naming the
// running processes that are left alone.
func warnForce(o Opts, a Agent) {
	procs := runningProcessesFn(a.Session)
	line := "警告: 已启用 --force,跳过会话闸门"
	if len(procs) == 0 {
		fmt.Fprintln(outWriter(o), line+",未发现运行中的进程")
		return
	}
	parts := make([]string, 0, len(procs))
	for _, p := range procs {
		if p.Args == "" {
			parts = append(parts, strconv.Itoa(p.PID))
			continue
		}
		parts = append(parts, fmt.Sprintf("%d %s", p.PID, p.Args))
	}
	fmt.Fprintln(outWriter(o), line+",忽略运行中的进程: "+strings.Join(parts, "; "))
}

func prepareUpgrade(ctx context.Context, a Agent, o Opts) ([]string, error) {
	if a.Interrupt != "" {
		return prepareInterrupt(ctx, a, o)
	}
	if o.DryRun {
		return nil, nil
	}
	procs := runningProcessesFn(a.Session)
	if len(procs) == 0 {
		return nil, nil
	}
	s := a.Session
	if s.Kind != SessionIntervene {
		return nil, gateStop(o, ErrSkipped, a.Name, s.Why, procs)
	}
	abort := func(why string) error {
		return gateStop(o, ErrAborted, a.Name, why+",未终止进程", procs)
	}
	if s.List == nil {
		return nil, abort("查不了运行中的会话")
	}
	sessions, err := s.List(ctx)
	if err != nil {
		return nil, abort(fmt.Sprintf("查询会话失败:%v", err))
	}
	needSend := false
	for _, sess := range sessions {
		if !sess.quiet {
			needSend = true
			break
		}
	}
	if needSend && s.Intervene == nil {
		return nil, abort("没有能向运行中会话发收尾提示的入口")
	}
	told := 0
	for _, sess := range sessions {
		if sess.quiet {
			continue
		}
		told++
		if err := s.Intervene(ctx, sess, intervenePrompt); err != nil {
			return nil, abort(fmt.Sprintf("向会话 %s 发送收尾提示失败:%v", sessionName(sess), err))
		}
	}
	out := outWriter(o)
	if len(sessions) > 0 {
		var head string
		switch {
		case told == 0:
			head = fmt.Sprintf("没有向任何会话发送收尾提示(%d 个会话没有进行中的回合)", len(sessions))
		default:
			head = fmt.Sprintf("已向 %d 个运行中会话发送收尾提示", told)
			if muted := len(sessions) - told; muted > 0 {
				head += fmt.Sprintf(",另有 %d 个会话没有进行中的回合,未发送", muted)
			}
		}
		if s.Idle == nil {
			fmt.Fprintf(out, "%s,查不了是否空闲,固定等待 %s\n", head, settleGrace)
		} else {
			fmt.Fprintf(out, "%s,等待收尾,最多 %s\n", head, settleTimeout)
		}
	}
	if err := settleSessions(ctx, s.Idle, sessions); err != nil {
		return nil, abort(err.Error())
	}
	// The sessions were given time to finish, so the processes that hold the
	// agent are not the ones grabbed at the start any more: some left, and
	// signaling an id that now belongs to another program is the one thing
	// that must not happen.
	now := runningProcessesFn(s)
	if err := terminateProcessesFn(now); err != nil {
		stop := gateStop(o, ErrAborted, a.Name, fmt.Sprintf("终止进程失败:%v,未升级", err), procs)
		// Whatever left before the failure took its sessions with it.
		for _, line := range resumeLines(s.Resume, s.ResumeNote, sessions) {
			fmt.Fprintln(out, line)
		}
		return nil, stop
	}
	printProcesses(out, fmt.Sprintf("已终止 %d 个进程:", len(now)), now)
	return resumeLines(s.Resume, s.ResumeNote, sessions), nil
}

// settleSessions waits until every session has finished its turn. An agent
// that cannot say whether they have gets a fixed grace period instead.
func settleSessions(ctx context.Context, idle func(context.Context, SessionInfo) (bool, error), sessions []SessionInfo) error {
	if len(sessions) == 0 {
		return nil
	}
	if idle == nil {
		return pause(ctx, settleGrace)
	}
	deadline := time.Now().Add(settleTimeout)
	// Asking may block until the session is ready, so it gets the same
	// deadline as the wait itself instead of outliving it.
	probe, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	for {
		done, err := sessionsIdle(probe, idle, sessions)
		if err != nil {
			// The deadline cut the question short: the session is simply not
			// done, which is the timeout and not a failed query.
			if ctx.Err() == nil && probe.Err() != nil {
				return fmt.Errorf("等待会话收尾超时(%s)", settleTimeout)
			}
			return err
		}
		if done {
			return nil
		}
		remain := time.Until(deadline)
		if remain <= 0 {
			return fmt.Errorf("等待会话收尾超时(%s)", settleTimeout)
		}
		if err := pause(ctx, min(settlePoll, remain)); err != nil {
			return err
		}
	}
}

// sessionsIdle reports whether every session has finished its turn.
func sessionsIdle(ctx context.Context, idle func(context.Context, SessionInfo) (bool, error), sessions []SessionInfo) (bool, error) {
	for _, s := range sessions {
		ok, err := idle(ctx, s)
		if err != nil {
			return false, fmt.Errorf("查询会话 %s 是否空闲失败:%w", sessionName(s), err)
		}
		if !ok {
			return false, nil
		}
	}
	return true, nil
}

// pause waits for d, or until the run is cancelled.
func pause(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("等待会话收尾被打断:%w", ctx.Err())
	}
}

// resumeLines is what is printed once the upgrade went through: the command
// that brings each session back, and one line for those that have none. The
// commands are only printed; upagt never starts a session on its own.
func resumeLines(resume func(SessionInfo) string, note string, sessions []SessionInfo) []string {
	var lines []string
	missing := 0
	for _, s := range sessions {
		cmd := ""
		if resume != nil {
			cmd = strings.TrimSpace(resume(s))
		}
		if cmd == "" {
			missing++
			continue
		}
		lines = append(lines, "恢复:"+cmd)
	}
	if missing > 0 {
		if note == "" {
			note = "请自行重新打开"
		}
		lines = append(lines, fmt.Sprintf("恢复:%d 个会话没有恢复命令,upagt 不会自动拉起,%s", missing, note))
	}
	return lines
}

// sessionName is how a session is named in what the gate prints.
func sessionName(s SessionInfo) string {
	switch {
	case s.Label != "":
		return s.Label
	case s.ID != "":
		return s.ID
	}
	return strconv.Itoa(s.PID)
}

// gateStop prints why the agent is left running, with the processes that
// caused it, and returns the error the callers classify the stop by.
func gateStop(o Opts, stop error, name, why string, procs []process) error {
	fmt.Fprintf(outWriter(o), "%v %s:%s\n", stop, name, why)
	printProcesses(outWriter(o), "运行中的进程:", procs)
	return fmt.Errorf("%w %s:%s", stop, name, why)
}

// outWriter is where the gate prints.
func outWriter(o Opts) io.Writer {
	if o.Out == nil {
		return io.Discard
	}
	return o.Out
}

// printProcesses lists the processes under a heading, so the user can see
// which ones the gate is talking about.
func printProcesses(w io.Writer, heading string, procs []process) {
	if len(procs) == 0 {
		return
	}
	fmt.Fprintln(w, heading)
	for _, p := range procs {
		if p.Args == "" {
			fmt.Fprintf(w, "  %d\n", p.PID)
			continue
		}
		fmt.Fprintf(w, "  %d %s\n", p.PID, p.Args)
	}
}

// proc is what the process table knows about one running process.
type proc struct {
	// PID is the process id.
	PID int
	// Exe is the path of the executable, empty when it cannot be read.
	Exe string
	// Argv is the command line, argv[0] first.
	Argv []string
	// Cwd is the working directory, empty when it cannot be read.
	Cwd string
}

// args is the command line on one line.
func (p proc) args() string {
	return strings.Join(p.Argv, " ")
}

// runningProcesses returns the processes of the running agent: the ones its
// session patterns select.
func runningProcesses(s Session) []process {
	return matchProcesses(processTableFn, s)
}

// processTableFn is the process table. It is a variable so a test can replace
// it.
var processTableFn = processTable

// runningProcessesFn is the process lookup. It is a variable so a test can
// replace it.
var runningProcessesFn = runningProcesses

// upagtName matches the upagt executable. A second upagt running next to this
// one names the agent it upgrades in its own command line, and would count as
// that agent running.
var upagtName = regexp.MustCompile(`(^|/)upagt$`)

// isUpagt reports whether a process is upagt itself, by its executable or by
// the name it was started under.
func isUpagt(p proc) bool {
	if upagtName.MatchString(p.Exe) {
		return true
	}
	return len(p.Argv) > 0 && upagtName.MatchString(p.Argv[0])
}

// matchProcesses selects, out of the process table, the processes that are
// the running agent. A pattern is matched against the executable path and
// the first two arguments, each on its own: the rest of the command line is
// where a wrapper carries the name of the agent it drives. An exclusion sees
// the whole command line instead. upagt itself is left out, whatever its
// command line says, and so is any other copy of it: an agent upagt was
// started from is still running, and still counts. The table is read only
// when a pattern can select something.
func matchProcesses(table func() []proc, s Session) []process {
	var includes, excludes []*regexp.Regexp
	for _, p := range s.Patterns {
		switch {
		case strings.HasPrefix(p, excludePrefix):
			excludes = append(excludes, regexp.MustCompile(strings.TrimPrefix(p, excludePrefix)))
		case p != "":
			includes = append(includes, regexp.MustCompile(p))
		}
	}
	if len(includes) == 0 {
		return nil
	}
	cwd := sessionCwd(s)
	var procs []process
	for _, p := range table() {
		// The command line of upagt names the agent it upgrades.
		if p.PID == os.Getpid() || isUpagt(p) || (cwd != "" && !underDir(p.Cwd, cwd)) {
			continue
		}
		args := p.args()
		if args == "" {
			args = p.Exe
		}
		if !matchedBy(includes, p.Exe, p.Argv) || excludedProcess(args, excludes) {
			continue
		}
		procs = append(procs, process{PID: p.PID, Args: args, Exe: p.Exe, Argv0: firstArg(p.Argv)})
	}
	return procs
}

func firstArg(argv []string) string {
	if len(argv) == 0 {
		return ""
	}
	return argv[0]
}

// matchedBy reports whether a pattern matches what names the process: its
// executable path and its first two arguments.
func matchedBy(includes []*regexp.Regexp, exe string, argv []string) bool {
	names := append([]string{exe}, argv[:min(2, len(argv))]...)
	for _, name := range names {
		if name == "" {
			continue
		}
		for _, re := range includes {
			if re.MatchString(name) {
				return true
			}
		}
	}
	return false
}

func excludedProcess(args string, excludes []*regexp.Regexp) bool {
	for _, re := range excludes {
		if re.MatchString(args) {
			return true
		}
	}
	return false
}

// sessionCwd is the directory the session restricts its processes to,
// empty when there is no restriction.
func sessionCwd(s Session) string {
	if s.Cwd == "" {
		return ""
	}
	// The process table reports a working directory with its symlinks
	// resolved, so the restriction has to be resolved the same way.
	if real, err := filepath.EvalSymlinks(s.Cwd); err == nil {
		return real
	}
	return filepath.Clean(s.Cwd)
}

// underDir reports whether dir is base itself or lies inside it.
func underDir(dir, base string) bool {
	return dir == base || strings.HasPrefix(dir, base+string(filepath.Separator))
}
