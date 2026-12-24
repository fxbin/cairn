// [INPUT]: 同一工作区的主 Run 和已校验的 Journal。
// [OUTPUT]: 有来源的用量、检查点、固定内容数量与手动压缩回执；终态不再显示活动压缩队列。
// [POS]: 只读证据投影；不承诺现在的请求大小或 Provider 未回报的数据。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 上下文用量和压缩证据检查。
// Author: fxbin
package app

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/fxbin/cairn/internal/domain"
)

// ContextInspectionSource 为观察绑定日志位置，不暴露原始载荷。
type ContextInspectionSource struct {
	Seq  uint64 `json:"seq"`
	Hash string `json:"event_hash"`
}

// ContextPromptMeasurement 是已完成的一次请求输入计数，不是下一次请求预测。
type ContextPromptMeasurement struct {
	ContextInspectionSource
	Tokens int64 `json:"tokens"`
}

// ContextCheckpointInspection 分开记录前缀与区间检查点的覆盖范围及估算对照。
type ContextCheckpointInspection struct {
	ContextInspectionSource
	FirstSeq        uint64 `json:"first_seq"`
	LastSeq         uint64 `json:"last_seq"`
	EstimatedBefore int    `json:"estimated_before"`
	EstimatedAfter  int    `json:"estimated_after"`
	UnitsSource     string `json:"units_source,omitempty"`
}

// ContextPendingInspection reports a request receipt, not executed compaction.
type ContextPendingInspection struct {
	ContextInspectionSource
	Kind string `json:"kind"`
}

// ContextManualCompactionInspection 将最近一次手动请求与实际结果绑定。
type ContextManualCompactionInspection struct {
	Request ContextInspectionSource  `json:"request"`
	Result  *ContextInspectionSource `json:"result,omitempty"`
	Kind    string                   `json:"kind"`
	Status  string                   `json:"status"`
	Reason  string                   `json:"reason,omitempty"`
}

// ContextInspection 区分 Provider 回报、运行时估算和未观测的数据。
type ContextInspection struct {
	RunID                domain.RunID                       `json:"run_id"`
	ObservedAt           ContextInspectionSource            `json:"observed_at"`
	LastProvider         *ContextPromptMeasurement          `json:"last_provider,omitempty"`
	LastEstimated        *ContextPromptMeasurement          `json:"last_estimated,omitempty"`
	Prefix               *ContextCheckpointInspection       `json:"prefix,omitempty"`
	Range                *ContextCheckpointInspection       `json:"range,omitempty"`
	ActivePins           int                                `json:"active_pins"`
	PinSources           []ContextInspectionSource          `json:"pin_sources,omitempty"`
	PendingCompaction    *ContextPendingInspection          `json:"pending_compaction,omitempty"`
	LastManualCompaction *ContextManualCompactionInspection `json:"last_manual_compaction,omitempty"`
	PendingCompactionSeq uint64                             `json:"pending_compaction_seq,omitempty"`
}

// InspectContext 不装配 Provider，仅汇总工作区现有的可核验上下文事实。
func (service Service) InspectContext(ctx context.Context, options ManualCompactionOptions) (ContextInspection, error) {
	events, projection, _, err := readManualCompactionTarget(ctx, options)
	if err != nil {
		return ContextInspection{}, err
	}
	pins := projection.ContextPins()
	view := ContextInspection{RunID: projection.ID, ObservedAt: contextInspectionSource(events[len(events)-1]),
		ActivePins: len(pins), PendingCompactionSeq: projection.PendingManualCompactionSeq}
	for _, pin := range pins {
		event, ok := contextInspectionEventAt(events, pin.SourceSeq)
		if !ok || event.Type != domain.EventContextPinAdded {
			return ContextInspection{}, fmt.Errorf("%w: missing active Pin source", ErrStateCorrupt)
		}
		view.PinSources = append(view.PinSources, contextInspectionSource(event))
	}
	if view.PendingCompactionSeq != 0 {
		event, ok := contextInspectionEventAt(events, view.PendingCompactionSeq)
		if !ok {
			return ContextInspection{}, fmt.Errorf("%w: missing pending compaction source", ErrStateCorrupt)
		}
		var kind string
		switch event.Type {
		case domain.EventContextCompactionRequested:
			kind = "prefix"
		case domain.EventContextRangeCompactionRequested:
			kind = "range"
		default:
			return ContextInspection{}, fmt.Errorf("%w: unexpected pending compaction source", ErrStateCorrupt)
		}
		view.PendingCompaction = &ContextPendingInspection{ContextInspectionSource: contextInspectionSource(event), Kind: kind}
	}
	for _, event := range events {
		if err := ctx.Err(); err != nil {
			return ContextInspection{}, err
		}
		switch event.Type {
		case domain.EventContextCompactionRequested, domain.EventContextRangeCompactionRequested:
			kind := "prefix"
			if event.Type == domain.EventContextRangeCompactionRequested {
				kind = "range"
			}
			view.LastManualCompaction = &ContextManualCompactionInspection{
				Request: contextInspectionSource(event), Kind: kind, Status: "queued",
			}
		case domain.EventContextCompactionSkipped:
			var skipped domain.ContextCompactionSkip
			if err := json.Unmarshal(event.Payload, &skipped); err != nil {
				return ContextInspection{}, fmt.Errorf("%w: invalid compaction skip at event %d", ErrStateCorrupt, event.Seq)
			}
			reason := skipped.Reason
			if reason == "" {
				reason = "no_benefit"
			}
			if err := view.recordManualCompactionResult(event, skipped.RequestSeq, "skipped", reason); err != nil {
				return ContextInspection{}, err
			}
		case domain.EventModelResponseFinished:
			var p struct {
				Usage *struct {
					Prompt *int64 `json:"prompt_tokens"`
				} `json:"usage"`
				Estimated bool `json:"usage_estimated"`
			}
			if err := json.Unmarshal(event.Payload, &p); err != nil {
				return ContextInspection{}, fmt.Errorf("%w: invalid context usage at event %d", ErrStateCorrupt, event.Seq)
			}
			if p.Usage == nil || p.Usage.Prompt == nil {
				continue
			}
			m := &ContextPromptMeasurement{ContextInspectionSource: contextInspectionSource(event), Tokens: *p.Usage.Prompt}
			if p.Estimated {
				view.LastEstimated = m
			} else {
				view.LastProvider = m
			}
		case domain.EventContextCompacted:
			var p domain.ContextCompactedPayload
			if err := json.Unmarshal(event.Payload, &p); err != nil {
				return ContextInspection{}, fmt.Errorf("%w: invalid prefix checkpoint at event %d", ErrStateCorrupt, event.Seq)
			}
			if p.RequestSeq != 0 {
				if err := view.recordManualCompactionResult(event, p.RequestSeq, "applied", ""); err != nil {
					return ContextInspection{}, err
				}
			}
			view.Prefix = &ContextCheckpointInspection{ContextInspectionSource: contextInspectionSource(event), FirstSeq: 1, LastSeq: p.ThroughSeq,
				EstimatedBefore: p.EstimatedTokensBefore, EstimatedAfter: p.EstimatedTokensAfter, UnitsSource: p.UnitsSource}
		case domain.EventContextRangeCompacted:
			p, err := domain.DecodeContextRangeCompacted(event.Payload)
			if err != nil {
				return ContextInspection{}, fmt.Errorf("%w: invalid range checkpoint at event %d", ErrStateCorrupt, event.Seq)
			}
			if err := view.recordManualCompactionResult(event, p.RequestSeq, "applied", ""); err != nil {
				return ContextInspection{}, err
			}
			view.Range = &ContextCheckpointInspection{ContextInspectionSource: contextInspectionSource(event), FirstSeq: p.StartSeq, LastSeq: p.Range.Last.CloseSeq,
				EstimatedBefore: p.Before, EstimatedAfter: p.After, UnitsSource: domain.ContextUnitsSourceEstimateBytesDiv2}
		}
	}
	if last := view.LastManualCompaction; last != nil && last.Status == "queued" && projection.Terminal() {
		// 终态可证明请求不会再执行；没有压缩结果事件，不伪造回执。
		last.Status = "run_closed"
		view.PendingCompactionSeq = 0
		view.PendingCompaction = nil
	}
	return view, nil
}

// recordManualCompactionResult 只连接回放已确认的、同一请求的结果。
func (view *ContextInspection) recordManualCompactionResult(event domain.Event, seq uint64, status, reason string) error {
	last := view.LastManualCompaction
	if last == nil || last.Request.Seq != seq || last.Status != "queued" {
		return fmt.Errorf("%w: compaction result at event %d has no matching request", ErrStateCorrupt, event.Seq)
	}
	source := contextInspectionSource(event)
	last.Result, last.Status, last.Reason = &source, status, reason
	return nil
}

// contextInspectionSource 投影统一的序号和事件哈希。
func contextInspectionSource(event domain.Event) ContextInspectionSource {
	return ContextInspectionSource{Seq: event.Seq, Hash: "sha256:" + event.EventHash}
}

// contextInspectionEventAt derives a sequence lookup only from a verified contiguous stream.
func contextInspectionEventAt(events []domain.Event, seq uint64) (domain.Event, bool) {
	if seq == 0 || seq > uint64(len(events)) || events[seq-1].Seq != seq {
		return domain.Event{}, false
	}
	return events[seq-1], true
}
