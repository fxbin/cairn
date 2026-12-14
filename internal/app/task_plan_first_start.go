// [INPUT]: 用户明确发出的首次开始请求、当前任务修订和准备绑定身份。
// [OUTPUT]: 只允许当前未挂接的审阅计划进入既有执行链，不将首启变为重试。
// [POS]: App 在原工作区锁内复核绑定；限额周期只认内部领取；定时调度与后续继续各自独立。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// PreparedTaskFirstStartOptions 锚定用户看到的任务版本和已准备的计划。
type PreparedTaskFirstStartOptions struct {
	Revision           uint64
	WorkflowID         workflow.ID
	DefinitionRevision uint64
	OnEvent            EventSink
	recurringClaim     *RecurringSlotClaim
}

// StartPreparedTaskWorkflow 不创建新的计划或准备绑定，拒绝已消费的首次开始入口。
func (service Service) StartPreparedTaskWorkflow(ctx context.Context, scope TaskScope, id TaskID, options PreparedTaskFirstStartOptions) (TaskView, error) {
	if options.Revision == 0 || options.WorkflowID == "" || options.DefinitionRevision == 0 {
		return TaskView{}, fmt.Errorf("%w: first start requires the observed task and prepared workflow revisions", ErrTaskConflict)
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return TaskView{}, err
	}
	view, attached, err := service.attachTaskWorkflow(ctx, scope, hash, id, nil, &options)
	if err != nil {
		return view, err
	}
	if !attached {
		return view, ErrTaskConflict
	}
	return service.driveTaskWorkflow(ctx, scope, view, options.OnEvent)
}

// checkPreparedTaskFirstStart 检查已准备身份；先前创建过实例时要求单独对账而不自动补跑。
func checkPreparedTaskFirstStart(ctx context.Context, scope TaskScope, hash string, view TaskView, options PreparedTaskFirstStartOptions) error {
	binding := view.WorkflowBinding
	if view.Revision != options.Revision || binding == nil || binding.Attached ||
		workflow.ID(binding.WorkflowID) != options.WorkflowID || binding.DefinitionRevision != options.DefinitionRevision ||
		binding.ReviewedPlanDigest == "" || len(view.Assignments) != 0 {
		return ErrTaskConflict
	}
	if workflow.IsScheduleDispatchWorkflowID(options.WorkflowID) {
		return ErrScheduleInitialStartRequired
	}
	_, err := readTaskWorkflowSnapshot(ctx, scope.StateDir, hash, view.Task)
	if errors.Is(err, ErrWorkflowNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%w: prepared workflow instance already exists; inspect it before continuing", ErrTaskConflict)
}
