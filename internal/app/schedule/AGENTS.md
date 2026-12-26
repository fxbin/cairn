# internal/app/schedule/
> L2 | Parent: ../AGENTS.md

接收显式时刻。演练、确认写入前和历史冷读共享时间约束。该包不持有存储或派发端口。

## 成员

authorization.go: 一次性调度授权的审阅内容与稳定摘要，不发放授权。
authorization_test.go: 约束过期边界、重算一致性与预览权限。
simulation.go: 不落盘、不授予权限的工作流调度判断。

[PROTOCOL]: Update this header on change, then check AGENTS.md
