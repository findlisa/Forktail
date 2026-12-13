# Forktail

Forktail 是 Windows 上的本地多 Agent 编程工作台。它把已安装的 AI 编程 CLI 放在同一个界面中，通过主控 Agent 和独立 Git Worktree，让多个任务并行推进、查看结果并审查代码变更。

![Forktail 0.9 新建任务界面](docs/images/forktail-0.9-new-task.png)

## 功能

- 为 Worker 创建独立 Worktree，隔离各任务的代码改动。
- 在一个窗口里管理项目、会话、模型和运行状态。
- 查看 Git Diff、预览文件，并从工作区打开本地编辑器。
- 使用本地数据目录保存设置、会话和日志。

## 工作方式

![从本地项目到任务规划、并行执行和 Diff 审查的流程图](docs/images/workflow.svg)

## 下载与使用

从 [GitHub Releases 下载 Forktail.exe](https://github.com/findlisa/Forktail/releases/download/v0.9.0/Forktail.exe)，双击运行。Forktail 是免安装的 Windows 10/11 64 位桌面程序。首次启动时选择数据目录，然后添加本地项目。

运行前请安装 Git 和至少一个 AI 编程 CLI，例如 Claude Code、Codex CLI、Gemini CLI 或 OpenCode。

## 版本

当前版本为 **0.9.0**。

仓库分支只放产品介绍与图片；Windows 可执行文件作为 Release 附件提供。源码不在此仓库发布。
