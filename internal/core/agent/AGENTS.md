# internal/core/agent/
> L2 | Parent: ../../../AGENTS.md

通用单 Agent 执行语义。新宿主通过 NewLoop 注入 Environment。宿主通过 SystemPrompt 注入角色。空白角色使用通用提示。模型、工具和能力只经端口接入。
Journal 是唯一运行事实源。恢复不自动重试未确认操作。

## 成员

AGENTS.md: 模块职责地图与文件成员入口。
artifact_store.go: ArtifactStore 限定内容寻址制品的读写端口。由组合根注入实现。
authorization.go: Authorizer 只判定工具提议。规划补丁和验证命令时要求同一实例提供专用接口。
batch_plan.go: BatchPlan 按只读分类投影工具分组。执行事件仍由 Loop 单写入。
batch_plan_test.go: 回归 BatchPlan 按只读分类投影工具分组。执行事件仍由 Loop 单写入。
context.go: 使用宿主指定或通用的摘要提示。消息构建与多轮压缩共享前缀。
context_selective.go: 按确认的闭合边界压缩前缀，与冷恢复共用尾部重建。
context_pin.go: 在请求边界从活动 Pin 读取有界用户文字；不改变权限、历史或摘要。
context_budget_test.go: 验证实际请求开销、极小预算与持久正文的压缩边界。
context_inventory.go: ExplorationInventory 从成功配对回执提取读取范围。摘要不复制源码。
context_inventory_test.go: 回归 ExplorationInventory 从成功配对回执提取读取范围。摘要不复制源码。
context_journal_test.go: 验证重复压缩的平坦回放和验证失败前的文本保留。
context_provider.go: ContextProvider 在安全点原子冻结文本块。预算与压缩消费同一投影。
context_provider_test.go: 验证上下文顺序、冻结预算与错误短路。
context_tool_evidence.go: CheckpointEvidence 从脱敏回执提取路径和位置。定位信息受容量边界约束。
context_tool_evidence_test.go: 回归 CheckpointEvidence 从脱敏回执提取路径和位置。定位信息受容量边界约束。
hook_contract.go: HookRule 表达受限钩子动作。权限收紧仍由宿主策略执行。
hook_contract_test.go: 回归 HookRule 表达受限钩子动作。权限收紧仍由宿主策略执行。
loop.go: Loop 串行推进模型、工具、预算和 Journal。终态与验证证据分别记录。
loop_async_delegate.go: AsyncChildSet 跟踪进程内子运行信号。父 Loop 在安全点吸收持久化终态。
loop_async_delegate_test.go: 回归 AsyncChildSet 跟踪进程内子运行信号。父 Loop 在安全点吸收持久化终态。
loop_send_budget_test.go: 中断重入不重派，冷启动按已使用输出量限制下次请求。
loop_budget.go: 从持久化事件重建准入次数和用量。受限 Run 在下一次模型调用前检查，已准入响应仍可结算。
loop_budget_recovery_test.go: 验证恢复入口重建用量并拒绝超预算执行。
loop_context_merge.go: 在安全点唯一消费持久化合并，严格核对正文制品。恢复使用同一输入前缀。
loop_checkpoint.go: 按宿主指定的成功工具和停止提议决定是否插入提醒，按事件去重。
loop_checkpoint_runtime_test.go: 通过真实工具验证检查点、路径证据与写入边界。
loop_checkpoint_test.go: 回归 DecisionCheckpoint 在只读探索后补充说明提示。检查点不强制写入。
loop_delegate.go: Delegator 受控启动子运行。回调返回后重载父 Journal 投影。
loop_delegate_test.go: 回归 Delegator 受控启动子运行。回调返回后重载父 Journal 投影。
loop_events.go: EventSink 只广播成功追加的事件。消息重建配对历史提议和回执。
loop_exec_feedback_test.go: 验证失败进程的事件、反馈和摘要一致脱敏。
loop_guard.go: LoopGuard 从事件提取重复失败与进展。命令与只读工具按调用内容去重。内部清理不构成业务进展。
loop_guard_test.go: 回归 LoopGuard 从事件提取重复失败与进展。内部清理不构成业务进展。
loop_model.go: 合并宿主角色和冻结规约。Provider 请求冻结工具规格并收集完整响应。连续性制品与用量独立校验；明确 token/上下文截断且无正文或工具调用时不认作有结果。
loop_parallel.go: ReadonlyGroup 并发执行已授权调用。事件与结果按固定顺序落盘。
loop_parallel_test.go: 回归 ReadonlyGroup 并发执行已授权调用。事件与结果按固定顺序落盘。
loop_patch_feedback_test.go: 验证过期补丁反馈与重新读取后的唯一写入。
loop_resume.go: Resume 重放历史并恢复审批。悬挂副作用先对账，只读中断补写结果。应用装配时，未结算模型尝试终止为未知，不自动重发。
loop_resume_cancel.go: CancellationRepair 补齐取消请求和终态。恢复不猜测副作用结果。
loop_resume_index.go: ToolEventIndex 配对历史调用与模型响应。索引只消费 Journal。
loop_resume_repair.go: OperationRepair 补齐未启动终态和缺失回执。已启动副作用不自动重试。
loop_resume_terminal.go: TerminalRepair 根据持久化证据补齐运行终态。缺少事实时拒绝收尾，空截断重建失败而非成功。
loop_resume_test.go: 回归 Resume 重放历史并恢复审批。悬挂副作用先对账，只读中断补写结果。应用装配时，未结算模型尝试终止为未知，不自动重发。
loop_scripted.go: 固定工具计划复用授权和验证链。恢复从操作终态核验成功，失败关闭运行。
loop_scripted_test.go: 回归 ScriptedPlan 不调用模型。固定工具计划复用授权、恢复和验证链。
loop_secret_compaction_test.go: 验证压缩与重放不把旧凭据写入模型上下文。
loop_secret_regression_test.go: 验证工具提议在持久化前拒绝凭据材料。
loop_snapshot_test.go: 验证补丁 before 快照完整且可供回退。
loop_terminal.go: RunTerminal 记录取消、预算耗尽和失败。外部清理先于终态；验证环境不可用带独立失败分类。
loop_test.go: 回归 Loop 串行推进模型、工具和 Journal。终态与可信验证证据分别记录。
loop_tools.go: ToolOperation 先持久化已授权的启动事实，再派发工具。已授权宿主命令可附负责进程身份，派发携带精确启动锚点供 Runtime 观测。
loop_verification.go: 冻结计划、执行顺序与验收证据。零命令完成仍记录未经验证。
loop_verification_recovery_test.go: 验证验证命令各中断点的恢复与工作区漂移拒绝。
lifecycle_contract_test.go: 验证通用资源释放及缺失参与者和授权执行端口的阻断。
lifecycle.go: LifecycleParticipant 提供固定释放提议。Core 保留审计与待对账链。
mcp_lifecycle_test.go: 回归 MCP 清理复用受审计操作链。释放未确认时保留待对账操作。
mcp_test.go: 验证 MCP 声明、审批与不确定结果的恢复边界。
message_inbox.go: MessageInbox 在安全点交付跨运行消息。消息不扩大当前权限。
message_inbox_test.go: 回归 MessageInbox 在安全点交付跨运行消息。消息不扩大当前权限。
minimal_registry_test.go: 验证最小工具端口可运行且缺失能力失败关闭。
project_instructions.go: ProjectInstructions 只恢复创建时的历史快照。正文不能授予工具权限。
project_instructions_test.go: 回归 ProjectInstructions 只恢复创建时的历史快照。正文不能授予工具权限。
request_scope.go: RequestScope 绑定同一授权实例的请求快照。缺失必需作用域时失败关闭。
request_scope_test.go: 回归 RequestScope 绑定同一授权实例的请求快照。缺失必需作用域时失败关闭。
result_observer.go: ToolResultObserver 在双落盘后更新能力。逐事件回放保留模型声明顺序。
result_observer_test.go: 回归 ToolResultObserver 在双落盘后更新能力。逐事件回放保留模型声明顺序。
sensitive.go: CredentialFilter 在工具提议和摘要边界识别凭据。拒绝值不进入事件。
skill_context_test.go: 验证历史正文、冷恢复、压缩及观察器前置门禁。
steering_test.go: 验证安全点消费、输入幂等与冷恢复去重。
telemetry.go: SemanticTelemetry 只消费已持久化事件。导出失败不改变运行事实。
telemetry_test.go: 回归 SemanticTelemetry 只消费已持久化事件。导出失败不改变运行事实。
tool_capabilities.go: AuthorizedExecutor 原样传递不透明绑定。缺失必需端口时失败关闭。
tool_registry.go: ToolRegistry 提供 Loop 必需的工具端口。能力状态由显式观察器接纳；VerificationEnvironmentGuard 是可选端口，注册表没有实现时不做额外核对。
ui_prompt_telemetry.go: UIPhaseTracker 统计执行和等待区间。不参与策略或终态判定。
ui_prompt_telemetry_test.go: 回归 UIPhaseTracker 统计执行和等待区间。不参与策略或终态判定。
verification_environment_test.go: 验证固定验证命令在环境不可用时不启动、以独立分类失败关闭且不反馈给模型，审批通过后的续跑同样先核对，环境就绪时照常执行。
verification_summary.go: VerificationFeedback 生成有界失败摘要。模型反馈不包含私有验收正文。
verification_summary_test.go: 回归 VerificationFeedback 生成有界失败摘要。模型反馈不包含私有验收正文。
loop_bounded_approval_v1.go: 专属有界待批操作、现时原 Policy ASK、实际原 Ask 与固定操作精确绑定；短门内一次 Journal 提交及回读，额度到期或结果未知停止，不重试或回退旧审批。
loop.go / loop_resume.go / loop_scripted.go / loop_verification.go: 有界专属媒体拒绝普通重入；仅已确认的启动事实后执行原操作，实际执行前复核期限，已开始的物理效果不追溯取消。

context_range.go: 重放区间摘要，保留未选消息及用户和验证事实。

context_schedule.go: 安全点按已选范围、历史覆盖和配置确定压缩候选。
acceptance_test.go: 回归验收标准、检查绑定与证据判定。
role_test.go: 用脚本模型和内存 Journal 验证零工具拒绝、非文件工具恢复与观察缺失。
environment.go: NewLoop 注入模型、角色和 Environment。TextEnvironment 只接受宿主观察，拒绝所有工具。缺少必要端口时失败关闭。
steering.go: 按输入 ID 维护安全点队列、追加与消费事件，恢复未消费输入。
verification_history.go: 从 Journal 区分已完成验证、未闭合操作和待补反馈。
verification_execution.go: 生成策略和审批事件草稿。启动前复核环境，执行后检查观察值。
verification_recovery.go: 按冻结计划修复已知缺口，取消时收尾。禁止重派已结算命令。

[PROTOCOL]: Update this header on change, then check AGENTS.md
