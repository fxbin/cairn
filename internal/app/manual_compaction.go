// [INPUT]: 已选择主 Run、工作区归属与用户的手动压缩意图。
// [OUTPUT]: 反映既有待办约束的只读前缀预览或已排队的安全点请求回执。
// [POS]: App 以目标 Journal CAS 排队，不在当前轮次直接改写上下文。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 手动压缩命令及其只读预览。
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

const maxManualCompactionAttempts = 4

// ManualCompactionOptions 将读取和排队作用域绑定到同工作区的主 Run。
type ManualCompactionOptions struct {
	ConfirmedAnchor *domain.ContextCompactionAnchor
	Selection       CompactionPrefixSelection
	Scope           SideSessionScope
	RunID           domain.RunID
}

// ManualCompactionPreview 提供当前轮次范围的保守视图。实际压缩的阈值、
// 预算和结果仍须在下一安全点由 Core 验证。
type ManualCompactionPreview struct {
	RetainedClosedTurns int          `json:"retained_closed_turns"`
	Selective           bool         `json:"selective"`
	RunID               domain.RunID `json:"run_id"`
	ThroughSeq          uint64       `json:"through_seq"`
	ThroughEventHash    string       `json:"through_event_hash,omitempty"`
	PreviousThroughSeq  uint64       `json:"previous_through_seq"`
	NewClosedTurns      int          `json:"new_closed_turns"`
	ActivePins          int          `json:"active_pins"`
	PendingRequestSeq   uint64       `json:"pending_request_seq,omitempty"`
	CanRequest          bool         `json:"can_request"`
}

// PreviewManualCompaction 只读取截至最新已提交安全点的新轮次，不写日志、不发模型请求。
func (service Service) PreviewManualCompaction(ctx context.Context, options ManualCompactionOptions) (ManualCompactionPreview, error) {
	events, projection, _, err := readManualCompactionTarget(ctx, options)
	if err != nil {
		return ManualCompactionPreview{}, err
	}
	view := ManualCompactionPreview{RunID: options.RunID, PreviousThroughSeq: projection.ContextCompactedThrough,
		ActivePins: len(projection.ContextPins()), PendingRequestSeq: projection.PendingManualCompactionSeq,
		CanRequest: acceptsContextMerge(projection) && supportsContextInvocation(events, manualCompactInvocationPrefix) &&
			options.Scope.Config.Context.MaxPromptTokens > 0}
	if options.Selection.selective() {
		anchor, count, retained, err := selectCompactionPrefix(events, view.PreviousThroughSeq, options.Selection)
		if err != nil {
			return ManualCompactionPreview{}, err
		}
		view.Selective, view.NewClosedTurns, view.RetainedClosedTurns = true, count, retained
		view.CanRequest = view.CanRequest && anchor.Seq != 0 && supportsContextInvocation(events, selectiveCompactInvocationPrefix) &&
			(projection.ContextRangeStart == 0 || anchor.Seq < projection.ContextRangeStart)
		if anchor.Seq != 0 {
			view.ThroughSeq, view.ThroughEventHash = anchor.Seq, "sha256:"+anchor.EventHash
		}
		if projection.PendingManualCompactionSeq != 0 {
			confirmed := domain.ContextCompactionAnchor{ThroughSeq: view.ThroughSeq, ThroughEventHash: view.ThroughEventHash}
			view.CanRequest = view.CanRequest && projection.PendingContextCompactionRange.First.CloseSeq == 0 && projection.PendingManualCompactionAnchor == confirmed
		}
		return view, nil
	}
	view.CanRequest = view.CanRequest && projection.ContextRangeStart == 0
	if projection.PendingManualCompactionSeq != 0 {
		view.CanRequest = view.CanRequest && projection.PendingContextCompactionRange.First.CloseSeq == 0 && projection.PendingManualCompactionAnchor == (domain.ContextCompactionAnchor{})
	}
	end := contextSnapshotBoundary(events, 0)
	if end == 0 {
		return view, nil
	}
	anchor := events[end-1]
	view.ThroughSeq, view.ThroughEventHash = anchor.Seq, "sha256:"+anchor.EventHash
	for _, event := range events[:end] {
		if event.Seq <= view.PreviousThroughSeq || event.Type != domain.EventTurnClosed {
			continue
		}
		var closed domain.TurnClosedPayload
		if err := json.Unmarshal(event.Payload, &closed); err != nil {
			return ManualCompactionPreview{}, fmt.Errorf("%w: invalid closed turn in compaction preview", ErrStateCorrupt)
		}
		if closed.Outcome == "continue" || closed.Outcome == "final" {
			view.NewClosedTurns++
		}
	}
	return view, nil
}

// RequestManualCompaction 以 CAS 请求下一安全点的前缀压缩；已有同类待办
// 时返回同一序号，序号是排队回执而非压缩成功。
func (service Service) RequestManualCompaction(ctx context.Context, options ManualCompactionOptions) (uint64, error) {
	if options.Selection.selective() {
		return 0, fmt.Errorf("%w: selective compaction is preview-only", ErrSessionContinuation)
	}

	anchor := domain.ContextCompactionAnchor{}
	if options.ConfirmedAnchor != nil {
		anchor = *options.ConfirmedAnchor
		if anchor.ThroughSeq == 0 || anchor.ThroughEventHash == "" {
			return 0, fmt.Errorf("%w: selective compaction requires the previewed sequence and event hash", ErrSessionContinuation)
		}
	}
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
		if !acceptsContextMerge(projection) || !supportsContextInvocation(events, manualCompactInvocationPrefix) ||
			options.Scope.Config.Context.MaxPromptTokens <= 0 {
			return 0, fmt.Errorf("%w: manual compaction requires a supported active main run and prompt budget", ErrSessionContinuation)
		}
		if projection.ContextRangeStart != 0 && (anchor.ThroughSeq == 0 || anchor.ThroughSeq >= projection.ContextRangeStart) {
			return 0, fmt.Errorf("%w: prefix would overlap the existing range checkpoint", ErrSessionContinuation)
		}
		if anchor.ThroughSeq != 0 {
			if !supportsContextInvocation(events, selectiveCompactInvocationPrefix) {
				return 0, fmt.Errorf("%w: active run does not support selective compaction", ErrSessionContinuation)
			}
			if err := verifyCompactionPrefixAnchor(events, projection.ContextCompactedThrough, anchor); err != nil {
				return 0, err
			}
		}
		if projection.PendingManualCompactionSeq != 0 {
			if projection.PendingContextCompactionRange.First.CloseSeq != 0 || projection.PendingManualCompactionAnchor != anchor {
				return 0, fmt.Errorf("%w: another compaction request is already queued", ErrSessionContinuation)
			}
			return projection.PendingManualCompactionSeq, nil
		}
		payload, err := json.Marshal(anchor)
		if err != nil {
			return 0, err
		}
		draft := domain.EventDraft{RunID: options.RunID, WorkspaceHash: hash, Type: domain.EventContextCompactionRequested, Payload: payload}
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

// readManualCompactionTarget 检查当前工作区及运行链，不为找不到的 Run 创建状态根。
func readManualCompactionTarget(ctx context.Context, options ManualCompactionOptions) ([]domain.Event, domain.RunProjection, string, error) {
	if !validContextPinRun(options.RunID) {
		return nil, domain.RunProjection{}, "", fmt.Errorf("%w: manual compaction requires a main run ID", ErrSessionContinuation)
	}
	_, hash, err := workspaceFor(options.Scope.Workspace, options.Scope.Config)
	if err != nil {
		return nil, domain.RunProjection{}, "", err
	}
	journal, err := openReadOnlyJournalContext(ctx, options.Scope.StateDir, hash)
	if err != nil {
		return nil, domain.RunProjection{}, "", err
	}
	defer journal.Close()
	events, err := journal.Load(ctx, options.RunID)
	if err != nil {
		return nil, domain.RunProjection{}, "", err
	}
	projection, err := contextMainRun(events, options.Scope.StateDir, hash, options.RunID)
	return events, projection, hash, err
}
