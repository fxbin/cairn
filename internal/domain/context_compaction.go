// [INPUT]: 主 Run 的手动压缩请求和在安全点写入的结果。
// [OUTPUT]: 关联且幂等的压缩状态；历史事件不删除。
// [POS]: Journal 中的请求自身不是压缩成功证据。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 手动压缩的请求与回执合同。
// Author: fxbin
package domain

import (
	"encoding/json"
	"errors"
	"fmt"
)

// ContextCompactionTriggerManual 标识已明确请求的压缩，不依赖自动阈值。
const ContextCompactionTriggerManual = "manual_request"

// ContextCompactionAnchor 是用户预览确认的前缀切点。零值沿用手动全前缀。
type ContextCompactionAnchor struct {
	ThroughSeq       uint64 `json:"through_seq,omitempty"`
	ThroughEventHash string `json:"through_event_hash,omitempty"`
}

// decodeContextCompactionAnchor 校验成对出现的序号和摘要。
func decodeContextCompactionAnchor(raw []byte) (ContextCompactionAnchor, error) {
	var anchor ContextCompactionAnchor
	if err := json.Unmarshal(raw, &anchor); err != nil {
		return anchor, err
	}
	if (anchor.ThroughSeq == 0) != (anchor.ThroughEventHash == "") ||
		(anchor.ThroughSeq != 0 && validateDigest(anchor.ThroughEventHash) != nil) {
		return anchor, errors.New("context compaction requires a paired sequence and event hash")
	}
	return anchor, nil
}

// ContextCompactionSkip 关联无收益的请求；没有生成检查点。
type ContextCompactionSkip struct {
	RequestSeq uint64 `json:"request_seq"`
	Reason     string `json:"reason,omitempty"`
}

// ContextCompactionSkipIncompatibleRange 区分不可安全重放的区间和没有预算收益的区间。
const ContextCompactionSkipIncompatibleRange = "incompatible_range"

// validateContextCompactionSkip 拒绝没有请求序号的无收益回执。
func validateContextCompactionSkip(raw []byte) (ContextCompactionSkip, error) {
	var skip ContextCompactionSkip
	if err := json.Unmarshal(raw, &skip); err != nil {
		return skip, err
	}
	if skip.RequestSeq == 0 || (skip.Reason != "" && skip.Reason != ContextCompactionSkipIncompatibleRange) {
		return skip, errors.New("context_compaction_skipped requires a request sequence and a supported reason")
	}
	return skip, nil
}

// applyContextCompactionControl 允许等待审批期间排队，但只在已关闭轮次消费。
func (projection *RunProjection) applyContextCompactionControl(event Event) error {
	if !projection.acceptsManualCompaction(event) {
		return errors.New("manual context compaction requires an active main session run")
	}
	if event.Type == EventContextCompactionRequested {
		if projection.PendingManualCompactionSeq != 0 {
			return errors.New("a manual context compaction request is already queued")
		}
		anchor, err := decodeContextCompactionAnchor(event.Payload)
		if err != nil {
			return err
		}
		if anchor.ThroughSeq != 0 && (anchor.ThroughSeq <= projection.ContextCompactedThrough || anchor.ThroughSeq >= event.Seq) {
			return errors.New("selected context compaction cut is stale or outside the run history")
		}
		projection.PendingManualCompactionSeq = event.Seq
		projection.PendingManualCompactionAnchor = anchor
		return nil
	}
	skip, err := validateContextCompactionSkip(event.Payload)
	if err != nil {
		return err
	}
	if skip.Reason == ContextCompactionSkipIncompatibleRange && projection.PendingContextCompactionRange.First.CloseSeq == 0 {
		return errors.New("incompatible range skip requires a queued range")
	}
	return projection.finishManualCompaction(skip.RequestSeq, event.Seq)
}

// finishManualCompaction 确认同一请求只在可安全改变下一请求的边界消费一次。
func (projection *RunProjection) finishManualCompaction(requestSeq, eventSeq uint64) error {
	if requestSeq == 0 || requestSeq != projection.PendingManualCompactionSeq || requestSeq >= eventSeq ||
		projection.CurrentTurn != nil || projection.PendingApproval != nil || projection.unfinishedVerification != nil ||
		hasInFlightOperation(projection) {
		return errors.New("manual context compaction result does not match the pending safe point")
	}
	projection.PendingManualCompactionSeq = 0
	projection.PendingManualCompactionAnchor = ContextCompactionAnchor{}
	projection.PendingContextCompactionRange = ContextCompactionRange{}
	return nil
}

// validateContextCompactionTrigger 允许旧版省略字段、普通阈值或与请求绑定的手动触发。
func validateContextCompactionTrigger(trigger string, requestSeq uint64) error {
	if trigger == ContextCompactionTriggerManual && requestSeq > 0 {
		return nil
	}
	if (trigger == "" || trigger == ContextCompactionTriggerPromptEstimate) && requestSeq == 0 {
		return nil
	}
	if trigger != "" && trigger != ContextCompactionTriggerPromptEstimate && trigger != ContextCompactionTriggerManual {
		return fmt.Errorf("context_compacted trigger %q is unsupported", trigger)
	}
	return errors.New("context compaction trigger and request sequence do not match")
}

// acceptsManualCompaction 约束全前缀与区间请求所属的运行和事件作用域。
func (projection *RunProjection) acceptsManualCompaction(event Event) bool {
	return projection.State == RunRunning && projection.SessionID != "" && projection.ParentRunID == "" &&
		projection.Phase() != "waiting_reconcile" && event.TurnID == nil && event.OperationID == nil && event.AttemptID == nil
}
