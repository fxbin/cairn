// [INPUT]: 宿主工具判定、专属验证授权和补丁规划能力。
// [OUTPUT]: 独立的最小授权合同与缺少专用能力时的拒绝路径。
// [POS]: 所有授权通过同一策略实例。命令验证不能回退到模型调用。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// authorization.go 定义 Agent Loop 消费的最小授权合同。
// 合同只承载判定结果、改写计划与工作区观察值，不暴露 Policy 的内部结构；
// Deny 优先、不可放宽与 Ask 收紧的语义仍由宿主注入的授权实现持有。
// Author: fxbin
package agent

import (
	"encoding/json"
	"errors"

	"github.com/fxbin/cairn/internal/contract"
)

// AuthorizationEffect 是授权判定结果的闭合词表。
type AuthorizationEffect = contract.AuthorizationEffect

const (
	// AuthorizationAllow 表示当前策略允许直接执行。
	AuthorizationAllow = contract.AuthorizationAllow
	// AuthorizationAsk 表示必须取得人工审批后才可执行。
	AuthorizationAsk = contract.AuthorizationAsk
	// AuthorizationDeny 表示拒绝执行。
	AuthorizationDeny = contract.AuthorizationDeny
)

// AuthorizationDecision 复用共享合同，使宿主实现无需反向依赖 Core。
type AuthorizationDecision = contract.AuthorizationDecision

// PatchPlan 是 Core 记录 operation_started 与生成回退快照所需的最小改写计划。
type PatchPlan = contract.PatchPlan

// Authorizer 只判断模型提议。非文件宿主无需实现补丁及命令验证。
type Authorizer interface {
	Decide(toolName string, raw json.RawMessage) (AuthorizationDecision, error)
}

// verificationAuthorizer 使用冻结计划、命令序号和当前环境观察独立判定。
type verificationAuthorizer interface {
	DecideVerificationWithObservation(raw json.RawMessage, planRef string, commandIndex int, configFingerprint, observation string) (AuthorizationDecision, error)
}

// patchAuthorizer 在持久化操作启动前提供确定的前后快照。
type patchAuthorizer interface {
	PlanPatch(raw json.RawMessage) (PatchPlan, error)
}

// decideVerification 不接受普通工具权限替代独立验证权限。
func (loop *Loop) decideVerification(raw json.RawMessage, planRef string, index int, observation string) (AuthorizationDecision, error) {
	gate, ok := loop.Gate.(verificationAuthorizer)
	if !ok {
		return AuthorizationDecision{}, errors.New("frozen verification requires a verification authorizer")
	}
	return gate.DecideVerificationWithObservation(raw, planRef, index, loop.ConfigFingerprint, observation)
}

// planPatch 在所有执行与恢复路径均要求策略提供原改写计划。
func (loop *Loop) planPatch(raw json.RawMessage) (PatchPlan, error) {
	gate, ok := loop.Gate.(patchAuthorizer)
	if !ok {
		return PatchPlan{}, errors.New("patch requires a deterministic planner")
	}
	return gate.PlanPatch(raw)
}
