# internal/capabilities/workbench/assistant/
> L2 | Parent: ../../../../AGENTS.md

个人助手只依赖共享合同和领域状态。App 核验会话后提供问答和时间。

assistant.go: 提供默认定义。按能力把近期问答和本地日期投影成有界前情。
assistant_test.go: 固定时钟与中文长文本验证能力组合、顺序和字节上限。

[PROTOCOL]: Update this header on change, then check AGENTS.md
