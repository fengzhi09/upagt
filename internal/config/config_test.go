package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseSettingsStrict(t *testing.T) {
	path := "/tmp/upagt-test/config.json"
	s, err := ParseSettings([]byte(`{"agents":{"codex":{"config":"customs/codex.json"}}}`), path)
	if err != nil {
		t.Fatal(err)
	}
	if s.Version != 1 || !s.Agents["codex"].Enabled || s.Agents["codex"].Config != "customs/codex.json" {
		t.Fatalf("unexpected settings: %+v", s)
	}
	for _, tc := range []struct {
		name string
		body string
		want []string
	}{
		{"top unknown", `{"version":1,"bogus":true}`, []string{path, "bogus"}},
		{"entry unknown", `{"agents":{"codex":{"foo":1}}}`, []string{path, "codex", "foo"}},
		{"version", `{"version":2}`, []string{path, "version"}},
		{"syntax", `{"version":`, []string{path}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseSettings([]byte(tc.body), path)
			if err == nil {
				t.Fatal("want error")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q missing %q", err, w)
				}
			}
		})
	}
}

func TestParseAgentFileStrictAndName(t *testing.T) {
	path := "/tmp/codex.json"
	f, err := ParseAgentFile([]byte(`{"update":"echo ok","config_dir":"~/.codex"}`), path, "codex")
	if err != nil || f.Update != "echo ok" || f.ConfigDir != "~/.codex" {
		t.Fatalf("f=%+v err=%v", f, err)
	}
	if _, err := ParseAgentFile([]byte(`{"name":"other"}`), path, "codex"); err == nil || !strings.Contains(err.Error(), "name") || !strings.Contains(err.Error(), path) {
		t.Fatalf("name mismatch error = %v", err)
	}
	if _, err := ParseAgentFile([]byte(`{"unknown":1}`), path, "codex"); err == nil || !strings.Contains(err.Error(), "unknown") || !strings.Contains(err.Error(), path) {
		t.Fatalf("unknown field error = %v", err)
	}
	if _, err := ParseAgentFile([]byte(`{bad`), path, "codex"); err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("syntax error = %v", err)
	}
}

func TestWriteAgentFileOrderAndIdempotent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "customs", "demo.json")
	f := AgentFile{
		Name: "demo", Desc: "D", Update: "u", Check: "c",
		Uninstall: "x", Interrupt: "i", ConfigDir: "~/.demo",
	}
	if err := WriteAgentFile(path, f); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteAgentFile(path, f); err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Fatal("repeated write is not byte-identical")
	}
	order := []string{"\"name\"", "\"desc\"", "\"update\"", "\"check\"", "\"uninstall\"", "\"interrupt\"", "\"config_dir\""}
	last := -1
	for _, key := range order {
		i := strings.Index(string(first), key)
		if i < 0 || i <= last {
			t.Fatalf("key %s out of order in:\n%s", key, first)
		}
		last = i
	}
	if !strings.Contains(string(first), "\n  \"name\": \"demo\",\n") {
		t.Fatalf("expected 2-space indentation, got:\n%s", first)
	}
}

func TestExpandHomeAndResolvePath(t *testing.T) {
	home, _ := os.UserHomeDir()
	if got := ExpandHome("~/x"); home != "" && got != filepath.Join(home, "x") {
		t.Fatalf("ExpandHome = %q", got)
	}
	if got := ResolvePath("/root", "customs/a.json"); got != filepath.Join("/root", "customs", "a.json") {
		t.Fatalf("ResolvePath = %q", got)
	}
	if got := ResolvePath("/root", "/abs/a.json"); got != "/abs/a.json" {
		t.Fatalf("ResolvePath abs = %q", got)
	}
}
