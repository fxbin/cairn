# internal/capabilities/personal/
> L2 | Parent: ../../../AGENTS.md

个人资料来自用户明确录入。与编码运行的证据记忆隔离。

brief.go: 汇总来源覆盖、优先处理建议和冲突。观察时钟不进入变化摘要。
mandate.go: 约束检查期限、次数、修订和撤销。不会启动运行。
continuity_test.go: 固定时钟演练跨日冲突、七天检查和额度耗尽。
records.go: 校验资料，按工作台优先级、有效期与本地日期投影。
records_test.go: 验证到期、跨日、撤回和只读授权。
tools.go: 仅向模型暴露授权的本轮只读快照。

[PROTOCOL]: Update this header on change, then check AGENTS.md
