# 会话能力矩阵（v0.1.7 设计输入）

调研日期：2026-12-16。证据来源：本机只读实测（命令输出、`/proc`、包内源码与 README）+ 官方文档。
未向任何运行中的会话发送消息，未终止任何进程，未打印任何 token 或密钥。

## 结论分类

| 分类 | 含义 | upagt v0.1.7 行为 |
|---|---|---|
| 可干预且可恢复 | 有 CLI/ACP 入口能向运行中会话发提示词或命令，且能按会话 id 恢复 | 查会话 → 终止前干预 → 终止 → 恢复 |
| 只能恢复 | 能按会话 id 恢复，但没有向运行中会话注入的入口 | 待定，见文末待决问题 |
| 只能提示跳过 | 既不能注入，也不能按 id 恢复（或无会话概念） | 待定，见文末待决问题 |

## 矩阵（14 个条目）

| 条目 | upagt 归类 | 运行检测 | 查会话 | 终止前干预 | 按 id 恢复 | 结论 |
|---|---|---|---|---|---|---|
| claude | CLI | `pgrep -x claude`；权威 `claude agents --json` | `claude agents --json`（id/sessionId/cwd/kind/state）；转录 `~/.claude/projects/<project>/<id>.jsonl` | `claude --resume <id> "prompt"`（先作为下一回合发给会话再附着）；仅运行中的 background 会话；命令行不能有管道/重定向、配置类、输出类、限制类 flag，否则不发并退出 1；提示词不能以 `/` 或 `!` 开头，会话等待回答时不发；`claude stop <id>` | `claude --resume <id>`、`--continue` | 条件可干预 + 可恢复 |
| claude-desktop | 桌面版 | `/usr/lib/claude-desktop/claude-desktop` 主进程（排除 `--type=`） | Code 会话同 CLI；Chat/Cowork 无本地可读结构；进程→会话无接口 | 无（`claude://` 深链只能新建/预填/打开） | `claude --desktop --resume <id>`（打开到桌面） | 只能提示跳过 |
| chatgpt | 桌面版 | `/usr/lib/chatgpt/ChatGPT` + `/usr/lib/chatgpt/resources/codex ... app-server\|exec-server` | `~/.codex/state_5.sqlite` threads、`session_index.jsonl`、rollout、`thread-writer-locks/<uuid>.lock`；进程→thread 靠 `/proc/<pid>/fd` | `codex queue --thread <uuid> --message <text> [--resume]`（Stable，未实测投递） | `codex resume <id>`、`codex exec resume <id>`、`codex://threads/<id>` | 可干预且可恢复 |
| codex | CLI | `pgrep -x codex` | 同上；fd 映射实测可行 | 同上 | 同上 | 可干预且可恢复 |
| comfyui | CLI（服务） | python `main.py` 进程 / 端口 8188 | 无 agent 会话概念 | 无 | 无 | 只能提示跳过 |
| comfyui-desktop | 桌面版 | upagt 现有 `comfyDesktopRunningPattern` | 无 agent 会话；包内只有 `/opt/Comfy Desktop` 与 `.desktop` | 无 | 无 | 只能提示跳过 |
| dsh | CLI | `pgrep -f '@deepseek-ai/dsh/lib/bin\.js'` | `~/.dsh/sessions/<cwd编码>/<id>/session.v4.jsonl.zstd` + `session.lock`（内核租约）；索引 `sessions.sqlite` | 无（ACP `session/resume` 只收非活跃会话，活跃报 `session is already active`） | `dsh --profile headless --session-id <id>`、`dsh-tui --resume [id]`、ACP `session/resume` | 只能恢复 |
| kimi | CLI | `pgrep -af 'kimi-code/dist/main\.mjs\|(^\|/)kimi( \|$)'`；实例 `~/.kimi-code/server/instances/<ulid>.json` | `~/.kimi-code/sessions/<workDirKey>/session_<uuid>/`、`session_index.jsonl`、锁 `locks/sessions/session_<uuid>.lock`（含 pid，须校验存活） | 有条件：本地 server 在跑时 `POST /api/v1/sessions/{id}/prompts`（需 token；持锁会话返 40931）；`kimi acp` 是另起进程附着 | `kimi --session <id>`（`-S`）、`--continue`、`kimi session list --json`、ACP `session/load\|resume` | 只能恢复（有条件可干预） |
| kimi-desktop | 桌面版 | 实例 JSON `product=="kimi-code-desktop"` + pid 存活（进程名未验证） | 与 CLI 共享 `~/.kimi-code/sessions/` | 桌面实例本地 REST（同 KAP，需 token，未验证）；无 ACP | CLI 侧 `kimi --session <id>`；`kimi app` 只开新会话 | 只能提示跳过 |
| mcode | CLI | `pgrep -f '^minimax-code( \|$)'`；辅助 `~/.minimax-code/.mcode-active/<pid>.json`（仅 pid） | `~/.minimax/sessions/mvs_<id>/`、`~/.minimax/v2/sqlite/runtime-state.sqlite`（local_runtime_sessions / _session_locks）；进程→会话靠 fd 里 `observability/logs/sessions/mvs_<id>/`（可一对多） | 无（`mcode exec --session <id>` 另起 runtime，占用时 `SESSION_BUSY / other-runtime`；ACP 只管本进程会话） | `mcode --session <id>`、`-c/--continue`、`mcode exec --session <id>`、兼容 `--resume <id>`、ACP `session/load\|resume` | 只能恢复 |
| mcode-desktop | 桌面版 | 进程名未验证（macOS `MiniMax Code`、Windows `MiniMax Code.exe` 为推断） | 与 CLI 共享 data dir 时同构（桌面 data dir 未验证） | 无（`mcode app [path]` 只开新任务；Remote Control/IM 需配对） | 无按 id 在桌面恢复的 CLI；CLI 侧可恢复同一 `mvs_` 会话 | 只能提示跳过 |
| orca | CLI（实为 Orca IDE） | upagt 现有 `processRunningFn("/opt/Orca/orca-ide")`；另有 `orca-agents` 守护 | `orca-ide agent list`（含 Orca session ID）、`agent show`、`agent read`、`terminal list`、`search <query> --json` | `orca-ide agent send <orca_session_id> <text> [--now]`（chat agent，`--now` steer 运行中 turn）；终端 agent 用 `orchestration send`（`terminal send` 的帮助写明不要往 agent 输入里打字）；`agent wait`、`terminal wait` | 无按 id 恢复的 CLI 命令（面板 Agent Session History 的 Resume 调各 agent 自己的 resume 命令） | 可干预；恢复无 CLI 入口 |
| pi | CLI | `pgrep -af 'earendil-works/pi-coding-agent\|\.pi/agent/(bin/pi\|install/releases/.*/node_modules/\.bin/pi)'`；无锁无注册表 | `~/.pi/agent/sessions/--<path>--/<timestamp>_<id>.jsonl`（首行 SessionHeader）；进程→会话只能启发式 | 无（无 daemon/socket/HTTP/ACP；`pi --mode rpc` 只控自己启动的子进程） | `pi --continue`、`--resume`、`--session <path\|id>`、`--session-id <id>`、`--fork`、RPC `switch_session` | 只能恢复 |
| zcode | CLI（实为 ZCode 桌面版） | 桌面 `/opt/ZCode/zcode`（Electron）；CLI 进程名 `zcode-cli`（node）；upagt 现有条目无运行检测 | CLI：`~/.zcode/cli/db/db.sqlite`（只读）+ `~/.zcode/cli/rollout/model-io-sess_*.jsonl`；桌面：`~/.zcode/v2/tasks-index.sqlite`（schema 未查）；app-server `session/list` | 另起 `node /opt/ZCode/resources/glm/zcode.cjs app-server`（stdio 行 JSON）：`session/create\|resume\|send\|read\|messages\|list\|stop\|close`；运行中 CLI 的 `/tmp/zcode-official-*/endpoint.sock` 是带 token 校验的 HTTP 代理（403），不可用；对活跃会话是否可 resume/send 未验证 | app-server `session/resume`；headless `zcode --prompt ... --resume <sessionId>`、`--continue` | 只能恢复 |

## 逐条要点与证据

### claude（Claude Code CLI，本机 2.1.348）
- 干预入口是官方的 background 会话提示词投递：`claude --resume <session-id> "prompt"`、`claude -p --resume <id> "prompt"`（v2.1.285+）。
- 官方原文（https://code.claude.com/docs/en/sessions 的「Resume a running background session」）：命令行里有管道或重定向的输入输出、配置会话的 flag（`--permission-mode`、`--model`、`--settings`）、读输出的 flag（`--output-format json`、`--json-schema`）、限制或回退的 flag（`--max-turns`、`--max-budget-usd`）之一，或 agent view 被关掉时，Claude Code 什么都不发并以状态 1 退出。提示词以 `/` 或 `!` 开头不发；会话正等你回答问题时任何提示词都不发。
- 对 upagt 的含义：这条命令必须在真实终端下跑，不能用管道收输出，只能走 upagt 现有的终端接管路径；`claude -p --resume` 也不会让它变成非交互。
- `claude attach <id>`、`claude stop <id>`、`claude respawn <id>`、`claude logs <id>` 可用于查看与停止。
- 跨会话消息由运行中的 Claude 调内置工具 `ListAgents`/`SendMessage` 完成，不是外部命令。
- 无内置 ACP；`claude-code-acp` 是 Zed 的 SDK 适配器，另起进程，不能附着运行中的 CLI。
- 证据：`claude --help`、`claude agents --json`、https://code.claude.com/docs/en/sessions 、https://code.claude.com/docs/en/agent-view 、https://code.claude.com/docs/en/cross-session-messaging 。

### claude-desktop（本机已装 19.28495.1，从未运行）
- Code 标签页会话就是 Claude Code 会话，转录在 `~/.claude/projects/<project>/<id>.jsonl`；Chat/Cowork 会话只有 UUID，无本地可读结构。
- 深链 `claude://claude.ai/new?q=`、`claude://code/new?q=&folder=`、`claude://cowork/new`、`claude://claude.ai/chat/{id}` 只能新建、预填或打开，不能投递到运行中会话。
- 恢复只有"打开"：`claude --desktop --resume <id>`；官方说明不会移动仍在别的终端打开或后台运行的会话。
- 证据：https://code.claude.com/docs/en/desktop.md 、https://support.claude.com/en/articles/14729294 、本机 `dpkg -L claude-desktop`。

### chatgpt（ChatGPT 桌面版，本机 26.1120.50957，运行中）与 codex（CLI 0.178.0）
- 桌面版捆绑 `/usr/lib/chatgpt/resources/codex`（0.171.0-alpha.13.2），系统另装 npm 版 0.178.0；两者共用 `~/.codex`。
- 进程→会话 id：读 `/proc/<pid>/fd`，找 `~/.codex/thread-writer-locks/<uuid>.lock` 与 `~/.codex/sessions/.../rollout-...-<uuid>.jsonl`，文件名里的 UUID 即 thread id。codex 调研在 PID 3006521 与 1738885 上实测成功；桌面 exec-server 不持有单一 thread。
- 干预：`codex queue --thread <uuid|名> --message <text> [--resume] [--remote ...]`（官方标 Stable），写入 `~/.codex/queue_1.sqlite` 的 `queued_items`。本次未实际发送，投递行为未验证。
- 实验性：`codex app-server` JSON-RPC（`thread/list`、`thread/resume`、`thread/read`、`turn/start`、`turn/steer`、`turn/interrupt`），`codex app-server proxy` 可代理到 `~/.codex/app-server-control/app-server-control.sock`；本机该软链指向不存在的 `/tmp/codex-daemon-1000/...`，daemon 未运行。
- 恢复：`codex resume <id>`、`codex exec resume <id>`、`codex fork <id>`、深链 `codex://threads/<id>`。
- 无官方 ACP；`@zed-industries/codex-acp` 是第三方适配器。
- 证据：`codex queue --help`、`codex resume --help`、https://learn.chatgpt.com/codex/developer-commands 、https://learn.chatgpt.com/docs/app/commands 、https://raw.githubusercontent.com/openai/codex/main/codex-rs/app-server/README.md 。

### comfyui 与 comfyui-desktop
- comfyui：`~/ComfyUI` 是 git 仓库（HEAD `9e7bef5`），无服务进程，`~/ComfyUI/user` 不存在，`~/.config/*[Cc]omfy*` 无匹配。无 agent 会话概念。
- comfyui-desktop：已装 `comfyui-desktop-2 1.3.0-261215j6adxhuvh`，无进程在跑；`dpkg -L` 除 `/usr/share` 外只有 `/opt/Comfy Desktop`（Electron 资源与 `node_modules`），`/usr/bin` 下没有命令，没有 CLI 或 ACP 入口。
- 两者都只能说明并跳过。

### dsh（本机已装 0.3.0-rc.3）
- 会话目录 `~/.dsh/sessions/<cwd编码>/<id>/`，内含 `session.v4.jsonl.zstd` 与 `session.lock`；JSONL 持久化层有跨进程内核租约。索引 `~/.dsh/sessions/sessions.sqlite`（`t_sessions`）。
- ACP（`dsh --profile acp`，官方包 `@deepseek-ai/dsh-acp`）支持 `session/prompt`、`session/cancel`、`session/list`、`session/resume`、`session/close`，不支持 `session/load`；源码对已占用会话直接报 `session is already active`。
- Web Host 的 `dsh-api-session-controller` 是浏览器协议，需 Remote 授权，不是 CLI 入口。
- 恢复：`dsh --profile headless --session-id <id> "<task>"`、`dsh-tui --resume [id]`、ACP `session/resume`（仅非活跃）。
- 本机无运行中 dsh 进程，进程→会话映射未实测。

### kimi（本机 2.10.1）与 kimi-desktop（本机未装）
- 会话在 `~/.kimi-code/sessions/<workDirKey>/session_<uuid>/`（`state.json`、`agents/main/wire.jsonl`），顶层 `session_index.jsonl`。
- 锁 `~/.kimi-code/locks/sessions/session_<uuid>.lock` 含 `pid`、`token`、`clientIdentity`。本机 104 个锁文件全部是死进程留下的，判定运行必须校验 `/proc/<pid>`。
- 本地 server 实例注册 `~/.kimi-code/server/instances/<ulid>.json`（`pid`、`port`、`product`、`heartbeat_at`）；`product` 取 `kimi-code-cli` 或 `kimi-code-desktop`。
- 干预：有条件。本地 server（`kimi web`/`kimi rc`）在跑时可调 REST `POST /api/v1/sessions/{id}/prompts`（`delivery: queue|steer`）、`:steer`、`:cancel`、`:continue`、`:wait`；需 bearer token（`~/.kimi-code/server.token`）；持锁会话返 `40931 session locked by another process`。
- ACP：`kimi acp` 声明 `loadSession: true`、`sessionCapabilities.resume`、`session/list`、`session/fork`；`session/resume` 按 id 附着且不回放历史。
- 恢复：`kimi --session <id>`（别名 `-S`，隐藏 `-r/--resume`）、`kimi --continue`、`kimi session list --json`。
- kimi-desktop：官方 Linux 仅 x86_64，本机 arm64 装不了；`https://code.kimi.com/kimi-code/desktop/` 当前 404。本机 `~/.local/share/applications/kimi-code-app.desktop` 是自建的 `kimi web` Chrome 窗口包装，不是官方桌面端。upagt 现在在 `linux/arm64` 上把这个套壳当作 kimi-desktop 管理（写脚本、desktop 文件与图标，当前版本与最新版本取 Kimi CLI），不做运行检测；它没有会话闸门，升级 CLI 时走 `kimi` 条目自己的闸门。
- 证据：https://moonshotai.github.io/kimi-code/en/reference/kimi-acp.md 、https://moonshotai.github.io/kimi-code/en/guides/sessions.md 、https://moonshotai.github.io/kimi-code/en/configuration/data-locations.md 、https://www.kimi.com/code/docs/en/kimi-code-desktop/project-and-session-management.html 。

### mcode（本机 0.8.8）与 mcode-desktop（本机无 Linux 构建）
- 进程名 `minimax-code`，argv 已被改写，`pgrep -f 'mcode'` 不可靠；用 `pgrep -f '^minimax-code( |$)'` 或 `pgrep -x minimax-code`。
- `~/.minimax-code/.mcode-active/<pid>.json` 只有 `pid` 与 `startedAtMs`，本机 107 个文件含陈旧项。
- 进程→会话 id：读 `/proc/<pid>/fd` 里 `~/.minimax/v2/observability/logs/sessions/mvs_<id>/`。实测 5 个进程中 4 个可映射，其中一个宿主型进程同时打开 5 个会话日志，所以是"一组会话"而不是一对一。
- 跨进程占用：`local_runtime_session_locks`（`session_id`、`owner_id`、`owner_kind`、`expires_at_ms`，`owner_id` 形如 `cli:<pid>:...` 或 `electron:<pid>:...`）。被占时 `mcode exec --session <id>` 返 `409 SESSION_BUSY / other-runtime`，提示"这里插不进它正在跑的这一轮"。
- ACP `mcode acp`：`session/new`、`load`、`list`、`fork`、`resume`、`close`、`prompt`、`cancel`，加私有扩展 `mcode/session/steer`、`mcode/session/queue/*`、`mcode/session/activate`；对已有活跃 turn 的会话再发 prompt 报 `local_session_busy`。
- 恢复：`mcode --session <id>`、`-c/--continue`、`mcode exec --session <id> "<prompt>"`、兼容 `--resume <id>`、ACP `session/load`/`session/resume`、SDK `resumeThread`。
- mcode-desktop：`latest-linux.yml` 返回 `NoSuchKey`，官方仅 macOS 12+ 与 Windows 10+；`mcode app [path]` 只开新任务；Remote Control 与 IM 需配对或绑定，无法无头调用。
- 证据：本机 0.8.8 打包源码只读检索、https://agent.minimax.io/docs/cli/* 。

### orca（Orca IDE，本机 1.4.311，运行中）
- upagt 归为 CLI，实际是桌面 IDE；`/usr/bin/orca` 是 GNOME 屏幕阅读器（包 `orca`），与本条目无关。upagt 用包名 `orca-ide` 取版本，用 `/opt/Orca/orca-ide` 判运行，不受同名干扰。
- `~/.local/bin/orca-ide` 是真正的 CLI 入口（`orca-ide --help` 列出 440 条命令，`orca-ide agent-context --json` 给机器可读 schema）。
- 查会话：`agent list`（open agents/chats/terminals + Orca session ID）、`agent show`、`agent read`、`terminal list`、`search <query> [--json] [--index-status]`、`status`。
- 干预：`agent send <orca_session_id> <text> [--now]`（chat agent；忙时排队，`--now` steer 当前 turn；`--retry-request <id>` 只重放不重发），`agent wait <request-id>`；终端 agent 拒收，改用 `orchestration send`（终端句柄由 `agent show` 列出）；`terminal send` 的帮助写明「never type into its input」，upagt 不用它；另有 `terminal read`、`terminal wait`、`terminal close`。
- 恢复：CLI 没有按 id 恢复会话的命令。`orca-ide agent-context --json` 的 440 条命令里与 resume 相关的只有 `serve restore resume`（恢复 Orca 服务，不是会话），没有 `agent resume`；`agent launch` 只开新会话。面板 Agent Session History 的 Resume 是在新终端跑各 agent 自己的 resume 命令。
- 本机状态：`orca-ide`（pid 3208711）与 `orca-agents` 守护（pid 1592226）在跑；`~/.config/orca/agent-session-recovery.json` 为 `{"version":2,"entries":[]}`；`acp-listing-sessions` 下 aug/copilot/dsh/kimi/omp 五个子目录均为空。
- 证据：`orca-ide --help`、`orca-ide agent send --help`、`orca-ide search --help`、https://www.onorca.dev/docs/agents/session-history 。

### pi（本机 1.10.0）
- 会话 `~/.pi/agent/sessions/--<path>--/<timestamp>_<session-id>.jsonl`，首行 `SessionHeader`（`type`、`version`、`id`、`timestamp`、`cwd`）。本机尚无该目录。
- 没有锁、没有实例注册、没有 daemon/socket/HTTP/ACP；`pi --mode rpc` 只能控制自己启动的子进程（`prompt`、`steer`、`abort`、`get_state`、`switch_session` 等）。
- 恢复：`pi --continue`、`pi --resume`、`pi --session <path|id>`（接受部分 ID 模糊匹配）、`pi --session-id <id>`、`pi --fork`。
- 证据：本机 `pi --help`、包内 `docs/{rpc,rpc-commands,sessions,session-format,cli}.md`。

### zcode（upagt 条目是 ZCode 桌面版，deb 装到 `/opt/ZCode`）
- upagt 的 zcode 条目取 `installedVersion(ctx, "zcode", "ZCode")`，从 `cdn-zcode.z.ai` 的 electron releases 下载，Upgrade 里没有运行检测。
- 桌面版自带 agent runtime：`/opt/ZCode/resources/glm/zcode.cjs`。`node zcode.cjs app-server` 是 stdio 行 JSON 协议，方法含 `session/create`、`session/resume`、`session/send`、`session/read`、`session/messages`、`session/list`、`session/fork`、`session/stop`、`session/close`、`session/cancelBackgroundTask`、`session/subscribe`、`session/setModel`、`session/setMode`、`session/compact`；服务端会发 `session/requestRuntimePreferences`、`interaction/requestPermission`、`interaction/requestUserInput` 等请求。
- 本机已有可用范例：`~/.agents/skills/ai-stack/scripts/zcode_run.py` 用 `session/create` + `session/send` + `session/read` 跑一次任务，并核验模型与强度。
- 运行中 CLI 进程的 `/tmp/zcode-official-*/endpoint.sock` 是 unix socket 上的 HTTP 服务，校验 `authorization` 里的 session token（未知 token 返 403），按路径前缀白名单代理到 ZCode API，不是可用的附着入口。`/tmp` 下有数百个陈旧 socket，不能凭文件存在判断进程在跑。
- 恢复：app-server `session/resume`；headless `zcode --prompt "..." --resume <sessionId> --cwd <dir>`、`--continue`/`-c`（与 `--resume` 互斥）。会话 id 新旧两种形态：`session_<32 hex>`（≥0.17.0）、`sess_<uuid>`（≤0.16.9）。
- 会话落点：CLI 在 `~/.zcode/cli/db/db.sqlite`（WAL，活跃写入，只读打开）与 `~/.zcode/cli/rollout/model-io-sess_*.jsonl`；桌面任务索引在 `~/.zcode/v2/tasks-index.sqlite`（schema 未查）。两者是否同一份会话未验证。
- 证据：本机 `zcode.cjs` 字符串检索、`zcode_run.py`、https://github.com/zai-org/ZCode/raw/3c5b227649371507ddc4eb46ac5133afe6db1cab/apps/zcode-cli/docs/usage/06-sessions.md 。
- 归类说明：app-server 有 `session/send` 与 `session/stop`，但能否对另一个进程持有的活跃会话发送未验证，所以矩阵暂列「只能恢复」；补测通过则升为「可干预且可恢复」。

## 未验证项（需要在受控环境补测）

1. zcode：桌面任务是否出现在 app-server `session/list`；第二个 app-server 对活跃会话 `session/resume`/`session/send` 是否被拒；`~/.zcode/v2/tasks-index.sqlite` 的 schema。
2. codex 与 chatgpt：`codex queue` 的端到端投递（是否被运行中的 TUI 或桌面会话消费，是否需要 daemon 或 `--resume`）。
3. claude：`claude --resume <id> "prompt"` 对 background 会话的实际投递（需要真实 TTY）。
4. kimi：持锁会话的 ACP 与 REST 行为；桌面端实例 token 的获取方式。
5. orca：`orchestration send`（`--type question`）对运行中终端 agent 的实测，以及不带 `--from` 时能否发出；面板 Resume 是否有 CLI 等价物。
6. dsh、pi、mcode：进程→会话 id 映射在有运行进程时的实测（当前无运行进程）。
7. kimi-desktop、mcode-desktop：官方桌面进程名与桌面 data dir 路径（本机装不了）。kimi-desktop 在 arm64 上的套壳不做运行检测，没有这一项。

## upagt 现状与差距

- 现有运行检测只覆盖五个桌面版（`refuseIfRunning`：chatgpt、claude-desktop、comfyui-desktop、kimi-desktop、mcode-desktop）；orca 只打印一行提示；zcode 与全部 CLI 条目没有运行检测。kimi-desktop 在 `linux/arm64` 上装的是套壳文件，没有可检测的进程。
- upagt 归为 CLI 的 orca 与 zcode 实际是桌面应用，会话处理方式与 CLI 不同。
- 现有 `refuseIfRunning` 是"检测到在跑就拒绝升级"，v0.1.7 要换成"查会话 → 能干预则干预 → 终止 → 恢复，不能则说明并跳过"。
- 终止动作与会话读写都要做成可替换接缝，测试里不得真的终止本机进程。
- 运行检测不能只看 `pgrep -f` 的输出：upagt 自己的命令行里带 agent 名，必须排除自身与祖先进程。
- claude 的干预命令需要真实终端，只能走终端接管路径。

## 待决问题（需要用户定）

1. 检测到 agent 在运行、但它属于「只能恢复」或「只能提示跳过」时，upagt 是照常升级并打印恢复命令，还是在它运行期间跳过升级？
2. 「可干预」的提示词用什么文案？固定一句（例如「upagt 即将升级本程序，请保存进度并结束当前回合」），还是让用户输入？
3. 干预失败（命令退出非零或发送被拒）时，继续终止并升级，还是中止这一条？
4. 终止方式：SIGTERM 后等多久算超时，超时是否升级为 SIGKILL？
