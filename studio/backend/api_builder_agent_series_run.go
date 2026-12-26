// [INPUT]: 经 App 读取工作流合同。冻结 Agent 图、独立原生命名预设、有限周期和确切审阅摘要。
// [OUTPUT]: 脱敏的周期预览与同进程控制状态；只返回 App 已核验的每槽结果。
// [POS]: 绑定桌面进程生命周期，不启用后台常驻、自动重试或扩大工具权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"time"

	"github.com/fxbin/cairn/internal/app"
)

// BuilderAgentSeriesRunRequest 固定草案与有限的未来时间窗口。
type BuilderAgentSeriesRunRequest struct {
	BuilderReviewLookup
	SeriesID        string `json:"series_id"`
	FirstAt         string `json:"first_at"`
	IntervalMinutes int    `json:"interval_minutes"`
	WindowMinutes   int    `json:"window_minutes"`
	Count           int    `json:"count"`
}

// BuilderAgentSeriesRunConfirmation 单独确认整个周期，而不是单次 Agent 审阅。
type BuilderAgentSeriesRunConfirmation struct {
	BuilderAgentSeriesRunRequest
	ConfirmedDigest string `json:"confirmed_digest"`
}

// BuilderAgentSeriesRunPreview 裁剪内部范围锚点和领取身份，保留用户可审阅事实。
type BuilderAgentSeriesRunPreview struct {
	SeriesID string                      `json:"series_id"`
	Review   app.BuilderAgentReview      `json:"review"`
	Slots    []RecurringScheduleSlotView `json:"slots"`
	Digest   string                      `json:"digest"`
}

// BuilderAgentSeriesControlRequest 指定本机的精确工作区和周期。
type BuilderAgentSeriesControlRequest struct {
	Workspace string `json:"workspace"`
	SeriesID  string `json:"series_id"`
	Digest    string `json:"digest"`
}

// BuilderAgentSeriesControlView 是同进程观察，不代表任何时隙已领取或完成。
type BuilderAgentSeriesControlView struct {
	SeriesID string                         `json:"series_id"`
	Digest   string                         `json:"digest,omitempty"`
	State    string                         `json:"state"`
	Slots    []StudioBuilderAgentSlotResult `json:"slots,omitempty"`
	Skipped  []int                          `json:"skipped,omitempty"`
}

// StudioBuilderAgentSlotResult 只暴露 App 已核验的工作流、Run 和人工门，不携带领取键。
type StudioBuilderAgentSlotResult struct {
	Index           int      `json:"index"`
	WorkflowID      string   `json:"workflow_id,omitempty"`
	RunIDs          []string `json:"run_ids,omitempty"`
	WaitingForHuman bool     `json:"waiting_for_human"`
}

// builderAgentSeriesControl 只持有一个前台观察句柄；持久证据仍来自 App。
type builderAgentSeriesControl struct {
	mu        sync.Mutex
	workspace string
	view      BuilderAgentSeriesControlView
	cancel    context.CancelFunc
}

// studioBuilderAgentSeriesOptions 以与单轮相同的方式校验来源，并限定时间和时隙数。
func (service *Service) studioBuilderAgentSeriesOptions(request BuilderAgentSeriesRunRequest) (app.BuilderAgentSeriesOptions, error) {
	if service.namedBuilderAgentSource == "" || !app.WorkflowDefinitionID(request.SeriesID).Valid() || request.IntervalMinutes < 1 || request.IntervalMinutes > 1440 ||
		request.WindowMinutes < 1 || request.WindowMinutes > request.IntervalMinutes || request.Count < 2 || request.Count > 8 {
		return app.BuilderAgentSeriesOptions{}, errInvalid("invalid Agent series range")
	}
	at, err := time.Parse(time.RFC3339, request.FirstAt)
	if err != nil {
		return app.BuilderAgentSeriesOptions{}, errInvalid("invalid first_at")
	}
	return app.BuilderAgentSeriesOptions{
		ID: request.SeriesID, DraftID: request.DraftID, Revision: request.Revision, Preset: service.namedBuilderAgentSource,
		FirstAt: at, Interval: time.Duration(request.IntervalMinutes) * time.Minute,
		Window: time.Duration(request.WindowMinutes) * time.Minute, Count: request.Count,
	}, nil
}

// PreviewStudioBuilderAgentSeries 纯预览，不领取时段或调用模型。
func (service *Service) PreviewStudioBuilderAgentSeries(ctx context.Context, request BuilderAgentSeriesRunRequest) (BuilderAgentSeriesRunPreview, error) {
	scope, err := builderReviewScope(request.BuilderReviewLookup)
	if err != nil {
		return BuilderAgentSeriesRunPreview{}, err
	}
	options, err := service.studioBuilderAgentSeriesOptions(request)
	if err != nil {
		return BuilderAgentSeriesRunPreview{}, err
	}
	preview, err := service.api.service.PreviewBuilderAgentSeries(ctx, scope, options)
	if err != nil {
		return BuilderAgentSeriesRunPreview{}, err
	}
	view := BuilderAgentSeriesRunPreview{SeriesID: options.ID, Review: preview.Agent, Digest: preview.Digest, Slots: make([]RecurringScheduleSlotView, 0, len(preview.Slots))}
	for _, slot := range preview.Slots {
		view.Slots = append(view.Slots, RecurringScheduleSlotView{Index: slot.Index, At: slot.At, ExpiresAt: slot.ExpiresAt})
	}
	return view, nil
}

// StartStudioBuilderAgentSeries 只在时间和 Agent 的精确摘要匹配后交给前台生命周期。
func (service *Service) StartStudioBuilderAgentSeries(ctx context.Context, request BuilderAgentSeriesRunConfirmation) (BuilderAgentSeriesControlView, error) {
	lookup := request.BuilderReviewLookup
	load := func() (app.WorkflowScope, error) { return builderReviewScope(lookup) }
	scope, err := load()
	if err != nil {
		return BuilderAgentSeriesControlView{}, err
	}
	options, err := service.studioBuilderAgentSeriesOptions(request.BuilderAgentSeriesRunRequest)
	if err != nil {
		return BuilderAgentSeriesControlView{}, err
	}
	preview, err := service.api.service.PreviewBuilderAgentSeries(ctx, scope, options)
	if err != nil {
		return BuilderAgentSeriesControlView{}, err
	}
	if err := ctx.Err(); err != nil {
		return BuilderAgentSeriesControlView{}, err
	}
	if preview.Digest != request.ConfirmedDigest {
		return BuilderAgentSeriesControlView{}, app.ErrWorkflowDefinitionConflict
	}

	state := &service.builderAgentSeries
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.cancel != nil {
		return BuilderAgentSeriesControlView{}, errInvalid("one Agent series already active in this process")
	}
	if state.workspace == scope.Workspace && state.view.SeriesID == options.ID {
		return BuilderAgentSeriesControlView{}, app.ErrWorkflowDefinitionConflict
	}
	controller := service.api.controller
	if controller == nil {
		return BuilderAgentSeriesControlView{}, app.ErrWorkflowDefinitionConflict
	}
	runCtx, cancel, err := controller.runContext()
	if err != nil {
		return BuilderAgentSeriesControlView{}, err
	}
	view := BuilderAgentSeriesControlView{SeriesID: options.ID, Digest: preview.Digest, State: "active"}
	state.workspace, state.view, state.cancel = scope.Workspace, view, cancel
	if err := controller.launch(func() {
		defer cancel()
		result, runErr := service.api.service.RunBuilderAgentSeries(runCtx, load, options, view.Digest)
		state.mu.Lock()
		defer state.mu.Unlock()
		if errors.Is(runErr, app.ErrStateCorrupt) {
			// 身份不一致时不把未核验的 ID 当成导航入口。
			result.Items = nil
		}
		for _, slot := range result.Items {
			state.view.Slots = append(state.view.Slots, StudioBuilderAgentSlotResult{
				Index: slot.Index, WorkflowID: slot.WorkflowID, RunIDs: slot.RunIDs, WaitingForHuman: slot.WaitingForHuman,
			})
		}
		state.view.Skipped = result.Skipped
		switch {
		case errors.Is(runErr, context.Canceled):
			state.view.State = "canceled"
		case runErr != nil:
			state.view.State = "stopped_unverified"
		case len(result.Skipped) != 0:
			state.view.State = "finished_with_missed_slots"
		default:
			state.view.State = "finished"
		}
		state.cancel = nil
	}); err != nil {
		cancel()
		state.workspace, state.view, state.cancel = "", BuilderAgentSeriesControlView{}, nil
		return BuilderAgentSeriesControlView{}, err
	}
	return view, nil
}

// ObserveStudioBuilderAgentSeries 查询本机观察状态；无句柄不等于没有历史。
func (service *Service) ObserveStudioBuilderAgentSeries(ctx context.Context, request WorkspaceRequest) (BuilderAgentSeriesControlView, error) {
	return service.controlStudioBuilderAgentSeries(ctx, request.Workspace, "", "", false)
}

// CancelStudioBuilderAgentSeries 只取消确切匹配的前台等待，不撤销既有槽事实。
func (service *Service) CancelStudioBuilderAgentSeries(ctx context.Context, request BuilderAgentSeriesControlRequest) (BuilderAgentSeriesControlView, error) {
	return service.controlStudioBuilderAgentSeries(ctx, request.Workspace, request.SeriesID, request.Digest, true)
}

// controlStudioBuilderAgentSeries 不读取可能已损坏的运行配置，也不展示其他工作区的数据。
func (service *Service) controlStudioBuilderAgentSeries(ctx context.Context, workspace, seriesID, digest string, stop bool) (BuilderAgentSeriesControlView, error) {
	if service.namedBuilderAgentSource == "" {
		return BuilderAgentSeriesControlView{State: "disabled"}, nil
	}
	if workspace == "" || (stop && !app.WorkflowDefinitionID(seriesID).Valid()) {
		return BuilderAgentSeriesControlView{}, errInvalid("workspace and valid cancellation identity required")
	}
	if err := ctx.Err(); err != nil {
		return BuilderAgentSeriesControlView{}, err
	}
	origin, err := absWorkspace(workspace)
	if err != nil {
		return BuilderAgentSeriesControlView{}, err
	}
	current, err := filepath.EvalSymlinks(origin)
	if err != nil {
		return BuilderAgentSeriesControlView{}, err
	}
	state := &service.builderAgentSeries
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.workspace != current || state.view.SeriesID == "" {
		return BuilderAgentSeriesControlView{State: "not_observed"}, nil
	}
	if stop {
		if seriesID != state.view.SeriesID || digest == "" || digest != state.view.Digest {
			return BuilderAgentSeriesControlView{}, app.ErrWorkflowDefinitionConflict
		}
		if state.cancel != nil {
			state.view.State = "cancel_requested"
			state.cancel()
		}
	}
	return state.view, nil
}
