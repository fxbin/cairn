// [INPUT]: 选定工作区及已明确启动的周期 ID。
// [OUTPUT]: 冷读确认的时间范围、领取与真实回执，不推测缺失状态。
// [POS]: 只读独立周期库，不领取、不恢复执行、不改变人工门。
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
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
)

// BuilderDataSeriesSlotStatus 区分明确未领取、领取待核对和已验证回执。
type BuilderDataSeriesSlotStatus struct {
	Slot          workflow.RecurringScheduleSlot `json:"slot"`
	State         string                         `json:"state"`
	ClaimedAt     *time.Time                     `json:"claimed_at,omitempty"`
	ReceiptDigest string                         `json:"receipt_digest,omitempty"`
}

// BuilderDataSeriesStatus 仅投影真实持久证据；旧记录不虚构已丢失时间。
type BuilderDataSeriesStatus struct {
	ID         string                        `json:"series_id"`
	Digest     string                        `json:"digest"`
	State      string                        `json:"state"`
	ObservedAt time.Time                     `json:"observed_at"`
	Slots      []BuilderDataSeriesSlotStatus `json:"slots,omitempty"`
}

// ReadBuilderDataSeries 冷读明确启动的系列，逐个核对原始时隙与同计划真实结果；不会重跑。
func (service Service) ReadBuilderDataSeries(ctx context.Context, input WorkflowScope, id string) (BuilderDataSeriesStatus, error) {
	if !workflow.DefinitionID(id).Valid() {
		return BuilderDataSeriesStatus{}, workflow.ErrConflict
	}
	scope, hash, err := input.resolve()
	if err != nil {
		return BuilderDataSeriesStatus{}, err
	}
	store, err := openBuilderDataSeriesStore(ctx, scope, hash, true)
	if errors.Is(err, os.ErrNotExist) {
		return BuilderDataSeriesStatus{}, ErrWorkflowNotFound
	}
	if err != nil {
		return BuilderDataSeriesStatus{}, err
	}
	defer store.Close()
	record, err := store.Read(ctx, "series:"+id)
	if errors.Is(err, sql.ErrNoRows) {
		return BuilderDataSeriesStatus{}, ErrWorkflowNotFound
	}
	if err != nil {
		return BuilderDataSeriesStatus{}, err
	}
	if record.RevokedAt != nil || !validBuilderReceiptDigest(record.Digest) {
		return BuilderDataSeriesStatus{}, ErrStateCorrupt
	}
	view := BuilderDataSeriesStatus{ID: id, Digest: record.Digest, State: "recorded", ObservedAt: time.Now().UTC()}
	if string(record.Body) == record.Digest {
		view.State = "legacy_range_unavailable"
		return view, nil
	}
	var spec workflow.RecurringScheduleSpec
	if json.Unmarshal(record.Body, &spec) != nil || spec.ID != id || spec.WorkspaceHash != hash {
		return BuilderDataSeriesStatus{}, ErrStateCorrupt
	}
	digest, raw, err := builderDataSeriesDigest(spec)
	if err != nil || digest != record.Digest || !bytes.Equal(raw, record.Body) {
		return BuilderDataSeriesStatus{}, ErrStateCorrupt
	}
	slots, err := spec.Slots()
	if err != nil {
		return BuilderDataSeriesStatus{}, ErrStateCorrupt
	}
	for _, slot := range slots {
		row, err := service.readBuilderDataSlot(ctx, scope, store, spec, slot, digest, record.ConfirmedAt, view.ObservedAt)
		if err != nil {
			return BuilderDataSeriesStatus{}, err
		}
		view.Slots = append(view.Slots, row)
	}
	return view, nil
}

// readBuilderDataSlot 冷读并交叉核对本系列确认、槽位领取和运行证据，只在关联完整时展示结果。
func (service Service) readBuilderDataSlot(ctx context.Context, scope WorkflowScope, store *workflowsqlite.ScheduleContinuationStore, spec workflow.RecurringScheduleSpec,
	slot workflow.RecurringScheduleSlot, digest string, confirmedAt, now time.Time) (BuilderDataSeriesSlotStatus, error) {
	key := fmt.Sprintf("%s:%d", spec.ID, slot.Index)
	// 结果写在领取之后；先读结果，避免并发完成被误判为缺领取。
	result, b := store.Read(ctx, "outcome:"+key)
	claim, a := store.Read(ctx, "claim:"+key)
	if a != nil && !errors.Is(a, sql.ErrNoRows) {
		return BuilderDataSeriesSlotStatus{}, a
	}
	if b != nil && !errors.Is(b, sql.ErrNoRows) {
		return BuilderDataSeriesSlotStatus{}, b
	}
	view := BuilderDataSeriesSlotStatus{Slot: slot}
	if a != nil {
		if b == nil {
			return BuilderDataSeriesSlotStatus{}, ErrStateCorrupt
		}
		view.State = "unclaimed"
		if !now.Before(slot.ExpiresAt) {
			view.State = "missed"
		}
		return view, nil
	}
	if claim.RevokedAt != nil || claim.Digest != digest || string(claim.Body) != digest || claim.ConfirmedAt.Before(confirmedAt) || claim.ConfirmedAt.Before(slot.At) || !claim.ConfirmedAt.Before(slot.ExpiresAt) {
		return BuilderDataSeriesSlotStatus{}, ErrStateCorrupt
	}
	view.ClaimedAt = &claim.ConfirmedAt
	view.State = "claimed_no_receipt"
	if b != nil {
		return view, nil
	}
	if result.RevokedAt != nil || string(result.Body) != result.Digest || result.ConfirmedAt.Before(claim.ConfirmedAt) {
		return BuilderDataSeriesSlotStatus{}, ErrStateCorrupt
	}
	receipt, err := service.ReadBuilderDataReceipt(ctx, scope, result.Digest)
	if err != nil {
		return BuilderDataSeriesSlotStatus{}, errors.Join(ErrStateCorrupt, err)
	}
	if receipt.ReviewDigest != spec.RecipeDigest || receipt.StartedAt.Before(claim.ConfirmedAt) ||
		!receipt.StartedAt.Before(slot.ExpiresAt) || result.ConfirmedAt.Before(receipt.FinishedAt) {
		return BuilderDataSeriesSlotStatus{}, ErrStateCorrupt
	}
	view.State, view.ReceiptDigest = "receipt_verified", result.Digest
	return view, nil
}
