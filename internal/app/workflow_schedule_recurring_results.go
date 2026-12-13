// [INPUT]: 当前工作区与已确认或撤销的有限周期 ID。
// [OUTPUT]: 按时隙顺序给出冷读结果，不暴露内部领取键和确认摘要。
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
	store, err := workflowsqlite.OpenScheduleContinuationStore(ctx, recurringClaimsDBPath(scope.StateDir, hash), true)
	if err != nil && !os.IsNotExist(err) {
		return RecurringScheduleResults{}, err
	}
	if store != nil {
		defer store.Close()
	}
	result := RecurringScheduleResults{SeriesID: id, State: consent.State, Slots: make([]RecurringSlotResult, 0, len(consent.Slots))}
	for _, slot := range consent.Slots {
		if err := ctx.Err(); err != nil {
			return RecurringScheduleResults{}, err
		}
		view := RecurringSlotResult{Index: slot.Index, At: slot.At, ExpiresAt: slot.ExpiresAt, State: "unclaimed"}
		if store != nil {
			outcome, err := service.readRecurringSlotPreparation(ctx, scope, hash, consent, slot, store)
			if err != nil && !errors.Is(err, ErrWorkflowNotFound) {
				return RecurringScheduleResults{}, err
			}
			if err == nil {
				view.State, view.TaskID = outcome.State, outcome.Claim.TaskID
				view.WorkflowID, view.WorkflowPhase = outcome.WorkflowID, outcome.WorkflowPhase
			}
		}
		result.Slots = append(result.Slots, view)
	}
	return result, nil
}
