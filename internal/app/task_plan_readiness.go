// [INPUT]: 明确审阅的 Task 修订、模板修订与计划摘要。
// [OUTPUT]: 当前任务、保存模板、可选 Issue 来源摘要及一次性请求上限与审阅锚点一致的只读证据。
// [POS]: 不绑定工作流、不启动模型或 Run，不宣称授权执行。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 显式审阅计划启动前的只读匹配检查。
// Author: fxbin
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// TaskPlanReviewAnchor 绑定调用方持有的确切审阅版本，不以最新版本静默替换。
type TaskPlanReviewAnchor struct {
	TaskRevision       uint64 `json:"task_revision"`
	DefinitionRevision uint64 `json:"definition_revision"`
	Digest             string `json:"digest"`
}

// TaskPlanReadiness 返回当前可核验的版本和模板制品。
type TaskPlanReadiness struct {
	Anchor            TaskPlanReviewAnchor            `json:"anchor"`
	TaskID            TaskID                          `json:"task_id"`
	IssueSourceDigest string                          `json:"issue_source_digest,omitempty"`
	MaxModelRequests  uint64                          `json:"max_model_requests,omitempty"`
	ProjectedBaseline *workflow.ProjectedPlanBaseline `json:"projected_baseline,omitempty"`
	Definition        WorkflowDefinitionRef           `json:"definition"`
}

// CheckTaskPlanReadiness 只读核对 Task、最新保存模板与用户给定的审阅版本。
func (service Service) CheckTaskPlanReadiness(ctx context.Context, scope TaskScope, id TaskID, anchor TaskPlanReviewAnchor) (TaskPlanReadiness, error) {
	if anchor.TaskRevision == 0 || anchor.DefinitionRevision == 0 || anchor.Digest == "" {
		return TaskPlanReadiness{}, errors.New("reviewed task revision, definition revision and plan digest are required")
	}
	view, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return TaskPlanReadiness{}, err
	}
	if view.Revision != anchor.TaskRevision {
		return TaskPlanReadiness{}, fmt.Errorf("%w: task changed since plan review", ErrTaskConflict)
	}
	saved, reference, err := service.ReadWorkflowDefinitionSnapshot(ctx, WorkflowScope(scope), taskPlanDefinitionID(id), 0)
	if err != nil {
		return TaskPlanReadiness{}, err
	}
	return compareSavedTaskPlan(ctx, scope, view, anchor, saved, reference)
}

// compareSavedTaskPlan 复用已读取的任务、最新定义和制品核验，不参与选择数据库读取模式。
func compareSavedTaskPlan(ctx context.Context, scope TaskScope, view TaskView, anchor TaskPlanReviewAnchor, saved WorkflowDefinition, reference WorkflowDefinitionRef) (TaskPlanReadiness, error) {
	if reference.Revision != anchor.DefinitionRevision {
		return TaskPlanReadiness{}, fmt.Errorf("%w: saved plan revision changed since review", ErrTaskConflict)
	}
	var base string
	if saved.ProjectedBaseline != nil {
		if saved.ProjectedBaseline.ConfigFingerprint != scope.Config.Fingerprint() {
			return TaskPlanReadiness{}, ErrConfigDrift
		}
		base = saved.ProjectedBaseline.Base
	}
	expected, err := observeTaskPlan(ctx, scope, view, anchor.DefinitionRevision-1, saved.MaxModelRequests, base)
	if err != nil {
		return TaskPlanReadiness{}, err
	}
	if expected.Digest != anchor.Digest {
		return TaskPlanReadiness{}, fmt.Errorf("%w: reviewed plan digest changed", ErrTaskConflict)
	}
	savedBody, err := json.Marshal(saved)
	if err != nil {
		return TaskPlanReadiness{}, err
	}
	expectedBody, err := json.Marshal(expected.Definition)
	if err != nil {
		return TaskPlanReadiness{}, err
	}
	if !bytes.Equal(savedBody, expectedBody) {
		return TaskPlanReadiness{}, fmt.Errorf("%w: saved definition differs from reviewed plan", ErrTaskConflict)
	}
	return TaskPlanReadiness{Anchor: anchor, TaskID: view.ID, Definition: reference, IssueSourceDigest: saved.IssueSourceDigest, MaxModelRequests: saved.MaxModelRequests, ProjectedBaseline: saved.ProjectedBaseline}, nil
}
