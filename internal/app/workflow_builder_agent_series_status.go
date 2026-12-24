// [INPUT]: 工作区、状态目录及一次已明确启动的有限 Agent 周期 ID。
// [OUTPUT]: 按持久化确认、退出、领取和 Workflow/Run 核对的时隙状态；领取标识不代表已启动。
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

const (
	builderAgentExitCompleted = "completed"
	builderAgentExitCancelled = "cancelled"
	builderAgentExitDeadline  = "deadline"
	builderAgentExitFailed    = "failed"
)

// builderAgentSeriesExit 绑定单次启动的摘要、受控退出原因和明确略过的时隙。
type builderAgentSeriesExit struct {
	SeriesDigest string `json:"series_digest"`
	Outcome      string `json:"outcome"`
	Skipped      []int  `json:"skipped,omitempty"`
}

// sealBuilderAgentSeriesExit 生成仅用于校验终止回执的域隔离摘要。
func sealBuilderAgentSeriesExit(exit builderAgentSeriesExit) (string, []byte, error) {
	raw, err := json.Marshal(exit)
	if err != nil {
		return "", nil, err
	}
	sum := sha256.Sum256(append([]byte("cairn-builder-agent-series-exit-v1\x00"), raw...))
	return fmt.Sprintf("sha256:%x", sum), raw, nil
}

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
	Exit        *BuilderAgentSeriesExitStatus  `json:"exit,omitempty"`
	ObservedAt  time.Time                      `json:"observed_at"`
	Slots       []BuilderAgentSeriesSlotStatus `json:"slots"`
}

// BuilderAgentSeriesExitStatus 表示记录到的前台返回，不代表所有结果获得人工验收。
type BuilderAgentSeriesExitStatus struct {
	Outcome string    `json:"outcome"`
	At      time.Time `json:"at"`
}

// BuilderAgentSeriesSlotStatus 区分已证实的时隙状态与退出后只读复查事项。
type BuilderAgentSeriesSlotStatus struct {
	Index           int        `json:"index"`
	At              time.Time  `json:"at"`
	ExpiresAt       time.Time  `json:"expires_at"`
	ClaimedAt       *time.Time `json:"claimed_at,omitempty"`
	ClaimedLaunchID string     `json:"claimed_launch_id,omitempty"`
	State           string     `json:"state"`
	WorkflowID      string     `json:"workflow_id,omitempty"`
	WorkflowPhase   string     `json:"workflow_phase,omitempty"`
	RunIDs          []string   `json:"run_ids,omitempty"`
	PostExitReview  string     `json:"post_exit_review,omitempty"`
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
	ended, skipped, err := readBuilderAgentSeriesExit(ctx, store, view, slots)
	if err != nil {
		return BuilderAgentSeriesStatus{}, err
	}
	view.Exit = ended
	for _, slot := range slots {
		row, err := service.readBuilderAgentSlot(ctx, scope, store, spec, slot, view)
		if err != nil {
			return BuilderAgentSeriesStatus{}, fmt.Errorf("agent series slot %d: %w", slot.Index, err)
		}
		if ended != nil {
			switch {
			case skipped[slot.Index]:
				if row.ClaimedAt != nil {
					return BuilderAgentSeriesStatus{}, ErrStateCorrupt
				}
				row.State = "skipped"
			case row.ClaimedAt != nil:
				if row.ClaimedAt.After(ended.At) || (ended.Outcome == builderAgentExitCompleted && row.WorkflowID == "") {
					return BuilderAgentSeriesStatus{}, ErrStateCorrupt
				}
			case ended.Outcome == builderAgentExitCompleted:
				return BuilderAgentSeriesStatus{}, ErrStateCorrupt
			default:
				row.State = "not_dispatched"
			}
			row.PostExitReview = agentSlotPostExitReview(row)
		}
		view.Slots = append(view.Slots, row)
	}
	return view, nil
}

// agentSlotPostExitReview 只解释已退出系列中尚须核对的持久事实；不产生新的执行或验收许可。
func agentSlotPostExitReview(slot BuilderAgentSeriesSlotStatus) string {
	switch {
	case slot.State == "claimed_workflow_unconfirmed":
		return "reconcile_claim_without_retry"
	case slot.WorkflowID != "" && slot.WorkflowPhase == "waiting_human":
		return "inspect_human_gate"
	case slot.WorkflowID != "" && slot.WorkflowPhase != workflow.RunStateCompleted:
		return "inspect_workflow"
	default:
		return ""
	}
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
	launchID := builderAgentSlotLaunchID(slot)
	expected := builderAgentWorkflowID(spec.WorkspaceHash, launchID)
	raw, err := json.Marshal(builderAgentSlotClaim{series.Digest, expected, slot})
	if err != nil || claim.RevokedAt != nil || claim.Digest != fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) ||
		!bytes.Equal(claim.Body, raw) || claim.ConfirmedAt.Before(series.ConfirmedAt) ||
		claim.ConfirmedAt.Before(slot.At) || !claim.ConfirmedAt.Before(slot.ExpiresAt) {
		return view, ErrStateCorrupt
	}
	view.ClaimedAt = &claim.ConfirmedAt
	view.ClaimedLaunchID = launchID
	view.State = "claimed_workflow_unconfirmed"
	wf, err := service.WorkflowStatus(ctx, scope.Workspace, scope.StateDir, scope.Config, expected)
	if errors.Is(err, ErrWorkflowNotFound) {
		return view, nil
	}
	if err != nil {
		return view, err
	}
	// 历史周期需要领取回执证明归属；新周期还必须由周期入口标记，不能把手动实例当作已派发。
	if wf.WorkflowID != string(expected) || wf.WorkspaceHash != spec.WorkspaceHash ||
		(wf.Authorization != builderAgentSeriesAuthorization && wf.Authorization != builderAgentLegacyAuthorization) ||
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

// readBuilderAgentSeriesExit 区分没有记录到退出与受控退出，并核对其时序及摘要。
func readBuilderAgentSeriesExit(ctx context.Context, store *workflowsqlite.ScheduleContinuationStore, series BuilderAgentSeriesStatus, slots []workflow.RecurringScheduleSlot) (*BuilderAgentSeriesExitStatus, map[int]bool, error) {
	rec, err := store.Read(ctx, "agent-series-exit:"+series.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var exit builderAgentSeriesExit
	if rec.RevokedAt != nil || rec.ConfirmedAt.Before(series.ConfirmedAt) || json.Unmarshal(rec.Body, &exit) != nil || exit.SeriesDigest != series.Digest {
		return nil, nil, ErrStateCorrupt
	}
	switch exit.Outcome {
	case builderAgentExitCompleted, builderAgentExitCancelled, builderAgentExitDeadline, builderAgentExitFailed:
	default:
		return nil, nil, ErrStateCorrupt
	}
	digest, raw, err := sealBuilderAgentSeriesExit(exit)
	if err != nil || digest != rec.Digest || !bytes.Equal(raw, rec.Body) {
		return nil, nil, ErrStateCorrupt
	}
	skipped := make(map[int]bool, len(exit.Skipped))
	last := 0
	for _, index := range exit.Skipped {
		if index <= last || index > len(slots) || rec.ConfirmedAt.Before(slots[index-1].At) {
			return nil, nil, ErrStateCorrupt
		}
		skipped[index], last = true, index
	}
	return &BuilderAgentSeriesExitStatus{Outcome: exit.Outcome, At: rec.ConfirmedAt}, skipped, nil
}
