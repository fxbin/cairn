// [INPUT]: 已预约的前台双根排练和其中一根实际结束的本机文本结果。
// [OUTPUT]: 绑定原预约的逐根摘要回执，不持久化正文、不证明整波完成。
// [POS]: 与既有双根预约共用私有账本；仅作观察，不参与派发及人审。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
)

// BuilderFixedRootOutput 仅显示有持久回执的本机根产出摘要。
type BuilderFixedRootOutput struct {
	NodeID       string `json:"node_id"`
	OutputDigest string `json:"output_digest"`
}

type builderFixedRootRecord struct {
	StartDigest string                 `json:"start_digest"`
	Output      BuilderFixedRootOutput `json:"output"`
}

func builderFixedRootRecordKind(index int) string {
	return fmt.Sprintf("root%d", index)
}

func builderFixedRootOutputDigest(text []byte) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256(text))
}

// writeBuilderFixedRootOutput 不改变预约或重发；一个根至多写一次对应的摘要。
func writeBuilderFixedRootOutput(ctx context.Context, store *workflowsqlite.ScheduleContinuationStore, start BuilderFixedPairReceipt, startDigest string, index int, row builderAgentRootResult) error {
	if row.NodeID != start.Roots[index] || row.Reason != "" || !validBuilderAgentRootText(string(row.Text), builderAgentRootTextLimit) {
		return ErrStateCorrupt
	}
	kind := builderFixedRootRecordKind(index)
	root := builderFixedRootRecord{StartDigest: startDigest, Output: BuilderFixedRootOutput{NodeID: row.NodeID, OutputDigest: builderFixedRootOutputDigest(row.Text)}}
	digest, body, err := builderFixedPairDigest(kind, root)
	if err != nil {
		return err
	}
	commit, cancel := context.WithTimeout(context.WithoutCancel(ctx), builderFixedPairCommitTimeout)
	defer cancel()
	return store.InsertOnce(commit, kind+":"+start.LaunchID, workflowsqlite.ScheduleContinuationRecord{Body: body, Digest: digest, ConfirmedAt: start.ReservedAt})
}

func validateBuilderFixedRootOutput(record workflowsqlite.ScheduleContinuationRecord, start BuilderFixedPairReceipt, startDigest string, index int) (BuilderFixedRootOutput, error) {
	var root builderFixedRootRecord
	if json.Unmarshal(record.Body, &root) != nil || root.StartDigest != startDigest ||
		root.Output.NodeID != start.Roots[index] || !validBuilderReceiptDigest(root.Output.OutputDigest) ||
		record.RevokedAt != nil || !record.ConfirmedAt.Equal(start.ReservedAt) {
		return BuilderFixedRootOutput{}, ErrStateCorrupt
	}
	digest, body, err := builderFixedPairDigest(builderFixedRootRecordKind(index), root)
	if err != nil || digest != record.Digest || !bytes.Equal(body, record.Body) {
		return BuilderFixedRootOutput{}, ErrStateCorrupt
	}
	return root.Output, nil
}
