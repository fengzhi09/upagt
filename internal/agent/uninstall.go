package agent

import "context"

// RunningProcess is one process selected by an agent's session patterns.
type RunningProcess struct {
	PID  int
	Args string
}

// UninstallRunningProcesses returns the processes matching the agent, using
// the same matching rules as the upgrade session gate.
func UninstallRunningProcesses(a Agent) []RunningProcess {
	procs := interruptProcesses(a)
	out := make([]RunningProcess, 0, len(procs))
	for _, p := range procs {
		out = append(out, RunningProcess{PID: p.PID, Args: p.Args})
	}
	return out
}

// RunInterruptTemplate runs the agent's interrupt template through the same
// path as the upgrade gate. It never terminates processes.
func RunInterruptTemplate(ctx context.Context, a Agent, o Opts) error {
	_, err := prepareInterrupt(ctx, a, o)
	return err
}

// RunShellScript executes a configured shell command through the shared run
// helper (DryRun prints only).
func RunShellScript(ctx context.Context, o Opts, script string) error {
	name, args := ShellCommand(script)
	return run(ctx, o, name, args...)
}
