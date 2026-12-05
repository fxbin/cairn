// [INPUT]: 工作区、状态目录及一次已明确启动的有限 Agent 周期 ID。
// [OUTPUT]: 按持久化确认、领取和 Workflow/Run 核对的时隙状态。
// [POS]: 只读冷查，不读 Provider 配置、不派发、不推测前台进程或验收结果。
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
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
)

type builderAgentSlotClaim struct {
	SeriesDigest string                         `json:"series_digest"`
	WorkflowID   workflow.ID                    `json:"workflow_id"`
	Slot         workflow.RecurringScheduleSlot `json:"slot"`
}

func builderAgentSlotLaunchID(slot workflow.RecurringScheduleSlot) string {
	key := sha256.Sum256([]byte(slot.ClaimKey))
	return fmt.Sprintf("agent-slot-%x", key[:16])
}

// BuilderAgentSeriesStatus is a durable snapshot, not a process liveness report.
type BuilderAgentSeriesStatus struct {
	ID          string                         `json:"series_id"`
	Digest      string                         `json:"digest"`
	ConfirmedAt time.Time                      `json:"confirmed_at"`
	ObservedAt  time.Time                      `json:"observed_at"`
	Slots       []BuilderAgentSeriesSlotStatus `json:"slots"`
}

type BuilderAgentSeriesSlotStatus struct {
	Index         int        `json:"index"`
	At            time.Time  `json:"at"`
	ExpiresAt     time.Time  `json:"expires_at"`
	ClaimedAt     *time.Time `json:"claimed_at,omitempty"`
	State         string     `json:"state"`
	WorkflowID    string     `json:"workflow_id,omitempty"`
	WorkflowPhase string     `json:"workflow_phase,omitempty"`
	RunIDs        []string   `json:"run_ids,omitempty"`
}

// ReadBuilderAgentSeries projects only persisted records and proven Run identities.
func (service Service) ReadBuilderAgentSeries(ctx context.Context, input WorkflowScope, id string) (BuilderAgentSeriesStatus, error) {
	if !workflow.DefinitionID(id).Valid() {
		return BuilderAgentSeriesStatus{}, workflow.ErrConflict
	}
	scope, hash, err := input.resolve()
	if err != nil {
		return BuilderAgentSeriesStatus{}, err
	}
	store, err := openBuilderDataSeriesStore(ctx, scope, hash, true)
	if errors.Is(err, os.ErrNotExist) {
		return BuilderAgentSeriesStatus{}, ErrWorkflowNotFound
	}
	if err != nil {
		return BuilderAgentSeriesStatus{}, err
	}
	defer store.Close()
	rec, err := store.Read(ctx, "agent-series:"+id)
	if errors.Is(err, sql.ErrNoRows) {
		return BuilderAgentSeriesStatus{}, ErrWorkflowNotFound
	}
	if err != nil {
		return BuilderAgentSeriesStatus{}, err
	}
	var spec workflow.RecurringScheduleSpec
	if rec.RevokedAt != nil || rec.ConfirmedAt.IsZero() || json.Unmarshal(rec.Body, &spec) != nil ||
		spec.ID != id || spec.Revision != 1 || spec.WorkspaceHash != hash {
		return BuilderAgentSeriesStatus{}, ErrStateCorrupt
	}
	digest, raw, err := builderAgentSeriesSeal(spec)
	if err != nil || digest != rec.Digest || !bytes.Equal(raw, rec.Body) {
		return BuilderAgentSeriesStatus{}, ErrStateCorrupt
	}
	slots, err := spec.Slots()
	if err != nil || slots[len(slots)-1].ExpiresAt.After(rec.ConfirmedAt.Add(recurringConsentHorizon)) {
		return BuilderAgentSeriesStatus{}, ErrStateCorrupt
	}
	view := BuilderAgentSeriesStatus{ID: id, Digest: digest, ConfirmedAt: rec.ConfirmedAt, ObservedAt: time.Now().UTC(), Slots: make([]BuilderAgentSeriesSlotStatus, 0, len(slots))}
	for _, slot := range slots {
		row, err := service.readBuilderAgentSlot(ctx, scope, store, spec, slot, view)
		if err != nil {
			return BuilderAgentSeriesStatus{}, fmt.Errorf("agent series slot %d: %w", slot.Index, err)
		}
		view.Slots = append(view.Slots, row)
	}
	return view, nil
}

func (service Service) readBuilderAgentSlot(ctx context.Context, scope WorkflowScope, store *workflowsqlite.ScheduleContinuationStore, spec workflow.RecurringScheduleSpec, slot workflow.RecurringScheduleSlot, series BuilderAgentSeriesStatus) (BuilderAgentSeriesSlotStatus, error) {
	view := BuilderAgentSeriesSlotStatus{Index: slot.Index, At: slot.At, ExpiresAt: slot.ExpiresAt, State: "unclaimed"}
	claim, err := store.Read(ctx, "agent-claim:"+slot.ClaimKey)
	if errors.Is(err, sql.ErrNoRows) {
		if !series.ObservedAt.Before(slot.ExpiresAt) {
			view.State = "expired_unclaimed"
		}
		return view, nil
	}
	if err != nil {
		return view, err
	}
	expected := builderAgentWorkflowID(spec.WorkspaceHash, builderAgentSlotLaunchID(slot))
	raw, err := json.Marshal(builderAgentSlotClaim{series.Digest, expected, slot})
	if err != nil || claim.RevokedAt != nil || claim.Digest != fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) ||
		!bytes.Equal(claim.Body, raw) || claim.ConfirmedAt.Before(series.ConfirmedAt) ||
		claim.ConfirmedAt.Before(slot.At) || !claim.ConfirmedAt.Before(slot.ExpiresAt) {
		return view, ErrStateCorrupt
	}
	view.ClaimedAt = &claim.ConfirmedAt
	view.State = "claimed_workflow_unconfirmed"
	wf, err := service.WorkflowStatus(ctx, scope.Workspace, scope.StateDir, scope.Config, expected)
	if errors.Is(err, ErrWorkflowNotFound) {
		return view, nil
	}
	if err != nil {
		return view, err
	}
	if wf.WorkflowID != string(expected) || wf.WorkspaceHash != spec.WorkspaceHash || wf.Authorization != builderAgentAuthorization ||
		wf.ConfigFingerprint != spec.ConfigFingerprint || wf.CreatedAt.Before(claim.ConfirmedAt) {
		return view, ErrStateCorrupt
	}
	view.State, view.WorkflowID, view.WorkflowPhase = "workflow_verified", wf.WorkflowID, wf.Phase
	for _, step := range wf.Steps {
		if step.RunID != "" && step.RunPhase != "" && step.RunPhase != "binding_unconfirmed" {
			view.RunIDs = append(view.RunIDs, string(step.RunID))
		}
	}
	return view, nil
}
