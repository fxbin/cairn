// [INPUT]: 已独立核对的冻结范围、门状态、三次成功尝试及六个日志制品引用。
// [OUTPUT]: 有界、规范制品组成的离线一致性摘要，不证明观测来源或授予权限。
// [POS]: App 私有读口；不采集、不写入、不接入运行或恢复。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/fxbin/cairn/internal/contract"
)

const projectedReceiptArtifactVersion = "projected-phase-artifact-v1"

// projectedReceiptArtifact 描述一份不包含自身摘要的规范制品。
type projectedReceiptArtifact struct {
	Version          string                `json:"version"`
	Scope            projectedReceiptScope `json:"scope"`
	Role             string                `json:"role"`
	Edge             string                `json:"edge"`
	RunID            string                `json:"run_id"`
	CreationEventID  string                `json:"creation_event_id"`
	Attempt          int                   `json:"attempt"`
	WorkflowStartSeq uint64                `json:"workflow_start_seq"`
	RunSeq           uint64                `json:"run_seq"`
	Observation      string                `json:"observation"`
	PreviousSHA      string                `json:"previous_sha256"`
	Acquisition      string                `json:"acquisition"`
}

// projectedReceiptArtifactReader 定义不写入制品的有界读口。
type projectedReceiptArtifactReader interface {
	OpenBounded(contract.Ref, int64) ([]byte, error)
}

// checkProjectedReceiptArtifacts 仅读取按预期视图及精确日志位置独立核对的六份引用。
// 可信调用者须从同一已验证上下文取得视图及冻结范围，不能从待核对的证据中反推。
// 此核对不认证观测来源或采集标签。
func checkProjectedReceiptArtifacts(reader projectedReceiptArtifactReader, scope projectedReceiptScope,
	gate projectedReceiptGate, steps [3]projectedReceiptAttempt, refs [3][2]projectedReceiptRef,
) (string, error) {
	if reader == nil || !validProjectedReceiptScope(scope) {
		return "", errProjectedPhaseReceipts
	}
	seen := map[string]bool{scope.BaselineSHA: true}
	for _, pair := range refs {
		for _, ref := range pair {
			if !validProjectedReceiptSHA(ref.SHA) || ref.Bytes < 1 || ref.Bytes > projectedReceiptMaxBytes || seen[ref.SHA] {
				return "", errProjectedPhaseReceipts
			}
			seen[ref.SHA] = true
		}
	}
	var pairs [3]projectedReceiptPair
	for i, pair := range refs {
		pre, err := readProjectedReceiptArtifact(reader, pair[0])
		if err != nil {
			return "", err
		}
		post, err := readProjectedReceiptArtifact(reader, pair[1])
		if err != nil {
			return "", err
		}
		pairs[i] = projectedReceiptPair{Pre: &pre, Post: &post}
	}
	return projectedReceiptsDigest(scope, gate, steps, pairs)
}

// readProjectedReceiptArtifact 核对单份制品的长度、摘要、版本及规范编码。
func readProjectedReceiptArtifact(reader projectedReceiptArtifactReader, ref projectedReceiptRef) (projectedPhaseReceipt, error) {
	if reader == nil || !validProjectedReceiptSHA(ref.SHA) || ref.Bytes < 1 || ref.Bytes > projectedReceiptMaxBytes {
		return projectedPhaseReceipt{}, errProjectedPhaseReceipts
	}
	// 把读取限制为声明的大小；这里独立复核内容摘要，不依赖具体适配器的承诺。
	raw, err := reader.OpenBounded(contract.Ref{SHA256: ref.SHA, Bytes: int64(ref.Bytes)}, int64(ref.Bytes))
	if err != nil || len(raw) != ref.Bytes || ref.SHA != fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) {
		return projectedPhaseReceipt{}, errProjectedPhaseReceipts
	}
	var wire projectedReceiptArtifact
	if json.Unmarshal(raw, &wire) != nil || wire.Version != projectedReceiptArtifactVersion {
		return projectedPhaseReceipt{}, errProjectedPhaseReceipts
	}
	canonical, err := contract.EncodeRedactedJSON(wire)
	if err != nil || !bytes.Equal(raw, canonical) {
		return projectedPhaseReceipt{}, errProjectedPhaseReceipts
	}
	return projectedPhaseReceipt{
		Scope: wire.Scope, Role: wire.Role, Edge: wire.Edge, RunID: wire.RunID,
		CreationEventID: wire.CreationEventID, Attempt: wire.Attempt,
		WorkflowStartSeq: wire.WorkflowStartSeq, RunSeq: wire.RunSeq,
		Observation: wire.Observation, PreviousSHA: wire.PreviousSHA,
		Ref: ref, Acquisition: wire.Acquisition,
	}, nil
}
