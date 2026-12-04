// [INPUT]: Studio 当前工作区和用户观察到的任务 ID / 修订。
// [OUTPUT]: 现有 App 规划内核的只读确定性预览。
// [POS]: 不经过 Run 控制器，不写计划或启动执行。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// TaskPlanPreviewRequest 固定本次审阅所依据的任务修订。
type TaskPlanPreviewRequest struct {
	TaskGetRequest
	TaskRevision uint64 `json:"task_revision"`
}

// PreviewTaskPlan 生成确定性任务计划，不根据界面请求写状态。
func (api *API) PreviewTaskPlan(ctx context.Context, request TaskPlanPreviewRequest) (app.TaskPlan, error) {
	if !workflow.DefinitionID(request.TaskID).Valid() || request.TaskRevision == 0 {
		return app.TaskPlan{}, errInvalid("valid task_id and task_revision are required")
	}
	scope, _, err := desktopWorkflowScope(request.Workspace, request.StateDir)
	if err != nil {
		return app.TaskPlan{}, err
	}
	return api.service.PreviewTaskPlanReview(ctx, app.TaskScope(scope), app.TaskID(request.TaskID), request.TaskRevision)
}

// PreviewTaskPlan 将只读计划预览接入原生和 HTTP 桥。
func (service *Service) PreviewTaskPlan(ctx context.Context, request TaskPlanPreviewRequest) (app.TaskPlan, error) {
	return service.api.PreviewTaskPlan(ctx, request)
}
