// [INPUT]: 单批最多 8 项；显式工作区、目标修订、有序子计划双修订及显式映射或精确合同匹配模式。
// [OUTPUT]: 从本地已保存计划生成 next-preview 兼容清单，不承诺运行准入。
// [POS]: 只读复用任务和定义制品，不写清单、创建绑定、分配运行或代替验收。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/capabilities/task"
)

// GoalSequenceItem 明确选择目标标准、子任务及其计划的两级修订；不自动采用较新的版本。
type GoalSequenceItem struct {
	TaskID             TaskID
	CriterionID        string
	TaskRevision       uint64
	DefinitionRevision uint64
}

// GoalSequenceManifest 保留操作者给出的顺序，格式可直接提交给 next-preview。
type GoalSequenceManifest struct {
	Candidates []goalNextCandidate `json:"candidates"`
}

// BuildMatchingGoalSequence 为初次组批的固定子计划匹配目标标准；不发现任务或更换操作者指定的顺序和版本。
func (service Service) BuildMatchingGoalSequence(ctx context.Context, scope TaskScope, goalID TaskID, revision uint64, plans []GoalSequenceItem) (GoalSequenceManifest, error) {
	if !taskPlannerTextAllowed(string(goalID)) || revision == 0 || len(plans) == 0 || len(plans) > goalNextMaxBatchCandidates {
		return GoalSequenceManifest{}, fmt.Errorf("%w: expected a pinned goal and one to %d ordered task plans", ErrTaskConflict, goalNextMaxBatchCandidates)
	}
	matched, err := service.matchGoalPlans(ctx, scope, goalID, revision, plans)
	if err != nil {
		return GoalSequenceManifest{}, err
	}
	return service.BuildGoalSequence(ctx, scope, goalID, revision, matched)
}

// BuildGoalSequence 构造可审阅的清单；固定版本和摘要确保证据漂移时后续预览不会自动替换。
func (service Service) BuildGoalSequence(ctx context.Context, scope TaskScope, goalID TaskID, revision uint64, items []GoalSequenceItem) (GoalSequenceManifest, error) {
	return service.buildGoalSequenceMode(ctx, scope, goalID, revision, items, false)
}

func (service Service) buildGoalSequenceMode(ctx context.Context, scope TaskScope, goalID TaskID, revision uint64, items []GoalSequenceItem, parallelV2 bool) (GoalSequenceManifest, error) {
	if !taskPlannerTextAllowed(string(goalID)) || revision == 0 || len(items) == 0 || len(items) > goalNextMaxBatchCandidates {
		return GoalSequenceManifest{}, fmt.Errorf("%w: expected a pinned goal and one to %d ordered task plans", ErrTaskConflict, goalNextMaxBatchCandidates)
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return GoalSequenceManifest{}, err
	}
	goal, err := service.GetTask(ctx, scope, goalID)
	if err != nil {
		return GoalSequenceManifest{}, err
	}
	if goal.Revision != revision || goal.State != task.Active || goal.Definition.IssueSource != nil {
		return GoalSequenceManifest{}, fmt.Errorf("%w: a current local goal revision is required", ErrTaskConflict)
	}
	acceptance, structured, err := goal.Definition.Contract()
	if err != nil {
		return GoalSequenceManifest{}, err
	}
	if !structured {
		return GoalSequenceManifest{}, fmt.Errorf("%w: a structured local goal is required", ErrTaskConflict)
	}
	criteria := make(map[string]bool, len(acceptance.Criteria))
	for _, criterion := range acceptance.Criteria {
		criteria[criterion.ID] = true
	}
	seen := map[TaskID]bool{goalID: true}
	result := GoalSequenceManifest{Candidates: make([]goalNextCandidate, 0, len(items))}
	for i, item := range items {
		if !taskPlannerTextAllowed(string(item.TaskID)) || seen[item.TaskID] || !criteria[item.CriterionID] ||
			item.TaskRevision == 0 || item.DefinitionRevision == 0 {
			return GoalSequenceManifest{}, fmt.Errorf("%w: invalid task or criterion at sequence item %d", ErrTaskConflict, i+1)
		}
		anchor, err := service.observeGoalSequencePlanMode(ctx, scope, hash, item, parallelV2)
		if err != nil {
			return GoalSequenceManifest{}, fmt.Errorf("sequence item %d: %w", i+1, err)
		}
		seen[item.TaskID] = true
		result.Candidates = append(result.Candidates, goalNextCandidate{TaskID: item.TaskID, CriterionID: item.CriterionID, Plan: anchor})
	}
	current, err := service.GetTask(ctx, scope, goalID)
	if err != nil {
		return GoalSequenceManifest{}, err
	}
	if current.Revision != revision {
		return GoalSequenceManifest{}, fmt.Errorf("%w: goal revision changed during sequence build", ErrTaskConflict)
	}
	return result, nil
}

// observeGoalSequencePlan 查验现行未绑定计划，或使用一次性已绑定计划的原授权版本重建同一摘要。
func (service Service) observeGoalSequencePlan(ctx context.Context, scope TaskScope, hash string, item GoalSequenceItem) (TaskPlanReviewAnchor, error) {
	return service.observeGoalSequencePlanMode(ctx, scope, hash, item, false)
}

func (service Service) observeGoalSequencePlanMode(ctx context.Context, scope TaskScope, hash string, item GoalSequenceItem, parallelV2 bool) (TaskPlanReviewAnchor, error) {
	view, err := service.GetTask(ctx, scope, item.TaskID)
	if err != nil {
		return TaskPlanReviewAnchor{}, err
	}
	anchor := TaskPlanReviewAnchor{TaskRevision: item.TaskRevision, DefinitionRevision: item.DefinitionRevision}
	if view.Definition.IssueSource != nil {
		return TaskPlanReviewAnchor{}, fmt.Errorf("%w: goal sequences require local plans", ErrTaskConflict)
	}
	if bound := view.WorkflowBinding; bound != nil {
		if !goalBindingModeMatches(bound, parallelV2) {
			return TaskPlanReviewAnchor{}, ErrTaskConflict
		}
		if bound.AuthorizedRevision != item.TaskRevision || bound.DefinitionRevision != item.DefinitionRevision ||
			bound.RecurringSeriesID != "" || !validIssueDigest(bound.ReviewedPlanDigest) {
			return TaskPlanReviewAnchor{}, fmt.Errorf("%w: bound reviewed plan revisions do not match", ErrTaskConflict)
		}
		definition, err := readWorkflowDefinitionArtifact(scope.StateDir, hash, taskWorkflowDefinitionRef(*bound))
		if err != nil {
			return TaskPlanReviewAnchor{}, err
		}
		if parallelV2 {
			if err := validateTaskParallelPlanDefinitionV2(view.Task, definition); err != nil {
				return TaskPlanReviewAnchor{}, err
			}
		} else if err := validateReviewedTaskExecutionDefinition(view.Task, definition); err != nil {
			return TaskPlanReviewAnchor{}, err
		}
		if err := validateDeliveryPlan(view.Task, &definition); err != nil {
			return TaskPlanReviewAnchor{}, err
		}
		anchor.Digest = bound.ReviewedPlanDigest
		return anchor, nil
	}
	if view.Revision != item.TaskRevision {
		return TaskPlanReviewAnchor{}, fmt.Errorf("%w: current child task revision does not match", ErrTaskConflict)
	}
	if parallelV2 {
		plan, _, err := service.readSavedTaskParallelPlanV2(ctx, scope, view.ID, item.TaskRevision, item.DefinitionRevision)
		if err != nil {
			return TaskPlanReviewAnchor{}, err
		}
		anchor.Digest = plan.Digest
		return anchor, nil
	}
	saved, ref, err := service.ReadWorkflowDefinitionSnapshot(ctx, WorkflowScope(scope), taskPlanDefinitionID(view.ID), 0)
	if err != nil {
		return TaskPlanReviewAnchor{}, err
	}
	if ref.Revision != item.DefinitionRevision {
		return TaskPlanReviewAnchor{}, fmt.Errorf("%w: saved child definition revision does not match", ErrTaskConflict)
	}
	if err := validateReviewedTaskExecutionDefinition(view.Task, saved); err != nil {
		return TaskPlanReviewAnchor{}, err
	}
	exact, err := reviewedTaskPlan(view.Task, item.TaskRevision, saved)
	if err != nil {
		return TaskPlanReviewAnchor{}, err
	}
	anchor.Digest = exact.Digest
	if _, err := compareSavedTaskPlan(ctx, scope, view, anchor, saved, ref); err != nil {
		return TaskPlanReviewAnchor{}, err
	}
	return anchor, nil
}
