// [INPUT]: 已闭合轮次事件、已有检查点和用户选定的首末事件序号。
// [OUTPUT]: 可复核的两端锚点、区间轮次数与区间外轮次数。
// [POS]: 仅只读范围预览，不写检查点或发送模型请求。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 任意连续中段压缩的只读选择边界。
// Author: fxbin
package app

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/fxbin/cairn/internal/domain"
)

// CompactionRangeSelection 用两个已关闭事件序号定义含首尾的连续区间。
type CompactionRangeSelection struct {
	FirstCloseSeq uint64
	LastCloseSeq  uint64
}

// CompactionRangeBoundary 为未来执行保留精确来源，不承诺可压缩所有正文或省下 Token。
type CompactionRangeBoundary struct {
	First   ContextTurnAnchor `json:"first"`
	Last    ContextTurnAnchor `json:"last"`
	Inside  int               `json:"inside"`
	Outside int               `json:"outside"`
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
	return previewClosedCompactionRange(events, projection.ContextCompactedThrough, selection)
}
