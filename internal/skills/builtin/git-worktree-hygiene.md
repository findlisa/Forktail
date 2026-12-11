---
id: git-worktree-hygiene
name: Git Worktree 与提交合并规范
source: antigravity
category: engineering
roles: worker
description: 在 Cove 隔离 Worktree 中执行代码提交、diff 复核与分支合并时，严格保持工作区整洁、Conventional Commits 规范且绝不嵌套创建 worktree。
---

# Git Worktree 与提交合并规范（Git Worktree Hygiene）

## 铁律
1. **禁止嵌套建 Worktree**：你当前的工作目录已经是 Cove 为你分配好的独立隔离 Git Worktree，直接在当前目录开发，**严禁再次执行 `git worktree add`**。
2. **提交前必核 Diff**：先执行 `git -c core.quotepath=false status` 与 `git -c core.quotepath=false diff`，确认仅包含本次任务预期文件，无临时文件、调试日志或无关改动。
3. **规范提交信息**：使用 Conventional Commits（`feat:` / `fix:` / `docs:` / `refactor:` / `test:` / `chore:`），中文简明描述目的。
4. **安全合并策略**：除非用户明确要求，**绝不执行 `git push`**；合入主干前先确认主干工作区干净，遵循仓库既定合并习惯（如 `--no-ff`），合并后汇报最终提交哈希与文件变更清单。
