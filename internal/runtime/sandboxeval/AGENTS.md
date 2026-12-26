# internal/runtime/sandboxeval/
> L2 | Parent: ../../../AGENTS.md

冻结候选评测的输入和比较规则。评测工具链负责带外执行。

comparator.go: 按两臂结果与预注册规则判定。
comparator_test.go: 核对样本完整性与各项比较门槛。
environment.go: 限定评测子进程可继承的环境。
evalset.go: 校验冻结任务集与请求画像。
evalset_test.go: 用合成身份覆盖任务顺序和合同缺失。
leakscan.go: 检查持久化表面是否含凭据字节。
lease.go: 约束沙箱凭据的租约与访问。
result_version.go: 约束成功语义版本，执行器与晋升共用。
run_identity.go: 按评测、臂、任务和尝试序号派生运行身份。
run_identity_test.go: 验证派生稳定性与输入隔离。
sandboxeval.go: 声明可信评测控制面合同。
sandboxeval_test.go: 使用合成凭据与摘要检查控制面约束。
workflow_fixture.go: 构建独立的本机工作流演练环境。
workflow_fixture_candidate.go: 核对演练来源与候选绑定。

[PROTOCOL]: Update this header on change, then check AGENTS.md
