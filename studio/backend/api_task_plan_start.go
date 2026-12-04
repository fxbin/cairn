// [INPUT]: 操作者再次确认启动，提交已观察任务版本、准备绑定与计划修订。
// [OUTPUT]: 复用现有桌面运行事件与 Task 回执，首次启动不等同于重试。
// [POS]: Desktop 桥只转发明确的人为启动；App 校验、审批与人工验收仍权威。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// PreparedTaskFirstStartRequest 描述用户眼前尚未挂接的审阅任务和绑定。
type PreparedTaskFirstStartRequest struct {
	TaskGetRequest
	Revision           uint64 `json:"revision"`
	WorkflowID         string `json:"workflow_id"`
	DefinitionRevision uint64 `json:"definition_revision"`
}

// StartPreparedTask 仅经专用首启入口启动，连接取消不取消桌面运行。
func (api *API) StartPreparedTask(ctx context.Context, request PreparedTaskFirstStartRequest) (TaskControlAck, error) {
	if !workflow.DefinitionID(request.TaskID).Valid() || !workflow.DefinitionID(request.WorkflowID).Valid() ||
		request.Revision == 0 || request.DefinitionRevision == 0 {
		return TaskControlAck{}, errInvalid("valid task_id, workflow_id and revisions are required")
	}
	scope, origin, err := desktopWorkflowScope(request.Workspace, request.StateDir)
	if err != nil {
		return TaskControlAck{}, err
	}
	if err := ctx.Err(); err != nil {
		return TaskControlAck{}, err
	}
	runCtx, cancel, err := api.controller.runContext()
	if err != nil {
		return TaskControlAck{}, err
	}
	result := make(chan TaskControlAck, 1)
	if err := api.controller.launch(func() {
		defer cancel()
		stream := newDesktopRunStream(api.controller, runScope{origin, scope.StateDir, scope.Config}, cancel, request.WorkflowID, "")
		view, runErr := api.service.StartPreparedTaskWorkflow(runCtx, app.TaskScope(scope), app.TaskID(request.TaskID), app.PreparedTaskFirstStartOptions{
			Revision: request.Revision, WorkflowID: workflow.ID(request.WorkflowID), DefinitionRevision: request.DefinitionRevision, OnEvent: stream.forward,
		})
		stream.close()
		ack := TaskControlAck{}
		if view.ID != "" {
			ack.View = &view
		}
		if runErr != nil {
			body := MapError(runErr)
			ack.Error = &body
		}
		result <- ack
	}); err != nil {
		cancel()
		return TaskControlAck{}, err
	}
	select {
	case ack := <-result:
		return ack, nil
	case <-ctx.Done():
		return TaskControlAck{}, ctx.Err()
	}
}

// StartPreparedTask 通过原生或 HTTP 发起明确的一次性首启。
func (service *Service) StartPreparedTask(ctx context.Context, request PreparedTaskFirstStartRequest) (TaskControlAck, error) {
	return service.api.StartPreparedTask(ctx, request)
}
