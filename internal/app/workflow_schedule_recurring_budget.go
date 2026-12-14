// [INPUT]: 周期确认、准确时隙、原配方和新建任务的冻结身份。
// [OUTPUT]: 专属请求上限绑定与可跨进程核验的已审计划摘要。
// [POS]: 只派生原四段计划；普通已审计划和公开模板不能获得周期首启权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
)

// limitedRecurringPrefix 保留有限额时隙的实例身份，不能拿一般工作流 ID 代用。
const limitedRecurringPrefix = "wf_recurring_slot_"

// limitedRecurringWorkflowID 仅公开域分离后的实例摘要，不以领取键或确认摘要充当实例标识。
func limitedRecurringWorkflowID(planDigest string) string {
	sum := sha256.Sum256([]byte("cairn-limited-recurring-instance-v1\x00" + planDigest))
	return fmt.Sprintf("%s%x", limitedRecurringPrefix, sum)
}

// recurringChildPlan 绑定原始已审子计划、确切周期确认、槽位及其独立上限；未选择时保持旧摘要。
func recurringChildPlan(child task.Task, consent RecurringScheduleView, slot workflow.RecurringScheduleSlot) (TaskPlan, error) {
	plan, err := proposeTaskPlan(TaskView{Task: child}, 0)
	if err != nil || consent.Terms.MaxModelRequestsPerSlot == 0 {
		return plan, err
	}
	plan.Definition.MaxModelRequests = consent.Terms.MaxModelRequestsPerSlot
	if err := validateReviewedTaskExecutionDefinition(child, plan.Definition); err != nil {
		return TaskPlan{}, err
	}
	material := fmt.Sprintf("cairn-recurring-limited-plan-v1\x00%s\x00%s\x00%s\x00%d", plan.Digest, consent.Digest, slot.ClaimKey, plan.Definition.MaxModelRequests)
	plan.Digest = fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(material)))
	return plan, nil
}

// bindLimitedRecurringTask 在首次写入前准备绑定，不持久化可被普通计划接管的无上限中间态。
func bindLimitedRecurringTask(scope TaskScope, child *task.Task, claim RecurringSlotClaim, plan TaskPlan) error {
	if scope.Config.Tools.DelegateAsync || claim.TaskID != child.ID || claim.PlanDigest != plan.Digest || plan.Definition.MaxModelRequests == 0 {
		return ErrTaskConflict
	}
	binding, err := freezeTaskWorkflowDefinition(scope, *child, plan.Definition, 0)
	if err != nil {
		return err
	}
	binding.WorkflowID = limitedRecurringWorkflowID(plan.Digest)
	binding.RecurringSeriesID, binding.RecurringSlotIndex = claim.SeriesID, claim.Slot.Index
	binding.ReviewedPlanDigest = claim.PlanDigest
	if err := child.PrepareWorkflow(binding); err != nil {
		return err
	}
	child.Revision++
	return validateTaskWorkflowBinding(*child)
}

// verifyLimitedRecurringBinding 从独立领取与确认反查冻结授权。历史可读不等于仍能发起新请求。
func verifyLimitedRecurringBinding(ctx context.Context, stateDir string, current task.Task, live *TaskScope) error {
	binding := current.WorkflowBinding
	if binding == nil || !strings.HasPrefix(binding.WorkflowID, limitedRecurringPrefix) {
		return nil
	}
	if binding.WorkflowID != limitedRecurringWorkflowID(binding.ReviewedPlanDigest) || !workflow.DefinitionID(binding.RecurringSeriesID).Valid() || binding.RecurringSlotIndex < 1 {
		return ErrStateCorrupt
	}
	hash := current.WorkspaceHash
	receipts, err := workflowsqlite.OpenScheduleContinuationStore(ctx, recurringScheduleDBPath(stateDir, hash), true)
	if err != nil {
		return fmt.Errorf("%w: missing limited recurring consent: %w", ErrStateCorrupt, err)
	}
	record, err := receipts.Read(ctx, binding.RecurringSeriesID)
	_ = receipts.Close()
	if err != nil {
		return fmt.Errorf("%w: read limited recurring consent: %w", ErrStateCorrupt, err)
	}
	consent, err := projectRecurringSchedule(record, binding.RecurringSeriesID, hash, time.Now())
	if err != nil || consent.Terms.MaxModelRequestsPerSlot == 0 || consent.Terms.MaxModelRequestsPerSlot != binding.MaxModelRequests || consent.Terms.Schedule.ConfigFingerprint != binding.ConfigFingerprint {
		return fmt.Errorf("%w: limited recurring consent mismatch", ErrStateCorrupt)
	}
	slot, err := recurringClaimSlot(consent, binding.RecurringSlotIndex)
	if err != nil {
		return ErrStateCorrupt
	}
	claims, err := workflowsqlite.OpenScheduleContinuationStore(ctx, recurringClaimsDBPath(stateDir, hash), true)
	if err != nil {
		return fmt.Errorf("%w: missing limited recurring claim: %w", ErrStateCorrupt, err)
	}
	claim, err := readRecurringClaim(ctx, claims, slot.ClaimKey)
	_ = claims.Close()
	if err != nil || !recurringClaimMatches(claim, consent, slot.Index) || claim.TaskID != current.ID || binding.ReviewedPlanDigest != claim.PlanDigest {
		return fmt.Errorf("%w: limited recurring claim mismatch", ErrStateCorrupt)
	}
	// 只重建版本一的用户配方，不把后续进度或验收决定带入初始摘要。
	original := task.Task{ID: current.ID, WorkspaceHash: hash, Revision: 1, State: task.Active, Definition: current.Definition, Progress: task.Progress{Remaining: current.Definition.Acceptance}}
	plan, err := recurringChildPlan(original, consent, claim.Slot)
	if err != nil || plan.Digest != claim.PlanDigest || binding.DefinitionID != string(plan.Definition.ID) {
		return fmt.Errorf("%w: limited recurring child plan mismatch", ErrStateCorrupt)
	}
	definition, err := readWorkflowDefinitionArtifact(stateDir, hash, taskWorkflowDefinitionRef(*binding))
	if err != nil || verifyRecurringChildRecipe(TaskScope{StateDir: stateDir}, hash, consent.Terms, TaskPlan{Definition: definition}) != nil {
		return fmt.Errorf("%w: limited recurring definition mismatch", ErrStateCorrupt)
	}
	if live == nil {
		return nil
	}
	service := Service{}
	if err := service.requireRecurringPredecessors(ctx, *live, consent, slot.Index, current.ID); err != nil {
		return err
	}
	if err := service.checkRecurringDraft(ctx, *live, consent.Terms.recurringDraftAnchor()); err != nil {
		return err
	}
	ready, err := service.CheckTaskPlanReadiness(ctx, *live, consent.Terms.TaskID, consent.Terms.Anchor)
	if err != nil {
		return err
	}
	if ready.Definition != consent.Terms.Definition {
		return ErrTaskConflict
	}
	if now := time.Now(); consent.State != "confirmed" || now.Before(slot.At) || !now.Before(slot.ExpiresAt) {
		return fmt.Errorf("%w: limited recurring consent is not live for this slot", workflow.ErrConflict)
	}
	return nil
}
