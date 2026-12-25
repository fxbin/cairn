// [INPUT]: 当前工作区、任务身份与 Studio 已观察到的任务修订、可选冻结预算选择。
// [OUTPUT]: 绑定已保存模板基线及明确请求上限的确定性计划预览，不保存或派发。
// [POS]: App 复用原任务规划内核，不调用 Provider。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"
	"fmt"
)

// TaskPlanBudgetMode 是新草案的预算选择，不构成执行授权。
type TaskPlanBudgetMode string

const (
	TaskPlanBudgetPreserve TaskPlanBudgetMode = "preserve"
	TaskPlanBudgetSet      TaskPlanBudgetMode = "set"
	TaskPlanBudgetRemove   TaskPlanBudgetMode = "remove"
)

// TaskPlanBudgetSelection 绑定操作者已观察的模板修订、原限额与想要重新审阅的限额。
type TaskPlanBudgetSelection struct {
	Mode                       TaskPlanBudgetMode
	ExpectedDefinitionRevision uint64
	PriorMaxModelRequests      uint64
	ProposedMaxModelRequests   uint64
}

// TaskPlanBudgetReview 独立于 TaskPlan 摘要展示真实旧值和本次新提议。
type TaskPlanBudgetReview struct {
	Editable                 bool
	Mode                     TaskPlanBudgetMode
	PriorMaxModelRequests    uint64
	ProposedMaxModelRequests uint64
}

// TaskPlanRevisionReview 汇集原确定性计划和预算审阅信息，不授予保存或启动权限。
type TaskPlanRevisionReview struct {
	Plan   TaskPlan
	Budget TaskPlanBudgetReview
}

// PreviewTaskPlanReview 以当前最新已保存模板为提议基线；本地有限计划默认保留原限额。
func (service Service) PreviewTaskPlanReview(ctx context.Context, scope TaskScope, id TaskID, revision uint64) (TaskPlan, error) {
	review, err := service.PreviewTaskPlanRevisionReview(ctx, scope, id, revision, nil)
	return review.Plan, err
}

// PreviewTaskPlanRevisionReview 复核用户观察到的任务和预算选择，只生成新修订的提议。
func (service Service) PreviewTaskPlanRevisionReview(ctx context.Context, scope TaskScope, id TaskID, revision uint64, selection *TaskPlanBudgetSelection) (TaskPlanRevisionReview, error) {
	if revision == 0 {
		return TaskPlanRevisionReview{}, fmt.Errorf("%w: preview requires the observed task revision", ErrTaskConflict)
	}
	view, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return TaskPlanRevisionReview{}, err
	}
	if view.Revision != revision {
		return TaskPlanRevisionReview{}, fmt.Errorf("%w: refresh the task before reviewing a plan", ErrTaskConflict)
	}
	budget, expected, err := service.taskPlanReviewBudget(ctx, scope, view, selection)
	if err != nil {
		return TaskPlanRevisionReview{}, err
	}
	plan, err := proposeTaskPlanWithLimit(view, expected, budget.ProposedMaxModelRequests)
	if err != nil {
		return TaskPlanRevisionReview{}, err
	}
	return TaskPlanRevisionReview{Plan: plan, Budget: budget}, nil
}

// taskPlanReviewBudget 读取实际冻结模板；显式变更仅用于已有有限预算的普通本地计划。
func (service Service) taskPlanReviewBudget(ctx context.Context, scope TaskScope, view TaskView, selection *TaskPlanBudgetSelection) (TaskPlanBudgetReview, uint64, error) {
	saved, ref, err := service.ReadWorkflowDefinitionSnapshot(ctx, WorkflowScope(scope), taskPlanDefinitionID(view.ID), 0)
	if err != nil && !errors.Is(err, ErrWorkflowDefinitionNotFound) {
		return TaskPlanBudgetReview{}, 0, err
	}
	if err == nil {
		if err := validateTaskPlanIssueSource(view.Task, saved); err != nil {
			return TaskPlanBudgetReview{}, 0, err
		}
	}
	budget := TaskPlanBudgetReview{
		Editable:              view.Definition.IssueSource == nil && saved.ProjectedBaseline == nil && saved.MaxModelRequests != 0,
		PriorMaxModelRequests: saved.MaxModelRequests,
	}
	if budget.Editable {
		budget.Mode = TaskPlanBudgetPreserve
		budget.ProposedMaxModelRequests = budget.PriorMaxModelRequests
	}
	if selection == nil {
		return budget, ref.Revision, nil
	}
	if !budget.Editable || selection.ExpectedDefinitionRevision != ref.Revision ||
		selection.PriorMaxModelRequests != budget.PriorMaxModelRequests {
		return TaskPlanBudgetReview{}, 0, fmt.Errorf("%w: the reviewed budget or definition revision changed", ErrTaskConflict)
	}
	prior, proposed := selection.PriorMaxModelRequests, selection.ProposedMaxModelRequests
	switch selection.Mode {
	case TaskPlanBudgetPreserve:
		if proposed != prior {
			return TaskPlanBudgetReview{}, 0, ErrTaskConflict
		}
	case TaskPlanBudgetSet:
		if proposed == 0 || proposed == prior {
			return TaskPlanBudgetReview{}, 0, ErrTaskConflict
		}
	case TaskPlanBudgetRemove:
		if proposed != 0 {
			return TaskPlanBudgetReview{}, 0, ErrTaskConflict
		}
	default:
		return TaskPlanBudgetReview{}, 0, ErrTaskConflict
	}
	budget.Mode, budget.ProposedMaxModelRequests = selection.Mode, proposed
	return budget, ref.Revision, nil
}
