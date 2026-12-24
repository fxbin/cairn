// [INPUT]: 首步后的独立审阅摘要和已持久验证的调度实例。
// [OUTPUT]: 仅确认、冷读或撤销后续步骤的独立回执；确认时间不得早于原领取。
// [POS]: 先实例锁后工作区锁；不调用执行、授权迁移或派发。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
)

// WorkflowScheduleContinuationConsentView 描述独立回执的历史状态，不表示运行已启用。
type WorkflowScheduleContinuationConsentView struct {
	Terms          WorkflowScheduleContinuationTerms `json:"terms"`
	ProposalDigest string                            `json:"proposal_digest"`
	ConfirmedAt    time.Time                         `json:"confirmed_at"`
	RevokedAt      *time.Time                        `json:"revoked_at,omitempty"`
	State          string                            `json:"state"`
}

// ConfirmWorkflowScheduleContinuation 在既有锁下重做预览，并只落独立回执。
func (service Service) ConfirmWorkflowScheduleContinuation(ctx context.Context, scope TaskScope, id, expected string, expiresAt time.Time) (WorkflowScheduleContinuationConsentView, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return WorkflowScheduleContinuationConsentView{}, err
	}
	claim, err := service.ReadWorkflowScheduleDispatch(ctx, scope, id)
	if err != nil {
		return WorkflowScheduleContinuationConsentView{}, err
	}
	wid := workflow.ScheduleDispatchWorkflowID(claim.ProposalDigest, claim.ClaimedAt)
	instance, err := lockWorkflowInstance(scope.StateDir, hash, wid)
	if err != nil {
		return WorkflowScheduleContinuationConsentView{}, err
	}
	defer instance.Release()
	workspace, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return WorkflowScheduleContinuationConsentView{}, err
	}
	defer workspace.Release()
	view, err := service.PreviewWorkflowScheduleContinuation(ctx, scope, id, expiresAt)
	if err != nil {
		return WorkflowScheduleContinuationConsentView{}, err
	}
	if expected == "" || expected != view.ProposalDigest || wid != view.Terms.WorkflowID {
		return WorkflowScheduleContinuationConsentView{}, fmt.Errorf("%w: exact continuation preview changed", workflow.ErrConflict)
	}
	body, _, err := encodeScheduleContinuationTerms(view.Terms)
	if err != nil {
		return WorkflowScheduleContinuationConsentView{}, err
	}
	now := time.Now().UTC()
	if now.Before(claim.ClaimedAt) || !now.Before(view.Terms.ExpiresAt) {
		return WorkflowScheduleContinuationConsentView{}, workflow.ErrConflict
	}
	store, err := workflowsqlite.OpenScheduleContinuationStore(ctx, scheduleContinuationDBPath(scope.StateDir, hash), false)
	if err != nil {
		return WorkflowScheduleContinuationConsentView{}, err
	}
	defer store.Close()
	record, err := store.Save(ctx, string(wid), workflowsqlite.ScheduleContinuationRecord{Body: body, Digest: expected, ConfirmedAt: now})
	if err != nil {
		return WorkflowScheduleContinuationConsentView{}, err
	}
	return projectScheduleContinuationConsent(record, claim, view.Terms.Registration, false, now)
}

// ReadWorkflowScheduleContinuationConsent 冷读历史回执，不创建数据库。
func (service Service) ReadWorkflowScheduleContinuationConsent(ctx context.Context, scope TaskScope, id string) (WorkflowScheduleContinuationConsentView, error) {
	return service.readOrRevokeScheduleContinuation(ctx, scope, id, "")
}

// RevokeWorkflowScheduleContinuation 撤销精确确认，失败不修改原首启授权。
func (service Service) RevokeWorkflowScheduleContinuation(ctx context.Context, scope TaskScope, id, expected string) (WorkflowScheduleContinuationConsentView, error) {
	if expected == "" {
		return WorkflowScheduleContinuationConsentView{}, workflow.ErrConflict
	}
	return service.readOrRevokeScheduleContinuation(ctx, scope, id, expected)
}

// readOrRevokeScheduleContinuation 只在撤销路径持有工作区锁，并先校验既有行。
func (service Service) readOrRevokeScheduleContinuation(ctx context.Context, scope TaskScope, id, revoke string) (WorkflowScheduleContinuationConsentView, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return WorkflowScheduleContinuationConsentView{}, err
	}
	if revoke != "" {
		lease, err := acquireWorkspaceLock(scope.StateDir, hash)
		if err != nil {
			return WorkflowScheduleContinuationConsentView{}, err
		}
		defer lease.Release()
	}
	claim, err := service.ReadWorkflowScheduleDispatch(ctx, scope, id)
	if err != nil {
		return WorkflowScheduleContinuationConsentView{}, err
	}
	original, err := service.ReadWorkflowScheduleAuthorization(ctx, scope, id)
	if err != nil {
		return WorkflowScheduleContinuationConsentView{}, err
	}
	wid := workflow.ScheduleDispatchWorkflowID(claim.ProposalDigest, claim.ClaimedAt)
	path := scheduleContinuationDBPath(scope.StateDir, hash)
	store, err := workflowsqlite.OpenScheduleContinuationStore(ctx, path, true)
	if errors.Is(err, os.ErrNotExist) {
		return WorkflowScheduleContinuationConsentView{}, ErrWorkflowNotFound
	}
	if err != nil {
		return WorkflowScheduleContinuationConsentView{}, err
	}
	record, err := store.Read(ctx, string(wid))
	_ = store.Close()
	if errors.Is(err, sql.ErrNoRows) {
		return WorkflowScheduleContinuationConsentView{}, ErrWorkflowNotFound
	}
	if err != nil {
		return WorkflowScheduleContinuationConsentView{}, err
	}
	now := time.Now().UTC()
	view, err := projectScheduleContinuationConsent(record, claim, original.Terms.Registration, original.RevokedAt != nil, now)
	if err != nil || revoke == "" {
		return view, err
	}
	if revoke != view.ProposalDigest {
		return WorkflowScheduleContinuationConsentView{}, workflow.ErrConflict
	}
	store, err = workflowsqlite.OpenScheduleContinuationStore(ctx, path, false)
	if err != nil {
		return WorkflowScheduleContinuationConsentView{}, err
	}
	defer store.Close()
	record, err = store.Revoke(ctx, string(wid), revoke, now)
	if err != nil {
		return WorkflowScheduleContinuationConsentView{}, err
	}
	return projectScheduleContinuationConsent(record, claim, original.Terms.Registration, original.RevokedAt != nil, now)
}

// projectScheduleContinuationConsent 重新编码冻结内容并核对原始领取，拒绝错配或损坏。
func projectScheduleContinuationConsent(record workflowsqlite.ScheduleContinuationRecord, claim WorkflowScheduleDispatchView, registration workflow.ScheduleRegistration, originalRevoked bool, now time.Time) (WorkflowScheduleContinuationConsentView, error) {
	var terms WorkflowScheduleContinuationTerms
	if err := json.Unmarshal(record.Body, &terms); err != nil {
		return WorkflowScheduleContinuationConsentView{}, ErrStateCorrupt
	}
	body, digest, err := encodeScheduleContinuationTerms(terms)
	if err != nil || digest != record.Digest || !bytes.Equal(body, record.Body) || terms.OriginalDigest != claim.ProposalDigest || terms.Registration != registration ||
		!terms.ClaimedAt.Equal(claim.ClaimedAt) || terms.Registration.ID != claim.ScheduleID || terms.Registration.TaskID != string(claim.TaskID) ||
		terms.WorkflowID != workflow.ScheduleDispatchWorkflowID(claim.ProposalDigest, claim.ClaimedAt) ||
		record.ConfirmedAt.Before(claim.ClaimedAt) || !record.ConfirmedAt.Before(terms.ExpiresAt) {
		return WorkflowScheduleContinuationConsentView{}, ErrStateCorrupt
	}
	state := "confirmed"
	switch {
	case record.RevokedAt != nil:
		state = "revoked"
	case originalRevoked:
		state = "original_revoked"
	case now.Before(record.ConfirmedAt):
		state = "clock_before_confirmation"
	case !now.Before(terms.ExpiresAt):
		state = "expired"
	}
	return WorkflowScheduleContinuationConsentView{Terms: terms, ProposalDigest: digest, ConfirmedAt: record.ConfirmedAt, RevokedAt: record.RevokedAt, State: state}, nil
}

// scheduleContinuationDBPath 将独立确认与原登记库分开，分属同一工作区状态根。
func scheduleContinuationDBPath(stateDir, hash string) string {
	return filepath.Join(filepath.Dir(scheduleRegistrationDBPath(stateDir, hash)), "schedule-continuations.db")
}
