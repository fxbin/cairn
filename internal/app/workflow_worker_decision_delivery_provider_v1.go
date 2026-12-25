// [INPUT]: 已审原 MiniMax 合成路由、专属领取角色及原实际唯一模型请求。
// [OUTPUT]: 真实逻辑请求/实际传输的 Anthropic HTTP body 摘要、一次传输及经过严格核对的语义结果；拒绝只存闭合无重试分类及标准非角色停止原因。
// [POS]: 仅 decision-delivery 新模式私有桥；无普通 Provider 改动、不执行工具、不重试。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

const taskParallelDecisionDeliveryRunMediaTypeV1 = "application/vnd.cairn.task-parallel-decision-delivery-run-v1+json"

type decisionDeliveryWireV1 struct {
	UserPromptSHA256     string `json:"user_prompt_sha256"`
	UserPromptBytes      int64  `json:"user_prompt_bytes"`
	LogicalRequestSHA256 string `json:"logical_request_sha256"`
	LogicalRequestBytes  int64  `json:"logical_request_bytes"`
	HTTPBodySHA256       string `json:"http_body_sha256"`
	HTTPBodyBytes        int64  `json:"http_body_bytes"`
}

type decisionDeliverySemanticV1 struct {
	TextSHA256      string      `json:"text_sha256"`
	TextBytes       int64       `json:"text_bytes"`
	ToolID          string      `json:"tool_id,omitempty"`
	ArgumentsSHA256 string      `json:"arguments_sha256,omitempty"`
	ArgumentsBytes  int64       `json:"arguments_bytes,omitempty"`
	Usage           ports.Usage `json:"usage"`
	StopReason      string      `json:"stop_reason"`
}

func decisionDeliveryRootRoleV1(role string) bool {
	return role == "research-a" || role == "research-b"
}

// 仅使用原实际 system+user 两条消息；不从历史、模型输出或环境补充内容。
// 模型收到的工具面由明确角色固定，底层原 registry / Policy 仍保持，不授予新权限。
func decisionDeliveryRequestV1(role, prompt, model string, in ports.ModelRequest) (ports.ModelRequest, decisionDeliveryWireV1, error) {
	var evidence decisionDeliveryWireV1
	if prompt == "" || len(prompt) > 32<<10 || model != taskParallelModelPilotModelV1 || in.Model != model || len(in.Messages) != 2 ||
		in.Messages[0].Role != "system" || in.Messages[0].Content == "" || in.Messages[1].Role != "user" || in.Messages[1].Content != prompt {
		return in, evidence, ErrTaskConflict
	}
	for _, m := range in.Messages {
		if m.ToolCallID != "" || len(m.ToolCalls) != 0 || len(m.ProtocolBlocks) != 0 || !utf8.ValidString(m.Content) || string(contract.Redact([]byte(m.Content))) != m.Content {
			return in, evidence, ErrTaskConflict
		}
	}
	seen := map[string]bool{}
	var patch *ports.ToolSpec
	for _, t := range in.Tools {
		if t.Name == "" || seen[t.Name] {
			return in, evidence, ErrTaskConflict
		}
		seen[t.Name] = true
		if t.Name == "apply_patch" {
			v := t
			patch = &v
		}
	}
	switch {
	case decisionDeliveryRootRoleV1(role):
		if len(in.Tools) != 3 || !seen["read_file"] || !seen["list_files"] || !seen["search_text"] {
			return in, evidence, ErrTaskConflict
		}
		in.Tools = nil
	case role == "worker":
		// 原 coding registry 可能包含命令，但从不向这次 Writer 发送。
		if patch == nil || !json.Valid(patch.Parameters) {
			return in, evidence, ErrTaskConflict
		}
		in.Tools = []ports.ToolSpec{*patch}
	default:
		return in, evidence, ErrTaskConflict
	}
	raw, err := canonicaljson.Marshal(in)
	if err != nil || len(raw) == 0 || len(raw) > taskParallelModelPilotMaxBodyV1 {
		return in, evidence, errors.Join(ErrTaskConflict, err)
	}
	evidence = decisionDeliveryWireV1{UserPromptSHA256: taskParallelEvidenceDigestV2([]byte(prompt)), UserPromptBytes: int64(len(prompt)), LogicalRequestSHA256: taskParallelEvidenceDigestV2(raw), LogicalRequestBytes: int64(len(raw))}
	return in, evidence, nil
}

// 严格比对实际 Anthropic 适配器构造的 body，不将逻辑消息摘要误称为物理请求。
// 仅审定的两个文本消息及按角色窄化的一个工具声明可进入网络。
func decisionDeliveryHTTPBodyV1(raw []byte, request ports.ModelRequest, cfg config.Config, evidence decisionDeliveryWireV1) (decisionDeliveryWireV1, error) {
	if len(raw) == 0 || len(raw) > taskParallelModelPilotMaxBodyV1 || !utf8.Valid(raw) {
		return evidence, ErrTaskConflict
	}
	normalized, err := canonicaljson.NormalizeObjectMembers(raw)
	if err != nil {
		return evidence, ErrTaskConflict
	}
	var wire struct {
		Model     string `json:"model"`
		MaxTokens int    `json:"max_tokens"`
		System    string `json:"system"`
		Messages  []struct {
			Role    string `json:"role"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"messages"`
		Tools []struct {
			Name        string          `json:"name"`
			Description string          `json:"description,omitempty"`
			InputSchema json.RawMessage `json:"input_schema"`
		} `json:"tools,omitempty"`
		Stream      bool     `json:"stream"`
		Temperature *float64 `json:"temperature,omitempty"`
		TopP        *float64 `json:"top_p,omitempty"`
	}
	gen := cfg.Provider.Generation
	if contract.DecodeToolArguments(normalized, &wire) != nil || gen == nil || gen.MaxOutputTokens == nil ||
		wire.Model != request.Model || wire.MaxTokens != *gen.MaxOutputTokens || !wire.Stream || len(request.Messages) != 2 ||
		wire.System != request.Messages[0].Content || len(wire.Messages) != 1 || wire.Messages[0].Role != "user" || len(wire.Messages[0].Content) != 1 ||
		wire.Messages[0].Content[0].Type != "text" || wire.Messages[0].Content[0].Text != request.Messages[1].Content ||
		len(wire.Tools) != len(request.Tools) {
		return evidence, ErrTaskConflict
	}
	matchMilli := func(actual *float64, want *int) bool {
		return actual == nil && want == nil || actual != nil && want != nil && *actual == float64(*want)/1000
	}
	if !matchMilli(wire.Temperature, gen.TemperatureMilli) || !matchMilli(wire.TopP, gen.TopPMilli) {
		return evidence, ErrTaskConflict
	}
	for i, t := range wire.Tools {
		logical := request.Tools[i]
		a, e1 := canonicaljson.NormalizeObjectMembers(t.InputSchema)
		b, e2 := canonicaljson.NormalizeObjectMembers(logical.Parameters)
		if e1 != nil || e2 != nil || t.Name != "apply_patch" || t.Name != logical.Name || t.Description != logical.Description || !bytes.Equal(a, b) {
			return evidence, ErrTaskConflict
		}
	}
	evidence.HTTPBodySHA256 = taskParallelEvidenceDigestV2(raw)
	evidence.HTTPBodyBytes = int64(len(raw))
	return evidence, nil
}

func decisionDeliveryTextV1(s string, limit int) bool {
	return s != "" && len(s) <= limit && utf8.ValidString(s) && strings.TrimSpace(s) == s && !strings.ContainsFunc(s, unicode.IsControl) && string(contract.Redact([]byte(s))) == s
}

func decisionDeliveryRootAnswerV1(role string, raw []byte) error {
	if len(raw) == 0 || len(raw) > 8192 || !utf8.Valid(raw) || !bytes.Equal(raw, contract.Redact(raw)) {
		return ErrTaskConflict
	}
	switch role {
	case "research-a":
		if _, e := workflow.DecodeWorkerDecisionHandoffQuestionV1(raw); e != nil {
			return ErrTaskConflict
		}
	case "research-b":
		var finding struct {
			Finding string `json:"finding"`
		}
		if contract.DecodeToolArguments(raw, &finding) != nil || !decisionDeliveryTextV1(finding.Finding, workflow.WorkerDecisionHandoffMaxQuestionBytesV1) {
			return ErrTaskConflict
		}
		exact, e := canonicaljson.Marshal(finding)
		if e != nil || !bytes.Equal(exact, raw) {
			return ErrTaskConflict
		}
	default:
		return ErrTaskConflict
	}
	return nil
}

// 同时核对原字节和解码后的 JSON 字符串（包括嵌套工具 schema 键和值）；
// 只做已审凭据的精确回显拒绝，不记录或返回其内容。调用方仍执行原严格 JSON 合同。
func decisionDeliveryJSONSecretV1(raw []byte, secret string) bool {
	if secret == "" {
		return false
	}
	if bytes.Contains(raw, []byte(secret)) {
		return true
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	for {
		token, err := d.Token()
		if errors.Is(err, io.EOF) {
			return false
		}
		if err != nil {
			return true
		}
		if value, ok := token.(string); ok && strings.Contains(value, secret) {
			return true
		}
	}
}

// Writer 只能提出已选择的本地合成文本，不接受模型改目标或执行权限。
// 参数保持真实原字节；用规范 JSON 比较拒绝重复/未知字段，绝不把重编码写回模型响应。
func decisionDeliveryPatchV1(call ports.ToolCall, selected string) (string, int64, error) {
	if call.Name != "apply_patch" || len(call.ID) == 0 || len(call.ID) > 128 || strings.ContainsFunc(call.ID, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.')
	}) ||
		selected != "fixture-result" || len(call.Arguments) > 4096 || !bytes.Equal(call.Arguments, contract.Redact(call.Arguments)) {
		return "", 0, ErrTaskConflict
	}
	var patch tools.PatchArguments
	if contract.DecodeToolArguments(call.Arguments, &patch) != nil || patch.Path != "answer.txt" || patch.Mode != "create" || patch.ExpectedSHA256 != "absent" ||
		patch.Content == nil || *patch.Content != selected+"\n" || len(patch.Replacements) != 0 {
		return "", 0, ErrTaskConflict
	}
	canonical, e := canonicaljson.NormalizeObjectMembers(call.Arguments)
	want, e2 := workflow.WorkerDecisionDeliveryPatchArgumentsV1()
	if e != nil || e2 != nil || !bytes.Equal(canonical, want) {
		return "", 0, ErrTaskConflict
	}
	// Core 的实际 proposal/response 持久化均使用原规范脱敏工具参数。
	return taskParallelEvidenceDigestV2(canonical), int64(len(canonical)), nil
}

// decisionDeliveryFailureV1 为新模式固定、闭合的拒绝分类；不携带模型文字、
// ToolID、参数、请求正文、凭据、端点、摘要或底层错误，不赋予重试权。
type decisionDeliveryFailureV1 uint8

const (
	deliveryFailureNoneV1 decisionDeliveryFailureV1 = iota
	deliveryFailureAdapterV1
	deliveryFailurePhysicalV1
	deliveryFailureCanceledV1
	deliveryFailureDeadlineV1
	deliveryFailureAfterDoneV1
	deliveryFailureEventV1
	deliveryFailureTextLimitV1
	deliveryFailureToolV1
	deliveryFailureUsageMissingV1
	deliveryFailureUsageDuplicateV1
	deliveryFailureUsageNonpositiveV1
	deliveryFailureUsageCapV1
	deliveryFailureUsageTotalV1
	deliveryFailureStopMissingV1
	deliveryFailureStopRoleV1
	deliveryFailureStopMaxTokensV1
	deliveryFailureStopSequenceV1
	deliveryFailureStopToolUseV1
	deliveryFailureStopPauseTurnV1
	deliveryFailureStopRefusalV1
	deliveryFailureStopContextWindowV1
	deliveryFailureStopEndTurnV1
	deliveryFailureIncompleteV1
	deliveryFailureUTF8V1
	deliveryFailureRedactionV1
	deliveryFailureSecretV1
	deliveryFailureRootBoundsV1
	deliveryFailureRootJSONV1
	deliveryFailureRootShapeV1
	deliveryFailureRootTextV1
	deliveryFailureRootCanonicalV1
	deliveryFailureRootContractV1
	deliveryFailureWriterProposalV1
	deliveryFailureCoreEmitV1
)

// ErrorClass 只返回编译时固定枚举；未知取值统一归为未确认流。
func (f decisionDeliveryFailureV1) ErrorClass() string {
	switch f {
	case deliveryFailurePhysicalV1:
		return "decision_delivery_physical_unconfirmed"
	case deliveryFailureCanceledV1:
		return "decision_delivery_context_canceled"
	case deliveryFailureDeadlineV1:
		return "decision_delivery_context_deadline"
	case deliveryFailureAfterDoneV1:
		return "decision_delivery_event_after_done"
	case deliveryFailureEventV1:
		return "decision_delivery_event_invalid"
	case deliveryFailureTextLimitV1:
		return "decision_delivery_text_limit"
	case deliveryFailureToolV1:
		return "decision_delivery_tool_unexpected"
	case deliveryFailureUsageMissingV1:
		return "decision_delivery_usage_missing"
	case deliveryFailureUsageDuplicateV1:
		return "decision_delivery_usage_duplicate"
	case deliveryFailureUsageNonpositiveV1:
		return "decision_delivery_usage_nonpositive"
	case deliveryFailureUsageCapV1:
		return "decision_delivery_usage_above_cap"
	case deliveryFailureUsageTotalV1:
		return "decision_delivery_usage_total_mismatch"
	case deliveryFailureStopMissingV1:
		return "decision_delivery_stop_missing"
	case deliveryFailureStopRoleV1:
		return "decision_delivery_stop_role_mismatch"
	case deliveryFailureStopMaxTokensV1:
		return "decision_delivery_stop_role_mismatch_max_tokens"
	case deliveryFailureStopSequenceV1:
		return "decision_delivery_stop_role_mismatch_stop_sequence"
	case deliveryFailureStopToolUseV1:
		return "decision_delivery_stop_role_mismatch_tool_use"
	case deliveryFailureStopPauseTurnV1:
		return "decision_delivery_stop_role_mismatch_pause_turn"
	case deliveryFailureStopRefusalV1:
		return "decision_delivery_stop_role_mismatch_refusal"
	case deliveryFailureStopContextWindowV1:
		return "decision_delivery_stop_role_mismatch_model_context_window_exceeded"
	case deliveryFailureStopEndTurnV1:
		return "decision_delivery_stop_role_mismatch_end_turn"
	case deliveryFailureIncompleteV1:
		return "decision_delivery_stream_incomplete"
	case deliveryFailureUTF8V1:
		return "decision_delivery_text_utf8"
	case deliveryFailureRedactionV1:
		return "decision_delivery_redaction_changed"
	case deliveryFailureSecretV1:
		return "decision_delivery_exact_credential_echo"
	case deliveryFailureRootBoundsV1:
		return "decision_delivery_root_content_bounds"
	case deliveryFailureRootJSONV1:
		return "decision_delivery_root_json_invalid"
	case deliveryFailureRootShapeV1:
		return "decision_delivery_root_shape_invalid"
	case deliveryFailureRootTextV1:
		return "decision_delivery_root_text_invalid"
	case deliveryFailureRootCanonicalV1:
		return "decision_delivery_root_noncanonical"
	case deliveryFailureRootContractV1:
		return "decision_delivery_root_contract_rejected"
	case deliveryFailureWriterProposalV1:
		return "decision_delivery_writer_proposal_rejected"
	case deliveryFailureCoreEmitV1:
		return "decision_delivery_core_event_rejected"
	default:
		return "decision_delivery_adapter_stream_unconfirmed"
	}
}

// Error 写入原失败 Journal，仅含固定安全分类。
func (f decisionDeliveryFailureV1) Error() string { return f.ErrorClass() }

// Unwrap 保留原冲突语义，供既有失败检查使用。
func (f decisionDeliveryFailureV1) Unwrap() error { return ErrTaskConflict }

// IsRetryable 永远拒绝自动重试，包含未知分类。
func (f decisionDeliveryFailureV1) IsRetryable() bool { return false }

var _ ports.ClassifiedError = decisionDeliveryFailureV1(0)

// decisionDeliveryStopFailureV1 仅分类已拒绝的角色停止原因。表与 Anthropic
// 协议的现有固定词表一致；未识别值只返回通用失败码，不保留模型原字符串。
func decisionDeliveryStopFailureV1(reason string) decisionDeliveryFailureV1 {
	switch reason {
	case "max_tokens":
		return deliveryFailureStopMaxTokensV1
	case "stop_sequence":
		return deliveryFailureStopSequenceV1
	case "tool_use":
		return deliveryFailureStopToolUseV1
	case "pause_turn":
		return deliveryFailureStopPauseTurnV1
	case "refusal":
		return deliveryFailureStopRefusalV1
	case "model_context_window_exceeded":
		return deliveryFailureStopContextWindowV1
	case "end_turn":
		return deliveryFailureStopEndTurnV1
	default:
		return deliveryFailureStopRoleV1
	}
}

// decisionDeliveryRootFailureV1 仅对已被原严格合同拒绝的根结果分类。
// 分类不是另一条成功入口，不存储或重写被拒绝的文字。
func decisionDeliveryRootFailureV1(role string, raw []byte) decisionDeliveryFailureV1 {
	if len(raw) == 0 || len(raw) > 8192 {
		return deliveryFailureRootBoundsV1
	}
	if !json.Valid(raw) {
		return deliveryFailureRootJSONV1
	}
	normal, err := canonicaljson.NormalizeObjectMembers(raw)
	if err != nil {
		return deliveryFailureRootShapeV1
	}
	var value *string
	if role == "research-a" {
		var q struct {
			Question *string `json:"question"`
		}
		if contract.DecodeToolArguments(normal, &q) != nil {
			return deliveryFailureRootShapeV1
		}
		value = q.Question
	} else {
		var b struct {
			Finding *string `json:"finding"`
		}
		if role != "research-b" || contract.DecodeToolArguments(normal, &b) != nil {
			return deliveryFailureRootShapeV1
		}
		value = b.Finding
	}
	if value == nil {
		return deliveryFailureRootShapeV1
	}
	if string(contract.Redact([]byte(*value))) != *value {
		return deliveryFailureRedactionV1
	}
	if !decisionDeliveryTextV1(*value, workflow.WorkerDecisionHandoffMaxQuestionBytesV1) {
		return deliveryFailureRootTextV1
	}
	if !bytes.Equal(normal, raw) {
		return deliveryFailureRootCanonicalV1
	}
	return deliveryFailureRootContractV1
}

// decisionDeliveryContextFailureV1 只查询当前本地上下文，不解析底层错误文字。
func decisionDeliveryContextFailureV1(ctx context.Context) decisionDeliveryFailureV1 {
	switch ctx.Err() {
	case context.Canceled:
		return deliveryFailureCanceledV1
	case context.DeadlineExceeded:
		return deliveryFailureDeadlineV1
	default:
		return deliveryFailureNoneV1
	}
}

// decisionDeliveryPilotObserverV1 在原 pilot guard 之前观察其确切 Usage 拒绝条件。
// 只保留固定分类，不保留任何事件正文、用量值、工具 ID 或底层错误。
type decisionDeliveryPilotObserverV1 struct {
	provider        ports.Provider
	maxOutputTokens int
	rejected        decisionDeliveryFailureV1
}

// Stream 保持原事件与错误传递，记录原 pilot 可能先于新语义回调拒绝的 Usage 分类。
func (p *decisionDeliveryPilotObserverV1) Stream(ctx context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	return p.provider.Stream(ctx, req, func(e ports.ModelEvent) error {
		if e.Kind == ports.UsageEvent && p.rejected == deliveryFailureNoneV1 {
			switch {
			case e.Usage == nil:
				p.rejected = deliveryFailureUsageMissingV1
			case e.Usage.CompletionTokens < 0:
				p.rejected = deliveryFailureUsageNonpositiveV1
			case e.Usage.CompletionTokens > p.maxOutputTokens:
				p.rejected = deliveryFailureUsageCapV1
			}
		}
		return emit(e)
	})
}

// decisionDeliveryCheckedPilotV1 复用原不透明块清除/实际关闭 guard；仅为新模式
// 在失败时分辨已观察的先行 Usage 拒绝、物理闭合未确认、适配器流未确认。
type decisionDeliveryCheckedPilotV1 struct {
	observed *decisionDeliveryPilotObserverV1
	guarded  taskParallelPilotProviderV1
}

// Stream 不替代旧 guard，不重试；HTTP200 加正常关闭仍不等于语义成功。
func (p decisionDeliveryCheckedPilotV1) Stream(ctx context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	before := len(taskParallelPilotRoleRowsV1(p.guarded.audit, p.guarded.role))
	err := p.guarded.Stream(ctx, req, emit)
	if err == nil {
		return nil
	}
	if p.observed.rejected != deliveryFailureNoneV1 {
		return p.observed.rejected
	}
	if code := decisionDeliveryContextFailureV1(ctx); code != deliveryFailureNoneV1 {
		return code
	}
	rows := taskParallelPilotRoleRowsV1(p.guarded.audit, p.guarded.role)
	if len(rows) != before+1 || rows[before].Ordinal != uint64(before+1) || !taskParallelPilotPhysicalSuccessV1(rows[before]) {
		return deliveryFailurePhysicalV1
	}
	return deliveryFailureAdapterV1
}

// 只在完整真实流、实际 Usage、预期语义及 transport 关闭全部成立后向 Core 转发。
// 原传输/协议错误不携带任意文本；失败不发成功响应，不修复/重试模型输出。
func decisionDeliveryStreamV1(ctx context.Context, client ports.Provider, role, selected, secret string, cap int, req ports.ModelRequest, emit func(ports.ModelEvent) error) (decisionDeliverySemanticV1, error) {
	var sem, zero decisionDeliverySemanticV1
	var text strings.Builder
	var call *ports.ToolCall
	var usage *ports.Usage
	done := false
	first := deliveryFailureNoneV1
	reject := func(code decisionDeliveryFailureV1) error {
		if first == deliveryFailureNoneV1 {
			first = code
		}
		return first
	}
	err := client.Stream(ctx, req, func(e ports.ModelEvent) error {
		if done {
			return reject(deliveryFailureAfterDoneV1)
		}
		switch e.Kind {
		case ports.TextDelta:
			if e.ToolCall != nil {
				return reject(deliveryFailureEventV1)
			}
			if text.Len()+len(e.Text) > 8192 {
				return reject(deliveryFailureTextLimitV1)
			}
			text.WriteString(e.Text)
		case ports.ToolCallEvent:
			if role != "worker" || call != nil || e.ToolCall == nil {
				return reject(deliveryFailureToolV1)
			}
			copyCall := *e.ToolCall
			copyCall.Arguments = bytes.Clone(e.ToolCall.Arguments)
			call = &copyCall
		case ports.UsageEvent:
			switch {
			case usage != nil:
				return reject(deliveryFailureUsageDuplicateV1)
			case e.Usage == nil:
				return reject(deliveryFailureUsageMissingV1)
			case e.Usage.PromptTokens <= 0 || e.Usage.CompletionTokens <= 0:
				return reject(deliveryFailureUsageNonpositiveV1)
			case e.Usage.CompletionTokens > cap:
				return reject(deliveryFailureUsageCapV1)
			case e.Usage.TotalTokens != e.Usage.PromptTokens+e.Usage.CompletionTokens:
				return reject(deliveryFailureUsageTotalV1)
			}
			copyUsage := *e.Usage
			usage = &copyUsage
		case ports.Done:
			if usage == nil {
				return reject(deliveryFailureUsageMissingV1)
			}
			if (decisionDeliveryRootRoleV1(role) && e.StopReason != "end_turn") || (role == "worker" && e.StopReason != "tool_use") {
				if e.StopReason == "" {
					return reject(deliveryFailureStopMissingV1)
				}
				return reject(decisionDeliveryStopFailureV1(e.StopReason))
			}
			done = true
			sem.StopReason = e.StopReason
		default:
			return reject(deliveryFailureEventV1)
		}
		return nil
	})
	if first != deliveryFailureNoneV1 {
		return zero, first
	}
	if err != nil {
		if code := decisionDeliveryContextFailureV1(ctx); code != deliveryFailureNoneV1 {
			return zero, code
		}
		var classified decisionDeliveryFailureV1
		if errors.As(err, &classified) {
			return zero, classified
		}
		return zero, deliveryFailureAdapterV1
	}
	if usage == nil {
		return zero, deliveryFailureUsageMissingV1
	}
	if !done {
		return zero, deliveryFailureIncompleteV1
	}
	body := text.String()
	if !utf8.ValidString(body) {
		return zero, deliveryFailureUTF8V1
	}
	if secret != "" && strings.Contains(body, secret) {
		return zero, deliveryFailureSecretV1
	}
	if string(contract.Redact([]byte(body))) != body {
		return zero, deliveryFailureRedactionV1
	}
	if decisionDeliveryRootRoleV1(role) {
		if call != nil {
			return zero, deliveryFailureToolV1
		}
		if decisionDeliveryRootAnswerV1(role, []byte(body)) != nil {
			return zero, decisionDeliveryRootFailureV1(role, []byte(body))
		}
		if decisionDeliveryJSONSecretV1([]byte(body), secret) {
			return zero, deliveryFailureSecretV1
		}
	} else if role == "worker" {
		if call == nil || len(body) > 1024 {
			return zero, deliveryFailureWriterProposalV1
		}
		if secret != "" && strings.Contains(call.ID, secret) {
			return zero, deliveryFailureSecretV1
		}
		if decisionDeliveryJSONSecretV1(call.Arguments, secret) {
			if !json.Valid(call.Arguments) {
				return zero, deliveryFailureWriterProposalV1
			}
			return zero, deliveryFailureSecretV1
		}
		if !bytes.Equal(call.Arguments, contract.Redact(call.Arguments)) {
			return zero, deliveryFailureRedactionV1
		}
		sem.ArgumentsSHA256, sem.ArgumentsBytes, err = decisionDeliveryPatchV1(*call, selected)
		if err != nil {
			return zero, deliveryFailureWriterProposalV1
		}
		sem.ToolID = call.ID
	} else {
		return zero, deliveryFailureRootContractV1
	}
	sem.TextSHA256 = taskParallelEvidenceDigestV2([]byte(body))
	sem.TextBytes = int64(len(body))
	sem.Usage = *usage
	if body != "" {
		if err = emit(ports.ModelEvent{Kind: ports.TextDelta, Text: body}); err != nil {
			return zero, deliveryFailureCoreEmitV1
		}
	}
	if call != nil {
		if err = emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: call}); err != nil {
			return zero, deliveryFailureCoreEmitV1
		}
	}
	if err = emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: usage}); err != nil {
		return zero, deliveryFailureCoreEmitV1
	}
	if err = emit(ports.ModelEvent{Kind: ports.Done, StopReason: sem.StopReason}); err != nil {
		return zero, deliveryFailureCoreEmitV1
	}
	return sem, nil
}

// preSend 只由原已绑定领取入口实现：同步持久 DispatchPinned，再进入原 one-shot HTTP。
// 不把可重放回调视为授权；此实例任何第二次 Stream/RoundTrip 都失败关闭。
type decisionDeliveryTransportV1 struct {
	next     http.RoundTripper
	endpoint string
	secret   string
	cfg      config.Config
	request  ports.ModelRequest
	wire     decisionDeliveryWireV1
	preSend  func(context.Context, decisionDeliveryWireV1) error
	once     atomic.Bool
}

func (t *decisionDeliveryTransportV1) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil || req.Method != http.MethodPost || req.URL.String() != t.endpoint || req.Body == nil || req.GetBody == nil || t.next == nil || t.preSend == nil || !t.once.CompareAndSwap(false, true) {
		return nil, ErrTaskConflict
	}
	// 核对真实传输正文，不以 GetBody 的独立副本代替原请求身份。
	raw, readErr := io.ReadAll(io.LimitReader(req.Body, taskParallelModelPilotMaxBodyV1+1))
	closeErr := req.Body.Close()
	if readErr != nil || closeErr != nil || len(raw) == 0 || len(raw) > taskParallelModelPilotMaxBodyV1 ||
		req.ContentLength != int64(len(raw)) || decisionDeliveryJSONSecretV1(raw, t.secret) {
		return nil, ErrTaskConflict
	}
	body, err := req.GetBody()
	if err != nil || body == nil {
		return nil, ErrTaskConflict
	}
	cloned, cloneErr := io.ReadAll(io.LimitReader(body, taskParallelModelPilotMaxBodyV1+1))
	cloneCloseErr := body.Close()
	if cloneErr != nil || cloneCloseErr != nil || !bytes.Equal(cloned, raw) {
		return nil, ErrTaskConflict
	}
	t.wire, err = decisionDeliveryHTTPBodyV1(raw, t.request, t.cfg, t.wire)
	if err != nil {
		return nil, ErrTaskConflict
	}
	if err = t.preSend(req.Context(), t.wire); err != nil {
		return nil, ErrTaskConflict
	}
	// 原物理层再读 GetBody；只转发已核正文，绑定它与实际 Body 的同一字节。
	forward := req.Clone(req.Context())
	forward.Body = io.NopCloser(bytes.NewReader(raw))
	forward.GetBody = func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(raw)), nil
	}
	return t.next.RoundTrip(forward)
}

type decisionDeliveryProviderV1 struct {
	transport                             *decisionDeliveryTransportV1
	client                                ports.Provider
	role, prompt, model, selected, secret string
	maxOutputTokens                       int
	once                                  atomic.Bool
	semantic                              decisionDeliverySemanticV1
}

func (p *decisionDeliveryProviderV1) Stream(ctx context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	if p == nil || p.transport == nil || p.client == nil || !p.once.CompareAndSwap(false, true) {
		return ErrTaskConflict
	}
	exact, wire, err := decisionDeliveryRequestV1(p.role, p.prompt, p.model, req)
	if err != nil {
		return err
	}
	// 不将凭据作为任何逻辑消息或工具说明发送。
	if p.secret != "" && slices.ContainsFunc(exact.Messages, func(m ports.Message) bool { return strings.Contains(m.Content, p.secret) }) {
		return ErrTaskConflict
	}
	p.transport.request, p.transport.wire = exact, wire
	p.semantic, err = decisionDeliveryStreamV1(ctx, p.client, p.role, p.selected, p.secret, p.maxOutputTokens, exact, emit)
	return err
}

func newDecisionDeliveryProviderV1(cfg config.Config, review TaskParallelModelPilotProviderReviewV1, role, prompt, selected, secret string, audit *taskParallelPilotAuditV1, preSend func(context.Context, decisionDeliveryWireV1) error) (*decisionDeliveryProviderV1, error) {
	if review.Route != TaskParallelModelPilotDirectV1 || review.Model != taskParallelModelPilotModelV1 || secret == "" || audit == nil || preSend == nil ||
		!decisionDeliveryRootRoleV1(role) && role != "worker" || validateTaskParallelModelPilotProviderV1(cfg, review) != nil {
		return nil, ErrTaskConflict
	}
	endpoint := strings.TrimRight(cfg.Provider.BaseURL, "/") + "/v1/messages"
	physical := &taskParallelPilotTransportV1{next: &http.Transport{Proxy: nil, DisableKeepAlives: true, TLSHandshakeTimeout: 30 * time.Second}, endpoint: endpoint, role: role, cap: 1, audit: audit}
	t := &decisionDeliveryTransportV1{next: physical, endpoint: endpoint, secret: secret, cfg: cfg, preSend: preSend}
	client, err := (Service{}).providerWithReviewedRequestPolicy(cfg, "", refuseBuilderRedirect, true, false, &review, t, secret)
	if err != nil {
		return nil, ErrTaskConflict
	}
	observed := &decisionDeliveryPilotObserverV1{provider: client, maxOutputTokens: review.MaxOutputTokens}
	guarded := taskParallelPilotProviderV1{Provider: observed, audit: audit, role: role, maxOutputTokens: review.MaxOutputTokens}
	closed := decisionDeliveryCheckedPilotV1{observed: observed, guarded: guarded}
	return &decisionDeliveryProviderV1{transport: t, client: closed, role: role, prompt: prompt, model: review.Model, selected: selected, secret: secret, maxOutputTokens: review.MaxOutputTokens}, nil
}
