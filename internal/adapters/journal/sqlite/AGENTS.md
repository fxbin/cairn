# internal/adapters/journal/sqlite/
> L2 | Parent: ../../../../AGENTS.md

SQLite 追加式 Journal 持久化。并发追加保持 CAS 和哈希链。
取消读取不构成内容损坏。只读入口不创建或迁移数据。

## 成员

AGENTS.md: Journal 职责地图与成员入口。
journal.go: Journal 实现受事务约束的追加与读取。行解码先保留已观察取消。合并查询只读取目标 Run 匹配的事件。
recovery_fence_observation.go: 同一快照复核原进程启动与已有围栏记录，不创建数据、不作执行结论。
read_snapshot.go: 在调用方上下文内固定一组只读日志查询的一致视图。
recovery_fence.go: 原 Run Journal 内按明确人工证据核对一次恢复代次；默认不建表，未接到执行、对账或自动接管。
journal_open_dsn_test.go: 验证数据库路径含空格时的原样编码。
journal_test.go: 验证持久化重放、序号冲突及取消查询。
readonly_open_test.go: 验证只读连接锁等待和取消，不创建数据库。
scan_cancellation_test.go: 真实行与观察取消窗口回归。损坏内容仍拒绝。

[PROTOCOL]: Update this header on change, then check AGENTS.md
