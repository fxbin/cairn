// [INPUT]: 已持久领取、Task 绑定以及现有 Workflow 和 Run 日志事实。
// [OUTPUT]: 只读区分 Run 操作或 Workflow 步骤待对账、不同来源及已核验的 Workflow；不授予重派许可。
// [POS]: App 复用 Task / Workflow 投影，不新增运行事实源。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 派发与实际运行之间只凭可核验的唯一身份关联。
// Author: fxbin
package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/domain"
)

// WorkflowScheduleReconciliation 表示本次核验到的事实，绝不作为运行凭证。
type WorkflowScheduleReconciliation struct {
	Dispatch        WorkflowScheduleDispatchView `json:"dispatch"`
	State           string                       `json:"state"`
	Reason          string                       `json:"reason,omitempty"`
	WorkflowID      workflow.ID                  `json:"workflow_id,omitempty"`
	WorkflowPhase   string                       `json:"workflow_phase,omitempty"`
	FirstRunID      domain.RunID                 `json:"first_run_id,omitempty"`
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
	current, err := service.GetTask(ctx, scope, claim.TaskID)
	if err != nil {
		return WorkflowScheduleReconciliation{}, err
	}
	return reconcileObservedScheduleDispatch(ctx, scope, claim, consent, current)
}

// reconcileObservedScheduleDispatch 对同一个 Task 投影核对其领取和首个尝试，不另读可能已经推进的链头。
func reconcileObservedScheduleDispatch(ctx context.Context, scope TaskScope, claim WorkflowScheduleDispatchView, consent WorkflowScheduleConsentView, current TaskView) (WorkflowScheduleReconciliation, error) {
	registration := consent.Terms.Registration
	if claim.ProposalDigest != consent.ProposalDigest || claim.TaskID != TaskID(registration.TaskID) ||
		!claim.Slot.Equal(consent.Terms.Slot) || current.ID != claim.TaskID {
		return WorkflowScheduleReconciliation{}, fmt.Errorf("%w: schedule dispatch anchors changed", ErrStateCorrupt)
	}
	view := WorkflowScheduleReconciliation{Dispatch: claim, State: "needs_reconciliation", Reason: "no_proven_workflow"}
	binding := current.WorkflowBinding
	if binding == nil {
		if current.Revision != registration.TaskRevision || current.State != task.Active || len(current.Assignments) != 0 {
			view.Reason = "task_changed"
		}
		return view, nil
	}
	expected := workflow.ScheduleDispatchWorkflowID(claim.ProposalDigest, claim.ClaimedAt)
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
	pending, err := checkScheduleFirstAttempt(ctx, scope, consent, attached)
	if err != nil {
		return WorkflowScheduleReconciliation{}, err
	}
	if pending {
		view.Reason = "start_reserved_not_observed"
		return view, nil
	}
	view.FirstRunID = verifiedScheduleFirstRun(attached.Steps[0])
	view.State, view.Reason = "workflow_verified", ""
	if attached.PendingReconcile != nil {
		view.State, view.Reason = "needs_reconciliation", "workflow_operation_unresolved"
	} else if len(attached.RequiresReconcile) != 0 {
		view.State, view.Reason = "needs_reconciliation", "workflow_step_reconciliation_pending"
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

// verifiedScheduleFirstRun 仅在日志投影证明首次尝试有对应 Run 时返回其身份。
func verifiedScheduleFirstRun(step WorkflowStepView) domain.RunID {
	if len(step.Attempts) == 0 {
		return ""
	}
	first := step.Attempts[0]
	if first.RunID == "" {
		return ""
	}
	if step.RunID == first.RunID && (step.RunPhase == "" || step.RunPhase == "binding_unconfirmed") {
		return ""
	}
	// 工作流历史投影不会容忍非当前尝试缺失 Run；当前尝试有明确阶段才算核验。
	return first.RunID
}

// checkScheduleFirstAttempt 对照首次启动保留和步骤尝试的同一 Run / 事件身份。
func checkScheduleFirstAttempt(ctx context.Context, scope TaskScope, consent WorkflowScheduleConsentView, attached *WorkflowStatusView) (bool, error) {
	// 先读取已有工作流投影，再读取不会撤回的启动保留，避免将并发的新记录当作缺失。
	scope, hash, err := scope.resolve()
	if err != nil {
		return false, err
	}
	store, err := workflowsqlite.OpenScheduleRegistrationStore(ctx, scheduleRegistrationDBPath(scope.StateDir, hash), true)
	if err != nil {
		return false, err
	}
	defer store.Close()
	reservation, err := store.ReadScheduleStart(ctx, consent.Terms.Registration, dispatchConsentRecord(consent))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if len(attached.Steps) == 0 {
		return false, fmt.Errorf("%w: scheduled workflow has no steps", ErrStateCorrupt)
	}
	first := attached.Steps[0].Attempts
	if len(first) == 0 {
		return err == nil, nil
	}
	if errors.Is(err, sql.ErrNoRows) || reservation.RunID != first[0].RunID || reservation.CreationEventID != first[0].CreationEventID {
		return false, fmt.Errorf("%w: scheduled first attempt lacks its exact start reservation", ErrStateCorrupt)
	}
	return false, nil
}
