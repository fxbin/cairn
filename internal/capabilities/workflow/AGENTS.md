# internal/capabilities/workflow/
> L2 | Parent: ../../../AGENTS.md

显式工作流能力。模板修订和事件链独立于 Agent Run。
App 仅通过显式命令连接运行；Scheduler 尚未接线。

## 成员

AGENTS.md: 模块职责地图与成员入口。
projected_plan.go: 可选投影基线制品只保存可见范围与受保护元数据摘要，不授予执行。
definition.go: 冻结线性节点、验收合同、制品依赖、可选任务来源摘要、请求限额与返工区间。
definition_test.go: 回归验收合同快照、审查边界和版本化回放。
events.go: 冻结事件编码、哈希链与顺序投影。独立于运行 Journal。
control.go: 重放暂停、继续及冻结策略容许的重试。尝试或整任务请求额度耗尽、放弃对账后禁止重派。
instance.go: 版本化尝试、运行锚点及原子人工门。检查审查节点顺序。
events_test.go: 顺序执行、未决对账、非法事件与链损坏回归。
schedule.go: 内存调度合同与触发记录；Preview 与 Tick 共用判定，预览不预留并发槽、不写记录。无运行接线，不执行宿主 cron。
schedule_registration.go: 定时规则和已审阅任务锚点的草案合同。没有启用状态，不授予执行权限。
schedule_recurring.go: 有限周期合同和精确槽位键；纯观察、不授权或执行。
builder_agent_wave.go: 已冻结 Agent 依赖和节点状态的只读就绪波次，分开 Worker 与人工门，直接前序阻塞附同一快照持久化状态，不派发。
builder_draft.go: 有界动态工作流依赖图提议，只读、不作为可执行定义。
builder_data_plan.go: 共享有界绑定解码，拒绝非约定成员名与重复成员；冻结依赖图只运算明确数据，复用同一只读有界文本拼接，不触及外部资源。
builder_data_construct.go: 将显式逐根文本构造成普通固定运算绑定，仅编译、无执行或审阅凭据。
builder_data_waves.go: 按冻结拓扑波次以独立节点输入运行固定文本运算，最多六路，不改变现有 Agent 执行。
schedule_test.go: 触发、错过策略、运行缺失、并发与所有者回归。
step.go: 步骤状态机与恢复位置。不确定副作用先对账。
step_test.go: 步骤迁移、取消、恢复与重复身份回归。
storage/: 能力内的持久化叶子入口。

[PROTOCOL]: Update this header on change, then check AGENTS.md

builder_model_data.go: 单一模型汇总节点的有界数据端口；不提供模型来源、工作区或工具权限。

builder_structured_result.go: 固定摘要 schema 的规范编码与边界验证，不执行模型或解释字段为动作。
