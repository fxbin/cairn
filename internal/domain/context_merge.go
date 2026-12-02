// [INPUT]: 当前运行投影与 steering Journal 事件。
// [OUTPUT]: 验证上下文合并的身份、来源及唯一消费。
// [POS]: 合并只改变待消费上下文，审批状态由原事件决定。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 上下文合并沿用 steering 事件信封。
// Author: fxbin
package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const (
	// ContextMergeKind 标记用户显式选入的旁路资料。
	ContextMergeKind = "context_merge"
	// MaxContextMergesPerRun 限制每个 Run 的独立合并与潜在并发追加。
	MaxContextMergesPerRun = 8
	// ContextMergeMaxBytes 限制单条合并制品完整正文。
	ContextMergeMaxBytes = 8 * 1024
)

// ContextMergeSource 定位原主安全点和旁路终态。
type ContextMergeSource struct {
	Origin        SessionForkSource `json:"origin"`
	SideSessionID string            `json:"side_session_id"`
	SideRunID     RunID             `json:"side_run_id"`
	SideEventSeq  uint64            `json:"side_event_seq"`
	SideEventHash string            `json:"side_event_hash"`
}

// ContextMergeInput 绑定提交与消费通过同一身份及制品匹配。
type ContextMergeInput struct {
	InputID    string              `json:"input_id"`
	Kind       string              `json:"kind"`
	ContentRef json.RawMessage     `json:"content_ref"`
	Source     *ContextMergeSource `json:"merge_source,omitempty"`
	Outcome    string              `json:"outcome,omitempty"`
}

// contextMergeRef 提取领域状态用于比较的制品字段。
type contextMergeRef struct {
	SHA256    string `json:"sha256"`
	MediaType string `json:"media_type"`
	Bytes     int64  `json:"bytes"`
}

// contextMergeState 记录一次提交及其消费边界。
type contextMergeState struct {
	ref      contextMergeRef
	consumed bool
}

// validateContextMergePayload 拒绝无锚点提交和不受限的制品引用。
func validateContextMergePayload(kind EventType, raw []byte) error {
	var input ContextMergeInput
	if err := json.Unmarshal(raw, &input); err != nil {
		return err
	}
	var ref contextMergeRef
	if validateDigest(input.InputID) != nil || json.Unmarshal(input.ContentRef, &ref) != nil ||
		validateDigest(ref.SHA256) != nil || ref.MediaType != "text/plain" || ref.Bytes <= 0 || ref.Bytes > ContextMergeMaxBytes {
		return errors.New("invalid context merge identity or content reference")
	}
	if kind == EventSteeringInputSubmitted {
		s := input.Source
		if s == nil || strings.TrimSpace(s.SideSessionID) == "" || s.SideRunID == "" || s.SideEventSeq == 0 ||
			s.Origin.RunID == "" || s.Origin.LastSeq == 0 || validateDigest(s.Origin.LastEventHash) != nil ||
			validateDigest(s.Origin.WorkspaceHash) != nil || validateDigest(s.SideEventHash) != nil {
			return errors.New("invalid context merge source")
		}
	}
	return nil
}

// applyContextMerge 保证消费匹配先前提交且只发生在轮次之间。
func (projection *RunProjection) applyContextMerge(event Event) error {
	var input ContextMergeInput
	if err := json.Unmarshal(event.Payload, &input); err != nil {
		return err
	}
	if input.Kind != ContextMergeKind {
		return nil
	}
	var ref contextMergeRef
	if err := json.Unmarshal(input.ContentRef, &ref); err != nil {
		return err
	}
	prior, exists := projection.contextMerges[input.InputID]
	if event.Type == EventSteeringInputSubmitted {
		if exists || len(projection.contextMerges) >= MaxContextMergesPerRun ||
			input.Source == nil || input.Source.Origin.WorkspaceHash != projection.WorkspaceHash {
			return fmt.Errorf("invalid context merge submission %s", input.InputID)
		}
		if projection.contextMerges == nil {
			projection.contextMerges = make(map[string]contextMergeState)
		}
		projection.contextMerges[input.InputID] = contextMergeState{ref: ref}
		return nil
	}
	if !exists || prior.consumed || prior.ref != ref || projection.CurrentTurn != nil || projection.unfinishedVerification != nil {
		return fmt.Errorf("invalid context merge consumption %s", input.InputID)
	}
	prior.consumed = true
	projection.contextMerges[input.InputID] = prior
	return nil
}
