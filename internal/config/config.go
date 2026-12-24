// Package config reads and writes upagt's configuration files.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// SettingsEntry is one agent entry of config.json.
type SettingsEntry struct {
	Enabled bool   `json:"enabled"`
	Config  string `json:"config,omitempty"`
}

// TplsSource records where setting sync fetches tpls from.
type TplsSource struct {
	Repo string `json:"repo"`
	Dir  string `json:"dir"`
	Ref  string `json:"ref"`
}

// Settings is the top-level config.json.
type Settings struct {
	Version    int                      `json:"version"`
	TplsSource *TplsSource              `json:"tpls_source,omitempty"`
	Agents     map[string]SettingsEntry `json:"agents"`
}

// AgentFile is one agent's own configuration file. Field order matters for
// stable output.
type AgentFile struct {
	Name      string `json:"name"`
	Desc      string `json:"desc"`
	Update    string `json:"update"`
	Check     string `json:"check"`
	Uninstall string `json:"uninstall"`
	Interrupt string `json:"interrupt"`
	ConfigDir string `json:"config_dir"`
	Note      string `json:"note"`
}

// Root returns the configuration root: UPAGT_HOME or ~/.upagt.
func Root() string {
	if v := strings.TrimSpace(os.Getenv("UPAGT_HOME")); v != "" {
		return ExpandHome(v)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ".upagt"
	}
	return filepath.Join(home, ".upagt")
}

// ExpandHome expands a leading ~ or ~/ to the user's home directory.
func ExpandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~\\") {
		home, err := os.UserHomeDir()
		if err == nil && home != "" {
			rest := strings.TrimPrefix(p, "~")
			rest = strings.TrimPrefix(rest, "/")
			rest = strings.TrimPrefix(rest, "\\")
			return filepath.Join(home, rest)
		}
	}
	return p
}

// ResolvePath resolves p against root, after expanding a leading ~.
func ResolvePath(root, p string) string {
	p = ExpandHome(p)
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Clean(filepath.Join(root, p))
}

// SettingsPath returns the path of config.json.
func SettingsPath(root string) string {
	return filepath.Join(root, "config.json")
}

// CustomsDir returns the user configuration directory.
func CustomsDir(root string) string {
	return filepath.Join(root, "customs")
}

// TplsDir returns the default template directory.
func TplsDir(root string) string {
	return filepath.Join(root, "tpls")
}

// CustomPath returns customs/<name>.json.
func CustomPath(root, name string) string {
	return filepath.Join(CustomsDir(root), name+".json")
}

// TplPath returns tpls/<name>.json.
func TplPath(root, name string) string {
	return filepath.Join(TplsDir(root), name+".json")
}

// NewSettings builds a settings file with every name enabled.
func NewSettings(names []string) *Settings {
	s := &Settings{Version: 1, Agents: make(map[string]SettingsEntry, len(names))}
	for _, name := range names {
		s.Agents[name] = SettingsEntry{Enabled: true}
	}
	return s
}

// FileNames lists the .json file names in dir without the extension.
func FileNames(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		name := strings.TrimSuffix(e.Name(), ".json")
		if name == "" {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// LoadSettings reads config.json. The bool reports whether the file exists.
func LoadSettings(root string) (*Settings, bool, error) {
	path := SettingsPath(root)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("读取 %s 失败: %w", path, err)
	}
	s, err := ParseSettings(data, path)
	if err != nil {
		return nil, true, err
	}
	return s, true, nil
}

// ParseSettings strictly parses config.json.
func ParseSettings(data []byte, path string) (*Settings, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, fmt.Errorf("%s: 解析失败: %w", path, err)
	}
	if top == nil {
		return nil, fmt.Errorf("%s: 顶层必须是 JSON 对象", path)
	}
	for key := range top {
		if key != "version" && key != "tpls_source" && key != "agents" {
			return nil, fmt.Errorf("%s: 未知字段 %q", path, key)
		}
	}
	s := &Settings{Version: 1, Agents: map[string]SettingsEntry{}}
	if raw, ok := top["version"]; ok {
		var v int
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, fmt.Errorf("%s: 字段 version: %w", path, err)
		}
		if v != 1 {
			return nil, fmt.Errorf("%s: 字段 version 为 %d,只支持 1", path, v)
		}
		s.Version = v
	}
	if raw, ok := top["tpls_source"]; ok {
		src, err := parseTplsSource(raw, path)
		if err != nil {
			return nil, err
		}
		s.TplsSource = src
	}
	if raw, ok := top["agents"]; ok {
		var agents map[string]json.RawMessage
		if err := json.Unmarshal(raw, &agents); err != nil {
			return nil, fmt.Errorf("%s: 字段 agents: %w", path, err)
		}
		for name, entryRaw := range agents {
			entry, err := parseSettingsEntry(entryRaw, path, name)
			if err != nil {
				return nil, err
			}
			s.Agents[name] = entry
		}
	}
	return s, nil
}

func parseTplsSource(raw json.RawMessage, path string) (*TplsSource, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, fmt.Errorf("%s: 字段 tpls_source: %w", path, err)
	}
	if fields == nil {
		return nil, fmt.Errorf("%s: 字段 tpls_source 必须是 JSON 对象", path)
	}
	for key := range fields {
		if key != "repo" && key != "dir" && key != "ref" {
			return nil, fmt.Errorf("%s: tpls_source 未知字段 %q", path, key)
		}
	}
	src := &TplsSource{}
	targets := []struct {
		key string
		dst *string
	}{{"repo", &src.Repo}, {"dir", &src.Dir}, {"ref", &src.Ref}}
	for _, t := range targets {
		v, ok := fields[t.key]
		if !ok {
			continue
		}
		if err := json.Unmarshal(v, t.dst); err != nil {
			return nil, fmt.Errorf("%s: tpls_source 字段 %s: %w", path, t.key, err)
		}
	}
	return src, nil
}

func parseSettingsEntry(raw json.RawMessage, path, name string) (SettingsEntry, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return SettingsEntry{}, fmt.Errorf("%s: agents.%s: %w", path, name, err)
	}
	if fields == nil {
		return SettingsEntry{}, fmt.Errorf("%s: agents.%s 必须是 JSON 对象", path, name)
	}
	for key := range fields {
		if key != "enabled" && key != "config" {
			return SettingsEntry{}, fmt.Errorf("%s: agents.%s 未知字段 %q", path, name, key)
		}
	}
	entry := SettingsEntry{Enabled: true}
	if v, ok := fields["enabled"]; ok {
		var b bool
		if err := json.Unmarshal(v, &b); err != nil {
			return SettingsEntry{}, fmt.Errorf("%s: agents.%s 字段 enabled: %w", path, name, err)
		}
		entry.Enabled = b
	}
	if v, ok := fields["config"]; ok {
		var c string
		if err := json.Unmarshal(v, &c); err != nil {
			return SettingsEntry{}, fmt.Errorf("%s: agents.%s 字段 config: %w", path, name, err)
		}
		entry.Config = c
	}
	return entry, nil
}

// Marshal renders settings with 2-space indentation and a trailing newline.
func (s *Settings) Marshal() ([]byte, error) {
	if s.Version == 0 {
		s.Version = 1
	}
	if s.Agents == nil {
		s.Agents = map[string]SettingsEntry{}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// WriteSettings atomically writes config.json.
func WriteSettings(root string, s *Settings) error {
	data, err := s.Marshal()
	if err != nil {
		return err
	}
	return AtomicWrite(SettingsPath(root), data)
}

// ParseAgentFile strictly parses one agent configuration file. expected is
// the name derived from the file name or config.json key.
func ParseAgentFile(data []byte, path, expected string) (AgentFile, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return AgentFile{}, fmt.Errorf("%s: 解析失败: %w", path, err)
	}
	if fields == nil {
		return AgentFile{}, fmt.Errorf("%s: 顶层必须是 JSON 对象", path)
	}
	known := map[string]bool{
		"name": true, "desc": true, "update": true, "check": true,
		"uninstall": true, "interrupt": true, "config_dir": true, "note": true,
	}
	for key := range fields {
		if !known[key] {
			return AgentFile{}, fmt.Errorf("%s: 未知字段 %q", path, key)
		}
	}
	var f AgentFile
	stringFields := []struct {
		key string
		dst *string
	}{
		{"name", &f.Name}, {"desc", &f.Desc}, {"update", &f.Update},
		{"check", &f.Check}, {"uninstall", &f.Uninstall},
		{"interrupt", &f.Interrupt}, {"config_dir", &f.ConfigDir},
		{"note", &f.Note},
	}
	for _, sf := range stringFields {
		raw, ok := fields[sf.key]
		if !ok {
			continue
		}
		if err := json.Unmarshal(raw, sf.dst); err != nil {
			return AgentFile{}, fmt.Errorf("%s: 字段 %s: %w", path, sf.key, err)
		}
	}
	if f.Name != "" && f.Name != expected {
		return AgentFile{}, fmt.Errorf("%s: 字段 name 为 %q,应为 %q", path, f.Name, expected)
	}
	return f, nil
}

// ReadAgentFile reads and validates one agent configuration file.
func ReadAgentFile(path, expected string) (AgentFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return AgentFile{}, fmt.Errorf("读取 %s 失败: %w", path, err)
	}
	return ParseAgentFile(data, path, expected)
}

// Marshal renders one agent configuration file with fixed key order, 2-space
// indentation and a trailing newline.
func (a AgentFile) Marshal() ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(a); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// WriteAgentFile atomically writes one agent configuration file.
func WriteAgentFile(path string, a AgentFile) error {
	data, err := a.Marshal()
	if err != nil {
		return err
	}
	return AtomicWrite(path, data)
}

// AtomicWrite writes data to a temporary file in the destination directory and
// renames it into place.
func AtomicWrite(path string, data []byte) error {
	return AtomicWriteMode(path, data, 0o644)
}

// AtomicWriteMode is AtomicWrite with an explicit file mode.
func AtomicWriteMode(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建目录 %s 失败: %w", dir, err)
	}
	f, err := os.CreateTemp(dir, ".upagt-*.tmp")
	if err != nil {
		return fmt.Errorf("创建临时文件失败: %w", err)
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		f.Close()
		if cleanup {
			os.Remove(tmp)
		}
	}()
	if err := f.Chmod(mode); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return fmt.Errorf("写入 %s 失败: %w", tmp, err)
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("替换 %s 失败: %w", path, err)
	}
	cleanup = false
	return nil
}
