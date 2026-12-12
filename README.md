# upagt

查看并升级本机的 AI Agent CLI。一个 Go 写的独立命令行工具,支持 Linux、macOS、Windows 的 x86_64 与 arm64。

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

```sh
upagt
upagt kimi codex
upagt orca --gh-proxy
upagt --dry-run all
```

## 支持的 agent

| name | 当前版本探测 | 最新版本来源 | 升级动作 |
|---|---|---|---|
| claude | `claude --version` | npm `@anthropic-ai/claude-code` | `npm install -g @anthropic-ai/claude-code@latest` |
| codex | `codex --version` | npm `@openai/codex` | `npm install -g @openai/codex@latest` |
| comfyui | `git -C ~/ComfyUI rev-parse --short HEAD` | `git ls-remote origin HEAD` | `git -C ~/ComfyUI pull`,不是仓库时 clone |
| dsh | `dsh --version` | npm `@deepseek-ai/dsh` | `npm install -g @deepseek-ai/dsh@latest` |
| kimi | `kimi --version` | npm `@moonshot-ai/kimi-code` | `npm install -g @moonshot-ai/kimi-code@latest` |
| mcode | `mcode --version` | npm `@minimax-ai/code` | `mcode update` |
| orca | dpkg / Info.plist / 注册表 | GitHub Releases API | 下载对应平台安装包并安装 |
| zcode | dpkg / Info.plist / 注册表 | 官网下载页 | 下载对应平台安装包并安装 |

npm 类 agent 在 Linux 与 macOS 上带 `sudo`,在 Windows 上用 `cmd /c npm` 且不加 sudo。

## 平台支持

平台矩阵的唯一权威来源是仓库里的 `agents.json`。某个 agent 不支持当前平台时,`status` 与交互界面都显示"不支持",并且不联网查询、不执行升级。

目前 8 个 agent 在六个平台(linux、darwin、windows 各 amd64 与 arm64)都有对应产物;Orca 与 ZCode 的 12 个下载地址已逐一验证可下载。收窄支持范围不需要改代码,改 `agents.json` 即可。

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
- `version`:可选,覆盖该 agent 的最新版本号。
- `url`:可选,覆盖下载地址,deb、exe、dmg 类 agent 直接用它。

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

未验证:

- Windows 与 macOS 上的实际安装路径:NSIS 静默安装、dmg 挂载拷贝、注册表与 Info.plist 读版本。
- 任何真实升级动作,本机只跑过 `--dry-run`。

## License

MIT,见 [LICENSE](LICENSE)。
