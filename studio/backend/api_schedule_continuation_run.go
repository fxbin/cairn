// [INPUT]: 操作者另行点击续跑，提交所选登记与已确认的独立摘要。
// [OUTPUT]: 既有桌面运行事件和工作流事实，不代替人工验收。
// [POS]: 复用桌面控制器，实际执行仅调用 App 的有界续跑，不连接等待器。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// RunScheduleContinuation 仅受显式动作触发；独立回执、链头与启动范围由 App 再次复核。
func (service *Service) RunScheduleContinuation(ctx context.Context, request ScheduleContinuationRequest) (WorkflowControlAck, error) {
	if err := ctx.Err(); err != nil {
		return WorkflowControlAck{}, err
	}
	if !workflow.DefinitionID(request.ScheduleID).Valid() || request.Digest == "" {
		return WorkflowControlAck{}, errInvalid("valid schedule_id and continuation digest are required")
	}
	scope, origin, err := desktopWorkflowScope(request.Workspace, request.StateDir)
	if err != nil {
		return WorkflowControlAck{}, err
	}
	api := service.api
	receipt, err := api.service.ReadWorkflowScheduleContinuationConsent(ctx, app.TaskScope(scope), request.ScheduleID)
	if err != nil {
		return WorkflowControlAck{}, err
	}
	if receipt.State != "confirmed" || receipt.ProposalDigest != request.Digest {
		return WorkflowControlAck{}, workflow.ErrConflict
	}
	id := string(receipt.Terms.WorkflowID)
	view, err := api.service.WorkflowStatus(ctx, scope.Workspace, scope.StateDir, scope.Config, app.WorkflowID(id))
	if err != nil {
		return WorkflowControlAck{}, err
	}
	runCtx, cancel, err := api.controller.runContext()
	if err != nil {
		return WorkflowControlAck{}, err
	}
	result := make(chan WorkflowControlAck, 1)
	if err := api.controller.launch(func() {
		defer cancel()
		stream := newDesktopRunStream(api.controller, runScope{origin, scope.StateDir, scope.Config}, cancel, id, view.SessionID)
		outcome, runErr := api.service.DispatchWorkflowScheduleContinuation(runCtx, app.TaskScope(scope), request.ScheduleID, request.Digest, stream.forward)
		stream.close()
		result <- api.controller.publishWorkflowOutcome(runCtx, scope, origin, id, outcome, runErr)
	}); err != nil {
		cancel()
		return WorkflowControlAck{}, err
	}
	select {
	case ack := <-result:
		return ack, nil
	case <-ctx.Done():
		return WorkflowControlAck{}, ctx.Err()
	}
}
