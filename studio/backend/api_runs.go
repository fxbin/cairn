// 运行启停、对账与检查接口。
// Author: fxbin
package desktop

import (
	"context"
	"strings"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

func (api *API) InspectRun(ctx context.Context, request InspectRequest) (RunDetail, error) {
	workspace, err := absWorkspace(request.Workspace)
	if err != nil {
		return RunDetail{}, err
	}
	if strings.TrimSpace(request.RunID) == "" {
		return RunDetail{}, errInvalid("run_id is required")
	}
	configuration, err := loadConfiguration(workspace, request.StateDir)
	if err != nil {
		return RunDetail{}, err
	}
	inspected, err := api.service.Inspect(ctx, workspace, resolveStateDir(request.StateDir), configuration, domain.RunID(request.RunID), request.IncludeEvents)
	if err != nil {
		return RunDetail{}, err
	}
	return runDetailFrom(request.RunID, inspected), nil
}

// InspectContext 只读取现有运行的上下文用量与检查点，不装配模型。
func (api *API) InspectContext(ctx context.Context, request InspectRequest) (app.ContextInspection, error) {
	workspace, err := absWorkspace(request.Workspace)
	if err != nil {
		return app.ContextInspection{}, err
	}
	if strings.TrimSpace(request.RunID) == "" {
		return app.ContextInspection{}, errInvalid("run_id is required")
	}
	configuration, err := loadConfiguration(workspace, request.StateDir)
	if err != nil {
		return app.ContextInspection{}, err
	}
	return api.service.InspectContext(ctx, app.ManualCompactionOptions{
		RunID: domain.RunID(request.RunID),
		Scope: app.SideSessionScope{Workspace: workspace, StateDir: resolveStateDir(request.StateDir), Config: configuration},
	})
}

// runDetailFrom 把检查结果投影为桌面运行详情；阶段与状态的展示词由统一词表
// 产出，前端只渲染，不再自行映射中文。
func runDetailFrom(runID string, inspected app.InspectResult) RunDetail {
	detail := RunDetail{
		RunID:     runID,
		SessionID: inspected.Projection.SessionID,
		State:     inspected.Projection.State,
		Phase:     inspected.Projection.Phase(),
		Task:      inspected.Projection.Task,
		Summary:   inspected.Summary,
		Manifest:  inspected.Manifest,
		Events:    inspected.Events,
	}
	detail.PhaseLabel = contract.RunPhaseLabel(detail.Phase)
	detail.StateLabel = contract.RunPhaseLabel(string(detail.State))
	return detail
}

// EvidenceFor 返回指定运行的完成证据。
func (api *API) EvidenceFor(ctx context.Context, request InspectRequest) (contract.Result, error) {
	workspace, err := absWorkspace(request.Workspace)
	if err != nil {
		return contract.Result{}, err
	}
	configuration, err := loadConfiguration(workspace, request.StateDir)
	if err != nil {
		return contract.Result{}, err
	}
	return api.service.Evidence(ctx, workspace, resolveStateDir(request.StateDir), configuration, domain.RunID(request.RunID))
}

// StartRun 启动任务（异步）。
func (api *API) StartRun(ctx context.Context, request StartRunRequest) (StartRunAck, error) {
	return api.controller.StartRun(ctx, request)
}

// ResumeRun 恢复/审批（异步）。
func (api *API) ResumeRun(ctx context.Context, request ResumeRequest) (StartRunAck, error) {
	return api.controller.ResumeRun(ctx, request)
}

// AbortRun 收尾运行。
func (api *API) AbortRun(ctx context.Context, request AbortRequest) (RunStatusView, error) {
	return api.controller.AbortRun(ctx, request)
}

// ResolveReconcile 对账悬而未决副作用。
func (api *API) ResolveReconcile(ctx context.Context, request ResolveRequest) (RunStatusView, error) {
	return api.controller.ResolveReconcile(ctx, request)
}

// CancelRun 取消运行。
func (api *API) CancelRun(_ context.Context, request CancelRequest) (OKResult, error) {
	if err := api.controller.Cancel(request.RunID, request.Reason); err != nil {
		return OKResult{}, err
	}
	return OKResult{OK: true}, nil
}

// Doctor 返回诊断摘要。
