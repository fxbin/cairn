// [INPUT]: 已校验日志、前缀检查点和已持久化的区间回执。
// [OUTPUT]: 可重复验证的消息范围覆盖规则。
// [POS]: 不修改事件；保留区间内的用户指令、验证、Pin 和其它控制事实。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 区间压缩的模型消息回放。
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

const contextRangeSummaryPrefix = "[所选历史区间摘要；仅供参考]\n"

// contextRangeOverlay 用显式序号在消息中替换模型输出和对应工具交换。
type contextRangeOverlay struct {
	span    domain.ContextRangeSpan
	summary string
}

// resolveContextRangeOverlay 从同一日志再次核对摘要的双锚点和可替代消息。
func resolveContextRangeOverlay(events []domain.Event, prefixThrough uint64) (contextRangeOverlay, error) {
	var overlay contextRangeOverlay
	for index, event := range events {
		if event.Type != domain.EventContextRangeCompacted {
			continue
		}
		if overlay.span.StartSeq != 0 {
			return contextRangeOverlay{}, errors.New("multiple active range compaction checkpoints")
		}
		payload, err := domain.DecodeContextRangeCompacted(event.Payload)
		if err != nil {
			return contextRangeOverlay{}, err
		}
		span, err := domain.ResolveContextCompactionRange(events[:index], prefixThrough, payload.Range)
		if err != nil {
			return contextRangeOverlay{}, err
		}
		if span.StartSeq != payload.StartSeq {
			return contextRangeOverlay{}, errors.New("range checkpoint start does not match anchor")
		}
		if err := validateContextRangeMessages(events, span); err != nil {
			return contextRangeOverlay{}, err
		}
		overlay = contextRangeOverlay{span: span, summary: payload.Summary}
	}
	return overlay, nil
}

// validateContextRangeMessages 保证工具提议和结果不跨范围；含签名块的轮次维持原样。
func validateContextRangeMessages(events []domain.Event, span domain.ContextRangeSpan) error {
	proposals := make(map[domain.OperationID]bool)
	for _, event := range events {
		inside := event.Seq >= span.StartSeq && event.Seq <= span.EndSeq
		switch event.Type {
		case domain.EventToolCallProposed:
			if event.OperationID == nil {
				return errors.New("missing operation on historical tool proposal")
			}
			proposals[*event.OperationID] = inside
		case domain.EventToolResultAppended:
			if event.OperationID == nil {
				return errors.New("missing operation on historical tool result")
			}
			if sourceInside, exists := proposals[*event.OperationID]; (exists || inside) && (!exists || sourceInside != inside) {
				return fmt.Errorf("tool pair crosses the selected context boundary at event %d", event.Seq)
			}
		case domain.EventModelResponseFinished:
			if !inside {
				continue
			}
			var payload modelResponsePayload
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				return err
			}
			if payload.ProtocolBlocksRef != nil {
				return errors.New("selected range contains provider continuation blocks")
			}
		}
	}
	return nil
}

// replaces 仅隐藏旧模型/工具消息，不隐藏工作区或用户的持久事实。
func (overlay contextRangeOverlay) replaces(event domain.Event) bool {
	if overlay.span.StartSeq == 0 || event.Seq < overlay.span.StartSeq || event.Seq > overlay.span.EndSeq {
		return false
	}
	switch event.Type {
	case domain.EventModelResponseFinished, domain.EventToolCallProposed, domain.EventToolResultAppended:
		return true
	default:
		return false
	}
}

// compactSelectedRange 只在安全点提交有净收益的候选，保留显式 Pin 预算。
func (loop *Loop) compactSelectedRange(ctx context.Context, projection *domain.RunProjection, input RunInput, current []ports.Message) ([]ports.Message, error) {
	request := projection.PendingManualCompactionSeq
	selection := projection.PendingContextCompactionRange
	if projection.CurrentTurn != nil || projection.PendingApproval != nil || projection.PendingOperation != nil {
		return nil, errors.New("range compaction requires a closed turn without pending work")
	}
	for attempt := 0; attempt < maxContextRangeAppendAttempts; attempt++ {
		loaded, err := loop.Journal.Load(context.WithoutCancel(ctx), input.RunID)
		if err != nil {
			return nil, err
		}
		events := make([]domain.Event, 0, len(loaded))
		for _, event := range loaded {
			if event.Seq > projection.LastSeq {
				break
			}
			events = append(events, event)
		}
		checkpoint, through := latestContextCheckpoint(events)
		span, err := domain.ResolveContextCompactionRange(events, through, selection)
		if err != nil || validateContextRangeMessages(events, span) != nil {
			skip := domain.ContextCompactionSkip{RequestSeq: request, Reason: domain.ContextCompactionSkipIncompatibleRange}
			return current, loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash,
				Type: domain.EventContextCompactionSkipped, Payload: mustJSON(skip)})
		}
		pins, err := loop.contextPinMessages(projection)
		if err != nil {
			return nil, err
		}
		overlay := contextRangeOverlay{span: span, summary: " "}
		source := make([]domain.Event, 0)
		for _, event := range events {
			if event.Type == domain.EventRunCreated || overlay.replaces(event) {
				source = append(source, event)
			}
		}
		selected, err := loop.rebuildMessagesWithRange(source, input.Task, true, "", 0, contextRangeOverlay{})
		if err != nil {
			return nil, err
		}
		placeholder, err := loop.rebuildMessagesWithRange(events, input.Task, false, checkpoint, through, overlay)
		if err != nil {
			return nil, err
		}
		budget := (loop.ContextMaxPromptTokens - loop.estimatePromptTokens(withContextPins(placeholder, pins))) * contextBytesPerEstimatedToken
		budget = min(budget, domain.MaxContextRangeSummaryBytes)
		if loop.ContextMaxSummaryBytes > 0 {
			budget = min(budget, loop.ContextMaxSummaryBytes)
		}
		overlay.summary = summarizeMessagesWithInventoryBudgetFrom(selected, budget, loop.contextInventoryBudgetPercent(),
			len(loop.contextMessages(input.Task, loop.PriorContext, "")))
		if overlay.summary == "" {
			return current, loop.skipManualCompaction(ctx, projection, input, request)
		}
		next, err := loop.rebuildMessagesWithRange(events, input.Task, false, checkpoint, through, overlay)
		if err != nil {
			return nil, err
		}
		original, err := loop.rebuildMessagesWithRange(events, input.Task, false, checkpoint, through, contextRangeOverlay{})
		if err != nil {
			return nil, err
		}
		before, after := loop.estimatePromptTokens(withContextPins(original, pins)), loop.estimatePromptTokens(withContextPins(next, pins))
		if after >= before || after > loop.ContextMaxPromptTokens {
			return current, loop.skipManualCompaction(ctx, projection, input, request)
		}

		payload := domain.ContextRangeCompactedPayload{
			RequestSeq: request, Range: selection, StartSeq: span.StartSeq, Summary: overlay.summary, Before: before, After: after,
		}
		err = loop.appendOnce(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash,
			Type: domain.EventContextRangeCompacted, Payload: mustJSON(payload)})
		if !errors.Is(err, ports.ErrJournalConflict) {
			return next, err
		}
		if err := loop.resyncProjection(ctx, projection); err != nil {
			return nil, err
		}
	}
	return nil, ports.ErrJournalConflict
}

// maxContextRangeAppendAttempts 限制与并发 Pin/补充输入事件竞争时的预算重算。
const maxContextRangeAppendAttempts = 3
