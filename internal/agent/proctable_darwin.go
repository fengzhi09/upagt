//go:build darwin

package agent

import (
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

// processTable returns every running process as ps describes it. ps names
// the executable on its own, but gives the command line as one string of
// words, so an argument with a space in it arrives split in two.
func processTable() []proc {
	exes := psByPID("comm")
	var procs []proc
	for pid, args := range psByPID("args") {
		procs = append(procs, proc{PID: pid, Exe: exes[pid], Argv: strings.Fields(args)})
	}
	slices.SortFunc(procs, func(a, b proc) int { return a.PID - b.PID })
	return procs
}

// psByPID returns one column of every process, by pid.
func psByPID(column string) map[int]string {
	out, err := exec.Command("ps", "-axo", "pid=,"+column+"=").Output()
	if err != nil {
		return nil
	}
	values := map[int]string{}
	for _, line := range strings.Split(string(out), "\n") {
		pidText, value, ok := strings.Cut(strings.TrimLeft(line, " "), " ")
		pid, err := strconv.Atoi(pidText)
		if !ok || err != nil {
			continue
		}
		values[pid] = strings.TrimSpace(value)
	}
	return values
}

// procOpenFiles cannot say what a process holds open: macOS has no /proc.
func procOpenFiles(int) ([]string, error) {
	return nil, errNoProc
}
