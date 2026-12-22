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
}
```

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

## 平台支持

平台判定的唯一权威来源是清单。

- `agent.Platform()` 把 `runtime.GOOS` 与 `runtime.GOARCH` 渲染成 `os/arch`。
- `Manifest.Supports(name, platform)` 返回两个值:是否支持、清单是否对该 agent 声明过平台。清单没提的 agent 视为支持。
- 别名容错:`x86_64` 与 `x64` 归一到 `amd64`;`arm_64` 与 `aarch64` 归一到 `arm64`;`macos`、`osx`、`mac` 归一到 `darwin`;`win`、`win32`、`win64`、`windows` 归一到 `windows`。
- 不支持时 `Evaluate` 直接短路返回 `StateUnsupported`,不联网;`UpgradeChecked` 拒绝升级并返回错误。
- 各 agent 按平台选资产:Orca 从 release 的 assets 里按扩展名与架构匹配;ZCode 按 `<dir>-<arch>/ZCode-<v>-<suffix>.<ext>` 拼地址;npm 类 agent 走 npm,Windows 上用 `cmd /c npm` 且不加 sudo。
- 读本机版本按平台分派:Linux 用 `dpkg-query`,macOS 用 `defaults read` 读 Info.plist,Windows 用 `reg query` 读 DisplayVersion。
- 安装按扩展名分派:`.deb` 走 `apt-get install`,`.exe` 走 NSIS 静默安装,`.dmg` 走 `hdiutil` 挂载后拷贝 `.app`,`msix` 走 `Add-AppxPackage`。桌面版的下载地址常不带扩展名,所以按渠道声明的包类型分派,下载后再按服务端给的文件名或最终 URL 核对类型。
- 桌面版按平台选资产:`chatgptDesktopAsset`、`claudeDesktopAsset`、`comfyDesktopAsset`、`kimiDesktopAsset`、`mcodeDesktopAsset` 五张表各返回下载地址与包类型。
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
| kimi-desktop | Linux `dpkg-query` 包 `kimi-code-app`;macOS Info.plist `Kimi Code`;Windows `reg query` | `https://code.kimi.com/kimi-code/desktop/latest-linux.yml`、`latest-mac.yml`、`latest.yml` 的顶层 `version` | 下载 `https://code.kimi.com/kimi-code/desktop/download/` 下的 `KimiCode-linux-amd64.deb`、`KimiCode-mac-x64.dmg`、`KimiCode-mac-arm64.dmg`、`KimiCode-win-x64.exe` 并安装 |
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
- 五个桌面版的 `Interactive` 都是"非演练且 sudo 需要密码",因为装 deb 要 root。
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

- 不做卸载、不做安装(除各 agent 升级动作里自带的安装分支)。
- 不做配置文件;参数与环境变量足够。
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
| kimi-desktop | None | 现有 `kimiDesktopRunningPattern` | 无 | 无 |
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

