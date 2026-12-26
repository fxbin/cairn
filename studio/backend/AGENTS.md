# studio/backend/
> L2 | Parent: ../../AGENTS.md

桌面桥接把绑定调用转换为 App 用例。工作流数据与受限配置校验经 App 提供。禁止直接导入 Runtime、Core 或能力实现。
App 拥有运行、持久任务和工作流事实。
控制器保留进程内取消句柄。桌面视图与运行控制共用 App 存活观测。

AGENTS.md: 后端职责与文件入口。
api_attention.go: 从默认个人根只读关注清单。拒绝路径输入和服务模式。
api_attention_test.go: 在隔离用户根核对两种构建的读取边界。
api.go: Wails 门面与装配。工作区和运行历史通过 App。
api_files.go: 桌面文件选择、查看与受控操作入口。
api_hooks.go: 桌面生命周期与轻量钩子偏好。
api_provider_review.go: Provider 配置与审阅绑定入口。
api_runtime_host_observation.go: 读取当前工作区中既有 Run 的 Host 观察，不启动或接管。
api_runs.go: Run 发起、恢复、对账和证据绑定。
api_schedule_detail.go: 显式读取单条调度登记的确认和对账事实。
api_schedule_continuation.go: 显式预览、确认和撤销独立续跑授权，不经过执行控制器。
api_recurring_schedule_start.go: 经精确首启审阅复用已审核周期前台执行器，观察与取消仅限当前进程。
api_recurring_schedule.go: 传递固定配方及可选冻结草案的有限周期授权，支持预览、确认、查询、撤销及只读首启范围，无启动。
api_goal_draft*.go: 仅原生 Studio 复用已验收交接的 App 续批只读草案，预算为十进制字符串；HTTP 后端拒绝，不接触执行入口。
api_goal_handoff.go: 在当前工作区重新核验有界交接正文，只读展示目标任务进度和标准覆盖；后续计划锚点核对仅允许原生绑定。
api_goal_handoff_builder.go: 仅原生组建并复核有序既有目标任务交接；请求只含当前工作区与固定修订，交接只返回内存正文。
api_task_planner_candidate.go: 对比精确任务及当前模板基线，候选只读。
api_builder_artifact_model_input.go: 显式另行确认制品数据进入原生准入模型，默认关闭。
api_builder_artifact_input.go: 将明确可核验制品绑定为一个本地根输入，不接模型或调度。
api_builder_model_artifact.go: 明确保存和冷读已核验的模型产出制品，不调用模型。
api_builder_model_attempt.go: 显式记录或冷读最小模型尝试，查询不依赖模型连接。
api_builder_model_data.go: 原生独立命名预设，先明确预览接收方和两条文本消息，再同步运行。
api_builder_agent_series_run.go: 按独立确认启动前台有限周期，观察与取消仅限当前进程和工作区。
api_builder_agent.go: 独立原生预设下复核并显式启动一次 Agent 工作流，返回持久事实。
api_builder_data_run.go: 为冻结版本接入实际文本运算与可选摘要回执，不启动 Agent 或排期。
api_builder_data_series_run.go: 明确确认有界时隙，接入桌面同进程取消和观察，不补跑。
api_builder_data_series.go: 冷读当前工作区明确数据周期的结果，裁剪领取键与配置。
api_recurring_slot_result.go: 仅冷读核验实际周期时隙结果，不启动或重试。
api_schedule_continuation_run.go: 用户另行触发的显式续跑，沿用桌面运行事件与 App 审批。
api_schedule_catalog.go: 只读调度登记目录，不接执行和授权。
api_task_prepared_review.go: 查询选定任务的冻结工作流和实例，不允许指定其他状态根。
api_task_plan_start.go: 用户再次确认才提交首启，复用持久事件并拒绝重试。
api_task_plan.go: 从 Studio 预览、保存和复核计划；显式准备只写绑定，不创建 Run。
api_task.go: 任务查询与控制绑定。时间线分页复用 App 的工作区和来源校验。
api_task_decision_acceptance*.go: 原生 macOS 明确冻结非密钥验收包与同一 Task 的专属报告/完成回执；不读默认配置或凭据，HTTP 拒绝，不接普通控制。
api_task_recurring_review.go: 验收回执仅登记一次原生内存观察；独立前台读只核对下一槽，不附带领取或运行控制。
api_workflow_builder_source_review.go: 明示来源与目标，按相同发送范围单独请求候选；原生显式开启已准入预设，默认无来源。
api_workflow_builder_candidate.go: 有界普通候选、显式双角色只读预览和独立摘要保存，预览模式不能走保存。
api_workflow_builder_rehearse.go: 显式虚拟时隙和假结果的只读演练，不执行、不审批。
api_workflow_builder_review.go: 只读展示冻结草案和排期时隙，不携带领取键或执行入口。
api_workflow.go: 保存、预演和读取 App 模板修订。旧偏好只供导入。
api_workflow_memory.go: 项目规约与记忆绑定入口。
bridge_contract_test.go: 回归桥接调用和兼容字段。
bridge_event_test.go: 回归跨运行事件路由与隔离。
desktop_test.go: 回归桌面绑定、状态和权限。
display_test.go: 回归终态、时间和内容展示投影。
doc.go: 桌面包的信任与依赖边界。
errors.go: 将 App 和端口异常映射为稳定错误码。区分过期审批、审批占用和对账占用。
file_tree_bfs_test.go: 回归文件树遍历边界。
files.go: 工作区文件视图、编辑与 Diff 操作。
helpers.go: 配置装载、作用域和审批请求映射。
open_location.go: 原生编辑器与位置选择。
prefs.go: 维护最近项目、会话、钩子和旧模板元数据。
provider_setup_regression_test.go: 回归 Provider 配置与验证。
queue.go: 待处理任务的桌面入队与确认桥接。
review_regression_test.go: 回归恢复、工作区和会话行为。
run.go: 转发 Run 事实与命令存活刷新信号。跟踪取消与 Steering。
service.go: Wails 绑定门面。
service_side_discussion.go: 旁路历史、独立取消及片段合并通过 App。
types.go: Wails 请求、回执和共享事件形状。
workflow_runtime.go: 创建实例后调用 App 推进。投送持久状态和 Run 通知。
workspace.go: 规范化工作区路径与只读信息。
api_native_bounded_consent.go: 只接真实 App 同进程 Host 和固定新 schema7 非密钥包的审阅、准备、请求、状态、取消及撤销；未知结果只读，不重复；同意桥不负责启动。
api_native_bounded_run.go: 独立原生精确签发后单次显式启动；应用生命周期取消、原 Host 停止与关闭回执、冷核可信待人审证据，未知回执不重试、不复活权限。
api_native_bounded_acceptance.go: 专属 schema7 冷核原报告与 Task4 CAS，未知仅冷读，不结束 Workflow 或推进 Goal。
api_native_bounded_consent_native.go / api_native_bounded_consent_unavailable.go: 真实原生组合与不支持平台明确拒绝；不暴露认证真值、回调或不透明授权对象给 Wails 前端。

api_native_bounded_preparation.go: 只读既有合成 Task1/Goal1 原审阅、一次 Task2 CAS 及冷核冻结启动包；不创建 Host、认证或模型请求。新进程冷查不恢复授权。

api_context_recall.go: 只读桥接单 Run 和同会话前驱的可见历史检索。
api_context_pin.go: 暴露主 Run 显式固定、查看活动元数据和撤销，不传出制品路径。

api_context_compact.go: 桌面只读预览及明确双锚／前缀确认，提交只返回排队标识。
api_goal_draft.go: Studio 只读下一批任务简报，不透出 Run 凭据或可执行命令。
api_goal_draft_native.go: 允许原生绑定读取目标续批草案和个人关注清单。
api_goal_draft_server.go: 在后端禁用原生专属草案和个人关注清单查询。
api_task_decision_acceptance.go: 专属实际冷核报告与 Task 完成回执，不提供普通运行或其他 Task 的控制。
api_task_decision_acceptance_native.go: 原生专属团队验收桥可用性。
api_task_decision_acceptance_unavailable.go: 在不可用平台关闭原生团队验收桥。
api_task_recurring_review_native.go: 仅原生的手动验收后提示开关。
api_task_recurring_review_server.go: 关闭原生专属的周期验收后提示。

[PROTOCOL]: Update this header on change, then check AGENTS.md
