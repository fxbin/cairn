// [INPUT]: 私有前台合成周期标识。
// [OUTPUT]: 有真实回执的跳过或排练结果；证据不全保留未知。
// [POS]: 只读投影，不启动、不恢复、不授予权限。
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
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
)

// isolatedSeriesSlotReceipt 绑定排程、时隙及一次确认后的固定启动身份，不是运行成功证明。
type isolatedSeriesSlotReceipt struct {
	ScheduleDigest string `json:"schedule_digest"`
	ClaimKey       string `json:"claim_key"`
	Skipped        bool   `json:"skipped,omitempty"`
	LaunchID       string `json:"launch_id,omitempty"`
	ApprovalDigest string `json:"approval_digest,omitempty"`
}

// IsolatedSeriesStatus 是只读批次结果，槽顺序由原冻结排程决定。
type IsolatedSeriesStatus struct {
	SeriesID string                     `json:"series_id"`
	Slots    []IsolatedSeriesStatusSlot `json:"slots"`
}

// IsolatedSeriesStatusSlot 保留已知启动身份及当前持久链，未知不会被当作成功或跳过。
type IsolatedSeriesStatusSlot struct {
	Slot      IsolatedRehearsalWindow  `json:"slot"`
	State     string                   `json:"state"`
	LaunchID  string                   `json:"launch_id,omitempty"`
	Rehearsal *IsolatedRehearsalStatus `json:"rehearsal,omitempty"`
}

// isolatedSeriesSlotKey 把槽回执放入与旧周期登记不重叠的键空间。
func isolatedSeriesSlotKey(slot workflow.RecurringScheduleSlot) string {
	return "isolated-series-slot:" + slot.ClaimKey
}

// saveIsolatedSeriesSlot 记录实际错过或已输入原摘要的身份，一次性插入且不更改原排程。
func saveIsolatedSeriesSlot(ctx context.Context, store *workflowsqlite.ScheduleContinuationStore, digest string,
	slot workflow.RecurringScheduleSlot, at time.Time, permit *IsolatedRehearsalApproval) error {
	r := isolatedSeriesSlotReceipt{ScheduleDigest: digest, ClaimKey: slot.ClaimKey, Skipped: permit == nil}
	if permit != nil {
		r.LaunchID, r.ApprovalDigest = permit.LaunchID, permit.Digest
	}
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return store.InsertOnce(ctx, isolatedSeriesSlotKey(slot), workflowsqlite.ScheduleContinuationRecord{Body: body, Digest: isolatedSeriesDigest(body), ConfirmedAt: at})
}

// decodeIsolatedSeriesRecord 拒绝撤销、摘要不符、未知字段或非规范字节。
func decodeIsolatedSeriesRecord[T any](r workflowsqlite.ScheduleContinuationRecord, value *T) error {
	if r.RevokedAt != nil || r.Digest != isolatedSeriesDigest(r.Body) {
		return workflowsqlite.ErrPersistedContent
	}
	if err := json.Unmarshal(r.Body, value); err != nil {
		return workflowsqlite.ErrPersistedContent
	}
	body, err := json.Marshal(value)
	if err != nil || !bytes.Equal(body, r.Body) {
		return workflowsqlite.ErrPersistedContent
	}
	return nil
}

// ReadIsolatedRehearsalSeries 只查确切登记和有界槽键，缺记录不扫描或推断。
func ReadIsolatedRehearsalSeries(ctx context.Context, id string) (out IsolatedSeriesStatus, err error) {
	parent, err := retainedIsolatedRehearsalParent()
	if err != nil {
		return out, err
	}
	store, err := openIsolatedRehearsalSeriesStore(ctx, parent, true)
	if err != nil {
		return out, err
	}
	defer func() { err = errors.Join(err, store.Close()) }()
	record, err := store.Read(ctx, "isolated-series:"+id)
	if err != nil {
		return out, err
	}
	var spec workflow.RecurringScheduleSpec
	if err := decodeIsolatedSeriesRecord(record, &spec); err != nil {
		return out, err
	}
	expected := isolatedRehearsalSeriesSpec(parent, IsolatedRehearsalSeriesOptions{ID: id, FirstAt: spec.FirstAt,
		Interval: spec.Interval, Window: spec.Window, Count: spec.Count})
	if spec != expected || spec.Count < 2 || spec.Count > 3 || !record.ConfirmedAt.Before(spec.FirstAt) {
		return out, workflowsqlite.ErrPersistedContent
	}
	slots, err := spec.Slots()
	if err != nil {
		return out, err
	}
	out = IsolatedSeriesStatus{SeriesID: id, Slots: make([]IsolatedSeriesStatusSlot, 0, len(slots))}
	seen := make(map[string]bool)
	for _, slot := range slots {
		item, err := readIsolatedSeriesSlot(ctx, store, record.Digest, slot)
		if err != nil {
			return IsolatedSeriesStatus{}, fmt.Errorf("isolated rehearsal slot %d: %w", slot.Index, err)
		}
		if item.LaunchID != "" {
			if seen[item.LaunchID] {
				return IsolatedSeriesStatus{}, workflowsqlite.ErrPersistedContent
			}
			seen[item.LaunchID] = true
		}
		out.Slots = append(out.Slots, item)
	}
	return out, nil
}

// readIsolatedSeriesSlot 仅凭明确回执报告跳过，成功则复用单次读链并确认同一许可。
func readIsolatedSeriesSlot(ctx context.Context, store *workflowsqlite.ScheduleContinuationStore,
	digest string, slot workflow.RecurringScheduleSlot) (IsolatedSeriesStatusSlot, error) {
	out := IsolatedSeriesStatusSlot{Slot: IsolatedRehearsalWindow(slot), State: "unknown"}
	record, err := store.Read(ctx, isolatedSeriesSlotKey(slot))
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	var entry isolatedSeriesSlotReceipt
	if err := decodeIsolatedSeriesRecord(record, &entry); err != nil {
		return out, err
	}
	if entry.ClaimKey != slot.ClaimKey || entry.ScheduleDigest != digest || record.ConfirmedAt.Before(slot.At) {
		return out, workflowsqlite.ErrPersistedContent
	}
	if entry.Skipped {
		if entry.LaunchID != "" || entry.ApprovalDigest != "" {
			return out, workflowsqlite.ErrPersistedContent
		}
		out.State = "skipped"
		return out, nil
	}
	if len(entry.LaunchID) != 32 || strings.Trim(entry.LaunchID, "0123456789abcdef") != "" ||
		len(entry.ApprovalDigest) != 71 || !strings.HasPrefix(entry.ApprovalDigest, "sha256:") ||
		strings.Trim(entry.ApprovalDigest[7:], "0123456789abcdef") != "" || !record.ConfirmedAt.Before(slot.ExpiresAt) {
		return out, workflowsqlite.ErrPersistedContent
	}
	out.LaunchID = entry.LaunchID
	scope, receipt, err := loadIsolatedRehearsal(entry.LaunchID)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if receipt.Permit.Digest != entry.ApprovalDigest {
		return out, workflowsqlite.ErrPersistedContent
	}
	status, err := readIsolatedRehearsal(ctx, scope, receipt)
	if err != nil {
		return out, err
	}
	out.State, out.Rehearsal = "recorded", &status
	return out, nil
}
