// [INPUT]: 用户在已观察计划旁提交的有限候选与原基线摘要。
// [OUTPUT]: 同任务同模板基线的只读比较，不修改草案或工作流。
// [POS]: 不调用 Provider、不执行；对比前重新检查持久基线。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// TaskPlannerCandidateRequest 固定所比较的真实计划、精确任期及显式传入的文本。
type TaskPlannerCandidateRequest struct {
	TaskPlanPreviewRequest
	BaselineDigest string `json:"baseline_digest"`
	Proposal       string `json:"proposal"`
}

// PreviewPlannerCandidate 重读实际基线。仅接受当前界面正在审阅的版本。
func (service *Service) PreviewPlannerCandidate(ctx context.Context, request TaskPlannerCandidateRequest) (app.TaskPlannerCandidate, error) {
	if !workflow.DefinitionID(request.TaskID).Valid() || request.TaskRevision == 0 || request.BaselineDigest == "" || len(request.Proposal) > app.TaskPlannerCandidateMaxBytes {
		return app.TaskPlannerCandidate{}, errInvalid("invalid planner candidate review request")
	}
	scope, _, err := desktopWorkflowScope(request.Workspace, request.StateDir)
	if err != nil {
		return app.TaskPlannerCandidate{}, err
	}
	candidate, err := service.api.service.PreviewTaskPlannerCandidate(ctx, app.TaskScope(scope), app.TaskID(request.TaskID), request.TaskRevision, []byte(request.Proposal))
	if err != nil {
		return app.TaskPlannerCandidate{}, err
	}
	if candidate.BaselineDigest != request.BaselineDigest {
		return app.TaskPlannerCandidate{}, app.ErrTaskConflict
	}
	return candidate, nil
}
