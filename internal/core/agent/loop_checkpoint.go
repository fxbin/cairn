// [INPUT]: 宿主检查点规则和已持久化提议与回执。
// [OUTPUT]: 提供软决策检查点及预算轮次统计。
// [POS]: Core 解释提示，不授予写入权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// loop_checkpoint.go 实现软决策检查点：在满足宿主的证据条件时，
// 向模型插入一次说明性反馈（事件可回放），内容由宿主明确指定。
// 它绝不强制写入，也绝不携带私有 verifier 或参考解。
//
// Author: fxbin
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
)

// decisionCheckpointPrefix 标记检查点反馈，便于回放去重与审计检索。
const decisionCheckpointPrefix = contract.DecisionCheckpointPrefix

// decisionCheckpointSummary 是压缩时优先保留的固定提醒；历史反馈不授权写入或确认完成。
const decisionCheckpointSummary = "[决策检查点] 已触发收敛提醒，不授权写入，也不确认完成。保持原始任务和权限范围；只读任务继续只读。已有证据足够时采取任务要求的最小可验证动作，否则只定向补齐具体证据缺口。"

// decisionCheckpointSummaryMaxBytes 限制固定反馈的摘要占用，避免挤占全部事实预算。
const decisionCheckpointSummaryMaxBytes = 480

// decisionCheckpointCompactionNote 在反馈已存在时保留固定范围约束，不复制用户或模型的任意说明。
func decisionCheckpointCompactionNote(messages []ports.Message, maximumBytes int, prefix string) string {
	for _, message := range messages {
		if message.Role != "user" {
			continue
		}
		if !strings.HasPrefix(message.Content, decisionCheckpointPrefix) && !(strings.HasPrefix(message.Content, prefix) && strings.Contains(message.Content, "\n"+decisionCheckpointPrefix)) {
			continue
		}
		note := clipText(decisionCheckpointSummary, min(maximumBytes-len("\n"), decisionCheckpointSummaryMaxBytes))
		if note == "" {
			return ""
		}
		return note + "\n"
	}
	return ""
}

// maybeDecisionCheckpoint 仅依据宿主声明的提议和成功回执，在关闭轮次之间追加一次提醒。
// Journal 持久化成功后才将同一文字发给模型。
func (loop *Loop) maybeDecisionCheckpoint(ctx context.Context, projection *domain.RunProjection, input RunInput, messages []ports.Message) ([]ports.Message, error) {
	if loop.DecisionCheckpoint.Message == "" || projection.State != domain.RunRunning || projection.CurrentTurn != nil || projection.PendingApproval != nil || projection.PendingOperation != nil {
		return messages, nil
	}
	events, err := loop.Journal.Load(context.WithoutCancel(ctx), input.RunID)
	if err != nil {
		return messages, nil
	}
	if decisionCheckpointAlreadyFired(events) {
		return messages, nil
	}
	if hasToolProposal(events, loop.DecisionCheckpoint.StopTool) {
		return messages, nil
	}
	if !hasSuccessfulToolEvidence(events, loop.DecisionCheckpoint.EvidenceTool) {
		return messages, nil
	}
	minTurns := loop.DecisionCheckpointMinTurns
	if minTurns <= 0 {
		minTurns = 4
	}
	turns := loop.openedTurnCount(events)
	if turns < minTurns || loop.MaxTurns > 0 && turns >= loop.MaxTurns {
		return messages, nil
	}
	turnID := domain.NewTurnID()
	if err := loop.append(ctx, projection, domain.EventDraft{
		RunID:         input.RunID,
		WorkspaceHash: input.WorkspaceHash,
		Type:          domain.EventVerificationFeedbackAppended,
		TurnID:        &turnID,
		Payload: mustJSON(struct {
			Text string `json:"text"`
		}{Text: loop.DecisionCheckpoint.Message}),
	}); err != nil {
		return messages, fmt.Errorf("persist decision checkpoint: %w", err)
	}
	return append(messages, ports.Message{Role: "user", Content: loop.DecisionCheckpoint.Message}), nil
}

// decisionCheckpointAlreadyFired 判断本 run 是否已插入过检查点。
func decisionCheckpointAlreadyFired(events []domain.Event) bool {
	for index := len(events) - 1; index >= 0; index-- {
		event := events[index]
		if event.Type != domain.EventVerificationFeedbackAppended {
			continue
		}
		var payload struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(event.Payload, &payload) == nil && strings.HasPrefix(payload.Text, decisionCheckpointPrefix) {
			return true
		}
	}
	return false
}

// hasToolProposal 检查宿主指定的停止条件。
func hasToolProposal(events []domain.Event, name string) bool {
	for index := len(events) - 1; index >= 0; index-- {
		event := events[index]
		if event.Type != domain.EventToolCallProposed {
			continue
		}
		var payload struct {
			ToolName string `json:"tool_name"`
		}
		if json.Unmarshal(event.Payload, &payload) == nil && payload.ToolName == name {
			return true
		}
	}
	return false
}

// hasSuccessfulToolEvidence 只接受指定工具已完成且追加成功回执的操作，拒绝将提议、拒绝或未完成操作当作已读事实。
func hasSuccessfulToolEvidence(events []domain.Event, name string) bool {
	reads := make(map[domain.OperationID]bool)
	for _, event := range events {
		if event.OperationID == nil {
			continue
		}
		switch event.Type {
		case domain.EventToolCallProposed:
			var payload struct {
				ToolName string `json:"tool_name"`
			}
			if json.Unmarshal(event.Payload, &payload) == nil && payload.ToolName == name {
				reads[*event.OperationID] = false
			}
		case domain.EventOperationSucceeded:
			if _, exists := reads[*event.OperationID]; exists {
				reads[*event.OperationID] = true
			}
		case domain.EventToolResultAppended:
			var payload struct {
				OK bool `json:"ok"`
			}
			if reads[*event.OperationID] && json.Unmarshal(event.Payload, &payload) == nil && payload.OK {
				return true
			}
		}
	}
	return false
}
