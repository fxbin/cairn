# internal/capabilities/workflow/storage/sqlite/
> L2 | Parent: ../../AGENTS.md

SQLite 保存工作流链与定义修订索引。两者分别比较各自链头。调度草案使用独立数据库。
App 显式选择可写或只读打开，并关闭连接。

## 成员

AGENTS.md: 模块职责地图与成员入口。
task_parallel_batch_v1.go: 既有事件表上的第一项独立世代追加、精确链头 CAS、候选重放及冷归属，无迁移、调度或权限接线。
task_parallel_batch_second_v2.go: 同表 schema4 第二项精确四制品原字节候选重放、独立链头 CAS/Readback 与唯一领取归属；不存材料、不证明实际 A 或授权。
task_parallel_decision_delivery_v1_test.go: 新私有临时 SQLite 的精确15事件声明、跨代领取冲突、提交 ACK 丢失独立进程冷读、损坏/弱耐久性拒绝回归；不运行模型、工具或网络。
task_parallel_decision_delivery_v2.go: 同表独立 schema6 全链有界重放及精确 CAS，混合世代 Run/creation 与稳定材料槽唯一，原派发和审批意图持久确认；不执行工具、不批准或恢复。
bounded_workflow_operation_grant_v1.go: 独立私有 SQLite 版本与双槽追加账本，精确链头 CAS、期限与撤销并发守卫；冷读严格核验，未知提交结果不重试，不跨库宣称原子执行或授权。
task_parallel_decision_delivery_v1.go: 同表 schema5 原始独立重放、精确链头/持久派发前声明 CAS、跨世代 Run/creation 与稳定材料接收槽原子排重；FULL 同步提交后仅当前精确冷确认，不执行、不授权、不重派。
task_parallel_v2.go: 既有 workflow.db 新事件世代的完整候选重放、精确链头 CAS、原身份冷读与唯一领取归属；不迁移或派发 Run。 普通预分配仅作否定准入：同一冷读事务先核全部有界保留世代原链规范字节、顺序、哈希及旧 StepStarted 保留冲突；非本链无制品，不宣称完整语义重放。
cold_definition.go: 仅观察已落盘的最新计划索引，不让 SQLite 新建边车。
definition.go: 追加定义修订索引。记录正文摘要，校验预期修订。
schedule_catalog.go: 只读快照分页，复用冻结登记的完整性校验。
schedule_registration.go: 独立 SQLite 草案库；显式新建、幂等重读、不覆盖。
schedule_consent.go: 独立登记库中的单次确认、按任务排重和保留撤销事实。
schedule_dispatch.go: 同一调度库原子领取确切时隙，跨登记按任务去重，冷读不重派。
schedule_continuation.go: 独立库保存首步后确认回执，冷读不建库、保留撤销且不覆盖；少量精确回执可在同一 SQL 读取快照核对。
schedule_continuation_pair_reservations.go: 双验证专属库在同一只读 SQLite 事务核全部历史回执；撤销、未知 schema、损坏及超出2048条完整容量均拒绝且不丢记录。
schedule_continuation_pair_reservations_test.go: 独立临时 SQLite 回归容量不截断、撤销、损坏行与未知 schema 的只读拒绝。
schedule_start.go: 在同一调度库对首个执行尝试唯一保留，不生成运行。
worker_decision_handoff_v1.go: 独立私库版本与规范来源、完整有界事件链 CAS、独立提交冷确认；不消费、不派发、不迁移旧库。
worker_decision_handoff_v1_test.go: 独立临时 SQLite 精确链、并发冲突、坏库/边车保护与真实提交 ACK 丢失后的冷进程拒重放回归。
store.go: 单连接 SQLite、迁移校验、CAS 追加、实例列表、Run 归属查找与完整性检查。已观察取消先于解码，不代表内容损坏。
scan_cancellation_test.go: 真实查询和已观察取消窗口回归。字段损坏仍拒绝。
store_test.go: 持久化、只读不建库、链头冲突与损坏拒绝回归。
task_parallel_decision_delivery_bounded_v3.go: 同表 schema7 的严格独立链、精确 CAS、实际新审批意图坐标及跨世代领取/Run/creation 排重；旧 codec 不变。
bounded_workflow_operation_grant_v2.go: 私有独立 SQLite 有界双槽及撤销，物理文件身份、精确链头、期限和单次消费；提交未知不重试，不宣称跨库原子执行。

[PROTOCOL]: Update this header on change, then check AGENTS.md
