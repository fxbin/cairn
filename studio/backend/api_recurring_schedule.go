// [INPUT]: 显式选中的已保存配方、可选冻结草案、周期规则和精确独立确认。
// [OUTPUT]: 按原配方查看、准备确认或撤销有限周期，不启动运行。
// [POS]: 桌面桥复用 App 审阅和持久授权；不拥有独立运行时。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"
	"time"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// RecurringScheduleLookup 锚定当前工作区和用户写入的系列 ID。
type RecurringScheduleLookup struct {
	Workspace string `json:"workspace"`
	StateDir  string `json:"state_dir,omitempty"`
	SeriesID  string `json:"series_id"`
	TaskID    string `json:"task_id"`
	Digest    string `json:"digest,omitempty"`
}

// RecurringScheduleRequest 绑定已保存配方和前端统一为 UTC 的有限规则。
type RecurringScheduleRequest struct {
	RecurringScheduleLookup
	TaskRevision       uint64 `json:"task_revision"`
	DefinitionRevision uint64 `json:"definition_revision"`
	PlanDigest         string `json:"plan_digest"`
	DraftID            string `json:"draft_id,omitempty"`
	DraftRevision      uint64 `json:"draft_revision,omitempty"`
	DraftDigest        string `json:"draft_digest,omitempty"`
	FirstAt            string `json:"first_at"`
	IntervalMinutes    int    `json:"interval_minutes"`
	WindowMinutes      int    `json:"window_minutes"`
	Count              int    `json:"count"`
}

// RecurringScheduleSlotView 仅显示真实时窗，不输出领取键。
type RecurringScheduleSlotView struct {
	Index     int       `json:"index"`
	At        time.Time `json:"at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// RecurringScheduleDesktopView 只暴露所选周期的审阅结果与确认状态。
type RecurringScheduleDesktopView struct {
	SeriesID      string                      `json:"series_id"`
	TaskID        string                      `json:"task_id"`
	State         string                      `json:"state"`
	Digest        string                      `json:"digest"`
	DraftID       string                      `json:"draft_id,omitempty"`
	DraftRevision uint64                      `json:"draft_revision,omitempty"`
	DraftDigest   string                      `json:"draft_digest,omitempty"`
	Slots         []RecurringScheduleSlotView `json:"slots"`
}

// recurringDesktopScope 验证身份并复用桌面工作区解析。
func recurringDesktopScope(request RecurringScheduleLookup) (app.TaskScope, error) {
	if !workflow.DefinitionID(request.SeriesID).Valid() || !workflow.DefinitionID(request.TaskID).Valid() {
		return app.TaskScope{}, errInvalid("invalid series_id or task_id")
	}
	scope, _, err := desktopWorkflowScope(request.Workspace, request.StateDir)
	return app.TaskScope(scope), err
}

// recurringDesktopOptions 解析有限分钟数，不以界面默认代替有效时间。
func recurringDesktopOptions(request RecurringScheduleRequest) (app.RecurringScheduleOptions, error) {
	at, err := time.Parse(time.RFC3339, request.FirstAt)
	if err != nil || request.IntervalMinutes < 1 || request.IntervalMinutes > 1440 ||
		request.WindowMinutes < 1 || request.WindowMinutes > request.IntervalMinutes ||
		request.Count < 2 || request.Count > 8 {
		return app.RecurringScheduleOptions{}, errInvalid("invalid recurring bounds")
	}
	return app.RecurringScheduleOptions{
		ID: request.SeriesID, TaskID: app.TaskID(request.TaskID),
		Anchor:  app.TaskPlanReviewAnchor{TaskRevision: request.TaskRevision, DefinitionRevision: request.DefinitionRevision, Digest: request.PlanDigest},
		Draft:   app.RecurringDraftAnchor{DraftID: request.DraftID, Revision: request.DraftRevision, Digest: request.DraftDigest},
		FirstAt: at, Interval: time.Duration(request.IntervalMinutes) * time.Minute, Window: time.Duration(request.WindowMinutes) * time.Minute, Count: request.Count,
	}, nil
}

// recurringDesktopView 裁剪内部持久身份与配置详情，保留用户需核对的范围。
func recurringDesktopView(view app.RecurringScheduleView) RecurringScheduleDesktopView {
	slots := make([]RecurringScheduleSlotView, 0, len(view.Slots))
	for _, slot := range view.Slots {
		slots = append(slots, RecurringScheduleSlotView{Index: slot.Index, At: slot.At, ExpiresAt: slot.ExpiresAt})
	}
	return RecurringScheduleDesktopView{SeriesID: view.Terms.Schedule.ID, TaskID: string(view.Terms.TaskID), State: view.State, Digest: view.Digest, Slots: slots,
		DraftID: view.Terms.DraftID, DraftRevision: view.Terms.DraftRevision, DraftDigest: view.Terms.DraftDigest}
}

// PreviewRecurringAutomation 返回当前草案的精确有限范围，不保存。
func (service *Service) PreviewRecurringAutomation(ctx context.Context, request RecurringScheduleRequest) (RecurringScheduleDesktopView, error) {
	scope, err := recurringDesktopScope(request.RecurringScheduleLookup)
	if err != nil {
		return RecurringScheduleDesktopView{}, err
	}
	opt, err := recurringDesktopOptions(request)
	if err != nil {
		return RecurringScheduleDesktopView{}, err
	}
	view, err := service.api.service.PreviewRecurringSchedule(ctx, scope, opt)
	if err != nil {
		return RecurringScheduleDesktopView{}, err
	}
	return recurringDesktopView(view), nil
}

// ConfirmRecurringAutomation 仅确认当前仍然匹配的提议，不调用启动控制器。
func (service *Service) ConfirmRecurringAutomation(ctx context.Context, request RecurringScheduleRequest) (RecurringScheduleDesktopView, error) {
	scope, err := recurringDesktopScope(request.RecurringScheduleLookup)
	if err != nil {
		return RecurringScheduleDesktopView{}, err
	}
	opt, err := recurringDesktopOptions(request)
	if err != nil {
		return RecurringScheduleDesktopView{}, err
	}
	view, err := service.api.service.ConfirmRecurringSchedule(ctx, scope, opt, request.Digest)
	if err != nil {
		return RecurringScheduleDesktopView{}, err
	}
	return recurringDesktopView(view), nil
}

// ReadRecurringAutomation 只显示当前所选源任务所拥有的周期。
func (service *Service) ReadRecurringAutomation(ctx context.Context, request RecurringScheduleLookup) (RecurringScheduleDesktopView, error) {
	scope, err := recurringDesktopScope(request)
	if err != nil {
		return RecurringScheduleDesktopView{}, err
	}
	view, err := service.api.service.ReadRecurringSchedule(ctx, scope, request.SeriesID)
	if err != nil {
		return RecurringScheduleDesktopView{}, err
	}
	if view.Terms.TaskID != app.TaskID(request.TaskID) {
		return RecurringScheduleDesktopView{}, workflow.ErrConflict
	}
	return recurringDesktopView(view), nil
}

// RevokeRecurringAutomation 绑定同一任务与摘要，在 App 中撤销后不会重发。
func (service *Service) RevokeRecurringAutomation(ctx context.Context, request RecurringScheduleLookup) (RecurringScheduleDesktopView, error) {
	if request.Digest == "" {
		return RecurringScheduleDesktopView{}, workflow.ErrConflict
	}
	if _, err := service.ReadRecurringAutomation(ctx, request); err != nil {
		return RecurringScheduleDesktopView{}, err
	}
	scope, err := recurringDesktopScope(request)
	if err != nil {
		return RecurringScheduleDesktopView{}, err
	}
	view, err := service.api.service.RevokeRecurringSchedule(ctx, scope, request.SeriesID, request.Digest)
	if err != nil {
		return RecurringScheduleDesktopView{}, err
	}
	return recurringDesktopView(view), nil
}

// ReviewRecurringAutomationStart 仅显示已确认周期的首启范围，不发起运行。
func (service *Service) ReviewRecurringAutomationStart(ctx context.Context, request RecurringScheduleLookup) (app.RecurringStartReview, error) {
	scope, err := recurringDesktopScope(request)
	if err != nil {
		return app.RecurringStartReview{}, err
	}
	return service.api.service.ReviewRecurringForegroundStart(ctx, scope, request.SeriesID, app.TaskID(request.TaskID), request.Digest)
}
