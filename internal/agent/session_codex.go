package agent

import (
	"context"
	"errors"
	"fmt"
	"regexp"
)

// errNoProc is what a platform without /proc says when upagt asks what a
// process holds open.
var errNoProc = errors.New("这个平台没有 /proc,读不了进程打开的文件")

// procOpenFilesFn lists the paths a process holds open. It is a variable so
// a test can replace it.
var procOpenFilesFn = procOpenFiles

// A codex process names every thread it holds twice among the files it keeps
// open: in the lock it holds on the thread and in the transcript it appends
// to. The thread's UUID is the file name.
const threadUUID = `[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`

var codexThreadFiles = []*regexp.Regexp{
	regexp.MustCompile(`\.codex/thread-writer-locks/(` + threadUUID + `)\.lock$`),
	regexp.MustCompile(`\.codex/sessions/.*/rollout-[^/]*-(` + threadUUID + `)\.jsonl$`),
}

// codexSession is the session capability of the codex CLI and of the ChatGPT
// desktop app: both run threads out of the same ~/.codex and are talked to
// through the same codex command, so they find their sessions the same way.
// patterns are what selects the processes of this entry.
func codexSession(patterns []string) Session {
	return Session{
		Kind:     SessionIntervene,
		Patterns: patterns,
		// A thread cannot be asked whether it is busy, so it gets the fixed
		// grace period.
		List: func(context.Context) ([]SessionInfo, error) {
			return codexThreads(patterns)
		},
		Intervene: codexQueue,
		Resume: func(s SessionInfo) string {
			return "codex resume " + s.ID
		},
	}
}

// codexThreads is the threads the processes the patterns select hold, each
// once, named by the process that holds it.
func codexThreads(patterns []string) ([]SessionInfo, error) {
	var sessions []SessionInfo
	seen := map[string]bool{}
	for _, p := range runningProcessesFn(Session{Kind: SessionIntervene, Patterns: patterns}) {
		files, err := procOpenFilesFn(p.PID)
		if err != nil {
			return nil, fmt.Errorf("读不了进程 %d 打开的文件: %w", p.PID, err)
		}
		for _, f := range files {
			id := codexThreadID(f)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			sessions = append(sessions, SessionInfo{ID: id, PID: p.PID})
		}
	}
	return sessions, nil
}

// codexThreadID is the thread a file belongs to, empty for any other file.
func codexThreadID(path string) string {
	for _, re := range codexThreadFiles {
		if m := re.FindStringSubmatch(path); m != nil {
			return m[1]
		}
	}
	return ""
}

// codexQueue is how a thread is told: the message is put in the queue of the
// thread, for the process that runs it to take.
func codexQueue(ctx context.Context, s SessionInfo, prompt string) error {
	_, err := commandOutput(ctx, "codex", "queue", "--thread", s.ID, "--message", prompt)
	return err
}
