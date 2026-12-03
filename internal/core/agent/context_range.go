// [INPUT]: 已校验日志、前缀检查点和已持久化的区间回执。
// [OUTPUT]: 可重复验证的消息范围覆盖规则。
// [POS]: 不修改事件；保留区间内的用户指令、验证、Pin 和其它控制事实。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 区间压缩的模型消息回放。
// Author: fxbin
package agent

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/fxbin/cairn/internal/domain"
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
