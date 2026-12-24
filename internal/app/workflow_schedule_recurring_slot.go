// [INPUT]: 当前有效的独立周期确认、显式槽位与仍未运行的原配方。
// [OUTPUT]: 唯一持久领取、不继承 Issue 来源的独立 Task 和计划；限额任务首写即绑定，不暴露未授权中间态。
// [POS]: 同工作区锁内复核顺序策略并先领取，再写 Task；中断后仅冷读，不重领，冷读与顺序门共用单槽验收依据。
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
	if err := service.requireRecurringPredecessors(ctx, scope, consent, slot.Index, ""); err != nil {
		return RecurringSlotPreparation{}, err
	}
	ready, err := service.checkRecurringSource(ctx, scope, consent.Terms)
	if err != nil {
		return RecurringSlotPreparation{}, err
	}
	source, err := service.GetTask(ctx, scope, ready.TaskID)
	if err != nil {
		return RecurringSlotPreparation{}, err
	}
	// 新时隙只复用已审阅的配方，原任务的 Issue 来源不能作为新任务的创建声明。
	recipe := source.Definition
	recipe.IssueSource = nil
	child, err := task.New(hash, recipe, time.Now().UTC())
	if err != nil {
		return RecurringSlotPreparation{}, err
	}
	plan, err := recurringChildPlan(child, consent, slot)
	if err != nil {
		return RecurringSlotPreparation{}, err
	}
	if err := verifyRecurringChildRecipe(scope, hash, consent.Terms, plan); err != nil {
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
	if plan.Definition.MaxModelRequests != 0 {
		if err := bindLimitedRecurringTask(scope, &child, claim, plan); err != nil {
			return result, err
		}
	}
	if err := tasks.Create(ctx, child); err != nil {
		return result, err
	}
	if child.WorkflowBinding != nil {
		result.State = "prepared"
		return result, nil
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
	result, _, err := service.readRecurringSlotEvidence(ctx, scope, hash, consent, slot, store)
	return result, err
}

// readRecurringSlotEvidence 复用领取核验和 Task 冷读，核对有限额绑定的系列/槽位后将关联证据传给顺序门。
func (service Service) readRecurringSlotEvidence(ctx context.Context, scope TaskScope, hash string, consent RecurringScheduleView, slot workflow.RecurringScheduleSlot, store *workflowsqlite.ScheduleContinuationStore) (RecurringSlotPreparation, TaskView, error) {
	claim, err := readRecurringClaim(ctx, store, slot.ClaimKey)
	if err != nil {
		return RecurringSlotPreparation{}, TaskView{}, err
	}
	if !recurringClaimMatches(claim, consent, slot.Index) {
		return RecurringSlotPreparation{}, TaskView{}, ErrStateCorrupt
	}
	result := RecurringSlotPreparation{Claim: claim, State: "claimed_needs_reconciliation"}
	child, err := service.GetTask(ctx, scope, claim.TaskID)
	if err != nil {
		return result, TaskView{}, nil
	}
	if binding := child.WorkflowBinding; binding != nil {
		if binding.MaxModelRequests != consent.Terms.MaxModelRequestsPerSlot || binding.AuthorizedRevision != 1 || binding.DefinitionRevision != 1 ||
			binding.ReviewedPlanDigest != claim.PlanDigest || binding.ConfigFingerprint != consent.Terms.Schedule.ConfigFingerprint ||
			(binding.MaxModelRequests != 0 && (binding.RecurringSeriesID != claim.SeriesID || binding.RecurringSlotIndex != claim.Slot.Index)) {
			return result, TaskView{}, nil
		}
		if !binding.Attached {
			if binding.MaxModelRequests != 0 && child.State == task.Active && child.Revision == 2 && len(child.Assignments) == 0 {
				result.State = "prepared"
			}
			return result, TaskView{}, nil
		}
		if child.Workflow == nil || child.Workflow.WorkflowID != binding.WorkflowID || child.Workflow.TaskID != string(child.ID) {
			return result, TaskView{}, nil
		}
		ref := taskWorkflowDefinitionRef(*binding)
		if child.Workflow.Definition == nil || *child.Workflow.Definition != ref {
			return result, TaskView{}, nil
		}
		definition, err := readWorkflowDefinitionArtifact(scope.StateDir, hash, ref)
		if err != nil || verifyRecurringChildRecipe(scope, hash, consent.Terms, TaskPlan{Definition: definition}) != nil {
			return result, TaskView{}, nil
		}
		result.State, result.WorkflowID, result.WorkflowPhase = "workflow_linked", child.Workflow.WorkflowID, child.Workflow.Phase
		return result, child, nil
	}
	if consent.Terms.MaxModelRequestsPerSlot != 0 {
		return result, TaskView{}, nil
	}
	ready, err := service.CheckTaskPlanReadiness(ctx, scope, claim.TaskID, TaskPlanReviewAnchor{TaskRevision: 1, DefinitionRevision: 1, Digest: claim.PlanDigest})
	if err != nil {
		return result, TaskView{}, nil
	}
	plan, err := service.ReadWorkflowDefinition(ctx, WorkflowScope(scope), ready.Definition.ID, ready.Definition.Revision)
	if err != nil {
		return result, TaskView{}, nil
	}
	if err := verifyRecurringChildRecipe(scope, hash, consent.Terms, TaskPlan{Definition: plan}); err != nil {
		return result, TaskView{}, nil
	}
	result.State = "prepared"
	return result, TaskView{}, nil
}

// recurringSlotAccepted 只核对本槽领取关联、任务验收与工作流终态，不代表允许启动下一槽。
// GetTask 已按实际 Run、通过报告和验收制品重验 Completion，不能用裸 Workflow 终态代替。
func recurringSlotAccepted(result RecurringSlotPreparation, owner TaskView) bool {
	return result.State == "workflow_linked" && owner.State == task.Completed && owner.Completion != nil &&
		owner.Workflow != nil && owner.Workflow.Finished && owner.Workflow.FinishState == workflow.RunStateCompleted &&
		!owner.Workflow.Paused && owner.Workflow.PendingReconcile == nil && len(owner.Workflow.RequiresReconcile) == 0
}

// requireRecurringPredecessors 在现有工作区锁内检查已选时隙的全部前序（最多七个）。
// 缺失、过期未领取、领取未成形、尚未完成以及无完整验收锚点均不能推进。
func (service Service) requireRecurringPredecessors(ctx context.Context, scope TaskScope, consent RecurringScheduleView, index int, currentTask TaskID) error {
	if !consent.Terms.Sequential || index == 1 {
		return nil
	}
	if _, err := recurringClaimSlot(consent, index); err != nil {
		return err
	}
	hash := consent.Terms.Schedule.WorkspaceHash
	store, err := workflowsqlite.OpenScheduleContinuationStore(ctx, recurringClaimsDBPath(scope.StateDir, hash), true)
	if os.IsNotExist(err) {
		return fmt.Errorf("%w: sequential slot %d requires an accepted predecessor; no earlier claim exists", workflow.ErrConflict, index)
	}
	if err != nil {
		return err
	}
	defer store.Close()
	seen := map[TaskID]struct{}{currentTask: {}}
	for i := index - 2; i >= 0; i-- {
		prior := consent.Slots[i]
		result, owner, err := service.readRecurringSlotEvidence(ctx, scope, hash, consent, prior, store)
		if errors.Is(err, ErrWorkflowNotFound) {
			return fmt.Errorf("%w: sequential slot %d cannot skip missing slot %d", workflow.ErrConflict, index, prior.Index)
		}
		if err != nil {
			return err
		}
		if !recurringSlotAccepted(result, owner) {
			return fmt.Errorf("%w: sequential slot %d requires completed workflow and accepted task for slot %d", workflow.ErrConflict, index, prior.Index)
		}
		if _, duplicate := seen[owner.ID]; duplicate {
			return fmt.Errorf("%w: sequential slots share a task identity", ErrStateCorrupt)
		}
		seen[owner.ID] = struct{}{}
	}
	return nil
}

// recurringClaimSlot 只选择审核时精确编号的槽位。
func recurringClaimSlot(consent RecurringScheduleView, index int) (workflow.RecurringScheduleSlot, error) {
	if index < 1 || index > len(consent.Slots) {
		return workflow.RecurringScheduleSlot{}, workflow.ErrConflict
	}
	return consent.Slots[index-1], nil
}

// verifyRecurringChildRecipe 只允许变化运行身份；不复制历史进度、不改变已审阅步骤。
func verifyRecurringChildRecipe(scope TaskScope, hash string, terms RecurringScheduleTerms, plan TaskPlan) error {
	source, err := readWorkflowDefinitionArtifact(scope.StateDir, hash, terms.Definition)
	if err != nil {
		return err
	}
	if source.MaxModelRequests != 0 {
		return ErrTaskConflict
	}
	source.MaxModelRequests = terms.MaxModelRequestsPerSlot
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

// readRecurringClaim 核验领取键与原始规范字节，不用被替换的任务或对账残片推断身份。
func readRecurringClaim(ctx context.Context, store *workflowsqlite.ScheduleContinuationStore, key string) (RecurringSlotClaim, error) {
	record, err := store.Read(ctx, key)
	if errors.Is(err, sql.ErrNoRows) {
		return RecurringSlotClaim{}, ErrWorkflowNotFound
	}
	if err != nil {
		return RecurringSlotClaim{}, err
	}
	var claim RecurringSlotClaim
	if err := json.Unmarshal(record.Body, &claim); err != nil {
		return RecurringSlotClaim{}, ErrStateCorrupt
	}
	body, digest, err := encodeRecurringClaim(claim)
	if err != nil || !bytes.Equal(record.Body, body) || record.Digest != digest || record.RevokedAt != nil ||
		claim.Slot.ClaimKey != key || !claim.ClaimedAt.Equal(record.ConfirmedAt) || !workflow.DefinitionID(claim.TaskID).Valid() ||
		claim.ClaimedAt.Before(claim.Slot.At) || !claim.ClaimedAt.Before(claim.Slot.ExpiresAt) {
		return RecurringSlotClaim{}, ErrStateCorrupt
	}
	return claim, nil
}

// recurringClaimMatches 同时核对所属确认、确切槽位及独立新任务。
func recurringClaimMatches(claim RecurringSlotClaim, consent RecurringScheduleView, index int) bool {
	slot, err := recurringClaimSlot(consent, index)
	return err == nil && claim.SeriesID == consent.Terms.Schedule.ID && claim.ConsentDigest == consent.Digest && claim.Slot == slot && claim.TaskID != consent.Terms.TaskID
}
