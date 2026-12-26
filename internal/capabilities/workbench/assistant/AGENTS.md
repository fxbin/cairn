# internal/capabilities/workbench/assistant/
> L2 | Parent: ../../../../AGENTS.md

个人助手只依赖共享合同和领域状态。App 核验会话后提供问答和时间。

roles.go: 声明工作接续与探索角色。普通探索问答排除履历记忆。
discovery.go: 限制五类材料，校验提案、审查与来源引用。两个角色都无工具。
assistant.go: 提供默认定义。按能力把近期问答和本地日期投影成有界前情。
assistant_test.go: 固定时钟与中文长文本验证能力组合、顺序和字节上限。

[PROTOCOL]: Update this header on change, then check AGENTS.md
