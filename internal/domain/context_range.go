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
	if selection.First.CloseSeq == 0 || selection.First.CloseSeq > selection.Last.CloseSeq ||
		validateDigest(selection.First.EventHash) != nil || validateDigest(selection.Last.EventHash) != nil {
		return ContextRangeSpan{}, errors.New("compaction range requires two ordered and valid close anchors")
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
