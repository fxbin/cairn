// [INPUT]: 当前工作区、任务身份与 Studio 已观察到的任务修订。
// [OUTPUT]: 绑定已保存模板基线的确定性计划预览，不保存或派发。
// [POS]: App 复用原任务规划内核，不调用 Provider。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"
	"fmt"
)

// PreviewTaskPlanReview 复核用户看到的 Task 版本，以当前最新已保存模板为提议基线。
func (service Service) PreviewTaskPlanReview(ctx context.Context, scope TaskScope, id TaskID, revision uint64) (TaskPlan, error) {
	if revision == 0 {
		return TaskPlan{}, fmt.Errorf("%w: preview requires the observed task revision", ErrTaskConflict)
	}
	view, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return TaskPlan{}, err
	}
	if view.Revision != revision {
		return TaskPlan{}, fmt.Errorf("%w: refresh the task before reviewing a plan", ErrTaskConflict)
	}
	_, ref, err := service.ReadWorkflowDefinitionSnapshot(ctx, WorkflowScope(scope), taskPlanDefinitionID(id), 0)
	if err != nil && !errors.Is(err, ErrWorkflowDefinitionNotFound) {
		return TaskPlan{}, err
	}
	return proposeTaskPlan(view, ref.Revision)
}
