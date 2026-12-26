//go:build darwin

// [INPUT]: 两腿物理探测及其既有唯一持久保留，固定无副作用的 contract_probe 消息。
// [OUTPUT]: 逐请求独占发送意图和含输出用量的严格探测证据；不匹配立即停，旧通用完成不能借作入场。
// [POS]: Darwin Resident MiniMax 试点的私有 probe wrapper；普通 Provider probe 合同不变。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"

	"github.com/fxbin/cairn/internal/ports"
)

const (
	residentMiniMaxStrictProbeReceiptV3 = "resident-minimax-probe-strict-v3.json"
	residentMiniMaxProbePromptV2        = "Call the contract_probe tool once with value set to 7, then reply with the single word: ok."
	residentProbeSystem                 = "This is a protocol conformance check. First response: emit the contract_probe tool call with value 7 only, with zero visible text before or after the call. After the tool result, output exactly ok (lowercase, no punctuation, no whitespace). Never include explanations or markdown."
	residentMiniMaxProbeSchemaV2        = `{"type":"object","properties":{"value":{"type":"integer"}},"required":["value"]}`
	residentMiniMaxProbeDescriptionV2   = "No-op probe tool used by Cairn to verify the function-call round trip."
)

// residentMiniMaxStrictProbeProviderV2 在专属两腿探测中先核完整语义再回放，禁止多余发送。
type residentMiniMaxStrictProbeProviderV2 struct {
	client    ports.Provider
	model     string
	maxOutput int
	mu        sync.Mutex
	attempted int
	first     *ports.ToolCall
	outputs   [2]int
	rejection string
}

// residentMiniMaxProbeExactJSONV2 只接受指定 JSON，包括唯一字段和整数；允许无意义空白，不接受重复键。
func residentMiniMaxProbeExactJSONV2(raw json.RawMessage, expected string) bool {
	var compact bytes.Buffer
	return len(raw) > 0 && len(raw) <= 1024 && json.Compact(&compact, raw) == nil && compact.String() == expected
}

// residentMiniMaxProbeToolIDV2 限制模型返回的原工具标识形状与大小，避免无效第二腿。
func residentMiniMaxProbeToolIDV2(id string) bool {
	if len(id) < 1 || len(id) > 128 {
		return false
	}
	for _, c := range id {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// residentMiniMaxProbeCallV2 核对唯一无副作用原探测名称、标识及精确参数。
func residentMiniMaxProbeCallV2(call *ports.ToolCall) bool {
	return call != nil && call.Name == "contract_probe" && residentMiniMaxProbeToolIDV2(call.ID) && residentMiniMaxProbeExactJSONV2(call.Arguments, `{"value":7}`)
}

// requestOK 在实际发送前核对本腿的完整固定工具和消息合同。
func (p *residentMiniMaxStrictProbeProviderV2) requestOK(req ports.ModelRequest, leg int) bool {
	if req.Model != p.model || len(req.Tools) != 1 {
		return false
	}
	tool := req.Tools[0]
	if tool.Name != "contract_probe" || tool.Description != residentMiniMaxProbeDescriptionV2 || !residentMiniMaxProbeExactJSONV2(tool.Parameters, residentMiniMaxProbeSchemaV2) {
		return false
	}
	if len(req.Messages) != (leg*2 - 1) {
		return false
	}
	first := req.Messages[0]
	if first.Role != "user" || first.Content != residentMiniMaxProbePromptV2 || first.ToolCallID != "" || len(first.ToolCalls) != 0 || len(first.ProtocolBlocks) != 0 {
		return false
	}
	if leg == 1 {
		return true
	}
	if p.first == nil {
		return false
	}
	assistant, result := req.Messages[1], req.Messages[2]
	return assistant.Role == "assistant" && assistant.Content == "" && assistant.ToolCallID == "" && len(assistant.ProtocolBlocks) == 0 && len(assistant.ToolCalls) == 1 &&
		residentMiniMaxProbeCallV2(&assistant.ToolCalls[0]) && assistant.ToolCalls[0].ID == p.first.ID &&
		result.Role == "tool" && result.ToolCallID == p.first.ID && result.Content == providerProbeToolResult && len(result.ToolCalls) == 0 && len(result.ProtocolBlocks) == 0
}

// Stream 先完整校验本腿语义与真实物理完成，再向通用 probe 回放已核对事件。
func (p *residentMiniMaxStrictProbeProviderV2) Stream(ctx context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.attempted++
	leg := p.attempted
	p.rejection = "request"
	if leg > 2 || !p.requestOK(req, leg) || ctx.Err() != nil {
		return ErrTaskConflict
	}
	var call *ports.ToolCall
	var usage *ports.Usage
	var text string
	done := false
	expectedStop := "tool_use"
	if leg == 2 {
		expectedStop = "end_turn"
	}
	// 先核对原始请求，再向两次独立发送添加相同的固定输出约束。
	req.Messages = append([]ports.Message{{Role: "system", Content: residentProbeSystem}}, req.Messages...)
	p.rejection = "transport_or_protocol"
	err := p.client.Stream(ctx, req, func(e ports.ModelEvent) error {
		p.rejection = "unexpected_event"
		if done || len(e.ProtocolBlocks) != 0 {
			return ErrTaskConflict
		}
		switch e.Kind {
		case ports.TextDelta:
			p.rejection = "text"
			if leg == 1 && strings.TrimSpace(e.Text) != "" || len(text)+len(e.Text) > 16 {
				return ErrTaskConflict
			}
			text += e.Text
		case ports.ToolCallEvent:
			p.rejection = "tool_call"
			if leg != 1 || call != nil || !residentMiniMaxProbeCallV2(e.ToolCall) {
				return ErrTaskConflict
			}
			c := *e.ToolCall
			c.Arguments = append(json.RawMessage(nil), c.Arguments...)
			call = &c
		case ports.UsageEvent:
			p.rejection = "usage"
			if usage != nil || e.Usage == nil || e.Usage.PromptTokens <= 0 || e.Usage.CompletionTokens <= 0 || e.Usage.CompletionTokens > p.maxOutput || e.Usage.TotalTokens-e.Usage.CompletionTokens != e.Usage.PromptTokens {
				return ErrTaskConflict
			}
			u := *e.Usage
			usage = &u
		case ports.Done:
			p.rejection = "stop_reason"
			if e.StopReason != expectedStop {
				return ErrTaskConflict
			}
			done = true
		default:
			return ErrTaskConflict
		}
		p.rejection = "transport_or_protocol"
		return nil
	})
	if err == nil {
		p.rejection = "incomplete_response"
	}
	if err != nil || ctx.Err() != nil || !done || usage == nil || leg == 1 && (call == nil || strings.TrimSpace(text) != "") || leg == 2 && (call != nil || text != "ok") {
		return ErrTaskConflict
	}
	p.rejection = "replay"
	p.outputs[leg-1] = usage.CompletionTokens
	if leg == 1 {
		p.first = call
		if err := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: call}); err != nil {
			return err
		}
	} else {
		if err := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: text}); err != nil {
			return err
		}
	}
	if err := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: usage}); err != nil {
		return err
	}
	return emit(ports.ModelEvent{Kind: ports.Done, StopReason: expectedStop})
}

// residentMiniMaxStrictProbeEvidenceV2 绑定严格探测完成、原领取及两腿请求摘要，不授予执行权限。
type residentMiniMaxStrictProbeEvidenceV2 struct {
	Version             int       `json:"version"`
	ReviewDigest        string    `json:"review_digest"`
	ClaimSHA256         string    `json:"claim_sha256"`
	EvidenceFingerprint string    `json:"evidence_fingerprint"`
	Outputs             [2]int    `json:"output_tokens"`
	LegBodySHA256       [2]string `json:"leg_body_sha256"`
}

// recordResidentProbeFailure 只记录原领取下的脱敏诊断。写入失败不恢复发送权。
func recordResidentProbeFailure(scope TaskScope, review TaskParallelModelPilotProviderReviewV1, reason string, requests []TaskParallelModelPilotPhysicalRequestV1) {
	if len(requests) == 0 {
		return
	}
	root, err := os.OpenRoot(scope.StateDir)
	if err != nil {
		return
	}
	defer root.Close()
	if !taskParallelPilotProbeRootCurrentV1(root, scope) || !residentProbeClaimMatches(root, review) {
		return
	}
	row := struct {
		Review   string                                    `json:"review_digest"`
		Reason   string                                    `json:"reason"`
		Requests []TaskParallelModelPilotPhysicalRequestV1 `json:"requests"`
	}{review.Digest, reason, requests}
	if raw, err := json.Marshal(row); err == nil && len(raw) <= residentMiniMaxReceiptMaxV1 {
		_ = writeResidentReceipt(root, "resident-minimax-probe-failed-v3.json", raw)
	}
}

// probeResidentMiniMaxStrictV2 使用原 transport / O_EXCL claim，但仅严格回合成功才写独立入场收据。
func (service Service) probeResidentMiniMaxStrictV2(ctx context.Context, scope TaskScope, review TaskParallelModelPilotProviderReviewV1, digest string) (TaskParallelModelPilotProbeV1, error) {
	probe := &residentMiniMaxStrictProbeProviderV2{model: review.Model, maxOutput: review.MaxOutputTokens}
	result, err := service.checkTaskParallelModelPilotProviderSelectedV1(ctx, scope, review, digest, true, func(client ports.Provider, root *os.Root, audit *taskParallelPilotAuditV1) ports.Provider {
		probe.client = client
		audit.beforeSend = func(ordinal uint64, body []byte) error {
			if ordinal != uint64(probe.attempted) {
				return ErrTaskConflict
			}
			return reserveResidentProbeSend(root, scope, review, ordinal, probe.outputs, body)
		}
		return probe
	})
	if err != nil {
		recordResidentProbeFailure(scope, review, probe.rejection, result.PhysicalRequests)
		return result, err
	}
	if len(result.PhysicalRequests) != 2 || ctx.Err() != nil {
		return result, ErrTaskConflict
	}
	evidence := result.Result.EvidenceFingerprint
	completed, err := readTaskParallelPilotProbeEvidenceV1(scope, review)
	if err != nil || completed != evidence {
		return result, ErrTaskConflict
	}
	root, err := os.OpenRoot(scope.StateDir)
	if err != nil {
		return result, ErrTaskConflict
	}
	defer root.Close()
	if !taskParallelPilotProbeRootCurrentV1(root, scope) {
		return result, ErrTaskConflict
	}
	claim, err := taskParallelPilotReadReceiptV1(root, modelPilotProbeClaimFileV1)
	if err != nil {
		return result, ErrTaskConflict
	}
	row := residentMiniMaxStrictProbeEvidenceV2{residentProbeVersion, review.Digest, residentDigest(claim), evidence, probe.outputs, [2]string{result.PhysicalRequests[0].BodySHA256, result.PhysicalRequests[1].BodySHA256}}
	raw, err := json.Marshal(row)
	if err != nil || writeResidentReceipt(root, residentMiniMaxStrictProbeReceiptV3, raw) != nil {
		return result, ErrTaskConflict
	}
	_, _, err = readResidentMiniMaxStrictProbeV2(scope, review, evidence)
	return result, err
}

// readResidentMiniMaxStrictProbeV2 拒绝旧通用完成、缺失和不明记录；只读原私有根和精确规范摘要。
func readResidentMiniMaxStrictProbeV2(scope TaskScope, review TaskParallelModelPilotProviderReviewV1, evidence string) (string, int, error) {
	root, err := os.OpenRoot(scope.StateDir)
	if err != nil {
		return "", 0, ErrTaskConflict
	}
	defer root.Close()
	if !taskParallelPilotProbeRootCurrentV1(root, scope) {
		return "", 0, ErrTaskConflict
	}
	claim, err := taskParallelPilotReadReceiptV1(root, modelPilotProbeClaimFileV1)
	expected, expectedErr := taskParallelPilotProbeClaimBytesV1(review)
	if err != nil || expectedErr != nil || !bytes.Equal(claim, expected) {
		return "", 0, ErrTaskConflict
	}
	raw, err := residentMiniMaxPrivateReceiptV1(root, residentMiniMaxStrictProbeReceiptV3)
	var proof residentMiniMaxStrictProbeEvidenceV2
	if err != nil || json.Unmarshal(raw, &proof) != nil || proof.Version != residentProbeVersion || proof.ReviewDigest != review.Digest || proof.ClaimSHA256 != residentDigest(claim) || proof.EvidenceFingerprint != evidence || !validResidentDigest(evidence) || !validResidentDigest(proof.LegBodySHA256[0]) || !validResidentDigest(proof.LegBodySHA256[1]) || proof.LegBodySHA256[0] == proof.LegBodySHA256[1] {
		return "", 0, ErrTaskConflict
	}
	canonical, err := json.Marshal(proof)
	if err != nil || !bytes.Equal(raw, canonical) || verifyResidentProbeSends(root, review, proof) != nil || !taskParallelPilotProbeRootCurrentV1(root, scope) {
		return "", 0, ErrTaskConflict
	}
	return residentDigest(raw), proof.Outputs[0] + proof.Outputs[1], nil
}
