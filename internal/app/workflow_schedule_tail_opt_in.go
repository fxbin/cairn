// [INPUT]: 已确认的一次性首启、当前审阅锚点、独立续跑截止时间和精确摘要。
// [OUTPUT]: 首启前预览、确认、冷读或撤销独立续跑回执，不触发运行。
// [POS]: 同工作区锁下重验登记与原确认。与首启、首步后回执和执行器隔离。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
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

// scheduleTailOptInMaxWindow 限制一次续跑的启动窗口，不能跨下个登记时隙。
const scheduleTailOptInMaxWindow = 30 * time.Minute

// WorkflowScheduleTailOptInTerms 绑定首启的唯一时隙、审阅范围和两个后续节点。
type WorkflowScheduleTailOptInTerms struct {
	Original            WorkflowScheduleAuthorizationTerms  `json:"original"`
	OriginalDigest      string                              `json:"original_digest"`
	OriginalConfirmedAt time.Time                           `json:"original_confirmed_at"`
	ExpiresAt           time.Time                           `json:"expires_at"`
	Steps               [2]WorkflowScheduleContinuationStep `json:"steps"`
}

// WorkflowScheduleTailOptInView 区分只读预览和已保存回执，任何状态都不代表启用。
type WorkflowScheduleTailOptInView struct {
	Terms          WorkflowScheduleTailOptInTerms `json:"terms"`
	ProposalDigest string                         `json:"proposal_digest"`
	State          string                         `json:"state"`
	ConfirmedAt    *time.Time                     `json:"confirmed_at,omitempty"`
	RevokedAt      *time.Time                     `json:"revoked_at,omitempty"`
	Enabled        bool                           `json:"enabled"`
}

// PreviewWorkflowScheduleTailOptIn 仅在已授权时隙到达前且审阅仍有效时给出独立提议。
func (service Service) PreviewWorkflowScheduleTailOptIn(ctx context.Context, scope TaskScope, id string, expiresAt time.Time) (WorkflowScheduleTailOptInView, error) {
	original, err := service.ReadWorkflowScheduleAuthorization(ctx, scope, id)
	if err != nil {
		return WorkflowScheduleTailOptInView{}, err
	}
	checked, err := service.CheckWorkflowScheduleRegistration(ctx, scope, id)
	if err != nil {
		return WorkflowScheduleTailOptInView{}, err
	}
	if original.State != "confirmed" || checked.ScheduleRegistration != original.Terms.Registration {
		return WorkflowScheduleTailOptInView{}, workflow.ErrConflict
	}
	return buildScheduleTailOptIn(original, expiresAt, time.Now())
}

// buildScheduleTailOptIn 生成独立版本的摘要，可用保存时间冷复核，不能沿用两类旧摘要。
func buildScheduleTailOptIn(original WorkflowScheduleConsentView, expiresAt, reviewedAt time.Time) (WorkflowScheduleTailOptInView, error) {
	slot := original.Terms.Slot
	expiresAt = expiresAt.UTC()
	if reviewedAt.Before(original.ConfirmedAt) || !reviewedAt.Before(slot) ||
		!expiresAt.After(slot) || expiresAt.After(slot.Add(min(original.Terms.Registration.Interval, scheduleTailOptInMaxWindow))) {
		return WorkflowScheduleTailOptInView{}, fmt.Errorf("%w: opt-in must be reviewed before the slot and expire within its bounded tail window", workflow.ErrConflict)
	}
	terms := WorkflowScheduleTailOptInTerms{
		Original: original.Terms, OriginalDigest: original.ProposalDigest, OriginalConfirmedAt: original.ConfirmedAt,
		ExpiresAt: expiresAt, Steps: [2]WorkflowScheduleContinuationStep{{ID: taskProgramStepID, Kind: workflow.StepKindVerify}, {ID: taskReviewStepID, Kind: workflow.StepKindReview}},
	}
	body, err := json.Marshal(terms)
	if err != nil {
		return WorkflowScheduleTailOptInView{}, err
	}
	digest := sha256.Sum256(append([]byte("cairn-schedule-tail-opt-in-v1\x00"), body...))
	return WorkflowScheduleTailOptInView{Terms: terms, ProposalDigest: fmt.Sprintf("sha256:%x", digest), State: "preview"}, nil
}

// ConfirmWorkflowScheduleTailOptIn 保存独立回执；必须仍在时隙之前，不能靠首启摘要确认。
func (service Service) ConfirmWorkflowScheduleTailOptIn(ctx context.Context, scope TaskScope, id, expected string, expiresAt time.Time) (WorkflowScheduleTailOptInView, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return WorkflowScheduleTailOptInView{}, err
	}
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return WorkflowScheduleTailOptInView{}, err
	}
	defer lease.Release()
	preview, err := service.PreviewWorkflowScheduleTailOptIn(ctx, scope, id, expiresAt)
	if err != nil {
		return WorkflowScheduleTailOptInView{}, err
	}
	now := time.Now().UTC()
	if expected == "" || expected != preview.ProposalDigest || now.Before(preview.Terms.OriginalConfirmedAt) || !now.Before(preview.Terms.Original.Slot) {
		return WorkflowScheduleTailOptInView{}, fmt.Errorf("%w: exact pre-start tail proposal changed or slot began", workflow.ErrConflict)
	}
	body, err := json.Marshal(preview.Terms)
	if err != nil {
		return WorkflowScheduleTailOptInView{}, err
	}
	store, err := workflowsqlite.OpenScheduleContinuationStore(ctx, scheduleTailOptInDBPath(scope.StateDir, hash), false)
	if err != nil {
		return WorkflowScheduleTailOptInView{}, err
	}
	defer store.Close()
	saved, err := store.Save(ctx, id, workflowsqlite.ScheduleContinuationRecord{Body: body, Digest: expected, ConfirmedAt: now})
	if err != nil {
		return WorkflowScheduleTailOptInView{}, err
	}
	original := WorkflowScheduleConsentView{
		Terms: preview.Terms.Original, ProposalDigest: preview.Terms.OriginalDigest, ConfirmedAt: preview.Terms.OriginalConfirmedAt,
	}
	return projectScheduleTailOptIn(original, saved, now)
}

// ReadWorkflowScheduleTailOptIn 只返回已保存回执，不创建库或授权。
func (service Service) ReadWorkflowScheduleTailOptIn(ctx context.Context, scope TaskScope, id string) (WorkflowScheduleTailOptInView, error) {
	return service.readOrRevokeScheduleTailOptIn(ctx, scope, id, "")
}

// RevokeWorkflowScheduleTailOptIn 按精确摘要永久撤销回执，不撤销首启回执。
func (service Service) RevokeWorkflowScheduleTailOptIn(ctx context.Context, scope TaskScope, id, expected string) (WorkflowScheduleTailOptInView, error) {
	if expected == "" {
		return WorkflowScheduleTailOptInView{}, workflow.ErrConflict
	}
	return service.readOrRevokeScheduleTailOptIn(ctx, scope, id, expected)
}

// readOrRevokeScheduleTailOptIn 先以只读库和规范摘要复核；撤销时与未来执行绑定共用工作区锁。
func (service Service) readOrRevokeScheduleTailOptIn(ctx context.Context, scope TaskScope, id, revoke string) (WorkflowScheduleTailOptInView, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return WorkflowScheduleTailOptInView{}, err
	}
	if revoke != "" {
		lease, lockErr := acquireWorkspaceLock(scope.StateDir, hash)
		if lockErr != nil {
			return WorkflowScheduleTailOptInView{}, lockErr
		}
		defer lease.Release()
	}
	original, err := service.ReadWorkflowScheduleAuthorization(ctx, scope, id)
	if err != nil {
		return WorkflowScheduleTailOptInView{}, err
	}
	path := scheduleTailOptInDBPath(scope.StateDir, hash)
	store, err := workflowsqlite.OpenScheduleContinuationStore(ctx, path, true)
	if errors.Is(err, os.ErrNotExist) {
		return WorkflowScheduleTailOptInView{}, ErrWorkflowNotFound
	}
	if err != nil {
		return WorkflowScheduleTailOptInView{}, err
	}
	record, err := store.Read(ctx, id)
	_ = store.Close()
	if errors.Is(err, sql.ErrNoRows) {
		return WorkflowScheduleTailOptInView{}, ErrWorkflowNotFound
	}
	if err != nil {
		return WorkflowScheduleTailOptInView{}, err
	}
	view, err := projectScheduleTailOptIn(original, record, time.Now())
	if err != nil || revoke == "" {
		return view, err
	}
	if view.ProposalDigest != revoke {
		return WorkflowScheduleTailOptInView{}, workflow.ErrConflict
	}
	store, err = workflowsqlite.OpenScheduleContinuationStore(ctx, path, false)
	if err != nil {
		return WorkflowScheduleTailOptInView{}, err
	}
	defer store.Close()
	now := time.Now().UTC()
	record, err = store.Revoke(ctx, id, revoke, now)
	if err != nil {
		return WorkflowScheduleTailOptInView{}, err
	}
	return projectScheduleTailOptIn(original, record, now)
}

// projectScheduleTailOptIn 绑定原确认和持久字节，拒绝换登记、时隙或确认来源。
func projectScheduleTailOptIn(original WorkflowScheduleConsentView, record workflowsqlite.ScheduleContinuationRecord, now time.Time) (WorkflowScheduleTailOptInView, error) {
	var terms WorkflowScheduleTailOptInTerms
	if err := json.Unmarshal(record.Body, &terms); err != nil {
		return WorkflowScheduleTailOptInView{}, ErrStateCorrupt
	}
	expected, err := buildScheduleTailOptIn(original, terms.ExpiresAt, record.ConfirmedAt)
	if err != nil || expected.ProposalDigest != record.Digest {
		return WorkflowScheduleTailOptInView{}, ErrStateCorrupt
	}
	body, err := json.Marshal(expected.Terms)
	if err != nil || !bytes.Equal(body, record.Body) {
		return WorkflowScheduleTailOptInView{}, ErrStateCorrupt
	}
	expected.State, expected.ConfirmedAt, expected.RevokedAt = "confirmed", &record.ConfirmedAt, record.RevokedAt
	switch {
	case record.RevokedAt != nil:
		expected.State = "revoked"
	case original.RevokedAt != nil:
		expected.State = "original_revoked"
	case now.Before(record.ConfirmedAt):
		expected.State = "clock_before_confirmation"
	case !now.Before(terms.ExpiresAt):
		expected.State = "expired"
	}
	return expected, nil
}

// scheduleTailOptInDBPath 使用专用文件；回执键是排期登记而非事后工作流实例。
func scheduleTailOptInDBPath(stateDir, hash string) string {
	return filepath.Join(filepath.Dir(scheduleRegistrationDBPath(stateDir, hash)), "schedule-tail-opt-ins.db")
}
