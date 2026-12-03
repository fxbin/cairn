// [INPUT]: 主 Run 的已校验事件、现有压缩边界及用户选择。
// [OUTPUT]: 已关闭轮次的候选前缀，保留未选择的原文后缀。
// [POS]: 只读选择器；不把预览等同于触发或写入检查点。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 选择性前缀压缩的只读安全边界。
// Author: fxbin
package app

import (
	"encoding/json"
	"fmt"

	"github.com/fxbin/cairn/internal/domain"
)

// MaxCompactionKeepLast 限制用户可明确要求保留的最近轮次数。
const MaxCompactionKeepLast = 1000

// CompactionPrefixSelection 绑定排他关闭序号或最近轮次数。两种方式互斥。
// KeepLast 为 nil 表示未选择该模式，指向 0 表示无需保留额外轮次。
type CompactionPrefixSelection struct {
	BeforeSeq uint64
	KeepLast  *int
}

// selective 表示已请求使用有界前缀预览，而非下一安全点的默认策略。
func (selection CompactionPrefixSelection) selective() bool {
	return selection.BeforeSeq != 0 || selection.KeepLast != nil
}

// validate 拒绝互斥模式和超出明确范围的保留数量。
func (selection CompactionPrefixSelection) validate() error {
	if selection.KeepLast != nil && (selection.BeforeSeq != 0 || *selection.KeepLast < 0 || *selection.KeepLast > MaxCompactionKeepLast) {
		return fmt.Errorf("%w: choose before-seq or keep-last between 0 and %d", ErrSessionContinuation, MaxCompactionKeepLast)
	}
	return nil
}

// selectCompactionPrefix 原样保留尚未压缩的尾部，切点只能是成功关闭轮次的事件。
// 已有检查点不可倒退；若选择不覆盖新轮次则返回空切点，不猜测安全边界。
func selectCompactionPrefix(events []domain.Event, previousThrough uint64, selection CompactionPrefixSelection) (domain.Event, int, int, error) {
	if err := selection.validate(); err != nil {
		return domain.Event{}, 0, 0, err
	}
	end := contextSnapshotBoundary(events, 0)
	closed := make([]domain.Event, 0, min(end, MaxCompactionKeepLast))
	for _, event := range events[:end] {
		if event.Seq <= previousThrough || event.Type != domain.EventTurnClosed {
			continue
		}
		var payload domain.TurnClosedPayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return domain.Event{}, 0, 0, fmt.Errorf("%w: invalid close event in compaction prefix", ErrStateCorrupt)
		}
		if payload.Outcome == "continue" || payload.Outcome == "final" {
			closed = append(closed, event)
		}
	}
	count := 0
	if selection.KeepLast != nil {
		count = max(0, len(closed)-*selection.KeepLast)
	} else {
		for _, event := range closed {
			if event.Seq >= selection.BeforeSeq {
				break
			}
			count++
		}
	}
	if count == 0 {
		return domain.Event{}, 0, len(closed), nil
	}
	return closed[count-1], count, len(closed) - count, nil
}

// verifyCompactionPrefixAnchor 复核预览所选的关闭事件和可前进的检查点。
func verifyCompactionPrefixAnchor(events []domain.Event, previousThrough uint64, anchor domain.ContextCompactionAnchor) error {
	end := contextSnapshotBoundary(events, 0)
	if anchor.ThroughSeq > previousThrough && end > 0 && anchor.ThroughSeq <= events[end-1].Seq {
		for _, event := range events[:end] {
			if event.Seq != anchor.ThroughSeq || event.Type != domain.EventTurnClosed || "sha256:"+event.EventHash != anchor.ThroughEventHash {
				continue
			}
			var closed domain.TurnClosedPayload
			if json.Unmarshal(event.Payload, &closed) == nil && (closed.Outcome == "continue" || closed.Outcome == "final") {
				return nil
			}
		}
	}
	return fmt.Errorf("%w: selective compaction anchor is stale or not a closed turn", ErrSessionContinuation)
}
