// [INPUT]: 宿主提交的输入与已持久化的消费事实。
// [OUTPUT]: 转向桥、收件箱和恢复时的未消费输入。
// [POS]: 在循环安全点按 ID 去重并消费。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
)

// SteeringRequest 是安全点 steering 的一次补充当前任务请求；InputID 用于
// 幂等，正文由调用方写入受限脱敏制品后传引用。
type SteeringRequest struct {
	InputID    string
	Content    string
	ContentRef *contract.Ref
}

// SubmitSteering 向运行中的 Loop 投递补充当前任务请求；非阻塞，重复 InputID
// 由消费端幂等处理。run 未在运行或收件箱已关闭时返回错误。
func (loop *Loop) SubmitSteering(request SteeringRequest) error {
	if loop.steeringInbox == nil {
		return errors.New("steering inbox is not active")
	}
	select {
	case loop.steeringInbox <- request:
		return nil
	default:
		return errors.New("steering inbox is full")
	}
}

// SteeringBridge 是跨 goroutine 投递安全点 steering 的稳定句柄；Service.Run
// 在装配 Loop 后接管它，调用方在运行期间用 Submit 投递补充指导。
type SteeringBridge struct {
	inbox chan SteeringRequest
}

// NewSteeringBridge 创建带有限缓冲的 steering 桥。
func NewSteeringBridge() *SteeringBridge {
	return &SteeringBridge{inbox: make(chan SteeringRequest, 64)}
}

// Submit 投递一次补充当前任务请求；InputID 必填，正文由消费端脱敏落制品。
func (bridge *SteeringBridge) Submit(inputID, content string) error {
	if bridge == nil || bridge.inbox == nil {
		return errors.New("steering bridge is not active")
	}
	if inputID == "" {
		return errors.New("steering input id is required")
	}
	select {
	case bridge.inbox <- SteeringRequest{InputID: inputID, Content: content}:
		return nil
	default:
		return errors.New("steering inbox is full")
	}
}

// adopt 把桥接收件箱接入 Loop；Run 结束后由 defer 关闭。
func (loop *Loop) adopt(bridge *SteeringBridge) {
	if bridge == nil {
		return
	}
	loop.steeringInbox = bridge.inbox
}

// AdoptSteering 把外部 steering 桥接入 Loop，供运行期间投递补充指导。
func (loop *Loop) AdoptSteering(bridge *SteeringBridge) {
	loop.adopt(bridge)
}

// drainSteering 在安全点排空收件箱；返回待消费请求。
func (loop *Loop) drainSteering() []SteeringRequest {
	if loop.steeringInbox == nil {
		return nil
	}
	var pending []SteeringRequest
	for {
		select {
		case request := <-loop.steeringInbox:
			pending = append(pending, request)
		default:
			return pending
		}
	}
}

// consumeSteeringAtSafetyPoint 在安全点排空 steering 收件箱：逐条持久化
// steering_input_submitted（幂等）与 steering_input_consumed，并把补充指导
// 注入下一次模型请求。重复 InputID 不重复注入。
func (loop *Loop) consumeSteeringAtSafetyPoint(ctx context.Context, projection *domain.RunProjection, input RunInput, messages []ports.Message) ([]ports.Message, error) {
	pending := loop.drainSteering()
	if len(pending) == 0 {
		return messages, nil
	}
	consumed := steeringConsumedIDs(loop.steeringConsumed)
	for _, request := range pending {
		if request.InputID == "" {
			continue
		}
		if _, already := consumed[request.InputID]; already {
			continue
		}
		contentRef := request.ContentRef
		content := request.Content
		if contentRef == nil && content != "" && loop.Artifacts != nil {
			ref, err := loop.Artifacts.Put([]byte(content), "text/plain")
			if err != nil {
				return messages, fmt.Errorf("store steering content: %w", err)
			}
			contentRef = &ref
			if restored, err := loop.Artifacts.Open(ref); err == nil {
				content = string(restored)
			}
		}
		if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventSteeringInputSubmitted, Payload: mustJSON(steeringInputPayload{
			InputID: request.InputID, ContentRef: contentRef, Kind: "steer",
		})}); err != nil {
			return messages, err
		}
		outcome := "applied"
		if strings.TrimSpace(content) == "" {
			outcome = "rejected"
		}
		if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventSteeringInputConsumed, Payload: mustJSON(steeringConsumedPayload{
			InputID: request.InputID, ContentRef: contentRef, Outcome: outcome, Kind: steeringKindSteer,
		})}); err != nil {
			return messages, err
		}
		if outcome == "applied" {
			messages = append(messages, ports.Message{Role: "user", Content: "[用户补充当前任务指导]\n" + content})
		}
		if loop.steeringConsumed == nil {
			loop.steeringConsumed = map[string]struct{}{}
		}
		loop.steeringConsumed[request.InputID] = struct{}{}
	}
	return messages, nil
}

// steeringInputPayload 是 steering_input_submitted 的业务字段。
type steeringInputPayload struct {
	InputID    string        `json:"input_id"`
	ContentRef *contract.Ref `json:"content_ref,omitempty"`
	Kind       string        `json:"kind"`
}

// steeringConsumedPayload 是 steering_input_consumed 的业务字段；Kind 标记
// 输入种类（steer 用户指导、subagent_result 异步子终态摘要），旧事件缺省
// 视为 steer。
type steeringConsumedPayload struct {
	InputID    string        `json:"input_id"`
	ContentRef *contract.Ref `json:"content_ref,omitempty"`
	Outcome    string        `json:"outcome"`
	Kind       string        `json:"kind,omitempty"`
}

// steeringConsumedIDs 返回已消费 InputID 集合视图；仅读用途，空源返回空映射。
func steeringConsumedIDs(source map[string]struct{}) map[string]struct{} {
	if source == nil {
		return map[string]struct{}{}
	}
	return source
}

// steeringConsumedFromEvents 从事件流重建已消费 InputID，冷恢复避免重复注入。
func steeringConsumedFromEvents(events []domain.Event) map[string]struct{} {
	consumed := make(map[string]struct{})
	for _, event := range events {
		if event.Type != domain.EventSteeringInputConsumed {
			continue
		}
		var payload struct {
			InputID string `json:"input_id"`
			Kind    string `json:"kind"`
		}
		if json.Unmarshal(event.Payload, &payload) == nil && payload.InputID != "" && payload.Kind != domain.ContextMergeKind {
			consumed[payload.InputID] = struct{}{}
		}
	}
	return consumed
}

// requeueUnconsumedSteering 把已提交但未消费的 steering 输入重新投递回收件箱，
// 冷恢复后仍能在安全点生效；正文从制品解引用，损坏则跳过并留待对账。仅用户
// 指导（kind=steer 或旧事件缺省）回放：异步子结果交付由安全点按父投影另行
// 持久化交付，不经收件箱重放，避免崩溃窗口把子摘要误当用户指导注入。
func (loop *Loop) requeueUnconsumedSteering(events []domain.Event) {
	if loop.steeringInbox == nil {
		loop.steeringInbox = make(chan SteeringRequest, 64)
	}
	for _, event := range events {
		if event.Type != domain.EventSteeringInputSubmitted {
			continue
		}
		var payload struct {
			InputID    string          `json:"input_id"`
			ContentRef json.RawMessage `json:"content_ref"`
			Kind       string          `json:"kind"`
		}
		if json.Unmarshal(event.Payload, &payload) != nil || payload.InputID == "" {
			continue
		}
		if payload.Kind != "" && payload.Kind != steeringKindSteer {
			continue
		}
		if _, consumed := loop.steeringConsumed[payload.InputID]; consumed {
			continue
		}
		content := ""
		if len(payload.ContentRef) > 0 && loop.Artifacts != nil {
			var ref contract.Ref
			if json.Unmarshal(payload.ContentRef, &ref) == nil {
				if restored, err := loop.Artifacts.Open(ref); err == nil {
					content = string(restored)
				}
			}
		}
		select {
		case loop.steeringInbox <- SteeringRequest{InputID: payload.InputID, Content: content}:
		default:
		}
	}
}
