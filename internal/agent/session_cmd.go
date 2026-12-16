package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// cmdResult is what one command run for a session capability came back with.
type cmdResult struct {
	// Stdout and Stderr are what the command wrote.
	Stdout, Stderr string
	// Code is the exit status, -1 when the command did not run to its end.
	Code int
}

// sessionCommandFn runs one of the CLIs upagt talks to on behalf of a
// session capability. It is a variable so a test can answer every CLI with
// a fake, and none of them is ever run for real.
var sessionCommandFn = runSessionCommand

func runSessionCommand(ctx context.Context, name string, args ...string) (cmdResult, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	res := cmdResult{Stdout: stdout.String(), Stderr: stderr.String(), Code: -1}
	if cmd.ProcessState != nil {
		res.Code = cmd.ProcessState.ExitCode()
	}
	return res, err
}

// commandLine spells a command the way the user would type it.
func commandLine(name string, args []string) string {
	return strings.Join(append([]string{name}, args...), " ")
}

// commandFailure is the error for a command that did not do what it was
// asked. What it said about that is kept, stderr first: that is where a CLI
// explains itself.
func commandFailure(ctx context.Context, name string, args []string, res cmdResult, err error) error {
	line := commandLine(name, args)
	switch {
	case res.Code >= 0:
		detail := strings.TrimSpace(res.Stderr)
		if detail == "" {
			detail = strings.TrimSpace(res.Stdout)
		}
		if detail == "" {
			detail = fmt.Sprintf("退出码 %d", res.Code)
		}
		return fmt.Errorf("%s: %s", line, detail)
	case ctx.Err() != nil:
		return fmt.Errorf("%s 被打断: %w", line, ctx.Err())
	case errors.Is(err, exec.ErrNotFound):
		return fmt.Errorf("找不到 %s 命令", name)
	}
	return fmt.Errorf("%s: %w", line, err)
}

// commandOutput runs a command and returns what it printed, or the reason it
// did not answer.
func commandOutput(ctx context.Context, name string, args ...string) (string, error) {
	res, err := sessionCommandFn(ctx, name, args...)
	if err != nil || res.Code != 0 {
		return "", commandFailure(ctx, name, args, res, err)
	}
	return res.Stdout, nil
}

// commandJSON runs a command and decodes the first JSON value it printed.
func commandJSON(ctx context.Context, into any, name string, args ...string) error {
	out, err := commandOutput(ctx, name, args...)
	if err != nil {
		return err
	}
	return decodeJSON(out, into, name, args...)
}

// decodeJSON decodes the first JSON value of out, so that a line printed
// ahead of it does not matter.
func decodeJSON(out string, into any, name string, args ...string) error {
	if err := json.NewDecoder(strings.NewReader(out)).Decode(into); err != nil {
		return fmt.Errorf("%s 的输出不是 JSON: %w", commandLine(name, args), err)
	}
	return nil
}
