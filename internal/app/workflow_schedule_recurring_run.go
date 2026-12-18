// [INPUT]: 显式前台生命周期、精确周期确认、已审阅的独立时隙或仅首槽的收窄请求。
// [OUTPUT]: 各时隙独立任务、可选独立请求上限与耗尽原因；完成时保留人工门。
// [POS]: 不安装、不补跑、不接手已有领取；每次尝试绑定都在原锁内重核，并检查显式顺序约定。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// RecurringForegroundItem 返回同一前台调用产生的实际任务及工作流事实。
type RecurringForegroundItem struct {
	Claim   RecurringSlotClaim `json:"claim"`
	Outcome WorkflowOutcome    `json:"outcome"`
}

// RecurringForegroundResult 记录已处理的结果与停止处，不能当作恢复令牌。
type RecurringForegroundResult struct {
	Items        []RecurringForegroundItem `json:"items"`
	StoppedIndex int                       `json:"stopped_index,omitempty"`
	Reason       string                    `json:"reason,omitempty"`
}

// RunRecurringForeground 只从尚无任何历史领取的有限周期开始。不安装服务或自动恢复。
func (service Service) RunRecurringForeground(ctx context.Context, loadScope func() (TaskScope, error), id, expected string, sink EventSink) (RecurringForegroundResult, error) {
	return service.runRecurringForeground(ctx, loadScope, id, expected, nil, 0, sink)
}

// RunFirstRecurringForeground 只运行已确认顺序系列的首槽，然后归还前台；不会为后续时隙留下等待者。
func (service Service) RunFirstRecurringForeground(ctx context.Context, loadScope func() (TaskScope, error), id, expected string, sink EventSink) (RecurringForegroundResult, error) {
	return service.runRecurringForeground(ctx, loadScope, id, expected, nil, 1, sink)
}

// ContinueRecurringForeground 只安排已验收顺序系列的一个未来时隙，不接管旧任务。
func (service Service) ContinueRecurringForeground(ctx context.Context, loadScope func() (TaskScope, error), id, expected string, slotIndex int, sink EventSink) (RecurringForegroundResult, error) {
	if slotIndex < 2 {
		return RecurringForegroundResult{}, workflow.ErrConflict
	}
	return service.runRecurringForeground(ctx, loadScope, id, expected, nil, slotIndex, sink)
}

// runRecurringForeground 可收窄首启范围，或只执行显式选择的一个顺序槽位（含首槽）。
func (service Service) runRecurringForeground(ctx context.Context, loadScope func() (TaskScope, error), id, expected string, allowed map[int]bool, singleSlot int, sink EventSink) (RecurringForegroundResult, error) {
	if loadScope == nil || expected == "" {
		return RecurringForegroundResult{}, workflow.ErrConflict
	}
	initial, err := loadScope()
	if err != nil {
		return RecurringForegroundResult{}, err
	}
	initial, hash, err := initial.resolve()
	if err != nil {
		return RecurringForegroundResult{}, err
	}
	consent, err := service.liveRecurringForegroundConsent(ctx, initial, id, expected)
	if err != nil {
		return RecurringForegroundResult{}, err
	}
	hostID := workflow.ID("wf_recurring_host_" + strings.TrimPrefix(consent.Digest, "sha256:"))
	hostLease, err := lockWorkflowInstance(initial.StateDir, hash, hostID)
	if err != nil {
		return RecurringForegroundResult{}, err
	}
	defer hostLease.Release()
	slots := consent.Slots
	if singleSlot == 0 {
		if err := service.checkRecurringNoClaims(ctx, initial, consent); err != nil {
			return RecurringForegroundResult{}, err
		}
	} else {
		selected, err := recurringClaimSlot(consent, singleSlot)
		if err != nil || !consent.Terms.Sequential || !time.Now().Before(selected.At) {
			return RecurringForegroundResult{}, fmt.Errorf("%w: single-slot execution requires a future slot in a sequential series", workflow.ErrConflict)
		}
		if err := service.requireRecurringPredecessors(ctx, initial, consent, singleSlot, ""); err != nil {
			return RecurringForegroundResult{}, err
		}
		if err := service.checkRecurringNoClaimsFrom(ctx, initial, consent, singleSlot); err != nil {
			return RecurringForegroundResult{}, err
		}
		slots = []workflow.RecurringScheduleSlot{selected}
	}
	// 先阻止已失效的配方进入长时间等待，真正领取和派发时仍在原有边界重新校验。
	if allowed == nil {
		if _, err := service.checkRecurringSource(ctx, initial, consent.Terms); err != nil {
			return RecurringForegroundResult{}, fmt.Errorf("recurring source no longer matches the confirmed plan: %w", err)
		}
	}
	result := RecurringForegroundResult{Items: make([]RecurringForegroundItem, 0, len(slots))}
	for _, slot := range slots {
		if err := ctx.Err(); err != nil {
			result.StoppedIndex, result.Reason = slot.Index, "cancelled"
			return result, err
		}
		if (allowed != nil && !allowed[slot.Index]) || !time.Now().Before(slot.At) {
			if consent.Terms.Sequential {
				result.StoppedIndex, result.Reason = slot.Index, "sequential_slot_skipped"
				return result, fmt.Errorf("%w: sequential series cannot skip slot %d", workflow.ErrConflict, slot.Index)
			}
			continue
		}
		if err := service.awaitRecurringSlot(ctx, initial, id, expected, slot); err != nil {
			result.StoppedIndex, result.Reason = slot.Index, "blocked_while_waiting"
			return result, err
		}
		current, err := loadScope()
		if err != nil {
			result.StoppedIndex, result.Reason = slot.Index, "scope_unavailable"
			return result, err
		}
		current, currentHash, err := current.resolve()
		if err != nil {
			result.StoppedIndex, result.Reason = slot.Index, "scope_unavailable"
			return result, err
		}
		if currentHash != hash || current.StateDir != initial.StateDir || current.Config.Fingerprint() != initial.Config.Fingerprint() {
			result.StoppedIndex, result.Reason = slot.Index, "scope_changed"
			return result, ErrConfigDrift
		}
		prepared, err := service.PrepareRecurringSlot(ctx, current, id, slot.Index, expected)
		if err != nil {
			if prepared.Claim.TaskID != "" {
				result.Items = append(result.Items, RecurringForegroundItem{Claim: prepared.Claim})
			}
			result.StoppedIndex, result.Reason = slot.Index, "blocked_preparing_slot"
			return result, err
		}
		outcome, err := service.runNewRecurringTask(ctx, current, hash, consent, prepared, sink)
		result.Items = append(result.Items, RecurringForegroundItem{Claim: prepared.Claim, Outcome: outcome})
		if err != nil {
			result.StoppedIndex, result.Reason = slot.Index, "blocked_running_slot"
			return result, err
		}
		if outcome.View.Phase != "waiting_human" || outcome.View.Verification == nil || outcome.View.Finished {
			result.StoppedIndex, result.Reason = slot.Index, "requires_attention"
			if consent.Terms.MaxModelRequestsPerSlot != 0 {
				for _, step := range outcome.View.Steps {
					if step.ErrorClass == workflow.ModelRequestsExhausted {
						result.Reason = workflow.ModelRequestsExhausted
						break
					}
				}
			}
			return result, nil
		}
	}
	if len(result.Items) == 0 {
		result.Reason = "no_future_slot"
	}
	return result, nil
}

// liveRecurringForegroundConsent 仅核验当前确认、配置及精确范围，不写任何状态。
func (service Service) liveRecurringForegroundConsent(ctx context.Context, scope TaskScope, id, expected string) (RecurringScheduleView, error) {
	view, err := service.ReadRecurringSchedule(ctx, scope, id)
	if err != nil {
		return RecurringScheduleView{}, err
	}
	if view.State != "confirmed" || view.Digest != expected || expected == "" {
		return RecurringScheduleView{}, fmt.Errorf("%w: exact live recurring receipt is required", workflow.ErrConflict)
	}
	if view.Terms.Schedule.ConfigFingerprint != scope.Config.Fingerprint() {
		return RecurringScheduleView{}, ErrConfigDrift
	}
	return view, nil
}

// awaitRecurringSlot 只等待已知未来槽位；每次短轮询都检查取消或撤销。
func (service Service) awaitRecurringSlot(ctx context.Context, scope TaskScope, id, expected string, slot workflow.RecurringScheduleSlot) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := service.liveRecurringForegroundConsent(ctx, scope, id, expected); err != nil {
			return err
		}
		delay := time.Until(slot.At)
		if delay <= 0 {
			return nil
		}
		if err := waitScheduleWake(ctx, min(delay, scheduleAuthorizationPollInterval)); err != nil {
			return err
		}
	}
}

// runNewRecurringTask 只接受本调用新领取的初始任务，在工作流锁中开始三个固定步骤。
func (service Service) runNewRecurringTask(ctx context.Context, scope TaskScope, hash string, consent RecurringScheduleView, prepared RecurringSlotPreparation, sink EventSink) (WorkflowOutcome, error) {
	claim := prepared.Claim
	current, err := service.ReadRecurringSlotPreparation(ctx, scope, claim.SeriesID, claim.Slot.Index)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	if current != prepared || current.State != "prepared" {
		return WorkflowOutcome{}, ErrTaskConflict
	}
	anchor := TaskPlanReviewAnchor{TaskRevision: 1, DefinitionRevision: 1, Digest: claim.PlanDigest}
	var taskView TaskView
	if consent.Terms.MaxModelRequestsPerSlot != 0 {
		taskView, err = service.GetTask(ctx, scope, claim.TaskID)
	} else {
		taskView, err = service.PrepareReviewedTaskWorkflow(ctx, scope, claim.TaskID, anchor, scope.Config.Fingerprint())
	}
	if err != nil {
		return WorkflowOutcome{}, err
	}
	binding := taskView.WorkflowBinding
	if binding == nil || binding.Attached || binding.MaxModelRequests != consent.Terms.MaxModelRequestsPerSlot || binding.ReviewedPlanDigest != claim.PlanDigest {
		return WorkflowOutcome{}, ErrTaskConflict
	}
	wid := workflow.ID(binding.WorkflowID)
	taskView, attached, err := service.attachTaskWorkflow(ctx, scope, hash, claim.TaskID, nil, &PreparedTaskFirstStartOptions{
		Revision: taskView.Revision, WorkflowID: wid, DefinitionRevision: anchor.DefinitionRevision, recurringClaim: &claim,
	})
	if err != nil {
		return WorkflowOutcome{}, err
	}
	if !attached || taskView.Workflow == nil {
		return WorkflowOutcome{}, ErrTaskConflict
	}
	execution, snapshot, release, err := service.openWorkflowMutation(ctx, WorkflowScope(scope), wid, sink)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	defer release()
	if snapshot.TaskID != string(claim.TaskID) || snapshot.LastSeq != 1 || len(snapshot.Steps) != 4 {
		return WorkflowOutcome{}, fmt.Errorf("%w: recurring workflow no longer at initial snapshot", workflow.ErrConflict)
	}
	ids := [...]string{taskWorkerStepID, taskProgramStepID, taskReviewStepID}
	kinds := [...]string{workflow.StepKindExecute, workflow.StepKindVerify, workflow.StepKindReview}
	for index, step := range ids {
		if snapshot.ResumeIndex != index || snapshot.Paused || snapshot.Finished || snapshot.Steps[index].ID != step ||
			snapshot.Steps[index].State != workflow.StepPending || snapshot.Kinds[step] != kinds[index] || len(snapshot.Attempts[step]) != 0 {
			return execution.versionedWorkflowOutcome(ctx, wid, "recurring run stopped before another attempt", nil)
		}
		node := execution.definition.Nodes[index]
		configuration, err := workflowConfiguredNode(execution.configuration, execution.definition, node)
		if err != nil {
			return execution.versionedWorkflowOutcome(ctx, wid, "", err)
		}
		reserve := func(_ workflow.StepStartedPayload) error {
			if err := service.guardRecurringAttempt(ctx, scope, consent, claim); err != nil {
				return err
			}
			return execution.requireActiveTaskWorkflow(ctx, snapshot)
		}
		if err := execution.startBoundStepRun(ctx, snapshot, node, configuration, reserve, &claim); err != nil {
			return execution.versionedWorkflowOutcome(ctx, wid, "", err)
		}
		snapshot, err = execution.reload(ctx, wid)
		if err != nil {
			return execution.versionedWorkflowOutcome(ctx, wid, "", err)
		}
		if snapshot.Steps[index].State != workflow.StepSucceeded {
			return execution.versionedWorkflowOutcome(ctx, wid, "recurring run stopped at current step", nil)
		}
	}
	return execution.versionedWorkflowOutcome(ctx, wid, "waiting for explicit human decision", nil)
}

// guardRecurringAttempt 由实际开始绑定在已有工作区锁内调用；重查原确认、前序验收及源配方。
func (service Service) guardRecurringAttempt(ctx context.Context, scope TaskScope, confirmed RecurringScheduleView, claim RecurringSlotClaim) error {
	view, err := service.liveRecurringForegroundConsent(ctx, scope, claim.SeriesID, claim.ConsentDigest)
	if err != nil {
		return err
	}
	now := time.Now()
	if view.Terms != confirmed.Terms || now.Before(claim.Slot.At) || !now.Before(claim.Slot.ExpiresAt) {
		return fmt.Errorf("%w: recurring scope or start window changed", workflow.ErrConflict)
	}
	current, err := service.ReadRecurringSlotPreparation(ctx, scope, claim.SeriesID, claim.Slot.Index)
	if err != nil {
		return err
	}
	if current.Claim != claim || (view.Terms.MaxModelRequestsPerSlot != 0 && current.State != "workflow_linked") {
		return ErrStateCorrupt
	}
	if err := service.requireRecurringPredecessors(ctx, scope, view, claim.Slot.Index, claim.TaskID); err != nil {
		return err
	}
	if _, err := service.checkRecurringSource(ctx, scope, view.Terms); err != nil {
		return err
	}
	if now := time.Now(); (view.Terms.Sequential || view.Terms.MaxModelRequestsPerSlot != 0) && (now.Before(claim.Slot.At) || !now.Before(claim.Slot.ExpiresAt)) {
		return fmt.Errorf("%w: recurring start window ended during verification", workflow.ErrConflict)
	}
	return nil
}
