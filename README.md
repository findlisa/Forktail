# Forktail 0.9

**Windows 本地多 Agent 编程工作台。** Forktail 将本机已安装的 AI 编程 CLI 放在一个窗口里，由 Lead 拆解与验收任务，Worker 在独立 Git Worktree 中并行执行。

![Forktail 0.9 主控工作区：项目、会话、模型、运行过程与输入框](docs/images/forktail-0.9-workspace.png)

## Forktail 能带来什么

- **并行开发不抢工作区**：每个 Worker 使用独立 Git Worktree 和分支，多个任务可以同时推进，改动互不覆盖。Worker 完成后会通知 Lead 汇总与验收。
- **主控负责协调，任务有明确归属**：Lead 在独立协调目录中拆解任务、派发 Worker、跟进结果；Worker 可以继承主控的引擎、模型与权限，也可以单独配置。
- **多种 CLI 在同一处使用**：在项目、会话和模型之间切换，无需为不同工具各开一套工作界面。支持自定义 CLI 配置和 Anthropic 兼容网关。
- **看得见过程，也看得见改动**：实时查看回复和工具步骤；Git Diff 可查看未提交改动，也可比较 Worker 分支与基准分支。对话中的 Markdown 和代码文件可直接预览。
- **长任务更容易接续**：提供上下文占用提示和一键压缩；压缩时可沉淀 `MEMORY.md` 交接记忆。内置 Skills 可按需加载，也支持自定义扩展。
- **绿色便携，数据自己掌握**：单个 EXE 免安装；配置、会话数据库、Worktree、日志、Skills、附件及桌面缓存集中放在所选目录，方便备份与迁移。

![Forktail 的 Lead、Worker 与 Git Worktree 协作流程示意](docs/images/workflow.svg)

## 支持的 CLI

Forktail 内置以下适配器，启动对应工具前请先在本机安装并完成该工具自己的登录或密钥配置。

| AI 编程 CLI | 默认命令 |
| --- | --- |
| Claude Code | `claude` |
| Codex CLI | `codex` |
| Gemini CLI | `gemini` |
| CodeBuddy Code | `codebuddy` |
| OpenCode 2 | `opencode` |
| Trae 2.0 CLI | `trae-cli` |

此外内置 PowerShell 终端（`pwsh.exe`），可添加自定义 CLI，并通过配置文件与环境变量接入 Anthropic 兼容模型网关。模型列表由各 CLI 在运行时发现，也可自行指定模型。

## 下载与运行

1. 从 [v0.9.0 Release 下载 Forktail.exe](https://github.com/findlisa/Forktail/releases/download/v0.9.0/Forktail.exe)。
2. 在 Windows 10/11 64 位系统上双击运行。请先安装 Git 和至少一个上表中的 AI 编程 CLI。
3. 首次启动选择统一数据目录（默认 `D:\Forktail`），添加本地 Git 仓库即可开始。

Forktail 自身不需要安装程序，不写注册表或 AppData，也不安装系统服务；桌面资源离线内嵌，服务只监听本机 `127.0.0.1`。运行期间可通过系统托盘重新打开窗口、访问数据目录或退出。

## 发布方式

本仓库包含 Forktail 源码、产品介绍与图片，Windows 可执行文件放在 [Releases](https://github.com/findlisa/Forktail/releases)。

## 本地开发与构建

需要 Go `1.27.5+`（与 `go.mod` 保持一致）、Node.js `20+` 和 `pnpm`。Windows 桌面版请在 Windows 10/11 64 位环境构建。

```powershell
git clone https://github.com/findlisa/Forktail.git
cd Forktail
pnpm --dir web install --frozen-lockfile

# 后端单元测试
go test ./cmd/... ./internal/...

# 前端类型检查
pnpm --dir web exec tsc --noEmit

# 构建 Windows 绿色便携桌面版
powershell -ExecutionPolicy Bypass -File .\scripts\build-win.ps1 -Version 0.9.0
```

构建脚本先打包 React 前端，再将离线资源内嵌到 Go 可执行文件中，产物输出至 `dist/v0.9.0/Forktail.exe`。

## 源码结构

- `cmd/forktail/`：程序入口、桌面窗口与 Worker CLI。
- `internal/`：CLI 适配、会话、API、Git Worktree、终端、存储与内置 Skills。
- `web/`：React、TypeScript 与 Vite 前端。
- `scripts/`：Windows 构建与图标生成脚本。

更多架构设计细节请参阅 [docs/DESIGN.md](docs/DESIGN.md)。

## 开源协议

Forktail 采用 [MIT 许可证](LICENSE)。
