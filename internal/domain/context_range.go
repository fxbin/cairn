// [INPUT]: 已校验的 Run 日志与用户确认的首末关闭锚点。
// [OUTPUT]: 可替代的完整轮次边界；不修改日志。
// [POS]: 执行和恢复共用的来源校验，不给未获准的事件扩大作用范围。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 区间压缩的双锚点和连续轮次边界。
// Author: fxbin
package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// ContextRangeAnchor 将一个成功关闭序号与该 Run 的事件哈希绑定。
type ContextRangeAnchor struct {
	CloseSeq  uint64 `json:"close_seq"`
	EventHash string `json:"event_hash"`
}

// ContextCompactionRange 是用户确认的首末关闭锚点，包含两个端点。
type ContextCompactionRange struct {
	First ContextRangeAnchor `json:"first"`
	Last  ContextRangeAnchor `json:"last"`
}

// ContextRangeSpan 是从已校验日志导出的首轮起点和末轮闭点。
type ContextRangeSpan struct {
	StartSeq uint64
	EndSeq   uint64
}

// ResolveContextCompactionRange 要求首末哈希匹配，并拒绝区间穿过验证或不完整轮次。
// 调用方须事先验证同一个 Run 的事件链；本函数不处理摘要内容或历史写入。
func ResolveContextCompactionRange(events []Event, prefixThrough uint64, selection ContextCompactionRange) (ContextRangeSpan, error) {
	if err := selection.validate(); err != nil {
		return ContextRangeSpan{}, err
	}

	var span ContextRangeSpan
	var openSeq uint64
	var openTurn *TurnID
	verifying := false
	for _, event := range events {
		if event.Seq > selection.Last.CloseSeq {
			break
		}
		switch event.Type {
		case EventVerificationStarted:
			verifying = true
		case EventVerificationFinished:
			verifying = false
		case EventTurnOpened:
			openSeq, openTurn = event.Seq, event.TurnID
		case EventTurnClosed:
			start, turn := openSeq, openTurn
			openSeq, openTurn = 0, nil
			if event.Seq < selection.First.CloseSeq {
				continue
			}
			if span.StartSeq == 0 && event.Seq != selection.First.CloseSeq {
				return ContextRangeSpan{}, errors.New("first anchor is not a turn close")
			}
			var closed TurnClosedPayload
			if verifying || start <= prefixThrough || turn == nil || event.TurnID == nil || *turn != *event.TurnID ||
				json.Unmarshal(event.Payload, &closed) != nil || (closed.Outcome != "continue" && closed.Outcome != "final") {
				return ContextRangeSpan{}, fmt.Errorf("compaction range crosses an unsafe close at %d", event.Seq)
			}
			if event.Seq == selection.First.CloseSeq {
				if selection.First.EventHash != "sha256:"+event.EventHash {
					return ContextRangeSpan{}, errors.New("first compaction anchor does not match the event")
				}
				span.StartSeq = start
			}
			if event.Seq == selection.Last.CloseSeq {
				if selection.Last.EventHash != "sha256:"+event.EventHash {
					return ContextRangeSpan{}, errors.New("last compaction anchor does not match the event")
				}
				span.EndSeq = event.Seq
				return span, nil
			}
		}
	}
	return ContextRangeSpan{}, errors.New("last anchor is not a committed turn close")
}

// MaxContextRangeSummaryBytes 限制一次区间摘要的持久载荷。
const MaxContextRangeSummaryBytes = 32 * 1024

// ContextRangeCompactedPayload 记录已获准的非前缀区间和可重放摘要。
type ContextRangeCompactedPayload struct {
	RequestSeq uint64                 `json:"request_seq"`
	Range      ContextCompactionRange `json:"range"`
	StartSeq   uint64                 `json:"start_seq"`
	Summary    string                 `json:"summary"`
	Before     int                    `json:"estimated_units_before"`
	After      int                    `json:"estimated_units_after"`
}

// validate 要求两端都绑定合规哈希，且序号顺序明确。
func (selection ContextCompactionRange) validate() error {
	if selection.First.CloseSeq == 0 || selection.First.CloseSeq > selection.Last.CloseSeq ||
		validateDigest(selection.First.EventHash) != nil || validateDigest(selection.Last.EventHash) != nil {
		return errors.New("compaction range requires two ordered and valid close anchors")
	}
	return nil
}

// decodeContextRangeRequest 核对持久化请求的来源选择。
func decodeContextRangeRequest(raw []byte) (ContextCompactionRange, error) {
	var selection ContextCompactionRange
	if err := json.Unmarshal(raw, &selection); err != nil {
		return selection, err
	}
	return selection, selection.validate()
}

// DecodeContextRangeCompacted 拒绝无净收益、无来源或超界的摘要回执。
func DecodeContextRangeCompacted(raw []byte) (ContextRangeCompactedPayload, error) {
	var payload ContextRangeCompactedPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return payload, err
	}
	if err := payload.Range.validate(); err != nil {
		return payload, err
	}
	if payload.RequestSeq <= payload.Range.Last.CloseSeq || payload.StartSeq == 0 ||
		payload.StartSeq >= payload.Range.First.CloseSeq || payload.After < 1 || payload.Before <= payload.After ||
		strings.TrimSpace(payload.Summary) == "" || len(payload.Summary) > MaxContextRangeSummaryBytes || !utf8.ValidString(payload.Summary) {
		return payload, errors.New("invalid range compaction receipt")
	}
	return payload, nil
}

// applyContextRangeCompaction 只允许单个中段，避免把区间误记为全前缀。
func (projection *RunProjection) applyContextRangeCompaction(event Event) error {
	if !projection.acceptsManualCompaction(event) {
		return errors.New("range context compaction requires an active main session run")
	}
	if event.Type == EventContextRangeCompactionRequested {
		selection, err := decodeContextRangeRequest(event.Payload)
		if err != nil {
			return err
		}
		if projection.PendingManualCompactionSeq != 0 || projection.ContextRangeCheckpointSeq != 0 ||
			selection.First.CloseSeq <= projection.ContextCompactedThrough || selection.Last.CloseSeq >= event.Seq {
			return errors.New("range context compaction is already queued, already applied or outside retained history")
		}
		projection.PendingManualCompactionSeq = event.Seq
		projection.PendingContextCompactionRange = selection
		return nil
	}
	payload, err := DecodeContextRangeCompacted(event.Payload)
	if err != nil {
		return err
	}
	if payload.Range != projection.PendingContextCompactionRange || payload.StartSeq <= projection.ContextCompactedThrough ||
		projection.ContextRangeCheckpointSeq != 0 {
		return errors.New("range checkpoint differs from the queued range or overlaps a checkpoint")
	}
	if err := projection.finishManualCompaction(payload.RequestSeq, event.Seq); err != nil {
		return err
	}
	projection.ContextRangeCheckpointSeq = event.Seq
	projection.ContextRangeStart = payload.StartSeq
	return nil
}
