# MArc

> **MArc** 取自 **Multi-agent + Arc**：多个 Agent 沿着需求、规划、实现、审查到交付的完整路径协作。现有数据已迁移至 `D:\MArc`；程序仍兼容旧版 `cove-home.json` 与 `COVE_*` 环境配置。

> 轻量化本地多 Agent CLI 与 Git Worktree 协同工作台（Windows 纯绿色免安装版）  
> Lightweight local multi-Agent CLI & Git Worktree orchestration workbench for Windows — portable, zero-install, zero-registry.

MArc 将本机已安装的 AI 编程 CLI（**Claude Code**、**CodeBuddy**、**Codex CLI**、**Gemini CLI**、**Trae 2.0 CLI**、**OpenCode 2** 及自定义 Anthropic 兼容网关）统一到一个现代化的本地工作台中，采用 **主控（Lead）+ 隔离 Git Worktree 子 Worker** 的异步多 Agent 编排架构，让多个 AI Agent 并行开发、审查与文档沉淀，互不冲突且绝不污染主分支。

---

## 核心特性

- **主控 + 隔离 Git Worktree 异步编排**
  - 主控（Lead）运行在独立协调目录并物理隔离代码编辑工具，专注任务拆解、并行派发与阶段验收；
  - 每个子 Worker 拥有独立的 Git Worktree 与分支，互不覆盖工作区，完成后自动通过 `[worker_done]` 唤醒主控汇总验收；
  - 支持 2 种 Worker 模型分派策略：**跟随主控（完整继承引擎、模型、上下文窗口、推理强度与权限）**、**独立指定 Worker 全参数**。
- **实时流式输出与上下文管理**
  - 启用原生增量流式解析与内存实时快照，切换子 Worker 即刻看到正在生成的内容与工具步骤；
  - 上下文窗口大小联动 CLI `--autocompact`，提供上下文占用预警与**一键压缩上下文**（自动沉淀 `MEMORY.md` 交接记忆并重置底层会话）。
- **内置模块化 Skills 与主流 Agent 提示词体系**
  - 遵循 **Open AgentSkills (`SKILL.md`)** 渐进式按需加载规范，内置 10 个覆盖排错、代码审查、架构 RFC、文档沉淀、前端工艺、安全审计与任务编排的 Skills，支持可视化分类管理与自定义扩展；
  - 内置主流 Agent 工具（Claude Code / Google Antigravity / 智谱 GLM）工程提示词模式参考库。
- **高效代码审查与文档预览**
  - 内置 IDE 风格 Git Diff 审查弹窗，完整支持中文路径显示，支持**未提交改动**与**分支已提交 vs 基准分支**对比切换；
  - 支持在主控与子 Worker 对话中一键预览跨 Worktree、子目录及已提交分支中的 Markdown 文档与源码文件；
  - 统一中文回复与派发策略（可配置 `简体中文 / 跟随用户输入 / English`），避免中英混杂。
- **纯绿色免安装（Windows 桌面版）**
  - 单文件 Go（`CGO_ENABLED=0`）内嵌离线前端资源与 SQLite，**零安装、零注册表、零 AppData、零系统服务**；
  - 首次启动可自定义统一数据目录（默认 `D:\MArc`），所有配置、数据库、Worktree、日志、Skills 与桌面窗口缓存均集中存放。

---

## Windows 绿色便携桌面版（`dist/v0.8.0/`）

发行脚本构建 `MArc.exe`：双击即可打开独立桌面窗口，并在系统托盘提供快速打开、访问数据目录与退出操作。

---

## 快速开始

### 前置依赖
- Windows 10 / 11（64 位）
- 已安装 `git`
- 本机已安装至少一个受支持的 AI 编程 CLI（例如 `claude`、`codebuddy`、`codex`、`gemini`、`trae-cli`、`opencode` 等）

### 直接运行发行包
1. 进入 `dist/v0.8.0/` 目录，双击运行 `MArc.exe`；
2. 首次启动在引导弹窗中确认统一存储目录（默认 `D:\MArc`）；
3. 添加本地 Git 仓库，即可开始通过主控或独立 Worktree 协同开发。

---

## 本地开发与构建

### 环境要求
- Go `1.24+`（当前使用 `1.27.5`）
- Node.js `20+` 与 `pnpm`

### 运行测试
```powershell
# 后端单元测试
go test ./cmd/... ./internal/...

# 前端类型检查
pnpm --dir web exec tsc --noEmit
```

### 一键构建 Windows 桌面发行包
```powershell
powershell -ExecutionPolicy Bypass -File .\scripts\build-win.ps1 -Version 0.8.0
```
构建产物将输出至 `dist/v0.8.0/`。

---

## 技术栈

- **Backend**: Go (`net/http`, `modernc.org/sqlite`, `coder/websocket`, Windows ConPTY & Job Object, 纯 Go Win32 Tray)
- **Frontend**: React 19 + TypeScript + Vite + Tailwind CSS v4
- **Architecture**: 单二进制离线内嵌 (`embed.FS`) + 本地随机 Token 鉴权（仅绑定 `127.0.0.1`）

更多架构设计细节请参阅 [docs/DESIGN.md](docs/DESIGN.md)。
