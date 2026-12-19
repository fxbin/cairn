// [INPUT]: 模型端口、冻结消息与工具规格。
// [OUTPUT]: 收集响应并校验协议、用量、调用结构以及空截断终态。
// [POS]: Loop 模型边界。请求前冻结授权作用域，受限工作流不发布委派工具。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
)

// modelResponsePayload 是写入 model_response_finished 事件的响应内容；
// usage_estimated 标记 usage 为字节估算兜底而非提供方回报值。
// protocol_blocks_ref 指向连续性块制品：thinking 正文不进入普通事件。
type modelResponsePayload struct {
	Text              string           `json:"text"`
	ToolCalls         []ports.ToolCall `json:"tool_calls,omitempty"`
	Usage             *ports.Usage     `json:"usage,omitempty"`
	UsageEstimated    bool             `json:"usage_estimated,omitempty"`
	StopReason        string           `json:"stop_reason,omitempty"`
	ProtocolBlocksRef *contract.Ref    `json:"protocol_blocks_ref,omitempty"`
}

// emptyModelTruncation 只识别明确 token 或上下文上限下的空响应。
// 工具调用、正常结束及已经产生可见正文的响应都沿用既有行为。
func emptyModelTruncation(text, stopReason string, toolCount int) (runFailurePayload, bool) {
	if toolCount != 0 || strings.TrimSpace(text) != "" {
		return runFailurePayload{}, false
	}
	switch stopReason {
	case "length", "max_tokens", "max_output_tokens", "MAX_TOKENS", "model_context_window_exceeded":
		return runFailurePayload{
			Error:      "model reached its output or context limit before returning any visible text or tool calls",
			ErrorClass: contract.FailureModelOutputTruncated,
			Reason:     stopReason,
		}, true
	default:
		return runFailurePayload{}, false
	}
}

// modelTruncationForTurn 只检查该轮持久化的模型响应，不读取连续性制品或推断工作区结果。
func modelTruncationForTurn(events []domain.Event, turnID domain.TurnID) (runFailurePayload, bool) {
	payload, found := completedModelResponseForTurn(events, turnID)
	if !found {
		return runFailurePayload{}, false
	}
	return emptyModelTruncation(payload.Text, payload.StopReason, len(payload.ToolCalls))
}

// modelRequestPayload 是写入模型请求事件的可审计提供方信息。
type modelRequestPayload struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

// modelRequestFailedPayload 保存一次没有完成模型响应的可回放分类；畸形工具参数只记录
// 固定错误文本，绝不把提供方原始参数写入事件。
type modelRequestFailedPayload struct {
	Error      string `json:"error"`
	ErrorClass string `json:"error_class,omitempty"`
	Retryable  bool   `json:"retryable,omitempty"`
}

// collectedResponse 汇集一次流式模型响应的文本、工具调用与 token 用量。
type collectedResponse struct {
	Text           string
	ToolCalls      []ports.ToolCall
	Usage          *ports.Usage
	StopReason     string
	ProtocolBlocks []ports.ProtocolBlock
}

var errSensitiveToolArguments = errors.New("model tool arguments contain a secret-like value")

// validateUsage 校验提供方回报的用量自洽：token 计数不得为负，total 在提供
// 时必须等于 prompt 与 completion 之和。total 缺席（0）不构成不一致，因为
// 部分按量端点不回填汇总值。不一致按能力合同漂移失败关闭，错误文本只给
// 定性描述、不回显具体数值，避免把响应细节写入事件。
func validateUsage(usage *ports.Usage) error {
	if usage.PromptTokens < 0 || usage.CompletionTokens < 0 || usage.TotalTokens < 0 {
		return &ports.ProviderCapabilityMismatchError{Requirement: "usage accounting", Observed: "negative token count"}
	}
	if usage.TotalTokens != 0 && usage.TotalTokens != usage.PromptTokens+usage.CompletionTokens {
		return &ports.ProviderCapabilityMismatchError{Requirement: "usage accounting", Observed: "total does not equal prompt plus completion"}
	}
	return nil
}

// callModel 调用 Provider 并严格收集一个以 Done 结束的有效流式响应。
func (loop *Loop) callModel(ctx context.Context, messages []ports.Message) (collectedResponse, error) {
	var response collectedResponse
	toolCallIDs := make(map[string]struct{})
	done := false
	specs := loop.Tools.Specs()
	if loop.WorkflowModelRequestAllowance != nil {
		specs = slices.DeleteFunc(slices.Clone(specs), func(spec ports.ToolSpec) bool { return spec.Name == contract.DelegateTaskName })
	}
	if err := loop.captureRequestScope(specs); err != nil {
		return response, err
	}
	err := loop.Provider.Stream(ctx, ports.ModelRequest{Model: loop.Model, Messages: messages, Tools: specs}, func(event ports.ModelEvent) error {
		if done {
			return errors.New("provider emitted event after done")
		}
		switch event.Kind {
		case ports.TextDelta:
			response.Text += event.Text
		case ports.ToolCallEvent:
			if event.ToolCall == nil || event.ToolCall.ID == "" || event.ToolCall.Name == "" {
				return errors.New("provider emitted invalid tool call")
			}
			if _, exists := toolCallIDs[event.ToolCall.ID]; exists {
				return errors.New("provider emitted duplicate tool call ID")
			}
			toolCallIDs[event.ToolCall.ID] = struct{}{}
			if !json.Valid(event.ToolCall.Arguments) {
				return ports.ErrMalformedToolCallArguments
			}
			if !isObjectArguments(event.ToolCall.Arguments) {
				return ports.ErrMalformedToolCallArguments
			}
			if containsSensitiveToolCall(*event.ToolCall) {
				return errSensitiveToolArguments
			}
			response.ToolCalls = append(response.ToolCalls, *event.ToolCall)
		case ports.UsageEvent:
			if event.Usage == nil || response.Usage != nil {
				return errors.New("provider emitted invalid usage event")
			}
			if err := validateUsage(event.Usage); err != nil {
				return err
			}
			usage := *event.Usage
			response.Usage = &usage
		case ports.Done:
			response.StopReason = event.StopReason
			if len(event.ProtocolBlocks) > 0 {
				response.ProtocolBlocks = append([]ports.ProtocolBlock(nil), event.ProtocolBlocks...)
			}
			done = true
		default:
			return fmt.Errorf("unknown provider event %q", event.Kind)
		}
		return nil
	})
	if err != nil {
		return collectedResponse{}, err
	}
	if !done {
		return collectedResponse{}, errors.New("provider returned without done")
	}
	if loop.RequireProviderUsage && response.Usage == nil {
		return collectedResponse{}, &ports.ProviderCapabilityMismatchError{Requirement: "streaming usage", Observed: "missing"}
	}
	if len(loop.AllowedProviderStopReasons) != 0 {
		if response.StopReason == "" {
			return collectedResponse{}, &ports.ProviderCapabilityMismatchError{Requirement: "finish reason", Observed: "missing"}
		}
		if !containsString(loop.AllowedProviderStopReasons, response.StopReason) {
			return collectedResponse{}, &ports.ProviderCapabilityMismatchError{Requirement: "declared finish reason", Observed: response.StopReason}
		}
	}
	return response, nil
}

// containsString 判断稳定能力集合是否包含一个精确值；停止原因来自协议枚举，
// 不做大小写或模糊归一化，避免模型端返回未知值时被静默接受。
func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

// containsSensitiveToolCall 在模型响应尚未进入事件或上下文前拒绝可能包含凭据的
// 工具调用事实。除通用 JSON 脱敏与工具身份检查外，exec_command 的结构化 argv
// 规则（短口令标志、URL userinfo、查询串凭据键、Authorization 头、裸环境赋值）
// 统一由 sensitive.go 提供，不依赖面向长文本的脱敏阈值。
func containsSensitiveToolCall(call ports.ToolCall) bool {
	if sensitiveToolIdentity(call.Name, call.ID) {
		return true
	}
	if containsSecretJSON(call.Arguments) {
		return true
	}
	if call.Name != "exec_command" {
		return false
	}
	var fields struct {
		Argv []string `json:"argv"`
	}
	if json.Unmarshal(call.Arguments, &fields) != nil {
		return false
	}
	return sensitiveExecArgv(fields.Argv)
}

// prompt 返回显式系统提示词，或提供安全工具使用的默认提示词。
func (loop *Loop) prompt() string {
	prompt := loop.SystemPrompt
	if strings.TrimSpace(prompt) == "" {
		prompt = "You are Cairn, a careful coding agent. Use the supplied tools for repository facts. Start from task-scoped paths; avoid broad or repeated listings and rereading unchanged content. Treat a search_text line number only as a locator: read_file.offset is a byte offset, not a line number. Request bounded file slices; do not request the configured maximum merely to inspect source. Once you have enough evidence, implement the smallest allowed fix, then let the fixed verification decide completion. When the task-specific verification command passes after your relevant change, immediately return a final answer: do not add unrequested tests, refactors, or edge cases. Do not rerun an unchanged failed command: inspect the implicated code and patch first. Before update/delete, use read_file and copy its exact sha256 into apply_patch.expected_sha256; do not invoke shell hash programs. If a patch is rejected, read fresh state and repair it before rerunning tests. Return a concise final answer only when the task is answered."
	}
	if len(loop.projectInstructions.Documents) != 0 {
		prompt += "\n" + projectInstructionsPolicy
	}
	return prompt
}
