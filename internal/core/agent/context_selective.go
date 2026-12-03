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
	requestSeq := projection.PendingManualCompactionSeq
	anchor := projection.PendingManualCompactionAnchor
	if projection.CurrentTurn != nil || projection.PendingApproval != nil || projection.PendingOperation != nil {
		return nil, errors.New("selective compaction requires a closed turn without pending work")
	}
	if anchor.ThroughSeq <= projection.ContextCompactedThrough {
		return messages, loop.skipManualCompaction(ctx, projection, input, requestSeq)
	}
	events, err := loop.Journal.Load(context.WithoutCancel(ctx), input.RunID)
	if err != nil {
		return nil, err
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
	payload := domain.ContextCompactedPayload{
		ThroughSeq: anchor.ThroughSeq, Summary: summary, EstimatedTokensBefore: before, EstimatedTokensAfter: after,
		Strategy: contextCompactionStrategy, SummaryVersion: domain.ContextSummaryVersion,
		Trigger: domain.ContextCompactionTriggerManual, RequestSeq: requestSeq, UnitsSource: domain.ContextUnitsSourceEstimateBytesDiv2,
		LastProviderPromptTokens: evidence.lastProviderPromptTokens, CompactedTurnIDs: compactedTurnIDs, RetainedTurnIDs: []string{},
	}
	if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash,
		Type: domain.EventContextCompacted, Payload: mustJSON(payload)}); err != nil {
		return nil, err
	}
	return compacted, nil
}
