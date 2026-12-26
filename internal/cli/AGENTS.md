# internal/cli/
> L2 | Parent: ../../AGENTS.md

命令分派与输出。业务入口调用 App；JSON stdout 仅输出 NDJSON。

## 成员

command_runtime_host.go: 操作者在独立进程中明确首启一个已准备且有硬上限的本机任务；沿用 App 核验、退出状态与信号，不安装服务或自动续跑。
command_runtime_host_goal.go: 显式目标单任务手动宿主首启，先只读定位原未挂接准备绑定，再复用原控制和 App 目标首启；不接管或重试。
command_runtime_host_attend.go: 固定本机终端范围连续显式首启，每轮提示独立，不排队、不接管；不确定时停止。
command_runtime_host_resident_darwin.go: Darwin 显式居留首启原准备任务，固定自身程序及私有 READY/GO/ACK 握手，独立会话，未知停止；非 Darwin 入口失败关闭。
command_runtime_host_service.go / command_runtime_host_resident_darwin.go: 显式专属居留 MiniMax 审阅、准入、保留及原 Worker 首启；单次独立物理发送，未知不重试，非 Darwin 拒绝。
command_runtime_host_service.go: 可由本机操作者独立运行一个原有首启任务；先登记原选择再公布控制标识；首启前同步核对已写停止请求，之后由原观察器处理；关闭回执写失败时不返回成功，原非零退出原因优先。
command_runtime_host_supervise.go: 实际运行与只读预检共用整批检查，已知受阻时不开宿主；单次有限运行调用方明列的一次性任务，停止与下一项入场有同一私有门；本地回执不作为恢复或派发凭据。
command_runtime_host_service_wait.go: 只读等待原宿主关闭回执，限定时长并拒绝目录身份漂移；可用 --json 区分已见关闭回执和到期未确认，不推断进程或任务结果。
command_runtime_host_service_status.go: 冷读精确宿主控制回执及原单任务选择。--readback-slot 根据已尝试槽导出原任务与工作流的查询参数，不加载配置、执行命令或推断进程活性。
command_runtime_host_recovery_status.go: 显式冷读原命令恢复证据，不输出证据正文、不新增权限。
command_runtime_host_observation.go: inspect 的本机窄视图；保留原操作锚点和观测证据。

AGENTS.md: 模块职责地图与成员入口。
command_benchmark_experience_observations.go: 从一张回填表或两份单臂声明生成比较器可用观测 JSON，不声明是真实运行。
command_benchmark_experience_review_sheet.go: 从冻结计划导出普通评审表，或用专用映射编号虚构审阅材料、还原复核者的声明；--progress 仅列普通表缺填位置，配合 --arm 可只查对应的单臂声明，与固定私有映射配合时只列缺填的匿名票号，不披露决定、不评分；不提供外部分发。
command_benchmark_experience_recall.go: 仅对显式选择的来源做只读关键词召回，按需展示匹配的已验收标准，不注入模型。
command_benchmark_experience_prepare.go: 用任务坐标或导出来源准备对照，选择外部建议文件或已验收标准，输出冻结计划 JSON 和精确文件摘要，不写入工作区状态。
command_benchmark.go: experience-source 提取已验收任务的指定通过标准证据锚；compare-experience 对照显式工作区中已验收任务与两臂本地声明（接受既有观测、普通或匿名评审回填表、或配对声明），仅计分，可按需展示两臂的错荐与漏荐；不验证执行、不写入状态。 其他子命令：benchmark 与评测集冻结子命令。
command_memory.go: memory 系列子命令。
现有 task get 可显式查询单任务的记忆有效状态，不影响默认读取。
command_memory_capture_task.go: 只读预览从已验收任务捕获审查 Run，经摘要确认才落库。review-task 可手动查询一项历史标准，可仅核对已有摘要不显示正文，也可显式复核后查看。
command_memory_candidate.go: memory candidate 生命周期子命令。
command_memory_promotion.go: 晋升、沙箱激活与遥测。
command_memory_store.go: 记忆捕获、检索与派生检查。
command_workflow_memory.go: 已人工验收的 Agent 工作流单节点记忆来源预览及显式捕获。
command_resume_run.go: resume / run 子命令、参数规范化与显式新建可续跑会话。
command_app_scope.go: 集中持久任务和工作流的作用域参数。
command_task_issue_source.go: `task create` 可选整组 `--issue-repository fxbin/cairn --issue-repository-id 1339594836 --issue <编号> --issue-id <数据库 ID> --issue-revision <sha256:...>`，五项各一次，数字为无前导零的正十进制，摘要为非零 64 位小写十六进制。只登记操作者提供的来源，不取远程正文，不核实归属，不与 `--autonomous` 合用，不代替计划审阅和人工验收。省略整组保留旧任务格式。
command_task_issue_binding.go: delivery-check 可选整组 --issue-repository、--issue、--issue-revision、--task-revision 和 --plan-digest，另可用 --expect-binding 比对既有候选摘要。显式加入 --issue-repository-id 和 --issue-id 时，必须同时提供 --expect-binding，才匿名复查固定仓库当前元数据。不使用远程正文，不用于投影模式或授权。
command_task_delivery.go: `task delivery-check <task-id> --head <full-sha1> --expect-seq <workflow-sequence>` 对照本地单父候选与待人工验收的已审任务（含有独立领取证据的请求限额周期任务，以及固定检查失败后完成有界返工的自主任务）。只接受显式锚点，`--json` 返回当前观察和原证据摘要。`--projected-base` 仅用于受保护文件未物化的独立检出；不改变默认全仓校验。

command_task.go: 持久任务分页、分配与自主推进；complete 可用交接文件与清单摘要限定当前项验收。`task create --autonomous` 和 `task automate` 可设 `--max-model-requests N`（正十进制整数）。默认不设；按 Worker、返工、独立审查各 Run 的 `model_request_started` 累计，失败和中断不退款。冷恢复不可改；禁用委派，不计适配器重试、Token 或金额。显示逐标准报告和 Run 锚点；task context 只读输出任务上下文投影或交接摘要。
command_task_plan.go: 一次性结构化任务的 `plan` 与 `save-plan` 可选同一 `--max-model-requests N`；上限纳入模板修订和审阅摘要，只适用于这一次前台任务，不作为调度配方。显式指定同一 `--projected-base SHA` 可预览和冻结投影范围，但不能执行。`plan-ready --projected-status` 仅对已保存投影计划核对本地锚点、配置及范围，不核验远端身份或运行副本，不改变默认输出。
command_task_reviewed_execution.go: 按精确审阅身份预检、准备或启动。Worker 与独立审查共用上述逻辑请求上限，不自动返工、不代验收，启动和恢复不能改额。
command_task_goal_start.go: 显式首启已准备的目标当前项，复用既有执行结果和退出码。
command_task_goal_worker_memory.go: 显式审阅已准备目标的单条历史参考摘要及材料摘要；另以原目标首启参数、选定标准和精确参考摘要发起单次首启，不读取正文、不代替原准备或审批。 --replanned-from 仅核验最后一项未启动的等位替换，要求已验收前缀及目标标准不变。
command_task_goal_prepare.go: 将单一确切目标、清单、计划与配置的显式确认交给应用层，不运行。
目标下一项复核可显式读取前驱记忆，摘要可选作为既有准备路径的附加护栏；关闭时不读取记忆。 摘要重核后可显式读取精确匹配标准的复验清单。 可显式核对指定标准的差异并限制展示范围。
command_task_goal_fanout.go: 本地多路目标入口只核验明确列出的配置与已准备交接，不执行 Worker 或取得其他权限。
command_task_goal_handoff.go: 输出或打开单文件目标交接；review-goal-next 从交接复核当前项的准入；可用 --progress 读取逐项进度、--criteria 核对漏列的目标标准、--check-remaining 只读核对尚未轮到的计划锚点，用 --refresh-checkpoint 把原清单与最新核实的检查点输出到新文件（不可重定向至输入文件），或用 --locate-prepared 冷查已准备或已挂接未派发的绑定；--start-arguments 输出同一绑定的首启 argv 和工作目录供人工复查，不执行。 review-goal-next --predecessor-handoff 显式只读复验完整旧批及记忆来源，不授予准备或首启。
command_task_goal_criteria.go: 展示已验收子项、待处理及未列入的目标标准，区分必需与可选缺项；直接清单与交接 --criteria 均可加 --require-covered，只有必需项未列入才触发该覆盖门槛，报告仍输出，不视为验收。
command_task_goal_draft.go: 从已验收交接输出下一批本地人工审阅简报，要求单独建议的预算和显式作用域；不创建、不批准、不启动。
command_task_goal_replan.go: 默认保留范围、重排未完成后缀；显式 --extend-accepted 在整批验收后补入未覆盖标准，输出新交接，不执行。--match-plan 按固定子合同匹配唯一标准，可等位替换已验收前缀后的未启动计划或显式续批；不能混用 --item。
command_task_goal_sequence_build.go: 根据指定任务/定义修订生成清单 JSON；--match-plan 初次组批只从固定子合同精确匹配唯一目标标准，不可与 --item 混用。--handoff 可直接输出原工作区实时核验的交接文件，不再需要中间清单。
command_task_goal_progress.go: 复用续跑预览输出逐项进度，显示当前阻塞原因和基于现有记录的人工复查入口，未读取的后续任务明确标注；保留既有 JSON 字段语义。
command_task_next_preview.go: 从显式工作区、状态目录及给定清单预览下一项；可传入上次输出接续检查，不执行或宣称目标完成。
command_task_context_test.go: 验证 task context 的 NDJSON 输出、交接摘要与未找到的退出码。
command_workflow_isolated_rehearsal.go: 固定合成排练、显式保留与候选创建、独立候选冷核验、证据绑定的人审及终态收尾；不接收外部工作区。
command_workflow_isolated_rehearsal_series.go: 有限前台合成时隙，逐个确认，输出独立排练身份。 支持按批次标识只读查询。
command_workflow.go: 维护固定计划接口，分派版本化实例命令。
command_workflow_project_verify.go: 显式 local-create、local-plan、local-save-plan 分开创建普通本地任务、只读预览与精确审阅保存；必须给定完整本地 Git 基线、私有作用域和一条双检查标准，不合成 Issue，不自动保存或启动。随后 preview/run/review/status 四阶段有界 stdin v1 规范 JSON；status 仅用明确原领取+计划摘要观察历史，未决/失败/不在范围内观察到不授权重试或验收，不推断活性；原 Issue 模式字节不变，本地模式显式 local_base，逐项原审批指纹、冻结配置和任务计划锚。无配置文件、默认路径、凭据装载、自动重试或任务验收；失败检查以失败退出码报告，不支持平台明确拒绝。 本入口不引导创建目录：操作者须先明确置备与工作区双向独立、均为当前用户所有且权限 0700 的规范 `state_dir`、`state_dir/workspaces` 及 `state_dir/workspaces/sha256:<hex>` 三个目录；macOS/Linux 下 `sha256:` 是真实目录名前缀。`<hex>` 是显式 `workspace` 经绝对路径及符号链接解析后的精确物理路径字节（无末尾换行）的 SHA-256 小写十六进制，不是提交或文件摘要；可用已知规范路径在离线摘要工具中自行计算，不读取配置或凭据。空状态根不足以首次创建，本入口不补建目录、不回退默认状态。
command_workflow_recurring_next.go: 查看周期前序阻塞或下一待复核时隙；不领取、不发布授权。
command_workflow_recurring_run.go: 显式前台首启、仅运行首个顺序槽位后退出，或精确续跑一个未来顺序槽位；不接管已有领取、不跨过未验收前序。
command_workflow_recurring.go: 有限周期审阅、确认、撤销和只读结果；不启动任务。`recurring-preview` 与 `recurring-confirm` 可显式传 `--sequential`，以同一确认摘要限制 `recurring-slot-prepare` 与 `recurring-run`：前序须已明确验收，缺失或未结算时拒绝，不补跑；默认独立时隙不变。可另选 `--max-model-requests-per-slot N`，单个时隙内 Worker 和审查共用正整数上限；禁用委派，不控制系列总量、费用、Token 或传输重试。
command_workflow_builder_agent_series.go: 有限 Agent 前台周期审阅、运行和冷读退出回执；读取不装配 Provider。
command_workflow_builder.go: 只读审查候选，并按显式摘要冻结草案；可直接接收未改写的生成记录，不派发。
command_workflow_builder_agent_draft.go: 受限 Agent 草案的命名预设、离线双角度模板和显式单事项双角色分工，均只输出可独立确认的候选。
command_workflow_builder_agent_role_inspect.go: 显式冷读被冻结的一份单事项角色及模板静态上限，不读取当前配置或给出运行批准。
command_workflow_builder_agent.go: 独立审阅并显式启动冻结草案的只读 Worker；也可冷取消未派发步骤或单独回填终态回执，不调度。 单步续跑须用独立确认摘要。 状态可选只读依赖就绪波次，并显示直接前序阻塞。
command_workflow_builder_artifact.go: 显式保存已核对的本地模型产出，预览并确认后仅把选定字段交给冻结数据节点。 也支持已核验的固定脚本历史产出，不重新派发。
command_workflow_builder_fixed_pair.go: 一次性本机固定响应双根审阅、确认与回执冷读；整波未确认时可显示逐根落盘摘要；两个完整根与原固定响应文件均核对后可显式预览文本汇合，不执行下游或验收。
command_workflow_builder_fixed_join_target_preview.go: 直接核对原双根汇合与一个指定冻结根槽；仅输出身份及数据摘要，不创建绑定或执行入口。
command_workflow_builder_data.go: 明确逐根文本与冻结身份可只构造绑定 JSON 到 stdout；另行预览、运行固定文本运算，可选保存与冷读回执，无定时和 Agent 启动。 显式有界纯文本波次也可选择只记录最小回执；不启动模型。 冷读时可按节点追溯回执实际记录的阻塞链，或反查受其阻塞的后继；运行与冷读均可按最终人工门是否已就绪设置退出码，不自动验收。 可一次汇总终端人工门的实际失败和传递阻塞。
command_workflow_builder_data_series.go: 单独预览、明确启动与冷读查看有限前台数据周期，返回实测时隙的回执。
command_workflow_schedule_registration.go: 新建、读取与只读复核停用的调度登记，不接入执行。
command_workflow_schedule_await.go: 前台等待已确认的单次调度、只读唤醒判定、有界观察和对账；没有常驻进程。
command_workflow_schedule_continuation.go: 独立续推审阅与确认；只有独立 run 子命令显式执行已确认范围。
command_workflow_schedule_authorization.go: 预览、显式确认、查询和撤销一次性调度；不派发。
command_workflow_schedule_tail_opt_in.go: 管理首启前独立续跑回执，不接调度执行。
command_workflow_schedule.go: 工作流调度只读模拟；不访问持久状态或启动运行。
command_workflow_control.go: 转交绑定链头的显式控制、审批与对账。
command_workflow_definition.go: 严格解析定义草案并提交选定修订。
command_workflow_exec_test.go: 工作流执行类子命令的 CLI 接线测试：run/resume/accept 的退出码、NDJSON 输出与人工门提示，不接受任意脚本。
command_workflow_test.go: 工作流子命令的 CLI 接线测试：真实存储只读渲染、NDJSON 输出与用法约束。
display_test.go: 人类视图复用合同词表。JSON 输出保持 NDJSON。
init.go: CLI 收集配置向导输入。SetupService 校验并保存配置。
mcp.go: 显式 MCP 清单和 OAuth 入口。清单查询不连接服务器。
mcp_test.go: 验证MCP清单只输出NDJSON且不连接服务器。
package.go: 声明式内容包命令。inspect 仅核对显式来源，不加载凭据或解析安装目录；安装不执行脚本或授予权限。
promotion_metrics.go: 从冻结评测记录提取晋升指标摘要。
promotion_trust_test.go: 拒绝缺少可信验证证据的旧评测结果。
provider.go: Provider 命令分派。应用层执行探测、配置与准入。
provider_check.go: 解析探测旗标并输出结果。CheckProvider 执行业务。
provider_probe_budget_test.go: 公共探测入口核验两程共享额度和发送意图数量。
provider_check_test.go: 验证Provider两轮探测、失败关闭与证据保存。
provider_test.go: 验证Provider目录、配置、准入及Preset显式命令。
render.go: CLI 输出渲染与退出码映射。
review_regression_test.go: 回归模型筛选、内容模板与Preset安全写入。
root.go: 分发编码和助手入口，统一追踪输出错误。
usage.go: 根帮助集中列出子命令、作用域和退出码。
assistant.go: 解析角色及本次授权，分派问答、历史、准入和收尾。
assistant_mandate.go: 分派简报、委托控制、前台检查和后台值守回执。
assistant_host_unix.go: 仅启动当前程序的独立会话。通过管道核对值守响应。
assistant_host_unsupported.go: 不支持独立会话时拒绝后台启动。
assistant_discovery.go: 区分公开取材、导出确认、离线预览、模型调用、报告冷读与用户立项。
assistant_continuity_test.go: 核对缺口、修订控制和撤销时的公开输出。
assistant_personal.go: 不加载模型。提供角色发现、个人资料维护和今日清单。
assistant_personal_test.go: 核对用户目录、重名拒绝、记录隔离和命令退出码。
assistant_test.go: 回归用户配置隔离、角色校验、交互续聊和脚本输出。
root_test.go: 根命令、NDJSON、诊断与显式记忆评测入口回归。
session.go: 会话查询、分叉与续链命令。context 预览默认前情，未显式传入 --config 时不加载当前模型配置；snapshot 只读读取安全点。
session_context_turns.go: 只读查询会话轮次及关闭锚点；默认不加载当前模型配置，显式 --config 仍须有效。
session_recall.go: 只读检索当前 Run 或同一前驱链；可用 --source task|assistant 限定命中，答复的 turn_id 可与 context-turns 核对。
session_context_inspect.go: 只读展示历史用量、检查点、Pin 和手动压缩回执。
session_compact.go: 手动压缩的只读预览或下一安全点排队。
session_pins.go: 文字固定、活动清单与撤销；输出不回显正文。列出与撤销默认不读取当前模型配置，显式 --config 仍须有效。
session_side.go: 启动与恢复独立旁路。按来源事件预览、提交原文摘录并查询回执。
session_test.go: 会话只读输出与用法回归。缺少分叉来源时拒绝。
skills.go: 本地技能管理命令。JSON 每条记录独占一行。
command_skill_source_inspection.go: 校验显式技能源，可另行对照同目录内容包覆盖或核验精确文本资源；不查看注册或安装。
skills_test.go: 验证技能管理脱敏与无Provider配置入口。
template.go: 用户文本模板命令。渲染不执行脚本或读取秘密。
tui.go: TUI 旗标、TTY 检查与向导入口。配置业务复用 SetupService。

command_task_checkout_inspect.go: `task pr-checkout-inspect` 默认比对四份 v2 检出声明；显式选用组合模式时，复用检出核对并连同检查记录和独立复核的工作流来源做离线核对。无凭据、远端动作或授权。可选目录模式可直接读取留存的作业导出，并离线核对 ZIP 摘要、编号与大小。
command_task_pr_snapshot.go: 离线 PR 快照只取本地交付证据，严格模式可用 --expect-task-digest 额外核对先前留存的任务摘要；显式只读 CI 观察可核对合并前 PR 状态，不写入 GitHub。可显式核对第 1 次尝试的四项制品目录、留存必要作业步骤，不下载制品或认证检出。
command_task_issue_plan.go: `task issue-plan-check` 仅在显式指定工作区、状态目录、任务修订、模板修订、计划摘要和五项 Issue 来源时，匿名复查公开元数据与已保存计划是否匹配。不改变准入或执行计划。
command_task_issue_observe.go: `task issue-observe --issue <n> [--json]` 仅匿名读取公开 fxbin/cairn Issue 的身份、时间和状态元数据。摘要不证明正文版本，不绑定任务或授予权限。
command_runtime_host_resident_unsupported.go: 非 Darwin 平台明确拒绝；不回退或启动后台执行。
command_task_planner_candidate.go: 带来源锚点的人工审阅候选，不给出工作流授权。
command_task_test.go: 回归结构化验收参数的配对。
command_workflow_builder_schedule.go: 有界时隙预览或模拟观察，不注册任何运行条件。
command_workflow_project_verify_test.go: 回归项目验证的显式阶段与不安全配置拒绝。
command_workflow_project_verify_unsupported.go: 当前平台不支持的明确拒绝。
command_workflow_recurring_cycle_export.go: 一行可留存和复核的历史验收 JSON；任何时隙无足够证据则不输出。
command_workflow_recurring_slot.go: 冷读领取或准备独立 Task；无执行入口。
command_workflow_schedule_host.go: 只读批次范围，或一次显式前台执行的实际进度。
doctor_confinement_test.go: 核对临时目录被拒时的只读诊断。

[PROTOCOL]: Update this header on change, then check AGENTS.md
