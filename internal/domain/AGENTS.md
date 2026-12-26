# internal/domain/
> L2 | Parent: ../../AGENTS.md

纯领域事件与投影。依赖标准库。持久事实来自外层 Journal。

AGENTS.md: 领域成员与依赖边界。
build_identity_test.go: 验证构建身份和摘要兼容。
context_merge.go: 核对并投影选段来源、提交及唯一消费。
event.go: 定义事件载荷、预算维度、版本、哈希链与校验。受限工作流 Agent 的 `run_created` 必须有正整数 `workflow_max_model_requests` 和任务引用，旧读者拒绝回放。
event_test.go: 验证事件 schema 与哈希重放。
ids.go: 生成独立的时间与随机标识。
metrics.go: 从已提交事件汇总运行用量。
metrics_test.go: 验证运行用量投影。
project_instructions_test.go: 验证规约制品引用兼容。
queue.go: 投影独立队列的待办、认领与取消。
review_regression_test.go: 固定历史事件回放回归。
session_fork_test.go: 验证跨会话分支锚点。
state.go: 按事件推进 Run、轮次、审批和操作投影。
state_test.go: 验证合法及非法状态迁移。

context_compaction.go: 手动压缩请求与无收益回执的领域边界。
context_range.go: 从双锚点解析同一日志的连续轮次边界。

context_pin.go: 校验同一运行的文字 Pin 与撤销事件；正文仅用制品引用表示。
bounded_approval_v1.go: 新专属媒体的有界审批事实与两种固定操作参数、来源和到期坐标。只验证声明和原 Ask，旧交互审批事件不变。
event.go / state.go: 新 `approval_granted_bounded_v1` 独立载荷和严格回放时序；普通历史不得解释为有界批准，原审批字节兼容。

[PROTOCOL]: Update this header on change, then check AGENTS.md
