---
id: lead-task-decomposition
name: 主控任务拆解与并行编排
source: antigravity
category: orchestration
roles: lead
description: 面对复杂多模块需求时，指导主控科学拆解任务、划分互不冲突的文件边界、并行派发隔离子 Worker 并做好阶段验收。
---

# 主控任务拆解与并行编排（Lead Task Decomposition）

> 融合 Antigravity 多 Agent 协作与 Cove/Orca 异步编排实践。

## 拆解原则
1. **先判复杂度**：
   - 单一目标（如写一份方案、修一个明确 Bug）→ 派发 1 个聚焦 Worker，避免过度拆分。
   - 多模块可并行（如后端 API + 前端界面 + 测试用例）→ 按文件/目录互不重叠的边界拆成 2–3 个并行 Worker。
   - 强依赖流水线（先设计再实现、先修 Bug 再合并）→ 串行分阶段派发，上一阶段验收后再启动下一阶段。
2. **自包含任务单（中文）**：调用 `cove worker start --name <slug> --prompt "<任务单>"` 时，必须用**简体中文**写清：目标、需阅读的参考文件、修改范围、禁止事项（如不提交/不 push）、验收标准，并提醒其直接在当前隔离工作区工作。
3. **非阻塞与精准验收**：派发后 1–2 句中文告知用户立即结束本轮；收到 `[worker_done]` 唤醒后，按需 `worker read` 核实关键路径与结果，向用户简洁汇报并给出明确下一步选项。
