// [INPUT]: 已闭合轮次事件、已有检查点和用户选定的首末事件序号。
// [OUTPUT]: 可复核的两端锚点、轮次数与既有待办约束。
// [POS]: 仅只读范围预览，不写检查点或发送模型请求。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 任意连续中段压缩的只读选择边界。
// Author: fxbin
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
)

// CompactionRangeSelection 用两个已关闭事件序号定义含首尾的连续区间。
type CompactionRangeSelection struct {
	FirstCloseSeq uint64
	LastCloseSeq  uint64
}

// CompactionRangeBoundary 为未来执行保留精确来源，不承诺可压缩所有正文或省下 Token。
type CompactionRangeBoundary struct {
	First      ContextTurnAnchor `json:"first"`
	Last       ContextTurnAnchor `json:"last"`
	Inside     int               `json:"inside"`
	Outside    int               `json:"outside"`
	CanRequest bool              `json:"can_request"`
}

// previewClosedCompactionRange 拒绝未关闭的端点和已被检查点覆盖的范围。
func previewClosedCompactionRange(events []domain.Event, previousThrough uint64, selection CompactionRangeSelection) (CompactionRangeBoundary, error) {
	if selection.FirstCloseSeq == 0 || selection.FirstCloseSeq > selection.LastCloseSeq || selection.FirstCloseSeq <= previousThrough {
		return CompactionRangeBoundary{}, fmt.Errorf("%w: invalid range or first boundary already compressed", ErrSessionContinuation)
	}
	lastSafe := contextSnapshotBoundary(events, 0)
	var view CompactionRangeBoundary
	verifying := false
	var openedSeq uint64
	for _, event := range events[:lastSafe] {
		switch event.Type {
		case domain.EventVerificationStarted:
			verifying = true
		case domain.EventVerificationFinished:
			verifying = false
		case domain.EventTurnOpened:
			openedSeq = event.Seq
		case domain.EventTurnClosed:
		default:
			continue
		}
		if event.Type != domain.EventTurnClosed {
			continue
		}
		start := openedSeq
		openedSeq = 0
		selected := event.Seq >= selection.FirstCloseSeq && event.Seq <= selection.LastCloseSeq
		if event.Seq <= previousThrough {
			continue
		}
		if start <= previousThrough || verifying || event.TurnID == nil {
			if selected {
				return CompactionRangeBoundary{}, fmt.Errorf("%w: selected turn crosses an existing checkpoint or is not at a safe close", ErrSessionContinuation)
			}
			continue
		}
		var closed domain.TurnClosedPayload
		if err := json.Unmarshal(event.Payload, &closed); err != nil {
			return CompactionRangeBoundary{}, fmt.Errorf("%w: invalid close event in compaction range", ErrStateCorrupt)
		}
		if closed.Outcome != "continue" && closed.Outcome != "final" {
			if selected {
				return CompactionRangeBoundary{}, fmt.Errorf("%w: compaction range crosses a failed or cancelled turn", ErrSessionContinuation)
			}
			continue
		}
		if !selected {
			view.Outside++
			continue
		}
		view.Inside++
		if event.Seq == selection.FirstCloseSeq {
			view.First = ContextTurnAnchor{TurnID: *event.TurnID, ClosedSeq: event.Seq, ClosedEventHash: "sha256:" + event.EventHash, Outcome: closed.Outcome}
		}
		if event.Seq == selection.LastCloseSeq {
			view.Last = ContextTurnAnchor{TurnID: *event.TurnID, ClosedSeq: event.Seq, ClosedEventHash: "sha256:" + event.EventHash, Outcome: closed.Outcome}
		}
	}
	if view.First.ClosedSeq == 0 || view.Last.ClosedSeq == 0 {
		return CompactionRangeBoundary{}, fmt.Errorf("%w: shared range endpoints must be safely closed turns", ErrSessionContinuation)
	}
	return view, nil
}

// PreviewManualCompactionRange 只读验证中段两端与已有压缩边界，不生成摘要。
func (service Service) PreviewManualCompactionRange(ctx context.Context, options ManualCompactionOptions, selection CompactionRangeSelection) (CompactionRangeBoundary, error) {
	events, projection, _, err := readManualCompactionTarget(ctx, options)
	if err != nil {
		return CompactionRangeBoundary{}, err
	}
	view, err := previewClosedCompactionRange(events, projection.ContextCompactedThrough, selection)
	if err != nil {
		return view, err
	}
	view.CanRequest = acceptsContextMerge(projection) && supportsContextInvocation(events, rangeCompactInvocationPrefix) &&
		options.Scope.Config.Context.MaxPromptTokens > 0 && projection.ContextRangeCheckpointSeq == 0
	if projection.PendingManualCompactionSeq != 0 {
		confirmed := domain.ContextCompactionRange{
			First: domain.ContextRangeAnchor{CloseSeq: view.First.ClosedSeq, EventHash: view.First.ClosedEventHash},
			Last:  domain.ContextRangeAnchor{CloseSeq: view.Last.ClosedSeq, EventHash: view.Last.ClosedEventHash},
		}
		view.CanRequest = view.CanRequest && projection.PendingContextCompactionRange == confirmed
	}
	return view, nil
}

// RequestManualCompactionRange 以确认过的双锚点排队；旧运行、重复覆盖和锚点漂移均拒绝。
func (service Service) RequestManualCompactionRange(ctx context.Context, options ManualCompactionOptions, selection domain.ContextCompactionRange) (uint64, error) {
	_, _, hash, err := readManualCompactionTarget(ctx, options)
	if err != nil {
		return 0, err
	}
	journal, err := openJournal(options.Scope.StateDir, hash)
	if err != nil {
		return 0, err
	}
	defer journal.Close()
	for attempt := 0; attempt < maxManualCompactionAttempts; attempt++ {
		events, err := journal.Load(ctx, options.RunID)
		if err != nil {
			return 0, err
		}
		projection, err := contextMainRun(events, options.Scope.StateDir, hash, options.RunID)
		if err != nil {
			return 0, err
		}
		if !acceptsContextMerge(projection) || !supportsContextInvocation(events, rangeCompactInvocationPrefix) ||
			options.Scope.Config.Context.MaxPromptTokens <= 0 {
			return 0, fmt.Errorf("%w: range compaction requires a supported active main run and prompt budget", ErrSessionContinuation)
		}
		if projection.ContextRangeCheckpointSeq != 0 {
			return 0, fmt.Errorf("%w: this run already has a range checkpoint", ErrSessionContinuation)
		}
		if _, err := domain.ResolveContextCompactionRange(events, projection.ContextCompactedThrough, selection); err != nil {
			return 0, fmt.Errorf("%w: %v", ErrSessionContinuation, err)
		}
		if projection.PendingManualCompactionSeq != 0 {
			if projection.PendingContextCompactionRange == selection {
				return projection.PendingManualCompactionSeq, nil
			}
			return 0, fmt.Errorf("%w: another compaction request is already queued", ErrSessionContinuation)
		}
		payload, err := json.Marshal(selection)
		if err != nil {
			return 0, err
		}
		draft := domain.EventDraft{RunID: options.RunID, WorkspaceHash: hash, Type: domain.EventContextRangeCompactionRequested, Payload: payload}
		if err := projection.ValidateDraft(draft); err != nil {
			return 0, fmt.Errorf("%w: %v", ErrSessionContinuation, err)
		}
		event, err := journal.Append(ctx, projection.LastSeq, draft)
		if errors.Is(err, ports.ErrJournalConflict) {
			continue
		}
		if err != nil {
			return 0, err
		}
		return event.Seq, nil
	}
	return 0, ports.ErrJournalConflict
}
