package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/fengzhi09/upagt/internal/config"
)

func isBackupTimestamp(s string) bool {
	if len(s) != 15 || s[8] != '-' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if i == 8 {
			continue
		}
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// BackupArchives returns the backup archives for an agent under
// UPAGT_HOME/backups, newest first. A missing directory has no archives.
func BackupArchives(name string) []string {
	dir := filepath.Join(config.Root(), "backups")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	type archive struct {
		path string
		ts   string
		seq  int
	}
	prefix := name + "-"
	var archives []archive
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		fn := entry.Name()
		if !strings.HasSuffix(fn, ".tar.gz") {
			continue
		}
		stem := strings.TrimSuffix(fn, ".tar.gz")
		if !strings.HasPrefix(stem, prefix) {
			continue
		}
		rest := stem[len(prefix):]
		if len(rest) < 15 || !isBackupTimestamp(rest[:15]) {
			continue
		}
		seq := 1
		if tail := rest[15:]; tail != "" {
			if !strings.HasPrefix(tail, "-") {
				continue
			}
			digits := tail[1:]
			if !isDigits(digits) {
				continue
			}
			n, err := strconv.Atoi(digits)
			if err != nil {
				continue
			}
			seq = n
		}
		archives = append(archives, archive{
			path: filepath.Join(dir, fn),
			ts:   rest[:15],
			seq:  seq,
		})
	}
	sort.Slice(archives, func(i, j int) bool {
		if archives[i].ts != archives[j].ts {
			return archives[i].ts > archives[j].ts
		}
		if archives[i].seq != archives[j].seq {
			return archives[i].seq > archives[j].seq
		}
		return archives[i].path > archives[j].path
	})
	out := make([]string, 0, len(archives))
	for _, a := range archives {
		out = append(out, a.path)
	}
	return out
}

// printBackupHints prints the backup archives found for the agent before an
// upgrade. It never restores anything.
func printBackupHints(a Agent, o Opts) {
	out := outWriter(o)
	for _, p := range BackupArchives(a.Name) {
		abs, err := filepath.Abs(p)
		if err != nil {
			abs = p
		}
		var size int64
		if info, err := os.Stat(p); err == nil {
			size = info.Size()
		}
		fmt.Fprintf(out, "发现备份包: %s (%d 字节)\n", abs, size)
	}
}
