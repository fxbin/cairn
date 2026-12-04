// [INPUT]: 冻结 Agent 草案、唯一周期标识、已审阅的有限前台时隙。
// [OUTPUT]: 实际领取的时隙和原 Workflow/Worker Run 身份。
// [POS]: 复用现有时隙和一次写入存储，不装后台、不补跑、不替代人工验收。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
)

// BuilderAgentSeriesOptions 选择有限周期及跨时隙不变的草案。
type BuilderAgentSeriesOptions struct {
	ID, DraftID, Preset string
	Revision            uint64
	FirstAt             time.Time
	Interval, Window    time.Duration
	Count               int
}

type BuilderAgentSeriesReview struct {
	Schedule workflow.RecurringScheduleSpec   `json:"schedule"`
	Slots    []workflow.RecurringScheduleSlot `json:"slots"`
	Agent    BuilderAgentReview               `json:"agent"`
	Digest   string                           `json:"digest"`
}

type BuilderAgentSeriesItem struct {
	Index           int      `json:"index"`
	ClaimKey        string   `json:"claim_key"`
	WorkflowID      string   `json:"workflow_id,omitempty"`
	RunID           string   `json:"run_id,omitempty"`
	RunIDs          []string `json:"run_ids,omitempty"`
	WaitingForHuman bool     `json:"waiting_for_human"`
}

type BuilderAgentSeriesResult struct {
	Digest  string                   `json:"digest"`
	Items   []BuilderAgentSeriesItem `json:"items"`
	Skipped []int                    `json:"skipped,omitempty"`
}

// PreviewBuilderAgentSeries 审阅完整授权，不能用单次启动确认替代。
func (service Service) PreviewBuilderAgentSeries(ctx context.Context, scope WorkflowScope, opts BuilderAgentSeriesOptions) (BuilderAgentSeriesReview, error) {
	review, scope, hash, err := service.prepareBuilderAgent(ctx, scope, seriesAgentSelection(opts))
	if err != nil {
		return BuilderAgentSeriesReview{}, err
	}
	spec := workflow.RecurringScheduleSpec{ID: opts.ID, Revision: 1, WorkspaceHash: hash, RecipeDigest: review.Digest,
		ConfigFingerprint: scope.Config.Fingerprint(), FirstAt: opts.FirstAt.UTC(), Interval: opts.Interval, Window: opts.Window, Count: opts.Count}
	slots, err := spec.Slots()
	if err != nil {
		return BuilderAgentSeriesReview{}, err
	}
	now := time.Now().UTC()
	if !now.Before(slots[0].At) || slots[len(slots)-1].ExpiresAt.After(now.Add(recurringConsentHorizon)) {
		return BuilderAgentSeriesReview{}, fmt.Errorf("%w: slots must be future and within 24 hours", workflow.ErrConflict)
	}
	digest, _, err := builderAgentSeriesSeal(spec)
	if err != nil {
		return BuilderAgentSeriesReview{}, err
	}
	return BuilderAgentSeriesReview{Schedule: spec, Slots: slots, Agent: review, Digest: digest}, nil
}

func seriesAgentSelection(opts BuilderAgentSeriesOptions) BuilderAgentSelection {
	sum := sha256.Sum256([]byte("cairn-builder-agent-series-anchor-v1\x00" + opts.ID))
	return BuilderAgentSelection{DraftID: opts.DraftID, Revision: opts.Revision, Preset: opts.Preset, LaunchID: fmt.Sprintf("series-anchor-%x", sum[:16])}
}

func builderAgentSeriesSeal(spec workflow.RecurringScheduleSpec) (string, []byte, error) {
	raw, err := json.Marshal(spec)
	if err != nil {
		return "", nil, err
	}
	sum := sha256.Sum256(append([]byte("cairn-builder-agent-foreground-v1\x00"), raw...))
	return fmt.Sprintf("sha256:%x", sum), raw, nil
}

// RunBuilderAgentSeries 在前台按精确窗口领取；取消、错误或待对账不自动补发。
func (service Service) RunBuilderAgentSeries(ctx context.Context, loadScope func() (WorkflowScope, error), opts BuilderAgentSeriesOptions, expected string) (BuilderAgentSeriesResult, error) {
	if loadScope == nil || expected == "" {
		return BuilderAgentSeriesResult{}, workflow.ErrConflict
	}
	scope, err := loadScope()
	if err != nil {
		return BuilderAgentSeriesResult{}, err
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return BuilderAgentSeriesResult{}, err
	}
	preview, err := service.PreviewBuilderAgentSeries(ctx, scope, opts)
	if err != nil {
		return BuilderAgentSeriesResult{}, err
	}
	digest, raw, err := builderAgentSeriesSeal(preview.Schedule)
	if err != nil || expected != preview.Digest || expected != digest {
		return BuilderAgentSeriesResult{}, workflow.ErrConflict
	}
	store, err := openBuilderDataSeriesStore(ctx, scope, hash, false)
	if err != nil {
		return BuilderAgentSeriesResult{}, err
	}
	defer store.Close()
	if err := store.InsertOnce(ctx, "agent-series:"+opts.ID, workflowsqlite.ScheduleContinuationRecord{Body: raw, Digest: digest, ConfirmedAt: time.Now().UTC()}); err != nil {
		return BuilderAgentSeriesResult{}, err
	}
	result := BuilderAgentSeriesResult{Digest: digest, Items: []BuilderAgentSeriesItem{}}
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
		anchor, err := service.PreviewBuilderAgent(ctx, current, seriesAgentSelection(opts))
		if err != nil {
			return result, err
		}
		if anchor.Digest != preview.Agent.Digest {
			return result, workflow.ErrConflict
		}
		start := time.Now().UTC()
		if start.Before(slot.At) || !start.Before(slot.ExpiresAt) {
			result.Skipped = append(result.Skipped, slot.Index)
			continue
		}
		// 手动与周期共用 Worker 创建协议，但时隙有独立、可重复推导的启动身份。
		sel := seriesAgentSelection(opts)
		key := sha256.Sum256([]byte(slot.ClaimKey))
		sel.LaunchID = fmt.Sprintf("agent-slot-%x", key[:16])
		review, err := service.PreviewBuilderAgent(ctx, current, sel)
		if err != nil {
			return result, err
		}
		start = time.Now().UTC()
		if start.Before(slot.At) || !start.Before(slot.ExpiresAt) {
			result.Skipped = append(result.Skipped, slot.Index)
			continue
		}
		reservedID := builderAgentWorkflowID(hash, sel.LaunchID)
		claim, err := json.Marshal(struct {
			SeriesDigest string                         `json:"series_digest"`
			WorkflowID   workflow.ID                    `json:"workflow_id"`
			Slot         workflow.RecurringScheduleSlot `json:"slot"`
		}{digest, reservedID, slot})
		if err != nil {
			return result, err
		}
		claimDigest := fmt.Sprintf("sha256:%x", sha256.Sum256(claim))
		if err := store.InsertOnce(ctx, "agent-claim:"+slot.ClaimKey, workflowsqlite.ScheduleContinuationRecord{Body: claim, Digest: claimDigest, ConfirmedAt: start}); err != nil {
			return result, err
		}
		slotCtx, cancel := context.WithDeadline(ctx, slot.ExpiresAt)
		out, runErr := service.StartBuilderAgent(slotCtx, current, sel, review.Digest, nil)
		cancel()
		item := BuilderAgentSeriesItem{Index: slot.Index, ClaimKey: slot.ClaimKey, WorkflowID: out.View.WorkflowID}
		last := len(out.View.Steps) - 1
		if last >= 1 {
			item.RunID = string(out.View.Steps[0].RunID)
			item.WaitingForHuman = !out.View.Finished && out.View.ResumeIndex == last && out.View.Steps[last].Kind == workflow.StepKindAccept
			for _, step := range out.View.Steps[:last] {
				if step.RunID != "" {
					item.RunIDs = append(item.RunIDs, string(step.RunID))
				}
				if step.RunID == "" || step.State != string(workflow.StepSucceeded) {
					item.WaitingForHuman = false
				}
			}
		}
		result.Items = append(result.Items, item)
		if item.WorkflowID != "" && item.WorkflowID != string(reservedID) {
			return result, ErrStateCorrupt
		}
		if runErr != nil {
			return result, runErr
		}
		if !item.WaitingForHuman {
			return result, fmt.Errorf("%w: Agent slot did not reach human acceptance", workflow.ErrConflict)
		}
	}
	return result, nil
}
