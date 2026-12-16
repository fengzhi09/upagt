//go:build linux

package agent

import (
	"errors"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
)

// processTable returns every running process with what /proc says about
// it, upagt itself included: matchProcesses decides what counts.
func processTable() []proc {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var procs []proc
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || !e.IsDir() {
			continue
		}
		dir := "/proc/" + e.Name()
		// A process whose executable was replaced on disk since it started,
		// by an earlier upgrade for example, reports the old path with this
		// suffix.
		exe, _ := os.Readlink(dir + "/exe")
		exe = strings.TrimSuffix(exe, " (deleted)")
		data, _ := os.ReadFile(dir + "/cmdline")
		// A process that rewrote its title pads the rest of the command
		// line with NUL bytes.
		argv := strings.Split(strings.TrimRight(string(data), "\x00"), "\x00")
		if len(argv) == 1 && argv[0] == "" {
			argv = nil
		}
		if exe == "" && argv == nil {
			// Kernel threads have neither.
			continue
		}
		cwd, _ := os.Readlink(dir + "/cwd")
		procs = append(procs, proc{PID: pid, Exe: exe, Argv: argv, Cwd: cwd})
	}
	slices.SortFunc(procs, func(a, b proc) int { return a.PID - b.PID })
	return procs
}

// procOpenFiles returns the paths a running process holds open, as /proc
// lists them. A process that left in the meantime holds nothing.
func procOpenFiles(pid int) ([]string, error) {
	dir := "/proc/" + strconv.Itoa(pid) + "/fd"
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var files []string
	for _, e := range entries {
		// A file closed between the two reads has no target left.
		if target, err := os.Readlink(dir + "/" + e.Name()); err == nil {
			files = append(files, target)
		}
	}
	return files, nil
}
