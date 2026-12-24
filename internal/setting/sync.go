package setting

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/fengzhi09/upagt/internal/agent"
	"github.com/fengzhi09/upagt/internal/config"
)

const (
	defaultTplsRepo = "https://github.com/fengzhi09/upagt.git"
	defaultTplsDir  = "tpls"
	defaultTplsRef  = "main"
)

// Default sync source, exported for the command line compatibility layer.
const (
	DefaultTplsRepo = defaultTplsRepo
	DefaultTplsDir  = defaultTplsDir
	DefaultTplsRef  = defaultTplsRef
)

type syncFile struct {
	name     string
	fileName string
	data     []byte
	file     config.AgentFile
}

func settingSync(stdout io.Writer, root string, cmd Command) error {
	settings, settingsExists, err := config.LoadSettings(root)
	if err != nil {
		return err
	}
	repo, dir, ref := defaultTplsRepo, defaultTplsDir, defaultTplsRef
	repoDefault, dirDefault, refDefault := true, true, true
	if settingsExists && settings.TplsSource != nil {
		if settings.TplsSource.Repo != "" {
			repo, repoDefault = settings.TplsSource.Repo, false
		}
		if settings.TplsSource.Dir != "" {
			dir, dirDefault = settings.TplsSource.Dir, false
		}
		if settings.TplsSource.Ref != "" {
			ref, refDefault = settings.TplsSource.Ref, false
		}
	}
	if cmd.setSyncRepo {
		repo, repoDefault = cmd.syncRepo, false
	}
	if cmd.setSyncDir {
		dir, dirDefault = cmd.syncDir, false
	}
	if cmd.setSyncRef {
		ref, refDefault = cmd.syncRef, false
	}
	usesDefaultSource := repoDefault || dirDefault || refDefault
	if filepath.IsAbs(dir) {
		return fmt.Errorf("源目录 %s 必须是仓库内的相对路径", dir)
	}
	cleanDir := filepath.Clean(filepath.FromSlash(dir))
	if cleanDir == "." || cleanDir == ".." || strings.HasPrefix(cleanDir, ".."+string(filepath.Separator)) {
		return fmt.Errorf("源目录 %s 不能指向仓库外", dir)
	}

	gitPath, err := exec.LookPath("git")
	if err != nil {
		return fmt.Errorf("未找到 git，请先安装 git 后再运行 setting sync: %w", err)
	}

	tmp, err := os.MkdirTemp("", "upagt-sync-")
	if err != nil {
		return fmt.Errorf("创建临时目录失败: %w", err)
	}
	defer os.RemoveAll(tmp)
	cloneDir := filepath.Join(tmp, "repo")
	if out, err := runGit(gitPath, "clone", "--depth", "1", "--single-branch", "--branch", ref, repo, cloneDir); err != nil {
		return fmt.Errorf("git clone 失败: %v%s", err, gitOutputSuffix(out))
	}
	hashOut, err := runGit(gitPath, "-C", cloneDir, "rev-parse", "--short", "HEAD")
	if err != nil {
		return fmt.Errorf("读取 commit 失败: %v%s", err, gitOutputSuffix(hashOut))
	}
	commit := strings.TrimSpace(hashOut)

	srcDir := filepath.Join(cloneDir, filepath.FromSlash(dir))
	info, err := os.Stat(srcDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("源仓库中没有目录 %s", dir)
		}
		return fmt.Errorf("读取源目录 %s 失败: %w", dir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("源路径 %s 不是目录", dir)
	}
	files, skipped, err := readSyncFiles(srcDir, dir)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(root, 0o755); err != nil {
		return fmt.Errorf("创建配置目录 %s 失败: %w", root, err)
	}
	stage, err := os.MkdirTemp(root, ".upagt-sync-stage-")
	if err != nil {
		return fmt.Errorf("创建暂存目录失败: %w", err)
	}
	defer os.RemoveAll(stage)
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(stage, f.fileName), f.data, 0o644); err != nil {
			return fmt.Errorf("写入暂存文件 %s 失败: %w", f.fileName, err)
		}
	}

	tplsDir := config.TplsDir(root)
	oldFiles, err := readOldTpls(tplsDir)
	if err != nil {
		return err
	}
	added, updated, deleted := diffSyncFiles(oldFiles, files)
	if err := replaceTplsDir(tplsDir, stage); err != nil {
		return err
	}

	var addedNames []string
	createdSettings := false
	if !settingsExists {
		settings = config.NewSettings(agent.UnionNames(root))
		settings.TplsSource = &config.TplsSource{Repo: repo, Dir: dir, Ref: ref}
		if err := config.WriteSettings(root, settings); err != nil {
			return fmt.Errorf("同步已完成，但写回总配置失败: %w", err)
		}
		createdSettings = true
	} else {
		if settings.Agents == nil {
			settings.Agents = map[string]config.SettingsEntry{}
		}
		for _, f := range files {
			if _, ok := settings.Agents[f.name]; !ok {
				settings.Agents[f.name] = config.SettingsEntry{Enabled: true}
				addedNames = append(addedNames, f.name)
			}
		}
		sort.Strings(addedNames)
		settings.TplsSource = &config.TplsSource{Repo: repo, Dir: dir, Ref: ref}
		if err := config.WriteSettings(root, settings); err != nil {
			return fmt.Errorf("同步已完成，但写回总配置失败: %w", err)
		}
	}

	fmt.Fprintf(stdout, "repo: %s\n", repo)
	fmt.Fprintf(stdout, "dir: %s\n", dir)
	fmt.Fprintf(stdout, "ref: %s\n", ref)
	fmt.Fprintf(stdout, "commit: %s\n", commit)
	fmt.Fprintf(stdout, "新增: %s\n", namesOrNone(added))
	fmt.Fprintf(stdout, "更新: %s\n", namesOrNone(updated))
	fmt.Fprintf(stdout, "删除: %s\n", namesOrNone(deleted))
	fmt.Fprintf(stdout, "跳过: %s\n", namesOrNone(skipped))
	changed := map[string]bool{}
	for _, n := range added {
		changed[strings.TrimSuffix(n, ".json")] = true
	}
	for _, n := range updated {
		changed[strings.TrimSuffix(n, ".json")] = true
	}
	for _, f := range files {
		if !changed[f.name] {
			continue
		}
		fmt.Fprintf(stdout, "文件 %s:\n", f.fileName)
		printed := false
		fields := []struct {
			key   string
			value string
		}{
			{"update", f.file.Update},
			{"check", f.file.Check},
			{"uninstall", f.file.Uninstall},
			{"interrupt", f.file.Interrupt},
		}
		for _, field := range fields {
			if field.value == "" {
				continue
			}
			fmt.Fprintf(stdout, "  %s: %s\n", field.key, field.value)
			printed = true
		}
		if !printed {
			fmt.Fprintf(stdout, "  (无执行字段)\n")
		}
	}
	if createdSettings {
		fmt.Fprintf(stdout, "总配置不存在，已新建: %s\n", config.SettingsPath(root))
	}
	if len(addedNames) > 0 {
		fmt.Fprintf(stdout, "总配置新增条目: %s\n", strings.Join(addedNames, " "))
	}
	if usesDefaultSource {
		fmt.Fprintf(stdout, "来源: 默认仓库 %s（可用 --repo 或 tpls_source 改）\n", repo)
	}
	fmt.Fprintln(stdout, "提醒: tpls 里的命令会在升级和卸载时执行，请确认来源可信。")
	return nil
}

func runGit(gitPath string, args ...string) (string, error) {
	c := exec.Command(gitPath, args...)
	c.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var buf bytes.Buffer
	c.Stdout = &buf
	c.Stderr = &buf
	err := c.Run()
	return buf.String(), err
}

func gitOutputSuffix(out string) string {
	out = strings.TrimSpace(out)
	if out == "" {
		return ""
	}
	return ": " + out
}

func readSyncFiles(srcDir, dir string) ([]syncFile, []string, error) {
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return nil, nil, fmt.Errorf("读取源目录 %s 失败: %w", dir, err)
	}
	var files []syncFile
	var skipped []string
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".json") {
			skipped = append(skipped, name)
			continue
		}
		if e.Type()&os.ModeSymlink != 0 {
			skipped = append(skipped, name)
			continue
		}
		info, err := e.Info()
		if err != nil {
			return nil, nil, fmt.Errorf("读取 %s 失败: %w", name, err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			skipped = append(skipped, name)
			continue
		}
		base := strings.TrimSuffix(name, ".json")
		if base == "" || base == "." || base == ".." || strings.ContainsAny(base, "/\\") {
			return nil, nil, fmt.Errorf("非法模板文件名: %s", name)
		}
		data, err := os.ReadFile(filepath.Join(srcDir, name))
		if err != nil {
			return nil, nil, fmt.Errorf("读取源文件 %s 失败: %w", name, err)
		}
		af, err := config.ParseAgentFile(data, filepath.Join(dir, name), base)
		if err != nil {
			return nil, nil, fmt.Errorf("校验 %s 失败: %w", name, err)
		}
		files = append(files, syncFile{name: base, fileName: name, data: data, file: af})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].name < files[j].name })
	sort.Strings(skipped)
	return files, skipped, nil
}

func readOldTpls(dir string) (map[string][]byte, error) {
	out := map[string][]byte{}
	info, err := os.Stat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return out, nil
		}
		return nil, fmt.Errorf("读取旧模板目录 %s 失败: %w", dir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("tpls 路径 %s 不是目录，请先移走该文件", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("读取旧模板目录 %s 失败: %w", dir, err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		if e.Type()&os.ModeSymlink != 0 {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, fmt.Errorf("读取旧模板 %s 失败: %w", e.Name(), err)
		}
		out[strings.TrimSuffix(e.Name(), ".json")] = data
	}
	return out, nil
}

func diffSyncFiles(oldFiles map[string][]byte, files []syncFile) (added, updated, deleted []string) {
	newNames := map[string]bool{}
	for _, f := range files {
		newNames[f.name] = true
		old, ok := oldFiles[f.name]
		switch {
		case !ok:
			added = append(added, f.fileName)
		case !bytes.Equal(old, f.data):
			updated = append(updated, f.fileName)
		}
	}
	for name := range oldFiles {
		if !newNames[name] {
			deleted = append(deleted, name+".json")
		}
	}
	sort.Strings(added)
	sort.Strings(updated)
	sort.Strings(deleted)
	return added, updated, deleted
}

func namesOrNone(names []string) string {
	if len(names) == 0 {
		return "无"
	}
	return strings.Join(names, " ")
}

func replaceTplsDir(tplsDir, stage string) error {
	oldDir := tplsDir + ".old"
	if _, err := os.Lstat(tplsDir); err == nil {
		if err := os.RemoveAll(oldDir); err != nil {
			return fmt.Errorf("清理 %s 失败: %w", oldDir, err)
		}
		if err := os.Rename(tplsDir, oldDir); err != nil {
			return fmt.Errorf("暂存旧 tpls 失败: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("检查 %s 失败: %w", tplsDir, err)
	}
	if err := os.Rename(stage, tplsDir); err != nil {
		_ = os.Rename(oldDir, tplsDir)
		return fmt.Errorf("切换 tpls 失败: %w", err)
	}
	if err := os.RemoveAll(oldDir); err != nil {
		return fmt.Errorf("清理旧模板目录 %s 失败: %w", oldDir, err)
	}
	return nil
}
