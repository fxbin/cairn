// [INPUT]: Studio 当前工作区与明确选择的调度登记 ID。
// [OUTPUT]: 仅返回经过 App 读取的确认、领取和对账事实。
// [POS]: 不调用执行控制器，也不暴露确认摘要。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// ScheduleDetailRequest 标识当前工作区内经用户选择的一条登记。
type ScheduleDetailRequest struct {
	Workspace  string `json:"workspace"`
	StateDir   string `json:"state_dir,omitempty"`
	ScheduleID string `json:"schedule_id"`
}

// ReadScheduleDetail 读取单条调度登记的核验事实。
func (api *API) ReadScheduleDetail(ctx context.Context, request ScheduleDetailRequest) (app.WorkflowScheduleDetail, error) {
	if !workflow.DefinitionID(request.ScheduleID).Valid() {
		return app.WorkflowScheduleDetail{}, errInvalid("invalid schedule_id")
	}
	scope, _, err := desktopWorkflowScope(request.Workspace, request.StateDir)
	if err != nil {
		return app.WorkflowScheduleDetail{}, err
	}
	return api.service.ReadWorkflowScheduleDetail(ctx, app.TaskScope(scope), request.ScheduleID)
}

// ReadScheduleDetail 将只读事实投影接到 Studio 宿主传输。
func (service *Service) ReadScheduleDetail(ctx context.Context, request ScheduleDetailRequest) (app.WorkflowScheduleDetail, error) {
	return service.api.ReadScheduleDetail(ctx, request)
}
