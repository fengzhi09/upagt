//go:build !linux && !darwin

package agent

// processTable finds nothing on a platform that has neither /proc nor the
// BSD ps: no agent counts as running there, so the gate never stops an
// upgrade.
func processTable() []proc { return nil }

// procOpenFiles cannot say what a process holds open without /proc.
func procOpenFiles(int) ([]string, error) {
	return nil, errNoProc
}
