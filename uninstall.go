package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/fengzhi09/upagt/internal/agent"
	"github.com/fengzhi09/upagt/internal/config"
)

const maxBackupFileSize = 1 << 20

var excludedBackupDirs = map[string]bool{
	"sessions": true, "cache": true, "Cache": true, "Code Cache": true,
	"GPUCache": true, "GPUPersistentCache": true, "Shared Dictionary": true,
	"logs": true, "log": true, "attachments": true, "plugins": true,
	"releases": true, "install": true, "node_modules": true, ".git": true,
	".tmp": true, "tmp": true, "Partitions": true, "speech-models": true,
	"observability": true, "background-tasks": true, "browser": true,
	"artifacts": true, "workspace": true, "db": true, "database": true,
	"search-index": true, "server": true, "bin": true, "skills": true,
	"gsd-core": true,
}

var excludedBackupExts = map[string]bool{
	".sqlite": true, ".db": true, ".log": true, ".wal": true, ".shm": true,
}

// backupFileMode 是备份包文件及包内条目的统一权限，不保留原文件权限，避免凭据被同机其他用户读取。
const backupFileMode os.FileMode = 0o600

// excludedCredentialBackupNames 按 basename 精确排除的凭据文件名（忽略大小写）。
// 只对这些规则命中的普通文件生效，用于避免 auth/token/credentials 类文件进入备份包。
var excludedCredentialBackupNames = map[string]bool{
	".credentials.json": true, ".credentials.yaml": true, ".credentials.yml": true,
	"credentials.json": true, "credentials.yaml": true, "credentials.yml": true,
	"auth.json": true, "server.token": true,
}

// excludedCredentialBackupExts 按 basename 扩展名排除的凭据文件（忽略大小写）。
var excludedCredentialBackupExts = map[string]bool{
	".key": true, ".token": true, ".env": true, ".pem": true, ".p12": true, ".pfx": true,
}

// excludedCredentialBackupSubstrings 是 basename 包含即排除的凭据关键字（忽略大小写）。
// 不使用 config/settings 等通用词，通用配置文件仍是备份主体。
var excludedCredentialBackupSubstrings = []string{
	"secret", "credential", "password", "passwd", "token",
}

// credentialBackupExcluded 判断普通文件是否因文件名看起来像凭据而被排除。
// 仅按 basename 匹配，忽略大小写；不检查文件内容。
func credentialBackupExcluded(rel string) bool {
	base := strings.ToLower(filepath.Base(rel))
	if excludedCredentialBackupNames[base] || excludedCredentialBackupExts[filepath.Ext(base)] {
		return true
	}
	for _, s := range excludedCredentialBackupSubstrings {
		if strings.Contains(base, s) {
			return true
		}
	}
	return false
}

type uninstallOptions struct {
	names    []string
	noBackup bool
	dryRun   bool
	force    bool
	help     bool
}

func uninstallUsageText() string {
	return `upagt uninstall — 卸载 agent,可先备份配置并关闭总配置中的开关

用法:
  upagt uninstall [--no-backup] [--dry-run] [--force] <name> [<name>...]
  upagt uninstall --help

说明:
  默认把 config_dir 打包到 UPAGT_HOME/backups/<name>-<时间戳>.tar.gz,不删除配置。
  压缩包文件与包内每个条目的权限都是 0600,不保留原文件权限。
  文件名看起来像凭据的普通文件不进包,按 basename 忽略大小写匹配三类规则:
  精确名(如 auth.json、credentials.json、.credentials.yaml、server.token)、
  扩展名(.key/.token/.env/.pem/.p12/.pfx)、basename 含 secret/credential/password/passwd/token;
  config.toml、config.yaml、config.json、settings.json 等通用配置照常进包。
  备份完成与 --dry-run 的输出会列出被排除的凭据文件名,不打印内容。
  恢复时凭据文件需要自己单独留存。
  卸载前先运行 --dry-run 查看被排除的凭据文件列表,并自行复制留存这些文件。
  进程检测复用升级的进程匹配逻辑,不终止任何进程;--force 跳过检测与中断模板。
  卸载成功后把总配置中的该条目置为关闭;卸载失败不改 enable。
  --no-backup 与 --dry-run 同时使用时以 --no-backup 为准,不打印备份计划。
  不支持 all。
`
}

func parseUninstallArgs(args []string, dryRun, force bool) (uninstallOptions, error) {
	o := uninstallOptions{dryRun: dryRun, force: force}
	for _, a := range args {
		switch a {
		case "-h", "--help":
			o.help = true
		case "--no-backup":
			o.noBackup = true
		case "--dry-run":
			o.dryRun = true
		case "--force":
			o.force = true
		default:
			if strings.HasPrefix(a, "-") {
				return o, fmt.Errorf("未知参数: %s", a)
			}
			o.names = append(o.names, a)
		}
	}
	if o.help {
		return o, nil
	}
	if len(o.names) == 0 {
		return o, fmt.Errorf("uninstall 需要至少一个 agent 名称")
	}
	for _, n := range o.names {
		if n == "all" {
			return o, fmt.Errorf("uninstall 不支持 all,请指定具体 agent 名称")
		}
		if err := validateAgentName(n); err != nil {
			return o, err
		}
	}
	return o, nil
}

func runUninstall(args []string, dryRun, force bool) int {
	u, err := parseUninstallArgs(args, dryRun, force)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		fmt.Fprintln(os.Stderr, "运行 upagt uninstall --help 查看用法。")
		return 2
	}
	if u.help {
		fmt.Print(uninstallUsageText())
		return 0
	}
	root := config.Root()
	reg, err := agent.LoadRegistry(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "读取配置失败:", err)
		return 1
	}
	agents := make([]agent.Agent, 0, len(u.names))
	for _, name := range u.names {
		item, ok := reg.Lookup(name)
		if !ok {
			if !fileExists(config.CustomPath(root, name)) && !fileExists(config.TplPath(root, name)) {
				unknown(name)
				return 2
			}
			resolved, rerr := agent.ResolveUnlisted(root, name)
			if rerr != nil {
				fmt.Fprintln(os.Stderr, "读取配置失败:", rerr)
				return 1
			}
			item = resolved
		}
		agents = append(agents, item.Agent)
	}
	opts := agent.Opts{In: os.Stdin, Out: os.Stdout, DryRun: u.dryRun, Force: u.force}
	ctx := context.Background()
	failed := 0
	for _, a := range agents {
		fmt.Printf("\n=== 卸载 %s ===\n", a.Name)
		if err := uninstallOne(ctx, root, a, opts, u.noBackup); err != nil {
			fmt.Printf("✗ %s 卸载失败: %v\n", a.Name, err)
			failed++
			continue
		}
		if u.dryRun {
			fmt.Printf("· %s 演练结束,未执行任何卸载命令\n", a.Name)
			continue
		}
		fmt.Printf("✓ %s 卸载完成\n", a.Name)
	}
	succeeded := len(agents) - failed
	label := "卸载完成"
	if u.dryRun {
		label = "演练结束"
	}
	fmt.Printf("\n%s:成功 %d 个,失败 %d 个\n", label, succeeded, failed)
	if failed > 0 {
		return 1
	}
	return 0
}

func uninstallOne(ctx context.Context, root string, a agent.Agent, opts agent.Opts, noBackup bool) error {
	out := opts.Out
	if strings.TrimSpace(a.Uninstall) == "" {
		return fmt.Errorf("%s 未配置 uninstall 命令；补法: upagt setting add %s --uninstall '<命令>'", a.Name, a.Name)
	}
	fmt.Fprintf(out, "卸载命令: %s\n", a.Uninstall)
	if opts.Force {
		fmt.Fprintln(out, "警告: 已启用 --force,跳过进程检测与中断模板,不终止任何进程")
	} else {
		procs := agent.UninstallRunningProcesses(a)
		if len(procs) > 0 {
			if a.Interrupt != "" {
				if err := agent.RunInterruptTemplate(ctx, a, opts); err != nil {
					return fmt.Errorf("中断模板失败: %w", err)
				}
				procs = agent.UninstallRunningProcesses(a)
			}
			if len(procs) > 0 {
				fmt.Fprintf(out, "中止 %s:仍有运行中的进程,未终止任何进程:\n", a.Name)
				for _, p := range procs {
					fmt.Fprintf(out, "  %d %s\n", p.PID, p.Args)
				}
				return fmt.Errorf("%s 仍在运行,已中止,未终止任何进程", a.Name)
			}
		}
	}
	backupPath := ""
	if !noBackup {
		p, err := backupBeforeUninstallWithPath(root, a, opts)
		if err != nil {
			return err
		}
		backupPath = p
	}
	retainOnFailure := func(err error) error {
		if backupPath != "" {
			var size int64
			if info, statErr := os.Stat(backupPath); statErr == nil {
				size = info.Size()
			}
			fmt.Fprintf(out, "已保留备份: %s（%d 字节）\n", backupPath, size)
		}
		return err
	}
	if err := agent.RunShellScript(ctx, opts, a.Uninstall); err != nil {
		return retainOnFailure(fmt.Errorf("卸载命令失败: %w", err))
	}
	if opts.DryRun {
		return nil
	}
	s, err := settingsForWrite(root)
	if err != nil {
		return retainOnFailure(err)
	}
	entry := s.Agents[a.Name]
	entry.Enabled = false
	s.Agents[a.Name] = entry
	if err := config.WriteSettings(root, s); err != nil {
		return retainOnFailure(err)
	}
	fmt.Fprintf(out, "已关闭 %s:all 不会再安装它；用 upagt setting enable %s 恢复\n", a.Name, a.Name)
	return nil
}

type skippedBackupFile struct {
	path string
	size int64
}

func backupBeforeUninstall(root string, a agent.Agent, opts agent.Opts) error {
	_, err := backupBeforeUninstallWithPath(root, a, opts)
	return err
}

func backupBeforeUninstallWithPath(root string, a agent.Agent, opts agent.Opts) (string, error) {
	out := opts.Out
	if strings.TrimSpace(a.ConfigDir) == "" {
		fmt.Fprintln(out, "跳过备份: 未配置 config_dir")
		return "", nil
	}
	src := config.ResolvePath(root, a.ConfigDir)
	info, err := os.Stat(src)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(out, "跳过备份: 配置目录不存在: %s\n", src)
			return "", nil
		}
		return "", fmt.Errorf("读取配置目录 %s 失败: %w", src, err)
	}
	if !info.IsDir() {
		fmt.Fprintf(out, "跳过备份: 配置路径不是目录: %s\n", src)
		return "", nil
	}
	if linfo, lerr := os.Lstat(src); lerr == nil && linfo.Mode()&os.ModeSymlink != 0 {
		resolved, rerr := filepath.EvalSymlinks(src)
		if rerr != nil {
			return "", fmt.Errorf("解析配置目录符号链接 %s 失败: %w", src, rerr)
		}
		fmt.Fprintf(out, "配置目录是符号链接，已解析为 %s\n", resolved)
		src = resolved
	}
	target := filepath.Join(root, "backups", fmt.Sprintf("%s-%s.tar.gz", a.Name, time.Now().Format("20060102-150405")))
	if abs, err := filepath.Abs(target); err == nil {
		target = abs
	}
	if opts.DryRun {
		return "", planBackup(src, target, out)
	}
	return createBackupWithPath(src, target, out)
}

func backupExcluded(rel string) bool {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for _, p := range parts[:len(parts)-1] {
		if excludedBackupDirs[p] {
			return true
		}
	}
	return false
}

func planBackup(src, target string, out io.Writer) error {
	packed, skipped, credentialSkipped, total, largest, credentialFiles, err := walkBackupFiles(src, func(rel string, info os.FileInfo, path string) error {
		_ = rel
		_ = info
		_ = path
		return nil
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "备份计划: 将打包 %d 个文件 -> %s (config_dir 总大小 %d 字节,跳过 %d 个,跳过凭据文件数 %d)\n", packed, target, total, skipped, credentialSkipped)
	printCredentialFiles(out, credentialFiles)
	if packed == 0 {
		printNoPackable(out, largest)
	}
	return nil
}

func printCredentialFiles(out io.Writer, files []string) {
	if len(files) == 0 {
		return
	}
	fmt.Fprintln(out, "  跳过的凭据文件:")
	for _, f := range files {
		fmt.Fprintf(out, "    %s\n", f)
	}
}

type backupEntry struct {
	rel  string
	path string
	info os.FileInfo
}

func printNoPackable(out io.Writer, largest []skippedBackupFile) {
	fmt.Fprintln(out, "没有可打包的文件（全部被排除或超过 1 MiB）")
	if len(largest) == 0 {
		return
	}
	fmt.Fprintln(out, "  最大的跳过文件:")
	for _, s := range largest {
		fmt.Fprintf(out, "    %s (%d 字节)\n", filepath.ToSlash(s.path), s.size)
	}
}

func openExclusiveBackup(target string) (*os.File, string, error) {
	base := target
	ext := ""
	if strings.HasSuffix(target, ".tar.gz") {
		base = strings.TrimSuffix(target, ".tar.gz")
		ext = ".tar.gz"
	}
	for seq := 1; ; seq++ {
		name := base + ext
		if seq > 1 {
			name = fmt.Sprintf("%s-%d%s", base, seq, ext)
		}
		f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, backupFileMode)
		if err == nil {
			return f, name, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, "", err
		}
	}
}

func createBackup(src, target string, out io.Writer) error {
	_, err := createBackupWithPath(src, target, out)
	return err
}

func createBackupWithPath(src, target string, out io.Writer) (string, error) {
	var entries []backupEntry
	packed, skipped, credentialSkipped, total, largest, credentialFiles, err := walkBackupFiles(src, func(rel string, info os.FileInfo, path string) error {
		entries = append(entries, backupEntry{rel: rel, path: path, info: info})
		return nil
	})
	if err != nil {
		return "", err
	}
	if packed == 0 {
		fmt.Fprintf(out, "  跳过凭据文件数: %d\n", credentialSkipped)
		printCredentialFiles(out, credentialFiles)
		printNoPackable(out, largest)
		return "", nil
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", fmt.Errorf("创建备份目录失败: %w", err)
	}
	f, targetPath, err := openExclusiveBackup(target)
	if err != nil {
		return "", fmt.Errorf("创建备份包失败: %w", err)
	}
	fail := func(cause error) (string, error) {
		f.Close()
		os.Remove(targetPath)
		return "", cause
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		if err := writeBackupEntry(tw, e); err != nil {
			return fail(err)
		}
	}
	if err := tw.Close(); err != nil {
		return fail(err)
	}
	if err := gz.Close(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		os.Remove(targetPath)
		return "", err
	}
	stat, err := os.Stat(targetPath)
	if err != nil {
		os.Remove(targetPath)
		return "", err
	}
	fmt.Fprintf(out, "备份完成: %s\n", targetPath)
	fmt.Fprintf(out, "  打包文件数: %d\n", packed)
	fmt.Fprintf(out, "  压缩包字节数: %d\n", stat.Size())
	fmt.Fprintf(out, "  config_dir 总大小: %d 字节\n", total)
	fmt.Fprintf(out, "  跳过文件数: %d\n", skipped)
	fmt.Fprintf(out, "  跳过凭据文件数: %d\n", credentialSkipped)
	printCredentialFiles(out, credentialFiles)
	if len(largest) > 0 {
		fmt.Fprintln(out, "  最大的跳过文件:")
		for _, s := range largest {
			fmt.Fprintf(out, "    %s (%d 字节)\n", filepath.ToSlash(s.path), s.size)
		}
	}
	return targetPath, nil
}

func writeBackupEntry(tw *tar.Writer, e backupEntry) error {
	srcFile, err := os.Open(e.path)
	if err != nil {
		return fmt.Errorf("读取 %s 失败: %w", e.path, err)
	}
	defer srcFile.Close()
	hdr := &tar.Header{
		Name:     filepath.ToSlash(e.rel),
		Mode:     int64(backupFileMode),
		Size:     e.info.Size(),
		ModTime:  e.info.ModTime(),
		Typeflag: tar.TypeReg,
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	if _, err := io.Copy(tw, srcFile); err != nil {
		return fmt.Errorf("写入备份 %s 失败: %w", e.path, err)
	}
	return nil
}

func walkBackupFiles(src string, accept func(rel string, info os.FileInfo, path string) error) (packed, skipped, credentialSkipped int, total int64, largest []skippedBackupFile, credentialFiles []string, err error) {
	var skippedList []skippedBackupFile
	skip := func(rel string, size int64) {
		skipped++
		skippedList = append(skippedList, skippedBackupFile{path: rel, size: size})
	}
	err = filepath.WalkDir(src, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, rerr := filepath.Rel(src, path)
		if rerr != nil {
			return rerr
		}
		if rel == "." {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			info, ierr := d.Info()
			var size int64
			if ierr == nil {
				size = info.Size()
			}
			skip(rel, size)
			return nil
		}
		if d.IsDir() {
			if excludedBackupDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		if !info.Mode().IsRegular() {
			skip(rel, info.Size())
			return nil
		}
		total += info.Size()
		if credentialBackupExcluded(rel) {
			credentialSkipped++
			credentialFiles = append(credentialFiles, filepath.ToSlash(rel))
			skipped++
			return nil
		}
		if backupExcluded(rel) || excludedBackupExts[strings.ToLower(filepath.Ext(rel))] || info.Size() > maxBackupFileSize {
			skip(rel, info.Size())
			return nil
		}
		if err := accept(rel, info, path); err != nil {
			return err
		}
		packed++
		return nil
	})
	if err != nil {
		return 0, 0, 0, 0, nil, nil, err
	}
	sort.Strings(credentialFiles)
	sort.Slice(skippedList, func(i, j int) bool {
		if skippedList[i].size != skippedList[j].size {
			return skippedList[i].size > skippedList[j].size
		}
		return skippedList[i].path < skippedList[j].path
	})
	if len(skippedList) > 3 {
		skippedList = skippedList[:3]
	}
	return packed, skipped, credentialSkipped, total, skippedList, credentialFiles, nil
}
