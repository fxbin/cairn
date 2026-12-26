//go:build darwin

// [INPUT]: 两腿物理探测及其既有唯一持久保留，固定无副作用的 contract_probe 消息。
// [OUTPUT]: 专属严格探测证据；不匹配立即停，旧通用完成不能借作入场。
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
	residentMiniMaxStrictProbeReceiptV2 = "resident-minimax-probe-strict-v2.json"
	residentMiniMaxProbePromptV2        = "Call the contract_probe tool once with value set to 7, then reply with the single word: ok."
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
	err := p.client.Stream(ctx, req, func(e ports.ModelEvent) error {
		if done || len(e.ProtocolBlocks) != 0 {
			return ErrTaskConflict
		}
		switch e.Kind {
		case ports.TextDelta:
			if leg == 1 && strings.TrimSpace(e.Text) != "" || len(text)+len(e.Text) > 16 {
				return ErrTaskConflict
			}
			text += e.Text
		case ports.ToolCallEvent:
			if leg != 1 || call != nil || !residentMiniMaxProbeCallV2(e.ToolCall) {
				return ErrTaskConflict
			}
			c := *e.ToolCall
			c.Arguments = append(json.RawMessage(nil), c.Arguments...)
			call = &c
		case ports.UsageEvent:
			if usage != nil || e.Usage == nil || e.Usage.PromptTokens <= 0 || e.Usage.CompletionTokens <= 0 || e.Usage.CompletionTokens > p.maxOutput || e.Usage.TotalTokens-e.Usage.CompletionTokens != e.Usage.PromptTokens {
				return ErrTaskConflict
			}
			u := *e.Usage
			usage = &u
		case ports.Done:
			if e.StopReason != expectedStop {
				return ErrTaskConflict
			}
			done = true
		default:
			return ErrTaskConflict
		}
		return nil
	})
	if err != nil || ctx.Err() != nil || !done || usage == nil || leg == 1 && (call == nil || strings.TrimSpace(text) != "") || leg == 2 && (call != nil || text != "ok") {
		return ErrTaskConflict
	}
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
	LegBodySHA256       [2]string `json:"leg_body_sha256"`
}

// probeResidentMiniMaxStrictV2 使用原 transport / O_EXCL claim，但仅严格回合成功才写独立入场收据。
func (service Service) probeResidentMiniMaxStrictV2(ctx context.Context, scope TaskScope, review TaskParallelModelPilotProviderReviewV1, digest string) (TaskParallelModelPilotProbeV1, error) {
	result, err := service.checkTaskParallelModelPilotProviderSelectedV1(ctx, scope, review, digest, true, func(client ports.Provider) ports.Provider {
		return &residentMiniMaxStrictProbeProviderV2{client: client, model: review.Model, maxOutput: review.MaxOutputTokens}
	})
	if err != nil {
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
	row := residentMiniMaxStrictProbeEvidenceV2{2, review.Digest, residentDigest(claim), evidence, [2]string{result.PhysicalRequests[0].BodySHA256, result.PhysicalRequests[1].BodySHA256}}
	raw, err := json.Marshal(row)
	if err != nil || writeResidentReceipt(root, residentMiniMaxStrictProbeReceiptV2, raw) != nil || readResidentMiniMaxStrictProbeV2(scope, review, evidence) != nil {
		return result, ErrTaskConflict
	}
	return result, nil
}

// readResidentMiniMaxStrictProbeV2 拒绝旧通用完成、缺失和不明记录；只读原私有根和精确规范摘要。
func readResidentMiniMaxStrictProbeV2(scope TaskScope, review TaskParallelModelPilotProviderReviewV1, evidence string) error {
	root, err := os.OpenRoot(scope.StateDir)
	if err != nil {
		return ErrTaskConflict
	}
	defer root.Close()
	if !taskParallelPilotProbeRootCurrentV1(root, scope) {
		return ErrTaskConflict
	}
	claim, err := taskParallelPilotReadReceiptV1(root, modelPilotProbeClaimFileV1)
	expected, expectedErr := taskParallelPilotProbeClaimBytesV1(review)
	if err != nil || expectedErr != nil || !bytes.Equal(claim, expected) {
		return ErrTaskConflict
	}
	raw, err := residentMiniMaxPrivateReceiptV1(root, residentMiniMaxStrictProbeReceiptV2)
	var proof residentMiniMaxStrictProbeEvidenceV2
	if err != nil || json.Unmarshal(raw, &proof) != nil || proof.Version != 2 || proof.ReviewDigest != review.Digest || proof.ClaimSHA256 != residentDigest(claim) || proof.EvidenceFingerprint != evidence || !validResidentDigest(evidence) || !validResidentDigest(proof.LegBodySHA256[0]) || !validResidentDigest(proof.LegBodySHA256[1]) || proof.LegBodySHA256[0] == proof.LegBodySHA256[1] {
		return ErrTaskConflict
	}
	canonical, err := json.Marshal(proof)
	if err != nil || !bytes.Equal(raw, canonical) || !taskParallelPilotProbeRootCurrentV1(root, scope) {
		return ErrTaskConflict
	}
	return nil
}
