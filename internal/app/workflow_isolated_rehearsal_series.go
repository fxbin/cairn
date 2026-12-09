// [INPUT]: 显式的本机合成排练时刻和每个时隙各自确认的摘要。
// [OUTPUT]: 有界前台时隙中的独立合成排练；每次停在人工验收门。
// [POS]: 复用既有时隙合同、一次性登记与离线排练，不改变真实调度。
// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
)

// IsolatedRehearsalSeriesOptions 只选择前台周期，不接受路径或执行配置。
type IsolatedRehearsalSeriesOptions struct {
	ID       string
	FirstAt  time.Time
	Interval time.Duration
	Window   time.Duration
	Count    int
}

// IsolatedRehearsalWindow 是前台时隙的输出边界，不授予启动权限。
type IsolatedRehearsalWindow struct {
	Index     int       `json:"index"`
	At        time.Time `json:"at"`
	ExpiresAt time.Time `json:"expires_at"`
	ClaimKey  string    `json:"claim_key"`
}

// IsolatedRehearsalSeriesSlot 记录实际的窗口、跳过或独立排练结果。
type IsolatedRehearsalSeriesSlot struct {
	SeriesID  string                     `json:"series_id"`
	Slot      IsolatedRehearsalWindow    `json:"slot"`
	Rehearsal *IsolatedWorkflowRehearsal `json:"rehearsal,omitempty"`
	Skipped   bool                       `json:"skipped,omitempty"`
}

// RunIsolatedRehearsalSeries 在一个前台调用中等待明确时间，登记后同 ID 不会重跑。
func RunIsolatedRehearsalSeries(ctx context.Context, opts IsolatedRehearsalSeriesOptions,
	confirm func(context.Context, IsolatedRehearsalWindow, IsolatedRehearsalApproval) (string, error),
	observe func(IsolatedRehearsalSeriesSlot) error) (err error) {
	if confirm == nil || observe == nil || opts.Count < 2 || opts.Count > 3 {
		return errors.New("isolated rehearsal needs two or three explicit foreground slots and separate confirmations")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	parent, err := retainedIsolatedRehearsalParent()
	if err != nil {
		return err
	}
	spec := isolatedRehearsalSeriesSpec(parent, opts)
	slots, err := spec.Slots()
	if err != nil {
		return err
	}
	if now := time.Now().UTC(); !now.Before(slots[0].At) || slots[len(slots)-1].ExpiresAt.After(now.Add(recurringConsentHorizon)) {
		return errors.New("isolated rehearsal slots must be in the next 24 hours")
	}
	store, err := openIsolatedRehearsalSeriesStore(ctx, parent, false)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, store.Close()) }()
	digest, err := reserveIsolatedRehearsalSeries(ctx, store, spec)
	if err != nil {
		return err
	}
	for _, slot := range slots {
		if err := ctx.Err(); err != nil {
			return err
		}
		item := IsolatedRehearsalSeriesSlot{SeriesID: opts.ID, Slot: IsolatedRehearsalWindow(slot)}
		// 已错过开始的窗口不补跑；唤醒后再次核对仍在冻结窗口内。
		now := time.Now().UTC()
		if !now.Before(slot.At) {
			item.Skipped = true
		} else {
			if err := waitScheduleUntil(ctx, slot.At); err != nil {
				return err
			}
			now = time.Now().UTC()
			if now.Before(slot.At) {
				return errors.New("clock moved before the isolated rehearsal slot")
			}
			item.Skipped = !now.Before(slot.ExpiresAt)
		}
		if item.Skipped {
			if err := saveIsolatedSeriesSlot(ctx, store, digest, slot, now, nil); err != nil {
				return err
			}
		} else {
			out, err := runIsolatedRehearsalSeriesSlot(ctx, slot, func(ctx context.Context, window IsolatedRehearsalWindow, p IsolatedRehearsalApproval) (string, error) {
				answer, err := confirm(ctx, window, p)
				if err != nil || answer != p.Digest {
					return answer, err
				}
				at := time.Now().UTC()
				if at.Before(slot.At) || !at.Before(slot.ExpiresAt) {
					return "", context.DeadlineExceeded
				}
				if err := saveIsolatedSeriesSlot(ctx, store, digest, slot, at, &p); err != nil {
					return "", err
				}
				return answer, nil
			})
			if err != nil {
				return fmt.Errorf("isolated rehearsal slot %d: %w", slot.Index, err)
			}
			item.Rehearsal = &out
		}
		if err := observe(item); err != nil {
			return err
		}
	}
	return nil
}

// runIsolatedRehearsalSeriesSlot 为时隙保留原有单次摘要和最终人工门。
func runIsolatedRehearsalSeriesSlot(ctx context.Context, slot workflow.RecurringScheduleSlot,
	confirm func(context.Context, IsolatedRehearsalWindow, IsolatedRehearsalApproval) (string, error)) (IsolatedWorkflowRehearsal, error) {
	slotCtx, cancel := context.WithDeadline(ctx, slot.ExpiresAt)
	defer cancel()
	return RetainIsolatedWorkflowRehearsal(slotCtx, func(ctx context.Context, p IsolatedRehearsalApproval) (string, error) {
		value, err := confirm(ctx, IsolatedRehearsalWindow(slot), p)
		if err != nil {
			return "", err
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		now := time.Now().UTC()
		if now.Before(slot.At) || !now.Before(slot.ExpiresAt) {
			return "", context.DeadlineExceeded
		}
		return value, nil
	})
}

// isolatedRehearsalSeriesSpec 重建只有固定合成范围的周期锚点。
func isolatedRehearsalSeriesSpec(parent string, opts IsolatedRehearsalSeriesOptions) workflow.RecurringScheduleSpec {
	return workflow.RecurringScheduleSpec{ID: opts.ID, Revision: isolatedRehearsalRevision,
		WorkspaceHash:     isolatedSeriesDigest([]byte(parent)),
		RecipeDigest:      isolatedSeriesDigest([]byte("cairn-isolated-rehearsal-v1")),
		ConfigFingerprint: isolatedRehearsalConfig().Fingerprint(), FirstAt: opts.FirstAt.UTC(), Interval: opts.Interval, Window: opts.Window, Count: opts.Count}
}

// isolatedSeriesDigest 计算排程和槽回执规范字节的完整性摘要。
func isolatedSeriesDigest(data []byte) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256(data))
}

// openIsolatedRehearsalSeriesStore 只访问既有私有周期库，冷读不创建目录或表。
func openIsolatedRehearsalSeriesStore(ctx context.Context, parent string, readOnly bool) (*workflowsqlite.ScheduleContinuationStore, error) {
	if !readOnly {
		if err := os.MkdirAll(parent, 0700); err != nil {
			return nil, err
		}
	}
	if err := checkIsolatedRehearsalDir(parent, true); err != nil {
		return nil, err
	}
	return workflowsqlite.OpenScheduleContinuationStore(ctx, filepath.Join(parent, "offline-series.db"), readOnly)
}

// reserveIsolatedRehearsalSeries 保存一次性前台登记；数据库不存工具权限或真实项目信息。
func reserveIsolatedRehearsalSeries(ctx context.Context, store *workflowsqlite.ScheduleContinuationStore, spec workflow.RecurringScheduleSpec) (string, error) {
	body, err := json.Marshal(spec)
	if err != nil {
		return "", err
	}
	now := time.Now().UTC()
	if !now.Before(spec.FirstAt) {
		return "", errors.New("first rehearsal slot expired before reservation")
	}
	digest := isolatedSeriesDigest(body)
	return digest, store.InsertOnce(ctx, "isolated-series:"+spec.ID, workflowsqlite.ScheduleContinuationRecord{Body: body, Digest: digest, ConfirmedAt: now})
}
