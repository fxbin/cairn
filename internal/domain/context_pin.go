// [INPUT]: 用户显式固定或撤销上下文的 Journal 事件与正文制品引用。
// [OUTPUT]: 有界、可按历史顺序回放的活动 Pin 投影，不包含正文。
// [POS]: Domain 只校验身份和状态迁移；模型上下文由 Core 在安全点装配。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 上下文固定不改变任务合同、工具权限或审批状态。
// Author: fxbin
package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
)

const (
	// MaxContextPinsPerRun 限定单个运行可同时固定的条目数。
	MaxContextPinsPerRun = 8
	// MaxContextPinBytes 限定单条固定文本的完整 UTF-8 字节数。
	MaxContextPinBytes = 2048
)

// ContextPinRef 描述内容寻址的固定正文，不把文字混入 Journal payload。
type ContextPinRef struct {
	SHA256    string `json:"sha256"`
	MediaType string `json:"media_type"`
	Bytes     int64  `json:"bytes"`
}

// ContextPinPayload 以独立标识绑定新增引用或显式撤销。
type ContextPinPayload struct {
	PinID      string         `json:"pin_id"`
	ContentRef *ContextPinRef `json:"content_ref,omitempty"`
}

// ContextPinRecord 标注固定正文的来源事件；该序号不等同于消费证据。
type ContextPinRecord struct {
	PinID      string        `json:"pin_id"`
	ContentRef ContextPinRef `json:"content_ref"`
	SourceSeq  uint64        `json:"source_seq"`
}

// ContextPins 以提交顺序返回活动 Pin 的值拷贝，不暴露投影内部存储。
func (projection RunProjection) ContextPins() []ContextPinRecord {
	items := make([]ContextPinRecord, 0, len(projection.contextPins))
	for _, pin := range projection.contextPins {
		items = append(items, pin)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].SourceSeq < items[j].SourceSeq })
	return items
}

// decodeContextPin 验证 Pin 身份与引用上限；撤销不得携带新的正文引用。
func decodeContextPin(kind EventType, raw []byte) (ContextPinPayload, error) {
	var pin ContextPinPayload
	if err := json.Unmarshal(raw, &pin); err != nil {
		return pin, err
	}
	if err := validateDigest(pin.PinID); err != nil {
		return pin, errors.New("invalid context pin identity")
	}
	if kind == EventContextPinRemoved {
		if pin.ContentRef != nil {
			return pin, errors.New("context pin removal must not contain a content reference")
		}
		return pin, nil
	}
	ref := pin.ContentRef
	if ref == nil || validateDigest(ref.SHA256) != nil || ref.MediaType != "text/plain" || ref.Bytes < 1 || ref.Bytes > MaxContextPinBytes {
		return pin, errors.New("invalid context pin content reference")
	}
	return pin, nil
}

// applyContextPin 更新同一主 Run 的活动清单，不开始运行、消费输入或解开审批。
func (projection *RunProjection) applyContextPin(event Event) error {
	pin, err := decodeContextPin(event.Type, event.Payload)
	if err != nil {
		return err
	}
	if projection.State != RunRunning || projection.SessionID == "" || projection.ParentRunID != "" ||
		projection.Phase() == "waiting_reconcile" || event.TurnID != nil || event.OperationID != nil || event.AttemptID != nil {
		return errors.New("context pin requires an active main session run")
	}
	_, active := projection.contextPins[pin.PinID]
	if event.Type == EventContextPinRemoved {
		if !active {
			return fmt.Errorf("context pin %s is not active", pin.PinID)
		}
		delete(projection.contextPins, pin.PinID)
		return nil
	}
	if active || len(projection.contextPins) >= MaxContextPinsPerRun {
		return errors.New("context pin is already active or the active pin limit is reached")
	}
	if projection.contextPins == nil {
		projection.contextPins = make(map[string]ContextPinRecord)
	}
	projection.contextPins[pin.PinID] = ContextPinRecord{PinID: pin.PinID, ContentRef: *pin.ContentRef, SourceSeq: event.Seq}
	return nil
}
