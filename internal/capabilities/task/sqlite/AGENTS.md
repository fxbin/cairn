# internal/capabilities/task/sqlite/
> L2 | Parent: ../AGENTS.md

SQLite 持久化任务与分配。读事务返回同一版本的快照和分配历史。

AGENTS.md: Task SQLite 的模块地图。
store.go: 冷查时拒绝 WAL 模式和边车，管理版本化 schema、校验不可变 Issue 创建来源并事务性阻止旧写入方降级带来源的任务、版本比较事务和主键分页。分配只追加，可按 Run 定位任务。第二项批准备、挂接、完成仅允许各自专属原修订 CAS，锁内核零分配并保持原绑定与来源，普通 Create/Commit 不接受或改写该绑定。 决策交付 schema1→3 仅专属准备 CAS，随后专属挂接 CAS 且零分配，禁止普通 Create/Commit 或降级。 决策交付 through-review schema4 仅专属准备与挂接 CAS，事务中核零分配，禁止普通 Create/Commit、降级及完成。
workflow_decision_delivery_v1_test.go: 全新临时 SQLite 专属准备及挂接声明、旧普通 CAS 和新信封降级/删除拒绝。

[PROTOCOL]: Update this header on change, then check AGENTS.md
