---
id: security-audit
name: 安全与合规代码审计
source: claude-code
category: security
roles: worker
description: 检查新增代码与配置中的安全风险（命令注入、路径穿越、鉴权绕过、密钥泄露、跨站请求），给出最小修复方案。
---

# 安全与合规代码审计（Security Audit）

## 核查清单
1. **命令执行安全**：禁止把用户输入直接拼接到 `sh -c` / `cmd /c` / `powershell -Command`；优先使用参数数组传参。
2. **文件与路径安全**：任何来自请求的文件路径必须做规范化、`filepath.Rel` 边界校验及符号链接逃逸检查。
3. **鉴权与来源校验**：本地服务严格绑定 `127.0.0.1`，敏感接口校验 Token/Cookie 与 `Origin`，防跨站劫持。
4. **密钥与日志脱敏**：严禁把 API Key / Token / 密码写入代码仓库、报错返回或前端明文日志。
5. **合规运行**：绿色便携软件仅使用标准用户态机制，不包含任何绕过终端安全审计或隐藏进程的行为。
