// [INPUT]: 当前有效的独立周期确认、显式槽位与仍未运行的原配方。
// [OUTPUT]: 唯一持久领取及独立 Task 和计划，以及整个系列时隙的只读结果。
// [POS]: 在同工作区锁下复核并先领取，再写 Task；中断后仅冷读，不重领。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/task"
	tasksqlite "github.com/fxbin/cairn/internal/capabilities/task/sqlite"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
)

// RecurringSlotClaim 锚定一次新任务及计划，不等同于已创建或执行。
type RecurringSlotClaim struct {
	SeriesID      string                         `json:"series_id"`
	ConsentDigest string                         `json:"consent_digest"`
	Slot          workflow.RecurringScheduleSlot `json:"slot"`
	ClaimedAt     time.Time                      `json:"claimed_at"`
	TaskID        TaskID                         `json:"task_id"`
	PlanDigest    string                         `json:"plan_digest"`
}

// RecurringSlotPreparation 区分已领取待对账与已核验的初始新任务。
type RecurringSlotPreparation struct {
	Claim         RecurringSlotClaim `json:"claim"`
	State         string             `json:"state"`
	WorkflowID    string             `json:"workflow_id,omitempty"`
	WorkflowPhase string             `json:"workflow_phase,omitempty"`
}

// PrepareRecurringSlot 仅在准确时窗内为已审阅配方准备独立任务，不执行。
func (service Service) PrepareRecurringSlot(ctx context.Context, scope TaskScope, id string, index int, expected string) (RecurringSlotPreparation, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return RecurringSlotPreparation{}, err
	}
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return RecurringSlotPreparation{}, err
	}
	defer lease.Release()
	consent, err := service.ReadRecurringSchedule(ctx, scope, id)
	if err != nil {
		return RecurringSlotPreparation{}, err
	}
	slot, err := recurringClaimSlot(consent, index)
	if err != nil {
		return RecurringSlotPreparation{}, err
	}
	if consent.State != "confirmed" || expected == "" || consent.Digest != expected ||
		scope.Config.Fingerprint() != consent.Terms.Schedule.ConfigFingerprint {
		return RecurringSlotPreparation{}, fmt.Errorf("%w: exact recurring approval is not live", workflow.ErrConflict)
	}
	if now := time.Now(); now.Before(slot.At) || !now.Before(slot.ExpiresAt) {
		return RecurringSlotPreparation{}, workflow.ErrConflict
	}
	if err := service.checkRecurringDraft(ctx, scope, consent.Terms.recurringDraftAnchor()); err != nil {
		return RecurringSlotPreparation{}, err
	}
	ready, err := service.CheckReviewedTaskExecution(ctx, scope, consent.Terms.TaskID, consent.Terms.Anchor)
	if err != nil {
		return RecurringSlotPreparation{}, err
	}
	if ready.Definition != consent.Terms.Definition {
		return RecurringSlotPreparation{}, ErrTaskConflict
	}
	source, err := service.GetTask(ctx, scope, ready.TaskID)
	if err != nil {
		return RecurringSlotPreparation{}, err
	}
	child, err := task.New(hash, source.Definition, time.Now().UTC())
	if err != nil {
		return RecurringSlotPreparation{}, err
	}
	plan, err := proposeTaskPlan(TaskView{Task: child}, 0)
	if err != nil {
		return RecurringSlotPreparation{}, err
	}
	if err := verifyRecurringChildRecipe(scope, hash, ready.Definition, plan); err != nil {
		return RecurringSlotPreparation{}, err
	}
	now := time.Now().UTC()
	if now.Before(slot.At) || !now.Before(slot.ExpiresAt) {
		return RecurringSlotPreparation{}, workflow.ErrConflict
	}
	claim := RecurringSlotClaim{SeriesID: id, ConsentDigest: expected, Slot: slot, ClaimedAt: now, TaskID: child.ID, PlanDigest: plan.Digest}
	body, digest, err := encodeRecurringClaim(claim)
	if err != nil {
		return RecurringSlotPreparation{}, err
	}
	store, err := workflowsqlite.OpenScheduleContinuationStore(ctx, recurringClaimsDBPath(scope.StateDir, hash), false)
	if err != nil {
		return RecurringSlotPreparation{}, err
	}
	err = store.InsertOnce(ctx, slot.ClaimKey, workflowsqlite.ScheduleContinuationRecord{Body: body, Digest: digest, ConfirmedAt: now})
	_ = store.Close()
	if err != nil {
		return RecurringSlotPreparation{}, err
	}
	result := RecurringSlotPreparation{Claim: claim, State: "claimed_needs_reconciliation"}
	tasks, err := tasksqlite.Open(ctx, scope.databasePath(hash), false)
	if err != nil {
		return result, err
	}
	defer tasks.Close()
	if err := tasks.Create(ctx, child); err != nil {
		return result, err
	}
	definition := plan.Definition
	if _, err := service.saveWorkflowDefinition(ctx, WorkflowScope(scope), WorkflowDefinitionDraft{ID: definition.ID, Name: definition.Name, Nodes: definition.Nodes, Verification: definition.Verification}, 0); err != nil {
		return result, err
	}
	result.State = "prepared"
	return result, nil
}

// ReadRecurringSlotPreparation 冷读领取并校验实际创建证据；无法匹配时仅保留待对账。
func (service Service) ReadRecurringSlotPreparation(ctx context.Context, scope TaskScope, id string, index int) (RecurringSlotPreparation, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return RecurringSlotPreparation{}, err
	}
	consent, err := service.ReadRecurringSchedule(ctx, scope, id)
	if err != nil {
		return RecurringSlotPreparation{}, err
	}
	slot, err := recurringClaimSlot(consent, index)
	if err != nil {
		return RecurringSlotPreparation{}, err
	}
	store, err := workflowsqlite.OpenScheduleContinuationStore(ctx, recurringClaimsDBPath(scope.StateDir, hash), true)
	if os.IsNotExist(err) {
		return RecurringSlotPreparation{}, ErrWorkflowNotFound
	}
	if err != nil {
		return RecurringSlotPreparation{}, err
	}
	defer store.Close()
	return service.readRecurringSlotPreparation(ctx, scope, hash, consent, slot, store)
}

// readRecurringSlotPreparation 只在指定工作区已核验的计划和时隙内解释领取记录。
func (service Service) readRecurringSlotPreparation(ctx context.Context, scope TaskScope, hash string, consent RecurringScheduleView, slot workflow.RecurringScheduleSlot, store *workflowsqlite.ScheduleContinuationStore) (RecurringSlotPreparation, error) {
	record, err := store.Read(ctx, slot.ClaimKey)
	if errors.Is(err, sql.ErrNoRows) {
		return RecurringSlotPreparation{}, ErrWorkflowNotFound
	}
	if err != nil {
		return RecurringSlotPreparation{}, err
	}
	var claim RecurringSlotClaim
	if err := json.Unmarshal(record.Body, &claim); err != nil {
		return RecurringSlotPreparation{}, ErrStateCorrupt
	}
	body, digest, err := encodeRecurringClaim(claim)
	if err != nil || !bytes.Equal(record.Body, body) || record.Digest != digest || record.RevokedAt != nil ||
		claim.SeriesID != consent.Terms.Schedule.ID || claim.ConsentDigest != consent.Digest || claim.Slot != slot || !claim.ClaimedAt.Equal(record.ConfirmedAt) ||
		claim.ClaimedAt.Before(slot.At) || !claim.ClaimedAt.Before(slot.ExpiresAt) || claim.TaskID == consent.Terms.TaskID ||
		!workflow.DefinitionID(claim.TaskID).Valid() {
		return RecurringSlotPreparation{}, ErrStateCorrupt
	}
	result := RecurringSlotPreparation{Claim: claim, State: "claimed_needs_reconciliation"}
	child, err := service.GetTask(ctx, scope, claim.TaskID)
	if err != nil {
		return result, nil
	}
	if binding := child.WorkflowBinding; binding != nil {
		if !binding.Attached || binding.AuthorizedRevision != 1 || binding.DefinitionRevision != 1 ||
			binding.ReviewedPlanDigest != claim.PlanDigest || binding.ConfigFingerprint != consent.Terms.Schedule.ConfigFingerprint ||
			child.Workflow == nil || child.Workflow.WorkflowID != binding.WorkflowID || child.Workflow.TaskID != string(child.ID) {
			return result, nil
		}
		ref := taskWorkflowDefinitionRef(*binding)
		if child.Workflow.Definition == nil || *child.Workflow.Definition != ref {
			return result, nil
		}
		definition, err := readWorkflowDefinitionArtifact(scope.StateDir, hash, ref)
		if err != nil || verifyRecurringChildRecipe(scope, hash, consent.Terms.Definition, TaskPlan{Definition: definition}) != nil {
			return result, nil
		}
		result.State, result.WorkflowID, result.WorkflowPhase = "workflow_linked", child.Workflow.WorkflowID, child.Workflow.Phase
		return result, nil
	}
	ready, err := service.CheckTaskPlanReadiness(ctx, scope, claim.TaskID, TaskPlanReviewAnchor{TaskRevision: 1, DefinitionRevision: 1, Digest: claim.PlanDigest})
	if err != nil {
		return result, nil
	}
	plan, err := service.ReadWorkflowDefinition(ctx, WorkflowScope(scope), ready.Definition.ID, ready.Definition.Revision)
	if err != nil {
		return result, nil
	}
	if err := verifyRecurringChildRecipe(scope, hash, consent.Terms.Definition, TaskPlan{Definition: plan}); err != nil {
		return result, nil
	}
	result.State = "prepared"
	return result, nil
}

// recurringClaimSlot 只选择审核时精确编号的槽位。
func recurringClaimSlot(consent RecurringScheduleView, index int) (workflow.RecurringScheduleSlot, error) {
	if index < 1 || index > len(consent.Slots) {
		return workflow.RecurringScheduleSlot{}, workflow.ErrConflict
	}
	return consent.Slots[index-1], nil
}

// verifyRecurringChildRecipe 只允许变化运行身份；不复制历史进度、不改变已审阅步骤。
func verifyRecurringChildRecipe(scope TaskScope, hash string, ref WorkflowDefinitionRef, plan TaskPlan) error {
	source, err := readWorkflowDefinitionArtifact(scope.StateDir, hash, ref)
	if err != nil {
		return err
	}
	source.ID, source.Revision = plan.Definition.ID, plan.Definition.Revision
	left, err := json.Marshal(source)
	if err != nil {
		return err
	}
	right, err := json.Marshal(plan.Definition)
	if err != nil {
		return err
	}
	if !bytes.Equal(left, right) {
		return fmt.Errorf("%w: recurring recipe must match a fresh task without prior progress", ErrTaskConflict)
	}
	return nil
}

// encodeRecurringClaim 独立版本的摘要绑定周期确认、时隙和生成任务。
func encodeRecurringClaim(claim RecurringSlotClaim) ([]byte, string, error) {
	body, err := json.Marshal(claim)
	if err != nil {
		return nil, "", err
	}
	digest := sha256.Sum256(append([]byte("cairn-recurring-slot-claim-v1\x00"), body...))
	return body, fmt.Sprintf("sha256:%x", digest), nil
}

// recurringClaimsDBPath 分离独立领取记录，不能被一次性授权消费。
func recurringClaimsDBPath(stateDir, hash string) string {
	return filepath.Join(filepath.Dir(scheduleRegistrationDBPath(stateDir, hash)), "schedule-recurring-claims.db")
}
