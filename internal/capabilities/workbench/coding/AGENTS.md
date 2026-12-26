# internal/capabilities/workbench/coding/
> L2 | Parent: ../../../../AGENTS.md

仅提供编码产品的装配约定。App 注入角色和标准检查，工作台不创建模型或执行命令。

## 成员

coding.go: 编码工作台身份与四个标准检查 ID。
prompt.go: 保留显式角色，空白时使用原编码任务指引。
prompt_test.go: 约束确定性补丁、读取偏移与验证指引。
checkpoint.go: 提供编码摘要前缀和决策提醒。读取必须有成功回执，补丁提议终止提醒。

[PROTOCOL]: Update this header on change, then check AGENTS.md
