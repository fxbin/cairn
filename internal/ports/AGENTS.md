# internal/ports/

> L2 | Parent: ../../AGENTS.md

Core 通过窄端口调用适配器。Runtime 读取当前工具调用的约束。

AGENTS.md: 模块职责与成员入口。
errors.go: 定义跨 Core 与适配器的稳定错误。
heartbeat.go: 描述 Provider 探测与重试事实。
journal.go: 定义事件追加、恢复读取及完整性核验。合并使用窄查询。
model_attempt.go: 在请求上下文传递已提交的尝试编号和本次剩余输出上限。
provider.go: 定义模型流、工具规格与调用参数。
session_identity.go: 将会话身份转换为 Provider 请求元数据。
session_identity_test.go: 验证身份元数据与空值语义。
tool_context.go: 单次派发传递固定验证标记。宿主进程建立后按 Journal 启动锚点登记观测。
workspace_backend.go: 定义工作区后端、版本与受控执行端口。
workspace_observation.go: EnvironmentObserver 提供宿主摘要。文件宿主沿用 WorkspaceObserver 完整验证视图。
bounded_approval_v1.go: 专属待批事实与短门内同步单次提交的窄端口；不替代普通 Approval、不单独授予执行权。

[PROTOCOL]: Update this header on change, then check AGENTS.md
