// [INPUT]: 已持久领取、Task 绑定以及现有 Workflow 和 Run 日志事实。
// [OUTPUT]: 只读区分待对账、不同来源及已核验的 Workflow；不授予重派许可。
// [POS]: App 复用 Task / Workflow 投影，不新增运行事实源。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 派发与实际运行之间只凭可核验的唯一身份关联。
// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/domain"
)

// WorkflowScheduleReconciliation 表示本次核验到的事实，绝不作为运行凭证。
type WorkflowScheduleReconciliation struct {
	Dispatch        WorkflowScheduleDispatchView `json:"dispatch"`
	State           string                       `json:"state"`
	Reason          string                       `json:"reason,omitempty"`
	WorkflowID      workflow.ID                  `json:"workflow_id,omitempty"`
	WorkflowPhase   string                       `json:"workflow_phase,omitempty"`
	CurrentRunID    domain.RunID                 `json:"current_run_id,omitempty"`
	CurrentRunPhase string                       `json:"current_run_phase,omitempty"`
}

// ReconcileWorkflowScheduleDispatch 对照同一领取的 Task 与 Workflow；证据不足时拒绝推断安全重跑。
func (service Service) ReconcileWorkflowScheduleDispatch(ctx context.Context, scope TaskScope, id string) (WorkflowScheduleReconciliation, error) {
	claim, err := service.ReadWorkflowScheduleDispatch(ctx, scope, id)
	if err != nil {
		return WorkflowScheduleReconciliation{}, err
	}
	consent, err := service.ReadWorkflowScheduleAuthorization(ctx, scope, id)
	if err != nil {
		return WorkflowScheduleReconciliation{}, err
	}
	registration := consent.Terms.Registration
	if claim.ProposalDigest != consent.ProposalDigest || claim.TaskID != TaskID(registration.TaskID) || !claim.Slot.Equal(consent.Terms.Slot) {
		return WorkflowScheduleReconciliation{}, fmt.Errorf("%w: schedule dispatch anchors changed", ErrStateCorrupt)
	}
	current, err := service.GetTask(ctx, scope, claim.TaskID)
	if err != nil {
		return WorkflowScheduleReconciliation{}, err
	}
	view := WorkflowScheduleReconciliation{Dispatch: claim, State: "needs_reconciliation", Reason: "no_proven_workflow"}
	binding := current.WorkflowBinding
	if binding == nil {
		if current.Revision != registration.TaskRevision || current.State != task.Active || len(current.Assignments) != 0 {
			view.Reason = "task_changed"
		}
		return view, nil
	}
	expected := scheduleDispatchWorkflowID(claim)
	if binding.WorkflowID != string(expected) {
		view.Reason = "different_workflow_binding"
		return view, nil
	}
	if taskWorkflowDefinitionRef(*binding) != registration.Definition || binding.AuthorizedRevision != registration.TaskRevision ||
		binding.ReviewedPlanDigest != registration.PlanDigest || binding.ConfigFingerprint != registration.ConfigFingerprint {
		return WorkflowScheduleReconciliation{}, fmt.Errorf("%w: schedule workflow binding anchors mismatch", ErrStateCorrupt)
	}
	if !binding.Attached {
		// 准备崩溃可能已产生实例创建事件；不从未确认绑定推断无实例。
		view.WorkflowID, view.Reason = expected, "workflow_attachment_unconfirmed"
		return view, nil
	}
	attached := current.Workflow
	if attached == nil || attached.WorkflowID != string(expected) || attached.TaskID != registration.TaskID ||
		attached.WorkspaceHash != registration.WorkspaceHash || attached.ConfigFingerprint != registration.ConfigFingerprint ||
		attached.Definition == nil || *attached.Definition != registration.Definition {
		return WorkflowScheduleReconciliation{}, fmt.Errorf("%w: schedule workflow journal linkage mismatch", ErrStateCorrupt)
	}
	view.WorkflowID, view.WorkflowPhase = expected, attached.Phase
	view.State, view.Reason = "workflow_verified", ""
	if attached.PendingReconcile != nil {
		view.State, view.Reason = "needs_reconciliation", "workflow_operation_unresolved"
	}
	if index := attached.ResumeIndex; index >= 0 && index < len(attached.Steps) {
		step := attached.Steps[index]
		switch step.RunPhase {
		case "binding_unconfirmed":
			view.State, view.Reason = "needs_reconciliation", "run_binding_unconfirmed"
		case "":
			// 未投影到 Run 创建事实时不回传可被误解为已启动的标识。
		default:
			view.CurrentRunID, view.CurrentRunPhase = step.RunID, step.RunPhase
		}
	}
	return view, nil
}

// scheduleDispatchWorkflowID 从唯一领取稳定派生未来绑定的实例身份；与手工随机身份分离。
func scheduleDispatchWorkflowID(claim WorkflowScheduleDispatchView) workflow.ID {
	key := "cairn-schedule-workflow-id-v1\x00" + claim.ProposalDigest + "\x00" + claim.ClaimedAt.UTC().Format(time.RFC3339Nano)
	sum := sha256.Sum256([]byte(key))
	return workflow.ID(fmt.Sprintf("wf_schedule_%x", sum[:]))
}
