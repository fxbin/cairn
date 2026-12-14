# test/e2e/
> L2 | Parent: ../../AGENTS.md

按 e2e 标签执行实际运行链。响应使用本地夹具。

AGENTS.md: 端到端验证入口与成员地图。
e2e_test.go: 验证工具、审批、修复与不确定副作用对账。
signal_test.go: 验证独立 CLI 进程收到信号时的持久收尾。
task_autonomy_test.go: 验证编码任务跨进程审批、返工和逐项验收。真机终止 CLI 宿主后观察运行及工作流转入对账。
task_context_test.go: 验证进程丢失后、对账前的任务上下文明确列出未了结的副作用并标记待对账。
task_delivery_test.go: 复用跨进程任务与本地模型夹具，核验已审任务的精确候选、索引漂移与已验证内容变更。
task_handoff_test.go: 验证显式开启任务交接后，返工 Worker 的模型请求带上交接摘要，修复、审查与验收照常完成。

[PROTOCOL]: Update this header on change, then check AGENTS.md
