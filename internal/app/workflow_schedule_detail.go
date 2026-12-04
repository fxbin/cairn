// [INPUT]: 当前工作区与一个调度登记 ID。
// [OUTPUT]: 分开呈现冻结确认、持久领取和经对账的 Run 事实。
// [POS]: Studio 只读取原事实源；不会刷新、写入或重新派发。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"
	"os"
	"time"
)

// WorkflowScheduleDetail 只表示读取时核验出的历史事实，不声明调度器正在工作。
type WorkflowScheduleDetail struct {
	Registration WorkflowScheduleCatalogItem       `json:"registration"`
	Confirmation *WorkflowScheduleConfirmationFact `json:"confirmation,omitempty"`
	Dispatch     *WorkflowScheduleDispatchFact     `json:"dispatch,omitempty"`
}

// WorkflowScheduleConfirmationFact 保留确认时间和结果，不返回确认摘要或授权条款。
type WorkflowScheduleConfirmationFact struct {
	State       string     `json:"state"`
	ConfirmedAt time.Time  `json:"confirmed_at"`
	ExpiresAt   time.Time  `json:"expires_at"`
	RevokedAt   *time.Time `json:"revoked_at,omitempty"`
}

// WorkflowScheduleDispatchFact 不用领取推断 Run；仅返回对账实际观测的运行。
type WorkflowScheduleDispatchFact struct {
	Slot       time.Time `json:"slot"`
	ClaimedAt  time.Time `json:"claimed_at"`
	State      string    `json:"state"`
	Reason     string    `json:"reason,omitempty"`
	FirstRunID string    `json:"first_run_id,omitempty"`
	RunID      string    `json:"run_id,omitempty"`
	RunPhase   string    `json:"run_phase,omitempty"`
}

// ReadWorkflowScheduleDetail 先核验登记与确认，再读取已领取时隙的权威对账。
func (service Service) ReadWorkflowScheduleDetail(ctx context.Context, scope TaskScope, id string) (WorkflowScheduleDetail, error) {
	draft, err := service.ReadWorkflowScheduleRegistration(ctx, scope, id)
	if err != nil {
		return WorkflowScheduleDetail{}, err
	}
	result := WorkflowScheduleDetail{
		Registration: WorkflowScheduleCatalogItem{ID: draft.ID, TaskID: TaskID(draft.TaskID), TaskRevision: draft.TaskRevision, FirstAt: draft.FirstAt},
	}
	consent, err := service.ReadWorkflowScheduleAuthorization(ctx, scope, id)
	if errors.Is(err, ErrWorkflowNotFound) {
		return result, nil
	}
	if err != nil {
		return WorkflowScheduleDetail{}, err
	}
	result.Confirmation = &WorkflowScheduleConfirmationFact{
		State: consent.State, ConfirmedAt: consent.ConfirmedAt, ExpiresAt: consent.Terms.ExpiresAt, RevokedAt: consent.RevokedAt,
	}
	// 区分尚无领取和领取存在但后续对账来源缺失。后者不是没有派发。
	claim, err := service.ReadWorkflowScheduleDispatch(ctx, scope, id)
	if errors.Is(err, ErrWorkflowNotFound) {
		return result, nil
	}
	if err != nil {
		return WorkflowScheduleDetail{}, err
	}
	result.Dispatch = &WorkflowScheduleDispatchFact{Slot: claim.Slot, ClaimedAt: claim.ClaimedAt, State: "needs_reconciliation", Reason: "dispatch_source_unavailable"}
	view, err := service.ReconcileWorkflowScheduleDispatch(ctx, scope, id)
	if errors.Is(err, ErrWorkflowNotFound) || errors.Is(err, ErrTaskNotFound) || errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return WorkflowScheduleDetail{}, err
	}
	result.Dispatch.State, result.Dispatch.Reason = view.State, view.Reason
	result.Dispatch.FirstRunID = string(view.FirstRunID)
	result.Dispatch.RunID, result.Dispatch.RunPhase = string(view.CurrentRunID), view.CurrentRunPhase
	return result, nil
}
