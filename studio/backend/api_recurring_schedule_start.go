// [INPUT]: 当前工作区、已确认周期、源任务与单独的精确首启审阅。
// [OUTPUT]: 同进程前台控制回执，不替代时隙或 Run Journal 事实。
// [POS]: 复用桌面生命周期与运行事件，不安装后台服务或补跑。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"
	"errors"
	"path/filepath"
	"sync"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// RecurringAutomationStartRequest 绑定原周期和用户另外复核的首启摘要。
type RecurringAutomationStartRequest struct {
	RecurringScheduleLookup
	ReviewDigest string `json:"review_digest"`
}

// RecurringAutomationControlView 仅表示当前进程的局部观察。
type RecurringAutomationControlView struct {
	SeriesID     string `json:"series_id"`
	TaskID       string `json:"task_id"`
	ReviewDigest string `json:"review_digest,omitempty"`
	State        string `json:"state"`
}

// recurringAutomationControl 只保留最近一个前台句柄。
type recurringAutomationControl struct {
	mu        sync.Mutex
	workspace string
	view      RecurringAutomationControlView
	cancel    context.CancelFunc
}

// StartRecurringAutomationForeground 先核对精确首启审阅，再提交前台生命周期。
func (service *Service) StartRecurringAutomationForeground(ctx context.Context, request RecurringAutomationStartRequest) (RecurringAutomationControlView, error) {
	lookup := request.RecurringScheduleLookup
	if lookup.Workspace == "" || lookup.StateDir != "" {
		return RecurringAutomationControlView{}, errInvalid("explicit workspace and default desktop state directory required")
	}
	load := func() (app.TaskScope, error) { return recurringDesktopScope(lookup) }
	scope, err := load()
	if err != nil {
		return RecurringAutomationControlView{}, err
	}
	options := app.ReviewedRecurringStartOptions{
		SeriesID: lookup.SeriesID, TaskID: app.TaskID(lookup.TaskID),
		ConsentDigest: lookup.Digest, ReviewDigest: request.ReviewDigest,
	}
	if err := service.api.service.ValidateReviewedRecurringStart(ctx, scope, options); err != nil {
		return RecurringAutomationControlView{}, err
	}
	if err := ctx.Err(); err != nil {
		return RecurringAutomationControlView{}, err
	}
	origin, err := absWorkspace(lookup.Workspace)
	if err != nil {
		return RecurringAutomationControlView{}, err
	}
	state := &service.recurringAutomation
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.cancel != nil {
		return RecurringAutomationControlView{}, errInvalid("one reviewed automation already active in this process")
	}
	controller := service.api.controller
	runCtx, cancel, err := controller.runContext()
	if err != nil {
		return RecurringAutomationControlView{}, err
	}
	view := RecurringAutomationControlView{SeriesID: lookup.SeriesID, TaskID: lookup.TaskID, ReviewDigest: request.ReviewDigest, State: "active"}
	state.workspace, state.view, state.cancel = scope.Workspace, view, cancel
	stream := newDesktopRunStream(controller, runScope{Workspace: origin, StateDir: scope.StateDir, Config: scope.Config}, cancel, "", "")
	if err := controller.launch(func() {
		defer cancel()
		result, runErr := service.api.service.RunReviewedRecurringForeground(runCtx, load, options, stream.forward)
		stream.close()
		state.mu.Lock()
		defer state.mu.Unlock()
		switch {
		case errors.Is(runErr, context.Canceled):
			state.view.State = "canceled"
		case runErr != nil || result.Reason == "requires_attention":
			state.view.State = "stopped_requires_readback"
		case result.Reason == "no_future_slot":
			state.view.State = "no_future_slot"
		default:
			state.view.State = "finished"
		}
		state.cancel = nil
	}); err != nil {
		cancel()
		state.workspace, state.view, state.cancel = "", RecurringAutomationControlView{}, nil
		return RecurringAutomationControlView{}, err
	}
	return view, nil
}

// ObserveRecurringAutomationForeground 读取同进程控制状态，不推断历史时隙。
func (service *Service) ObserveRecurringAutomationForeground(ctx context.Context, request RecurringScheduleLookup) (RecurringAutomationControlView, error) {
	return service.controlRecurringAutomation(ctx, request, "", false)
}

// CancelRecurringAutomationForeground 对同工作区、任务、周期和审阅的句柄请求取消。
func (service *Service) CancelRecurringAutomationForeground(ctx context.Context, request RecurringAutomationStartRequest) (RecurringAutomationControlView, error) {
	return service.controlRecurringAutomation(ctx, request.RecurringScheduleLookup, request.ReviewDigest, true)
}

// controlRecurringAutomation 不重载配置，保障故障时仍可停止对应进程中的工作。
func (service *Service) controlRecurringAutomation(ctx context.Context, request RecurringScheduleLookup, digest string, stop bool) (RecurringAutomationControlView, error) {
	if request.Workspace == "" || request.StateDir != "" ||
		!workflow.DefinitionID(request.SeriesID).Valid() || !workflow.DefinitionID(request.TaskID).Valid() {
		return RecurringAutomationControlView{}, errInvalid("explicit workspace, series_id and task_id required")
	}
	if err := ctx.Err(); err != nil {
		return RecurringAutomationControlView{}, err
	}
	origin, err := absWorkspace(request.Workspace)
	if err != nil {
		return RecurringAutomationControlView{}, err
	}
	workspace, err := filepath.EvalSymlinks(origin)
	if err != nil {
		return RecurringAutomationControlView{}, err
	}
	state := &service.recurringAutomation
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.workspace != workspace || state.view.SeriesID != request.SeriesID || state.view.TaskID != request.TaskID {
		return RecurringAutomationControlView{SeriesID: request.SeriesID, TaskID: request.TaskID, State: "not_observed"}, nil
	}
	if stop {
		if digest == "" || digest != state.view.ReviewDigest {
			return RecurringAutomationControlView{}, workflow.ErrConflict
		}
		if state.cancel != nil {
			state.view.State = "cancel_requested"
			state.cancel()
		}
	}
	return state.view, nil
}
