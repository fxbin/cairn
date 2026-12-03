// [INPUT]: 用户确认的关闭事件、已提交历史及当前 Pin 预算。
// [OUTPUT]: 有净收益的前缀检查点与原样保留的未压缩尾部。
// [POS]: 使用与冷恢复一致的投影，不重调 Provider 或回放工具。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 选择性前缀压缩保留未选择的消息组。
// Author: fxbin
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
)

// compactSelectedPrefix 只替换已确认的连续前缀；尾部通过正式恢复路径重建并计入预算。
func (loop *Loop) compactSelectedPrefix(ctx context.Context, projection *domain.RunProjection, input RunInput, messages, pins []ports.Message, before int) ([]ports.Message, error) {
	return loop.compactContextPrefixAt(ctx, projection, input, messages, pins, before,
		projection.PendingManualCompactionAnchor, projection.PendingManualCompactionSeq, nil)
}

// compactDisjointProtectedPrefix 只尝试通过配置选择、且不覆盖受保护事实的早期前缀。
func (loop *Loop) compactDisjointProtectedPrefix(ctx context.Context, projection *domain.RunProjection, input RunInput, messages, pins []ports.Message, before int) ([]ports.Message, error) {
	events, err := loop.Journal.Load(context.WithoutCancel(ctx), input.RunID)
	if err != nil {
		return nil, err
	}
	anchor := selectProtectedPrefixCandidate(events, projection.ContextCompactedThrough, projection.ContextRangeStart)
	if anchor.ThroughSeq == 0 || validateContextRangeMessages(events, domain.ContextRangeSpan{StartSeq: 1, EndSeq: anchor.ThroughSeq}) != nil {
		return messages, nil
	}
	return loop.compactContextPrefixAt(ctx, projection, input, messages, pins, before, anchor, 0, events)
}

// compactContextPrefixAt 共用前缀实际投影；自动候选无请求序号，遇新增日志让位。
func (loop *Loop) compactContextPrefixAt(ctx context.Context, projection *domain.RunProjection, input RunInput, messages, pins []ports.Message,
	before int, anchor domain.ContextCompactionAnchor, requestSeq uint64, events []domain.Event) ([]ports.Message, error) {
	if projection.CurrentTurn != nil || projection.PendingApproval != nil || projection.PendingOperation != nil {
		return nil, errors.New("selective compaction requires a closed turn without pending work")
	}
	if anchor.ThroughSeq <= projection.ContextCompactedThrough {
		return messages, loop.skipManualCompaction(ctx, projection, input, requestSeq)
	}
	if events == nil {
		var err error
		events, err = loop.Journal.Load(context.WithoutCancel(ctx), input.RunID)
		if err != nil {
			return nil, err
		}
	}
	seen := make([]domain.Event, 0, len(events))
	prefix := make([]domain.Event, 0, len(events))
	var compactedTurnIDs []string
	var found bool
	for _, event := range events {
		if event.Seq > projection.LastSeq {
			break
		}
		seen = append(seen, event)
		if event.Seq > anchor.ThroughSeq {
			continue
		}
		if event.Type != domain.EventContextCompacted {
			prefix = append(prefix, event)
		}
		if event.Type == domain.EventTurnClosed && event.TurnID != nil && event.Seq > projection.ContextCompactedThrough {
			var close domain.TurnClosedPayload
			if err := json.Unmarshal(event.Payload, &close); err != nil {
				return nil, fmt.Errorf("decode selective compaction cut: %w", err)
			}
			if close.Outcome == "continue" || close.Outcome == "final" {
				compactedTurnIDs = append(compactedTurnIDs, string(*event.TurnID))
				if event.Seq == anchor.ThroughSeq && "sha256:"+event.EventHash == anchor.ThroughEventHash {
					found = true
				}
			}
		}
	}
	if !found {
		return nil, errors.New("selective compaction anchor does not match a closed turn")
	}
	history, err := loop.rebuildMessagesFromEvents(prefix, input.Task, true)
	if err != nil {
		return nil, err
	}
	historyStart := len(loop.contextMessages(input.Task, loop.PriorContext, ""))
	if len(history) <= historyStart {
		return messages, loop.skipManualCompaction(ctx, projection, input, requestSeq)
	}
	placeholder, err := loop.rebuildMessagesWithCheckpoint(seen, input.Task, false, " ", anchor.ThroughSeq)
	if err != nil {
		return nil, err
	}
	maximum := (loop.ContextMaxPromptTokens - loop.estimatePromptTokens(withContextPins(placeholder, pins))) * contextBytesPerEstimatedToken
	if loop.ContextMaxSummaryBytes > 0 {
		maximum = min(maximum, loop.ContextMaxSummaryBytes)
	}
	if maximum < 1 {
		return messages, loop.skipManualCompaction(ctx, projection, input, requestSeq)
	}
	summary := summarizeMessagesWithInventoryBudgetFrom(history, maximum, loop.contextInventoryBudgetPercent(), historyStart)
	if summary == "" {
		return messages, loop.skipManualCompaction(ctx, projection, input, requestSeq)
	}
	compacted, err := loop.rebuildMessagesWithCheckpoint(seen, input.Task, false, summary, anchor.ThroughSeq)
	if err != nil {
		return nil, err
	}
	after := loop.estimatePromptTokens(withContextPins(compacted, pins))
	if after >= before || after > loop.ContextMaxPromptTokens {
		return messages, loop.skipManualCompaction(ctx, projection, input, requestSeq)
	}
	evidence := compactionEvidenceFromEvents(seen)
	trigger := domain.ContextCompactionTriggerPromptEstimate
	if requestSeq != 0 {
		trigger = domain.ContextCompactionTriggerManual
	}
	payload := domain.ContextCompactedPayload{
		ThroughSeq: anchor.ThroughSeq, Summary: summary, EstimatedTokensBefore: before, EstimatedTokensAfter: after,
		Strategy: contextCompactionStrategy, SummaryVersion: domain.ContextSummaryVersion,
		Trigger: trigger, RequestSeq: requestSeq, UnitsSource: domain.ContextUnitsSourceEstimateBytesDiv2,
		LastProviderPromptTokens: evidence.lastProviderPromptTokens, CompactedTurnIDs: compactedTurnIDs, RetainedTurnIDs: []string{},
	}
	draft := domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash,
		Type: domain.EventContextCompacted, Payload: mustJSON(payload)}
	if requestSeq == 0 {
		if err := loop.appendOnce(ctx, projection, draft); err != nil {
			if errors.Is(err, ports.ErrJournalConflict) {
				return messages, loop.resyncProjection(ctx, projection)
			}
			return nil, err
		}
	} else if err := loop.append(ctx, projection, draft); err != nil {
		return nil, err
	}
	return compacted, nil
}
