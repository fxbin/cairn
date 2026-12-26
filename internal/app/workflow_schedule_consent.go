// [INPUT]: 用户显式确认 schedule 预览摘要，或查询 / 撤销已有记录。
// [OUTPUT]: 一次性确认状态与固定执行范围，不启动或派发任务。
// [POS]: App 通过同工作区排他锁复验当前计划并保存确认事实。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件与调度器、模型和执行器无运行连接。
// Author: fxbin
package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/app/schedule"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
)

// WorkflowScheduleConsentView 是登记确认事实；尚无连接的派发器，因此 Enabled 为 false。
type WorkflowScheduleConsentView struct {
	Terms          WorkflowScheduleAuthorizationTerms `json:"terms"`
	ProposalDigest string                             `json:"proposal_digest"`
	ConfirmedAt    time.Time                          `json:"confirmed_at"`
	RevokedAt      *time.Time                         `json:"revoked_at,omitempty"`
	State          string                             `json:"state"`
	Enabled        bool                               `json:"enabled"`
}

// AuthorizeWorkflowSchedule 仅当用户给出对应预览摘要时，在锁内保存单次确认。
func (service Service) AuthorizeWorkflowSchedule(ctx context.Context, scope TaskScope, id, expected string, expiresAt time.Time) (WorkflowScheduleConsentView, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return WorkflowScheduleConsentView{}, err
	}
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return WorkflowScheduleConsentView{}, err
	}
	defer lease.Release()
	verified, err := service.CheckWorkflowScheduleRegistration(ctx, scope, id)
	if err != nil {
		return WorkflowScheduleConsentView{}, err
	}
	now := time.Now().UTC()
	registration := verified.ScheduleRegistration
	preview, err := schedule.PreviewAuthorization(registration, expiresAt, now)
	if err != nil {
		return WorkflowScheduleConsentView{}, err
	}
	if expected == "" || preview.ProposalDigest != expected {
		return WorkflowScheduleConsentView{}, errors.New("reviewed schedule proposal digest does not match")
	}
	store, err := workflowsqlite.OpenScheduleRegistrationStore(ctx, scheduleRegistrationDBPath(scope.StateDir, hash), false)
	if err != nil {
		return WorkflowScheduleConsentView{}, err
	}
	defer store.Close()
	saved, err := store.SaveScheduleConsent(ctx, registration, workflowsqlite.ScheduleConsent{
		Digest: expected, ConfirmedAt: now, ExpiresAt: preview.Terms.ExpiresAt,
	})
	if err != nil {
		return WorkflowScheduleConsentView{}, err
	}
	return projectScheduleConsent(registration, saved, now)
}

// ReadWorkflowScheduleAuthorization 查询确认事实，不把历史记录视为当前可执行。
func (service Service) ReadWorkflowScheduleAuthorization(ctx context.Context, scope TaskScope, id string) (WorkflowScheduleConsentView, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return WorkflowScheduleConsentView{}, err
	}
	draft, err := service.ReadWorkflowScheduleRegistration(ctx, scope, id)
	if err != nil {
		return WorkflowScheduleConsentView{}, err
	}
	store, err := workflowsqlite.OpenScheduleRegistrationStore(ctx, scheduleRegistrationDBPath(scope.StateDir, hash), true)
	if err != nil {
		return WorkflowScheduleConsentView{}, err
	}
	defer store.Close()
	saved, err := store.ReadScheduleConsent(ctx, draft.ScheduleRegistration)
	if errors.Is(err, sql.ErrNoRows) {
		return WorkflowScheduleConsentView{}, fmt.Errorf("%w: no schedule confirmation", ErrWorkflowNotFound)
	}
	if err != nil {
		return WorkflowScheduleConsentView{}, err
	}
	return projectScheduleConsent(draft.ScheduleRegistration, saved, time.Now())
}

// RevokeWorkflowSchedule 撤销精确确认；即使当前 Task 或配置已变化，也能阻止派发。
func (service Service) RevokeWorkflowSchedule(ctx context.Context, scope TaskScope, id, expected string) (WorkflowScheduleConsentView, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return WorkflowScheduleConsentView{}, err
	}
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return WorkflowScheduleConsentView{}, err
	}
	defer lease.Release()
	prior, err := service.ReadWorkflowScheduleAuthorization(ctx, scope, id)
	if err != nil {
		return WorkflowScheduleConsentView{}, err
	}
	if expected == "" || expected != prior.ProposalDigest {
		return WorkflowScheduleConsentView{}, errors.New("schedule confirmation digest does not match")
	}
	store, err := workflowsqlite.OpenScheduleRegistrationStore(ctx, scheduleRegistrationDBPath(scope.StateDir, hash), false)
	if err != nil {
		return WorkflowScheduleConsentView{}, err
	}
	defer store.Close()
	now := time.Now().UTC()
	saved, err := store.RevokeScheduleConsent(ctx, prior.Terms.Registration, expected, now)
	if err != nil {
		return WorkflowScheduleConsentView{}, err
	}
	return projectScheduleConsent(prior.Terms.Registration, saved, now)
}

// projectScheduleConsent 重推导原确认的摘要，区分已记录、已过期和已撤销。
func projectScheduleConsent(registration workflow.ScheduleRegistration, saved workflowsqlite.ScheduleConsent, now time.Time) (WorkflowScheduleConsentView, error) {
	original, err := schedule.PreviewAuthorization(registration, saved.ExpiresAt, saved.ConfirmedAt)
	if err != nil || original.ProposalDigest != saved.Digest {
		return WorkflowScheduleConsentView{}, fmt.Errorf("%w: invalid schedule confirmation terms", ErrStateCorrupt)
	}
	state := "confirmed"
	if saved.RevokedAt != nil {
		state = "revoked"
	} else if !now.Before(saved.ExpiresAt) {
		state = "expired"
	}
	return WorkflowScheduleConsentView{
		Terms: original.Terms, ProposalDigest: saved.Digest, ConfirmedAt: saved.ConfirmedAt,
		RevokedAt: saved.RevokedAt, State: state, Enabled: false,
	}, nil
}
