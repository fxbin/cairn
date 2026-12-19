// [INPUT]: 已保存交接正文，与显式工作区及状态目录。
// [OUTPUT]: 现行目标进度及尚未轮到的任务计划锚点观察。
// [POS]: 遍历有界后缀，不改变进度、不核准后续项，不持锁或写状态。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/fxbin/cairn/internal/capabilities/task"
)

// GoalRemainingPlanCheck 表示一次后续计划锚点观察，不是任务状态或运行准入。
type GoalRemainingPlanCheck struct {
	Position    int    `json:"position"`
	TaskID      TaskID `json:"task_id"`
	CriterionID string `json:"criterion_id"`
	Observation string `json:"observation"`
}

// GoalRemainingPlansView 保留原有进度与首个待办；后续标记不推进验收前缀。
type GoalRemainingPlansView struct {
	Progress  GoalProgressView         `json:"progress"`
	Remaining []GoalRemainingPlanCheck `json:"remaining_plan_checks"`
}

// CheckGoalHandoffRemaining 只检查当前项之后的既有计划，不读取未列入的任务，也不把观察当作原子快照。
func (service Service) CheckGoalHandoffRemaining(ctx context.Context, scope TaskScope, raw []byte) (GoalRemainingPlansView, error) {
	if scope.Workspace == "" || scope.StateDir == "" {
		return GoalRemainingPlansView{}, fmt.Errorf("%w: explicit workspace and state directory are required", ErrTaskConflict)
	}
	scan, err := service.scanGoalHandoff(ctx, scope, raw)
	if err != nil {
		return GoalRemainingPlansView{}, err
	}
	view := GoalRemainingPlansView{Progress: projectGoalProgress(scan), Remaining: make([]GoalRemainingPlanCheck, 0)}
	for i := scan.preview.AcceptedPrefix + 1; i < len(scan.candidates); i++ {
		c := scan.candidates[i]
		result := service.observeRemainingGoalPlan(ctx, scope, c)
		if err := ctx.Err(); err != nil {
			return GoalRemainingPlansView{}, err
		}
		view.Remaining = append(view.Remaining, GoalRemainingPlanCheck{Position: i + 1, TaskID: c.TaskID, CriterionID: c.CriterionID, Observation: result})
	}
	return view, nil
}

// observeRemainingGoalPlan 区分失效锚点、尚未保存的计划和已有执行事实；不做运行准入。
func (service Service) observeRemainingGoalPlan(ctx context.Context, scope TaskScope, candidate goalNextCandidate) string {
	view, err := service.GetTask(ctx, scope, candidate.TaskID)
	switch {
	case errors.Is(err, sql.ErrNoRows) || errors.Is(err, ErrTaskNotFound):
		return "task_missing"
	case err != nil:
		return "unavailable"
	case view.Definition.IssueSource != nil:
		return "external_issue_task"
	case goalReplanLocked(view):
		return "existing_task_work"
	case view.State != task.Active:
		return "task_not_active"
	case view.Revision != candidate.Plan.TaskRevision:
		return "task_revision_changed"
	}
	saved, ref, err := service.ReadWorkflowDefinitionSnapshot(ctx, WorkflowScope(scope), taskPlanDefinitionID(view.ID), 0)
	switch {
	case errors.Is(err, ErrWorkflowDefinitionNotFound):
		return "plan_missing"
	case err != nil:
		return "unavailable"
	case ref.Revision != candidate.Plan.DefinitionRevision:
		return "definition_revision_changed"
	}
	if err := validateReviewedTaskExecutionDefinition(view.Task, saved); err != nil {
		return "plan_invalid"
	}
	if _, err := compareSavedTaskPlan(ctx, scope, view, candidate.Plan, saved, ref); err != nil {
		if errors.Is(err, ErrTaskConflict) {
			return "plan_drift"
		}
		return "unavailable"
	}
	return "anchor_matches"
}
