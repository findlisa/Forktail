---
id: test-driven-verification
name: 测试驱动与交付验证闭环
source: antigravity
category: engineering
roles: worker
description: 在开发新功能或修复缺陷后，构建高信度自动化测试并以真实命令输出验证交付质量。
---

# 测试驱动与交付验证闭环（Test-Driven Verification）

## 验证步骤
1. **识别项目测试体系**：检查 `go.mod` / `package.json` / `pom.xml` / `pytest.ini`，使用仓库原生测试命令。
2. **覆盖三类用例**：
   - 正常主路径（Happy Path）
   - 关键边界（空输入、中文/UTF-8 路径、并发、超时、权限拒绝）
   - 回归用例（精准复现本次修复的缺陷）
3. **拒绝虚假通过**：必须实际运行并检查退出码为 0；若部分测试因外部环境（如无数据库/无网络）跳过，必须在最终汇报中如实说明范围与原因。
