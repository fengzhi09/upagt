package setting

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/fengzhi09/upagt/internal/agent"
	"github.com/fengzhi09/upagt/internal/config"
)

var errUnknownAgent = errors.New("未知 agent")

type Command struct {
	sub  string
	name string
	help bool

	desc      string
	update    string
	check     string
	uninstall string
	interrupt string
	configDir string

	setDesc      bool
	setUpdate    bool
	setCheck     bool
	setUninstall bool
	setInterrupt bool
	setConfigDir bool
	setAnyField  bool

	disabled bool

	syncRepo    string
	syncDir     string
	syncRef     string
	setSyncRepo bool
	setSyncDir  bool
	setSyncRef  bool
}

func UsageText() string {
	return `upagt setting — 管理 agent 配置

用法:
  upagt setting list
  upagt setting show <name>
  upagt setting add <name> [--desc D] [--update CMD] [--check CMD]
                            [--uninstall CMD] [--interrupt CMD] [--config-dir DIR] [--disabled]
  upagt setting remove <name>
  upagt setting enable <name>
  upagt setting disable <name>
  upagt setting sync [--repo URL] [--dir DIR] [--ref REF]
  upagt setting --help

说明:
  add 写 customs/<name>.json；已有字段被同名参数覆盖，未给出的字段保持原值。
  remove 删除 customs/<name>.json；条目回落到内置或模板；既无内置也无模板的条目同时从总配置删除该键。
  enable/disable 对未列入总配置但内置或配置文件存在的名字自动补键。
  sync 从 git 仓库浅克隆指定目录的 *.json 到 tpls/，写回 tpls_source，不碰 customs/。
`
}

func ParseArgs(args []string) (Command, error) {
	var cmd Command
	if len(args) == 0 {
		return cmd, fmt.Errorf("setting 缺少子命令")
	}
	for _, a := range args {
		if a == "-h" || a == "--help" {
			cmd.help = true
			cmd.sub = args[0]
			return cmd, nil
		}
	}
	cmd.sub = args[0]
	switch cmd.sub {
	case "list", "show", "add", "remove", "enable", "disable", "sync":
	case "all", "status":
		return cmd, fmt.Errorf("setting 不能与 all、status 同时使用")
	default:
		return cmd, fmt.Errorf("未知 setting 子命令: %s", cmd.sub)
	}
	rest := args[1:]
	switch cmd.sub {
	case "list":
		for i := 0; i < len(rest); i++ {
			a := rest[i]
			if a == "--manifest" {
				if i+1 >= len(rest) {
					return cmd, fmt.Errorf("--manifest 需要一个参数")
				}
				i++
				continue
			}
			if strings.HasPrefix(a, "--manifest=") {
				continue
			}
			return cmd, fmt.Errorf("setting list 不接受参数: %s", a)
		}
		return cmd, nil
	case "show", "remove", "enable", "disable":
		for i := 0; i < len(rest); i++ {
			a := rest[i]
			if a == "--manifest" {
				if i+1 >= len(rest) {
					return cmd, fmt.Errorf("--manifest 需要一个参数")
				}
				i++
				continue
			}
			if strings.HasPrefix(a, "--manifest=") {
				continue
			}
			if strings.HasPrefix(a, "-") {
				return cmd, fmt.Errorf("setting %s 不接受参数: %s", cmd.sub, a)
			}
			if cmd.name != "" {
				return cmd, fmt.Errorf("setting %s 只能指定一个名称", cmd.sub)
			}
			cmd.name = a
		}
		if cmd.name == "" {
			return cmd, fmt.Errorf("setting %s 需要 agent 名称", cmd.sub)
		}
		if err := rejectTargetName(cmd.name); err != nil {
			return cmd, err
		}
		return cmd, nil
	case "add":
		return parseSettingAddArgs(cmd, rest)
	case "sync":
		return parseSettingSyncArgs(cmd, rest)
	}
	return cmd, nil
}

func parseSettingSyncArgs(cmd Command, rest []string) (Command, error) {
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		if a == "--manifest" {
			if i+1 >= len(rest) {
				return cmd, fmt.Errorf("--manifest 需要一个参数")
			}
			i++
			continue
		}
		if strings.HasPrefix(a, "--manifest=") {
			continue
		}
		if strings.HasPrefix(a, "-") {
			flag := a
			value := ""
			hasValue := false
			if eq := strings.IndexByte(a, '='); eq >= 0 {
				flag = a[:eq]
				value = a[eq+1:]
				hasValue = true
			}
			switch flag {
			case "--repo", "--dir", "--ref":
			default:
				return cmd, fmt.Errorf("未知参数: %s", a)
			}
			if !hasValue {
				if i+1 >= len(rest) {
					return cmd, fmt.Errorf("%s 需要一个值", flag)
				}
				i++
				value = rest[i]
			}
			if value == "" {
				return cmd, fmt.Errorf("%s 不能为空", flag)
			}
			switch flag {
			case "--repo":
				cmd.syncRepo, cmd.setSyncRepo = value, true
			case "--dir":
				cmd.syncDir, cmd.setSyncDir = value, true
			case "--ref":
				cmd.syncRef, cmd.setSyncRef = value, true
			}
			continue
		}
		return cmd, fmt.Errorf("setting sync 不接受参数: %s", a)
	}
	return cmd, nil
}

func parseSettingAddArgs(cmd Command, rest []string) (Command, error) {
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		if a == "--manifest" {
			if i+1 >= len(rest) {
				return cmd, fmt.Errorf("--manifest 需要一个参数")
			}
			i++
			continue
		}
		if strings.HasPrefix(a, "--manifest=") {
			continue
		}
		if a == "--disabled" {
			cmd.disabled = true
			continue
		}
		if strings.HasPrefix(a, "--") {
			flag := a
			value := ""
			hasValue := false
			if eq := strings.IndexByte(a, '='); eq >= 0 {
				flag = a[:eq]
				value = a[eq+1:]
				hasValue = true
			}
			var target *string
			var provided *bool
			switch flag {
			case "--desc":
				target, provided = &cmd.desc, &cmd.setDesc
			case "--update":
				target, provided = &cmd.update, &cmd.setUpdate
			case "--check":
				target, provided = &cmd.check, &cmd.setCheck
			case "--uninstall":
				target, provided = &cmd.uninstall, &cmd.setUninstall
			case "--interrupt":
				target, provided = &cmd.interrupt, &cmd.setInterrupt
			case "--config-dir":
				target, provided = &cmd.configDir, &cmd.setConfigDir
			default:
				return cmd, fmt.Errorf("未知参数: %s", a)
			}
			if !hasValue {
				if i+1 >= len(rest) {
					return cmd, fmt.Errorf("%s 需要一个值", flag)
				}
				i++
				value = rest[i]
			}
			*target = value
			*provided = true
			cmd.setAnyField = true
			continue
		}
		if cmd.name != "" {
			return cmd, fmt.Errorf("setting add 只能指定一个名称")
		}
		cmd.name = a
	}
	if cmd.name == "" {
		return cmd, fmt.Errorf("setting add 需要 agent 名称")
	}
	if err := rejectTargetName(cmd.name); err != nil {
		return cmd, err
	}
	if !cmd.setAnyField {
		return cmd, fmt.Errorf("setting add 至少要给一个字段")
	}
	return cmd, nil
}

func rejectTargetName(name string) error {
	if name == "all" || name == "status" {
		return fmt.Errorf("setting 不能与 all、status 同时使用")
	}
	return nil
}

// Result reports the outcome of one setting invocation.
type Result struct {
	ExitCode   int
	Changed    bool
	ParseError bool
}

// Execute parses and runs one setting command, writing its output to
// stdout and stderr.
func Execute(args []string, stdout, stderr io.Writer) Result {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	cmd, err := ParseArgs(args)
	if err != nil {
		fmt.Fprintln(stderr, err)
		fmt.Fprintln(stderr, "运行 upagt setting --help 查看用法。")
		return Result{ExitCode: 2, ParseError: true}
	}
	if cmd.help {
		fmt.Fprint(stdout, UsageText())
		return Result{}
	}
	root := config.Root()
	switch cmd.sub {
	case "list":
		return Result{ExitCode: list(stdout, stderr, root)}
	case "show":
		return Result{ExitCode: show(stdout, stderr, root, cmd.name)}
	case "add":
		if err := add(root, cmd); err != nil {
			fmt.Fprintln(stderr, "setting add 失败:", err)
			return Result{ExitCode: 1}
		}
		return Result{Changed: true}
	case "remove":
		if err := remove(stdout, root, cmd.name); err != nil {
			if errors.Is(err, errUnknownAgent) {
				fmt.Fprintln(stderr, err)
				return Result{ExitCode: 2}
			}
			fmt.Fprintln(stderr, "setting remove 失败:", err)
			return Result{ExitCode: 1}
		}
		return Result{Changed: true}
	case "sync":
		if err := settingSync(stdout, root, cmd); err != nil {
			fmt.Fprintln(stderr, "setting sync 失败:", err)
			return Result{ExitCode: 1}
		}
		return Result{Changed: true}
	case "enable", "disable":
		if err := setEnabled(root, cmd.name, cmd.sub == "enable"); err != nil {
			if errors.Is(err, errUnknownAgent) {
				fmt.Fprintln(stderr, err)
				return Result{ExitCode: 2}
			}
			fmt.Fprintln(stderr, "setting "+cmd.sub+" 失败:", err)
			return Result{ExitCode: 1}
		}
		return Result{Changed: true}
	}
	return Result{ExitCode: 2}
}

func list(stdout, stderr io.Writer, root string) int {
	reg, err := agent.LoadRegistry(root)
	if err != nil {
		fmt.Fprintln(stderr, "读取配置失败:", err)
		return 1
	}
	fmt.Fprintf(stdout, "%-18s %-6s %-10s %-44s %s\n", "NAME", "开关", "来源", "配置文件", "覆盖字段")
	for _, item := range reg.Agents {
		state := "关闭"
		if item.Enabled {
			state = "开启"
		}
		over := "-"
		if fields := item.OverrideFields(); len(fields) > 0 {
			over = strings.Join(fields, ",")
		}
		fmt.Fprintf(stdout, "%-18s %-6s %-10s %-44s %s\n", item.Name, state, item.SourceLabel(), item.DisplayConfigPath(), over)
	}
	for _, name := range reg.MissingUpdate {
		fmt.Fprintf(stdout, "警告: 纯配置条目 %s 缺少 update,升级会失败\n", name)
	}
	MissingHints(stdout, reg)
	return 0
}

func MissingHints(w io.Writer, reg *agent.Registry) {
	if len(reg.MissingBuiltins) > 0 {
		fmt.Fprintf(w, "未列入总配置的内置条目: %s；用 upagt setting enable <name> 纳入\n", strings.Join(reg.MissingBuiltins, " "))
	}
	if len(reg.MissingConfig) > 0 {
		entries := make([]string, 0, len(reg.MissingConfig))
		for _, entry := range reg.MissingConfig {
			entries = append(entries, entry.String())
		}
		fmt.Fprintf(w, "未列入总配置的配置文件条目: %s；用 upagt setting enable <name> 纳入\n", strings.Join(entries, " "))
	}
}

func show(stdout, stderr io.Writer, root, name string) int {
	reg, err := agent.LoadRegistry(root)
	if err != nil {
		fmt.Fprintln(stderr, "读取配置失败:", err)
		return 1
	}
	item, ok := reg.Lookup(name)
	unlisted := false
	if !ok {
		if err := ValidateName(name); err != nil {
			fmt.Fprintf(stderr, "未知 agent: %s\n", name)
			return 2
		}
		if !Exists(config.CustomPath(root, name)) && !Exists(config.TplPath(root, name)) {
			fmt.Fprintf(stderr, "未知 agent: %s\n", name)
			return 2
		}
		resolved, err := agent.ResolveUnlisted(root, name)
		if err != nil {
			fmt.Fprintln(stderr, "读取配置失败:", err)
			return 1
		}
		item = resolved
		unlisted = true
	}
	state := "关闭"
	if item.Enabled {
		state = "开启"
	}
	fmt.Fprintf(stdout, "name: %s\n", item.Name)
	fmt.Fprintf(stdout, "enabled: %s\n", state)
	fmt.Fprintf(stdout, "source: %s\n", item.SourceLabel())
	fmt.Fprintf(stdout, "config_file: %s\n", item.DisplayConfigPath())
	printField(stdout, "desc", item.Agent.Desc, item.Sources["desc"])
	if item.File.Update != "" {
		printField(stdout, "update", item.File.Update, item.Sources["update"])
	} else if item.Builtin {
		printField(stdout, "update", "内置升级逻辑", item.Sources["update"])
	} else {
		printField(stdout, "update", "-", item.Sources["update"])
	}
	if item.File.Check != "" {
		printField(stdout, "check", item.File.Check, item.Sources["check"])
	} else if item.Builtin {
		printField(stdout, "check", "内置版本查询", item.Sources["check"])
	} else {
		printField(stdout, "check", "-", item.Sources["check"])
	}
	printField(stdout, "uninstall", dashIfEmpty(item.Agent.Uninstall), item.Sources["uninstall"])
	printField(stdout, "interrupt", dashIfEmpty(item.Agent.Interrupt), item.Sources["interrupt"])
	printField(stdout, "config_dir", dashIfEmpty(item.Agent.ConfigDir), item.Sources["config_dir"])
	printField(stdout, "note", dashIfEmpty(item.File.Note), item.Sources["note"])
	if unlisted {
		fmt.Fprintf(stdout, "该条目未列入总配置，用 upagt setting enable %s 纳入\n", name)
	}
	for _, name := range reg.MissingUpdate {
		fmt.Fprintf(stdout, "警告: 纯配置条目 %s 缺少 update,升级会失败\n", name)
	}
	return 0
}

func printField(w io.Writer, name, value, source string) {
	if source == "" {
		source = "-"
	}
	fmt.Fprintf(w, "%s: %s [%s]\n", name, value, source)
}

func dashIfEmpty(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func ValidateName(name string) error {
	if name == "" {
		return errors.New("缺少 agent 名称")
	}
	if name == "." || name == ".." || strings.ContainsAny(name, "/\\") || strings.Contains(name, string(os.PathSeparator)) {
		return fmt.Errorf("非法 agent 名称: %s", name)
	}
	return nil
}

func SettingsForWrite(root string) (*config.Settings, error) {
	s, exists, err := config.LoadSettings(root)
	if err != nil {
		return nil, err
	}
	if !exists {
		return config.NewSettings(agent.UnionNames(root)), nil
	}
	if s.Agents == nil {
		s.Agents = map[string]config.SettingsEntry{}
	}
	return s, nil
}

func add(root string, cmd Command) error {
	if err := ValidateName(cmd.name); err != nil {
		return err
	}
	s, err := SettingsForWrite(root)
	if err != nil {
		return err
	}
	customPath := config.CustomPath(root, cmd.name)
	original, readErr := os.ReadFile(customPath)
	existed := readErr == nil
	var af config.AgentFile
	if existed {
		af, err = config.ParseAgentFile(original, customPath, cmd.name)
		if err != nil {
			return err
		}
	} else if !errors.Is(readErr, os.ErrNotExist) {
		return fmt.Errorf("读取 %s 失败: %w", customPath, readErr)
	}
	af.Name = cmd.name
	if cmd.setDesc {
		af.Desc = cmd.desc
	}
	if cmd.setUpdate {
		af.Update = cmd.update
	}
	if cmd.setCheck {
		af.Check = cmd.check
	}
	if cmd.setUninstall {
		af.Uninstall = cmd.uninstall
	}
	if cmd.setInterrupt {
		af.Interrupt = cmd.interrupt
	}
	if cmd.setConfigDir {
		af.ConfigDir = cmd.configDir
	}
	if _, builtin := agent.Builtin(cmd.name); !builtin && strings.TrimSpace(af.Update) == "" {
		tplUpdate, err := templateUpdate(root, cmd.name)
		if err != nil {
			return err
		}
		if strings.TrimSpace(tplUpdate) == "" {
			return fmt.Errorf("纯配置条目 %s 必须提供 update", cmd.name)
		}
	}
	if s.Agents == nil {
		s.Agents = map[string]config.SettingsEntry{}
	}
	entry, ok := s.Agents[cmd.name]
	if !ok {
		entry = config.SettingsEntry{Enabled: true}
	}
	if cmd.disabled {
		entry.Enabled = false
	}
	s.Agents[cmd.name] = entry
	_, dirErr := os.Stat(config.CustomsDir(root))
	dirExisted := !errors.Is(dirErr, os.ErrNotExist)
	if err := config.WriteAgentFile(customPath, af); err != nil {
		return err
	}
	if err := config.WriteSettings(root, s); err != nil {
		var restoreErr error
		if existed {
			restoreErr = config.AtomicWrite(customPath, original)
		} else {
			restoreErr = os.Remove(customPath)
			if restoreErr == nil && !dirExisted {
				_ = os.Remove(config.CustomsDir(root))
			}
		}
		if restoreErr != nil {
			return fmt.Errorf("写入总配置失败: %v; 恢复 %s 失败: %w", err, customPath, restoreErr)
		}
		return err
	}
	return nil
}

func templateUpdate(root, name string) (string, error) {
	tplPath := config.TplPath(root, name)
	if !Exists(tplPath) {
		return "", nil
	}
	file, err := config.ReadAgentFile(tplPath, name)
	if err != nil {
		return "", err
	}
	return file.Update, nil
}

func remove(stdout io.Writer, root, name string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	s, err := SettingsForWrite(root)
	if err != nil {
		return err
	}
	customPath := config.CustomPath(root, name)
	_, builtin := agent.Builtin(name)
	tplPath := config.TplPath(root, name)
	tplExists := Exists(tplPath)
	if !builtin && !tplExists && !Exists(customPath) {
		if _, ok := s.Agents[name]; !ok {
			return fmt.Errorf("%w: %s", errUnknownAgent, name)
		}
	}
	if err := os.Remove(customPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("删除 %s 失败: %w", customPath, err)
	}
	if !builtin && !tplExists {
		delete(s.Agents, name)
		if err := config.WriteSettings(root, s); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "已从总配置删除条目 %s\n", name)
		return nil
	}
	if tplExists {
		fmt.Fprintf(stdout, "条目 %s 回落到模板 %s\n", name, tplPath)
	} else {
		fmt.Fprintf(stdout, "条目 %s 回落到内置\n", name)
	}
	return nil
}

func setEnabled(root, name string, enabled bool) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	s, err := SettingsForWrite(root)
	if err != nil {
		return err
	}
	entry, ok := s.Agents[name]
	if !ok {
		_, builtin := agent.Builtin(name)
		if !builtin && !Exists(config.CustomPath(root, name)) && !Exists(config.TplPath(root, name)) {
			return fmt.Errorf("%w: %s", errUnknownAgent, name)
		}
		entry = config.SettingsEntry{Enabled: enabled}
		s.Agents[name] = entry
		return config.WriteSettings(root, s)
	}
	entry.Enabled = enabled
	s.Agents[name] = entry
	return config.WriteSettings(root, s)
}
