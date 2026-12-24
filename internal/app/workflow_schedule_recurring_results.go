// [INPUT]: 当前工作区与已确认或撤销的有限周期 ID。
// [OUTPUT]: 按时隙顺序给出冷读结果及已核验的单槽验收事实，不暴露内部领取键和确认摘要。
// [POS]: 复用持久证据，不执行、补跑或推断进程存活。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"
	"os"
	"time"

	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
)

// RecurringScheduleResults 区分周期确认状态与各时隙的独立执行证据。
type RecurringScheduleResults struct {
	SeriesID string                `json:"series_id"`
	State    string                `json:"state"`
	Slots    []RecurringSlotResult `json:"slots"`
}

// RecurringSlotResult 返回经核验的任务和工作流身份，不表示仍可启动。
type RecurringSlotResult struct {
	Index         int       `json:"index"`
	At            time.Time `json:"at"`
	ExpiresAt     time.Time `json:"expires_at"`
	State         string    `json:"state"`
	TaskID        TaskID    `json:"task_id,omitempty"`
	WorkflowID    string    `json:"workflow_id,omitempty"`
	WorkflowPhase string    `json:"workflow_phase,omitempty"`
	// 仅在验收证据齐备时输出；缺省不表示拒绝，也不判断后续时隙能否启动。
	AcceptedPredecessorEvidence bool `json:"accepted_predecessor_evidence,omitempty"`
}

// ReadRecurringScheduleResults 冷读全部固定时隙；未知系列或破损回执不解释成未领取。
func (service Service) ReadRecurringScheduleResults(ctx context.Context, scope TaskScope, id string) (RecurringScheduleResults, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return RecurringScheduleResults{}, err
	}
	consent, err := service.ReadRecurringSchedule(ctx, scope, id)
	if err != nil {
		return RecurringScheduleResults{}, err
	}
	return service.readRecurringScheduleResults(ctx, scope, hash, consent, nil)
}

// readRecurringScheduleResults 用调用方已核验的同一份确认和时隙解释领取；拒绝重复任务身份，可选返回同次验收锚点。
func (service Service) readRecurringScheduleResults(ctx context.Context, scope TaskScope, hash string, consent RecurringScheduleView, observeAccepted func(int, TaskView)) (RecurringScheduleResults, error) {
	if consent.Terms.Schedule.WorkspaceHash != hash {
		return RecurringScheduleResults{}, ErrStateCorrupt
	}
	store, err := workflowsqlite.OpenScheduleContinuationStore(ctx, recurringClaimsDBPath(scope.StateDir, hash), true)
	if err != nil && !os.IsNotExist(err) {
		return RecurringScheduleResults{}, err
	}
	if store != nil {
		defer store.Close()
	}
	result := RecurringScheduleResults{SeriesID: consent.Terms.Schedule.ID, State: consent.State, Slots: make([]RecurringSlotResult, 0, len(consent.Slots))}
	seen := make(map[TaskID]struct{}, len(consent.Slots))
	for _, slot := range consent.Slots {
		if err := ctx.Err(); err != nil {
			return RecurringScheduleResults{}, err
		}
		view := RecurringSlotResult{Index: slot.Index, At: slot.At, ExpiresAt: slot.ExpiresAt, State: "unclaimed"}
		if store != nil {
			outcome, owner, err := service.readRecurringSlotEvidence(ctx, scope, hash, consent, slot, store)
			if err != nil && !errors.Is(err, ErrWorkflowNotFound) {
				return RecurringScheduleResults{}, err
			}
			if err == nil {
				if _, duplicate := seen[outcome.Claim.TaskID]; duplicate {
					return RecurringScheduleResults{}, ErrStateCorrupt
				}
				seen[outcome.Claim.TaskID] = struct{}{}
				view.State, view.TaskID = outcome.State, outcome.Claim.TaskID
				view.WorkflowID, view.WorkflowPhase = outcome.WorkflowID, outcome.WorkflowPhase
				view.AcceptedPredecessorEvidence = recurringSlotAccepted(outcome, owner)
				if view.AcceptedPredecessorEvidence && observeAccepted != nil {
					observeAccepted(slot.Index, owner)
				}
			}
		}
		result.Slots = append(result.Slots, view)
	}
	return result, nil
}
