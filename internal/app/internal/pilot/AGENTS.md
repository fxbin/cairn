# internal/app/internal/pilot/
> L2 | Parent: ../AGENTS.md

只用于显式模型试点。普通请求的发送保护仍由 App 负责。回执在未知结果时拒绝重复领取。

## 成员

receipt.go: 唯一探测领取、结算和冷读。
trace.go: 不含正文和地址的连接阶段、超时和关闭证据。

[PROTOCOL]: Update this header on change, then check AGENTS.md
