# internal/capabilities/task/
> L2 | Parent: ../../../AGENTS.md

Task 定义跨会话生命周期和分配身份。应用层连接独立的持久化和 Journal。

AGENTS.md: Task 的模块地图。
task.go: 区分普通与带来源任务的持久化版本，冻结可选 Issue 创建来源、目标、验收标准及完成证据。校验生命周期迁移。 新独立 schema3 只允许专属准备转换，不改变普通1或 Issue2。
workflow.go: 保存唯一实例的准备、请求上限和确认事实。有限额的周期另存系列 ID 与槽序号，不公开领取键。首次目标挂接可带原清单摘要；新批第一项专属挂接与完成迁移，普通 CAS 不改变批绑定，创建和验收锚点均由应用层核验。
workflow_batch_second_v2.go: 原批第二项 Version2 不可变来源坐标及专属 rev2 准备、rev3 挂接、rev4 完成形状和 CAS；原准备校验、定义修订与固定 8192 字节制品边界、旧第一项字节不变；域层不认证来源、Created 或验收证据，普通迁移拒绝该模式。
workflow_decision_delivery_v1.go: 专属明确准备普通 schema1→3、随后只允许唯一挂接；原 Goal、Provider 审阅、原计划与 state scope 不可变，旧客户端不理解3必须拒读，不支持普通进度、状态/验收迁移。
workflow_decision_delivery_v2.go: 独立 schema1→4 准备及原 Created 后的一次专属挂接，旧 schema3 保持只到 Ask；新目标、计划、额度6、来源及状态锚不可变，待人工验收不改变 Task 状态。
workflow_decision_delivery_acceptance_v1.go: 明确用户接受和专属完成仅合并为 schema4→5 的一次 Task CAS；内联接受凭据绑定原 Task3、Goal、工作流29及独立报告坐标，清空剩余项，不改原绑定、工作流或父目标。
sqlite/: 以版本比较持久化任务事实，原子提交分配。
workflow_decision_delivery_bounded_v3.go: 专属 Task schema6 准备1→2 与挂接2→3，原 Goal、计划、Grant 物理身份及时间坐标冻结；无普通完成、迁移、验收或记忆授权。
workflow_decision_delivery_bounded_acceptance_v3.go: 专属 Task schema7、明确人工接受 v2 凭据与一次3→4完成 CAS；还原原 Task3 只作语义核验，不允许通用完成、授权或 Goal 推进。

[PROTOCOL]: Update this header on change, then check AGENTS.md
