//go:build darwin

// [INPUT]: 驻留试点的原准入领取、固定请求体及前次实际输出。
// [OUTPUT]: 每次出网前的独占意图、冷读核对和 Worker 剩余额度检查。
// [POS]: 只收紧驻留试点。通用模型与其他试点沿用原预算。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"encoding/json"
	"os"
)

const residentProbeVersion = 3

// residentProbeSend 仅保留请求摘要和已花费的输出量，不记录正文或密钥。
type residentProbeSend struct {
	Review     string `json:"review_digest"`
	Ordinal    uint64 `json:"ordinal"`
	BodySHA256 string `json:"body_sha256"`
	Spent      int    `json:"spent_output_tokens"`
	MaxOutput  int    `json:"max_output_tokens"`
}

// residentWorkerFits 发送前按整次最大输出预留，避免改写已审阅的请求画像。
func residentWorkerFits(spent, limit int) bool {
	return limit == taskParallelDecisionThroughReviewMaxOutputV2 && spent >= int(taskParallelModelPilotProbeCapV1) && spent <= taskParallelDecisionThroughReviewAggregateOutputV2-limit
}

// residentProbeIntent 为两次探测生成独立的固定文件名与规范回执。
func residentProbeIntent(review TaskParallelModelPilotProviderReviewV1, ordinal uint64, spent int, digest string) (string, []byte, error) {
	const first = "resident-minimax-probe-send-1.json"
	const second = "resident-minimax-probe-send-2.json"
	name := first
	switch ordinal {
	case 1:
		if spent != 0 {
			return "", nil, ErrTaskConflict
		}
	case 2:
		if spent <= 0 || spent > review.MaxOutputTokens {
			return "", nil, ErrTaskConflict
		}
		name = second
	default:
		return "", nil, ErrTaskConflict
	}
	if !validResidentDigest(review.Digest) || !validResidentDigest(digest) || review.MaxOutputTokens != taskParallelDecisionThroughReviewMaxOutputV2 {
		return "", nil, ErrTaskConflict
	}
	raw, err := json.Marshal(residentProbeSend{review.Digest, ordinal, digest, spent, review.MaxOutputTokens})
	return name, raw, err
}

// residentProbeClaimMatches 从原目录重读本次准入领取，拒绝其他配置或历史记录。
func residentProbeClaimMatches(root *os.Root, review TaskParallelModelPilotProviderReviewV1) bool {
	claim, err := taskParallelPilotReadReceiptV1(root, modelPilotProbeClaimFileV1)
	expected, claimErr := taskParallelPilotProbeClaimBytesV1(review)
	return err == nil && claimErr == nil && bytes.Equal(claim, expected)
}

// reserveResidentProbeSend 在物理传输边界复查原领取。断电或发送结果未知时保留已占用的槽。
func reserveResidentProbeSend(root *os.Root, scope TaskScope, review TaskParallelModelPilotProviderReviewV1, ordinal uint64, outputs [2]int, body []byte) error {
	if !taskParallelPilotProbeRootCurrentV1(root, scope) {
		return ErrTaskConflict
	}
	var wire struct {
		MaxTokens int    `json:"max_tokens"`
		Model     string `json:"model"`
	}
	if json.Unmarshal(body, &wire) != nil || wire.MaxTokens != review.MaxOutputTokens || wire.Model != review.Model || outputs[1] != 0 {
		return ErrTaskConflict
	}
	if !residentProbeClaimMatches(root, review) {
		return ErrTaskConflict
	}
	name, raw, err := residentProbeIntent(review, ordinal, outputs[0], residentDigest(body))
	if err != nil || writeResidentReceipt(root, name, raw) != nil {
		return ErrTaskConflict
	}
	saved, err := residentMiniMaxPrivateReceiptV1(root, name)
	if err != nil || !bytes.Equal(saved, raw) || !taskParallelPilotProbeRootCurrentV1(root, scope) {
		return ErrTaskConflict
	}
	return nil
}

// verifyResidentProbeSends 将两次实际请求及输出量逐项与出网前保留核对。
func verifyResidentProbeSends(root *os.Root, review TaskParallelModelPilotProviderReviewV1, proof residentMiniMaxStrictProbeEvidenceV2) error {
	spent := 0
	for i, n := range proof.Outputs {
		if n <= 0 || n > review.MaxOutputTokens {
			return ErrTaskConflict
		}
		name, want, err := residentProbeIntent(review, uint64(i+1), spent, proof.LegBodySHA256[i])
		if err != nil {
			return ErrTaskConflict
		}
		raw, err := residentMiniMaxPrivateReceiptV1(root, name)
		if err != nil || !bytes.Equal(raw, want) {
			return ErrTaskConflict
		}
		spent += n
	}
	return nil
}
