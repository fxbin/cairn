// [INPUT]: 明确草案、显式数据计划和有限前台周期。
// [OUTPUT]: 精确审核范围，或每个实际从新时隙运行所得的本地回执。
// [POS]: 操作者启动的单实例前台循环；不保存素材、不安装、不补跑、不接外部调用。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
)

// BuilderDataSeriesOptions 是独立于 Task 计划的有界定时输入。
type BuilderDataSeriesOptions struct {
	ID       string
	Data     BuilderDataOptions
	FirstAt  time.Time
	Interval time.Duration
	Window   time.Duration
	Count    int
}

// BuilderDataSeriesPreview 只展示真实时窗和精确数据审阅范围。
type BuilderDataSeriesPreview struct {
	Schedule workflow.RecurringScheduleSpec   `json:"schedule"`
	Slots    []workflow.RecurringScheduleSlot `json:"slots"`
	Review   BuilderDataReview                `json:"review"`
	Digest   string                           `json:"digest"`
}

// BuilderDataSeriesItem 连接实际时隙领取及它产生的最小运行证据。
type BuilderDataSeriesItem struct {
	Index         int       `json:"index"`
	StartedAt     time.Time `json:"started_at"`
	ReceiptDigest string    `json:"receipt_digest"`
}

// BuilderDataSeriesResult 只记录本次进程已完成的槽；不假装补跑或发放授权。
type BuilderDataSeriesResult struct {
	Digest  string                  `json:"digest"`
	Items   []BuilderDataSeriesItem `json:"items"`
	Skipped []int                   `json:"skipped,omitempty"`
}

// PreviewBuilderDataSeries 纯计算未来时隙；不持久保存素材、授权或领取。
func (service Service) PreviewBuilderDataSeries(ctx context.Context, scope WorkflowScope, options BuilderDataSeriesOptions) (BuilderDataSeriesPreview, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return BuilderDataSeriesPreview{}, err
	}
	review, err := service.PreviewBuilderData(ctx, scope, options.Data)
	if err != nil {
		return BuilderDataSeriesPreview{}, err
	}
	spec := workflow.RecurringScheduleSpec{ID: options.ID, Revision: 1, WorkspaceHash: hash, RecipeDigest: review.Digest,
		ConfigFingerprint: scope.Config.Fingerprint(), FirstAt: options.FirstAt.UTC(), Interval: options.Interval, Window: options.Window, Count: options.Count}
	slots, err := spec.Slots()
	if err != nil {
		return BuilderDataSeriesPreview{}, err
	}
	now := time.Now()
	if !now.Before(slots[0].At) || slots[len(slots)-1].ExpiresAt.After(now.Add(recurringConsentHorizon)) {
		return BuilderDataSeriesPreview{}, fmt.Errorf("%w: data series slots must be future and within 24 hours", workflow.ErrConflict)
	}
	body, err := json.Marshal(spec)
	if err != nil {
		return BuilderDataSeriesPreview{}, err
	}
	digest := sha256.Sum256(append([]byte("cairn-builder-data-foreground-v1\x00"), body...))
	return BuilderDataSeriesPreview{Schedule: spec, Slots: slots, Review: review, Digest: fmt.Sprintf("sha256:%x", digest)}, nil
}

// RunBuilderDataSeries 明确确认独立摘要后才等待。一个工作区周期 ID 一次使用，跳过已错过的槽位。
func (service Service) RunBuilderDataSeries(ctx context.Context, loadScope func() (WorkflowScope, error), options BuilderDataSeriesOptions, expected string) (BuilderDataSeriesResult, error) {
	if loadScope == nil || expected == "" {
		return BuilderDataSeriesResult{}, workflow.ErrConflict
	}
	options.Data.Bindings = append([]byte(nil), options.Data.Bindings...)
	scope, err := loadScope()
	if err != nil {
		return BuilderDataSeriesResult{}, err
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return BuilderDataSeriesResult{}, err
	}
	preview, err := service.PreviewBuilderDataSeries(ctx, scope, options)
	if err != nil {
		return BuilderDataSeriesResult{}, err
	}
	if preview.Digest != expected {
		return BuilderDataSeriesResult{}, fmt.Errorf("%w: exact data series digest required", workflow.ErrConflict)
	}
	sum := sha256.Sum256([]byte("cairn-data-series-id-v1\x00" + options.ID))
	lock, err := lockWorkflowInstance(scope.StateDir, hash, workflow.ID(fmt.Sprintf("wf_data_series_%x", sum)))
	if err != nil {
		return BuilderDataSeriesResult{}, err
	}
	defer lock.Release()
	if err := insertBuilderDataSeriesRecord(ctx, scope, hash, "series:"+options.ID, expected, time.Now().UTC()); err != nil {
		return BuilderDataSeriesResult{}, err
	}
	result := BuilderDataSeriesResult{Digest: expected, Items: []BuilderDataSeriesItem{}}
	for _, slot := range preview.Slots {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if !time.Now().Before(slot.At) {
			result.Skipped = append(result.Skipped, slot.Index)
			continue
		}
		if err := waitScheduleWake(ctx, time.Until(slot.At)); err != nil {
			return result, err
		}
		current, err := loadScope()
		if err != nil {
			return result, err
		}
		current, currentHash, err := current.resolve()
		if err != nil {
			return result, err
		}
		if currentHash != hash || current.StateDir != scope.StateDir || current.Config.Fingerprint() != preview.Schedule.ConfigFingerprint {
			return result, ErrConfigDrift
		}
		review, err := service.PreviewBuilderData(ctx, current, options.Data)
		if err != nil {
			return result, err
		}
		if review.Digest != preview.Review.Digest {
			return result, workflow.ErrConflict
		}
		start := time.Now().UTC()
		if start.Before(slot.At) || !start.Before(slot.ExpiresAt) {
			result.Skipped = append(result.Skipped, slot.Index)
			continue
		}
		// 先持久领号，再运行。若中断或后续写失败，绝不重新领取执行。
		if err := insertBuilderDataSeriesRecord(ctx, current, hash, "claim:"+options.ID+":"+fmt.Sprint(slot.Index), expected, start); err != nil {
			return result, err
		}
		if !time.Now().Before(slot.ExpiresAt) {
			return result, fmt.Errorf("%w: data slot expired after claim", workflow.ErrConflict)
		}
		slotCtx, cancel := context.WithDeadline(ctx, slot.ExpiresAt)
		view, err := service.RecordBuilderDataExecution(slotCtx, current, options.Data, review.Digest)
		cancel()
		if err != nil {
			return result, err
		}
		item := BuilderDataSeriesItem{Index: slot.Index, StartedAt: start, ReceiptDigest: view.ReceiptDigest}
		if err := insertBuilderDataSeriesRecord(ctx, current, hash, "outcome:"+options.ID+":"+fmt.Sprint(slot.Index), item.ReceiptDigest, time.Now().UTC()); err != nil {
			return result, err
		}
		result.Items = append(result.Items, item)
	}
	return result, nil
}

// insertBuilderDataSeriesRecord 将槽位的领取和结果指针分开落到独立库，不覆盖历史记录。
func insertBuilderDataSeriesRecord(ctx context.Context, scope WorkflowScope, hash, id, digest string, at time.Time) error {
	if !validBuilderReceiptDigest(digest) || (!strings.HasPrefix(id, "claim:") && !strings.HasPrefix(id, "outcome:") && !strings.HasPrefix(id, "series:")) {
		return ErrStateCorrupt
	}
	path := filepath.Join(filepath.Dir(builderVersionDBPath(scope.StateDir, hash)), "builder-data-slots.db")
	store, err := workflowsqlite.OpenScheduleContinuationStore(ctx, path, false)
	if err != nil {
		return err
	}
	defer store.Close()
	return store.InsertOnce(ctx, id, workflowsqlite.ScheduleContinuationRecord{Body: []byte(digest), Digest: digest, ConfirmedAt: at})
}
