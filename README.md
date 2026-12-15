# upagt

查看并升级本机的 AI Agent CLI 与官方桌面版。一个 Go 写的独立命令行工具,支持 Linux、macOS、Windows 的 x86_64 与 arm64。

## 安装

```sh
# GitHub
curl -fsSL https://raw.githubusercontent.com/fengzhi09/upagt/main/install.sh | sh

# Gitee(国内网络)
curl -fsSL https://gitee.com/fengzhi09/upagt/raw/main/install.sh | sh
```

Windows PowerShell:

```powershell
irm https://raw.githubusercontent.com/fengzhi09/upagt/main/install.ps1 | iex
```

脚本按平台下载对应产物、校验 sha256,装到 `INSTALL_DIR`(默认 `$HOME/.local/bin`)。可用环境变量:

| 变量 | 默认 | 作用 |
|---|---|---|
| `INSTALL_DIR` | `$HOME/.local/bin` | 安装目录 |
| `UPAGT_VERSION` | 最新 Release | 指定版本 |
| `UPAGT_REPO` | `fengzhi09/upagt` | GitHub 仓库 |
| `UPAGT_GITEE_REPO` | `fengzhi09/upagt` | Gitee 仓库 |
| `UPAGT_BASE` | GitHub Release 地址 | 直接指定下载地址前缀 |

## 用法

```
upagt                      进入交互界面,空格勾选要升级的 agent
upagt all                  升级全部 agent
upagt <name> [<name>...]   升级指定 agent
upagt status [name...]     非交互表格:当前版本、最新版本、状态
upagt all status           同上,status 与 all 都是标志位,顺序无关
upagt --help               显示帮助
```

| 参数 | 作用 |
|---|---|
| `--dry-run` | 只打印将要执行的命令 |
| `--gh-proxy[=URL]` | 给 GitHub 下载链接加前缀,默认 `https://ghfast.top/`;只作用于 github.com 的下载地址,zcode 与 mcode 的 CDN 不受影响 |
| `--manifest <URL 或文件>` | 指定清单,覆盖平台支持、最新版本与下载地址 |
| `--version` | 显示 upagt 版本 |

交互界面按键:`↑/↓` 或 `j/k` 移动,`空格` 勾选,`a` 全选可升级,`r` 重新查询,`enter` 开始升级,`q` 退出。

界面是全屏渲染,每一行按终端宽度截断,不折行;终端窄到放不下完整版本号时,两个版本列会收窄(下限 8 列),宽度 49 列及以上时状态列完整可见,更窄时状态列被截断,41 列及以下整列消失;80 列及以上版本列保持 22 列;宽度按显示宽度算(中文与 emoji 占 2 列,组合字符与变体选择符占 0 列)。开始升级后显示两行进度:

- `主进度:第 k/n 个 · 成功 x · 失败 y`
- `子进度:<spinner 或结果标记> <name> [<动作>] <当前 agent 输出的最后一行>`

全部跑完后显示汇总行 `完成:成功 x 个,失败 y 个`(演练模式是 `演练结束:…`)和逐条结果行。终端高度放不下全部结果行时,优先保留失败项,其余从新到旧补,放不下的部分用 `… 另有 N 条结果未显示` 标出;只放得下一行时不输出 `结果:` 标签,那一行给失败明细;一行都放不下时整个结果区不输出,汇总计数始终在。

需要交互的 agent(mcode 已安装时的 `mcode update`、pi 未安装时的官方安装脚本,以及 `sudo` 需要密码时的所有 agent)会暂停界面、把终端交给子进程,提示正常显示也能回答;子进程结束后界面自动恢复。不需要交互的 agent 走流式输出,输出按行进界面,缓冲只留最后 5 行,并且不把 stdin 交给子进程,免得它抢按键。`--dry-run` 一律不交互。

```sh
upagt
upagt kimi codex
upagt orca --gh-proxy
upagt --dry-run all
```

## 支持的 agent

| name | 当前版本探测 | 最新版本来源 | 升级动作 |
|---|---|---|---|
| chatgpt | Linux `dpkg-query` 包 `chatgpt`;macOS Info.plist `ChatGPT`;Windows 先查 MSIX 包 `OpenAI.Codex`,再退回注册表 | Linux:apt 索引;macOS 与 Windows 没有版本接口 | Linux:装 apt 源里的 pool deb;macOS:`ChatGPT.dmg`;Windows:MSIX |
| claude | `claude --version` | npm `@anthropic-ai/claude-code` | `npm install -g @anthropic-ai/claude-code@latest --allow-scripts=@anthropic-ai/claude-code` |
| claude-desktop | Linux `dpkg-query` 包 `claude-desktop`;macOS Info.plist `Claude`;Windows 注册表 | Linux:apt 索引;macOS 与 Windows 没有版本接口 | Linux:校验 key 指纹后写官方 keyring 与源,再装 pool deb;macOS 与 Windows:`claude.ai` 的 redirect 地址 |
| codex | `codex --version` | npm `@openai/codex` | `npm install -g @openai/codex@latest` |
| comfyui | `git -C ~/ComfyUI rev-parse --short HEAD` | `git ls-remote origin HEAD` | `git -C ~/ComfyUI pull`,不是仓库时 clone |
| comfyui-desktop | Linux `dpkg-query` 包 `comfyui-desktop-2`;macOS Info.plist `Comfy Desktop`;Windows 注册表 | Linux:apt 索引;macOS 与 Windows:GitHub release 的 `tag_name` | Linux:装 apt 源里的 pool deb;macOS 与 Windows:从 ToDesktop 下载对应平台的文件 |
| dsh | `dsh --version` | npm `@deepseek-ai/dsh` | `npm install -g @deepseek-ai/dsh@latest` |
| kimi | `kimi --version` | npm `@moonshot-ai/kimi-code` | `npm install -g @moonshot-ai/kimi-code@latest` |
| kimi-desktop | Linux `dpkg-query` 包 `kimi-code-app`;macOS Info.plist `Kimi Code`;Windows 注册表 | `code.kimi.com` 的 electron-builder 清单 `latest-linux.yml` / `latest-mac.yml` / `latest.yml` | 下载 `code.kimi.com` 的 deb、dmg、exe 并安装 |
| mcode | `mcode --version` | npm `@minimax-ai/code` | `mcode update`;未安装在 Windows 走 `install.ps1`,其它平台走 `install.sh` |
| mcode-desktop | Linux `dpkg-query` 包 `minimax-code-desktop`;macOS Info.plist `MiniMax Code`;Windows 注册表 | `filecdn.minimax.chat` 的 `latest-mac.yml` / `latest.yml` | 按版本号拼 `filecdn.minimax.chat` 的 dmg、exe 并安装 |
| orca | dpkg / Info.plist / 注册表 | GitHub Releases API | 下载对应平台安装包并安装 |
| pi | `pi --version`,不在 `PATH` 时跑托管标记里的入口 | npm `@earendil-works/pi-coding-agent` | 按安装形态分派:托管安装跑标记里的官方入口加 `update`;npm 安装 `npm install [-g] --prefix <前缀> @earendil-works/pi-coding-agent@latest`;未安装走官方安装脚本 |
| zcode | dpkg / Info.plist / 注册表 | 官网下载页 | 下载对应平台安装包并安装 |

升级输出会在版本行后打印一行 `动作: 新装 / 更新 / 不支持 / 未知`,交互界面的结果行会在结果前标注 `[新装]`、`[更新]`、`[不支持]` 或 `[未知]`。未安装对应 `新装`,已是最新与可升级对应 `更新`,不支持当前平台对应 `不支持`,版本探测失败对应 `未知`。`未知` 只表示版本探测失败,upagt 仍会尝试执行升级动作。`upagt all` 会跳过清单声明不支持当前平台的条目,打印一行 `跳过 …:当前平台 … 不支持`,跳过不算失败;显式点名不支持的条目仍然报错并返回非零。渠道没有最新版本接口时(桌面版在 macOS 与 Windows 上多数如此),`status` 与交互界面显示 `最新未知`,不再显示查询失败;`a` 键会把"已安装且最新未知"的行也算进可勾选范围。

npm 类 agent 在 Linux 与 macOS 上带 `sudo`,在 Windows 上用 `cmd /c npm` 且不加 sudo。

只有 claude 的升级命令带 `--allow-scripts=@anthropic-ai/claude-code`。npm 12 默认跳过安装脚本,而 `@anthropic-ai/claude-code` 靠 `postinstall` 装原生二进制,不带这个参数会把 claude 装坏。命令行上的 `--allow-scripts` 会整体覆盖 `.npmrc` 里的列表,所以 codex 与 dsh 不带,kimi 仍走 `ensureKimiAllowScripts` 改用户级配置。

升级后会重新探测一次版本:探测失败报 `升级后版本探测失败`;探测到的状态不是"已是最新"就报失败,并在文案里说明"升级命令已返回成功,但版本没有变化"。`--dry-run` 不做这一步校验。升级命令退出码 0 但什么都没升级的情况(例如没有终端时跑 `mcode update`)因此会被报成失败,而不是报成完成。渠道没有最新版本接口时不做这步校验,只打印一行提示,说明已按官方渠道安装了最新包。

pi 的升级命令按安装形态选,只认能确定的布局,认不出就不猜:

- 官方托管安装:从入口所在目录与解析软链后的目录各自向上找 `install/managed-install.json` 或 `managed-install.json`,读标记里的 `entrypoint.path`,入口文件必须存在。入口路径或解析后的路径等于标记入口,或解析后的路径落在该安装的 `install/` 目录下,才判托管。向上找不设层数上限,所以软链直指 release 里的 `cli.js` 也判得对;祖先里无关的同名文件不算标记。更新时跑标记里的官方入口加 `update`,不用 `PATH` 里的 `pi`,所以从 release 的 `.bin` 直接启动也能升级。
- `PATH` 里没有 `pi` 时,依次看 `PI_MANAGED_INSTALL_ROOT`、`PI_CODING_AGENT_DIR`、`$HOME/.pi/agent/install/managed-install.json`,命中就算已安装并走更新,不会被当成未安装。
- 解析软链后路径里 `node_modules` 后面紧跟 `@earendil-works/pi-coding-agent`:npm 安装。`node_modules` 的父目录叫 `lib` 是 POSIX 全局,前缀取它的上一级,命令带 `-g`;入口在 `<前缀>/node_modules/.bin` 是本地前缀,命令不带 `-g`。
- Windows 上入口所在目录里有 `node_modules/@earendil-works/pi-coding-agent`:全局安装,前缀是该目录,命令带 `-g`。
- 其余情况(包括别人的同名 pi 包)先打印提示再试 `pi update`。
- 未安装时走 `https://pi.dev/install.sh`,Windows 用 `install.ps1`。

只有全局安装的前缀不可写时才加 `sudo`。本地前缀永远不加 `sudo`,不可写时直接报错,避免在项目目录里生成 root 属主的文件。`--dry-run` 不探测可写性,全局安装会提示可能改用 `sudo`。

pi 的 `sudo` 规则与其它 npm 类 agent 不同:其它 agent 一律带 `sudo`,pi 只在全局前缀不可写时带。

## 桌面版

五个桌面版是独立条目,与 CLI 并列:`upagt chatgpt`、`upagt claude-desktop`、`upagt all` 一起升。条目按厂商声明的平台写进 `agents.json`,本机不支持的显示"不支持"。

Linux 上三个条目走官方 apt 源:

- chatgpt:`https://persistent.oaistatic.com/codex-app-prod/linux/deb`,包名 `chatgpt`。deb 安装时自己写源,所以 upagt 不写 keyring 也不写源文件。
- claude-desktop:`https://downloads.claude.ai/claude-desktop/apt/stable`,包名 `claude-desktop`。upagt 下载官方 key,用 `gpg --show-keys` 读指纹,指纹必须等于 `31DDDE24DDFAB679F42D7BD2BAA929FF1A7ECACE`,不符就中止并且不写任何文件;相符才用 `sudo install` 写 `/usr/share/keyrings/claude-desktop-archive-keyring.asc` 与 `/etc/apt/sources.list.d/claude-desktop.list`。
- comfyui-desktop:`https://dl.comfy.org/apt`,包名 `comfyui-desktop-2`。deb 自己写源,upagt 不写 keyring。

装包的做法:

- 从索引 `dists/<suite>/<component>/binary-<arch>/Packages` 取最新版本、pool 文件名与 SHA256。
- pool deb 由 upagt 自己下载,下载后用标准库 `crypto/sha256` 核对索引里的 SHA256,不符就中止;索引没给 SHA256 时打印警告并照常安装。
- 用 `apt-get install` 装这个 deb,依赖由 apt 解析。
- 已装版本不比索引里的新就跳过安装,不做降级;两者无法比较时也跳过。
- 源里版本号解析不了的条目,只有能用 Debian 规则证明比选中的版本旧时才静默跳过;证明不了、或者它更新,整条通道报错并提示可以用 `--manifest` 覆盖版本。
- pool 路径含 `..` 或以 `/` 开头时拒绝。
- 写完源后只刷这一个源:`apt-get update -o Dir::Etc::sourcelist=<源文件> -o Dir::Etc::sourceparts=/dev/null`,不碰其它源。

安装前的检查与版本比较:

- 应用还在运行时拒绝安装,提示先退出应用;`--dry-run` 不做这个检查。
- 下载的文件按服务端给的文件名或最终 URL 核对扩展名,类型不符就拒绝安装,避免把 AppImage 当 dmg 装。
- Linux 上的版本比较用 Debian 规则:优先 `dpkg --compare-versions`,dpkg 不可用时退回 epoch 加语义版本,所以 `0.14.6-2` 比 `0.14.6-1` 新。

## 平台支持

平台矩阵的唯一权威来源是仓库里的 `agents.json`。某个 agent 不支持当前平台时,`status` 与交互界面都显示"不支持",并且不联网查询、不执行升级。

目前 9 个 CLI 在六个平台(linux、darwin、windows 各 amd64 与 arm64)都有对应产物;Orca 与 ZCode 的 12 个下载地址已逐一验证可下载。五个桌面版按厂商声明的平台写进清单:chatgpt 与 claude-desktop 是六个平台;comfyui-desktop 没有 darwin/amd64;kimi-desktop 没有 linux/arm64 与 windows/arm64;mcode-desktop 只有 darwin 与 windows。所以在 linux/arm64 上 kimi-desktop 与 mcode-desktop 显示"不支持"。收窄支持范围不需要改代码,改 `agents.json` 即可。

## agents.json

```json
{
  "agents": {
    "orca": {
      "platforms": ["linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64", "windows/arm64"]
    },
    "zcode": {
      "version": "4.2.0",
      "url": "https://cdn-zcode.z.ai/zcode/electron/releases/4.2.0/linux-arm64/ZCode-4.2.0-linux-arm64.deb",
      "platforms": ["linux/amd64", "linux/arm64"]
    }
  }
}
```

- `platforms`:支持的平台列表,写法 `os/arch`。别名容错:`x86_64` 与 `x64` 归一到 `amd64`,`arm_64` 与 `aarch64` 归一到 `arm64`,`macos`、`osx`、`mac` 归一到 `darwin`,`win*` 归一到 `windows`。省略时沿用内置清单里的平台矩阵;内置清单里没有的 agent 省略则视为不限制。
- `version`:可选,覆盖该 agent 的最新版本号。桌面版也认它,写了就不再查官方索引或清单。
- `url`:可选,覆盖下载地址,deb、exe、dmg 类 agent 直接用它。桌面版也认它:chatgpt 与 claude-desktop 按当前平台的包类型装这个地址;comfyui-desktop、kimi-desktop 与 mcode-desktop 按地址的扩展名分派,不带扩展名的地址会报"不知道如何安装"。

加载顺序:`--manifest` 或 `UPAGT_MANIFEST` → GitHub raw → Gitee raw → 二进制内置默认。远程清单按字段覆盖内置条目,省略的字段沿用内置值;`UPAGT_MANIFEST_URLS` 可用逗号分隔改默认来源列表。GitHub 与 Gitee 两个仓库上的 `agents.json` 保持一致。

## 从源码构建

```sh
go build -o upagt .
go test ./...
```

依赖只有标准库与 `charm.land/bubbletea/v2`、`charm.land/bubbles/v2`。

## 发布

```sh
scripts/release.sh v0.1.0
```

交叉编译六个平台、打包、生成 `checksums.txt`,然后发布到 GitHub;设置 `GITEE_TOKEN` 后同时发布到 Gitee。

## 已验证与未验证

已验证(linux/arm64):

- `go vet`、`go test ./...`、六平台交叉编译。
- `--help`、`status`、四个 `--dry-run` 组合。
- 交互界面在 pty 下空格勾选、`q` 退出。
- 清单声明不支持时返回"不支持"且不联网。
- pi 的升级路径在沙箱安装上用 `--dry-run` 验证:托管安装不在 `PATH`、从 release 的 `.bin` 启动、额外一层软链、npm 本地前缀、未安装。npm 全局形态、祖先无关标记与 Windows 分支由单元测试覆盖。
- 空 `PATH` 下 `--dry-run all`:每个未安装的 agent 都打印安装命令而不是报错。
- 交互界面在 120x40、100x24、60x30 与 20 列终端下的渲染:没有重复表头、列对齐、没有折行、没有替换字符。
- 主进度、子进度、汇总行与逐条结果行;24 行终端放不下 8 条结果时,失败行仍在屏上并有 `… 另有 N 条结果未显示`。
- 交互接管:在 `/tmp` 副本里用假 agent 实测,提示能显示也能回答,界面恢复后完好,汇总计数正确。
- 升级后版本校验:假 agent 升级后版本变化时判成功,版本不变时判失败并带上说明。
- 独立验收(mcode 会话)复核了 agent 层、界面层与 v0.1.4 的回归项。
- 14 个条目:`status` 列出全部 14 行;`--dry-run chatgpt claude-desktop comfyui-desktop` 成功 3 个失败 0 个;`--dry-run all` 首行打印 `跳过 kimi-desktop mcode-desktop:当前平台 linux/arm64 不支持`,成功 12 个失败 0 个,退出码 0。
- 桌面版的单元测试:apt 索引解析(取最新、epoch、跳过解析不了的版本、拒绝危险 pool 路径、返回 SHA256)、Debian 版本比较、pool deb 的 SHA256 校验、key 指纹校验、下载文件类型校验、五个条目在各平台的资产表。
- chatgpt 与 claude-desktop 两个 apt 源的 arm64 真实索引用 `parseAptPackages` 解析过,拿到的版本与 pool 文件名与官方源一致。
- 交互界面 14 行在 100x24、80x24、100x19(列表窗口化,出现"下面还有 7 个")与 60x20 的渲染。

未验证:

- Windows 与 macOS 上的实际安装路径:NSIS 静默安装、dmg 挂载拷贝、注册表与 Info.plist 读版本。
- 任何真实升级动作,本机只跑过 `--dry-run`。
- pi 在 Windows 上的 npm 分支与 `install.ps1` 分支只经过编译与单元测试。
- mcode 在 Windows 未安装时走 `install.ps1` 的分支只经过交叉编译,未在 Windows 上运行。
- 真实 `sudo` 密码输入下的终端接管:本机 `sudo -n true` 退出码 0,不需要密码,这条分支没跑到。
- 真实 `mcode update` 与 pi 官方安装脚本的交互接管:只在假 agent 上验证过。
- 升级后版本校验在真实升级上的表现:本机真实 agent 只跑过 `--dry-run`。
- 五个桌面版在 macOS 与 Windows 上的真实安装:只经过交叉编译与单元测试。
- claude.ai 的 macOS 与 Windows redirect 地址从本机返回 403,这条链路无法在本机验证;错误信息里写了官方下载页 `https://claude.ai/download`。
- 写 apt 源与 keyring、gpg 指纹校验、真实 pool deb 的下载与 SHA256 校验:本机只跑过 `--dry-run` 与单元测试,没有用 sudo 写 `/etc/apt`。
- kimi-desktop 与 mcode-desktop 在本机 linux/arm64 属于"不支持",它们的安装路径只经过单元测试。

已知限制:

- Windows 上的本地前缀形态(`<项目>/node_modules/.bin/pi.cmd`)识别不了,会落到提示加 `pi update`,而 npm 安装的 pi 不支持自更新,升级会失败。
- 托管标记里的 `entrypoint.path` 指向的文件不存在时(安装被删了一半),而 `PATH` 里又没有 `pi`,会被当成未安装并走官方安装脚本。
- 同样标记损坏、但 `PATH` 上的 `pi` 软链进托管安装的 release 目录时,会退化成 npm 本地前缀,真实执行会把包写进 `…/install/releases/<版本>` 目录,而不是更新托管安装。
- pi 的版本号与升级入口都取自标记里的 `entrypoint.path`。标记指向的 launcher 与 `PATH` 上实际在用的 `pi` 不是同一个 release 时,报告的版本可能与实际在用的二进制不一致。
- 交互路径的子进程输出会被全屏界面盖住,跑完在界面里看不到,按 `q` 退出后普通屏才留下。这是"暂停界面、把终端交给子进程"的直接后果。
- 交互路径把子进程的 stderr 并进了 stdout。
- npm 系 agent 固定用 `sudo npm install -g`。在 nvm 或用户级前缀的机器上会装到与 `PATH` 不同的前缀,升级后校验会把它报成失败;本机前缀一致,不受影响。
- 本机 `sudo` 需要密码时,界面里连 comfyui 这种不碰 sudo 的 agent 也会走终端接管。
- `SudoNeedsPassword` 把"sudo 不存在"当成"需要密码"。
- 升级本身成功、但随后的版本探测撞上网络抖动时,会被报成失败。
- 本机版本比清单声明的还新时,状态显示"已是最新"而不是"可升级";动作标签仍是"更新"。
- `--dry-run` 下 kimi 仍会跑一次只读的 `npm config get allow-scripts`,npm 自己会写 `~/.npm/_logs` 与 `~/.npm/_cacache`;upagt 自身零写入。
- 终端高度放不下全部结果行时只显示一部分(失败项优先);连一行都放不下时结果区整个不输出,只剩汇总计数。
- 源行只写运行架构(`arch=<goarch>`),多架构机器上另一个架构装不了。
- key 指纹只要求包含期望指纹,不要求唯一。
- 索引没给 SHA256 时只打印警告,照常安装。
- 版本能解析的条目里只要 `Filename` 含 `..` 或以 `/` 开头,整条通道直接报错,不做跳过。这是有意的失败关闭。版本解析不了的条目会先被跳过,不走文件名校验;这类条目不会被选中也不会被下载。
- 没有 dpkg 的机器上,Debian 版本比较退回 epoch 加语义版本,只改修订号的升级会被判成"已是最新";apt 通道本身依赖 dpkg,所以这条路径基本只在测试里出现。
- `splitEpoch` 遇到非数字前缀的 epoch(例如 `x:1.0`)会丢掉前缀当 epoch 0;当前 14 个条目不会产生这种版本。
- Windows 上没有运行中检查(`pgrep` 不存在,一律视为没在运行)。macOS 上只能排除直接父进程,因为 `/proc` 不存在,upagt 自己的命令行里带 agent 名时可能误判成应用在运行。
- claude-desktop 在 Linux 的运行检查用裸串 `claude-desktop`,同名进程会被误判成应用在运行。
- macOS 装 dmg 用 `hdiutil attach -nobrowse -quiet`,输出为空时会报"hdiutil 没有返回挂载点";本机没有 macOS,这条没验证过。
- 非交互 `status` 的表头按 rune 计数补空格,中文表头比数据行宽,第二与第三列的表头比数据靠右 4 列与 8 列;交互界面按显示宽度对齐,不受影响。
- 下载用的是没有超时的 `http.Client`(`downloadAs`),服务器挂住时 upagt 会一直等;只有读索引与清单的 `fetch` 带 60 秒超时。
- apt 源已存在时不再检查 keyring:源行在、但 `/usr/share/keyrings/claude-desktop-archive-keyring.asc` 被删了,upagt 不会补写,`apt-get install` 会因签名校验失败。
- 索引解析不区分续行:以空格开头的续行只要含冒号就会被当成字段,可能覆盖同名段落里的字段值。
- 跨渠道的版本串格式不同:comfyui-desktop 在 Linux 的版本来自 apt 索引(带构建后缀),在 macOS 与 Windows 来自 GitHub 的 tag;本机装的是另一条渠道的包时,比较结果可能不准。
- Windows 下载用 `Wget/1.21.4` 作 User-Agent,macOS 用 Safari 的 UA;渠道按 UA 返回别的文件时,类型校验会拒绝安装。
- 终端高度 14 行及以下时,升级中的视图固定渲染 15 行,底部几行(空行、按键提示行)会被挤掉,跑完后恢复;15 行及以上不溢出,默认 24 行终端不受影响。实测:14 个条目、升级中 5 行输出、2 条结果时,高度 8 到 14 行都渲染 15 行,15 行起刚好不溢出。

## License

MIT,见 [LICENSE](LICENSE)。
