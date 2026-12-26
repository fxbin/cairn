# internal/contract/
> L2 | Parent: ../../AGENTS.md

共享纯数据、摘要和只读投影。不依赖 App、能力或 Runtime 执行实现。
编码与历史回执绑定。合同不授予权限，也不决定运行终态。

## 成员

AGENTS.md: 合同职责地图与成员入口。
agent_definition.go: AgentDefinition 校验角色、宿主能力和个人资料类别。按规范顺序生成定义摘要。
artifact_ref.go: Ref 定义内容寻址制品引用。字段顺序绑定历史事件。
artifact_ref_test.go: 回归 Ref 定义内容寻址制品引用。字段顺序绑定历史事件。
authorization_constraint.go: AuthorizationConstraint只表达效果与说明。不携带审批或执行身份。
authorization.go: AuthorizationDecision 定义纯授权结果。不透明执行绑定不授予权限。
authorization_ports.go: PatchPlanner 定义基础策略只读规划端口。不携带执行能力。
classify.go: Classify 从运行结果投影闭合失败分类。不替代 Journal；固定验证命令因环境不可用而未启动时归入独立分类。
contract_test.go: 验证版本化任务、清单与运行结果的组合合同。
display.go: Display 统一运行阶段与可信展示词表。不改变事件 schema。
display_guard_test.go: 验证界面调用共享词表，阻止重复状态映射。
display_test.go: 回归 Display 统一运行阶段与可信展示词表。不改变事件 schema。
lifecycle.go: LifecycleOperation 定义固定释放提议。资源执行留在审计工具链。
manifest.go: Manifest 定义冻结运行身份与摘要。助手必须绑定定义摘要。旧预设保持原投影。
parallel_plan.go: ParallelPlan 规划固定只读调用分组。不执行工具。
project_instructions.go: ProjectInstructions 定义脱敏规约快照及历史引用。不访问当前文件。
provider_card.go: ProviderCard 定义协议能力与证据投影。目录建议不构成验证。
provider_card_test.go: 回归 ProviderCard 定义协议能力与证据投影。目录建议不构成验证。
provider_profile.go: ProviderProfile 冻结请求画像及指纹。缺少修订时显式标记。
provider_profile_test.go: 回归 ProviderProfile 冻结请求画像及指纹。缺少修订时显式标记。
redact.go: Redact 统一文本与结构化载荷的脱敏。事件和制品共用此合同。
redact_equivalence_test.go: 验证脱敏词干与兼容入口的逐字节等价。
result.go: Result 从 Journal 投影运行结果。不是第二事实源。
sensitive_key.go: SensitiveKey 统一凭据名称判定。不保存密钥值。
skill_content.go: SkillContent 定义历史正文快照。内容不能授予权限。
task.go: TaskSpec 绑定用户任务与冻结输入。运行事实仍归 Journal。
taskcontext.go: TaskContextV1 从已加载事实只读投影任务上下文。逐字段带来源、锚点与 known/unknown/blocked，摘要确定。验收决定严格核对完成状态、合同摘要与事件锚点。不授予权限或携带模型输出。
taskcontext_test.go: 回归任务上下文的逐字段落状态、封闭的锚点与原因码、摘要确定性与交接摘要。
tool_policy_contract.go: ToolPolicy 定义命令、补丁、会话和本地授权数据。字段绑定原审批指纹。
tool_result.go: ToolResult 定义成功与失败回执。编码顺序绑定历史数据。
verification_evidence.go: VerificationEvidence 核对已持久化的独立验证链。不执行验证。
verification_plan.go: VerificationPlan 冻结命令及其摘要。不继承模型工具审批。
verification_scope.go: VerificationScope 冻结验证对象身份、版本、标准绑定与规则；执行方不得自行缩小范围。
coverage_manifest.go: CoverageManifest 逐对象状态、分母保护、证据复用与保守失效；覆盖与结论分离。
finding.go: Finding 结构化发现与复核状态机；高风险复核删除须有依据，不强制代码路径。
acceptance_evaluation.go: 多级验收结论 Passed/Failed/Unknown/NotApplicable/Waived；Unknown 不转 Passed，Waived 不等于 Passed。
verification_evidence.go: 有界专属程序的独立审批来源和启动事实只在新媒体上核对，旧验证合同保持原样。
acceptance.go: 定义验收标准、检查绑定及稳定摘要。
acceptance_evaluation_test.go: 核对多级验收结论的保守判定。
acceptance_evidence.go: 绑定证据主体、生产者和逐项结论。
acceptance_test.go: 回归验收标准、检查绑定与证据判定。
coverage_manifest_test.go: 核对覆盖清单中的分母、复用与失效。
evidence_digest.go: 检查小写十六进制及固定前缀，不验证内容或授权。
finding_test.go: 回归发现的复核约束与阻塞判定。
verification_scope_test.go: 验证范围冻结、摘要和必需性推导。
decision_checkpoint.go: 声明触发证据、停止工具和固定提示。历史前缀用于回放去重。

[PROTOCOL]: Update this header on change, then check AGENTS.md
