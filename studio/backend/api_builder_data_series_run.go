// [INPUT]: 显式绑定的文本运算、独立周期范围和确切审阅摘要。
// [OUTPUT]: 脱敏的周期预览与同进程控制状态；每槽证据另行冷读。
// [POS]: 绑定桌面进程生命周期，不启用后台常驻、自动重试或 Agent。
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
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// BuilderDataSeriesRunRequest 固定数据与有限的未来时间窗口。
type BuilderDataSeriesRunRequest struct {
	BuilderDataRunRequest
	SeriesID        string `json:"series_id"`
	FirstAt         string `json:"first_at"`
	IntervalMinutes int    `json:"interval_minutes"`
	WindowMinutes   int    `json:"window_minutes"`
	Count           int    `json:"count"`
}

// BuilderDataSeriesRunConfirmation 单独确认整个周期，而不是单次数据审阅。
type BuilderDataSeriesRunConfirmation struct {
	BuilderDataSeriesRunRequest
	ConfirmedDigest string `json:"confirmed_digest"`
}

// BuilderDataSeriesRunPreview 裁剪内部范围锚点和领取身份，保留用户可审阅事实。
type BuilderDataSeriesRunPreview struct {
	SeriesID string                      `json:"series_id"`
	Review   app.BuilderDataReview       `json:"review"`
	Slots    []RecurringScheduleSlotView `json:"slots"`
	Digest   string                      `json:"digest"`
}

// BuilderDataSeriesControlRequest 指定本机的精确工作区和周期。
type BuilderDataSeriesControlRequest struct {
	BuilderDataSeriesRequest
	Digest string `json:"digest"`
}

// BuilderDataSeriesControlView 是同进程观察，不代表任何时隙已领取或完成。
type BuilderDataSeriesControlView struct {
	SeriesID string `json:"series_id"`
	Digest   string `json:"digest,omitempty"`
	State    string `json:"state"`
}

// builderDataSeriesControl 只持有一个前台观察句柄；持久证据仍来自 App。
type builderDataSeriesControl struct {
	mu        sync.Mutex
	workspace string
	view      BuilderDataSeriesControlView
	cancel    context.CancelFunc
}

// studioBuilderSeriesOptions 以与单轮相同的方式验数据，并限定时间和时隙数。
func studioBuilderSeriesOptions(request BuilderDataSeriesRunRequest) (app.BuilderDataSeriesOptions, error) {
	if !workflow.DefinitionID(request.SeriesID).Valid() || request.IntervalMinutes < 1 || request.IntervalMinutes > 1440 ||
		request.WindowMinutes < 1 || request.WindowMinutes > request.IntervalMinutes || request.Count < 2 || request.Count > 8 {
		return app.BuilderDataSeriesOptions{}, errInvalid("invalid data series range")
	}
	at, err := time.Parse(time.RFC3339, request.FirstAt)
	if err != nil {
		return app.BuilderDataSeriesOptions{}, errInvalid("invalid first_at")
	}
	data, err := builderDataRunOptions(request.BuilderDataRunRequest)
	return app.BuilderDataSeriesOptions{
		ID: request.SeriesID, Data: data, FirstAt: at, Interval: time.Duration(request.IntervalMinutes) * time.Minute,
		Window: time.Duration(request.WindowMinutes) * time.Minute, Count: request.Count,
	}, err
}

// PreviewStudioBuilderDataSeries 纯预览，不领取时段或运行数据。
func (service *Service) PreviewStudioBuilderDataSeries(ctx context.Context, request BuilderDataSeriesRunRequest) (BuilderDataSeriesRunPreview, error) {
	scope, err := builderReviewScope(request.BuilderReviewLookup)
	if err != nil {
		return BuilderDataSeriesRunPreview{}, err
	}
	options, err := studioBuilderSeriesOptions(request)
	if err != nil {
		return BuilderDataSeriesRunPreview{}, err
	}
	preview, err := service.api.service.PreviewBuilderDataSeries(ctx, scope, options)
	if err != nil {
		return BuilderDataSeriesRunPreview{}, err
	}
	view := BuilderDataSeriesRunPreview{SeriesID: options.ID, Review: preview.Review, Digest: preview.Digest, Slots: make([]RecurringScheduleSlotView, 0, len(preview.Slots))}
	for _, slot := range preview.Slots {
		view.Slots = append(view.Slots, RecurringScheduleSlotView{Index: slot.Index, At: slot.At, ExpiresAt: slot.ExpiresAt})
	}
	return view, nil
}

// StartStudioBuilderDataSeries 只在时间和数据的精确摘要匹配后交给前台生命周期。
func (service *Service) StartStudioBuilderDataSeries(ctx context.Context, request BuilderDataSeriesRunConfirmation) (BuilderDataSeriesControlView, error) {
	lookup := request.BuilderReviewLookup
	load := func() (app.WorkflowScope, error) { return builderReviewScope(lookup) }
	scope, err := load()
	if err != nil {
		return BuilderDataSeriesControlView{}, err
	}
	options, err := studioBuilderSeriesOptions(request.BuilderDataSeriesRunRequest)
	if err != nil {
		return BuilderDataSeriesControlView{}, err
	}
	preview, err := service.api.service.PreviewBuilderDataSeries(ctx, scope, options)
	if err != nil {
		return BuilderDataSeriesControlView{}, err
	}
	if err := ctx.Err(); err != nil {
		return BuilderDataSeriesControlView{}, err
	}
	if preview.Digest != request.ConfirmedDigest {
		return BuilderDataSeriesControlView{}, workflow.ErrConflict
	}

	state := &service.builderDataSeries
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.cancel != nil {
		return BuilderDataSeriesControlView{}, errInvalid("one data series already active in this process")
	}
	controller := service.api.controller
	runCtx, cancel, err := controller.runContext()
	if err != nil {
		return BuilderDataSeriesControlView{}, err
	}
	view := BuilderDataSeriesControlView{SeriesID: options.ID, Digest: preview.Digest, State: "active"}
	state.workspace, state.view, state.cancel = scope.Workspace, view, cancel
	if err := controller.launch(func() {
		defer cancel()
		result, runErr := service.api.service.RunBuilderDataSeries(runCtx, load, options, view.Digest)
		state.mu.Lock()
		defer state.mu.Unlock()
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
		state.workspace, state.view, state.cancel = "", BuilderDataSeriesControlView{}, nil
		return BuilderDataSeriesControlView{}, err
	}
	return view, nil
}

// ObserveStudioBuilderDataSeries 查询本机观察状态；无句柄不等于没有历史。
func (service *Service) ObserveStudioBuilderDataSeries(ctx context.Context, request BuilderDataSeriesRequest) (BuilderDataSeriesControlView, error) {
	return service.controlStudioBuilderDataSeries(ctx, request, "", false)
}

// CancelStudioBuilderDataSeries 只取消确切匹配的前台等待，不撤销既有槽事实。
func (service *Service) CancelStudioBuilderDataSeries(ctx context.Context, request BuilderDataSeriesControlRequest) (BuilderDataSeriesControlView, error) {
	return service.controlStudioBuilderDataSeries(ctx, request.BuilderDataSeriesRequest, request.Digest, true)
}

// controlStudioBuilderDataSeries 隔离其他工作区，并要求取消请求持有精确观察摘要。
func (service *Service) controlStudioBuilderDataSeries(ctx context.Context, request BuilderDataSeriesRequest, digest string, stop bool) (BuilderDataSeriesControlView, error) {
	if request.Workspace == "" || !workflow.DefinitionID(request.SeriesID).Valid() {
		return BuilderDataSeriesControlView{}, errInvalid("workspace and valid series_id are required")
	}
	if err := ctx.Err(); err != nil {
		return BuilderDataSeriesControlView{}, err
	}
	origin, err := absWorkspace(request.Workspace)
	if err != nil {
		return BuilderDataSeriesControlView{}, err
	}
	// 取消无需读取当前配置，以免配置损坏时不能停止预先确认的等待。
	workspace, err := filepath.EvalSymlinks(origin)
	if err != nil {
		return BuilderDataSeriesControlView{}, err
	}
	state := &service.builderDataSeries
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.workspace != workspace || state.view.SeriesID != request.SeriesID {
		return BuilderDataSeriesControlView{SeriesID: request.SeriesID, State: "not_observed"}, nil
	}
	if stop {
		if digest == "" || digest != state.view.Digest {
			return BuilderDataSeriesControlView{}, workflow.ErrConflict
		}
		if state.cancel != nil {
			state.view.State = "cancel_requested"
			state.cancel()
		}
	}
	return state.view, nil
}
