// Package manifest loads the JSON that declares, per agent, the platforms it
// supports and optionally the latest version and download URL.
package manifest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// Entry describes one agent.
type Entry struct {
	Version   string   `json:"version,omitempty"`
	URL       string   `json:"url,omitempty"`
	Platforms []string `json:"platforms,omitempty"`
}

// Manifest is the whole document.
type Manifest struct {
	Agents map[string]Entry `json:"agents"`
	// Source records where the document came from, for display.
	Source string `json:"-"`
}

// DefaultSources are tried in order when no explicit manifest is given. Both
// hosts carry the same file, so one being unreachable is not fatal.
var DefaultSources = []string{
	"https://raw.githubusercontent.com/fengzhi09/upagt/main/agents.json",
	"https://gitee.com/fengzhi09/upagt/raw/main/agents.json",
}

const fetchTimeout = 10 * time.Second

// Parse decodes a manifest document.
func Parse(body []byte) (*Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, err
	}
	if m.Agents == nil {
		m.Agents = map[string]Entry{}
	}
	return &m, nil
}

// Load reads a manifest from an http(s) URL or a local file path.
func Load(ctx context.Context, src string) (*Manifest, error) {
	var body []byte
	var err error
	if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
		ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
		defer cancel()
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
		if reqErr != nil {
			return nil, reqErr
		}
		req.Header.Set("User-Agent", "upagt")
		resp, doErr := http.DefaultClient.Do(req)
		if doErr != nil {
			return nil, doErr
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("清单 %s: HTTP %d", src, resp.StatusCode)
		}
		body, err = io.ReadAll(resp.Body)
	} else {
		body, err = os.ReadFile(src)
	}
	if err != nil {
		return nil, err
	}
	m, err := Parse(body)
	if err != nil {
		return nil, err
	}
	m.Source = src
	return m, nil
}

// Fetch returns the first source that loads, falling back to base when none
// does. base is usually the copy embedded in the binary.
func Fetch(ctx context.Context, sources []string, base *Manifest) *Manifest {
	for _, src := range sources {
		m, err := Load(ctx, src)
		if err == nil {
			return Merge(base, m)
		}
	}
	if base == nil {
		return &Manifest{Agents: map[string]Entry{}, Source: "空"}
	}
	return base
}

// Merge returns base overlaid with over, field by field: a field over leaves
// empty keeps the base value, so a remote entry that only overrides the
// version cannot silently drop the built-in platform matrix. An agent absent
// from over keeps the base entry.
func Merge(base, over *Manifest) *Manifest {
	out := &Manifest{Agents: map[string]Entry{}}
	if base != nil {
		for name, e := range base.Agents {
			out.Agents[name] = e
		}
		out.Source = base.Source
	}
	if over != nil {
		for name, e := range over.Agents {
			if b, ok := out.Agents[name]; ok {
				if e.Version == "" {
					e.Version = b.Version
				}
				if e.URL == "" {
					e.URL = b.URL
				}
				if len(e.Platforms) == 0 {
					e.Platforms = b.Platforms
				}
			}
			out.Agents[name] = e
		}
		if over.Source != "" {
			out.Source = over.Source
		}
	}
	return out
}

// Platform renders a Go OS and architecture pair as the manifest spelling.
func Platform(goos, goarch string) string {
	return normalize(goos) + "/" + normalize(goarch)
}

func normalize(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "x86_64", "x64", "amd64":
		return "amd64"
	case "arm_64", "aarch64", "arm64":
		return "arm64"
	case "mac", "macos", "osx", "darwin":
		return "darwin"
	case "win", "win32", "win64", "windows":
		return "windows"
	default:
		return strings.ToLower(strings.TrimSpace(s))
	}
}

// Supports reports whether the manifest declares the platform for the agent.
// The second result is false when the agent has no platforms listed at all.
func (m *Manifest) Supports(name, platform string) (bool, bool) {
	if m == nil {
		return true, false
	}
	e, ok := m.Agents[name]
	if !ok || len(e.Platforms) == 0 {
		return true, false
	}
	want, ok := canonical(platform)
	if !ok {
		return false, true
	}
	for _, p := range e.Platforms {
		if got, ok := canonical(p); ok && got == want {
			return true, true
		}
	}
	return false, true
}

// canonical renders an "os/arch" pair in the canonical spelling, accepting the
// aliases x86_64, arm_64, aarch64, macos and win.
func canonical(p string) (string, bool) {
	parts := strings.SplitN(p, "/", 2)
	if len(parts) != 2 {
		return "", false
	}
	return normalize(parts[0]) + "/" + normalize(parts[1]), true
}
