# studio/frontend/src/workbench/
> L2 | Parent: ../../../../AGENTS.md

工作台组件消费 desktop 门面。Workflow 历史来自 App；对话草案经用户显式确认。

AGENTS.md: 工作台入口与成员。
AttentionHome.tsx: 汇总工作区审批、异常与个人清单。只跳转和展开来源。
AttentionHome.test.tsx: 核对审批去重、刷新失败与会话跳转。
attention.css: 工作台主题下的宽屏双栏与窄屏单栏。
CapabilitySettings.tsx: 可选能力发现及工作区设置。 六类读取与导航计数共用快照口径，读取失败不显示零条或旧记录。
ChangesReviewPanel.tsx: 工作区变更及文件查看；差异正文按工作区、范围及最新请求绑定。
CommandPalette.tsx: 工作台命令查找与界面路由。
DiffViewer.tsx: 展示已取得的文件差异。
FilesPanel.tsx: 文件树与文件预览。
OpenLocationIcon.tsx: 对接宿主打开位置的图标。
ProviderSettings.tsx: Provider 配置、准入与模型选择。
QueuePanel.tsx: 持久队列列表及显式动作；切换工作区丢弃旧列表，仅最新读取可更新列表及反馈。
RecoveryPanel.tsx: 普通 Run 的另行对账及终止表单。
SessionRecallRail.tsx: 会话召回导航；标题锚点按 Markdown 源行定位，键盘跳转使相应正文获得焦点。
SessionRow.tsx: 会话列表操作。为可见运行状态和当前项提供语义；窄窗口打开会话后由主工作台接续键盘焦点。
SidecarWorkbench.tsx: 标签容器。以主 Run 身份装配旁路面板，为任务证据跳转提供具名焦点目标。
SideDiscussionPanel.tsx: 旁路历史、独立取消和原文片段确认。
sideQuestionDrafts.ts: 当前窗口的有界旁路问题草稿，按精确动作回执清对应快照。
RuntimeHostObservationPanel.tsx: 针对已选 Run 手动读取持久阶段和待结算操作证据；不推断独立 Host 状态。
ContextInspectorPanel.tsx: 按需展示不含正文的上下文用量和覆盖证据。
ContextPinPanel.tsx: 显式操作主运行的 Pin，按事件标记活动项。
ContextCompactionPanel.tsx: 仅预览安全关闭范围，再显式确认锚点并展示排队回执。

ContextRecallPanel.tsx: 按需查询可见历史，本页可按任务或答复筛选并查看事件来源；翻页失败可由原游标重试，不额外读取或发送给模型。


sideDiscussion.css: 旁路问答、选段、回执布局。
ScheduleCatalog.tsx: 工作流页中的只读调度登记，按用户请求加载与分页，不推断执行状态。
ScheduleDetail.tsx: 按需展示授权与执行证据；仅跳转本次核验返回的首步或当前 Run，不把确认或领取当作运行。
ScheduleContinuation.tsx: 单条登记的独立授权，确认不启动；另行续跑动作复用工作流审批。
ParallelV2StatusPanel.tsx: 只读投影已核验并行 V2 节点、结算与来源锚点；来源不足不提供普通控制。
ParallelBatchV1StatusPanel.tsx: 只认批次保留标识作负向保护，生产批次核验未接通时明确不可用，无合成约束或执行入口。
PreparedTaskBindingPanel.tsx: 按明确修订查看已绑定的冻结定义及责任步骤，不启动或确认。
SavedTaskPlanReview.tsx: 独立查看已保存计划及前置条件；可显式准备但不开始运行。
PlannerCandidateReview.tsx: 原计划旁边审阅用户提供的有界候选，不接保存或执行。
RecurringAutomationPanel.tsx: 同页展示已审阅配方与可选冻结草案，管理精确时隙授权，分开审阅和明确确认前台运行，查询与取消不替代时隙事实；点击结果时重新核验后跳转到同工作区的任务。
TaskPlanReview.tsx: 展开查看确定性计划；按用户确认保存确切草案，不启动任务。
GoalHandoffBuilder.tsx: 仅原生选择、固定并排序已有任务与已保存计划修订；生成内存交接后由操作者另行只读核验；仅当前已核验的初始交接可显式查看原文，重开时须另行核验。
GoalHandoffPanel.tsx: 显式选择本地目标交接并重新核验，显示当前阻塞、复查线索、标准覆盖；可指向当前已核验待对账任务，由任务详情重新核对；原生显式按同一交接核对尚未轮到的计划锚点；完成批次可显式复查只读续批草案，预算仅建议，不审批或执行。
TaskCreatePanel.tsx: 显式冻结新任务目标与验收标准；未知创建回执不自动重试，目录核验后才可定位，不启动任务。
TaskCenter.tsx: 并行绑定与实例不回落旧线性、来源不足明确不可用；在前台同步工作区 Task 目录，支持按任务标题或有来源的标识检索；只用关联 Run 和 Workflow 持久事实展示进度、阻塞与下一步；待关注与详情采用同一失败口径，新增失败项须主动选择才读取详情；不把返工复核误标为终止，不以旧手工运行覆盖已绑定工作流，已结束任务的关联工作流仅提示复核历史；人工验收队列仅显示当前明确的验收门，不把下一项自动选为决策对象；手动选中的任务不因筛选或目录刷新被其他详情替代；控制复用现有门面，创建后只在当前目录回读确认时显式定位，周期与目标待对账跳转只打开精确目标；目标待对账跳转只显示该运行重新读取时的记录，不提供实例或任务控制。
taskWorkbench.css: 任务中心的局部状态、进度与证据折叠样式，复用双主题 Token。
DecisionThroughReviewAcceptancePanel.tsx: 仅原生显式提供非密钥冻结包，冷核同一报告、五个 Run 锚点；明确验收只完成原 Task，不调用普通控制，未知回执仅重新冷核。
TaskRecurringReviewAcceptance.tsx: 默认关闭的原生前台手动验收提示，只在本次验收成功后单独冷查一次，按任务修订和系列失效，不提供运行控制。
TaskTimeline.tsx: Task Center 按需读取任务历史。分页显示来源缺口和原 Run 证据入口，显式区分键盘与指针导航。
TaskContextPanel.tsx: 展示指定 Task 的只读摘要。已核验 Run 可跳转。
UsageView.tsx: 从宿主读取用量并展示。
WorkflowChatCards.tsx: 展示模型草案及权威实例步骤；保存需要用户动作。
WorkflowInstanceControls.tsx: 并行保留标识不提供普通控制；用链头、Run 和操作身份提交控制。提交中的审批暂时隐藏控制。
BuilderModelAttemptStatus.tsx: 查询唯一模型尝试及最小节点摘要，不恢复和重发。
BuilderDataSeriesStatus.tsx: 展示明确文本周期的已核验回执和进程状态，可明确取消但不恢复。
WorkflowBuilderDataRun.tsx: 按冻结版本和显式粘贴素材预览、确认并执行本地文本运算，不启动任务。
WorkflowBuilderArtifactModelInput.tsx: 独立审阅制品来源及实际模型发送内容，不借用本地许可。
WorkflowBuilderArtifactInput.tsx: 明确核对已保存制品与目标根节点，只确认本地处理。
WorkflowBuilderModelData.tsx: 单独展示模型实际接收内容，明确确认后才处理一次。
WorkflowBuilderDataSchedule.tsx: 单独预览和确认有限周期；启动请求不是逐槽结果。
WorkflowBuilderRehearsal.tsx: 选择已预览时隙及逐步骤假结果，展示模拟状态。
WorkflowBuilderReview.tsx: 复核候选并冻结版本，连接独立的 Agent 审阅入口及排期预览。
WorkflowBuilderCaseAssignment.tsx: 单事项双角色只读表单，显式带入仅复制普通图和目标，必须经原编辑器独立审阅。
WorkflowBuilderAgentSeries.tsx: 预览、确认、取消有限前台周期和查看已核验槽结果。
WorkflowBuilderAgent.tsx: 确认单次 Agent 出站范围，展示结果并导航至已记录的 Run。
WorkflowsView.tsx: 浏览定义、权威历史与自主 Task。用跨视图提交状态屏蔽同一审批。
WorkflowVerificationSummary.tsx: 投影逐标准报告、覆盖与可追溯 Run。
composerContext.ts: 将显式引用组织成当前输入。
workflowConversation.ts: 校验草案形状并按 App 状态展示执行。
DecisionBoundedConsentPanel.tsx: 独立原生同意清单与明确请求、只读状态、取消及撤销；精确座标、过期/未知失败关闭，同意清单本身不启动；专属操作由独立面板负责。
DecisionBoundedRunPanel.tsx: 显式原 Host 冷查、同进程一次启动/停止；不推断存活，未知不得重试。
DecisionBoundedAcceptancePanel.tsx: 独立原关闭宿主专属报告查证和明确 Task 完成选择；仅冷核未知回执，不推进 Goal。
DecisionBoundedConsentSummary.tsx: 独立渲染两槽原范围及只读回执，畸形状态不显示授权，不提供操作控件；签发非实际执行。

DecisionBoundedPreparationPanel.tsx: 既有已审准备包、明确 Task2 CAS 与冷查；独立带入原冻结启动包，不准备 Host、不认证、不运行。

[PROTOCOL]: Update this header on change, then check AGENTS.md
