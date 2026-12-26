// [INPUT]: Workflow 冻结数据、工作流版本与凭据引用规则。
// [OUTPUT]: 桌面构建、审批和验收共用的只读数据与校验。
// [POS]: App 保留原始类型身份和摘要。此入口不装载凭据，也不授予权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"crypto/sha256"
	"fmt"
	"net"
	"net/url"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/runtime/credential"
)

// BuilderDataBinding 只传递用户已审阅的数据绑定。
type BuilderDataBinding = workflow.BuilderDataBinding

// BuilderDryRun 只投影构建器演练结果。
type BuilderDryRun = workflow.BuilderDryRun

// ReviewedBuilderDraft 保留冻结草案的序列化身份。
type ReviewedBuilderDraft = workflow.ReviewedBuilderDraft

// WorkflowRunAnchor 绑定运行证据的原始位置。
type WorkflowRunAnchor = workflow.RunAnchor

// HostLaunchRecordV1 保留宿主启动身份和准备版本。
type HostLaunchRecordV1 = workflow.HostLaunchRecordV1

// BoundedWorkflowOperationSlotV1 投影固定操作的授权范围。
type BoundedWorkflowOperationSlotV1 = workflow.BoundedWorkflowOperationSlotV1

// BoundedWorkflowOperationGrantScopeV2 绑定原生确认与已冻结的双槽范围。
type BoundedWorkflowOperationGrantScopeV2 = workflow.BoundedWorkflowOperationGrantScopeV2

const (
	BuilderIntentLimit   = workflow.BuilderIntentLimit
	BuilderProposalLimit = workflow.BuilderProposalLimit
)

// ValidateBuilderIntent 对齐构建器预览和执行入口的意图约束。
func ValidateBuilderIntent(intent string) (string, error) {
	return workflow.ValidateBuilderIntent(intent)
}

// IsDecisionReviewWorkflowV2 只接受原审阅协议的工作流标识。
func IsDecisionReviewWorkflowV2(id workflow.ID) bool {
	return workflow.IsTaskParallelDecisionDeliveryWorkflowIDV2(id)
}

// IsBoundedReviewWorkflowV3 拒绝把普通审阅标识用作限定授权。
func IsBoundedReviewWorkflowV3(id workflow.ID) bool {
	return workflow.IsTaskParallelDecisionDeliveryWorkflowIDV3(id)
}

// DecisionReviewMarkerV2 返回验收时必须匹配的标记摘要和大小。
func DecisionReviewMarkerV2() (string, int64) {
	return workflow.TaskParallelDecisionDeliveryExpectedMarkerV2()
}

// BoundedReviewArguments 仅在两个槽的顺序、摘要及长度都匹配时返回展示参数。
func BoundedReviewArguments(scope BoundedWorkflowOperationGrantScopeV2) ([]byte, []byte, bool) {
	w, err := workflow.WorkerDecisionDeliveryPatchArgumentsV2()
	p, pe := workflow.WorkerDecisionDeliveryProgramArgumentsV2()
	if err != nil || pe != nil {
		return nil, nil, false
	}
	for i, raw := range [][]byte{w, p} {
		slot := scope.Slots[i]
		if fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) != slot.ArgumentsSHA256 || int64(len(raw)) != slot.ArgumentsBytes {
			return nil, nil, false
		}
	}
	return w, p, true
}

// ValidDecisionReviewConfig 限定明确非密钥配置，禁止默认配置加载或扩展能力。
func ValidDecisionReviewConfig(cfg config.Config) bool {
	u, err := url.Parse(cfg.Provider.BaseURL)
	return err == nil && u != nil && u.Scheme == "https" && u.Hostname() != "" && net.ParseIP(u.Hostname()) == nil &&
		u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && u.RawFragment == "" && u.RawPath == "" && u.Opaque == "" &&
		credential.ValidateEnvReference(cfg.Provider.APIKeyEnv) == nil && len(cfg.Resolution) == 0 && len(cfg.Modes) == 0 && cfg.Provider.Use == "" &&
		len(cfg.Provider.Presets) == 0 && cfg.MCP == nil && cfg.Skills == nil && len(cfg.Policy.EnvAllow) == 0 && len(cfg.Hooks) == 0 && cfg.Prompt == (config.PromptConfig{}) &&
		config.Validate(cfg) == nil
}
