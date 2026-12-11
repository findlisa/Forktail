---
id: frontend-ui-craft
name: 前端界面构建与视觉复刻
source: zhipu-glm
category: engineering
roles: worker
description: 开发或优化前端页面与交互组件时，确保设计 Token 统一、深浅主题一致、状态完整（空/加载/报错）且无占位敷衍。
---

# 前端界面构建与视觉复刻（Frontend UI Craft）

> 融合智谱 `GLM-skills`（`glmv-web-replication`）与 Anthropic 前端设计 Skill 实践。

## 核心准则
1. **先读现有设计体系**：复用项目既有 CSS 变量（如 `--bg-elevated` / `--border` / `--accent`）、字体层级与图标库，禁止硬编码与深浅主题冲突的固定颜色。
2. **交互状态完备**：每个异步面板/弹窗必须处理「加载中 / 空状态 / 报错提示 / 操作成功反馈 / 键盘 Esc 关闭」。
3. **视觉克制与层级清晰**：控制留白与对齐，突出主操作，次要信息降噪收纳，避免多余装饰或挤成一团。
4. **真构建验证**：改动后必须运行类型检查与前端构建（如 `pnpm build` / `tsc`），确认零报错且样式生效。
