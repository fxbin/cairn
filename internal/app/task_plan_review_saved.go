// [INPUT]: 已观察任务修订、可选 Issue 来源和已保存的精确计划修订。
// [OUTPUT]: 原草案和当前只读准备状态，不代表允许或已经开始执行。
// [POS]: App 复用计划完整性和执行前检查，不创建绑定、不启动 Provider。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"
	"fmt"
)

// SavedTaskPlanReview 是已核验的冻结草案及运行前置检查，只能用于显示。
type SavedTaskPlanReview struct {
	ConfigFingerprint string   `json:"config_fingerprint,omitempty"`
	Plan              TaskPlan `json:"plan"`
	Ready             bool     `json:"ready"`
	Reason            string   `json:"reason,omitempty"`
}

// ReadSavedTaskPlanReview 不改写草案，也不会用更晚的模板替换用户选中的修订。
func (service Service) ReadSavedTaskPlanReview(ctx context.Context, scope TaskScope, id TaskID, taskRevision, definitionRevision uint64) (SavedTaskPlanReview, error) {
	if taskRevision == 0 || definitionRevision == 0 {
		return SavedTaskPlanReview{}, fmt.Errorf("%w: review requires the task and saved definition revisions", ErrTaskConflict)
	}
	view, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return SavedTaskPlanReview{}, err
	}
	if view.Revision != taskRevision {
		return SavedTaskPlanReview{}, ErrTaskConflict
	}
	var limit uint64
	var projected *WorkflowDefinition
	if view.Definition.IssueSource != nil {
		saved, err := service.ReadWorkflowDefinition(ctx, WorkflowScope(scope), taskPlanDefinitionID(id), definitionRevision)
		if err != nil {
			return SavedTaskPlanReview{}, err
		}
		if err := validateTaskPlanIssueSource(view.Task, saved); err != nil {
			return SavedTaskPlanReview{}, err
		}
		limit = saved.MaxModelRequests
		if saved.ProjectedBaseline != nil {
			projected = &saved
		}
	}
	var plan TaskPlan
	if projected == nil {
		plan, err = proposeTaskPlanWithLimit(view, definitionRevision-1, limit)
	} else {
		plan, err = reviewedTaskPlan(view.Task, taskRevision, *projected)
	}
	if err != nil {
		return SavedTaskPlanReview{}, err
	}
	anchor := TaskPlanReviewAnchor{TaskRevision: taskRevision, DefinitionRevision: definitionRevision, Digest: plan.Digest}
	if _, err := service.CheckTaskPlanReadiness(ctx, scope, id, anchor); err != nil {
		return SavedTaskPlanReview{}, err
	}
	review := SavedTaskPlanReview{Plan: plan}
	if projected != nil {
		review.Reason = "projected_execution_not_enabled"
		return review, nil
	}
	// 检查失败不否认已核验的草案，也不把错误伪称为执行成功。
	admission, err := service.CheckReviewedTaskExecution(ctx, scope, id, anchor)
	if err != nil {
		if ctx.Err() != nil {
			return SavedTaskPlanReview{}, ctx.Err()
		}
		switch {
		case errors.Is(err, ErrTaskConflict), errors.Is(err, ErrWorkflowDefinitionNotFound), errors.Is(err, ErrStateCorrupt):
			return SavedTaskPlanReview{}, err
		case plan.Definition.Verification == nil:
			review.Reason = "structured_acceptance_required"
		default:
			review.Reason = "execution_prerequisites_unverified"
		}
		return review, nil
	}
	review.Ready = true
	review.ConfigFingerprint = admission.ConfigFingerprint
	return review, nil
}
