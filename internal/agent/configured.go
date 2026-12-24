package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/fengzhi09/upagt/internal/config"
)

// Resolved is one agent after applying config.json and its agent file.
type Resolved struct {
	Agent        Agent
	Name         string
	Enabled      bool
	Builtin      bool
	ConfigPath   string
	File         config.AgentFile
	OverrideFile config.AgentFile
	HasTpl       bool
	HasOverride  bool
	// Sources maps each display field to 内置, 模板, 配置文件 or -.
	Sources map[string]string
}

// MissingConfigEntry is an unlisted config file entry found under customs or
// tpls.
type MissingConfigEntry struct {
	Name    string
	Sources []string
}

func (e MissingConfigEntry) String() string {
	return e.Name + " (" + strings.Join(e.Sources, ",") + ")"
}

// Registry is the configured set of agents.
type Registry struct {
	Root            string
	Settings        *config.Settings
	SettingsExists  bool
	Agents          []Resolved
	MissingBuiltins []string
	MissingConfig   []MissingConfigEntry
	MissingUpdate   []string
}

// Lookup finds one resolved agent by name.
func (r *Registry) Lookup(name string) (Resolved, bool) {
	for _, item := range r.Agents {
		if item.Name == name {
			return item, true
		}
	}
	return Resolved{}, false
}

// EnabledAgents returns the effective agents whose enabled flag is on.
func (r *Registry) EnabledAgents() []Agent {
	out := make([]Agent, 0, len(r.Agents))
	for _, item := range r.Agents {
		if item.Enabled {
			out = append(out, item.Agent)
		}
	}
	return out
}

// EnabledResolved returns the enabled resolved entries.
func (r *Registry) EnabledResolved() []Resolved {
	var out []Resolved
	for _, item := range r.Agents {
		if item.Enabled {
			out = append(out, item)
		}
	}
	return out
}

// DisabledNames returns the names skipped because they are disabled.
func (r *Registry) DisabledNames() []string {
	var out []string
	for _, item := range r.Agents {
		if !item.Enabled {
			out = append(out, item.Name)
		}
	}
	return out
}

// Builtin looks up a built-in agent by name.
func Builtin(name string) (Agent, bool) {
	for _, a := range All {
		if a.Name == name {
			return a, true
		}
	}
	return Agent{}, false
}

// BuiltinNames returns the built-in names sorted.
func BuiltinNames() []string {
	names := make([]string, 0, len(All))
	for _, a := range All {
		names = append(names, a.Name)
	}
	sort.Strings(names)
	return names
}

// UnionNames returns the default collection: built-ins plus names of
// customs/*.json and tpls/*.json.
func UnionNames(root string) []string {
	set := map[string]bool{}
	for _, a := range All {
		set[a.Name] = true
	}
	for _, name := range config.FileNames(config.CustomsDir(root)) {
		set[name] = true
	}
	for _, name := range config.FileNames(config.TplsDir(root)) {
		set[name] = true
	}
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// LoadRegistry resolves every configured agent according to config.json and
// the per-agent configuration files.
func LoadRegistry(root string) (*Registry, error) {
	settings, exists, err := config.LoadSettings(root)
	if err != nil {
		return nil, err
	}
	reg := &Registry{Root: root, Settings: settings, SettingsExists: exists}
	var names []string
	if exists {
		for name := range settings.Agents {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range BuiltinNames() {
			if _, ok := settings.Agents[name]; !ok {
				reg.MissingBuiltins = append(reg.MissingBuiltins, name)
			}
		}
		reg.MissingConfig = missingConfigEntries(root, settings)
	} else {
		names = UnionNames(root)
	}
	for _, name := range names {
		item, err := resolveAgent(root, name, settings, exists)
		if err != nil {
			return nil, err
		}
		if !item.Builtin && strings.TrimSpace(item.File.Update) == "" {
			reg.MissingUpdate = append(reg.MissingUpdate, name)
		}
		reg.Agents = append(reg.Agents, item)
	}
	return reg, nil
}

func missingConfigEntries(root string, settings *config.Settings) []MissingConfigEntry {
	customs := map[string]bool{}
	for _, name := range config.FileNames(config.CustomsDir(root)) {
		customs[name] = true
	}
	tpls := map[string]bool{}
	for _, name := range config.FileNames(config.TplsDir(root)) {
		tpls[name] = true
	}
	seen := map[string]bool{}
	for name := range customs {
		seen[name] = true
	}
	for name := range tpls {
		seen[name] = true
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	var out []MissingConfigEntry
	for _, name := range names {
		if _, ok := settings.Agents[name]; ok {
			continue
		}
		entry := MissingConfigEntry{Name: name}
		if customs[name] {
			entry.Sources = append(entry.Sources, "customs")
		}
		if tpls[name] {
			entry.Sources = append(entry.Sources, "tpls")
		}
		out = append(out, entry)
	}
	return out
}

func resolveAgent(root, name string, settings *config.Settings, settingsExists bool) (Resolved, error) {
	builtin, isBuiltin := Builtin(name)
	res := Resolved{Name: name, Builtin: isBuiltin, Enabled: true, Sources: map[string]string{}}
	explicit := ""
	if settingsExists {
		entry, ok := settings.Agents[name]
		if ok {
			res.Enabled = entry.Enabled
			explicit = entry.Config
		}
	}
	var overridePath string
	if explicit != "" {
		p := config.ResolvePath(root, explicit)
		info, err := os.Stat(p)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return res, fmt.Errorf("条目 %s 的配置文件不存在: %s", name, p)
			}
			return res, fmt.Errorf("读取条目 %s 的配置文件 %s 失败: %w", name, p, err)
		}
		if info.IsDir() {
			return res, fmt.Errorf("条目 %s 的配置文件 %s 是目录", name, p)
		}
		overridePath = p
	} else {
		custom := config.CustomPath(root, name)
		if fileExists(custom) {
			overridePath = custom
		}
	}
	tplPath := config.TplPath(root, name)
	if !fileExists(tplPath) {
		tplPath = ""
	}
	var tplFile, overrideFile config.AgentFile
	var errs []error
	if tplPath != "" {
		res.HasTpl = true
		file, err := config.ReadAgentFile(tplPath, name)
		if err != nil {
			errs = append(errs, err)
		} else {
			tplFile = file
		}
	}
	if overridePath != "" {
		res.HasOverride = true
		file, err := config.ReadAgentFile(overridePath, name)
		if err != nil {
			errs = append(errs, err)
		} else {
			overrideFile = file
		}
	}
	if len(errs) > 0 {
		return res, errors.Join(errs...)
	}
	res.OverrideFile = overrideFile
	merged, layers := mergeAgentFiles(tplFile, overrideFile)
	res.File = merged
	if overridePath != "" {
		res.ConfigPath = overridePath
	} else {
		res.ConfigPath = tplPath
	}
	res.Agent = buildConfiguredAgent(name, builtin, isBuiltin, res.File, layers, &res)
	return res, nil
}

// ResolveUnlisted resolves a name that is not listed in config.json but has a
// configuration file under customs or tpls.
func ResolveUnlisted(root, name string) (Resolved, error) {
	settings, exists, err := config.LoadSettings(root)
	if err != nil {
		return Resolved{}, err
	}
	return resolveAgent(root, name, settings, exists)
}

func mergeAgentFiles(tpl, override config.AgentFile) (config.AgentFile, map[string]string) {
	var merged config.AgentFile
	layers := map[string]string{}
	take := func(field, tplValue, overrideValue string, dst *string) {
		switch {
		case overrideValue != "":
			*dst = overrideValue
			layers[field] = "配置文件"
		case tplValue != "":
			*dst = tplValue
			layers[field] = "模板"
		default:
			*dst = ""
		}
	}
	take("name", tpl.Name, override.Name, &merged.Name)
	take("desc", tpl.Desc, override.Desc, &merged.Desc)
	take("update", tpl.Update, override.Update, &merged.Update)
	take("check", tpl.Check, override.Check, &merged.Check)
	take("uninstall", tpl.Uninstall, override.Uninstall, &merged.Uninstall)
	take("interrupt", tpl.Interrupt, override.Interrupt, &merged.Interrupt)
	take("config_dir", tpl.ConfigDir, override.ConfigDir, &merged.ConfigDir)
	take("note", tpl.Note, override.Note, &merged.Note)
	return merged, layers
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func buildConfiguredAgent(name string, builtin Agent, isBuiltin bool, file config.AgentFile, layers map[string]string, res *Resolved) Agent {
	src := func(field string, builtinHas bool) {
		switch {
		case layers[field] != "":
			res.Sources[field] = layers[field]
		case builtinHas:
			res.Sources[field] = "内置"
		default:
			res.Sources[field] = "-"
		}
	}
	src("desc", isBuiltin)
	src("update", isBuiltin)
	src("check", isBuiltin)
	src("uninstall", false)
	src("interrupt", false)
	src("config_dir", false)
	src("note", false)

	var a Agent
	if isBuiltin {
		a = builtin
		if file.Desc != "" {
			a.Desc = file.Desc
		}
		if file.Check != "" {
			a.Current = shellCheck(file.Check)
		}
		if file.Update != "" {
			a.Upgrade = shellUpgrade(file.Update)
		}
	} else {
		a = Agent{Name: name, Desc: file.Desc}
		if a.Desc == "" {
			a.Desc = name
		}
		if file.Check != "" {
			a.Current = shellCheck(file.Check)
		} else {
			a.Current = func(context.Context) (string, error) { return "", nil }
		}
		if file.Update != "" {
			a.Upgrade = shellUpgrade(file.Update)
		} else {
			a.Upgrade = func(context.Context, Opts) error {
				return fmt.Errorf("%s 未配置更新命令", name)
			}
		}
		a.Latest = func(context.Context, Opts) (string, error) {
			return "", ErrLatestUnknown
		}
	}
	a.Uninstall = file.Uninstall
	a.Interrupt = file.Interrupt
	a.ConfigDir = file.ConfigDir
	return a
}

// ShellCommand returns the platform shell invocation for a configured command.
func ShellCommand(script string) (string, []string) {
	if runtimeGOOS() == "windows" {
		return "powershell", []string{"-NoProfile", "-Command", script}
	}
	return "sh", []string{"-c", script}
}

func shellCommand(script string) (string, []string) {
	return ShellCommand(script)
}

func shellCheck(script string) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		name, args := shellCommand(script)
		out, err := output(ctx, name, args...)
		if err != nil {
			return "", ErrNotInstalled
		}
		for _, line := range strings.Split(out, "\n") {
			if line = strings.TrimSpace(line); line != "" {
				return line, nil
			}
		}
		return "", nil
	}
}

func shellUpgrade(script string) func(context.Context, Opts) error {
	return func(ctx context.Context, o Opts) error {
		name, args := shellCommand(script)
		return run(ctx, o, name, args...)
	}
}

// prepareInterrupt replaces the built-in session gate with the configured
// interrupt template.
func prepareInterrupt(ctx context.Context, a Agent, o Opts) ([]string, error) {
	procs := interruptProcesses(a)
	out := outWriter(o)
	if len(procs) == 0 {
		fmt.Fprintf(out, "未发现运行中的 %s 进程,跳过中断模板\n", a.Name)
		return nil, nil
	}
	name, args := shellCommand(a.Interrupt)
	if o.DryRun {
		return nil, run(ctx, o, name, args...)
	}
	stderrText, err := runWithStderr(ctx, o, name, args...)
	if err != nil {
		tail := tailLines(stderrText, 5)
		fmt.Fprintf(out, "中断模板失败: %s\n", err)
		fmt.Fprintf(out, "命令: %s %s\n", name, strings.Join(args, " "))
		if tail != "" {
			fmt.Fprintf(out, "stderr 尾部:\n%s\n", tail)
		}
		return nil, fmt.Errorf("%w %s:中断模板执行失败: %v", ErrAborted, a.Name, err)
	}
	return nil, nil
}

func interruptProcesses(a Agent) []process {
	s := a.Session
	if len(s.Patterns) == 0 {
		s.Patterns = []string{regexp.QuoteMeta(a.Name)}
	}
	return runningProcessesFn(s)
}

func tailLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// OverrideFields lists the non-empty fields supplied by the override layer.
func (r Resolved) OverrideFields() []string {
	var fields []string
	add := func(name, value string) {
		if value != "" {
			fields = append(fields, name)
		}
	}
	add("desc", r.OverrideFile.Desc)
	add("update", r.OverrideFile.Update)
	add("check", r.OverrideFile.Check)
	add("uninstall", r.OverrideFile.Uninstall)
	add("interrupt", r.OverrideFile.Interrupt)
	add("config_dir", r.OverrideFile.ConfigDir)
	add("note", r.OverrideFile.Note)
	return fields
}

// DisplayConfigPath returns the config file path or "-".
func (r Resolved) DisplayConfigPath() string {
	if r.ConfigPath == "" {
		return "-"
	}
	return r.ConfigPath
}

// SourceLabel returns the layers contributing to the effective entry, joined
// with + in the order 内置, 模板, 配置文件.
func (r Resolved) SourceLabel() string {
	hasTpl, hasConfig := false, false
	for _, source := range r.Sources {
		switch source {
		case "模板":
			hasTpl = true
		case "配置文件":
			hasConfig = true
		}
	}
	var parts []string
	if r.Builtin {
		parts = append(parts, "内置")
	}
	if hasTpl {
		parts = append(parts, "模板")
	}
	if hasConfig {
		parts = append(parts, "配置文件")
	}
	if len(parts) == 0 {
		switch {
		case r.HasTpl:
			return "模板"
		case r.HasOverride:
			return "配置文件"
		}
		return "-"
	}
	return strings.Join(parts, "+")
}
