// [INPUT]: 工作区、调度登记 ID 与触发事件提供的确切时隙。
// [OUTPUT]: 持久且不可重领的事实，查询时保守地保留待对账状态。
// [POS]: App 在工作区锁内复验任务、配置和确认，不连接执行器。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 调度领取与实际运行分离；本文件不启动模型。
// Author: fxbin
package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
)

// WorkflowScheduleDispatchView 只描述待对账的领取，不证明已启动或已结束。
type WorkflowScheduleDispatchView struct {
	ScheduleID     string    `json:"schedule_id"`
	TaskID         TaskID    `json:"task_id"`
	ProposalDigest string    `json:"proposal_digest"`
	Slot           time.Time `json:"slot"`
	ClaimedAt      time.Time `json:"claimed_at"`
	State          string    `json:"state"`
}

// ClaimWorkflowScheduleDispatch 对单个已确认时隙落账；不自动准备或重试运行。
func (service Service) ClaimWorkflowScheduleDispatch(ctx context.Context, scope TaskScope, id string, slot time.Time) (WorkflowScheduleDispatchView, error) {
	return service.claimWorkflowScheduleDispatch(ctx, scope, id, slot, nil)
}

// claimWorkflowScheduleDispatch 可在原领取锁内核对显式组合入口的附加收紧条件。
func (service Service) claimWorkflowScheduleDispatch(ctx context.Context, scope TaskScope, id string, slot time.Time, guard scheduleTailDispatchGuard) (WorkflowScheduleDispatchView, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return WorkflowScheduleDispatchView{}, err
	}
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return WorkflowScheduleDispatchView{}, err
	}
	defer lease.Release()
	if guard != nil {
		if err := guard(ctx, scope); err != nil {
			return WorkflowScheduleDispatchView{}, err
		}
	}
	consent, err := service.ReadWorkflowScheduleAuthorization(ctx, scope, id)
	if err != nil {
		return WorkflowScheduleDispatchView{}, err
	}
	if consent.State != "confirmed" || !slot.Equal(consent.Terms.Slot) || time.Now().Before(slot) {
		return WorkflowScheduleDispatchView{}, fmt.Errorf("%w: schedule does not have a due confirmed slot", workflow.ErrConflict)
	}
	checked, err := service.CheckWorkflowScheduleRegistration(ctx, scope, id)
	if err != nil {
		return WorkflowScheduleDispatchView{}, err
	}
	if checked.ScheduleRegistration != consent.Terms.Registration {
		return WorkflowScheduleDispatchView{}, fmt.Errorf("%w: schedule registration changed", workflow.ErrConflict)
	}
	store, err := workflowsqlite.OpenScheduleRegistrationStore(ctx, scheduleRegistrationDBPath(scope.StateDir, hash), false)
	if err != nil {
		return WorkflowScheduleDispatchView{}, err
	}
	defer store.Close()
	claim, err := store.ClaimScheduleDispatch(ctx, checked.ScheduleRegistration, dispatchConsentRecord(consent), slot)
	if err != nil {
		return WorkflowScheduleDispatchView{}, err
	}
	return projectScheduleDispatch(consent, claim), nil
}

// ReadWorkflowScheduleDispatch 冷读原领取；授权撤销或配置漂移都不擦除已消费的时隙。
func (service Service) ReadWorkflowScheduleDispatch(ctx context.Context, scope TaskScope, id string) (WorkflowScheduleDispatchView, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return WorkflowScheduleDispatchView{}, err
	}
	consent, err := service.ReadWorkflowScheduleAuthorization(ctx, scope, id)
	if err != nil {
		return WorkflowScheduleDispatchView{}, err
	}
	store, err := workflowsqlite.OpenScheduleRegistrationStore(ctx, scheduleRegistrationDBPath(scope.StateDir, hash), true)
	if err != nil {
		return WorkflowScheduleDispatchView{}, err
	}
	defer store.Close()
	claim, err := store.ReadScheduleDispatch(ctx, consent.Terms.Registration, dispatchConsentRecord(consent))
	if errors.Is(err, sql.ErrNoRows) {
		return WorkflowScheduleDispatchView{}, fmt.Errorf("%w: no schedule dispatch claim", ErrWorkflowNotFound)
	}
	if err != nil {
		return WorkflowScheduleDispatchView{}, err
	}
	return projectScheduleDispatch(consent, claim), nil
}

// dispatchConsentRecord 将已通过摘要复核的确认事实传给同库事务。
func dispatchConsentRecord(consent WorkflowScheduleConsentView) workflowsqlite.ScheduleConsent {
	return workflowsqlite.ScheduleConsent{
		Digest: consent.ProposalDigest, ConfirmedAt: consent.ConfirmedAt,
		ExpiresAt: consent.Terms.ExpiresAt, RevokedAt: consent.RevokedAt,
	}
}

// projectScheduleDispatch 不拿领取记录推断 Run、任务结果或可以再次执行。
func projectScheduleDispatch(consent WorkflowScheduleConsentView, claim workflowsqlite.ScheduleDispatchClaim) WorkflowScheduleDispatchView {
	registration := consent.Terms.Registration
	return WorkflowScheduleDispatchView{
		ScheduleID: registration.ID, TaskID: TaskID(registration.TaskID), ProposalDigest: consent.ProposalDigest,
		Slot: claim.Slot, ClaimedAt: claim.ClaimedAt, State: "needs_reconciliation",
	}
}
