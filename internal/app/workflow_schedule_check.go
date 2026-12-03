// [INPUT]: 已登记草案和当前工作区有效配置。
// [OUTPUT]: 成功时仅证明冻结锚点与当前观察一致，草案仍未启用。
// [POS]: 调度登记只读复核，不写入授权或运行事实。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 复核调度草案不保留未来执行许可。
// Author: fxbin
package app

import (
	"context"
	"fmt"
)

// WorkflowScheduleCheckView 描述本次观察，不能作为未来触发的授权凭证。
type WorkflowScheduleCheckView struct {
	WorkflowScheduleRegistrationView
	AnchorsMatch bool `json:"anchors_match"`
}

// CheckWorkflowScheduleRegistration 对比当前配置、审阅计划和完整的模板引用，始终只读。
func (service Service) CheckWorkflowScheduleRegistration(ctx context.Context, scope TaskScope, id string) (WorkflowScheduleCheckView, error) {
	view, err := service.ReadWorkflowScheduleRegistration(ctx, scope, id)
	if err != nil {
		return WorkflowScheduleCheckView{}, err
	}
	if scope.Config.Fingerprint() != view.ConfigFingerprint {
		return WorkflowScheduleCheckView{}, ErrConfigDrift
	}
	anchor := TaskPlanReviewAnchor{
		TaskRevision: view.TaskRevision, DefinitionRevision: view.Definition.Revision, Digest: view.PlanDigest,
	}
	current, err := service.CheckReviewedTaskExecution(ctx, scope, TaskID(view.TaskID), anchor)
	if err != nil {
		return WorkflowScheduleCheckView{}, err
	}
	if current.Definition != view.Definition || current.ConfigFingerprint != view.ConfigFingerprint {
		return WorkflowScheduleCheckView{}, fmt.Errorf("%w: schedule registration anchors no longer match", ErrTaskConflict)
	}
	return WorkflowScheduleCheckView{WorkflowScheduleRegistrationView: view, AnchorsMatch: true}, nil
}
