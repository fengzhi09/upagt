# upagt 设计文档

## 目标

一个 Go 写的命令行工具 `upagt`,用来查看并升级本机的 AI Agent CLI。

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
- 本机验证只用 `--dry-run`、`status`、`--help`、单元测试和交叉编译,不执行真实升级。

## 目录结构

```
upagt/
  main.go                 入口、参数解析、清单加载链
  agents.json             平台支持矩阵与可选的版本、地址覆盖(go:embed 内置)
  internal/agent/         Agent 注册表与各 agent 实现
  internal/ver/           版本号归一化与比较
  internal/manifest/      清单解析、加载、合并、平台判定
  internal/tui/           bubbletea 界面
  install.sh              curl | sh 安装脚本
  install.ps1             Windows PowerShell 安装脚本
  scripts/release.sh      六平台交叉编译与发布
  README.md               用法、agent 表、平台矩阵、安装方式
  docs/DESIGN.md          本文件
  LICENSE
  .gitignore
```

## 数据结构

```go
type Opts struct {
    GHProxy  string      // 下载前缀,例如 https://ghfast.top/;为空表示直连
    DryRun   bool        // 只打印将要执行的命令
    Manifest *manifest.Manifest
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
}
```

`ActionFor` 按探测状态映射升级动作:`StateNotInstalled` → `ActionInstall`(`新装`),`StateUnsupported` → `ActionUnsupported`(`不支持`),`StateUpToDate` 与 `StateUpgradable` → `ActionUpdate`(`更新`),`StateUnknown` → `ActionUnknown`(`未知`,探测失败时不断言是新装还是更新)。

注册表是 `var All = []Agent{...}`,按名字字母序固定。名字即命令行参数。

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
- 非交互升级时,每个 agent 在版本行之后打印一行 `动作: <新装|更新|不支持|未知>`;版本查询失败时状态为 `StateUnknown`,仍打印 `动作: 未知`。不支持当前平台的 agent 仍走 `UpgradeChecked` 并计入失败。

## 平台支持

平台判定的唯一权威来源是清单。

- `agent.Platform()` 把 `runtime.GOOS` 与 `runtime.GOARCH` 渲染成 `os/arch`。
- `Manifest.Supports(name, platform)` 返回两个值:是否支持、清单是否对该 agent 声明过平台。清单没提的 agent 视为支持。
- 别名容错:`x86_64` 与 `x64` 归一到 `amd64`;`arm_64` 与 `aarch64` 归一到 `arm64`;`macos`、`osx`、`mac` 归一到 `darwin`;`win`、`win32`、`win64`、`windows` 归一到 `windows`。
- 不支持时 `Evaluate` 直接短路返回 `StateUnsupported`,不联网;`UpgradeChecked` 拒绝升级并返回错误。
- 各 agent 按平台选资产:Orca 从 release 的 assets 里按扩展名与架构匹配;ZCode 按 `<dir>-<arch>/ZCode-<v>-<suffix>.<ext>` 拼地址;npm 类 agent 走 npm,Windows 上用 `cmd /c npm` 且不加 sudo。
- 读本机版本按平台分派:Linux 用 `dpkg-query`,macOS 用 `defaults read` 读 Info.plist,Windows 用 `reg query` 读 DisplayVersion。
- 安装按扩展名分派:`.deb` 走 `apt-get install`,`.exe` 走 NSIS 静默安装,`.dmg` 走 `hdiutil` 挂载后拷贝 `.app`。

## Agent 表

| name | 当前版本探测 | 最新版本来源 | 升级动作 |
|---|---|---|---|
| claude | `claude --version` → `2.1.301 (Claude Code)`,取第一个 token | `https://registry.npmjs.org/@anthropic-ai/claude-code/latest` 的 `version` | `sudo npm install -g @anthropic-ai/claude-code@latest` |
| codex | `codex --version` → `codex-cli 0.177.0`,取最后一个 token | npm `@openai/codex` | `sudo npm install -g @openai/codex@latest` |
| comfyui | `git -C ~/ComfyUI rev-parse --short HEAD` | `git -C ~/ComfyUI ls-remote origin HEAD`,取短 sha(不调用 GitHub API) | `git -C ~/ComfyUI pull`;不是 git 仓库时 clone |
| dsh | `dsh --version` → `0.2.2-rc.5` | npm `@deepseek-ai/dsh` | `sudo npm install -g @deepseek-ai/dsh@latest` |
| kimi | `kimi --version` → `2.9.0` | npm `@moonshot-ai/kimi-code` | `sudo npm install -g @moonshot-ai/kimi-code@latest` |
| mcode | `mcode --version` → `0.8.2` | npm `@minimax-ai/code` | `mcode update`;未安装时 Windows 走 `powershell -NoProfile -Command "irm https://filecdn.minimax.chat/public/install.ps1 | iex"`,Linux 与 macOS 走 `curl -fsSL https://filecdn.minimax.chat/public/install.sh | bash`。已安装执行前打印提示:更新会替换正在运行的 mcode 运行时 |
| orca | Linux `dpkg-query -W -f='${Version}' orca-ide` | `https://api.github.com/repos/stablyai/orca/releases/latest` 的 `tag_name` 与 assets 的 `browser_download_url`;API 不可用或被限流时用 `git ls-remote --tags --refs` 取最新 tag,再按资产命名规则拼下载地址 | 下载对应平台安装包(下载链接加 `--gh-proxy` 前缀)并安装;`pgrep` 命中时提示装完要重启应用 |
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
- 升级全部结束后保留结果汇总,按 `q` 退出。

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
