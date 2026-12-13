# Forktail — 轻量化 Worktree 与多 Agent 终端工作台设计文档

> **历史文档**：本文描述的是早期 v0.1 架构草案，不能作为当前功能清单或交互说明。当前版本以仓库根目录 [README](../README.md) 和实际代码为准。

> **定位**：Orca 的极简轻量化版本，聚焦「Git Worktree 隔离 + 多 CLI Agent 终端管理」，面向 Windows 10/11 提供单文件便携绿色版（免安装、零外网依赖、不写注册表）。

---

## 1. 设计目标与边界

### 1.1 核心目标
1. **单文件绿色便携**：构建产物仅 1 个 `Forktail.exe`（约 12–18 MB），无需安装程序、不写 Windows 注册表、不写 `Program Files` 或用户系统目录、不注册系统服务；所有数据存放在同级 `./data/` 目录，删除目录即可彻底清理。
2. **100% 离线可用**：前端静态资源、图标、字体样式全部通过 Go `embed.FS` 打进 `Forktail.exe`，零外网 CDN 请求，适合离线/内网开发环境。
3. **多 CLI 与多 Profile 统一接入**：内置 **Trae 2.0 CLI**、**Claude Code（官方）**、**Claude Code（DeepSeek 实验预设）**、**Codex CLI**、**Gemini CLI** 及 **PowerShell / 自定义命令**，支持为同一 CLI 创建多套环境 Profile（不同 `BASE_URL` / `MODEL` / `API_KEY` / 代理），一键并行开窗对比实验。
4. **简洁美观的交互体验**：默认「左 Worktree 列表 + 中沉浸终端」，右侧 Git Diff 抽屉按需展开，深/浅双主题、键盘优先。

### 1.2 边界说明
- **v0.1 暂不做**：内置浏览器、插件系统、Slack/Linear 连接器、远程 Pairing、多 Agent 自动编排 DAG、定时自动化。
- **合规运行原则**：采用标准绿色软件机制（免安装、无系统残留），但不包含任何反检测、进程隐藏或绕过终端安全审计/EDR 的功能；程序正常以标准用户进程运行并监听本机回环地址 `127.0.0.1`。

---

## 2. 系统架构

```mermaid
flowchart TB
    Browser["本地浏览器 (Edge / Chrome)\nReact 19 + Tailwind v4 + xterm.js"]
    subgraph Exe["Forktail.exe (单进程 Go 二进制 · CGO_ENABLED=0)"]
        Embed["embed.FS\n离线前端静态资源"]
        HTTP["net/http (Go 1.22+ ServeMux)\nREST API + 本地 Token 鉴权"]
        WS["WebSocket Hub\n终端实时流 + 历史回放 + Resize"]
        WT["Git Worktree Manager\nexecFile 调用 git.exe"]
        PTY["ConPTY Session Manager\nCreatePseudoConsole + Job Object"]
        ADP["CLI Adapter Registry\nTrae 2.0 / Claude / Codex / Gemini / Shell"]
        DB["Pure-Go SQLite\nmodernc.org/sqlite"]
    end
    subgraph Data["./data/ (同级便携目录)"]
        SQLiteFile["cove.db"]
        CfgFile["config.json"]
        Logs["logs/<session>.log"]
        WSpace["workspaces/<repo>/<wt>/"]
    end

    Browser <-->|"HTTP / WS (127.0.0.1)"| HTTP
    Browser <-->|"WS /ws/sessions/{id}"| WS
    HTTP --> Embed
    HTTP --> WT
    HTTP --> PTY
    HTTP --> ADP
    HTTP --> DB
    WS --> PTY
    PTY --> ADP
    DB --> SQLiteFile
    ADP --> CfgFile
    PTY --> Logs
    WT --> WSpace
```

### 2.1 技术选型一览

| 模块 | 选型 | 理由 |
| :--- | :--- | :--- |
| **后端语言与 HTTP** | Go 1.23+、标准库 `net/http` | `CGO_ENABLED=0` 零依赖编译单 exe；Go 1.22+ 原生路由足够简洁 |
| **WebSocket** | `github.com/coder/websocket` | 纯 Go、API 简洁、对并发写入与上下文取消友好 |
| **Windows 伪终端** | Windows 原生 ConPTY（`CreatePseudoConsole`）+ Job Object | Win10 1809+ / Win11 系统原生支持；绑定 Job Object 确保子进程树彻底清理 |
| **本地数据库** | `modernc.org/sqlite` | 纯 Go 实现 SQLite，无需 CGO / GCC，零外部 DLL |
| **前端框架** | React 19 + TypeScript + Vite + Tailwind CSS v4 | 开发效率高，构建后体积极小（gzip 后 < 300 KB） |
| **终端组件** | `@xterm/xterm` + `addon-fit` + `addon-web-links` | 成熟的 Web 终端渲染，支持完整 ANSI / TUI（适配 Claude/Trae 等交互式 CLI） |

### 2.2 为什么目标电脑已有 Python / Java / Node 20 仍选 Go 单 exe？

| 方案 | 复用目标机已有环境？ | 实际落地痛点 |
| :--- | :--- | :--- |
| **Go 单 `.exe`（采用）** | 零依赖，独立运行 | **最稳**：单个 ~15MB exe，直接调 Windows ConPTY，零运行时冲突；公司已有的 **Node 20** 和 **Python** 刚好干净地留给 `claude` / `trae-cli` 使用 |
| **Node 20 运行** | 复用 Node 20 | 本机开发为 Node 26，与公司 Node 20 存在跨大版本 **C++ 原生模块 ABI 冲突**（`node-pty` / SQLite）；且 Node 20 无内置 `node:sqlite`，离线内网编译原生模块极易踩坑 |
| **Python 运行** | 复用 Python | 依赖 `pywinpty` 等原生 wheel 与虚拟环境目录，跨机器版本对齐麻烦，不够“绿色单文件” |
| **Java 运行** | 复用 Java | `pty4j` 仍附带原生 DLL，且 JVM 启动慢、常驻内存高（200MB+），不符合轻量化目标 |

---

## 3. 便携目录结构（运行时）

```text
Forktail/
├── Forktail.exe                    # 唯一可执行文件（内嵌前端）
└── data/                       # 首次启动自动创建，整包拷走即迁移
    ├── config.json             # 全局设置、自定义 git/CLI 路径与环境变量
    ├── cove.db                 # SQLite 状态库（repos / worktrees / sessions）
    ├── logs/                   # 每个终端会话的原始输出日志
    │   └── sess_xxx.log
    └── workspaces/             # 默认托管的 Git Worktree 目录（可配置自定义根路径）
        └── <repo-name>/
            └── <worktree-name>/
```

---

## 4. 核心模块详细设计

### 4.1 数据模型（SQLite）

仅保留 3 张核心表，避免过度设计：

```sql
CREATE TABLE repos (
  id             TEXT PRIMARY KEY,
  name           TEXT NOT NULL,
  root_path      TEXT NOT NULL UNIQUE,
  default_branch TEXT NOT NULL DEFAULT 'main',
  created_at     INTEGER NOT NULL
);

CREATE TABLE worktrees (
  id         TEXT PRIMARY KEY,
  repo_id    TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
  name       TEXT NOT NULL,
  branch     TEXT NOT NULL,
  path       TEXT NOT NULL UNIQUE,
  created_at INTEGER NOT NULL
);

CREATE TABLE sessions (
  id          TEXT PRIMARY KEY,
  worktree_id TEXT NOT NULL REFERENCES worktrees(id) ON DELETE CASCADE,
  adapter_id  TEXT NOT NULL,
  title       TEXT NOT NULL,
  pid         INTEGER,
  status      TEXT NOT NULL, -- starting | running | waiting | idle | exited
  mode        TEXT NOT NULL DEFAULT 'chat', -- chat | terminal
  model       TEXT NOT NULL DEFAULT '',
  cli_session TEXT NOT NULL DEFAULT '',     -- 底层 CLI 的会话 ID（用于 --resume 续聊）
  exit_code   INTEGER,
  log_path    TEXT NOT NULL,
  created_at  INTEGER NOT NULL,
  updated_at  INTEGER NOT NULL
);

CREATE TABLE messages (
  id         TEXT PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  role       TEXT NOT NULL, -- user | assistant
  content    TEXT NOT NULL,
  steps_json TEXT NOT NULL DEFAULT '[]', -- 折叠展示的工具调用/执行步骤
  model      TEXT NOT NULL DEFAULT '',
  duration_ms INTEGER,
  created_at INTEGER NOT NULL
);
```

> 启动时执行一次启动对账（Reconciliation）：将上次异常退出遗留在库中仍标记为 `running` 的历史 Session 统一置为 `exited`，保证状态准确。

### 4.2 Git Worktree Manager
- **Git 路径解析**：优先读取 `config.json` 中的 `gitPath`（支持内网携带的 `PortableGit\bin\git.exe`），未配置时自动从 `PATH` 查找 `git`。
- **防命令注入**：全部通过 `exec.CommandContext(ctx, gitExe, args...)` 传参数组执行，绝不拼接 shell 字符串。
- **核心操作**：
  - `AddRepo(rootPath)`：校验 `.git` 合法性并读取默认分支（`git symbolic-ref` / `git branch --show-current`）。
  - `CreateWorktree(repo, name, baseBranch)`：生成新分支（默认 `forktail/<name>` 或用户指定），执行 `git worktree add -b <branch> <targetPath> <baseBranch>`。
  - `RemoveWorktree(wt, force)`：先终止该 Worktree 下所有活跃 Session，再执行 `git worktree remove` 与 `git worktree prune`。
  - `GetDiff(wt)`：通过 `git status --porcelain=v1` + `git diff --numstat` 返回变更文件列表，按需返回单文件 `git diff -- <file>`（限制单文件最大返回 256 KB 防止大文件卡顿）。

### 4.3 Windows ConPTY Session Manager
1. **启动与隔离**：
   - 使用 Windows API `CreatePseudoConsole` 在指定 Worktree 根目录（`cwd`）拉起目标 CLI。
   - 为每个 Session 创建独立 Windows **Job Object**，设置 `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`，将子进程加入该 Job；当用户关闭 Tab 或退出 `Forktail.exe` 时关闭 Job Handle，系统自动清理整个子进程树（防止 Node/Python/Shell 孤儿进程残留）。
2. **输出分发与断线重连**：
   - 每个活跃 Session 在内存中维护一个 **256 KB 环形缓冲区（Ring Buffer）**，同时异步追加写入 `./data/logs/<sessionId>.log`。
   - 浏览器关闭重开或切换 Tab 时，WS 建连瞬间先推回环形缓冲区历史，再无缝衔接实时输出流。
3. **轻量状态推断**：
   - 进程活跃输出中 -> `running`
   - 超过 4 秒无新输出且进程存活 -> `idle`（若尾部匹配常见确认提示如 `[Y/n]`、`? `、`Approve`、`确认` 则标为 `waiting`）
   - 进程退出 -> `exited`（记录 `exitCode`）

### 4.4 CLI Adapter & Profile Registry（Trae 2.0 + Claude DeepSeek + 主流 CLI）

支持 **「底层 CLI + 多套 Profile 预设」** 模型：同一个可执行文件（例如 `claude`）可以配置多个 Profile（官方 / DeepSeek / 公司内网模型网关），在同一 Worktree 下并排开 Tab 做对照实验，且环境变量只注入该会话子进程，**不污染系统全局环境变量**。

| Adapter / Profile ID | 显示名 | 底层命令 | 参数与预设环境变量 | 探测命令 |
| :--- | :--- | :--- | :--- | :--- |
| `trae` | **Trae 2.0 CLI** | `trae-cli`（可改为 `trae` 或绝对路径） | 交互：`interactive --working-dir <cwd>`；任务：`run "<prompt>" --working-dir <cwd>`；支持 `--model` / `--provider` / `--config-file` | `--version` |
| `claude` | **Claude Code** | `claude` | 交互：直接启动（`cwd` 为 worktree）；可选初始 Prompt 与 `--model` | `--version` |
| `claude-deepseek` | **Claude Code (DeepSeek)** | `claude` | 复用 `claude` 命令，自动注入 DeepSeek Anthropic 兼容端点：`ANTHROPIC_BASE_URL=https://api.deepseek.com/anthropic`、`ANTHROPIC_AUTH_TOKEN=<用户配置>`、`ANTHROPIC_MODEL=deepseek-chat`（可切 `deepseek-reasoner`）、`API_TIMEOUT_MS=600000`、`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` | `--version` |
| `codex` | **Codex CLI** | `codex` | 交互：直接启动；支持可选 `--model` | `--version` |
| `gemini` | **Gemini CLI** | `gemini` | 交互：直接启动；支持可选 `--model` | `--version` |
| `shell` | **PowerShell** | `powershell.exe`（优先 `pwsh.exe`） | `-NoLogo` | — |

`./data/config.json` 示例（支持任意自定义 Profile 扩展，敏感 Token 仅存本地不上传）：

```json
{
  "port": 0,
  "autoOpenBrowser": true,
  "gitPath": "",
  "workspacesDir": "./data/workspaces",
  "adapters": {
    "trae": {
      "name": "Trae 2.0 CLI",
      "command": "trae-cli",
      "defaultArgs": ["interactive"],
      "env": {
        "HTTP_PROXY": "",
        "NO_PROXY": "localhost,127.0.0.1"
      }
    },
    "claude-deepseek": {
      "name": "Claude Code (DeepSeek)",
      "command": "claude",
      "defaultArgs": [],
      "env": {
        "ANTHROPIC_BASE_URL": "https://api.deepseek.com/anthropic",
        "ANTHROPIC_AUTH_TOKEN": "",
        "ANTHROPIC_MODEL": "deepseek-chat",
        "ANTHROPIC_SMALL_FAST_MODEL": "deepseek-chat",
        "API_TIMEOUT_MS": "600000",
        "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1"
      }
    },
    "custom_agent": {
      "name": "Custom CLI",
      "command": "D:\\tools\\my-agent.exe",
      "defaultArgs": [],
      "env": {}
    }
  }
}
```

### 4.5 本地安全与 HTTP / WS 协议

**本地安全防护（防恶意网页跨站劫持本机终端）**：
- 仅监听 `127.0.0.1:<port>`（默认 `0` 自动分配空闲端口，也可在配置里固定）。
- 每次启动生成 32 字节随机 `authToken`：自动打开的浏览器 URL 带 `#token=<authToken>`，前端首次握手换取 `HttpOnly + SameSite=Strict` Cookie；同时服务端校验所有 API/WS 请求的 `Origin` 必须匹配本机地址。

**REST API 清单**：

| Method & Path | 作用 |
| :--- | :--- |
| `GET /api/health` | 返回版本号、本机便携数据目录、Git 可用状态 |
| `GET/POST /api/repos` | 列出/添加本地 Git 仓库 |
| `DELETE /api/repos/{id}` | 移除仓库记录（不删除原仓库文件） |
| `GET/POST /api/worktrees` | 列出/新建 Worktree（支持指定基线分支） |
| `DELETE /api/worktrees/{id}` | 关闭关联会话并清理 Worktree |
| `GET /api/worktrees/{id}/diff` | 获取变更文件列表与指定文件 Diff |
| `GET/PUT /api/adapters` | 获取 CLI 探测状态 / 保存自定义路径与环境变量 |
| `GET/POST /api/sessions` | 列出/启动指定 Worktree 下的 Agent 或 Shell 会话 |
| `DELETE /api/sessions/{id}` | 终止会话并清理整个子进程树 |
| `GET /ws/sessions/{id}` | 双向 PTY 终端 WebSocket 流 |
| `GET /ws/events` | 全局状态推送（Worktree 变更、Session 状态切换） |

**终端 WebSocket 帧格式**：
- 客户端 -> 服务端：`{"type":"input","data":"..."}`、`{"type":"resize","cols":120,"rows":36}`
- 服务端 -> 客户端：`{"type":"replay","data":"..."}`（建连回放）、`{"type":"output","data":"..."}`、`{"type":"exit","code":0}`

---

## 5. 极简前端界面设计（浅色默认 + 多项目 + Chat/终端双模式）

- **视觉与主题**：默认采用高对比**浅色主题**（柔和冷灰侧栏 `#f1f3f7` + 纯白对话/终端画布 `#ffffff` + 校准后的浅色高对比 ANSI 配色），支持一键切换深色主题；100% 离线本地字体（`Segoe UI Variable` / `Microsoft YaHei UI` + `Cascadia Mono` / `Consolas`）。
- **三栏可折叠布局**：
  - **左侧（240px，按项目维度分组，可 `Ctrl+B` 折叠）**：
    - 顶部提供**项目筛选胶囊**（全部 / 单项目专注视图）；
    - 按 **项目（Repo）→ Worktree → 活跃 Agent 徽标** 树状分组展示，每个项目带独立色标，可折叠展开并快捷 `+` 建新 Worktree；底部提供 `+ 添加项目`。
  - **中间主视区（默认 Chat 样式 + 双屏 A/B 对比）**：
    - 顶部保持极简（仅保留双屏对比、Diff 抽屉、设置、深浅色切换），**`Chat 视图 / 原始终端` 切换收进「⚙ 设置」中**（默认采用 Chat 视图，避免顶栏冗余控件）：
      - **Chat 视图（默认）**：用户气泡 + Agent 结构化回复卡片（可折叠的工具调用/执行步骤条 + Markdown 代码块 + 耗时/模型摘要）；底部固定输入框，左下角支持 **选择 CLI + 选择模型（预设列表 + 自由输入自定义模型 ID）**；双屏对比时支持勾选「同步发给双屏做 A/B 对比」，并且左右两屏可各自独立切换模型（例如左 `Trae 2.0 · doubao-seed-code` vs 右 `Claude Code · deepseek-reasoner`）。
      - **原始终端视图（在设置中开启/切换）**：完整 `xterm.js` + ConPTY 交互终端，用于需要 TUI 交互或 PowerShell 调试的场景。
  - **右侧（260px，默认收起，`Ctrl+D` 一键展开）**：Changed Files 列表 + 单文件 Diff 预览。
- **高频快捷键**：
  - `Ctrl+K`：快速命令面板（切项目/Worktree、新建 Agent、切换双屏/模型/主题）
  - `Ctrl+B`：折叠/展开左侧边栏
  - `Ctrl+D`：展开/收起右侧 Git Diff 抽屉
  - `Ctrl+Tab`：切换当前 Worktree 内的会话 Tab

---

## 6. 项目代码结构与单文件打包流程

```text
forktail/
├── cmd/forktail/main.go            # 入口：初始化便携目录、启动 HTTP/WS、自动开浏览器、优雅退出
├── internal/
│   ├── config/                 # config.json 读写与默认值
│   ├── store/                  # modernc.org/sqlite 封装与迁移
│   ├── git/                    # worktree / diff / status 执行封装
│   ├── pty/                    # Windows ConPTY + Job Object + RingBuffer
│   ├── adapter/                # Trae 2.0 / Claude / Codex / Gemini / Shell 适配器
│   ├── api/                    # REST + WebSocket + Token 鉴权
│   └── ui/                     # embed.FS 挂载编译后的前端产物
├── web/                        # React 19 + Vite + Tailwind v4 + xterm.js
└── scripts/build-win.ps1       # 一键构建绿色单文件 dist/Forktail.exe
```

**一键构建 Windows 绿色版**：
1. `cd web && pnpm build` -> 输出纯离线静态产物到 `internal/ui/dist/`
2. `$env:CGO_ENABLED="0"; $env:GOOS="windows"; $env:GOARCH="amd64"`
3. `go build -trimpath -ldflags="-s -w" -o dist/Forktail.exe ./cmd/forktail`

产出 `dist/Forktail.exe`，直接复制到内网 Windows 10/11 任意目录双击即可运行。

---

## 7. 实施路线（v0.1 里程碑）

1. **M1 — 底座打通**：Go 工程骨架 + 便携 `./data/` 初始化 + SQLite + Git Worktree 增删查与 Diff 接口。
2. **M2 — 终端与多 CLI**：Windows ConPTY + Job Object 进程树管理 + WebSocket 双向流与断线回放 + 5 个 CLI Adapter（含 Trae 2.0 自定义参数/环境变量）。
3. **M3 — 极简美观前端**：React + Tailwind v4 + xterm.js 三栏界面、`Ctrl+K` 面板、设置弹窗（自定义 CLI 路径与代理）、深/浅主题。
4. **M4 — 单文件绿色打包与实测**：`embed.FS` 合包 -> 产出 `Forktail.exe` -> 在无网络环境下实测 Worktree 创建、多 CLI 并发运行、关闭清理与便携迁移。
