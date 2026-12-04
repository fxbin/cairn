// [INPUT]: 指定工作区、单条调度登记及本次观察时刻。
// [OUTPUT]: 只读区分等待、时隙可评估、已关闭与已领取待对账。
// [POS]: App 复用一次性授权和领取事实；不计时、派发或授予执行资格。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/config"
)

// WorkflowScheduleWakeStatus 是诊断快照，不携带授权摘要，也不保证当前任务仍可执行。
type WorkflowScheduleWakeStatus struct {
	ScheduleID string     `json:"schedule_id"`
	State      string     `json:"state"`
	ObservedAt time.Time  `json:"observed_at"`
	Slot       time.Time  `json:"slot"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
}

// InspectWorkflowScheduleWake 只读观察单次冻结时隙，已领取优先于时钟、撤销或配置变化。
func (service Service) InspectWorkflowScheduleWake(ctx context.Context, scope TaskScope, id string, observedAt time.Time) (WorkflowScheduleWakeStatus, error) {
	if observedAt.IsZero() {
		return WorkflowScheduleWakeStatus{}, errors.New("schedule wake inspection requires an observation time")
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return WorkflowScheduleWakeStatus{}, err
	}
	draft, err := service.ReadWorkflowScheduleRegistration(ctx, scope, id)
	if err != nil {
		return WorkflowScheduleWakeStatus{}, err
	}
	registration := draft.ScheduleRegistration
	store, err := workflowsqlite.OpenScheduleRegistrationStore(ctx, scheduleRegistrationDBPath(scope.StateDir, hash), true)
	if err != nil {
		return WorkflowScheduleWakeStatus{}, err
	}
	defer store.Close()

	view := WorkflowScheduleWakeStatus{
		ScheduleID: registration.ID, State: "unconfirmed", ObservedAt: observedAt.UTC(), Slot: registration.FirstAt.UTC(),
	}
	saved, err := store.ReadScheduleConsent(ctx, registration)
	if errors.Is(err, sql.ErrNoRows) {
		return view, nil
	}
	if err != nil {
		return WorkflowScheduleWakeStatus{}, err
	}
	consent, err := projectScheduleConsent(registration, saved, view.ObservedAt)
	if err != nil {
		return WorkflowScheduleWakeStatus{}, err
	}
	view.ExpiresAt = &consent.Terms.ExpiresAt
	_, err = store.ReadScheduleDispatch(ctx, registration, dispatchConsentRecord(consent))
	if err == nil {
		view.State = "claimed_needs_reconciliation"
		return view, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return WorkflowScheduleWakeStatus{}, err
	}
	switch consent.State {
	case "revoked", "expired":
		view.State = consent.State
	case "confirmed":
		if err := config.Validate(scope.Config); err != nil {
			return WorkflowScheduleWakeStatus{}, err
		}
		switch {
		case view.ObservedAt.Before(consent.ConfirmedAt):
			view.State = "clock_before_confirmation"
		case scope.Config.Fingerprint() != registration.ConfigFingerprint:
			view.State = "config_changed"
		case view.ObservedAt.Before(view.Slot):
			view.State = "waiting_for_slot"
		default:
			// 仅说明观察时刻落在原授权时窗内；不能替代锁内任务与权限复查。
			view.State = "within_confirmed_window"
		}
	default:
		return WorkflowScheduleWakeStatus{}, fmt.Errorf("%w: unknown schedule consent state", ErrStateCorrupt)
	}
	return view, nil
}
