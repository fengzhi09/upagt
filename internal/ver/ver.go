// Package ver normalises and compares the version strings that different
// agent CLIs print.
package ver

import (
	"strconv"
	"strings"
)

// Version is a normalised version: a three-part numeric core plus an optional
// prerelease suffix. A purely numeric suffix such as the -11320 in 4.2.0-11320
// is build metadata and is dropped.
type Version struct {
	Core [3]int
	Pre  string
	Raw  string
}

// Normalize reduces raw CLI output to a bare version string. It drops a
// parenthetical suffix, keeps the last whitespace-separated token so that
// "codex-cli 0.177.0" works, and strips a leading "v".
func Normalize(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '('); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return ""
	}
	return strings.TrimPrefix(fields[len(fields)-1], "v")
}

// Parse normalises and splits a version string. It reports false when the
// string does not start with up to three dot-separated numbers.
func Parse(s string) (Version, bool) {
	raw := Normalize(s)
	if raw == "" {
		return Version{}, false
	}
	core, pre := raw, ""
	if i := strings.IndexByte(raw, '-'); i >= 0 {
		core, pre = raw[:i], raw[i+1:]
	}
	if i := strings.IndexByte(core, '+'); i >= 0 {
		core = core[:i]
	}
	parts := strings.Split(core, ".")
	if len(parts) > 3 {
		return Version{}, false
	}
	v := Version{Raw: raw}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return Version{}, false
		}
		v.Core[i] = n
	}
	if pre != "" && !allDigits(pre) {
		v.Pre = pre
	}
	return v, true
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// Compare returns -1, 0 or 1 as a sorts before, equal to, or after b. A final
// release sorts after a prerelease of the same core version.
func Compare(a, b Version) int {
	for i := 0; i < 3; i++ {
		switch {
		case a.Core[i] < b.Core[i]:
			return -1
		case a.Core[i] > b.Core[i]:
			return 1
		}
	}
	switch {
	case a.Pre == b.Pre:
		return 0
	case a.Pre == "":
		return 1
	case b.Pre == "":
		return -1
	case a.Pre < b.Pre:
		return -1
	default:
		return 1
	}
}

// CompareStrings normalises both sides and compares them. It reports false
// when either side cannot be parsed.
func CompareStrings(a, b string) (int, bool) {
	va, okA := Parse(a)
	vb, okB := Parse(b)
	if !okA || !okB {
		return 0, false
	}
	return Compare(va, vb), true
}
