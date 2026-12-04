// [INPUT]: Studio 当前工作区与只读调度目录页参数。
// [OUTPUT]: 显示冻结登记摘要，不返回确认摘要或启动能力。
// [POS]: Studio 桥接复用 App 的作用域与持久状态验证。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"
	"errors"

	"github.com/fxbin/cairn/internal/app"
)

// ScheduleCatalogRequest 携带当前工作区、状态目录和页边界。
type ScheduleCatalogRequest struct {
	Workspace string `json:"workspace"`
	StateDir  string `json:"state_dir,omitempty"`
	Limit     int    `json:"limit,omitempty"`
	Cursor    string `json:"cursor,omitempty"`
}

// ListScheduleRegistrations 只读登记页，不经过执行控制器。
func (api *API) ListScheduleRegistrations(ctx context.Context, request ScheduleCatalogRequest) (app.WorkflowScheduleCatalogPage, error) {
	scope, _, err := desktopWorkflowScope(request.Workspace, request.StateDir)
	if err != nil {
		return app.WorkflowScheduleCatalogPage{}, err
	}
	page, err := api.service.ListWorkflowScheduleRegistrations(ctx, app.TaskScope(scope), app.WorkflowScheduleCatalogOptions{Limit: request.Limit, Cursor: request.Cursor})
	if errors.Is(err, app.ErrScheduleCatalogRequest) {
		return app.WorkflowScheduleCatalogPage{}, errInvalid(err.Error())
	}
	return page, err
}
