# internal/capabilities/workflow/
> L2 | Parent: ../../../AGENTS.md

显式工作流能力。模板修订和事件链独立于 Agent Run。
App 仅通过显式命令连接运行；Scheduler 尚未接线。

## 成员

AGENTS.md: 模块职责地图与成员入口。
projected_plan.go: 可选投影基线制品只保存可见范围与受保护元数据摘要，不授予执行。
project_verification_pair.go: 两条独立离线命令的任务/投影/本机身份和有界文件证据冻结合同；原 Issue 与显式本地普通任务按模式分隔，严格规范摘要，不授予执行或验收。
project_verification_pair_test.go: 纯声明规范编码、原模式字节/摘要保持、本地模式分隔与无效范围/参数负例。
definition.go: 冻结线性节点、验收合同、制品依赖、可选任务来源摘要、请求限额与返工区间。
task_parallel_plan_v2.go: 独立 schema2 六阶段计划，固定双只读研究及唯一写入节点，严格核验冻结预算与依赖；不执行。
task_parallel_identity_v2.go: 从精确审阅摘要、定义制品、配置指纹与总限额派生独立 V2 实例身份；不授权。
definition_test.go: 回归验收合同快照、审查边界和版本化回放。
events.go: 冻结事件编码、哈希链与顺序投影。独立于运行 Journal。
control.go: 重放暂停、继续及冻结策略容许的重试。尝试或整任务请求额度耗尽、放弃对账后禁止重派。
instance.go: 版本化尝试、运行锚点及原子人工门。检查审查节点顺序。
events_test.go: 顺序执行、未决对账、非法事件与链损坏回归。
schedule.go: 内存调度合同与触发记录；Preview 与 Tick 共用判定，预览不预留并发槽、不写记录。无运行接线，不执行宿主 cron。
schedule_registration.go: 定时规则和已审阅任务锚点的草案合同。没有启用状态，不授予执行权限。
schedule_recurring.go: 有限周期合同和精确槽位键；纯观察、不授权或执行。
task_parallel_batch_identity_v1.go: 原第一项批计划制品、目标指纹、配置和额度派生专属实例身份；不授予执行。
task_parallel_batch_v1.go: 第一项批计划原制品、schema3独立事件与精确模式/目标/合成额度/空前序声明；复用节点状态核，不授予执行。
task_parallel_batch_second_source_v2.go: 第二项独立身份、原 B1 来源/材料规范字节、原批次/目标/预算/单一 research-a 坐标与专属原定义制品统一校验；准备/入场/重放共用纯声明门，不证明实际来源或授权。
task_parallel_batch_second_v2.go: schema4 独立重放，第二项原子双根领取、首波专属来源、单次自身结算/人门；原 A 已知覆盖证据不充 B 自身产出；不读实际状态或派发，不拓宽旧解码器。
task_parallel_v2.go: 版本化 Task/Goal/Host 归属声明、原子领取、Run 创建/收束及人工门的严格纯领域重放；不授予实际运行权限。
task_parallel_validation.go: schema2/3/4 共用纯摘要、Run 锚点及有界输出引用形状核验；不认证正文或授权。
task_parallel_decision_delivery_v1.go: 独立 schema5 声明重放，双根原子领取/绑定与各一次实际派发前锚、根事实、Q/D1/D2 同链、唯一 Writer 领取/派发至 pending Ask；复用节点纯核，不支持尾部、验收或任何实际执行权。 新 Created 独立固定实际完整 launch review 指纹并纳入 ExecutionDigest。
task_parallel_decision_delivery_v1_test.go: 15事件合成纯声明前缀、来源/选择/原派发/尾部否定及旧解码拒绝。
task_parallel_decision_delivery_v2.go: 新 schema6 固定29阶段双根、决策、Writer 独立审批声明与原结算、Program 独立审批声明与真实程序证据、Reviewer 全读与两次请求；逐次派发、独立来源与原锚核验，停待人工验收，不授予实际权限。
bounded_workflow_operation_grant_v1.go: 独立限时固定双槽声明及消费/撤销哈希链；绑定准确来源、原 Ask 与前置结算，不提供认证、Core 批准、执行或重放授权。
builder_agent_wave.go: 已冻结 Agent 依赖和节点状态的只读就绪波次，分开 Worker 与人工门，直接前序阻塞附同一快照持久化状态，不派发。
builder_draft.go: 有界动态工作流依赖图提议，只读、不作为可执行定义。
builder_data_plan.go: 共享有界绑定解码，拒绝非约定成员名与重复成员；冻结依赖图只运算明确数据，复用同一只读有界文本拼接，不触及外部资源。
builder_data_construct.go: 将显式逐根文本构造成普通固定运算绑定，仅编译、无执行或审阅凭据。
builder_data_waves.go: 按冻结拓扑波次以独立节点输入运行固定文本运算，最多六路，不改变现有 Agent 执行。
schedule_test.go: 触发、错过策略、运行缺失、并发与所有者回归。
step.go: 步骤状态机与恢复位置。不确定副作用先对账。
step_test.go: 步骤迁移、取消、恢复与重复身份回归。
storage/: 能力内的持久化叶子入口。
task_parallel_decision_delivery_bounded_v3.go: 新 schema7 独立29阶段声明，固定原始身份与准备修订，绑定唯一 Host、Task2、GrantPin、实际 Ask 和消费坐标；不复用旧交互批准，只到待人工验收。
bounded_workflow_operation_grant_v2.go: 独立固定双槽签发/消费/撤销声明链，限时绑定准备任务、计划、范围、宿主与物理存储；声明本身不认证本机用户或授予实际效果。

[PROTOCOL]: Update this header on change, then check AGENTS.md

builder_model_data.go: 单一模型汇总节点的有界数据端口；不提供模型来源、工作区或工具权限。

builder_structured_result.go: 固定摘要 schema 的规范编码与边界验证，不执行模型或解释字段为动作。
worker_decision_handoff_v1.go: 独立只读来源锚、规范问题/非授权提案/追加替代三事实链；不接旧并行事件、不认证实际 Run、不消费或授权。
worker_decision_handoff_v1_test.go: 合成纯领域三事实、原 D1 保留、跨 epoch 与错摘要拒绝，不证明实际运行。
