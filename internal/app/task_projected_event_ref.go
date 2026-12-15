// [INPUT]: 调用者独立核对的运行事件位置、视图绑定和投影回执引用。
// [OUTPUT]: 封闭且规范的单字段 JSON 片段，不是可写入的完整事件。
// [POS]: 仅 App 离线编解码；不注册事件、不验证制品、不推导授权。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

// projectedEventAnchor 使用预先确定的位置；不能把包含引用的事件自身哈希写回引用。
// 读取端必须从已验证的日志和冻结上下文独立取得这些值，不能从待校验片段自证。
type projectedEventAnchor struct {
	EventType       domain.EventType `json:"event_type"`
	RunID           string           `json:"run_id"`
	CreationEventID string           `json:"creation_event_id"`
	Seq             uint64           `json:"seq"`
	PrevHash        string           `json:"prev_hash"`
	Role            string           `json:"role"`
	ViewBinding     string           `json:"view_binding"`
}

// valid 校验预先核对的事件种类、位置和视图锚点。
func (a projectedEventAnchor) valid() bool {
	if !validProjectedReceiptID(a.RunID) || !validProjectedReceiptID(a.CreationEventID) ||
		!validProjectedReceiptSHA(a.ViewBinding) ||
		(a.Role != "worker" && a.Role != "program" && a.Role != "reviewer") {
		return false
	}
	switch a.EventType {
	case domain.EventRunCreated:
		return a.Seq == 1 && a.PrevHash == domain.GenesisHash
	case domain.EventRunCompleted:
		return a.Seq > 1 && validProjectedJournalHash(a.PrevHash)
	}
	return false
}

// projectedEventFragment 的顶层字段刻意不注册到现有领域事件，旧客户端不得忽略投影引用。
// 创建事件仅指向前置回执，完成事件仅指向后置回执，边由事件种类唯一确定。
type projectedEventFragment struct {
	Receipt struct {
		Version string               `json:"version"`
		Anchor  projectedEventAnchor `json:"anchor"`
		SHA     string               `json:"sha256"`
		Bytes   int                  `json:"bytes"`
	} `json:"projected_phase_receipt"`
}

var errProjectedEventRef = errors.New("invalid projected event receipt reference")

// encodeProjectedEventRef 序列化单个规范引用片段，不产出可写入日志的事件。
func encodeProjectedEventRef(anchor projectedEventAnchor, ref projectedReceiptRef) (json.RawMessage, error) {
	if !anchor.valid() || !validProjectedReceiptSHA(ref.SHA) || ref.Bytes < 1 || ref.Bytes > projectedReceiptMaxBytes {
		return nil, errProjectedEventRef
	}
	var fragment projectedEventFragment
	fragment.Receipt.Version = "projected-event-ref-v1"
	fragment.Receipt.Anchor = anchor
	fragment.Receipt.SHA, fragment.Receipt.Bytes = ref.SHA, ref.Bytes
	raw, err := contract.EncodeRedactedJSON(fragment)
	if err != nil {
		return nil, errProjectedEventRef
	}
	// 与产品 JSON 规范保持一致；若脱敏改动了锚点，不能把不同输入合并为同一身份。
	var canonical projectedEventFragment
	if json.Unmarshal(raw, &canonical) != nil || canonical != fragment {
		return nil, errProjectedEventRef
	}
	return raw, nil
}

// decodeProjectedEventRef 要求独立的规范片段，不把旧事件或缺失证据当成成功。
// 与期望位置重新编码后逐字节核对，拒绝重复键、未知字段、大小写别名和版本漂移。
func decodeProjectedEventRef(raw json.RawMessage, expected projectedEventAnchor) (projectedReceiptRef, error) {
	var fragment projectedEventFragment
	if len(raw) > 2048 || json.Unmarshal(raw, &fragment) != nil {
		return projectedReceiptRef{}, errProjectedEventRef
	}
	ref := projectedReceiptRef{SHA: fragment.Receipt.SHA, Bytes: fragment.Receipt.Bytes}
	canonical, err := encodeProjectedEventRef(expected, ref)
	if err != nil || !bytes.Equal(raw, canonical) {
		return projectedReceiptRef{}, errProjectedEventRef
	}
	return ref, nil
}

// projectedPhaseEventRefs 成对保存调用者在同一已校验运行中找到的前后片段。
// CompletionPrevHash 来自该运行的独立日志位置，不从任一待核对片段提取。
type projectedPhaseEventRefs struct {
	Pre, Post          json.RawMessage
	CompletionPrevHash string
}

// decodeProjectedPhaseEventRefs 比较六份引用与独立视图绑定及按顺序核对的尝试身份。
// 可信调用者须从同一已验证上下文取得视图绑定与后续制品检查所用的冻结范围，
// 并定位、验证 RunCreated 和 RunCompleted 的完整记录。这里不读取制品或核验日志来源。
func decodeProjectedPhaseEventRefs(viewBinding string, steps [3]projectedReceiptAttempt, events [3]projectedPhaseEventRefs) ([3][2]projectedReceiptRef, error) {
	var refs, empty [3][2]projectedReceiptRef
	if !validProjectedReceiptSHA(viewBinding) {
		return empty, errProjectedEventRef
	}
	seenRefs := make(map[string]bool, 6)
	seenRuns := make(map[string]bool, 3)
	seenCreates := make(map[string]bool, 3)
	for i, role := range [...]string{"worker", "program", "reviewer"} {
		step, event := steps[i], events[i]
		if step.Role != role || step.Attempt != 1 || seenRuns[step.RunID] || seenCreates[step.CreationEventID] {
			return empty, errProjectedEventRef
		}
		seenRuns[step.RunID], seenCreates[step.CreationEventID] = true, true
		pre := projectedEventAnchor{EventType: domain.EventRunCreated, RunID: step.RunID, CreationEventID: step.CreationEventID,
			Seq: 1, PrevHash: domain.GenesisHash, Role: role, ViewBinding: viewBinding}
		post := pre
		post.EventType, post.Seq, post.PrevHash = domain.EventRunCompleted, step.TerminalSeq, event.CompletionPrevHash
		for j, fragment := range [...]json.RawMessage{event.Pre, event.Post} {
			ref, err := decodeProjectedEventRef(fragment, [2]projectedEventAnchor{pre, post}[j])
			if err != nil || seenRefs[ref.SHA] {
				return empty, errProjectedEventRef
			}
			seenRefs[ref.SHA], refs[i][j] = true, ref
		}
	}
	return refs, nil
}
