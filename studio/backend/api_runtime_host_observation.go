// [INPUT]: Studio 当前工作区与用户已选中的持久 Run 标识。
// [OUTPUT]: App 的窄观察结果，区分持久运行证据和同进程操作观察。
// [POS]: 不接收状态目录、命令或 PID，不派发或接管。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"
	"path/filepath"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

// RuntimeHostObservationRequest 只定位 Studio 默认状态根内已存在的运行。
type RuntimeHostObservationRequest struct {
	Workspace string `json:"workspace"`
	RunID     string `json:"run_id"`
}

// RuntimeHostObservationView 用已有运行词表显示持久阶段，不更改观察事实。
type RuntimeHostObservationView struct {
	app.RuntimeHostObservation
	PhaseLabel string `json:"phase_label"`
}

// InspectRuntimeHost 在用户请求时读取同工作区 Run，不推断独立 Host 是否仍在运行。
func (service *Service) InspectRuntimeHost(ctx context.Context, request RuntimeHostObservationRequest) (RuntimeHostObservationView, error) {
	if !filepath.IsAbs(request.Workspace) || !workflow.DefinitionID(request.RunID).Valid() {
		return RuntimeHostObservationView{}, errInvalid("explicit workspace and valid run identity are required")
	}
	scope, _, err := desktopWorkflowScope(request.Workspace, "")
	if err != nil {
		return RuntimeHostObservationView{}, err
	}
	view, err := service.api.service.InspectRuntimeHost(ctx, scope, domain.RunID(request.RunID), nil)
	if err != nil {
		return RuntimeHostObservationView{}, err
	}
	return RuntimeHostObservationView{RuntimeHostObservation: view, PhaseLabel: contract.RunPhaseLabel(view.RunPhase)}, nil
}
