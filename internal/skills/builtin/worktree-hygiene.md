---
id: worktree-hygiene
name: Git Worktree 隔离规范
description: 禁止污染主分支，保持干净提交与可审查 Diff
source: cove
category: engineering
roles: [worker]
---

# Git Worktree 隔离规范

## 适用场景
子 Worker 在独立 Git Worktree 中执行代码开发、重构或构建任务时必须遵守。

## 核心约束
1. **严禁嵌套建树**：当前工作目录已是隔离 Worktree，禁止再次运行 `git worktree add` 或切回主仓库目录修改文件。
2. **禁止破坏性 Git 操作**：除非用户明确要求，禁止执行 `git reset --hard`、`git push --force` 或跨分支强改历史。
3. **保持最小可审查 Diff**：不提交临时日志、编译产物、未使用的依赖或无关格式化噪音。
4. **交付前自检**：执行 `git status` 与 `git diff --stat`，确认所有改动文件均与当前任务直接相关。
