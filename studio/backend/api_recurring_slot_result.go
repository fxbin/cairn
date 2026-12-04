// [INPUT]: 当前工作区、所选源任务、系列和时隙编号。
// [OUTPUT]: 经核验的领取与工作流阶段，不呈现授权摘要或运行控制。
// [POS]: 仅冷读 App 持久事实，未知不能被解释为成功或可补跑。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"
	"errors"

	"github.com/fxbin/cairn/internal/app"
)

// RecurringSlotResultRequest 固定归属与实际被选中的时隙。
type RecurringSlotResultRequest struct {
	RecurringScheduleLookup
	Index int `json:"index"`
}

// RecurringSlotResultView 分开呈现未领取、任务准备与已核验的关联实例。
type RecurringSlotResultView struct {
	Index         int    `json:"index"`
	State         string `json:"state"`
	TaskID        string `json:"task_id,omitempty"`
	WorkflowID    string `json:"workflow_id,omitempty"`
	WorkflowPhase string `json:"workflow_phase,omitempty"`
}

// ReadRecurringAutomationSlot 仅读当前源任务此系列的精确槽位结果。
func (service *Service) ReadRecurringAutomationSlot(ctx context.Context, request RecurringSlotResultRequest) (RecurringSlotResultView, error) {
	scope, err := recurringDesktopScope(request.RecurringScheduleLookup)
	if err != nil {
		return RecurringSlotResultView{}, err
	}
	receipt, err := service.ReadRecurringAutomation(ctx, request.RecurringScheduleLookup)
	if err != nil {
		return RecurringSlotResultView{}, err
	}
	if request.Index < 1 || request.Index > len(receipt.Slots) {
		return RecurringSlotResultView{}, errInvalid("invalid slot index")
	}
	outcome, err := service.api.service.ReadRecurringSlotPreparation(ctx, scope, request.SeriesID, request.Index)
	if errors.Is(err, app.ErrWorkflowNotFound) {
		return RecurringSlotResultView{Index: request.Index, State: "unclaimed"}, nil
	}
	if err != nil {
		return RecurringSlotResultView{}, err
	}
	return RecurringSlotResultView{
		Index: outcome.Claim.Slot.Index, State: outcome.State, TaskID: string(outcome.Claim.TaskID),
		WorkflowID: outcome.WorkflowID, WorkflowPhase: outcome.WorkflowPhase,
	}, nil
}
