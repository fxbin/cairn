// [INPUT]: 用户指定的完整 Git 基线、已绑定来源的任务及当前有效配置。
// [OUTPUT]: 可预览、可冻结但不可执行的投影任务计划，不返回排除路径或内容。
// [POS]: 不启动执行，不指示真实远端身份、历史测试、独立审查或人工验收。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// PreviewProjectedTaskPlan 仅按调用方独立确认的完整基线生成审阅计划，不回退到当前 HEAD。
func (service Service) PreviewProjectedTaskPlan(ctx context.Context, scope TaskScope, id TaskID, expected, maxRequests uint64, base string) (TaskPlan, error) {
	if base == "" {
		return TaskPlan{}, fmt.Errorf("%w: projected task plan requires an exact Git base", ErrTaskTransition)
	}
	view, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return TaskPlan{}, err
	}
	return observeTaskPlan(ctx, scope, view, expected, maxRequests, base)
}

// SaveProjectedTaskPlan 只保存与预览一致的基线和计划摘要，不创建运行或执行绑定。
func (service Service) SaveProjectedTaskPlan(ctx context.Context, scope TaskScope, id TaskID, taskRevision, expected uint64, digest string, maxRequests uint64, base string) (WorkflowDefinition, error) {
	if base == "" {
		return WorkflowDefinition{}, fmt.Errorf("%w: projected task plan requires an exact Git base", ErrTaskTransition)
	}
	return service.saveTaskPlan(ctx, scope, id, taskRevision, expected, digest, maxRequests, base)
}

// observeTaskPlan 复用默认计划生成器；显式投影额外核对当前工作区并将基线绑定进原审阅域。
func observeTaskPlan(ctx context.Context, scope TaskScope, view TaskView, expected, maxRequests uint64, base string) (TaskPlan, error) {
	plan, err := proposeTaskPlanWithLimit(view, expected, maxRequests)
	if err != nil || base == "" {
		return plan, err
	}
	if plan.Definition.IssueSourceDigest == "" || plan.Definition.Verification == nil {
		return TaskPlan{}, fmt.Errorf("%w: projected plans require an Issue source and structured acceptance", ErrTaskTransition)
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return TaskPlan{}, err
	}
	if hash != plan.Definition.WorkspaceHash {
		return TaskPlan{}, ErrTaskConflict
	}
	if err := requireIsolatedVerificationState(scope.Workspace, scope.StateDir); err != nil {
		return TaskPlan{}, err
	}
	ws, _, err := workspaceFor(scope.Workspace, scope.Config)
	if err != nil {
		return TaskPlan{}, err
	}
	baseline, err := ws.ObservationView(scope.Config.Verification.VolatilePaths).CheckProjectedGitBaseline(ctx, base)
	if err != nil {
		return TaskPlan{}, err
	}
	plan.Definition.ProjectedBaseline = &workflow.ProjectedPlanBaseline{
		Base: baseline.Base, Tree: baseline.Tree, Observation: baseline.Observation,
		Files: baseline.Files, Bytes: baseline.Bytes, Omitted: baseline.Omitted,
		Projection: baseline.Projection, ProtectedDigest: baseline.ProtectedDigest, ConfigFingerprint: scope.Config.Fingerprint(),
	}
	if err := plan.Definition.Validate(); err != nil {
		return TaskPlan{}, err
	}
	return reviewedTaskPlan(view.Task, view.Revision, plan.Definition)
}
