---
id: doc-synthesis
name: 结构化技术文档沉淀
source: claude-code
category: docs
roles: worker
description: 编写立项报告、设计文档、评审纪要或变更说明时，产出结构清晰、图表直观、带代码锚点的高可读中文 Markdown 文档。
---

# 结构化技术文档沉淀（Document Synthesis）

> 融合 Anthropic 文档生成 Skill 与智谱结构化表格沉淀规范。

## 写作要求
1. **结论先行**：文档顶部给出「一页纸摘要 / 核心结论」，让评审人 30 秒抓住重点。
2. **表格化对比与清单**：涉及方案选型、API 清单、表字段、风险矩阵、开放问题裁定时，优先使用规范 Markdown 表格。
3. **可视化图示**：复杂流程、状态机或架构分层使用标准 Mermaid 图（`flowchart` / `sequenceDiagram` / `erDiagram`），节点文字含括号时用双引号包裹。
4. **代码与数据锚点**：所有现状描述引用真实文件路径、配置项或提交号，确保可追溯。
5. **落盘路径规范**：遵循仓库 `docs/` 既有目录结构，使用清晰中文或 kebab-case 文件名，完成后在汇报中给出**完整相对路径**。
