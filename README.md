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
upagt --force <name>...    跳过会话闸门直接升级(不终止任何进程)
upagt setting <子命令>      管理配置:list / show / add / remove / enable / disable / sync
upagt uninstall <name>...   卸载指定 agent,先备份配置再关闭该条目
upagt --help               显示帮助
```

| 参数 | 作用 |
|---|---|
| `--dry-run` | 只打印将要执行的命令 |
| `--force` | 跳过会话闸门直接升级:不按闸门检测与干预、不查会话、不发收尾提示、不终止任何进程。跳过前读一次进程表,打印一行警告列出被忽略的运行中进程。与 `--dry-run` 同时给定时按 `--dry-run` 走 |
| `--gh-proxy[=URL]` | 给 GitHub 下载链接加前缀,默认 `https://ghfast.top/`;只作用于 github.com 的下载地址,zcode 与 mcode 的 CDN 不受影响 |
| `--manifest <URL 或文件>` | 指定清单,覆盖平台支持、最新版本与下载地址 |
| `--version` | 显示 upagt 版本 |
| `--no-backup` | 只用于 `uninstall`:不备份配置。与 `--dry-run` 同用时以 `--no-backup` 为准,不打印备份计划 |

交互界面按键:`↑/↓` 或 `j/k` 移动,`空格` 勾选,`a` 全选可升级,`r` 重新查询,`enter` 开始升级,`q` 退出。按 `/` 打开命令输入行,`/setting ...` 与命令行同一套解析与执行,输出写进界面日志区;写操作成功后界面重新加载条目。输入行打开时表格按键全部失效,`Esc` 取消。斜杠命令不会触发升级或卸载。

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

## 配置管理

upagt 的更新项可以完全由配置管理。配置根目录是 `$UPAGT_HOME`,缺省 `~/.upagt`。

```
$UPAGT_HOME/
  config.json           总配置:有哪些 agent、是否开关、对应哪个配置文件
  tpls/<name>.json      默认配置,可用 upagt setting sync 从 git 仓库同步
  customs/<name>.json   你自己的配置,优先级高于 tpls
  backups/              卸载时打的配置压缩包
```

总配置只记三件事:

```json
{
  "version": 1,
  "tpls_source": {"repo": "https://github.com/fengzhi09/upagt.git", "dir": "tpls", "ref": "main"},
  "agents": {
    "codex": {"enabled": true, "config": "customs/codex.json"},
    "agy": {"enabled": true}
  }
}
```

- 总配置不存在时,条目集合是 14 个内置条目加上 `tpls/` 与 `customs/` 里的文件名,全部开启,行为与旧版本一致。
- 总配置存在时以它为准:没写进总配置的名字不出现在 `status`、交互界面与 `all` 里,`setting list` 会分两行提示漏掉的内置条目与配置文件条目。
- `config` 可省略。省略时先找 `customs/<name>.json`,再找 `tpls/<name>.json`。写了就必须存在,相对路径相对 `$UPAGT_HOME`,支持 `~` 与绝对路径。

单 agent 配置文件:

```json
{
  "name": "codex",
  "desc": "OpenAI Codex CLI",
  "update": "npm i -g @openai/codex@latest",
  "check": "codex --version",
  "uninstall": "npm uninstall -g @openai/codex",
  "interrupt": "",
  "config_dir": "~/.codex",
  "note": "只读说明,不参与执行"
}
```

字段级覆盖,七个字段都可以省略,省略或空串表示不覆盖:

| 字段 | 作用 | 省略时 |
|---|---|---|
| `update` | 升级命令,Unix 走 `sh -c`,Windows 走 `powershell -NoProfile -Command` | 内置条目用内置升级逻辑;纯配置条目报错 |
| `check` | 当前版本命令,取 stdout 第一个非空行,退出码非 0 视为未安装 | 内置条目用内置探测;纯配置条目版本为空 |
| `uninstall` | 卸载命令 | 没有卸载命令,`upagt uninstall` 报错并给出补法 |
| `interrupt` | 升级前的中断模板,检测到同名进程才执行,失败则中止这一条 | 内置条目用内置会话闸门 |
| `config_dir` | 卸载时备份这个目录 | 不备份 |
| `desc` | 显示名 | 内置描述或名字 |
| `note` | 只读说明,`setting show` 打印 | 无 |

`tpls` 与覆盖文件之间也是字段级回落:`tpls/<name>.json` 提供基础字段,`customs/<name>.json`(或总配置 `config` 指定的文件)里非空的字段逐个盖上去。从 tpls 抄一份只改一个字段,其余字段仍然来自模板。

纯配置条目没有最新版本来源,`status` 显示 `最新未知`,`all` 每次都会执行它的 `update`。

### setting

```
upagt setting list                    列出条目、开关、来源、配置文件、覆盖字段
upagt setting show <name>             逐字段显示生效值与来源
upagt setting add <name> [字段参数]    写 customs/<name>.json 并确保总配置里有它
upagt setting remove <name>           删 customs/<name>.json,回落到 tpls 或内置
upagt setting enable <name>           开启
upagt setting disable <name>          关闭
upagt setting sync [--repo URL] [--dir DIR] [--ref REF]   从 git 仓库同步 tpls
```

`add` 的字段参数是 `--desc`、`--update`、`--check`、`--uninstall`、`--interrupt`、`--config-dir`、`--disabled`;给了哪个写哪个,没给的保持原值。`enable` 与 `disable` 只改总配置,不写覆盖文件;名字不在总配置里时会补进去,完全未知的名字报错。

`remove`、`show`、`enable`、`disable` 对同一个名字的判定一致:名字在内置注册表、`tpls/<name>.json`、`customs/<name>.json` 与总配置 `agents` 键四处都不存在时,报 `未知 agent: <name>`、退出码 2,并且不写任何文件。`remove` 删掉 `customs/<name>.json` 之后,名字是内置的或者有模板时不改总配置;既无内置也无模板、但总配置里有这个键时删掉该键。

### 同步 tpls

`setting sync` 用 `git` 浅克隆仓库,取指定目录下顶层的 `*.json` 普通文件,跳过子目录、符号链接与非 JSON 文件;全部通过严格解析后整体替换 `tpls/`,不碰 `customs/`。来源依次取命令行参数、总配置的 `tpls_source`、内置默认(仓库 `https://github.com/fengzhi09/upagt.git`、目录 `tpls`、分支 `main`);总配置不存在时会新建并记下来源。输出列出新增、更新、删除的文件与被跳过的条目,以及变化文件里会执行的命令字段,最后提醒 tpls 里的命令会在升级和卸载时执行。

### 卸载与备份

```
upagt uninstall <name> [<name>...]
upagt uninstall --no-backup <name> [...]
```

每个条目依次:进程闸门(有同名进程时先跑中断模板,仍有进程就中止并列出进程,不终止任何进程;`--force` 跳过)→ 备份 → 执行卸载命令 → 把总配置里该条目置为关闭。不支持 `all`。

备份只收 `config_dir` 下 1 MiB 以内的普通文件,跳过符号链接、超过 1 MiB 的文件、`.sqlite`/`.db`/`.log`/`.wal`/`.shm`,以及 `sessions`、`cache`、`logs`、`attachments`、`plugins`、`releases`、`install`、`node_modules` 等目录整棵子树。文件名看起来像凭据的普通文件也不进包,按 basename 忽略大小写匹配:精确名 `.credentials.json`/`.credentials.yaml`/`.credentials.yml`/`credentials.json`/`credentials.yaml`/`credentials.yml`/`auth.json`/`server.token`,扩展名 `.key`/`.token`/`.env`/`.pem`/`.p12`/`.pfx`,basename 含 `secret`/`credential`/`password`/`passwd`/`token`。`config.toml`、`config.yaml`、`config.json`、`settings.json` 这类通用配置照常进包。压缩包写到 `$UPAGT_HOME/backups/<name>-<YYYYMMDD-HHMMSS>.tar.gz`,同名已存在时追加 `-2`、`-3`,不覆盖。压缩包文件与包内每个条目的权限都是 0600,不保留原文件权限。**只备份,不删配置**;卸载后打印压缩包路径与大小,配置目录留在原地,由你自己决定怎么处理。备份完成与 `--dry-run` 的输出都有 `跳过凭据文件数` 一行,后面逐行列出被排除的凭据文件路径(相对 `config_dir`,不打印内容);一个可打包的文件都没有时也打印同样的计数与列表,不生成空包。凭据不进包,恢复时要自己单独留存,建议先跑 `--dry-run` 看名单再卸载。

卸载成功后该条目在总配置里变成关闭,`all` 不会再装它,`upagt setting enable <name>` 恢复。按名字点名仍然会执行,并在升级前打印该条目已有的备份包(新的在前),不自动恢复。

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
| kimi-desktop | linux/arm64:套壳脚本与 desktop 文件都在时取 `kimi --version`;其余平台 Linux `dpkg-query` 包 `kimi-code-app`、macOS Info.plist `Kimi Code`、Windows 注册表 | linux/arm64:`code.kimi.com/kimi-code/latest`;其余平台 `code.kimi.com` 的 electron-builder 清单 `latest-linux.yml` / `latest-mac.yml` / `latest.yml` | linux/arm64:写 web UI 套壳的脚本、desktop 文件与图标,CLI 落后时顺带升级 Kimi CLI;其余平台下载 `code.kimi.com` 的 deb、dmg、exe 并安装 |
| mcode | `mcode --version` | npm `@minimax-ai/code` | `mcode update`;未安装在 Windows 走 `install.ps1`,其它平台走 `install.sh` |
| mcode-desktop | Linux `dpkg-query` 包 `minimax-code-desktop`;macOS Info.plist `MiniMax Code`;Windows 注册表 | `filecdn.minimax.chat` 的 `latest-mac.yml` / `latest.yml` | 按版本号拼 `filecdn.minimax.chat` 的 dmg、exe 并安装 |
| orca | dpkg / Info.plist / 注册表 | GitHub Releases API | 下载对应平台安装包并安装 |
| pi | `pi --version`,不在 `PATH` 时跑托管标记里的入口 | npm `@earendil-works/pi-coding-agent` | 按安装形态分派:托管安装跑标记里的官方入口加 `update`;npm 安装 `npm install [-g] --prefix <前缀> @earendil-works/pi-coding-agent@latest`;未安装走官方安装脚本 |
| zcode | dpkg / Info.plist / 注册表 | 官网下载页 | 下载对应平台安装包并安装 |
| agy(模板条目) | `agy --version` | 没有,显示 `最新未知` | `agy update`;来自 `tpls/agy.json` |
| antigravity(模板条目) | 先读 `~/.config/Antigravity/logs/main.log` 的 `Starting app (v…)`,再退回 `/opt/Antigravity/resources/app.asar`;**不能跑 `antigravity --version`,它会拉起 IDE** | 没有,显示 `最新未知` | 解析官方下载页,按架构下载 tarball,解包后覆盖安装目录,需要 sudo;来自 `tpls/antigravity.json`,只支持 Linux |

`agy` 与 `antigravity` 不在内置注册表里,同步 tpls 后才出现;`agents.json` 里 `agy` 声明六个平台,`antigravity` 只声明 `linux/amd64` 与 `linux/arm64`,其余平台 `all` 会跳过。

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

## 运行中的 agent 与会话

升级会替换正在运行的程序,会话会丢。所以升级前先看目标 agent 是否在运行,不运行就照旧升级。

运行检测读本机进程表,模式只匹配进程的可执行文件路径与 `argv[0]`、`argv[1]`,不看整条命令行:命令行里带 agent 名的包装进程不算,从 agent 自己的终端里跑 upagt 也不会漏判。以 `!` 开头的模式是排除项,匹配整条命令行(例如 Electron 辅助进程的 `--type=`)。只排除 upagt 自身与其它 upagt 实例,不排除祖先。

按会话能力分三类:

| 类别 | 行为 | 条目 |
|---|---|---|
| 可干预且可恢复 | 查会话、发收尾提示、等收尾、终止、升级、打印恢复命令 | claude、chatgpt、codex、orca |
| 只能恢复 | 跳过升级,打印原因与运行中的进程,不终止 | dsh、kimi、mcode、pi、zcode |
| 没有会话入口 | 同上 | claude-desktop、comfyui、comfyui-desktop、kimi-desktop(linux/arm64 上不做运行检测)、mcode-desktop |

可干预条目的流程:

1. 查会话。查不了或查询失败就中止这一条,不终止进程。
2. 向每个会话发固定提示词 `upagt 即将升级本程序，请保存进度并结束当前回合`。没有进行中的回合的会话不发(发过去会凭空起一个新回合),照样等收尾、照样打印恢复命令。
3. 等收尾:能判断空闲的条目最多等 60 秒,不能判断的固定等 10 秒。超时按干预失败处理。
4. 终止:重新抓一次进程,逐个校验 PID 还是抓取时的那个程序(防 PID 复用),只发 SIGTERM,最多等 5 秒,不发 SIGKILL。
5. 升级,成功后逐条打印 `恢复:<命令>`。恢复命令只打印,upagt 不自动拉起会话;没有恢复命令的条目打印一行说明。

干预失败(命令退出码非零、发送被拒、提示没发出去、收尾超时、终止失败)一律中止这一条:不终止进程,不升级,打印原因。

各条目实际用的命令:

| 条目 | 查会话 | 发提示 | 判断收尾 | 恢复 |
|---|---|---|---|---|
| codex、chatgpt | 扫进程打开的文件,找 `~/.codex/thread-writer-locks/<uuid>.lock` 与 `~/.codex/sessions/**/rollout-*-<uuid>.jsonl` | `codex queue --thread <uuid> --message <提示词>` | 判断不了,固定等 10 秒 | `codex resume <uuid>` |
| orca | `orca-ide agent list --json`;终端 agent 再用 `orca-ide terminal list --json` 找句柄 | chat:`orca-ide agent send <id> <提示词> --json`(要 `receipt.requestId`);终端:`orca-ide orchestration send --to <handle> --subject <提示词> --body <提示词> --type question --json`(要 `messageId` 或 `messageIds`) | chat:`orca-ide agent wait <request-id>`;终端:`orca-ide terminal wait --terminal <handle> --for tui-idle` | 没有 CLI 入口,打印说明:在面板 Agent Session History 里 Resume |
| claude | `claude agents --json` | 用 `script` 分配伪终端跑 `claude --resume <sessionId> "<提示词>"`,读到 `Sent your prompt to the background session` 才算成功 | 轮询 `claude agents --json`,会话不在列表里或状态不是 `working` 即收尾 | `claude --resume <sessionId>` |

orca 的 `blocked` 与 `waiting` 会话(官方说明这两种状态都需要人介入)一律不发提示,直接中止这一条:此时发提示可能变成对它的提问或权限确认的回答。终端 agent 走 `orchestration send`,官方说明不许往 agent 的输入里打字,所以 upagt 不用 `terminal send`。

claude 只在会话是 `background` 且状态是 `working` 时才发提示;交互会话与其它状态(例如等用户回答的 `blocked`)一律算发不出去,中止这一条,不终止进程。

计法:`upagt all` 里跳过与中止都不计入失败,只打印,汇总行多一个跳过计数;显式点名时跳过或中止都算失败并返回 1。交互界面里被闸门停下的条目标 `[跳过]` 或 `[中止]`,计数仍按失败算。`--dry-run` 不做运行检测。

`--force` 跳过整条闸门:不按闸门检测与干预、不查会话、不发收尾提示、不等收尾、不终止任何进程,直接升级;跳过前读一次进程表,打印一行警告列出被忽略的运行中进程。它不恢复已删除的 `--kill-running`,`--force` 是「不保护」而不是「强行终止」。命令行带 `--force` 启动交互界面时,界面里的升级同样跳过闸门,并在首行横幅之后提示。`--dry-run` 与 `--force` 同时给定时按 `--dry-run` 走。

平台差异:

- Linux 直读 `/proc`。
- macOS 用 `ps`:读不到进程的工作目录,所以只靠工作目录判定的 comfyui 在 macOS 上永远判成没在运行;也读不到进程打开的文件,所以 codex 与 chatgpt 在 macOS 上查不了会话,一律中止。
- Windows 没有进程表,一律视为没有 agent 在运行,闸门不会拦升级。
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

- 应用还在运行时由会话闸门跳过并打印原因(见「运行中的 agent 与会话」);`--dry-run` 不做运行检测。
- 下载的文件按服务端给的文件名或最终 URL 核对扩展名,类型不符就拒绝安装,避免把 AppImage 当 dmg 装。
- Linux 上的版本比较用 Debian 规则:优先 `dpkg --compare-versions`,dpkg 不可用时退回 epoch 加语义版本,所以 `0.14.6-2` 比 `0.14.6-1` 新。

## 支持矩阵

当前发布版本 v0.1.11,六个平台各有一个静态编译产物。平台矩阵的唯一权威来源是仓库里的 `agents.json`,下表是它的当前内容。✓ 表示清单声明支持,upagt 会查询并升级;— 表示声明不支持,`status` 与交互界面显示"不支持",不联网也不升级,`upagt all` 跳过且不计入失败,显式点名才报错退出 1。

upagt 总是安装各渠道的最新版本,没有版本可选。要固定版本或换下载地址,用 `--manifest` 里的 `version` 与 `url`。收窄支持范围不需要改代码,改 `agents.json` 即可。

### 系统与版本要求

| 系统 | 架构 | upagt 产物 | 升级动作还需要的工具 | 最低系统版本 |
|---|---|---|---|---|
| Linux | amd64、arm64 | `upagt_<版本>_linux_<arch>.tar.gz` | `dpkg-query`、`apt-get`(装 deb 需要 `sudo`);claude-desktop 还要 `gpg` | 未验证 |
| macOS | amd64、arm64 | `upagt_<版本>_darwin_<arch>.tar.gz` | `hdiutil`、`defaults`、`ps`(运行中检查) | 未验证 |
| Windows | amd64、arm64 | `upagt_<版本>_windows_<arch>.zip` | `powershell`(MSIX 的 `Add-AppxPackage` 与 `Get-AppxPackage`)、`reg` | 未验证 |

产物是 `CGO_ENABLED=0` 的静态二进制,不依赖运行时。最低系统版本没有验证过,本机只在 linux/arm64 上实测。源码构建需要 Go 1.27.5(`go.mod` 的 `go` 指令),依赖只有标准库与 `charm.land/bubbletea/v2`、`charm.land/bubbles/v2`。

### CLI(9 个)

| agent | linux/amd64 | linux/arm64 | darwin/amd64 | darwin/arm64 | windows/amd64 | windows/arm64 | 升级通道 |
|---|---|---|---|---|---|---|---|
| claude | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | npm |
| codex | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | npm |
| comfyui | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | git |
| dsh | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | npm |
| kimi | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | npm |
| mcode | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | `mcode update`;未安装时官方安装脚本 |
| orca | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | GitHub Release 下载,可用 `--gh-proxy` |
| pi | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | 官方入口或 npm;未安装时官方安装脚本 |
| zcode | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | 官方 CDN 下载 |

Orca 与 ZCode 的 12 个下载地址已逐一验证可下载。

### 桌面版(5 个)

| agent | linux/amd64 | linux/arm64 | darwin/amd64 | darwin/arm64 | windows/amd64 | windows/arm64 | Linux 通道 | macOS 通道 | Windows 通道 |
|---|---|---|---|---|---|---|---|---|---|
| chatgpt | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | apt 源 | dmg | MSIX |
| claude-desktop | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | apt 源,upagt 写 keyring 与源 | dmg | exe |
| comfyui-desktop | ✓ | ✓ | — | ✓ | ✓ | ✓ | apt 源 | dmg | exe |
| kimi-desktop | ✓ | ✓ | ✓ | ✓ | ✓ | — | amd64 下载 deb 后用 apt 装;arm64 写 web UI 套壳 | dmg | exe |
| mcode-desktop | — | — | ✓ | ✓ | ✓ | ✓ | 没有 Linux 版 | dmg | exe |

桌面版在 macOS 与 Windows 上多数没有可查询的最新版本接口,状态显示"最新未知"。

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
- `version`:可选,覆盖该 agent 的最新版本号。桌面版也认它,写了就不再查官方索引或清单。kimi-desktop 在 linux/arm64 上不认它,当前版本与最新版本都取 Kimi CLI,升级时打印一行 `arm64 的当前版本与最新版本取 Kimi CLI，清单里的 version 不适用，已忽略`。
- `url`:可选,覆盖下载地址,deb、exe、dmg 类 agent 直接用它。桌面版也认它:chatgpt 与 claude-desktop 按当前平台的包类型装这个地址;comfyui-desktop、kimi-desktop 与 mcode-desktop 按地址的扩展名分派,不带扩展名的地址会报"不知道如何安装"。kimi-desktop 在 linux/arm64 上装的是套壳,清单里的 `url` 会被忽略并打印一行说明。
- 模板条目也吃 `platforms`:`agy` 六个平台,`antigravity` 只有 `linux/amd64` 与 `linux/arm64`。远端清单没写这两个名字时,合并后仍然保留内置声明。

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
- 14 个条目(本轮之前):`status` 列出全部 14 行;`--dry-run chatgpt claude-desktop comfyui-desktop` 成功 3 个失败 0 个;`--dry-run all` 首行打印 `跳过 kimi-desktop mcode-desktop:当前平台 linux/arm64 不支持`,成功 12 个失败 0 个,退出码 0。本轮之后 kimi-desktop 已支持 linux/arm64,`all` 只跳过 mcode-desktop。
- 桌面版的单元测试:apt 索引解析(取最新、epoch、跳过解析不了的版本、拒绝危险 pool 路径、返回 SHA256)、Debian 版本比较、pool deb 的 SHA256 校验、key 指纹校验、下载文件类型校验、五个条目在各平台的资产表。
- chatgpt 与 claude-desktop 两个 apt 源的 arm64 真实索引用 `parseAptPackages` 解析过,拿到的版本与 pool 文件名与官方源一致。
- 交互界面 14 行在 100x24、80x24、100x19(列表窗口化,出现"下面还有 7 个")与 60x20 的渲染。
- v0.1.7 会话闸门:`go vet`、`go test ./...`、`go test -race ./...`、六平台交叉编译;`status` 14 行;`--dry-run all` 成功 12 失败 0 跳过 0,退出码 0。
- 受限 PATH 下真实模式跑 mcode:被闸门跳过,打印原因与运行中的进程,进程没有被终止,退出码 1。
- 四个可干预条目的查会话、发提示、判断收尾、终止前重抓、PID 复用校验、排除其它 upagt 实例,全部由假进程表与假命令的单元测试覆盖。
- v0.1.9 下载:`go vet`、`go test ./...`、`go test -race ./...`、六平台交叉编译;下载用例(正常、nil 静默、停滞超时、206 续传、200 回退、416 完成、416 截断重下、重试用尽、进度节流、进度行格式、校验不符删临时文件)全部用 `httptest` 假接缝;独立验收(mcode 会话)判定有条件通过,提出的 416 缺口已修。
- v0.1.11 配置层:`setting list/show/add/remove/enable/disable`、字段级覆盖、customs 优先 tpls、总配置为准、关闭条目在 `status`/`all`/界面里过滤、严格解析失败不写任何文件、原子写与幂等;四轮独立验收。
- v0.1.11 `setting sync`:本地 `file://` 仓库同步后与源一致、源里删掉的文件同步后消失、`customs/` 字节不变、坏文件整体中止且 `tpls/` 不变、`git` 缺失报错、来源写回与复用、跳过条目打印。
- v0.1.11 卸载:桩命令下备份 → 卸载 → 关闭 enable 的顺序;备份包内容与排除规则;同名不覆盖;符号链接 `config_dir` 跟随根路径;卸载失败不改 enable;进程闸门不终止进程。
- v0.1.11 界面 `/setting`:`tmux` 下输入行、按键隔离、六个子命令、写后重载、斜杠命令不触发升级;`customs/` 里的纯配置条目在界面里勾选回车能真正执行它的 `update`,`/setting add` 之后新条目立刻可升级,`disable` 再 `enable` 的条目仍可升级。
- v0.1.11 独立验收(mcode MiniMax-M3.1-Flash,advisor off):验收 A(U3b 备份 + 跨单元串联 + 全量回归)16 条全过,判定通过;验收 B(界面 + `setting remove` + 探针)判定有条件通过,提出的 P1(界面无法升级 `customs/` 纯配置条目)与 P2(`setting remove` 凭空写总配置)已修;修完后的 U6 聚焦验收 13 条全过,判定通过,验收者自写的 7 条探针没有发现新问题。
- Antigravity:`agy --version` 实测 `1.5.16`;`antigravity` 的 check 实测 `2.35.0`;升级命令只验证了页面解析、架构选择与安装目录安全检查。
- kimi-desktop 的 `linux/arm64` 套壳分支:`gofmt`、`go vet`、`go test ./...`、`go test -race ./...`、六平台交叉编译全绿;arm64 的当前版本探测、最新版本、演练不写文件、备份命名与 `-2`/`-3`、内容相同不备份、清单 `url` 被忽略、CLI 落后时复用 `kimi` 的升级链路、CLI 已是最新时跳过,全部由单元测试覆盖;嵌入脚本过 `bash -n`。
- kimi-desktop 的 `linux/arm64` 套壳修法(2026-12-24):脚本给 Chrome 传独立 `--user-data-dir` 后,真实升级触发了「备份成 `.bak-<时间戳>` 再原子覆盖」这条路径(备份 `kimi-code-app.sh.bak-20261224-230300` 与原文件逐字节一致),覆盖后的脚本开出的窗口 `WM_CLASS` 是 `("127.0.0.1", "KimiCode")`,`wmctrl -lx` 显示 `127.0.0.1.KimiCode`;独立 Chrome 实例在窗口关闭后自行退出,真实状态目录没有被写。
- kimi-desktop 的 `linux/arm64` 真机实测(2026-12-24,报告 `/tmp/accept-upagt-real-arm64.md`):用 `e3b6372` 的本机构建替换 `~/.local/bin/upagt` 后,真实升级(`2.11.0 → 2.11.0`,三个文件「未变」、无备份、无 sudo、升级后校验成功、退出码 0)、真实卸载(临时 `UPAGT_HOME` 加 `setting sync` 提供卸载命令,`rm -f` 删掉三个文件,`enabled` 置 false,退出码 0)、新装(三个「新建」,与手工备份逐字节一致,退出码 0)与 `kimi web` 套壳(3 秒内 `127.0.0.1:58660` 监听,Chrome 开出窗口,带 token 的 `/api/v1/meta` 返回 200、不带 token 返回 401)都跑通,清理后本机内容回到实测前。
- kimi-desktop 的 `linux/arm64` 套壳权限收紧(2026-12-25):脚本在 `mkdir -p "$STATE_DIR"` 后 `chmod 700`,已有的 `url` 与 `server.log` 各收紧到 600,新建 `server.log` 与写完 `url` 后各收紧到 600,启动 Chrome 前先建 `chrome-profile` 再 `chmod 700`。用 `/tmp` 里的桩 `kimi`、桩 `google-chrome`、桩 `notify-send` 跑了三条路径:启动新实例(700/600/600/700,kimi 调用 1 次,Chrome 收到 `--app`、`--class=KimiCode`、`--user-data-dir`、`--no-first-run`、`--no-default-browser-check`)、复用已有实例(先把权限改回 775/664 再跑,收敛回 700/600/600/700,kimi 调用 0 次,`url` 未被改写)、启动失败(退出码 1,目录已是 700,`url` 与 `server.log` 是 600,`chrome-profile` 未创建,通知被记录)。独立验收(mcode MiniMax-M3.1-Flash,advisor off)判定有条件通过,P1 0 条、P2 1 条(没有 Google Chrome 时走 `xdg-open`,带 token 的 URL 进默认浏览器自己的历史库)、P3 6 条。没有开真实窗口,没有起真实 `kimi web`,真实状态目录与本机已装脚本都没有被碰。
- U12 备份权限与凭据排除、U13 输出列出被排除的凭据文件名、U14 补齐可打包文件为 0 的场景(2026-12-25):备份包文件与包内每个条目都是 0600;凭据文件按 basename 忽略大小写排除,精确名、扩展名、子串三类规则各有用例;`config.toml`、`config.yaml`、`config.json`、`settings.json` 照常进包;备份完成与 `--dry-run` 计划都打印 `跳过凭据文件数` 并逐行列出被排除的凭据文件路径,不打印内容;一个可打包的文件都没有时两条路径都打印同样的计数与列表,不生成空包;`--help` 写明 0600、三类规则、通用配置照常进包、输出列出文件名、恢复时凭据需单独留存、卸载前先跑 `--dry-run`。用真实入口 `upagt uninstall demo` 在临时 `UPAGT_HOME` 上实跑:包权限 600,包内条目全是 `-rw-------`,凭据文件被跳过且包内没有凭据内容,`--dry-run` 不建包,真实 `~/.upagt` 未被碰。三轮独立验收(mcode MiniMax-M3.1-Flash,advisor off):U12 有条件通过(P1 0、P2 2、P3 5),U13 有条件通过(P1 0、P2 1、P3 4),U14 通过(P1 0、P2 1 是文档债、P3 4);U13 的 P2 由 U14 修掉,U14 的 P2 由本轮文档修掉。

未验证:

- Windows 与 macOS 上的实际安装路径:NSIS 静默安装、dmg 挂载拷贝、注册表与 Info.plist 读版本。
- 除 kimi-desktop 的 `linux/arm64` 之外,其它条目的真实升级动作本机只跑过 `--dry-run`;台账记的 2026-12-24 四次真实升级来源不在本次会话内,没有核对过。
- pi 在 Windows 上的 npm 分支与 `install.ps1` 分支只经过编译与单元测试。
- mcode 在 Windows 未安装时走 `install.ps1` 的分支只经过交叉编译,未在 Windows 上运行。
- 真实 `sudo` 密码输入下的终端接管:本机 `sudo -n true` 退出码 0,不需要密码,这条分支没跑到。
- 真实 `mcode update` 与 pi 官方安装脚本的交互接管:只在假 agent 上验证过。
- 升级后版本校验在真实升级上的表现:只有 kimi-desktop 的 `linux/arm64` 真实跑过(校验成功);其它条目只跑过 `--dry-run`。
- 五个桌面版在 macOS 与 Windows 上的真实安装:只经过交叉编译与单元测试。
- claude.ai 的 macOS 与 Windows redirect 地址从本机返回 403,这条链路无法在本机验证;错误信息里写了官方下载页 `https://claude.ai/download`。
- 写 apt 源与 keyring、gpg 指纹校验、真实 pool deb 的下载与 SHA256 校验:本机只跑过 `--dry-run` 与单元测试,没有用 sudo 写 `/etc/apt`。
- mcode-desktop 在本机 linux/arm64 属于"不支持",它的安装路径只经过单元测试。
- kimi-desktop 的 `linux/arm64` 真机实测没有覆盖的分支:CLI 落后时顺带升级 Kimi CLI(本机 2.11.0 已是最新,没有触发 sudo)、清单 `url` 与 `version` 被忽略的提示(远程清单的 `kimi-desktop` 没有这两个字段)、页面渲染(没有截图,只验证了服务、接口与窗口存在)、备份文件名冲突时的 `-2`/`-3` 后缀。
- kimi-desktop 在 linux/arm64 上断网时(推断,未实测):升级会写好套壳文件并打印「无法判断」,但升级后的版本校验会因探测失败报 `升级后版本探测失败`。
- kimi-desktop 的 arm64 卸载会删掉图标文件;本机图标与内置内容相同时升级不会备份它,卸载后只能从仓库的 `internal/agent/assets/` 找回。2026-12-24 实测时手工备份在 `~/.local/share/upagt-kimi-shell-backup-20261224-223029`,upagt 自身仍然不做这个备份。
- 向真实会话投递收尾提示:`codex queue`、`orca-ide agent send`、`orca-ide orchestration send`、`claude --resume` 都没有实测,只经过假接缝的单元测试。
- 真实模式下跑 claude、chatgpt、codex、orca 这四个条目:本机有别的项目在跑 codex 与 claude 会话,ChatGPT 桌面版也在运行,所以没有跑。
- macOS 的 BSD `script` 语法:只有单元测试覆盖,本机没有 macOS。
- `--force` 没有在真实升级上跑过:跳过闸门的路径只有假接缝测试,真实机器上跳过闸门后升级是否顺利未验证。
- 下载的停滞超时、重试、续传与进度行只在 `httptest` 假接缝上验证过,没有在真实代理或真实大文件上跑过。
- 进度行在交互界面的子进度面板里的实际观感没有验证。
- 416 续传缺口只在假服务端复现并修掉,没有对真实下载源验证过它是否真的会回 416。
- `agy update` 没有执行过,只来自 `agy --help` 的子命令列表。
- `tpls/` 里 16 个条目中只有 `kimi-desktop` 的 `uninstall` 真实执行过(linux/arm64,临时 `UPAGT_HOME`),其余 15 个没有执行过;卸载流程的备份与闸门部分只用桩命令验证过。
- 备份包没有做过恢复,也没有在另一台机器上解包验证。
- 配置层、`setting sync`、卸载与界面斜杠命令在 Windows 与 macOS 上只经过交叉编译。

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
- Windows 上进程表为空(既没有 `/proc` 也没有 BSD `ps`),一律视为没有 agent 在运行,会话闸门不会拦升级。
- macOS 的进程表来自 `ps -axo pid=,comm=` 与 `ps -axo pid=,args=`:工作目录读不到,所以只靠工作目录判定的 comfyui 在 macOS 上永远判成没在运行;`args` 按空格切分,带空格的参数会被拆开。本机没有 macOS,这两条没验证过。
- claude-desktop 在 Linux 的运行检查匹配 `/usr/lib/claude-desktop/claude-desktop` 并排除带 `--type=` 的 Electron 辅助进程;从别的前缀启动的同名程序判不出在运行。
- claude 只要有会话不是 `background` 或状态不是 `working`,整条就中止而不升级,所以本机有 claude 会话时 `upagt claude` 多数会中止。
- codex 与 chatgpt 对没有进行中的回合的 thread 也会排队发提示,可能起一个新回合;这条没有实测。
- orca 的终端 agent 靠 `paneKey` 找终端句柄,终端已断开或找不到时这个会话被跳过,不中止。
- orca 的 `blocked` 与 `waiting` 会话一律中止,不升级。
- orca 终端 agent 的消息用 `--type question`(官方说明写「Status never wakes」,要让 agent 行动得用 question 或 handoff)。这条消息能不能让一个正在工作的终端 agent 结束回合没有实测;收尾超时就中止。
- orca 终端 agent 的消息要求 upagt 能确定发送方终端:官方实现依次试注入的 agent 身份、`ORCA_TERMINAL_HANDLE`、按 cwd 推断唯一活跃终端,都不成立时报 `no_active_sender_terminal`,发送失败,闸门中止、不终止进程。upagt 不伪造发送方句柄,所以从普通 shell 启动、且按 cwd 推断不出唯一活跃终端时,只要 Orca 里有终端 agent,`upagt orca` 就会中止。
- macOS 装 dmg 用 `hdiutil attach -nobrowse -quiet`,输出为空时会报"hdiutil 没有返回挂载点";本机没有 macOS,这条没验证过。
- 非交互 `status` 的表头按 rune 计数补空格,中文表头比数据行宽,第二与第三列的表头比数据靠右 4 列与 8 列;交互界面按显示宽度对齐,不受影响。
- 下载继承环境里的 `https_proxy` 与 `http_proxy`(Go 默认 `ProxyFromEnvironment`)。代理坏掉时按停滞超时报错,**不会**静默绕过代理直连。
- 停滞阈值固定 30 秒,重试 4 次、退避 2 秒起翻倍;永久性 404 也会重试满 5 次,白等约 30 秒。
- 进度回调在读循环里同步调用,交互界面积压到 64 行时会阻塞读循环,读循环不再上报活动,30 秒后会被看门狗当成停滞取消。
- 下载在最后一次进度输出后 1 秒内结束时不再补一行,可能看不到最终大小。
- 续传被服务器以 200 回退到从头写时,已显示的百分比会跳回 0。
- `--force` 不做任何保护:运行中的会话不会被提示、不会被终止,升级后可能要手动重启会话。mcode 这类没有干预入口的条目只能靠它。
- Orca 桌面版没在运行时,`orca-ide` 返回 `runtime_unavailable`,闸门中止这一条;错误提示会说明常见原因是 Orca 桌面版没在运行、读不到运行时元数据,并让先启动它,具体路径与成因在原始错误里。提示不写死平台相关的路径。
- 续传收到 416 且本地文件不比服务端总长小时判定完成,只比大小不比内容。deb 路径有 SHA256 兜底,MSIX 与其它桌面路径没有校验,理论上可能把陈旧文件交给安装器。
- 首个请求就收到 416 时会重试满 5 次,退避共约 30 秒才失败。
- apt 源已存在时不再检查 keyring:源行在、但 `/usr/share/keyrings/claude-desktop-archive-keyring.asc` 被删了,upagt 不会补写,`apt-get install` 会因签名校验失败。
- 索引解析不区分续行:以空格开头的续行只要含冒号就会被当成字段,可能覆盖同名段落里的字段值。
- 跨渠道的版本串格式不同:comfyui-desktop 在 Linux 的版本来自 apt 索引(带构建后缀),在 macOS 与 Windows 来自 GitHub 的 tag;本机装的是另一条渠道的包时,比较结果可能不准。
- Windows 下载用 `Wget/1.21.4` 作 User-Agent,macOS 用 Safari 的 UA;渠道按 UA 返回别的文件时,类型校验会拒绝安装。
- 终端高度 14 行及以下时,升级中的视图固定渲染 15 行,底部几行(空行、按键提示行)会被挤掉,跑完后恢复;15 行及以上不溢出,默认 24 行终端不受影响。实测:14 个条目、升级中 5 行输出、2 条结果时,高度 8 到 14 行都渲染 15 行,15 行起刚好不溢出。

- `tpls/` 里的命令会在升级和卸载时执行,同步来源必须可信;upagt 只做严格字段解析,不校验仓库内容。
- 备份的「配置目录总大小」与「跳过文件数」不含被整棵跳过的目录内部的文件,因为不遍历那些子树,数字偏小。
- 备份只覆盖 `config_dir`;像 `~/.claude.json` 这种在目录之外的凭据不在包里。
- 纯配置条目没有最新版本来源,`all` 每次都会执行它的 `update`。
- `interrupt` 模板只在检测到同名进程时执行;`--force` 跳过它,`--force --dry-run` 也不打印它。
- `setting remove` 只删 `customs/` 里的文件;总配置里显式写的 `config` 路径不会被它清掉。
- `antigravity` 的升级命令只适用于 Linux,没有校验和,会先删掉旧安装目录再拷新版本。
- 同步切换 `tpls/` 后才写总配置;写总配置失败时 `tpls/` 已更新,总配置保持旧值。
- `setting` 的所有子命令静默接受并忽略 `--manifest`;`setting` 不用清单,不要依赖这个参数。
- `setting sync` 的 `来源: 默认仓库` 一行在 `repo`、`dir`、`ref` 任一仍是默认值时都会打印,即使仓库地址已经自定义。
- 第一次写总配置(`setting add`、`setting sync`、`setting enable`、`setting disable`)会把当时全部内置条目固化进总配置并全部开启。之后新版本新增的内置条目不会自动出现,要用 `setting enable <name>` 纳入。
- 界面把 `setting` 的 stdout 与 stderr 合并进同一个日志区,界面上看不到退出码,只能靠文本区分错误;命令行两者分离。
- 同名备份包已存在时另存为 `-2`、`-3`,输出里不说明,用户可能以为备份没做成。
- 一个可打包的文件都没有时卸载命令照常执行,用户没有可回滚的包;输出有提示,但这条路径失败时不会打印「已保留备份」。
- `uninstall` 命令为空这类配置缺失返回退出码 1,与「卸载命令跑失败」同一个码,脚本分不开。
- `internal/setting` 包本身没有单元测试,只被根目录 `setting_test.go` 通过包装层间接覆盖。
- 没有 `check` 命令的纯配置条目在界面里按 `a`(全选可升级)选不中,只能用空格勾选;`a` 的候选要求当前版本非空。
- 纯配置条目没有最新版本来源,界面结果行与命令行的动作标签都是 `[未知]` / `动作: 未知`,即使升级成功。
- kimi-desktop 的 `linux/arm64` 套壳给 Chrome 传独立 `--user-data-dir`(`$STATE_DIR/chrome-profile`),让 `--class=KimiCode` 在 Chrome 已在运行时也生效(2026-12-24 实测,窗口 `WM_CLASS` 从 `("127.0.0.1", "Google-chrome")` 变成 `("127.0.0.1", "KimiCode")`)。代价是这个独立配置目录留在状态目录里,实测首启 5.5–8.1 MB、加载 Kimi web UI 后约 19 MB,卸载时不清;`WM_CLASS` 的第一个串仍是 `127.0.0.1`,`StartupWMClass=KimiCode` 匹配的是第二个串。窗口标题带当前会话名。
- kimi-desktop 的 `linux/arm64` 新建套壳文件用固定模式(脚本 0755、desktop 与图标 0644),不保留原文件的权限;实测里原文件是 775/664,新装后变成 755/644。内容相同时走「未变」,不动权限。
- kimi-desktop 套壳的独立 Chrome 配置目录会把带 token 的 URL 写进浏览器历史(`Default/History`、`Default/Sessions`),卸载时不清。仓库里的脚本已把状态目录收紧到 700、`url` 与 `server.log` 收紧到 600、`chrome-profile` 收紧到 700(2026-12-25,只用 `/tmp` 桩程序验证过,没有在真机上跑);已装旧脚本的机器要等下一次升级覆盖脚本并启动一次才收敛,在此之前状态目录仍是 775、`url` 与 `server.log` 仍是 664。收紧只挡同机其他用户,token 仍留在磁盘上,卸载仍然不清理。没有 Google Chrome 的机器走 `xdg-open`,带 token 的 URL 会进默认浏览器自己的历史库,那部分权限由浏览器决定,本轮没有堵。点一次图标会拉起一整套独立 Chrome(实测 12–25 个进程),关闭窗口后 10 秒内自行退出。
- 凭据排除按文件名匹配,不看内容,会误伤正常文件:实测 `TOKENIZER.json`、`token_counts.json` 被 `token` 子串排除,公钥 `public.key` 被 `.key` 扩展名排除。输出会逐行列出被排除的文件路径,不会静默丢文件,但列表不标注哪些是误伤。`config.toml`、`config.yaml`、`config.json`、`settings.json` 这类通用配置仍然进包,里面如果写了密钥,备份包里就有。包与包内条目是 0600,同机其他用户读不到内容,但 `backups/` 目录本身是 0755,文件名与时间戳对同机其他用户可见。
- 备份输出有几处口径容易误读。`跳过文件数` 已经包含被排除的凭据文件,例如 `跳过文件数: 6` 加 `跳过凭据文件数: 5` 表示另外只跳过了 1 个文件。`config_dir 总大小` 也把被排除的凭据文件与超过 1 MiB 的文件算进去,比实际打包的内容大。凭据文件名列表没有长度上限,一个可打包的文件都没有时列表长度等于目录文件数,最容易刷屏。列表给的是相对 `config_dir` 的路径,输出里不打印 `config_dir` 根路径,要用 `upagt setting show <name>` 查。一个可打包的文件都没有时,真实备份只打印凭据计数与列表,不打印 `跳过文件数` 与 `config_dir 总大小`,与 `--dry-run` 的计划行不对称。
- `uninstall --help` 首句写「默认把 `config_dir` 打包到 `UPAGT_HOME/backups/<name>-<时间戳>.tar.gz`」,一个可打包的文件都没有时不成立,这时不产生压缩包。

## License

MIT,见 [LICENSE](LICENSE)。
