# internal/app/
> L2 | Parent: ../../AGENTS.md

唯一组合根与应用用例。CLI、TUI 和 Studio 复用本层。
Boot 统一资源所有权。能力按有效配置显式装配。

## 依赖方向

App 根装配运行、恢复和跨能力用例。子包不得反向引用根包。
[delivery/](delivery/AGENTS.md) 保存交付样本的类型及来源编码。
[review/](review/AGENTS.md) 只读核对 GitHub 证据，依赖 delivery。
[schedule/](schedule/AGENTS.md) 只演练调度与计算一次授权摘要。
[internal/](internal/AGENTS.md) 隔离规划、目标进度、验收、宿主控制、试点回执和历史协议。
编码工作台注入角色和检查点。个人助手和旁路共用隔离环境。助手只挂载获准的只读资料快照。旁路须提供来源快照。
试点仅经显式入口装配。合成传输夹具只参与测试构建。

## 成员

agent_definition.go: 按已授权工具数与用户预算装配。助手凭据限于环境和用户文件。
assistant_attention.go: 汇总今日事项、宿主与经回放核对的机会。单份损坏单独报告。
assistant_attention_test.go: 覆盖前台暂停退出、撤销、导入去重、只读投影与值守互斥。
assistant_source.go: 绑定摘录、类别、来源和角色。确认后一条写入探索资料。
assistant_host.go: 按委托持有独占锁，登记起止和控制代次，沿用检查额度。
assistant_host_unix.go: 只探测既有私有锁。锁状态不替代检查结果。
assistant_host_unsupported.go: 缺少既有锁探测时拒绝推断。
assistant_state.go: 共用私有文件、原子替换和检查点摘要。只有写操作取得独占锁。
assistant_brief.go: 核对工作接续来源和指定任务。工作流与宿主只投影已记录事实。
assistant_mandate.go: 按委托独占检查。重核范围、版本和时限，变化才报告。
assistant_mandate_test.go: 验证暂停、撤销、损坏、并发与任务跟踪。
assistant_discovery.go: 复用工作流依赖判断。先记派发意图，后核验两个独立会话。
assistant_adoption.go: 从 Journal 重建报告。只为通过审查且用户选择的实验创建任务。
assistant_discovery_test.go: 验证撤回、重复调用、错误引用和精确立项。
assistant_registry.go: 合并内置和用户角色，拒绝重名与隐式回退。
assistant_records.go: 对角色和资料类别分区。独占锁内核验摘要并原子保存用户操作。
assistant_access.go: 将已授权记忆注入前情，将获准日程装配为本轮只读工具。
assistant_personal_test.go: 验证授权与预算、实际操作事件、记忆撤回及损坏拒绝。
assistant.go: 以私有状态根绑定模型准入。按会话隔离日志、锁和制品。只收尾指定中断轮次。
assistant_history.go: 在同一只读快照核验日志和冻结制品，按前驱排列对话。
assistant_test.go: 验证能力拒绝、配置漂移、独立续问、损坏检测和中断收尾。

runtime_host_parallel_batch_second_v2_admission.go: B 新宿主原声明、严格配置及原定义/批计划/来源/材料字节，复用 schema4 唯一制品校验和派生 WID；仅纯声明，不核真实绑定或授权。
runtime_host_parallel_batch_second_v2_claim_gate.go: 专属 B 原选择与来源/配置/WID 声明、现时 A 标记和私有新 Host 控制身份；原 stop 与一次 schema4 领取 CAS 互斥，独立真实租约/来源/Task 验证由调用方持有；不注册路由、不授权执行或恢复。
runtime_host_goal_parallel_batch_second_v2.go: 明确 B 原准备/真实历史、双配置原字节与原四制品的只读入场审阅；仅检查 B 既有准入。专属明确新 Host 只挂接一次，再交 through-review driver；不探测 A 或自动接受。 此固定隔离 Host 路径不注册为产品命令。

runtime_host_parallel_v2_quiescence_v1.go / runtime_host_parallel_v2_quiescence_lock_unix.go / _unsupported.go: 明确 roots-only 实际正常关闭与原静止证据；不签发 generation、恢复或派发权限。
runtime_host_parallel_batch_v1_claim_gate.go: 原批第一项专属真实 Host 选择及 schema3 领取 CAS/停止互斥，不授权 B、恢复或重派。
runtime_host_goal_parallel_batch_v1.go: 明确 A 原准备、两配置身份与只读准入预检，专属实际挂接及推进至独立人工门；B 不装配模型。 此固定隔离 Host 路径不注册为产品命令。
runtime_host_parallel_v2_claim_gate.go: 只核对显式 V2 单任务原控制身份，领取 CAS 与停止请求共用私有门，不授予执行或恢复权限。
runtime_host_task_parallel_v2_recovery.go: 明确 V2 单任务的原链、逐 Run Journal 和 Host 回执双轮观察，不判断活性、修复或授权。
runtime_host_task_parallel_v2_desktop_input.go / _unix.go / _unsupported.go: 专用原生独立静止 V2 证据副本的明确路径、同文件有界输入与原双读 DTO；不加载默认状态、配置或控制。
runtime_host_recovery_status.go: 分开呈现原命令日志阶段、围栏代次和原待决操作的瞬时观测，不加载配置或恢复执行。
runtime_host_observation.go: 按明确 Run 只读投影持久阶段、工作流归属、操作活性与同快照恢复证据，不授予续跑或接管权限。

AGENTS.md: 模块职责地图与文件成员入口。
workflow_evidence.go: 复用冷查入口，将版本化实例、数据回执和模型尝试投影为统一只读节点证据。
workflow_isolated_rehearsal.go: 离线排练绑定单次审批、合成工作树与冻结定义；可显式保留核验一致的独立合成提交。
workflow_isolated_candidate.go: 在人工门前原子保存合成候选锚点；冷查复核首轮提交、冻结批准与实际验收证据，不补写或授权。
workflow_isolated_candidate_state.go: 有界读取已落盘的合成状态，私有副本重放，拒绝热日志及读前读后漂移。
workflow_isolated_rehearsal_series.go: 复用有限时隙合同和一次性登记，逐次确认离线合成排练。
workflow_isolated_rehearsal_series_status.go: 按冻结周期和槽回执冷读留存工作流，不扫描、不补跑。
workflow_isolated_rehearsal_retained.go: 私有合成排练冷查、精确人审和仅补终态的显式收尾，不重放副作用。
boot.go: 统一资源所有权。助手与旁路不创建命令、补丁策略、进程观察或扩展实例。保留工作区身份、锁及 Journal。
boot_test.go: 回归 Boot 唯一装配模型、工具、授权和存储。资源所有权覆盖运行与恢复。
boot_tool_callbacks.go: 在本次 Journal 绑定工具回调。隔离宿主不装配工作区回调。
boot_tool_callbacks_test.go: 回归 Boot 回调绑定本次记忆与消息资源。最小组合不构造可选回调。
hooks.go: 纯校验执行配置并转换冻结规则。工作流与运行入口共用。
hooks_test.go: 真实运行与Workflow入口拒绝非法规则。冻结投影和Doctor口径回归。
command_home_test.go: 回归受控 HOME 第一次使用时才创建、随关闭回收；释放或目录被删后命令失败关闭，装配本身不创建目录。
context_merge.go: 复核冻结旁路来源与主会话链。同一份已核验旁路根事件解析来源；用目标 Journal CAS 提交原文选段。
context_snapshot.go: 先核对冻结普通预设，再从安全点生成有界脱敏快照。事件锚点支持历史重读。
context_range.go: 只读预览中段压缩可复核的两个关闭事件。
selective_compaction.go: 从关闭轮次选择可复核前缀，保留未选尾部。
manual_compaction.go: 只读预览主 Run 的历史压缩范围，并向日志安全排队。
context_recall.go: 有界检索脱敏任务与可见答复；单 Run 与前驱链共用来源筛选和答复轮次定位。单次与前驱链共用主上下文冻结归属校验；不访问长期记忆。
context_recall_chain.go: 只读检索同一会话的有限前驱链，不跟随分叉或旁路。
context_inspector.go: 汇总历史用量、检查点、活动 Pin 和手动压缩请求及结果锚点，无正文或模型装配。

context_pin.go: 排除隔离会话。通过目标 Journal CAS 固定与撤销有界正文；目录只读投影。 Pin、压缩、Inspector 与 Recall 共用冻结普通会话校验；不以 Pin 正文完整作为撤销条件。
context_turns.go: 从运行日志列出关闭的模型轮次与来源锚点，不读取对话正文。
side_session.go: 提供隔离宿主的预算和准入根校验。旁路从快照启动。每个旁路使用独立日志、制品与运行锁；只读详情在同一 Journal 快照校验归属与输出；续问读取已核验的同侧根制品。
context_provider_test.go: 验证显式技能配置与历史正文投影装配。
contract.go: FrozenRunConfig 绑定运行清单、助手定义摘要与历史配置。恢复沿用同一序列化合同。
delegate_async.go: AsyncDelegateRuntime 跟踪子运行生命周期。父运行返回前回收进程内任务。
delegate_async_test.go: 回归 AsyncDelegateRuntime 跟踪子运行生命周期。父运行返回前回收进程内任务。
delegate_run.go: Delegator 在父 Journal 写入委派事实。子预算与工具权限从父运行收窄。
delegate_run_test.go: 回归 Delegator 在父 Journal 写入委派事实。子预算与工具权限从父运行收窄。
deliver_run_message.go: RunMessage 将正文存为制品并追加 steering 事实。投递绑定目标 Journal。
diagnostics.go: 隔离宿主的工作区工具目录为空。Doctor 只读投影配置、Provider 和沙箱就绪状态。工具组合将执行配置传给测试与语言诊断。不宣称真实调用成功。host 收紧档位下只做规则推导，提前给出命令会被启动前拒绝的稳定原因码，不改变就绪判定。
diagnostics_confinement_test.go: 验证 Doctor 提前给出沙箱规则无法生成的原因码，报告里不带路径。
diagnostics_telemetry_test.go: 验证构建身份与可选观测状态的只读投影。
diagnostics_test.go: 回归 隔离宿主的工作区工具目录为空。Doctor 只读投影配置、Provider 和沙箱就绪状态。不宣称真实调用成功。
frozen_registry.go: FrozenToolRegistryFingerprint 与 Boot 共用工具选择。冻结身份不创建运行。
latest_subagent_regression_test.go: 验证子运行恢复、取消及身份与预算准入。
mcp.go: MCPStatus 只读配置与凭据存在性。登录和退出由显式用例触发。
mcp_test.go: 验证 MCP 惰性装配、请求作用域及缺失来源拒绝。
memory.go: 连接Memory能力与运行来源。捕获、召回不决定Run终态。 决策交付专属领取（含无 Journal）与创建媒体不得进入普通捕获或全库来源核验。
memory_task_status.go: 按所选任务只读定位已验收来源及现有候选的有效状态；按修订与标准可只核对历史参考摘要，另行显式选择才显示该项正文，不创建或续期。 并行 V2 与专属 Batch 固定为旧模式不可捕获。
memory_task_capture.go: 从已验收任务的通过标准审阅审查 Run，锁内复核确认后写入既有候选库。 并行 V2 与专属 Batch 旧通用来源均拒绝，各自保留独立资格审阅边界。 决策交付 mode、专属指针或保留前缀也拒旧资格。 两个决策交付版本的保留模式、专属指针及前缀均不具备历史经验资格；待人工验收不等于已验收。
memory_task_parallel_v2.go: 专属只读 V2 来源审阅须原目标已验收前缀、真实人门与报告及 Review 终态一致；只推导拟议候选和期限摘要，不读写记忆库或授权。
memory_task_parallel_v2_material.go: 有界只读目录及单条显式材料审阅；默认仅摘要，精确复核才显示原冻结通过标准，不持久化、授权或注入。
memory_workflow_capture.go: 仅允许显式从已人审终态的 Agent 工作流选中 Run 并捕获结构化本地候选。
memory_consolidate.go: MemoryConsolidation 校验来源后写入派生记忆。撤销关系保留审计证据。
memory_consolidate_test.go: 回归 MemoryConsolidation 校验来源后写入派生记忆。撤销关系保留审计证据。
memory_evolution.go: EvolutionCandidate 冻结评测引用与候选状态。试运行不改变生产默认。
memory_evolution_test.go: 回归 EvolutionCandidate 冻结评测引用与候选状态。试运行不改变生产默认。
memory_test.go: 回归 Memory 用例捕获结构化结果并生成召回证据。记忆不决定运行终态。
minimal_kernel.go: MinimalRegistry 隐藏可选能力方法。冲突配置在资源创建前拒绝；固定验证命令的环境核对是唯一显式保留的可选端口。
minimal_kernel_test.go: 回归 MinimalRegistry 隐藏可选能力方法。冲突配置在资源创建前拒绝。
operation_liveness.go: 按状态目录与启动锚点观察进程；单次运行诊断先说明证据边界，再提示对账，不修改日志阶段。
operation_liveness_test.go: 验证范围不匹配、旧记录、启动锚点和 Journal 终态覆盖规则。
project_instructions.go: ProjectInstructionSnapshot 冻结脱敏规约。新运行读取当前来源，恢复读取历史。
project_instructions_test.go: 回归 ProjectInstructionSnapshot 冻结脱敏规约。新运行读取当前来源，恢复读取历史。
provider_admission.go: ProviderAdmission 将确认绑定到证据与请求画像。替换决定须匹配旧链头。
provider_credential.go: ProviderCredential 按受限来源装载密钥。输出不回显凭据值。
provider_credential_test.go: 回归 ProviderCredential 按受限来源装载密钥。输出不回显凭据值。
provider_probe.go: ProviderProbe 保存协议探测证据。目录建议不构成能力验证。
model_send.go: 内置模型普通传输按尝试独占写意图。HTTP 状态只证明收到响应头，不推断计费或运行终态。
model_send_test.go: 四协议拒绝重复发送、重定向和回执路径冲突。核验输出限额及脱敏。
providerfactory.go: ProviderFactory 按协议构造适配器。助手只解析用户凭据。禁重试与跟随重定向。每轮按剩余预算收紧输出。 旧 pilot 的 2048 上限及入口不变；经原审阅的新专属直连高预算工厂仅接受显式固定档，不退回旧路径或扩大执行权限。
queue.go: Queue 将输入持久化为待处理、关联或取消状态。锁竞争有界失败。
queue_test.go: 回归 Queue 将输入持久化为待处理、关联或取消状态。锁竞争有界失败。
rewind.go: Rewind 从无损 before 制品生成回退计划。每次文件写入走完整授权链。
rewind_test.go: 回归 Rewind 从无损 before 制品生成回退计划。每次文件写入走完整授权链。
service.go: Service.Run 校验钩子并驱动 Boot。隔离宿主跳过规约和委派。创建事件绑定冻结验收合同和任务分配；续链从持锁核验的唯一链尾绑定会话。
service_admission.go: AdmissionGate 统一运行和诊断的准入检查。过期证据失败关闭。
service_artifacts.go: 核验制品引用、摘要与任务验收合同；终止路径不读取旁路合并正文。
service_assemble.go: configuredEngine 统一模型准入身份、预算和上下文。configuredLoop 按定义选择环境。只读个人工具按本轮授权挂载。仅工作区启用编码规则。
service_control.go: 恢复与继续对账先核验冻结合同。对账锁占用时返回稳定错误。应急终止不激活钩子。
service_query.go: RunQuery 只读投影运行与证据。Inspect 在同一读视图复用目标事件，同时核对工作区全部制品。缺失账本不生成虚构记录。
service_session.go: 拒绝助手、旁路与普通运行跨入口续链。运行目录仅用已重放创建事件的第一/第二项批次专属媒体附负向只读标记，不另读制品或授予权限。SessionAncestry 校验会话来源和工作区身份。循环与损坏链失败关闭。默认分支前情预览复用来源校验及同一事件快照，不创建运行或制品。第二项专属 Run/Program 创建媒体在实际分支和分支前情预览前均拒绝，不打开来源制品或隐式传播材料；旧模式显式分支不变。 校验普通运行与旁路隔离。 决策交付媒体仅附负向只读标记；通用会话来源及祖先同时拒专属领取和媒体。 两版本专属 Run/Program 媒体和未创建 Journal 的专属领取均拒普通续链、会话恢复和历史来源。
service_session_validation_reader.go: 在一次持锁续链校验内有界复用已终态事件，维持原验证与只读边界。
service_test.go: 回归 Service.Run 校验冻结身份并驱动 Boot。运行事实来自 Journal。
service_wall_budget_test.go: 验证服务层墙钟预算与取消收尾。
session.go: 助手前情只由工作台提供。普通运行从事件生成前情卡。缺失字段如实标记。
session_fork_test.go: 验证会话分叉来源、原链保留及损坏拒绝。
session_test.go: 回归 助手前情只由工作台提供。普通运行从事件生成前情卡。缺失字段如实标记。
session_title.go: SessionTitle 选择标题模型并清理输出。标题不参与运行身份。
session_title_test.go: 回归 SessionTitle 选择标题模型并清理输出。标题不参与运行身份。
setup.go: SetupService 校验配置与探测结果后保存设置。凭据使用独立存储。
setup_test.go: 回归 SetupService 校验配置与探测结果后保存设置。凭据使用独立存储。
skills.go: Skill 用例显式注入文件视图和锁。来源与精确文本资源可单独只读预检；管理入口只写原生目录。
skill_source_package.go: 独立核验同目录的技能与内容包源，只对照精确路径、摘要和包名，不互认授权。
skills_test.go: 回归 Skill 用例显式注入文件视图和锁。管理入口只写原生目录。
studio_bootstrap.go: StudioBootstrap 提供用户根和受控评测入口。桌面层不直接持有底层实现。
studio_content.go: ContentFacade 为模板、内容包与技能提供应用入口。界面层消费稳定数据形状。
studio_evaluation.go: EvaluationFacade 暴露隔离评测合同。界面层不装配评测执行器。
studio_memory.go: MemoryFacade 暴露记忆合同与应用用例。界面层不持有数据库实现。
studio_provider.go: ProviderFacade 暴露模型目录与准入存储入口。建议与准入证据分别呈现。
studio_tui.go: StudioTUI 提供 steering 与凭据路径入口。界面层不依赖 Runtime 类型。
studio_tui_tools.go: StudioWorkspace 提供受限工作区动作。写入复用应用授权边界。
subagent.go: Subagent 合同绑定父子身份与预算。委派不能扩大父权限。
subagent_budget.go: BudgetRemaining 按持久化用量裁剪子预算。超额分配失败关闭。
subagent_budget_test.go: 回归 BudgetRemaining 按持久化用量裁剪子预算。超额分配失败关闭。
subagent_cancel.go: SubagentCancel 向未完成子运行传播取消。完成依据保留在各自 Journal。
subagent_cancel_test.go: 回归 SubagentCancel 向未完成子运行传播取消。完成依据保留在各自 Journal。
subagent_complete.go: SubagentCompletion 将子终态摘要回写父运行。状态与验证可信度分别投影。
subagent_emit.go: SubagentEventDraft 生成父运行的委派事件。载荷只保留任务摘要和预算。
subagent_emit_test.go: 回归 SubagentEventDraft 生成父运行的委派事件。载荷只保留任务摘要和预算。
subagent_journal.go: SubagentJournal 追加父子关联事实。重复身份和链不一致失败关闭。
subagent_journal_test.go: 回归 SubagentJournal 追加父子关联事实。重复身份和链不一致失败关闭。
subagent_progress.go: SubagentProgress 投影父子进展与细节。界面不替代 Journal。
subagent_progress_test.go: 回归 SubagentProgress 投影父子进展与细节。界面不替代 Journal。
subagent_resume.go: SubagentResume 重建已分派子运行。历史关联阻止重复委派。
subagent_resume_test.go: 回归 SubagentResume 重建已分派子运行。历史关联阻止重复委派。
subagent_review.go: SubagentReview 区分产出与独立验收来源。角色标签不能授予权限。
verification_environment_test.go: 验证默认装配与最小预设交给 Loop 的注册表都保留固定验证命令的环境核对端口，结论原样到达。
verification_index_test.go: 用真实 go 工具链回归新增的测试文件被验证看到。共用构建缓存也不再假通过。
verifier.go: 派生隔离文件工具。提示说明回执引用语义，输出解析严格核验 Finding。
verifier_test.go: 回归只读配置、标准选择与结构化输出失败关闭。
verifier_context.go: 核对目标 Run 终态及历史工作区观察。只传有界验收上下文。
verifier_run.go: 先核验目标身份，再委派只读 Run。校验子终态与工作区版本。 决策交付专属父/目标领取和创建媒体在普通委派落盘前均拒绝。
verifier_run_test.go: 回归目标身份、上下文隔离、父预算和子 Run 终态。
finding_validation.go: 所有严重度都依赖核验证据。定位不授予确认。
finding_validation_test.go: 回归零证据、伪造制品和复核决定。
verifier_findings.go: 复用 verification 的发现合同。模型提交的引用必须经过独立核验。
verifier_findings_test.go: 回归真实和伪造引用都不能单独确认模型发现。
rework.go: 确认 Finding 驱动的有界返工资格检查，复用 workflow.RetryStep。
subagent_review_test.go: 回归 SubagentReview 区分产出与独立验收来源。角色标签不能授予权限。
subagent_start.go: SubagentStart 校验先有委派事实再启动子运行。工具与预算保持父授权子集。
subagent_start_test.go: 回归 SubagentStart 校验先有委派事实再启动子运行。工具与预算保持父授权子集。
subagent_test.go: 回归 Subagent 合同绑定父子身份与预算。委派不能扩大父权限。
task.go: 装配 Task SQLite。应用门面按版本推进工作区任务与用户验收。
task_parallel_plan_v2.go: 单独预览、审阅保存及冷读 V2 六阶段计划，精确冻结四个模型步骤与总请求限额；不准备、不启动。
task_goal_parallel_v2.go: 显式 V2 目标清单、交接、进度与下一项准备绑定；不创建实例或 Run。
task_goal_decision_delivery_v1.go: 仅显式固定合成 Goal/Task、完整原单项计划/交接、空白私有状态 inode 与已审 Provider，准备新 Task schema3；真实 schema5 Created 同锁专属挂接。普通路拒绝；无 Run 或验收。
task_goal_decision_delivery_v2.go: 新独立 schema6 固定合成目标、六请求冻结预算、Task schema4 专属准备和真实 Created 后唯一挂接；不批准、执行或验收。
task_goal_decision_delivery_scope_v2_unix.go: 仅原 Darwin Seatbelt 明确范围；私有状态和工作区身份，写前空与写后唯一15字节标记。 仅新 schema6 显式独立高预算 Provider 路由；保留旧低预算审阅、同一精确状态、阶段和标记约束。
task_goal_decision_delivery_scope_v2_unsupported.go: 非 Darwin 平台明确拒绝，不访问状态、凭据或启动执行。
task_goal_decision_delivery_v1_test.go: 全新临时合成目录的真实新 Task 准备和错选择/旧通用路/原交接拒绝，无 Provider 或网络。
task_goal_decision_delivery_scope_unix.go / _unsupported.go: 原私有 scope/inode 校验仅既有 Darwin/Linux 实现；其它平台明确拒绝，不解析路径、不读取状态/凭据、不启动或授予权限。
task_goal_decision_delivery_scope_unsupported_test.go: 仅非 Darwin/Linux 编译的拒绝测试，核明确不可用和不访问状态、不装配 Provider；不授权或启动。
task_catalog.go: 绑定工作区游标并按任务 ID 分页。摘要复用详情核验，并保留最近手工分配的 Run 身份。
task_issue_plan.go: 在两次只读核对已保存计划之间匿名复读指定 Issue 的元数据，不执行或授权。
task_issue_delivery.go: 仅显式调用时在两次严格本地绑定核对之间匿名复读公开 Issue，要求匹配完整冻结来源与先前候选，不授权验收。
task_issue_binding.go: 只读核对手动选定的 Issue 元数据和严格交付证据。候选摘要仅供独立留存、复查，不能证明创建时的关联或授予权限。
task_delivery.go: 一次性已审任务及有独立领取证据的请求限额周期任务，以及经固定检查失败后有界返工的自主任务，在显式任务验收前按精确序号复核独立报告、冻结计划及本地提交，按制品返回可选来源摘要。前后观察须一致；不签发历史证明，不代替人工验收。

task_context.go: TaskContext 只读加载任务、工作流链、Journal 与制品事实并交给合同层投影。完整性失败按来源落 blocked。验收决定复用权威工作流和手工分配的证据核验；当前没有绑定到步骤的验证报告时取最近一份已收束尝试的报告并重新核验，已知不回退；不写任何文件，不携带模型输出。
runtime_host_task_start.go: 仅在独立手动 Host 首启已有精确准备绑定、有限请求和原准入的一次性任务；显式目标首启还核对原清单且拒绝已挂接实例，不接管或重试。
task_prepared_review.go: 按任务和工作流锚点只读核验冻结定义、原审阅摘要及实例状态，不授予执行权。 新决策交付仅由专属准备冷读。 独立新版本绑定仍仅允许专属准备冷读，无普通授权。
task_plan_first_start.go: 可在挂接锁内重核目标交接及当前子项，显式首启不代替续跑；复核挂接时落盘的原目标摘要，精确重发只可接回已挂接但未派发的原实例；仅有创建事件时提供只读状态命令，不兼作继续、定时派发或重跑。
task_plan_review_saved.go: 复核指定的已保存计划与当前执行前置条件，不绑定、不启动。
task_plan_review_preview.go: 锁定观测的任务修订并读取模板基线，仅生成审阅预览。
task_plan_projection.go: 显式预览和冻结受保护路径未物化的本地基线；始终拒绝投影计划执行。
task_plan.go: 离线预览和显式保存 Task 专属计划，可选 Issue 来源与单次请求上限纳入审阅摘要和冻结模板修订。通用 Workflow 入口限制其列出、保存和启动。
task_planner_candidate.go: taskplan 严格解码建议。根包复核任务版本，生成只读候选摘要。
task_goal_fanout.go: 在不同已准备目标工作区依原锁与本机准入并行运行首个 Worker；下游验证、人审及重试均不自动推进。
task_goal_prepare.go: 冷定位复用目标首启核验并返回原准备修订，区分待挂接和原清单已挂接但未首派发；显式准备在工作区锁内重验下一项，只读定位不派发。
task_goal_complete.go: 持锁核对固定清单、前缀与当前项，复用单任务工作流验收，不启动下一项。
task_goal_worker_memory_replan_test.go: 核对等位末项替换的目标、原前缀和审查来源。
task_goal_worker_memory.go: 明确准备后的单项历史参考，按原批次、来源与目标首启摘要重验；只在显式首次 Worker 绑定时进入已有前情。 --replanned-from 仅核验最后一项未启动的等位替换，要求已验收前缀及目标标准不变。
task_goal_memory_lineage.go: 显式核验旧交接完整已验收前缀与尾锚；普通只读审阅与明确准备后的首启参考分门，不扩大授权。
task_goal_memory_review.go: 显式比较同一目标已验收前驱的本地有效记忆和下一份冻结合同；可按摘要重核并作为准备护栏，不注入模型。 摘要重核后可显式读取精确匹配标准的复验清单。 可显式核对指定标准的差异并限制展示范围。
task_goal_handoff.go: 从交接文件重核并投影视图，可从同次扫描取得首个可审项的只读准入；打包有界清单和本次重验进度，或按原清单刷新检查点的已验收前缀下限，不移交授权。
task_goal_draft.go: 从完全验收的目标交接及最后验收证据生成必需缺项的本地模板简报，原样保留验收标准和检查 ID；新预算仅为建议，无执行或写入。
task_goal_continuation_v1.go / task_goal_continuation_scope_unix.go / _unsupported.go: 原普通 A 已验收、明确一次 B 审阅及永久独占领取，核物理范围、原事实和首派发锁；冷读不补跑，不继承授权，拒绝专属宿主范围。
task_goal_replan.go: 从重验通过的目标交接文件保留前缀、重排未启动后缀；原交接待首派发时拒绝换单；仅显式续批可在整批验收后为同一目标未覆盖的标准追加待审计划；可从显式固定版本的子任务合同精确匹配续批，或等位更换已验收前缀后锚点仍有效的新旧未启动计划；拒绝歧义或重复映射，不改状态。
task_goal_remaining.go: 复用交接的当前进度，按需逐项核验有界后续计划的冻结锚点；不改首项、验收前缀或运行准入。
task_goal_criteria.go: 重读原目标修订与验收合同，交给 goal 按标准统计覆盖。
task_goal_sequence_build.go: 从明确的目标和子计划修订生成有序清单，不静默采用更新版本；初次组批可复用续批的精确合同匹配器。
task_goal_next_preview.go: 核对实际任务和工作流状态。由 goal 解码清单、核对检查点并投影进度。
task_planner_context.go: 有界决策投影及可注入只读规划建议；默认不连模型、不保存。
workflow_builder_named_source.go: 核验明确启用的候选预设和准入，并阻止重定向。
workflow_builder_provider_draft.go: 仅以显式注入的模型端口有界生成候选，不传上下文或工具，不持久化。
workflow_builder_draft.go: 可注入自然语言建议端及独立工作流只读验证，不接执行。
workflow_builder_versions.go: 独立冻结审核草案修订；不接可执行定义或调度。
workflow_builder_schedule.go: 精确草案版本与手工时隙对照，纯模拟、不授权。
workflow_builder_artifact_model_input.go: 显式制品模型两段数据流，核验实际依赖与出站内容、独立确认，无隐式权限。
workflow_builder_artifact_input.go: 显式将同工作区核验制品用于单个本地根输入，独立审阅后同步处理。 也支持已核验的固定脚本历史产出，不重新派发。
workflow_builder_model_artifact.go: 明确保存与核验节点产出摘要匹配的制品（可保留固定报告格式）；读取保持来源锚点，不重新请求模型。
workflow_builder_model_attempt.go: 显式可选的唯一模型尝试与结果摘要，冷读未确认，不重发或保存正文。
workflow_builder_agent_series.go: 独立审阅有限前台时隙，领取后复用 Worker，独立留存受控退出及明确略过时隙。
workflow_builder_agent_series_status.go: 冷读周期确认、已记录退出、领取、工作流授权和已核验 Run，不执行或推定进程存活。
workflow_builder_agent_root_pair.go: 仅针对冻结双根显式绑定文本，复用有界无工具流并按图序收集，不提供授权。
workflow_builder_fixed_pair_state_*.go: 固定响应排练的规范目录和底层身份核对，未支持的平台拒绝。
workflow_builder_fixed_pair.go / workflow_builder_fixed_pair_provider.go: 前台本机固定响应排练，唯一申请与两次额度先原子记录；冷读只返回观察，不调用真实模型或通过人审。
workflow_builder_fixed_pair_root_receipt.go: 仅逐根保存绑定原预约的产出摘要；无整波回执不推断整波终态、调用量或并发峰值。
workflow_builder_fixed_pair_join.go: 仅冷读两个完整根与原显式素材，按冻结四节点图预览确定性文本汇合，不存正文、执行下游或批准。
workflow_builder_fixed_pair_target_preview.go: 将同一已核汇合暂时代入精确冻结草案的空文本根，以旧编译器验证；仅返回来源和目标摘要，不导入、不持久化或授权。
workflow_builder_agent_wave.go: 用同一事件链序号的已核状态和冻结定义投影下一波，不另开执行入口。
runtime_host_goal_parallel_v2.go: 固定隔离 V2 的真实单目标 Host 前置准入、精确原选择；明确选择时同宿主推进至人工门，仍由原领取/审批及真实执行器核验，不代替验收。 固定隔离夹具入口不得注册为通用产品执行入口。
task_goal_parallel_attach_v2.go: 原 Task/Goal 锁内核对 V2 准备绑定和创建事实，再以原 Task CAS 挂接。
workflow_task_parallel_batch_v1.go: 仅原批第一项的专属真实 schema3 链和原实际 Host/Task/工作区租约；双根、唯一固定 Writer、冻结 Program、独立 Review 与另显式人门，不准备第二项、自动批准或恢复。
workflow_task_parallel_batch_v1_evidence.go: 仅实际原批第一项的专属 Agent/Program 媒体、准确原领取、预审目标与独立报告来源；旧 V2 身份和报告域保留。
workflow_task_parallel_batch_second_v2_evidence.go: 第二项独立媒体与 schema4 精确声明领取、原四制品校验、仅 research-a 的有界非授权前序材料及确定任务字节；预期链接不是实际 Run，未接调度或已挂接状态投影。旧控制/脚本/报告边界拒第二项媒体。
workflow_task_parallel_batch_second_v2_ledger.go: 第二项独立 schema4 私有声明投影及原四制品精确读/CAS 适配；仅绑定、结算和收束载荷映射，旧执行、创建、领取、人门与实际 Task/Run 授权未接线。
workflow_task_parallel_batch_second_v2.go: 第二项仅原锁内实际准备/历史 A/原配置与专属 Host 复核后的唯一 schema4 Created CAS、严格私有冷读及实际挂接 head1 待领取状态；后续状态只根据独立真实 B Journal 及报告核验；不预测或恢复。
workflow_task_parallel_batch_second_v2_roots.go: 第二项仅同一未来完整 Host 链的私有首波，原实例/工作区租约和专属 Host CAS，准确来源只进入 research-a 原 Task、独立 Run 身份及全波绑定后真实只读请求；不提供根单独入口或恢复。
workflow_task_parallel_batch_second_v2_verification.go: 独立 B 实际任务、双根来源、唯一写入及冻结程序、独立审查报告的严格冷核；不以 A 验收代替 B。
workflow_task_parallel_batch_second_v2_tail.go: 同一真实 B Host 的私有五 Run 完整链，独立工具决定及真实归属；停人工门，不注册入口、批准或恢复。
workflow_task_parallel_v2.go: 原 V2 Goal/Task/Host 授权下的专用双根及显式同宿主尾链驱动、真实工作区租约、全装配与全绑定门、Journal 冷读状态；仅固定响应隔离范围。 原入口不接受外部 Provider；专属显式模型实测复用私有双根核。 新 schema5 仅经专属新 App 控制的私有 Run 桥复用原装配/全绑定内核；旧调用不获新模式授权。
workflow_task_parallel_model_pilot_v1.go: 复核已审双根范围，驱动单次试点并比对 Journal 与物理证据。
workflow_task_parallel_model_pilot_v1_test.go: 无网络合成验证明确路由、单次物理预算、拒绝普通/V2 混用和诚实间隔观测。
workflow_task_parallel_v2_tail.go: 同宿主唯一写入者、冻结 Program 及独立审查，实际 pending 请求、原工具审批和显式报告人门逐一核对；不自动批准或接续。 Program 前置与真实待审批共享原工作区根语义与冻结命令字节。 create-only 标记在显式 through-review 的预览、挂接写锁及首领取锁内均确认缺失，不读已有内容。 新 schema5 Writer 在原 Ask 停止且不进入原审批、Program、Reviewer 或人门。
workflow_task_parallel_v2_writer_evidence.go: 唯一固定 Writer 的真实提议、原 Ask、同操作指纹审批、实际成功事件及内容寻址结果共用冷核验；结算前比对实际标记与工作区观察。
workflow_task_parallel_v2_run_evidence.go: 冷核实真实 Run 的 V2 领取、反向归属、冻结配置和额度；Program 使用独立媒体并逐字节核对冻结脚本和原领取，旧脚本媒体不变；不派发。
workflow_task_parallel_v2_evidence.go: 真实 Run 来源、独立验证报告与有界前序结果的纯读取重建；Program 成功收束与冷读共用完整冻结命令执行核验。
task_goal_parallel_complete_v2.go: 显式核对已验收报告、原 V2 Task/Goal 身份与冷读链头后才完成 Task CAS；不开始下一项。
task_goal_parallel_batch_attach_v1.go: 原批第一项专属 Host 和实际 schema3 Created 冷读后只挂接 Task CAS；未知结果不重派。
task_goal_parallel_batch_predecessor_v1.go: 双轮只读核原批第一项真实验收、第二项未准备原计划及确定有限结构化来源；默认摘要，明确重核后显示材料，不存储、授权或准备。
task_goal_parallel_batch_prepare_second_v2.go: 原批第二项独立来源选择、锁内重核及两个限定制品保存后专属准备 CAS；冷读先核裸 B/Goal/A 原角色再投影，历史四制品/来源与严格无实例准备定位分离，未知或孤立制品不授权。
task_goal_parallel_batch_attach_second_v2.go: 原第二项独立 Host 与 schema4 首条实际 Created 回执冷核，原锁内专属 rev2→3 挂接 CAS；拒绝未知补派，不领取、不执行或验收。
task_goal_parallel_batch_progress_second_v2.go: 原第一项真实历史验收与第二项准备/挂接/独立完成的混合只读前缀，第二项须真实 Task 完成才计入，不终结父 Goal。
task_goal_parallel_batch_complete_second_v2.go: 原第二项独立真实 report/Run、schema4 Gate16/Finish17 的专属人门与完成只读选择，原锁内核当前原双目标和独立报告后另行完成 Task CAS；不批准人门、执行或终结父 Goal。
task_goal_parallel_batch_gate_second_v2.go: 第二项明确原人门审阅选择及人工决定，按实例锁再工作区锁核原双标记、实际报告与来源，唯一 schema4 Gate16 和 Finish17 原 CAS/冷读；拒绝收束失败，不完成 Task 或恢复，不确定即停。
task_goal_parallel_batch_complete_v1.go: 原批第一项实际独立报告、人门和终态的只读审阅、另行完成 CAS 和历史前缀；不准备下一项。
workflow_builder_agent.go: 精确图按拓扑进入现有只读 Worker，各节点仅接收声明来源，封存实例与人工门；新实例记录手动启动或周期领取来源，旧来源保留但不追认归属；可冷取消尚未派发的 Worker 步骤或显式回填既有终态回执，不推进下游。
workflow_builder_agent_step.go: 在实例锁内重审并派发一个从未派发的手动只读 Worker，不自动派发下游或处理周期实例。
workflow_builder_agent_draft.go: 离线固定角色模板与命名准入模型共用候选图审核，两者均不派工；离线路径不联系模型。
workflow_builder_agent_case_assignment.go: 只按操作者为单事项指定的两份职责及交付编成普通待审阅草案，不保存角色或扩大执行范围。
workflow_builder_agent_role_inspect.go: 只冷读已保存的精确单事项角色和静态只读约束；来源未证实，不推断运行权限、预算或派发。
workflow_builder_model_data.go: 明确预览准入命名模型与实际出站文本，精确确认后单次请求，不保存原文或调度。
workflow_builder_data.go: 只构造入口要求显式工作区、状态目录与精确冻结版本；其他入口使用独立输入的可审阅数据计划，精确确认后同步计算，无外发或持久运行。 显式本地并发使用独立确认摘要，不连接 Provider。
workflow_builder_data_receipt.go: 串行或显式有界并行的可选本地冷读回执，只记录已确认计划摘要、实际节点状态与结果摘要，始终不存正文或表示批准。 冷读时可按节点追溯回执实际记录的阻塞链，或反查受其阻塞的后继。
workflow_builder_data_review_blockers.go: 汇总终端人工门的实际失败及传递阻塞，不估算后续就绪。
workflow_builder_data_series.go: 明确确认时隙的有限同步前台触发，独立领取与关联回执，不补跑或安装。
workflow_builder_data_series_status.go: 冷读已保存周期范围和领取/回执证据，不补猜历史窗口，不派发。
workflow_builder_schedule_dry_run.go: 虚拟时隙中传播显式假结果，仅演练依赖。
task_plan_readiness.go: 只读复核审阅锚点、当前任务修订和保存模板的完整匹配，返回已核验的可选 Issue 来源摘要。
task_plan_execution_admission.go: 核验结构化验收和人工终审，单次限额只可绑定前台任务，不能作为调度配方。

task_context_test.go: 回归任务上下文的确定性、只读、逐字段落状态、制品在位判定与返工期间证据不回退。
task_timeline.go: 只读聚合 Task、Workflow 及关联 Run 的事件锚点。游标按原记录续读。来源校验失败显示缺口。
task_handoff.go: 显式开启任务交接时生成交接文本。任一字段 blocked 则拒绝启动；复用会话前情通道，交接文本按内容寻址制品化以便回放。
task_handoff_test.go: 回归交接摘要进入新会话的手工分配与返工 Worker 的模型输入，默认关闭与调用方自带前驱时不注入。
task_run.go: 在创建 Run 前持久化分配与验收制品。恢复复用历史制品或经锚点核验的旧分配。
task_workflow.go: 先固定实例身份，再确认创建。单次限额或绑定 Issue 的计划按冻结定义重算原审阅摘要；显式验收绑定审查报告。 新决策交付绑定的普通投影/迁移拒绝。 两个版本保留绑定拒普通投影、驱动、迁移和完成。
task_workflow_test.go: 回归冷恢复、重复授权、显式验收与有界返工。
workflow_task_rework.go: 从已确认的程序检查失败推进冻结额度内的返工。
workflow_program_finding.go: 核对冻结检查与实际退出制品。无法核验时保留待定。
workflow_program_finding_test.go: 回归真实非零退出、对账、信号与制品错配。
telemetry.go: 显式装配遥测能力并收束资源。Doctor共用接线判定，导出失败不改变运行事实。
telemetry_test.go: 回归 Telemetry 装配可选导出并收束资源。导出失败不改变运行事实。
trial_activation.go: TrialActivation 只读解析显式试运行变体。不改变生产默认配置。
trial_activation_test.go: 回归 TrialActivation 只读解析显式试运行变体。不改变生产默认配置。
user_directory_test.go: 验证用户根 OAuth 存储、权限与按身份退出。
workflow_definition.go: 校验宿主草案并冻结制品。通用目录和保存排除 Task 专属计划。
workflow_exec.go: 工作流写入前校验钩子。执行、恢复与人工验收分别持久化。
workflow_exec_test.go: 回归 WorkflowExecution 持久化执行、验证和人工验收步骤。恢复遵循已有步骤事实。
workflow_instance.go: 装配不可变定义实例。实例锁内核对人工决定。区分过期工具审批与实例锁冲突。
workflow_instance_run.go: 阻断普通入口首启调度实例；在既有 Run 锁内绑定 Agent、Script 和 Verify 尝试并复核 Journal。
workflow_control.go: 按实例链头追加暂停、继续、取消及有界返工授权。
workflow_operation.go: 复用绑定 Run 的指纹审批和对账。身份过期直接拒绝。验证目标漂移保留待决审批。
workflow_request_budget.go: 持锁核验任务、工作流与历史尝试；限定前台自主任务 Worker 和审查的逻辑请求准入次数。
workflow_run_owner.go: 从 Run Journal 识别绑定归属，旧实例从工作流链查询。普通续链保留原工作区约束。 决策交付专属媒体及 mode 进入原通用控制负向检查；专属领取检查不授予执行权。 各专属版本保留身份、Run/Program 媒体和原子领取归属仅作为拒绝依据；新有界审批事件只用于拒绝通用控制或来源，不授予执行权；不得回退普通查找。
workflow_history.go: 从持久化实例与 Run Journal 核验历史、产物和审批阶段。
workflow_query.go: 只读投影实例、Task 状态、冻结标准及验收报告；第二项独立 schema4 直接查询先核原链与实际 Task，复用专属投影，未知或损坏不猜测。 决策交付保留实例拒绝旧通用状态投影。
workflow_query_test.go: 回归 WorkflowStatus 只读投影持久化工作流链。查询不启动调度器。
workflow_schedule_authorization_preview.go: 只读复核并按确切时隙和截止时刻生成提议摘要，不发放授权。
workflow_schedule_tail_opt_in.go: 首启前独立续跑的预览、确认、查询和撤销，不接执行。
workflow_schedule_foreground_tail.go: 单次显式前台串接成功首步和两步续跑，不接后台服务。
workflow_schedule_foreground_host.go: 审阅后在一个前台进程中串接有限独立调度，不授予新权限。
workflow_schedule_recurring.go: 审阅并记录有限周期配方，预览、确认与执行前一致拒绝绑定 Issue 的配方，可显式冻结顺序策略及每时隙的逻辑模型请求上限；不领取或执行。
workflow_schedule_recurring_review_wake.go: 仅从已核验验收前缀和原冻结窗口产生审阅去重键，不包含领取凭据。
workflow_schedule_recurring_budget.go: 只派生精确四段限额子计划，首次持久化即绑定。按同工作区、确认与时隙校验领取、Task、定义、配置及请求上限；冷查不等于允许新派发。
workflow_schedule_recurring_draft.go: 冻结草案与已审核固定配方的有界线性对照；确认、领取与启动核对来源，不执行草案文字。
workflow_schedule_recurring_slot.go: 唯一周期槽位领取及独立新 Task/计划。顺序模式在原工作区锁内核对前序归属和已验收终态；不启动执行。
workflow_schedule_recurring_results.go: 按确认的时隙逐一只读核验结果，不发放授权，不补跑或推断进程状态。
workflow_schedule_recurring_cycle_export.go: 同一系列内经重验的选定周期打包输出，不转授授权。
workflow_schedule_recurring_start_review.go: 核验首启无历史领取、原配方、未来时隙与两段模型范围；只读且不授权。
workflow_schedule_recurring_reviewed_start.go: 单独验证前台启动审阅和原确认、模型准入及窄能力范围，再复用前台执行器。
workflow_schedule_recurring_run.go: 显式前台创建独立任务，核验后停人工；顺序首启可收窄至第一槽后退出。前台进入等待前核对原任务配方，领取与派发时重验；顺序模式在实际派发前再次复核前序验收；显式续跑仅核对已验收前缀并执行一个未领取的未来槽位。不安装、接管、补跑或替人验收。
workflow_schedule_consent.go: 锁内重验一次性确认并持久化，提供只读确认查询和精确撤销，不派发。
workflow_schedule_dispatch.go: 锁内复验到期时隙并唯一领取；冷读待对账，不产生运行。
workflow_schedule_wake.go: 在显式前台命令中等待、重验作用域并一次派发，无后台任务。
workflow_schedule_wake_status.go: 只读检查一次性时窗与领取事实，不启动、不证明任务仍可执行。
workflow_schedule_watch.go: 显式前台进程有界观察一条登记，取消和退出不派发、不保存计时器。
workflow_schedule_launch.go: 专用单次派发重验领取及授权，仅启动首个 Worker。无后台接线。
workflow_schedule_reconcile.go: 以领取派生身份复核任务归属、工作流链与实际 Run。
workflow_schedule_continuation_run.go: 独立显式入口按冻结范围尝试检查及复核，开始前复查回执，不复跑。
workflow_schedule_continuation_consent.go: 以实例、工作区锁重核首步后续推摘要，只保存或撤销独立回执。
workflow_schedule_continuation_preview.go: 只读绑定已结算首个 Worker 与固定程序检查和独立复核范围，不授权或推进。
workflow_schedule_detail.go: 分开读取确认、领取与 Run 事实，不展示确认摘要。
workflow_schedule_catalog.go: 按工作区分页展示冻结调度登记，不携带授权或运行状态。
workflow_schedule_check.go: 与当前配置和完整审阅锚点比较。复核不启用调度。
workflow_schedule_registration.go: 锁内核验审阅锚点，只写独立调度草案库；读不创建库。

workflow_store.go: 连接能力 SQLite 叶子与制品。任务时间线复用同批原事件与链投影核验。
workflow_verify.go: 冻结脚本、验收合同与目标版本。程序验证复用原授权、沙箱及恢复入口。 决策交付专属创建媒体拒绝旧脚本/模型恢复。 两个版本专属创建媒体拒旧脚本和模型恢复。
workflow_project_verification_pair.go: 显式原已审 Task、冻结 Git 投影与双命令审批；旧 Issue 模式与普通本地项目模式分离，持久化领取后独立执行两个受限验证命令，精确收束和清理，不自动授权、完成 Task 或启动模型。
workflow_project_verification_pair_local.go: 普通本地项目显式准备、审阅与保存普通任务计划；冷读源类型和原 Task 修订并重验完整 Git 基线，不伪造 Issue、不赋予通用投影执行权限。
workflow_project_verification_pair_local_test.go: 普通任务的本地来源、计划审阅及角色、修订、Git 基线错配回归，含索引缺失但制品留存拒绝；不启动实际程序。
workflow_project_verification_pair_reservation.go: 同一工作区租约内完整核对有界历史领取及结算证据，拒绝未决、缺失或损坏证据与不同 LaunchID 绕过；不自动恢复或重派。
workflow_project_verification_pair_reservation_test.go: 以隔离合成领取和原始制品验证未决、错误历史、合法结算与容量边界；不执行真实项目。
workflow_project_verification_pair_test.go: 合成领域、审批、独占领取、证据边界及不确定结果的回归，不证明实际 Docker 运行。
workflow_project_verification_pair_review.go: 只读核对原领取、独立两结果/原始输出制品、原任务标准与只读计划，不创建权限或完成任务。
workflow_project_verification_pair_status.go: 显式选择领取和原计划摘要，完整双读原私有索引及历史领取/结算制品；区分未观察、未决、已结算或不可用，不核当前项目或判断进程/容器活性，不产生权限。
workflow_project_verification_pair_status_test.go: 新独立合成 SQLite/制品与实际 CLI 状态入口回归，无 Docker、Provider 或真实项目执行。
workflow_project_verification_pair_review_test.go: 纯合成证据回归，未知/缺失/错锚/截断/失败关闭，不证明实际运行。
workflow_project_verification_pair_e2e_test.go: 显式 opt-in 既有本地精确镜像中的合成 Git 工作区双命令实际验收与反例；不拉镜像、访问生产或完成 Task。
workflow_local_project_verification_pair_e2e_test.go: 显式 opt-in 普通无 Issue 合成任务、精确本地 Git 基线的实际双命令验收与错误运行时身份在领取前拒绝；不拉镜像、不访问生产或完成 Task。
workflow_verification.go: 连接 Worker、Program、独立审查与报告制品。所有阶段核对同一工作区版本。
workflow_verification_test.go: 通过真实工具验证程序证据、隔离审查及报告重放。
workflow_verification_report.go: 用 verification 计算范围和验收结论。根包保留多版本研究来源与报告摘要。
workflow_verification_report_test.go: 回归缺失证据和独立发现不会产生错误通过。

task_projected_run_view.go: 纯核对初始投影视图元数据、审阅计划和独立代次，不接入执行。
task_projected_preview.go: 使用既有锁，临时核对冻结副本，清理后只返回绑定摘要；不接入执行。
task_projected_receipts.go: 核对投影阶段的独立前后观测及冻结锚，纯离线且不验证来源或授权。

task_projected_event_ref.go: 仅离线核对绑定独立事件位置及视图的六份投影回执引用，不注册或写入事件。
task_projected_receipt_artifact.go: 核对六份规范投影回执制品与预先确认的链，不证明来源或授权。
workflow_worker_decision_handoff_v1.go: 明确原 V2 成功研究 Journal/输出与待 Writer，审阅并持久问题、非授权提案及追加替代，冷核原三事实；不接收、消费、派发、验收或改变旧模式。
workflow_worker_decision_delivery_v1.go: 独立 schema5 合成 MiniMax 审阅、同一 active Host 两根及唯一原 Ask，冷验真实来源；不批准或恢复。 创建、派发及冷查固定完整 LaunchReviewDigest（明确原准入决定/证据、D1/D2 和额度），不借当前其它审阅。
workflow_worker_decision_delivery_provider_v1.go: 专属真实逻辑/物理请求摘要、唯一发送及角色语义，复用原无重试传输；不授权。 仅新模式闭合拒绝分类，未接受响应不保留正文/摘要/工具ID；旧 pilot 不变。 新模式标准非角色 Anthropic 停止原因闭合固定码，未知仍通用；不改变正常 end_turn/tool_use、预算与重试限制。
workflow_worker_decision_delivery_run_v1.go: 新 RunLink、原全绑定/派发屏障、真实 Journal 及物理制品/Ask 证据；不复用旧 codec。
runtime_host_decision_through_review_v2.go: 新模式独立 Host 授权与完整绑定，复用既有宿主和锁；不放宽原模式。
workflow_worker_decision_through_review_approval_v2.go: 同一活动宿主上的两次真实原 Ask 独立精确审批，重新核验原始事实并提交意图；只调用原执行入口一次，拒错配、停止和重试。
workflow_worker_decision_through_review_v2.go: 新独立 schema6 同宿主两根、决策交付、原 Writer/Program 两次独立审批及独立 Reviewer，专属冷读核验；止于待人工验收，不完成 Task 或推进 Goal。
workflow_worker_decision_through_review_run_v2.go: 新版本专属领取、绑定、真实派发和原始 Run Journal 证据，按角色和请求序号核验。 新高预算或旧低预算按实际独立冻结 Provider 审阅和创建摘要校验原物理响应累计额度，不把字节上限与生成 token 混同。
workflow_worker_decision_through_review_provider_v2.go: 原无重试真实请求路径的角色和序号约束；第二次请求仅使用同一 Run 实际工具结果，不授权。 高预算只放宽新显式生成 token 限额，原可见正文、工具参数和固定验证字节边界、角色及停止条件保持原样。
workflow_worker_decision_through_review_evidence_v2.go: 实际唯一标记、固定程序验证、独立审查和冷读证据；以原日志与制品核验，不以报告替代事实。
task_goal_decision_delivery_bounded_v3.go: 新 schema7 专属 Task/Goal 当前快照、只读准备及精确准备和挂接；与旧验收、Goal 推进和 Memory 分隔。
task_goal_decision_delivery_bounded_acceptance_v3.go: 独立 schema7 明确人工接受与单次 Task 完成 CAS，冷核原29事件、五个 Run、两槽 Grant、关闭宿主和确切报告；原 Goal、工作流、Grant 与运行事实不变，不自动推进或授权。
workflow_bounded_operation_grant_v2.go: 原生同进程有界同意审阅与不透明一次性句柄合同；不接受通用前端布尔值或旧审批作为来源。
workflow_bounded_operation_grant_v2_darwin.go: Darwin 专属同进程 Host 准备及限时同意控制器、精确挑战/签发/撤销、原始物理 Grant 与当前 Task/Goal/Host 校验；消费短门在未知结果时停止，不复用旧授权。
workflow_bounded_operation_grant_v2_unsupported.go: 非支持平台明确拒绝原生有界同意及运行入口，不回退通用授权。
runtime_host_bounded_close_v1.go: 专属原生限定 Host 在已存在物理 dispatch gate 内先核对生命周期取消标记再独占关闭；迟到停止或不可信锁失败关闭，不进入任务/权限。
runtime_host_resident_v1.go: 居留宿主仅独占登记原准备意图、派发尝试和执行器返回；不发放授权或推断 Task/Goal 终态。
runtime_host_resident_budget_darwin.go: 驻留准入按请求独占写入发送意图。Worker 与两次准入共用冻结输出预算。
runtime_host_resident_budget_darwin_test.go: 离线核对预算、断线不重派与意图损坏。
runtime_host_resident_minimax_probe_darwin_v2.go: 两次准入用量与发送摘要绑定到严格回执。旧回执不授予新执行权限。
runtime_host_resident_minimax_v1.go / runtime_host_resident_minimax_darwin_v1.go / runtime_host_resident_minimax_transport_darwin_v1.go / _unsupported_v1.go: 独立 Darwin 有界居留试点，私有保留和原始工作区/宿主/Worker 绑定，显式准入与单次发送回执；不自动恢复、重发、推进下游或验收。
runtime_host_decision_through_review_bounded_v3.go: 新独立 Host ownership/专属有界授权句柄和实际工作流启动绑定，不注册普通控制或自动启动。
workflow_worker_decision_through_review_bounded_v3.go: 独立 schema7 双根、决策、固定双槽审批与独立 Reviewer，停待人工验收，不完成 Task/Goal、注入 Memory 或自动派发。
workflow_worker_decision_through_review_bounded_run_v3.go: 新媒体专属真实 Run 领取绑定和原物理请求回读，保留原派发与资源界限。
workflow_worker_decision_through_review_bounded_approval_v3.go: 原始 Ask、现时原 Policy、同一 Grant 槽与持久消费事件、Workflow 意图和 Core 入口精确绑定；短门内重核期限、撤销及回执，不重试或回退。
workflow_worker_decision_through_review_bounded_evidence_v3.go: 实际独立 Run、原始标记、固定验证及 Reviewer 的冷读；核对 Task3、Created、Grant 和两种新审批来源，不以报告替代事实。
task_goal_decision_delivery_acceptance_v3.go: 独立明确人工判定与单次 Task 完成 CAS，重核原头、实际报告、宿主关闭、标记和原 Task/Goal；保留 schema6 的 29 条事件与原 Goal 行，完成后专属冷读，不使用通用完成入口、不自动派发或接受下一项。
memory_task_decision_through_review_v3.go: 仅从专属已接受冷读重核当前原现场和明确选定来源，生成有界、可过期、非授权来源元数据；不写 Memory、不注入上下文、不宣称实际经验收益。
memory_task_decision_through_review_experience_v1.go: 仅专属已接受固定标准的有界制品登记、撤销和明确一次性无工具旁路前情；一小时从原审查终态起算，不进入通用记忆、任务/Goal 验收或任何授权。
workflow_builder_agent_team_v1.go: 独立本机合成双根 Agent Team：严格动态 DAG、私有投影独立 Run、只读实证、一次性领取与专属冷读等待人审；不装配真实 Provider、不接普通工作流或 Task、不授予权限。
runtime_host_resident_owner_darwin_v1.go、runtime_host_resident_owner_types_v1.go、runtime_host_resident_owner_unsupported_v1.go: 宿主独占租约、实际出生身份及固定 inode 的恢复观察；结算仍需原 Journal 审阅，不授予派发或转移权限。
workflow_bounded_operation_grant_v1.go: 未来任务限定操作清单的私有审阅、实际待批事实与授权槽使用审阅接缝；不接线既有审批生产者、不执行工具、不把来源声明当成已认证用户或 Core 授权。
workflow_worker_decision_delivery_v1_test.go: 合成无网络角色/物理顺序/语义反例。 纯合成稳定拒绝码、不可重试及零语义结果。 512/1024 原有效边界、超限与标准/未知停止原因固定码，不输出未接受语义。
workflow_worker_decision_delivery_isolation_test.go: 纯合成声明验证决策交付专属归属、负向历史、通用控制及旧记忆资格隔离，不执行实际 Run。
pilot_probe.go: 先核配置再独占领取的显式探测和历史回执核验。
pilot_provider.go: 专属模型客户端与按角色计数的物理回执。
pilot_team_replay_test.go: 合成团队离线驱动与原十五槽回执冷读。
pilot_team_transport_test.go: 四独立准入、十五个一次性物理请求槽、动态双根/审查的真实 Run 与冷读。
queue_lock_unix.go: 通过 flock 独占本地队列。
queue_lock_windows.go: 通过 LockFileEx 独占本地队列。
rework_test.go: 回归自动返工的强制停止条件。
role_test.go: 核对默认和显式角色、旁路空目录、观察摘要与资源释放。
runtime_host_control.go: 保留宿主控制的应用入口及原回执类型。
runtime_host_parallel_v2_quiescence_lock_unsupported.go: 不支持静止观察锁时明确拒绝。
runtime_host_resident_minimax_unsupported_v1.go: 不支持该驻留模型后端时明确拒绝。
runtime_host_task_parallel_v2_desktop_input_unix.go: 本机所有者、权限和单链接核对。
runtime_host_task_parallel_v2_desktop_input_unsupported.go: 专用 detached V2 读取明确拒绝。
studio_workflow.go: 桌面构建、审批和验收共用的只读数据与校验。
studio_workflow_test.go: 验证交换、篡改、错误引用与配置扩权时拒绝展示。
task_evidence.go: 限定同一状态目录与工作区，只向 verification 传入受限的制品读取函数。
task_evidence_test.go: 核对零变更验收和绑定漂移拒绝。
task_goal_continuation_scope_unsupported.go: 不支持对应目录身份核验时拒绝续办。
task_goal_decision_delivery_scope_unsupported.go: 稳定的明确不支持错误，绝不尝试其它目录或身份。
task_goal_parallel_batch_prepare_v1.go: 一次真实 Task 准备 CAS 与专属只读冷定位；不创建工作流、Host 或 Run。
task_goal_parallel_batch_v1.go: 独立版本的双任务冻结审阅、规范清单交接、未准备草案冷读与唯一首项审阅。
task_projected_status.go: 仅从冷状态复核已保存的投影计划。
task_test.go: 验证任务创建时的验收检查身份。
workbench.go: 向界面层暴露标准检查身份，不暴露工作台执行实现。
workflow_builder_fixed_pair_state_unix.go: 规范路径与冻结目录身份的摘要，不保存路径。
workflow_builder_fixed_pair_state_unsupported.go: 没有可核目录身份时拒绝。
workflow_schedule_recurring_next.go: 冷读核验的历史验收前缀、首个可审阅未验收位置与只读唤醒键，不回显确认摘要。
workflow_worker_decision_handoff_v1_test.go: 实际成功双根 Journal 上的 Q/D1/D2 持久链、冷进程复查及失败关闭。
workspace_dir_unix.go: 工作区目录保留原哈希前缀。
workspace_dir_windows.go: 工作区目录替换哈希中的冒号。

[PROTOCOL]: Update this header on change, then check AGENTS.md
