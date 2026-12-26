# upagt 设计文档

## 目标

一个 Go 写的命令行工具 `upagt`,用来查看并升级本机的 AI Agent CLI 与官方桌面版。

- `upagt` 不带参数进入交互界面,用空格勾选要升级的 agent,界面上能看到当前版本和最新版本。
- `upagt all`、`upagt codex`、`upagt kimi codex`、`upagt orca --gh-proxy`、`upagt --help`。
- 最新版本号与平台支持范围从远程 JSON 拉取。
- 支持 Linux、macOS、Windows 的 x86_64 与 arm64;某个 agent 不支持当前平台时返回"不支持"。
- 用 `curl install.sh | sh` 安装,代码与清单同时开源在 GitHub 和 Gitee。

## 硬约束

- 项目目录 `/home/acer09/文档/upagt`,模块名 `github.com/fengzhi09/upagt`。
- Go 工具链在 `/home/acer09/.local/bin/go`(1.27.5),执行前把该目录加入 PATH。
- 依赖只用标准库加两个固定模块,不得新增第三方库:
  - `charm.land/bubbletea/v2 v2.2.0`
  - `charm.land/bubbles/v2 v2.2.2`
- 不读写 `/home/acer09/.minimax`。
- 本机不 sudo、不写 `/etc/apt` 与 `/usr/share/keyrings`;apt 源的写入、key 指纹校验与 pool deb 安装只由单元测试和 `--dry-run` 覆盖。
- 本机验证只用 `--dry-run`、`status`、`--help`、单元测试和交叉编译,不执行真实升级。要验证真实模式的交互接管与升级后校验时,只在 `/tmp` 副本里把注册表 `All` 收窄成假 agent 再跑,绝不碰本机真实 agent。

## 目录结构

```
upagt/
  main.go                 入口、参数解析、清单加载链
  agents.json             平台支持矩阵与可选的版本、地址覆盖(go:embed 内置)
  internal/agent/         Agent 注册表与各 agent 实现
  internal/agent/apt.go   apt 源、索引解析、Debian 版本比较、pool deb 校验安装
  internal/agent/desktop.go 桌面版共用:最新未知、文件类型校验、运行中检查、MSIX、各平台资产表
  internal/agent/session.go  会话闸门、能力表、进程匹配
  internal/agent/configured.go  内置、tpls、customs 与总配置的合并、来源标注、纯配置条目
  internal/agent/uninstall.go   卸载闸门与执行
  internal/agent/backup_hint.go 升级前打印该条目的备份包
  internal/config/       总配置与单 agent 配置文件的严格解析、原子写
  internal/setting/      setting 子命令与 tpls 同步,输出走 io.Writer
  setting.go             setting 子命令入口
  sync.go                setting sync 入口
  uninstall.go           uninstall 子命令:进程闸门、备份、卸载、关闭 enable
  tpls/                  16 个默认单 agent 配置,setting sync 整体替换
  internal/agent/proctable_linux.go  直读 /proc 的进程表
  internal/agent/proctable_darwin.go 调 ps 的进程表
  internal/agent/proctable_other.go  其余平台的空进程表
  internal/ver/           版本号归一化与比较
  internal/manifest/      清单解析、加载、合并、平台判定
  internal/tui/           bubbletea 界面
  install.sh              curl | sh 安装脚本
  install.ps1             Windows PowerShell 安装脚本
  scripts/release.sh      六平台交叉编译与发布
  README.md               用法、agent 表、平台矩阵、安装方式
  docs/DESIGN.md          本文件
  docs/session-capability.md  14 个 agent 的会话能力调研与证据
  LICENSE
  .gitignore
```

## 数据结构

```go
type Opts struct {
    GHProxy  string      // 下载前缀,例如 https://ghfast.top/;为空表示直连
    DryRun   bool        // 只打印将要执行的命令
    Force    bool        // 跳过整条会话闸门,见「v0.1.10 强制升级开关」
    Manifest *manifest.Manifest
    In       io.Reader   // 子进程 stdin;为 nil 时不接,子进程拿不到按键
    Out      io.Writer   // 进度输出
}

type State int // Unknown, NotInstalled, UpToDate, Upgradable, Unsupported

type Action int // Unknown, Install, Update, Unsupported

func ActionFor(st State) Action

type Agent struct {
    Name    string
    Desc    string
    Current func(ctx context.Context) (string, error)             // 本机版本,未安装返回 ("", ErrNotInstalled)
    Latest  func(ctx context.Context, o Opts) (string, error)     // 远程最新版本
    Upgrade func(ctx context.Context, o Opts) error               // 升级动作
    Compare func(cur, latest string) State                        // 覆盖默认语义版本比较,给 git 短 sha 用
    Interactive func(ctx context.Context, o Opts) bool             // 升级这个 agent 是否可能在终端上提问
    Session Session                                                // 会话闸门能力,见「v0.1.7 会话闸门」
    Uninstall string                                               // 卸载命令,来自配置文件
    Interrupt string                                               // 中断模板,来自配置文件
    ConfigDir string                                               // 卸载前备份的目录,来自配置文件
}
```

配置层的数据形状(`config.Settings`、`config.AgentFile`、`agent.Resolved`、`agent.Registry`)见「v0.1.11 配置管理、卸载与 Antigravity」。`Uninstall`、`Interrupt`、`ConfigDir` 三个字段由合并后的配置文件填入,内置条目默认为空。

`aptRepo` 描述一个 upagt 能装包的 apt 源:`URI`、`Suite`、`Component`、`Package`,以及需要 upagt 自己写源时才填的 `KeyURL`、`KeyPath`、`ListPath`、`Fingerprint`。`KeyURL` 为空表示 deb 自己会写源,upagt 不写任何系统文件。`aptEtcDir` 与 `aptKeyringDir` 是包级变量,测试把它们指向临时目录。

`ActionFor` 按探测状态映射升级动作:`StateNotInstalled` → `ActionInstall`(`新装`),`StateUnsupported` → `ActionUnsupported`(`不支持`),`StateUpToDate` 与 `StateUpgradable` → `ActionUpdate`(`更新`),`StateUnknown` → `ActionUnknown`(`未知`,探测失败时不断言是新装还是更新)。

注册表是 `var All = []Agent{...}`,按名字字母序固定。名字即命令行参数。

`UpgradeChecked` 只检查平台支持然后执行升级动作。`UpgradeVerified` 在它之后多一步:除非 `DryRun`,否则重新 `Evaluate` 一次,探测报错返回 `升级后版本探测失败`,状态不是 `StateUpToDate` 返回错误并说明"升级命令已返回成功,但版本没有变化"。这样升级命令退出码 0 却什么都没做的情况(例如没有终端时的 `mcode update`)会被报成失败,而不是报成完成。

`ErrLatestUnknown` 表示渠道没有可查询的最新版本接口:chatgpt 与 claude-desktop 在 macOS 与 Windows 上,以及清单没给 `version`、平台又没有清单文件的桌面版条目。`UpgradeVerified` 遇到它时打印一行提示并返回 nil,不做版本校验;`status` 与界面把它显示成 `最新未知`,而不是查询失败。

`SudoNeedsPassword()` 在非 Windows 上跑 `sudo -n true`,失败才返回 true,用来决定界面要不要把终端交出去。

## 命令行

```
upagt                     交互界面
upagt all                 升级全部 agent
upagt <name> [<name>...]  升级指定 agent
upagt status [name...]    非交互表格:名字、当前版本、最新版本、状态
upagt setting <子命令>     配置管理:list、show、add、remove、enable、disable、sync
upagt uninstall <name>...  备份配置后卸载指定 agent,并关闭它的 enable
upagt --help              帮助
```

全局参数:

- `--dry-run`:只打印将要执行的命令,不执行。
- `--gh-proxy[=URL]`:给 GitHub 下载链接加前缀,默认 `https://ghfast.top/`。只作用于下载链接,不加在 `api.github.com` 上。
- `--manifest <URL 或文件路径>`:指定清单。环境变量 `UPAGT_MANIFEST` 等价。
- `--version`:打印 upagt 自身版本。

行为:

- 指定了 agent 名的非交互模式直接执行,不再询问;有失败时返回非零。
- 未知的 agent 名报错并返回 2。
- `status` 与 `all` 是标志位,与顺序无关,`upagt all status` 列出全部状态;`all` 与具体 agent 同时给出时报错并返回 2,避免静默全量升级。
- 单个 agent 失败不中断其它 agent,结束时汇总。
- 显式点名的 agent 即使"已是最新"也会执行一次升级动作,相当于重装修复;`all` 同理。
- 非交互升级时,每个 agent 在版本行之后打印一行 `动作: <新装|更新|不支持|未知>`;版本查询失败时状态为 `StateUnknown`,仍打印 `动作: 未知`。`upagt all` 跳过清单声明不支持当前平台的条目,打印一行 `跳过 …:当前平台 … 不支持`,跳过不计入失败;显式点名不支持的条目仍被拒绝升级并计入失败,返回 1。
- 升级走 `UpgradeVerified`:升级后重新探测版本,探测失败或状态不是"已是最新"都算失败;`--dry-run` 不校验。
- 全部跑完后打印一行汇总 `完成:成功 x 个,失败 y 个`(演练模式是 `演练结束:…`);有失败时先打印 `N 个 agent 失败。` 再打印汇总行并返回 1。
- `setting` 与升级类参数互斥:同时给 `all`、`status`、具名 agent、`--dry-run`、`--force` 或 `--gh-proxy` 时报错并返回 2。
- `uninstall` 拒绝 `--gh-proxy`、`all` 与 `status`;全局 `--dry-run` 与 `--force` 会透传成子命令的默认值,子命令里可以再给一次。
- `setting` 的所有子命令静默接受并忽略 `--manifest`,这是兼容层残留,不要依赖它。

## 平台支持

平台判定的唯一权威来源是清单。

- `agent.Platform()` 把 `runtime.GOOS` 与 `runtime.GOARCH` 渲染成 `os/arch`。
- `Manifest.Supports(name, platform)` 返回两个值:是否支持、清单是否对该 agent 声明过平台。清单没提的 agent 视为支持。
- 别名容错:`x86_64` 与 `x64` 归一到 `amd64`;`arm_64` 与 `aarch64` 归一到 `arm64`;`macos`、`osx`、`mac` 归一到 `darwin`;`win`、`win32`、`win64`、`windows` 归一到 `windows`。
- 不支持时 `Evaluate` 直接短路返回 `StateUnsupported`,不联网;`UpgradeChecked` 拒绝升级并返回错误。
- 各 agent 按平台选资产:Orca 从 release 的 assets 里按扩展名与架构匹配;ZCode 按 `<dir>-<arch>/ZCode-<v>-<suffix>.<ext>` 拼地址;npm 类 agent 走 npm,Windows 上用 `cmd /c npm` 且不加 sudo。
- 读本机版本按平台分派:Linux 用 `dpkg-query`,macOS 用 `defaults read` 读 Info.plist,Windows 用 `reg query` 读 DisplayVersion。
- 安装按扩展名分派:`.deb` 走 `apt-get install`,`.exe` 走 NSIS 静默安装,`.dmg` 走 `hdiutil` 挂载后拷贝 `.app`,`msix` 走 `Add-AppxPackage`。桌面版的下载地址常不带扩展名,所以按渠道声明的包类型分派,下载后再按服务端给的文件名或最终 URL 核对类型。
- 桌面版按平台选资产:`chatgptDesktopAsset`、`claudeDesktopAsset`、`comfyDesktopAsset`、`kimiDesktopAsset`、`mcodeDesktopAsset` 五张表各返回下载地址与包类型。kimi-desktop 在 `linux/arm64` 不查这张表,走套壳分支,见文末「kimi-desktop 按架构分支」。
- Linux 上的 chatgpt、claude-desktop、comfyui-desktop 走 apt:读索引取版本、pool 文件名与 SHA256,自己下载并用 `crypto/sha256` 校验后用 `apt-get install` 装。claude-desktop 需要 upagt 先写 keyring 与源,写之前用 `gpg --show-keys` 校验指纹,不符就中止且不写任何文件;写完只刷这一个源。

## Agent 表

| name | 当前版本探测 | 最新版本来源 | 升级动作 |
|---|---|---|---|
| chatgpt | Linux `dpkg-query -W -f='${Version}' chatgpt`;macOS `defaults read` Info.plist `ChatGPT`;Windows 先 `Get-AppxPackage -Name OpenAI.Codex`,再 `reg query` | Linux:`https://persistent.oaistatic.com/codex-app-prod/linux/deb` 的 `dists/stable/main/binary-<arch>/Packages`;macOS 与 Windows 返回 `ErrLatestUnknown` | Linux:`aptInstallPoolDeb`(deb 自带源,upagt 不写 keyring);macOS:`https://persistent.oaistatic.com/codex-app-prod/ChatGPT.dmg`;Windows:`ChatGPT-x64.msix` / `ChatGPT-arm64.msix` 走 `Add-AppxPackage` |
| claude | `claude --version` → `2.1.301 (Claude Code)`,取第一个 token | `https://registry.npmjs.org/@anthropic-ai/claude-code/latest` 的 `version` | `sudo npm install -g @anthropic-ai/claude-code@latest --allow-scripts=@anthropic-ai/claude-code` |
| claude-desktop | Linux `dpkg-query` 包 `claude-desktop`;macOS Info.plist `Claude`;Windows `reg query` | Linux:`https://downloads.claude.ai/claude-desktop/apt/stable` 的 Packages;macOS 与 Windows 返回 `ErrLatestUnknown` | Linux:校验 key 指纹 `31DDDE24DDFAB679F42D7BD2BAA929FF1A7ECACE` 后写 keyring 与源,再 `aptInstallPoolDeb`;macOS 与 Windows:`claude.ai` 的 redirect 地址,失败时错误里带上 `https://claude.ai/download` |
| codex | `codex --version` → `codex-cli 0.177.0`,取最后一个 token | npm `@openai/codex` | `sudo npm install -g @openai/codex@latest` |
| comfyui | `git -C ~/ComfyUI rev-parse --short HEAD` | `git -C ~/ComfyUI ls-remote origin HEAD`,取短 sha(不调用 GitHub API) | `git -C ~/ComfyUI pull`;不是 git 仓库时 clone |
| comfyui-desktop | Linux `dpkg-query` 包 `comfyui-desktop-2`;macOS Info.plist `Comfy Desktop`;Windows `reg query` | Linux:`https://dl.comfy.org/apt` 的 Packages;macOS 与 Windows:`https://api.github.com/repos/Comfy-Org/Comfy-Desktop/releases/latest` 的 `tag_name` | Linux:`aptInstallPoolDeb`(deb 自带源);macOS 与 Windows:`https://dl.todesktop.com/241130tqe9q3y`,按 User-Agent 返回 dmg 或 exe,只下载一次并装这个文件 |
| dsh | `dsh --version` → `0.2.2-rc.5` | npm `@deepseek-ai/dsh` | `sudo npm install -g @deepseek-ai/dsh@latest` |
| kimi | `kimi --version` → `2.9.0` | npm `@moonshot-ai/kimi-code` | `sudo npm install -g @moonshot-ai/kimi-code@latest` |
| kimi-desktop | `linux/arm64`:套壳脚本与 desktop 文件都在时 `kimi --version`;其余平台 Linux `dpkg-query` 包 `kimi-code-app`、macOS Info.plist `Kimi Code`、Windows `reg query` | `linux/arm64`:`https://code.kimi.com/kimi-code/latest`;其余平台 `https://code.kimi.com/kimi-code/desktop/latest-linux.yml`、`latest-mac.yml`、`latest.yml` 的顶层 `version` | `linux/arm64`:写 web UI 套壳的三个文件,CLI 落后时调 `kimiAgent.UpgradeChecked`;其余平台下载 `https://code.kimi.com/kimi-code/desktop/download/` 下的 `KimiCode-linux-amd64.deb`、`KimiCode-mac-x64.dmg`、`KimiCode-mac-arm64.dmg`、`KimiCode-win-x64.exe` 并安装 |
| mcode | `mcode --version` → `0.8.2` | npm `@minimax-ai/code` | `mcode update`;未安装时 Windows 走 `powershell -NoProfile -Command "irm https://filecdn.minimax.chat/public/install.ps1 | iex"`,Linux 与 macOS 走 `curl -fsSL https://filecdn.minimax.chat/public/install.sh | bash`。已安装执行前打印提示:更新会替换正在运行的 mcode 运行时 |
| mcode-desktop | Linux `dpkg-query` 包 `minimax-code-desktop`;macOS Info.plist `MiniMax Code`;Windows `reg query` | `https://filecdn.minimax.chat/public/minimax-agent-prod/release/latest-mac.yml`、`latest.yml` 的顶层 `version` | 按版本拼 `MiniMax%20Code-<v>.dmg`、`MiniMax%20Code-<v>-arm64.dmg`、`MiniMax%20Code%20Setup%20<v>-x64.exe`、`MiniMax%20Code%20Setup%20<v>-arm64.exe` 并安装 |
| orca | Linux `dpkg-query -W -f='${Version}' orca-ide` | `https://api.github.com/repos/stablyai/orca/releases/latest` 的 `tag_name` 与 assets 的 `browser_download_url`;API 不可用或被限流时用 `git ls-remote --tags --refs` 取最新 tag,再按资产命名规则拼下载地址 | 下载对应平台安装包(下载链接加 `--gh-proxy` 前缀)并安装;运行中时由会话闸门处理(见「v0.1.7 会话闸门」) |
| pi | `pi --version` → `1.10.0`;不在 `PATH` 时跑托管标记里的入口 | npm `@earendil-works/pi-coding-agent` | 按安装形态分派,见下方说明 |
| zcode | Linux `dpkg-query -W -f='${Version}' zcode` → `4.2.0-11320` | GET `https://zcode.z.ai/en`(带浏览器 UA),按平台正则取语义版本最大者 | 下载 `https://cdn-zcode.z.ai/zcode/electron/releases/<v>/<dir>-<arch>/ZCode-<v>-<suffix>.<ext>` 并安装 |

说明:

- ZCode 的目录、架构 token、后缀与扩展名按平台取:linux 为 `linux-x64` / `linux-arm64` + `deb`,macOS 为 `macos-x64` / `macos-arm64` + `dmg`,Windows 为 `windows-x64` / `windows-arm64` + `exe`。
- ZCode 没有 JSON 版本接口,只能解析官网页面;清单的 `version` 与 `url` 是它的兜底。
- ZCode 在 Linux 上只匹配 `.deb`,所以"最新版本"是带 deb 的最新版本;某版若只发 AppImage,会被跳过。
- ComfyUI 用 `ls-remote`,因为 `api.github.com` 的 commits 接口返回 301。
- pi 的升级命令按安装形态选,只认能确定的布局,认不出就不猜。
- pi 托管:从入口所在目录和解析软链后的目录各自向上找 `install/managed-install.json` 或 `managed-install.json`,读标记里的 `entrypoint.path`,入口文件必须存在。命中条件是入口路径或解析后的路径等于标记入口,或解析后的路径落在该安装的 `install/` 目录下。向上找不设层数上限,所以软链直指 release 里的 `cli.js` 也判得对;祖先里无关的同名文件不算标记。更新时跑标记里的官方入口加 `update`,不用 `PATH` 里的 `pi`,因为从 release 的 `.bin` 直接启动的 `pi update` 会缺 `PI_MANAGED_INSTALL_ROOT` 而失败。
- pi 不在 `PATH` 时:`piLocate` 依次看 `PI_MANAGED_INSTALL_ROOT`、`PI_CODING_AGENT_DIR`、`$HOME/.pi/agent/install/managed-install.json`,命中就算已安装并走更新。
- pi 的 npm 安装:解析软链后路径里 `node_modules` 后面必须紧跟 `@earendil-works/pi-coding-agent`,否则判为 other(不去升级别人的同名 pi 包)。`node_modules` 的父目录叫 `lib` 时是 POSIX 全局,前缀取它的上一级,用 `npm install -g --prefix <前缀>`;入口在 `<前缀>/node_modules/.bin` 时是本地前缀,用不带 `-g` 的 `npm install --prefix <前缀>`。
- pi 的 sudo 策略:只有全局安装的前缀不可写时才加 `sudo`;本地前缀永远不加 `sudo`,不可写时直接报错,因为本地前缀是用户的项目目录,用 sudo 会在里面生成 root 属主的 `node_modules`。
- pi 的 Windows 全局:入口所在目录里有 `node_modules/@earendil-works/pi-coding-agent` 时判为全局,前缀是该目录,用 `-g`。真实 Windows 上 npm 生成的是 `.cmd` 文本垫片而不是软链,所以这条不能靠解析软链命中。
- pi 认不出布局时先打印提示再试 `pi update`;未安装时走 `https://pi.dev/install.sh`,Windows 用 `install.ps1`。`--dry-run` 不做可写性探测。
- pi 的已知限制:Windows 上的本地前缀形态识别不了(npm 生成的是 `.cmd` 文本垫片,解析不到 `node_modules`),会落到提示加 `pi update` 并失败;托管标记里的 `entrypoint.path` 指向的文件不存在、而 `PATH` 里又没有 `pi` 时,会被当成未安装。
- pi 的实测依据:npm 安装上 `pi update` 报 `pi cannot self-update this installation`;本地前缀形态用 `-g --prefix` 会装出第二个 pi 且旧入口不升级;入口在 `<前缀>/tools/pi` 这类不叫 `bin` 的目录时,按入口位置取前缀会算成 `<前缀>/lib`,原入口永远不升级。
- 桌面版的 `Current` 统一走 `installedVersion(linuxPkg, appName)`,只有 chatgpt 在 Windows 上先查 MSIX 包列表,因为 MSIX 安装不留卸载注册表项。
- 桌面版的 `Upgrade` 先 `refuseIfRunning`,再认清单的 `url`,再按平台走 apt 或下载安装。`refuseIfRunning` 在 `--dry-run` 下不拒绝。
- 除 kimi-desktop 的 `linux/arm64` 外,五个桌面版的 `Interactive` 都是"非演练且 sudo 需要密码",因为装 deb 要 root。kimi-desktop 的 `linux/arm64` 只在 CLI 落后或探测不出、且 sudo 需要密码时才要终端。
- apt 索引里解析不了的版本只有在能用 `debianCompare` 证明比选中的版本旧时才静默跳过;证明不了或它更新就报错,避免把偏旧的版本当成最新。
- apt 索引里的 `Filename` 不一定带 `pool/` 前缀(comfyui-desktop 就不带),所以下载地址是 `URI + "/" + Filename`,并拒绝含 `..` 或以 `/` 开头的路径。
- npm registry JSON 的形状是 `{"version":"0.177.3", ...}`。
- GitHub releases JSON 的形状是 `{"tag_name":"v1.4.306","assets":[{"browser_download_url":"..."}]}`。

## 版本归一化与比较

先把各种输出压成统一形态,再比较。

归一化:

- 去掉首尾空白,取第一个 token,去掉括号后缀(`2.1.301 (Claude Code)` → `2.1.301`)。
- `codex-cli 0.177.0` 这种带前缀的,取最后一个 token。
- 去掉开头的 `v`(`v1.4.306` → `1.4.306`)。
- 保留 `-` 之后的预发布或构建后缀。

比较规则:

- 主版本号按三段数字比较。
- 后缀以字母开头(`rc`、`beta`、`alpha`、`dev`)视为预发布,同主版本时预发布低于正式版;两边都是预发布时按字符串比较。
- 后缀是纯数字(`4.2.0-11320`)视为构建号,忽略。

必须通过的用例:

| 当前 | 最新 | 期望状态 |
|---|---|---|
| 0.177.0 | 0.177.3 | 可升级 |
| 2.1.301 | 2.1.346 | 可升级 |
| 2.9.0 | 2.10.0 | 可升级 |
| 0.2.2-rc.5 | 0.2.2-rc.5 | 已是最新 |
| 0.8.2 | 0.8.8 | 可升级 |
| 1.4.304 | 1.4.306 | 可升级 |
| 4.2.0-11320 | 4.2.0 | 已是最新 |
| 0.2.2-rc.5 | 0.2.2 | 可升级 |
| 1.0.0 | 1.0.0-rc.1 | 已是最新 |

comfyui 用短 sha,不相等即判为"可升级"(无法判断先后)。

Debian 版本比较(`debianState`,三个 apt 条目在 Linux 上用):

- 先看形状:epoch 必须是纯数字,上游版本必须以数字开头,只允许数字、字母与 `.` `+` `~` `-`。形状不对就退回 epoch 加语义版本。
- 形状对时用 `dpkg --compare-versions` 判 `lt` 与 `gt`;dpkg 不可用或报错时退回 epoch 加语义版本。
- 所以 `0.14.6-2` 比 `0.14.6-1` 新,`1:1.0` 比 `2.0` 新。
- `semverState` 自己也先比 epoch 再比语义版本,给不设 `Compare` 的条目用。

## 远程清单

```json
{
  "agents": {
    "zcode": {
      "version": "4.2.0",
      "url": "https://cdn-zcode.z.ai/.../ZCode-4.2.0-linux-arm64.deb",
      "platforms": ["linux/amd64", "linux/arm64"]
    },
    "orca": { "platforms": ["linux/amd64", "linux/arm64"] }
  }
}
```

- 清单里出现的 agent 用清单的 `version` 作为最新版本;带 `url` 时 deb、exe、dmg 类 agent 直接用该地址下载。
- `platforms` 决定该 agent 在当前平台是否受支持。
- 加载顺序:`--manifest` 或 `UPAGT_MANIFEST` → `https://raw.githubusercontent.com/fengzhi09/upagt/main/agents.json` → `https://gitee.com/fengzhi09/upagt/raw/main/agents.json` → `go:embed` 内置默认。
- 非 200 响应按失败处理并继续试下一个来源;全部失败时用内置默认,`status` 第一行会显示清单来源。
- `Merge` 按字段覆盖:远程条目里为空的字段沿用内置值,所以只写 `version` 不会丢掉内置的平台矩阵;远程没出现的 agent 保留内置条目。
- `UPAGT_MANIFEST_URLS` 用逗号分隔,可改默认来源列表。

## 交互界面

- 启动后先并发查询全部 agent 的当前版本和最新版本,期间显示加载状态;查询失败的那一行标"查询失败",不影响其它行。
- 每行:勾选框、名字、当前版本、最新版本、状态(可升级 / 已是最新 / 未安装 / 不支持 / 查询失败)。
- 按键:
  - `↑` `↓` 或 `j` `k` 移动。
  - `空格` 切换当前行的勾选。bubbles 的默认键位里没有空格,必须自己绑定。
  - `a` 勾选全部"可升级"的行,再按一次取消。
  - `r` 重新查询版本。
  - `enter` 开始升级已勾选的 agent,按顺序逐个执行,界面显示每个的进度和结果;结果行带 `[新装]`、`[更新]`、`[不支持]` 或 `[未知]` 动作标签,动作取自该行当前状态(找不到行时为 `未知`)。
  - `q` 或 `ctrl+c` 退出。
  - `/` 打开命令输入行,输入 `setting …` 回车执行,`Esc` 取消。输入行打开时表格按键全部失效;斜杠命令只接受 `setting`,不触发升级或卸载。
- 没有勾选任何行时按 `enter` 不做任何事。
- 不支持的行不能勾选;开始升级时再遇到不支持的已勾选行,清掉勾选并跳过。
- `a` 键的候选是"可升级",加上"已安装且最新未知"的行。
- 列表放不下时窗口化:`listWindow` 先按 `m.height - viewFixedLines - upgradeLines() - resultReserveLines()` 算可用行数,放不下就只渲染光标附近的一段,上下各加一行"↑ 上面还有 N 个"或"↓ 下面还有 N 个";高度未知时渲染完整列表。
- 升级全部结束后保留结果汇总,按 `q` 退出。

渲染:

- 全屏(`View.AltScreen = true`),处理 `tea.WindowSizeMsg`,默认 80x24。
- 每一行都过 `sanitizeLine`(剥 ANSI 与控制字符)再过 `truncate`,按显示宽度截断成一行,不折行。
- 版本列宽随终端宽度收窄:`versionCols()` 按 `(width - 6 - 16 - 8 - 3) / 2` 算,上限 22、下限 8;表头与数据行用同一个值。宽度 49 列及以上时状态列完整可见,48 到 42 列被末尾的截断切掉一部分,41 列及以下整列消失。
- 显示宽度自己实现:ASCII 1 列;CJK、全角与 emoji 2 列;组合字符、零宽连接符、变体选择符 0 列。界面自己用的 ✓ ✗ · … 保持 1 列。不引入第三方宽度库。

进度与结果:

- `主进度:第 k/n 个 · 成功 x · 失败 y`。
- `子进度:<spinner 或结果标记> <name> [<动作>] <当前 agent 输出的最后一行>`;运行中前缀是 spinner,结束后是 ✓ / ✗ / ·。
- 跑完显示汇总行 `完成:成功 x 个,失败 y 个`(演练模式 `演练结束:…`)和逐条结果行。
- 结果区按终端高度裁剪。预算 `avail = m.height - len(lines) - 2` 在输出 `结果:` 标签之前算,表示整个结果区(标签 + 结果行 + 提示行)可用的行数:`avail >= 2` 时出标签,再用 `selectLogLines(m.log, avail-1)` 选行,放不下时优先保留以 "✗ " 开头的失败行,其余从新到旧补,选中项按原始顺序输出,仍有丢弃时补一行 `… 另有 N 条结果未显示`;`avail == 1` 时不出标签,那一行给失败明细;`avail <= 0` 时整个结果区不输出。汇总计数始终完整。

两条执行路径:

- 流式:不需要交互的 agent 走这条。`opts.Out` 换成按行切分的 `lineWriter`,输出逐行送进界面,缓冲只留最后 5 行;并且必须把 `opts.In` 置 nil,否则子进程会抢按键。
- 交互:`Interactive` 为真,或 `SudoNeedsPassword()` 为真时走这条。用 `tea.Exec` 把终端交给子进程,`upgradeExecCmd` 实现 `tea.ExecCommand`,`Run()` 里用 `SetStdin` / `SetStdout` 收到的读写器,子进程可以弹提示、用户可以回答,结束后界面自动恢复。`--dry-run` 一律不交互。

## install.sh

POSIX sh,放在仓库根目录,用法:

```sh
curl -fsSL https://raw.githubusercontent.com/fengzhi09/upagt/main/install.sh | sh
curl -fsSL https://gitee.com/fengzhi09/upagt/raw/main/install.sh | sh
```

- 环境变量:`INSTALL_DIR`(默认 `$HOME/.local/bin`)、`UPAGT_VERSION`(默认最新)、`UPAGT_BASE`(默认 GitHub Release 地址)、`UPAGT_REPO`、`UPAGT_GITEE_REPO`。
- 用 `uname -s` 和 `uname -m` 判断平台,支持 linux、darwin、windows(MSYS/Cygwin),amd64 与 arm64;不支持的平台给出明确报错并退出非零。
- 先从 GitHub API 取最新版本,失败再试 Gitee API,都失败时要求用 `UPAGT_VERSION` 指定。
- 资产命名 `upagt_<version>_<os>_<arch>.tar.gz`,Windows 为 `.zip`,同目录有 `checksums.txt`。
- GitHub 下载失败时自动改用 Gitee 的 Release 地址。
- 用 `sha256sum` 或 `shasum -a 256` 校验,不一致则中止。
- 解出 `upagt` 二进制,加可执行权限,最后提示如何把 `INSTALL_DIR` 加入 PATH。

## scripts/release.sh

对 linux、darwin、windows 各 amd64 与 arm64 六个组合用 `CGO_ENABLED=0 go build` 交叉编译,打包成 `upagt_<version>_<os>_<arch>.tar.gz`(Windows 为 `.zip`),生成 `checksums.txt`,然后 `gh release create`。设置 `GITEE_TOKEN` 时再通过 Gitee API 创建 Release 并上传全部附件。版本号来自 `-ldflags` 注入的 `main.version`。

## 测试与验收

必须有这些测试并且全部通过:

- 版本归一化与比较的表驱动测试,覆盖上面全部用例。
- 清单解析、合并、平台判定与别名归一的测试。
- 界面模型测试:空格键切换勾选;`a` 勾选全部可升级;没有勾选时 `enter` 不触发升级。
- 各 agent 最新版本解析的夹具测试:给一段 npm JSON、GitHub releases JSON、ZCode HTML,断言解析出的版本号和下载地址,不联网。
- 升级后校验的测试:探测报错、版本没变、平台不支持、`Upgrade` 报错短路、`DryRun` 不校验。
- 交互判定的测试:mcode 已装与未装、pi 未装与已装、`sudo` 需要密码时强制接管、`DryRun` 一律不接管。
- 界面渲染测试:全屏与窗口尺寸、逐行按宽度截断、中文与 emoji 的显示宽度、组合字符零宽、列对齐。
- 结果行按高度裁剪的测试:高度不足时失败行仍在屏上并有 `… 另有 N 条结果未显示`;高度足够时全部显示且没有提示行。
- 流式路径必须把 `opts.In` 置 nil 的测试。
- apt 索引解析的表驱动测试:取最新、epoch 优先、跳过解析不了的版本、拒绝含 `..` 或以 `/` 开头的 pool 路径、返回 SHA256。
- Debian 版本比较的测试:dpkg 可用与不可用两条路,以及 `0.14.6-2` 与 `0.14.6-1`。
- pool deb 的测试:SHA256 不符中止、索引无 SHA256 时警告、已装版本不旧时跳过。
- key 指纹的测试:相符才写,不符中止且不写文件;源已存在时不重复写。
- 桌面版的测试:五个条目在各平台的资产表与清单平台一致、下载文件类型校验、运行中拒绝安装且 `--dry-run` 不拒绝、`all` 跳过不支持的条目且不计入失败。
- 配置层的测试:严格解析的失败用例、原子写、字段级覆盖、来源标注、未列入条目、纯配置条目。
- `setting` 的测试:六个子命令的读写与回落、`add` 的回滚、`enable` 与 `disable` 的自动补键、退出码。
- `setting sync` 的测试:本地 `file://` 仓库的同步、源里删掉的文件随之消失、`customs/` 字节不变、坏文件整体中止、`git` 缺失、来源写回与复用、跳过条目。
- `uninstall` 的测试:桩命令下的顺序、备份内容与排除规则、同名不覆盖、符号链接根目录、0 个可打包文件、卸载失败不改 enable、进程闸门不终止进程。
- 备份提示的测试:文件名精确匹配与排序。
- 界面斜杠命令的测试:输入行、按键隔离、六个子命令、写后重载、斜杠命令不触发升级。

交付前自己跑一遍并贴出结果:

```sh
export PATH=/home/acer09/.local/bin:$PATH
go vet ./...
go test ./...
go build -o /tmp/upagt .
/tmp/upagt --help
/tmp/upagt status
/tmp/upagt --dry-run codex
/tmp/upagt --dry-run orca --gh-proxy
/tmp/upagt --dry-run kimi codex
/tmp/upagt --dry-run all
```

另外要交叉编译六个平台,并用一份把某个 agent 的 `platforms` 收窄的临时清单验证"不支持"分支不联网、不升级。

## 不做的事

- 不做安装(除各 agent 升级动作里自带的安装分支)。
- 不删用户配置:卸载只备份,不实现 `--purge`。
- 不自动恢复备份包,只打印路径与大小。
- 界面斜杠命令不触发升级或卸载。
- 不做并发升级:一次只跑一个 agent,便于看日志和失败定位。

## v0.1.7 会话闸门

升级前先看目标 agent 是否在运行。不运行就照旧升级;运行中按会话能力分流。

### 用户决定

- 运行中且不能干预的 agent:跳过升级,打印原因,不终止进程。
- 能干预的 agent:先查会话,再发固定提示词,干预成功才终止,升级后打印恢复命令。
- 干预失败(命令非零、发送被拒、收尾超时):中止这一条,不终止也不升级,打印原因。
- 恢复命令只打印,由用户自己跑,upagt 不自动拉起会话。
- 不询问是否终止;`--kill-running` 删除。

### 数据形状

```go
// SessionKind 说明 upagt 能对运行中 agent 的会话做什么。
type SessionKind int

const (
    SessionNone       SessionKind = iota // 没有会话概念
    SessionResumeOnly                    // 只能按 id 恢复,不能向运行中的会话注入
    SessionIntervene                     // 能注入也能恢复
)

// SessionInfo 是一个会话。
type SessionInfo struct {
    ID    string // 会话 id,恢复命令用它
    PID   int    // 持有它的进程,0 表示未知
    Label string // 展示用,例如 cwd 或名字
    quiet  bool   // 没有进行中的回合:不发提示,照样等收尾、照样打印恢复命令
}

// Session 是一个 agent 的会话能力。
type Session struct {
    Kind     SessionKind
    Patterns []string // 运行检测模式;空表示不做运行检测
    Cwd      string   // 只认工作目录在这个路径下的进程;空表示不限
    Why      string   // Kind 不是 SessionIntervene 时打印的跳过原因
    List     func(ctx context.Context) ([]SessionInfo, error)
    Intervene func(ctx context.Context, s SessionInfo, prompt string) error
    Idle     func(ctx context.Context, s SessionInfo) (bool, error) // 收尾判断;nil 表示不可判定
    Resume   func(s SessionInfo) string // 空字符串表示没有恢复命令
    ResumeNote string // 没有恢复命令的会话改打印这一行
}
```

`Agent` 加一个字段 `Session Session`。`List` 为 nil 表示这个 agent 查不了会话。

模式匹配只看进程的可执行文件路径与 `argv[0]`、`argv[1]`,不看整条命令行。这样命令行里出现 agent 名不会误判,从 agent 自己的终端里跑 upagt 也不会漏判。以 `!` 开头的模式是排除项,匹配整条命令行(例如 Electron 辅助进程的 `--type=`)。只排除 upagt 自身,不排除祖先进程;进程表里同时排除其它 upagt 实例(exe 或 `argv[0]` 匹配 `(^|/)upagt$`),否则并发的 `upagt codex` 会把 codex 判成在运行。

### 流程

`prepareUpgrade(ctx, a, o)` 在 `UpgradeChecked` 里、`a.Upgrade` 之前跑:

1. `o.DryRun` 直接放行。
2. `procs := runningProcesses(a.Session)`;没有进程就放行。
3. `SessionNone` 或 `SessionResumeOnly`:打印 `跳过 <name>:<Why>` 并列出进程,返回 `errSkipped`。
4. `SessionIntervene`:
   - `List` 为 nil 或报错:打印原因,返回 `errAborted`。
   - 对每个会话调 `Intervene(prompt)`;任一失败:打印原因,返回 `errAborted`。
   - `quiet` 的会话不发提示:它没有进行中的回合,发过去会凭空起一个新回合;它照样等收尾、照样打印恢复命令。提示发不出去、被拒或没发出去不算 `quiet`,按干预失败处理。一个会话都没发时打印说明后继续。
   - 等收尾:轮询 `Idle`,最多 `settleTimeout`(60 秒);`Idle` 为 nil 时固定等 `settleGrace`(10 秒);超时按干预失败处理,返回 `errAborted`。
   - 终止前重新抓一次进程列表;终止每个 PID 前校验它的可执行文件路径或 `argv[0]` 与抓取时一致,不一致就跳过并按终止失败处理(防 PID 复用)。`terminateProcesses` 失败返回 `errAborted`,此时也打印恢复命令。
   - 升级成功后逐条打印 `恢复:<Resume(s)>`;`Resume` 为空时打印一行说明,`ResumeNote` 非空时打印它。

提示词固定为 `upagt 即将升级本程序，请保存进度并结束当前回合`。

codex 与 chatgpt 靠扫 `/proc/<pid>/fd` 定位 thread。darwin 与其它平台读不到进程打开的文件,`List` 报错,这两个条目在这些平台上一律中止。

计法:`upagt all` 里跳过与中止都不计入失败,只打印;显式点名时跳过或中止都算失败并返回 1,与"不支持"的现有约定一致。

汇总行加跳过计数:`完成:成功 x 个,失败 y 个,跳过 z 个`,`all` 的 z 是被闸门停下的条目数。交互界面里被闸门停下的条目标 `[跳过]` 或 `[中止]`,计数仍按失败算(界面里的勾选等同显式点名)。

### 逐 agent 能力

| name | Kind | 运行检测 | 干预入口 | 恢复命令 |
|---|---|---|---|---|
| claude | Intervene | `(^\|/)(claude\|claude\.exe)( \|$)` 与 `@anthropic-ai/claude-code/` | `claude --resume <id> "<提示词>"`(经 `script` 伪终端);只有 `background` 且 `working` 才发,其它情况中止 | `claude --resume <id>` |
| chatgpt | Intervene | `/usr/lib/chatgpt/ChatGPT` 主进程(排除 `--type=`)与 `/usr/lib/chatgpt/resources/codex` | `codex queue --thread <uuid> --message "<提示词>"` | `codex resume <uuid>` |
| codex | Intervene | `(^\|/)codex( \|$)`,排除 `^/usr/lib/chatgpt/` 与 `^/Applications/ChatGPT\.app/` | 同上 | 同上 |
| orca | Intervene | `/opt/Orca/orca-ide` 与 `orca-agents` | chat:`orca-ide agent send <id> "<提示词>" --json`(要 `receipt.requestId`);终端:`orca-ide orchestration send --to <handle> --subject "<提示词>" --body "<提示词>" --type question --json`(要 `messageId` 或 `messageIds`) | 无,打印 `ResumeNote` |
| dsh | ResumeOnly | `@deepseek-ai/dsh/lib/bin\.js` | 无 | 无(跳过升级,不丢会话) |
| kimi | ResumeOnly | `kimi-code/dist/main\.mjs` | 无 | 无(跳过升级,不丢会话) |
| mcode | ResumeOnly | `^minimax-code( \|$)` | 无 | 无(跳过升级,不丢会话) |
| pi | ResumeOnly | `pi-coding-agent/dist/bundle/cli\.js` | 无 | 无(跳过升级,不丢会话) |
| zcode | ResumeOnly | `/opt/ZCode/zcode` 与 `(^\|/)zcode-cli( \|$)`,排除 `--type=` | 无 | 无(跳过升级,不丢会话) |
| claude-desktop | None | `/usr/lib/claude-desktop/claude-desktop`(排除 `--type=`) | 无 | 无 |
| comfyui | None | `main.py` 且工作目录在 `~/ComfyUI` 下 | 无 | 无 |
| comfyui-desktop | None | `/opt/Comfy Desktop` | 无 | 无 |
| kimi-desktop | None | `kimiDesktopRunningPattern(goos, goarch)`;`linux/arm64` 返回空串,不做运行检测 | 无 | 无 |
| mcode-desktop | None | 现有 `mcodeDesktopRunningPattern` | 无 | 无 |

ResumeOnly 与 None 的条目不查会话、也不打印恢复命令:它们跳过升级,会话不会丢。各 agent 自己的恢复命令记在 `docs/session-capability.md`,那是调研结果,不是 upagt 的输出。

`Why` 文案要点:ResumeOnly 写"没有能向运行中会话发指令的 CLI/ACP 入口,为免丢会话不终止它";None 写"没有可干预的会话入口"。

### 四个可干预条目的实现要点

codex 与 chatgpt 共用同一套会话定位:

- `List`:扫该条目检测到的进程的 `/proc/<pid>/fd`,找 `~/.codex/thread-writer-locks/<uuid>.lock` 与 `~/.codex/sessions/**/rollout-*-<uuid>.jsonl`,取文件名里的 UUID 去重,进程号记进 `SessionInfo.PID`。任一 PID 读不到打开的文件就报错,闸门中止。
- `Intervene`:`codex queue --thread <uuid> --message "<提示词>"`;找不到 `codex` 命令按干预失败处理。
- `Idle`:nil,固定等 `settleGrace`。
- `Resume`:`codex resume <uuid>`。

orca:

- `List`:`orca-ide agent list --json`;`truncated` 为真直接报错(看不全就不能保证都通知到)。chat 取 `orcaSessionId`;终端 agent 用 `orca-ide terminal list --json` 按 `paneKey` 找 `connected` 的句柄,找不到就跳过这个会话;`paneKey` 按最后一个冒号切成 `<tabId>:<leafId>`。只有 `state == done` 的会话置 `quiet`。
- `Intervene`:`blocked` 与 `waiting` 的会话直接返回错误(需要人介入,发提示可能变成对它的提问或权限确认的回答)。chat 用 `orca-ide agent send <id> "<提示词>" --json`,要 `receipt.requestId`;终端用 `orca-ide orchestration send --to <handle> --subject "<提示词>" --body "<提示词>" --type question --json`,要 `messageId` 或 `messageIds`。类型用 `question`:官方说明 `Status never wakes`,要让 agent 行动得用 question 或 handoff,而 handoff 语义是接手工作,可能让它另起工作。官方说明不许往 agent 的输入里打字,所以不用 `terminal send`。不传 `--from`:upagt 不是 Orca 终端,没有诚实的发送方句柄。
- `Idle`:`quiet` 的会话直接算空闲;chat 用 `orca-ide agent wait <request-id> --timeout <秒> --json`(退出码 0 空闲、2 仍在跑、其它报错);终端用 `orca-ide terminal wait --terminal <handle> --for tui-idle --timeout-ms <毫秒> --json`(看 `wait.satisfied`)。
- `Resume`:空字符串,`ResumeNote` 写明 Orca 没有按会话 id 恢复的 CLI 命令,在面板 Agent Session History 里 Resume。

claude:

- `List`:`claude agents --json`,取 `sessionId`、`cwd`、`kind`、`state`、`name`;输出是 `null`、不是数组或缺 `sessionId` 都报错。
- `Intervene`:只有 `kind == background` 且 `state == working` 才发,其它情况直接返回错误(交互会话会被 `--resume` 接管或起副本;`blocked` 之类的状态发不进去)。用 `script` 分配伪终端跑 `claude --resume <sessionId> "<提示词>"`,Linux 用 util-linux 语法、macOS 用 BSD 语法;退出码 0、未超时、输出含 `Sent your prompt to the background session` 且不含 `was not sent` 才算成功;`script` 不可用按干预失败处理。超时由 `claudeInterveneTimeout`(60 秒)限定。claude 不设 `quiet`。
- `Idle`:轮询 `claude agents --json`,该 `sessionId` 不在列表里或 `state` 不是 working 即视为收尾。
- `Resume`:`claude --resume <sessionId>`。

### 接缝与测试

- `processTableFn`、`runningProcessesFn`、`terminateProcessesFn`、`signalTermFn`、`processAliveFn`、`processRowFn`、`processReusedFn`、`sessionCommandFn`、`procOpenFilesFn` 保持可替换,测试不得终止真实进程、不得跑真实命令。
- `List`、`Intervene`、`Idle` 通过能力表注入,测试用假实现覆盖:跳过、中止、干预成功、干预失败、收尾超时、终止失败、恢复打印。
- 运行检测只排除 upagt 自身与其它 upagt 实例,不排除祖先,模式不能只靠 `pgrep -f` 的裸输出。
- claude 的干预需要真实终端:用 `script` 分配伪终端,读到 `Sent your prompt to the background session` 视为成功,读到 `was not sent` 或超时视为失败;`script` 不可用时按干预失败处理。
- 终止只发 SIGTERM,最多等 `terminateTimeout`,不发 SIGKILL。
- 运行检测的测试:命令行里带 agent 名的包装进程不算;从 agent 自己的终端里跑 upagt 时,祖先里的真实实例要算;`!` 排除项生效;`Cwd` 生效。
- 汇总行与界面标签的测试:跳过计数与 `[跳过]`、`[中止]` 标签。
- 四个可干预条目的 `List`、`Intervene`、`Idle`、`Resume` 都通过可替换接缝注入,测试用假进程表与假命令覆盖,不联网、不发真实消息、不终止真实进程。
- 终止前重抓与 PID 复用校验的测试。
- `quiet` 只表示没有进行中的回合;提示发不出去必须是 `Intervene` 错误,测试要覆盖两者的区别。

## v0.1.9 下载

### 事故

2026-12-22 交互升级卡在 chatgpt 的 deb 下载上,界面 10 分钟不动。临时文件停在 89 MB / 524 MB,进程已死。
`downloadAs` 用 `&http.Client{}` 没有超时,`io.Copy` 不输出任何进度,没有重试,也没有续传;
本机 `https_proxy` 抽风时连接停住,就成了永久挂起。

### 数据形状

```go
type downloadProgress struct {
    Written int64 // 已写入文件的字节数
    Total   int64 // 服务端声明的总字节数;未知时为 -1
    Speed   int64 // 最近一个统计窗口的字节每秒
}
```

### 流程

- `downloadAs(ctx, url, pattern, userAgent, progress)`;`progress` 为 nil 时完全静默。
- 临时文件在入口创建一次,所有重试共用同一个文件,路径不变。
- 每次尝试:启动看门狗,发请求(已有字节时带 `Range: bytes=<written>-`),读响应体,每块上报活动。
- 看门狗:连续 `downloadStallTimeout`(默认 30 秒)没有活动就取消这次尝试;响应头到达与每块字节都会重置计时。
- 206 追加写;200 截断从头写;416 读 `Content-Range: bytes */<total>`,本地大小不小于 total 判完成,否则截断重下;其余非 2xx/206 视为可重试。
- 重试 `downloadMaxRetries`(默认 4)次,退避从 `downloadRetryBase`(默认 2 秒)起翻倍。
- 进度至多每秒一行,写 `o.Out`;`o.Out` 为 nil 时不产生回调。
- 任何失败路径都删临时文件。

### 接缝与测试

- `downloadAsFunc`、`downloadStallTimeout`、`downloadMaxRetries`、`downloadRetryBase` 可替换;测试一律用 `httptest.Server`,不发真实网络请求。
- 用例:正常、nil 静默、停滞超时、206 续传、200 回退、416 判完成、416 截断重下、重试用尽、进度节流、进度行格式、校验不符删临时文件。
- 看门狗 goroutine 在每次尝试结束前收束,`-race` 干净。

### 不做的事

- 不静默绕过代理。继承 `https_proxy` 是 Go 的默认行为,代理坏掉就按停滞超时如实报错。
- 不给下载设整体超时,那会误杀正常的长下载。

## v0.1.10 强制升级开关

### 用户决定

用户报告 orca 与 mcode 总是升级失败。mcode 没有能向运行中会话发指令的入口,闸门只能跳过,
显式点名算失败;orca 在桌面版没运行时 `orca-ide` 返回 `runtime_unavailable`,查会话失败即中止整条。
用户选择加一个强制升级开关,并把 orca 的这个失败提示写清楚。

### 行为

- `--force`:跳过整条会话闸门。不按闸门检测与干预、不查会话、不发收尾提示、不等收尾、不终止任何进程,直接升级;跳过前读一次进程表用来打印警告行。
- 跳过前打印一行警告,列出被忽略的运行中进程(PID 与命令行);没有运行中进程时打印对应文本。
- 显式点名、`all`、交互界面都适用;界面在首行横幅之后提示「已启用 --force，跳过会话闸门」。
- `--dry-run` 与 `--force` 同时给定时按 `--dry-run` 走。
- 不带 `--force` 时行为逐字不变。
- 不恢复 `--kill-running`:`--force` 是「不保护」,不是「强行终止」。

### orca 运行时不可用

`orcaList` 在 `agent list` 或 `terminal list` 失败、且错误码或文本含 `runtime_unavailable` 时,
把错误改写成可执行提示(常见原因是 Orca 桌面版没在运行、读不到运行时元数据,先启动 Orca 桌面版),并保留原始错误文本;
提示里不写死平台相关的路径,具体路径与成因看原始错误。其它错误原样返回。

### 接缝与测试

- `Force && !DryRun` 时 `prepareUpgradeFn` 不被调用,测试断言调用次数为 0。
- 用例:闸门跳过、警告行、`--dry-run` 行为不变、orca 改写与不改写、`--help` 文案、显式点名与 `all` 的传播。
- 不发真实网络请求,不调用真实 `orca-ide`,不终止任何进程。

## v0.1.11 配置管理、卸载与 Antigravity

### 用户决定

- 所有更新项都能用配置管理。一个总配置只记「有哪些 agent、是否开关、对应哪个配置文件」,每个 agent 一个单独配置文件。
- 默认配置放 `tpls/`,可以从 git 仓库的指定目录同步;用户自定义放 `customs/`。
- 卸载只备份不删配置,打印备份包路径与大小,由用户自己决定;不实现 `--purge`。
- 卸载通过 enable 管理,避免卸载后下次 `all` 又装回来。
- 支持 Google Antigravity:CLI 叫 `agy`,桌面版叫 `antigravity`。
- `/setting` 两种入口都要:命令行子命令与交互界面斜杠命令。

### 目录布局

`UPAGT_HOME` 缺省 `~/.upagt`,支持前导 `~`;`UserHomeDir` 失败时回退相对路径 `.upagt`。

```
$UPAGT_HOME/
  config.json    总配置
  tpls/          默认配置,setting sync 整体替换
  customs/       用户自定义,upagt 只在 add 与 remove 时动它
  backups/       卸载前的备份包
```

### 数据形状

```go
// internal/config
type Settings struct {
    Version    int                      `json:"version"`               // 只支持 1
    TplsSource *TplsSource              `json:"tpls_source,omitempty"` // repo、dir、ref
    Agents     map[string]SettingsEntry `json:"agents"`                // 键按字典序输出
}

type SettingsEntry struct {
    Enabled bool   `json:"enabled"`
    Config  string `json:"config,omitempty"` // 相对 $UPAGT_HOME,支持 ~ 与绝对路径
}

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
```

键序由结构体字段顺序定,写出来是固定的。`AgentFile` 的 `name` 可以省略,非空时必须等于文件名或总配置里的键,不等就报错。`note` 只读,`setting show` 原样展示,命令行没有写它的参数;`setting add` 编辑已有 `customs` 文件时会保留它。

解析一律严格。未知键、坏 JSON、非对象的顶层、不是 `1` 的 `version` 都报错。写入用同目录的 `.upagt-*.tmp` 临时文件加 `rename`,任何一步失败都不落盘。

### 合并顺序

一个条目最终生效的字段按三层取,字段级回落:

1. 覆盖文件:`customs/<name>.json`,或总配置 `config` 显式指定的文件。显式指定的路径优先,并且**替换** `customs/<name>.json`,不是第四层;路径不存在或是目录直接报错。
2. 模板:`tpls/<name>.json`。
3. 内置 Go 实现。

`mergeAgentFiles` 逐字段取第一个非空值。内置层只在合并后 `desc`、`check`、`update` 仍为空时才补;`uninstall`、`interrupt`、`config_dir` 直接取合并值,内置不提供。`Sources` 记每个字段来自 `内置`、`模板` 还是 `配置文件`,`setting list` 的来源列与 `setting show` 每行的 `[来源]` 都读它。

### 条目集合

- 总配置存在时以它为准。未列入的名字不出现在 `status`、界面与 `all`,但会打印提示:内置条目一行,`customs` 或 `tpls` 里的文件一行。按名字点名查不到时退出 2。
- 总配置不存在时集合是 14 个内置条目加上 `tpls/` 与 `customs/` 里的文件名,全部开启,行为与旧版本一致。
- 关闭的条目不出现在 `status`、界面与 `all`;按名字点名仍执行,并打印一行提示。
- 纯配置条目(不是内置、又没有 `update`)升级会失败,`setting list` 打印 `警告: 纯配置条目 %s 缺少 update,升级会失败`。

### 中断模板

`interrupt` 非空时**取代**内置会话闸门,`prepareUpgrade` 直接走 `prepareInterrupt`,不再查会话、不发收尾提示、不终止进程。

- 先按 `Session.Patterns` 查进程,没有模式时用条目名本身;查不到进程就打印 `未发现运行中的 %s 进程,跳过中断模板` 并放行。
- 有进程时执行模板。`--dry-run` 只打印 `$ <命令>`,不执行。
- 模板失败时打印 `中断模板失败:`、`命令:` 与 stderr 末 5 行,返回包 `ErrAborted` 的错误,这一条中止。
- 卸载的进程闸门用同一个模板:有同名进程时先跑模板,再查一次。

### setting 子命令

```
upagt setting list                       表格:名字、开关、来源、配置文件、覆盖字段
upagt setting show <name>                每个字段的值与来源
upagt setting add <name> [字段参数]      写 customs/<name>.json 并确保总配置里有它
upagt setting remove <name>              删 customs/<name>.json,回落到 tpls 或内置
upagt setting enable <name>              打开开关,未列入的名字自动补键
upagt setting disable <name>             关闭开关,未列入的名字自动补键
upagt setting sync [--repo URL] [--dir DIR] [--ref REF]
```

- `add` 的字段参数是 `--desc`、`--update`、`--check`、`--uninstall`、`--interrupt`、`--config-dir` 与 `--disabled`。至少要给一个字段,只给 `--disabled` 不算。纯配置条目最终没有 `update` 时报 `纯配置条目 %s 必须提供 update`。
- `add` 先写 `customs/` 再写总配置。总配置写失败时回滚 `customs/`(恢复原文或删掉新文件),回滚也失败时返回合并错误。
- `remove` 只删 `customs/` 里的文件,总配置里显式写的 `config` 路径不会被它清掉。有模板时打印回落到模板,只有内置时打印回落到内置并保留总配置键,两者都没有时从总配置删键。
- `enable` 与 `disable` 对未列入但确实存在的名字自动补键;名字哪儿都没有时报 `未知 agent` 并退出 2。
- 退出码:成功与帮助 0;参数解析错误与未知 agent 2;其它操作错误 1。

### setting sync

- 来源依次取命令行参数、总配置的 `tpls_source`、内置默认(仓库 `https://github.com/fengzhi09/upagt.git`、目录 `tpls`、分支 `main`)。每次成功同步都把生效的 `repo`、`dir`、`ref` 写回总配置,即使全是默认值。
- 用 `git clone --depth 1 --single-branch --branch <ref>` 浅克隆,`GIT_TERMINAL_PROMPT=0`;`PATH` 里没有 `git` 就报错。
- 只取源目录顶层的 `*.json` 普通文件。非 `.json`、子目录、符号链接与非普通文件列进 `跳过`。
- 全部文件先过严格解析,任何一个失败就整体中止,`tpls/` 不变。
- 校验通过后写进 `root/.upagt-sync-stage-*`,再用 `tpls.old` 把整个 `tpls/` 换掉,最后删旧目录。全程不碰 `customs/`。
- 总配置不存在时新建它,条目是内置加上替换后 `tpls/` 与 `customs/` 里的全部名字,全部开启;已存在时只给新出现的模板名字补 `enabled: true`,不删旧键。
- 输出依次是 `repo:`、`dir:`、`ref:`、`commit:`、`新增:`、`更新:`、`删除:`、`跳过:`,然后是每个变化文件里会执行的 `update`、`check`、`uninstall`、`interrupt` 字段,最后一行提醒 `tpls` 里的命令会在升级和卸载时执行。
- `--dir` 必须是仓库内的相对路径,绝对路径、`.`、`..` 与逃出仓库的路径都拒绝。

### uninstall

```
upagt uninstall [--no-backup] [--dry-run] [--force] <name> [<name>...]
```

顺序固定:

1. `uninstall` 命令为空就报错并给补法,不备份。
2. 进程闸门。有同名进程时先跑中断模板,再查一次;仍有进程就中止,列出 PID 与命令行,不终止任何进程。`--force` 跳过检测与中断模板,并打印一行警告。
3. 备份,除非 `--no-backup`。
4. 执行卸载命令。
5. 成功后把总配置里的 `enabled` 置 `false`,并打印怎么恢复。`--dry-run` 在这一步之前返回,不改 enable。

- 卸载命令失败时保留备份并打印 `已保留备份: <路径>（<字节数>）`,enable 不变。写总配置失败同样保留备份。
- 不支持 `all`;未知名字退出 2;任何一个名字失败退出 1。多个名字按顺序执行,先解析全部名字。
- `--no-backup` 与 `--dry-run` 同时给定时以 `--no-backup` 为准,不打印备份计划。

### 备份

- 包名 `backups/<name>-<YYYYMMDD-HHMMSS>.tar.gz`,本地时间。用 `O_EXCL` 创建,同名已存在时依次试 `-2`、`-3`,不覆盖旧包。
- `config_dir` 为空、不存在或不是目录时打印 `跳过备份: …` 并继续卸载。根路径是符号链接时先解析并打印 `配置目录是符号链接，已解析为 <路径>`;目录内部的符号链接仍然不进包。
- 只收普通文件。跳过符号链接与非普通文件;目录名命中 31 个黑名单名字(例如 `sessions`、`cache`、`logs`、`.git`、`node_modules`、`skills`、`plugins`、`bin`)时整棵子树不遍历;扩展名 `.sqlite`、`.db`、`.log`、`.wal`、`.shm` 跳过;大于 1 MiB 的文件跳过。
- 凭据文件按 basename 忽略大小写排除,只对普通文件生效,不看内容。三组数据在 `excludedBackupExts` 旁边:`excludedCredentialBackupNames`(`.credentials.json`、`.credentials.yaml`、`.credentials.yml`、`credentials.json`、`credentials.yaml`、`credentials.yml`、`auth.json`、`server.token`)、`excludedCredentialBackupExts`(`.key`、`.token`、`.env`、`.pem`、`.p12`、`.pfx`)、`excludedCredentialBackupSubstrings`(`secret`、`credential`、`password`、`passwd`、`token`),由 `credentialBackupExcluded(rel)` 判断。`config.toml`、`config.yaml`、`config.json`、`settings.json` 不排除。目录名命中子串不整棵跳过,只判定普通文件的 basename。命中的文件计入跳过文件数与 `credentialSkipped`,不进「最大的跳过文件」列表。
- 备份包与包内条目统一用 `backupFileMode`(0600):`openExclusiveBackup` 用它创建包文件,`writeBackupEntry` 用它写 `tar.Header.Mode`,不保留原文件权限,避免 0600 的凭据进包后被同机其他用户读取。`backups/` 目录本身仍是 0755。
- 一个可打包的文件都没有时不生成空包,打印 `没有可打包的文件（全部被排除或超过 1 MiB）` 并列出最大的三个被跳过文件,卸载照常继续。
- 备份完成时打印包路径、打包文件数、压缩包字节数、`config_dir` 总大小、跳过文件数、跳过凭据文件数、被排除的凭据文件路径列表(相对 `config_dir`,`filepath.ToSlash`,`sort.Strings` 排序,只打印路径不打印内容)与最大的跳过文件。`--dry-run` 的备份计划打印同样的凭据计数与路径列表,仍然不生成包。计数为 0 时不打印路径列表。
- 一个可打包的文件都没有时,真实备份与 `--dry-run` 都要先打印凭据计数与路径列表,再打印 `没有可打包的文件（全部被排除或超过 1 MiB）` 与最大的跳过文件;两条路径的凭据信息必须一致,真实备份仍然不生成空包、返回空路径。
- `uninstallUsageText` 的说明写明:包与包内条目权限 0600、按文件名排除凭据文件(简述三类规则)、通用配置照常进包、输出会列出被排除的凭据文件名且不打印内容、恢复时凭据需要自己单独留存、卸载前先跑 `--dry-run` 查看名单并自行复制留存。
- 升级前(`UpgradeChecked` 里,平台检查之后、闸门与 `--force` 之前)扫描 `backups/`,按条目名精确匹配 `<name>-<时间戳>[-<序号>].tar.gz`,时间戳新的在前,逐个打印 `发现备份包: <路径> (<字节数>)`。只提示,不自动恢复。

### 界面斜杠命令

- 按 `/` 打开输入行,提示符 `命令> `。`Enter` 提交,`Esc` 关闭,`Backspace` 删字符。输入行打开时表格按键全部失效,回车不会启动已勾选行的升级。
- 首词必须是 `setting`,否则记一行 `未知命令: /<首词>`。`/upgrade` 与 `/uninstall` 因此都被拒绝。空参数等于 `setting list`。
- 走 `internal/setting` 的同一个 `Execute`,stdout 与 stderr 都收进日志区;成功且没有输出时补一行 `✓ setting <参数> 完成`;解析错误时补上用法。
- 写操作成功且 `Changed` 为真时重新加载条目,保留旧行的探测状态,只对新增行重新探测;重载失败记一行 `重新加载配置失败: …`。
- 没有引入 `bubbles/textinput`,输入行自己管字符串,免得改 `go.sum`。
- 界面按名字查升级目标时先查表格数据源 `m.agents`,找不到再回落到内置 `agent.Lookup`。表格数据源来自配置注册表,所以 `customs/` 里的纯配置条目在界面里也能升级;`/setting` 写操作重载 `m.agents` 之后立即生效,不是快照。

### Antigravity

两个条目都是模板条目,不在内置注册表里,同步 `tpls/` 后才出现。`agents.json` 里 `agy` 声明六个平台,`antigravity` 只声明 `linux/amd64` 与 `linux/arm64`,其余平台 `all` 会跳过。

- `agy`:`check` 是 `agy --version`,`update` 是 `agy update`,`config_dir` 是 `~/.gemini/antigravity-cli`。`update` 子命令来自 `agy --help`,没有实际执行过。
- `antigravity`:`check` 先读 `~/.config/Antigravity/logs/main.log` 里的 `Starting app (v…)`,读不到再退回 `/opt/Antigravity/resources/app.asar`。**不能跑 `antigravity --version`,它会拉起 IDE。**
- `antigravity` 的 `update` 按 `uname -m` 选 `linux-x64` 或 `linux-arm` 包,解析官方下载页拿 tarball 地址,解包后先确认可执行文件存在,再 `sudo` 覆盖安装目录。安装目录取 `/opt/Antigravity`,`~/.local/bin/antigravity` 是符号链接时取它的目标目录;`/`、`/usr`、`/opt`、`$HOME` 与空值都判为不安全并中止。没有官方校验和。

### 接缝与测试

- 配置层:严格解析的失败用例、原子写、字段级覆盖、来源标注、未列入条目、纯配置条目。
- `setting`:六个子命令的读写与回落、`add` 的回滚、`enable` 与 `disable` 的自动补键、退出码。
- `setting sync`:本地 `file://` 仓库的同步、源里删掉的文件随之消失、`customs/` 字节不变、坏文件整体中止、`git` 缺失、来源写回与复用、跳过条目。
- `uninstall`:桩命令下的顺序、备份内容与排除规则、同名不覆盖、符号链接根目录、0 个可打包文件、卸载失败不改 enable、进程闸门不终止进程。
- 备份提示:文件名精确匹配与排序。
- 界面:输入行、按键隔离、六个子命令、写后重载、斜杠命令不触发升级。

### 不做的事

- 不删用户配置,也不实现 `--purge`。
- 不自动恢复备份包。
- 界面斜杠命令不触发升级或卸载。
- 不校验 `tpls/` 里的命令内容,只做严格字段解析;同步来源必须可信。

## kimi-desktop 按架构分支（未发布）

官方桌面版只有 x86_64,`linux/arm64` 上改用 Kimi CLI 的本地 web UI 套壳。只有 `linux/arm64` 走这条分支,其余平台保持原链路。

- 判定:`kimiDesktopShell(goos, goarch)` 只对 `linux/arm64` 为真,用 `runtimeGOOS()` 与 `runtimeGOARCH()` 调用。
- 套壳的三个文件,路径基于 `os.UserHomeDir()`:`~/.local/bin/kimi-code-app.sh`(0755)、`~/.local/share/applications/kimi-code-app.desktop`(0644)、`~/.local/share/icons/kimi-code.svg`(0644)。脚本与图标用 `//go:embed` 从 `internal/agent/assets/` 读;desktop 是带 `{{EXEC}}` 与 `{{ICON}}` 占位符的模板,安装时换成解析出的绝对路径,源码里不写死用户名。
- 写文件:目标不存在就新建并打印 `新建`;内容相同打印 `未变`,不备份也不覆盖;内容不同先备份到 `<路径>.bak-<YYYYMMDD-HHMMSS>`(用 `O_EXCL` 抢文件名,冲突依次 `-2`、`-3`,不覆盖已有备份),备份成功才用 `config.AtomicWriteMode` 原子覆盖。`--dry-run` 只打印 `将新建` / `将备份` / `将覆盖`。
- `Current`:脚本或 desktop 任一缺失、或 `kimi` 不在 `PATH` 都返回 `ErrNotInstalled`;否则返回 `kimi --version`。图标不参与判定,删掉图标后仍算已安装,下次升级补回。
- `Latest`:arm64 不查清单 `version`,直接读 `kimiDesktopCLILatestURL`(`https://code.kimi.com/kimi-code/latest`,纯文本),空响应报错;其余平台仍然清单 `version` 优先。
- `Upgrade`:清单 `url` 与 `version` 在 arm64 都不适用,各有值时各打印一行说明后忽略;`kimi` 不在 `PATH` 时报错并提示 `upagt kimi`;先写三个文件,再用 `kimiCLILatestVersion` 比较 CLI 版本,落后时调 `kimiCLIUpgrade`(默认 `kimiAgent.UpgradeChecked`,带 `kimi` 自己的会话闸门与 allow-scripts 预处理),已是最新或探测失败只打印一行。
- `Session`:`kimiDesktopRunningPattern(goos, goarch)` 在 `linux/arm64` 返回空串,不做运行检测;其余平台不变。
- `Interactive`:arm64 只在「非演练、CLI 落后或探测不出、且 `SudoNeedsPassword()`」时为真;amd64 仍是 `desktopNeedsTerminal(o)`。arm64 的最新版本探测带 3 秒限时,断网时界面不会卡到 60 秒;`kimiCLICurrent` 与 `Upgrade` 的探测不设限时。
- `agents.json`:`kimi-desktop` 的 `platforms` 加 `linux/arm64`。`tpls/kimi-desktop.json` 的 `update` 与 `check` 保持空,`uninstall` 先判 `uname -s` 为 Linux 再按 `uname -m` 分支:amd64 走 `sudo apt-get remove -y kimi-code-app`,arm64 删三个套壳文件,其余架构报错退出。
- 接缝与测试:`kimiDesktopCLILatestURL`、`kimiDesktopNow`、`kimiDesktopSudoNeedsPassword`、`kimiCLIUpgrade` 都可替换;测试用临时 `HOME` 与桩 `kimi`,不写本机文件,不跑 npm 或 sudo。
- 套壳脚本的 Chrome 参数:`--app=<url>`、`--class=KimiCode`、`--user-data-dir="$STATE_DIR/chrome-profile"`、`--no-first-run`、`--no-default-browser-check`。独立配置目录让脚本在 Chrome 已在运行时也开出自己的实例,`--class` 才生效;目录留在状态目录里,卸载时保留,`tpls/kimi-desktop.json` 的 `note` 已写明。
- 状态目录权限(2026-12-25):`mkdir -p "$STATE_DIR"` 之后 `chmod 700 "$STATE_DIR"`;`url` 与 `server.log` 已存在时各 `chmod 600`;`: >"$LOG_FILE"` 之后与写完 `url` 之后各 `chmod 600`;`open_app()` 只在 `google-chrome` 分支里先 `mkdir -p "$STATE_DIR/chrome-profile"` 再 `chmod 700`,走 `xdg-open` 的机器不建这个目录。脚本没有 `set -e`,`chmod` 失败不中止,也不重定向 stderr,不加 `|| true`。四条路径(启动新实例、复用已有实例、启动失败、没有 Google Chrome)收敛到同一组权限:目录 700、`url` 600、`server.log` 600、`chrome-profile` 700(最后一条不建 `chrome-profile`)。本机已装的脚本不含这段,真实状态目录仍是 775/664,要等下一次升级覆盖脚本并启动一次才收敛。
- 真机实测(2026-12-24,报告 `/tmp/accept-upagt-real-arm64.md`):升级(内容相同走「未变」)、卸载(临时 `UPAGT_HOME` 加 `setting sync` 提供卸载命令)、新装(三个「新建」)、内容不同时的备份加覆盖与 `kimi web` 套壳都真实跑通。实测发现 Chrome 已在运行时 `--class=KimiCode` 不生效,窗口 `WM_CLASS` 是 `("127.0.0.1", "Google-chrome")`;按上一条传独立 `--user-data-dir` 后,实测 `WM_CLASS` 变成 `("127.0.0.1", "KimiCode")`。CLI 落后时的 sudo 升级、清单 `url` 与 `version` 被忽略的提示、断网都没有在真机上触发。

