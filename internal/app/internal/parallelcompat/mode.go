// [INPUT]: 工作流保留前缀、各代原始制品及第二项的创建事实。
// [OUTPUT]: 选择已有的回放协议，或拒绝损坏及混合的输入。
// [POS]: 仅选择读取路径。完整性复核与写入仍由工作流存储负责。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Package parallelcompat 隔离普通双根、批次第一项和第二项的回放边界。
// Author: fxbin
package parallelcompat

import (
	"encoding/hex"
	"errors"
	"strings"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// ErrArtifacts 表示现有证据不能用于所选世代。
var ErrArtifacts = errors.New("incompatible parallel workflow artifacts")

// Artifacts 是各世代按需提供的冻结原字节。
// 此纯合同不执行制品 IO，也不将输入的声明视为真实历史或准备授权。
type Artifacts struct {
	DefinitionJSON    []byte
	BatchPlanJSON     []byte
	SourceReceiptJSON []byte
	MaterialJSON      []byte
}

// Mode 先识别第二项保留子域，绝不降级成旧模式或接受混合制品。
func Mode(id workflow.ID, a Artifacts) (string, error) {
	if len(a.DefinitionJSON) == 0 {
		return "", ErrArtifacts
	}
	if workflow.IsTaskParallelBatchSecondWorkflowIDV2(id) {
		suffix := strings.TrimPrefix(string(id), workflow.TaskParallelBatchSecondWorkflowIDPrefixV2)
		raw, err := hex.DecodeString(suffix)
		if err != nil || len(raw) != 32 || hex.EncodeToString(raw) != suffix || suffix == workflow.GenesisHash ||
			len(a.BatchPlanJSON) == 0 || len(a.SourceReceiptJSON) == 0 || len(a.MaterialJSON) == 0 {
			return "", ErrArtifacts
		}
		return workflow.TaskParallelBatchSecondModeV2, nil
	}
	if len(a.SourceReceiptJSON) != 0 || len(a.MaterialJSON) != 0 {
		return "", ErrArtifacts
	}
	if workflow.IsTaskParallelBatchWorkflowIDV1(id) {
		if len(a.BatchPlanJSON) == 0 {
			return "", ErrArtifacts
		}
		return workflow.TaskParallelBatchModeV1, nil
	}
	if !workflow.IsTaskParallelWorkflowIDV2(id) || len(a.BatchPlanJSON) != 0 {
		return "", task.ErrConflict
	}
	return workflow.TaskParallelPlanMode, nil
}

// SecondIdentity 严格从第二项的原创建事件恢复身份，不从前序任务补值。
func SecondIdentity(s *workflow.TaskParallelBatchSecondSnapshotV2) workflow.TaskParallelBatchSecondIdentityV2 {
	p, b := s.Created, s.Created.Batch
	return workflow.TaskParallelBatchSecondIdentityV2{WorkspaceHash: s.WorkspaceHash, TaskID: p.TaskID, AuthorizedRevision: p.AuthorizedRevision,
		BatchPlanRef: b.BatchPlanRef, BatchPlanDomainDigest: b.BatchPlanDomainDigest, Ordinal: b.Ordinal, ReviewedPlanDigest: p.ReviewedPlanDigest,
		Definition: p.Definition, ConfigFingerprint: p.BaseConfigFingerprint, TargetPinDigest: b.TargetPinDigest, RowCap: b.RowCap, TotalCap: b.TotalCap, Source: b.Source}
}
