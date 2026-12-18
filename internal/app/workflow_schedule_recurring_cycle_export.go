// [INPUT]: 同一显式本地作用域中的周期 ID、选中的时隙编号及可选旧导出摘要。
// [OUTPUT]: 仅含已经核验的周期验收锚点，不出示批准材料或审查正文。
// [POS]: 复用周期领取、任务验收和工作流终态的原始冷读路径；不创建、续跑或发布。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/contract"
)

const recurringCycleExportVersion = 1

// RecurringCycleExport 是历史验收交接。摘要只绑定当前选中的历史证据，不表示周期仍有权限。
type RecurringCycleExport struct {
	Version       int                      `json:"version"`
	SeriesID      string                   `json:"series_id"`
	WorkspaceHash string                   `json:"workspace_hash"`
	Cycles        []RecurringAcceptedCycle `json:"cycles"`
	ReviewOnly    bool                     `json:"review_only"`
	Digest        string                   `json:"digest,omitempty"`
}

// RecurringAcceptedCycle 指向同一周期已验收的独立任务、工作流和独立审查来源。
type RecurringAcceptedCycle struct {
	SlotIndex        int                       `json:"slot_index"`
	ScheduledAt      time.Time                 `json:"scheduled_at"`
	TaskID           TaskID                    `json:"task_id"`
	TaskRevision     uint64                    `json:"task_revision"`
	WorkflowID       string                    `json:"workflow_id"`
	WorkflowSequence uint64                    `json:"workflow_sequence"`
	ReviewRunID      string                    `json:"review_run_id"`
	ReviewSequence   uint64                    `json:"review_sequence"`
	ReviewEventHash  string                    `json:"review_event_hash"`
	AcceptanceDigest string                    `json:"acceptance_digest"`
	EvidenceSHA256   string                    `json:"evidence_sha256"`
	Criteria         []RecurringCycleCriterion `json:"criteria"`
}

// RecurringCycleCriterion 保留逐项结论，不附原始理由、数据、指令或制品引用。
type RecurringCycleCriterion struct {
	CriterionID string                     `json:"criterion_id"`
	Required    bool                       `json:"required"`
	Verdict     contract.EvaluationVerdict `json:"verdict"`
}

// ExportRecurringCycles 重核每个指定时隙。不完整或超出范围时整组失败，不输出部分结果。
func (service Service) ExportRecurringCycles(ctx context.Context, scope TaskScope, id string, indices []int, expected string) (RecurringCycleExport, error) {
	if scope.Workspace == "" || scope.StateDir == "" || len(indices) == 0 {
		return RecurringCycleExport{}, fmt.Errorf("%w: explicit scope and at least one slot are required", workflow.ErrConflict)
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return RecurringCycleExport{}, err
	}
	consent, err := service.ReadRecurringSchedule(ctx, scope, id)
	if err != nil {
		return RecurringCycleExport{}, err
	}
	if len(indices) > len(consent.Slots) {
		return RecurringCycleExport{}, fmt.Errorf("%w: too many selected slots", workflow.ErrConflict)
	}
	selected := slices.Clone(indices)
	slices.Sort(selected)
	for position, index := range selected {
		if _, err := recurringClaimSlot(consent, index); err != nil || position > 0 && selected[position-1] == index {
			return RecurringCycleExport{}, fmt.Errorf("%w: each selected slot must be distinct and present in the series", workflow.ErrConflict)
		}
	}
	store, err := workflowsqlite.OpenScheduleContinuationStore(ctx, recurringClaimsDBPath(scope.StateDir, hash), true)
	if os.IsNotExist(err) {
		return RecurringCycleExport{}, ErrTaskUnverified
	}
	if err != nil {
		return RecurringCycleExport{}, err
	}
	defer store.Close()

	result := RecurringCycleExport{Version: recurringCycleExportVersion, SeriesID: id, WorkspaceHash: hash, ReviewOnly: true,
		Cycles: make([]RecurringAcceptedCycle, 0, len(selected))}
	seen := make(map[TaskID]struct{}, len(selected))
	for _, index := range selected {
		if err := ctx.Err(); err != nil {
			return RecurringCycleExport{}, err
		}
		slot := consent.Slots[index-1]
		outcome, owner, err := service.readRecurringSlotEvidence(ctx, scope, hash, consent, slot, store)
		if err != nil {
			return RecurringCycleExport{}, fmt.Errorf("recurring slot %d: %w", index, err)
		}
		cycle, err := projectRecurringAcceptedCycle(slot, outcome, owner)
		if err != nil {
			return RecurringCycleExport{}, fmt.Errorf("recurring slot %d: %w", index, err)
		}
		if _, duplicate := seen[cycle.TaskID]; duplicate {
			return RecurringCycleExport{}, ErrStateCorrupt
		}
		seen[cycle.TaskID] = struct{}{}
		result.Cycles = append(result.Cycles, cycle)
	}
	digest, err := canonicaljson.Fingerprint("cairn.workflow.recurring-cycle-export.v1", result)
	if err != nil {
		return RecurringCycleExport{}, err
	}
	if expected != "" && expected != digest {
		return RecurringCycleExport{}, fmt.Errorf("%w: recurring cycle export does not match the pinned digest", workflow.ErrConflict)
	}
	result.Digest = digest
	return result, nil
}

// projectRecurringAcceptedCycle 只投影现有周期门和 GetTask 已完成核验的验收事实。
func projectRecurringAcceptedCycle(slot workflow.RecurringScheduleSlot, outcome RecurringSlotPreparation, owner TaskView) (RecurringAcceptedCycle, error) {
	if !recurringSlotAccepted(outcome, owner) {
		return RecurringAcceptedCycle{}, ErrTaskUnverified
	}
	completion := owner.Completion
	status := owner.Workflow
	if completion.EvidenceRef == nil || status.Verification == nil {
		return RecurringAcceptedCycle{}, ErrStateCorrupt
	}
	verdicts := status.Verification.Evaluation.Criteria
	cycle := RecurringAcceptedCycle{
		SlotIndex: slot.Index, ScheduledAt: slot.At, TaskID: owner.ID, TaskRevision: owner.Revision,
		WorkflowID: status.WorkflowID, WorkflowSequence: status.Sequence,
		ReviewRunID: string(completion.RunID), ReviewSequence: completion.Sequence, ReviewEventHash: completion.EventHash,
		AcceptanceDigest: completion.AcceptanceDigest, EvidenceSHA256: completion.EvidenceRef.SHA256,
		Criteria: make([]RecurringCycleCriterion, 0, len(verdicts)),
	}
	for _, verdict := range verdicts {
		cycle.Criteria = append(cycle.Criteria, RecurringCycleCriterion{
			CriterionID: verdict.CriterionID, Required: verdict.Required, Verdict: verdict.Verdict,
		})
	}
	return cycle, nil
}
