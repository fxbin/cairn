// [INPUT]: 专属 schema4 原事件与冻结定义/批计划/前序来源/材料四份原字节。
// [OUTPUT]: 私有类型分离的声明投影及精确链头和共有绑定、结算、收束的 schema4 CAS 适配。
// [POS]: 不创建或领取、不决定人门、不证明 Task 已挂接或来源真实；未连接实际运行、恢复或公开状态。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/domain"
)

// taskParallelExecutionStateFromSecondV2 只桥接专属领域投影，不构造旧 Snapshot 或改变创建模式。
func taskParallelExecutionStateFromSecondV2(s *workflow.TaskParallelBatchSecondSnapshotV2) *taskParallelExecutionStateV1 {
	if s == nil {
		return nil
	}
	out := &taskParallelExecutionStateV1{
		WorkflowID: s.WorkflowID, WorkspaceHash: s.WorkspaceHash, Created: s.Created.TaskParallelCreatedPayloadV2,
		HeadSeq: s.HeadSeq, HeadHash: s.HeadHash, Nodes: s.Nodes, ReadyNodes: s.ReadyNodes,
		HumanReview: s.HumanReview, RootObservation: s.RootObservation,
		Finished: s.Finished, FinishState: s.FinishState, FinishReason: s.FinishReason, second: s,
	}
	if !out.validSecondV2() {
		return nil
	}
	return out
}

// validSecondV2 仅核声明桥的世代、身份及原事实一致；真正完整重放由专属 Store 和原四制品负责。
// 不能替代旧 valid()，也不能代替未来实际挂接、历史来源、Journal 和工作区核验。
func (s *taskParallelExecutionStateV1) validSecondV2() bool {
	if s == nil || s.second == nil || s.v2 != nil || s.batch != nil {
		return false
	}
	v := s.second
	if !workflow.IsTaskParallelBatchSecondWorkflowIDV2(s.WorkflowID) || s.Created.PlanMode != workflow.TaskParallelBatchSecondModeV2 ||
		v.Created.Batch.Version != 2 || v.Created.Batch.Ordinal != 2 ||
		s.WorkflowID != v.WorkflowID || s.WorkspaceHash != v.WorkspaceHash || s.Created != v.Created.TaskParallelCreatedPayloadV2 ||
		s.HeadSeq == 0 || s.HeadSeq != v.HeadSeq || s.HeadHash == "" || s.HeadHash == workflow.GenesisHash || s.HeadHash != v.HeadHash ||
		s.HumanReview != v.HumanReview || s.RootObservation != v.RootObservation ||
		s.Finished != v.Finished || s.FinishState != v.FinishState || s.FinishReason != v.FinishReason ||
		!reflect.DeepEqual(s.Nodes, v.Nodes) || !reflect.DeepEqual(s.ReadyNodes, v.ReadyNodes) {
		return false
	}
	wid, err := workflow.TaskParallelBatchSecondWorkflowIDV2(taskParallelBatchSecondIdentityFromCreatedV2(v))
	digest, digestErr := workflow.TaskParallelBatchSecondExecutionDigestV2(v.WorkflowID, v.WorkspaceHash, v.Created)
	return err == nil && digestErr == nil && wid == v.WorkflowID && digest == v.Created.ExecutionDigest
}

// taskParallelExecutionLedgerModeV2 先识别第二项保留子域，绝不降级成旧模式或接受混合制品。
func taskParallelExecutionLedgerModeV2(id workflow.ID, a taskParallelBatchSecondArtifactsV2) (string, error) {
	if len(a.DefinitionJSON) == 0 {
		return "", ErrStateCorrupt
	}
	if workflow.IsTaskParallelBatchSecondWorkflowIDV2(id) {
		suffix := strings.TrimPrefix(string(id), workflow.TaskParallelBatchSecondWorkflowIDPrefixV2)
		raw, err := hex.DecodeString(suffix)
		if err != nil || len(raw) != 32 || hex.EncodeToString(raw) != suffix || suffix == workflow.GenesisHash ||
			len(a.BatchPlanJSON) == 0 || len(a.SourceReceiptJSON) == 0 || len(a.MaterialJSON) == 0 {
			return "", ErrStateCorrupt
		}
		return workflow.TaskParallelBatchSecondModeV2, nil
	}
	if len(a.SourceReceiptJSON) != 0 || len(a.MaterialJSON) != 0 {
		return "", ErrStateCorrupt
	}
	if workflow.IsTaskParallelBatchWorkflowIDV1(id) {
		if len(a.BatchPlanJSON) == 0 {
			return "", ErrStateCorrupt
		}
		return workflow.TaskParallelBatchModeV1, nil
	}
	if !workflow.IsTaskParallelWorkflowIDV2(id) || len(a.BatchPlanJSON) != 0 {
		return "", ErrTaskConflict
	}
	return workflow.TaskParallelPlanMode, nil
}

// readTaskParallelExecutionLedgerV2 是私有显式世代分流；旧模式继续原入口，第二项完整原链由 schema4 Store 核验。
// 仅领域声明可读不表示真实已挂接、可执行或已接受。
func readTaskParallelExecutionLedgerV2(ctx context.Context, store *workflowsqlite.Store, id workflow.ID, a taskParallelBatchSecondArtifactsV2) (taskParallelExecutionReadV1, error) {
	mode, err := taskParallelExecutionLedgerModeV2(id, a)
	if err != nil {
		return taskParallelExecutionReadV1{}, err
	}
	if store == nil {
		return taskParallelExecutionReadV1{}, ErrStateCorrupt
	}
	if mode != workflow.TaskParallelBatchSecondModeV2 {
		return readTaskParallelExecutionLedgerV1(ctx, store, id, a.DefinitionJSON, a.BatchPlanJSON)
	}
	r, err := store.ReadTaskParallelBatchSecondV2(ctx, id, a.DefinitionJSON, a.BatchPlanJSON, a.SourceReceiptJSON, a.MaterialJSON)
	if err != nil {
		return taskParallelExecutionReadV1{}, err
	}
	s := taskParallelExecutionStateFromSecondV2(r.Snapshot)
	if !s.validSecondV2() || s.WorkflowID != id {
		return taskParallelExecutionReadV1{}, ErrStateCorrupt
	}
	return taskParallelExecutionReadV1{Events: r.Events, Snapshot: s}, nil
}

// taskParallelBatchSecondAppendV2 固定已核原前缀头与新的专属载荷；不包含创建、领取或人门。
type taskParallelBatchSecondAppendV2 struct {
	Head workflowsqlite.TaskParallelHeadV2
	Kind workflow.EventType
	Raw  json.RawMessage
}

// prepareTaskParallelBatchSecondAppendV2 是纯声明适配：从原四制品完整重放输入前缀，再映射共有载荷。
// 在真正 append 时，Store 仍须核当前链头、完整候选转换及全局领取保留；此处不授予实际绑定或结算权。
func prepareTaskParallelBatchSecondAppendV2(r taskParallelExecutionReadV1, a taskParallelBatchSecondArtifactsV2, kind workflow.EventType, payload any) (taskParallelBatchSecondAppendV2, error) {
	s := r.Snapshot
	if !s.validSecondV2() || s.Finished {
		return taskParallelBatchSecondAppendV2{}, ErrStateCorrupt
	}
	mode, err := taskParallelExecutionLedgerModeV2(s.WorkflowID, a)
	if err != nil || mode != workflow.TaskParallelBatchSecondModeV2 {
		return taskParallelBatchSecondAppendV2{}, errors.Join(ErrStateCorrupt, err)
	}
	original, err := workflow.ProjectTaskParallelBatchSecondV2(r.Events, a.DefinitionJSON, a.BatchPlanJSON, a.SourceReceiptJSON, a.MaterialJSON)
	if err != nil || !reflect.DeepEqual(original, s.second) {
		return taskParallelBatchSecondAppendV2{}, errors.Join(ErrStateCorrupt, err)
	}
	digest := original.Created.ExecutionDigest
	claimFor := func(step string, attempt int, runID domain.RunID, hash string) (workflow.TaskParallelNodeV2, bool) {
		for _, n := range original.Nodes {
			if n.ID == step && n.Claim != nil && n.Claim.StepID == step && n.Claim.Attempt == attempt && n.Claim.RunID == runID && n.ClaimEventHash == hash {
				return n, true
			}
		}
		return workflow.TaskParallelNodeV2{}, false
	}
	var wrapped any
	switch kind {
	case workflow.TaskParallelRunBoundV2:
		p, ok := payload.(workflow.TaskParallelBoundPayloadV2)
		n, matched := claimFor(p.StepID, p.Attempt, p.RunID, p.ClaimEventHash)
		if !ok || !matched || n.State != workflow.TaskParallelClaimedV2 || n.Claim.CreationEventID != p.CreationEventID ||
			n.Claim.SessionID != p.SessionID || n.Claim.ConfigFingerprint != p.ConfigFingerprint || p.WorkspaceHash != s.WorkspaceHash {
			return taskParallelBatchSecondAppendV2{}, ErrTaskConflict
		}
		kind, wrapped = workflow.TaskParallelBatchSecondRunBoundV2, workflow.TaskParallelBatchSecondBoundPayloadV2{TaskParallelBoundPayloadV2: p, ExecutionDigest: digest}
	case workflow.TaskParallelAttemptObservedV2:
		p, ok := payload.(workflow.TaskParallelObservedPayloadV2)
		n, matched := claimFor(p.StepID, p.Attempt, p.RunID, p.ClaimEventHash)
		if !ok || !matched || (n.State != workflow.TaskParallelBoundV2 && n.State != workflow.TaskParallelUncertainV2) || n.CreationAnchor == nil {
			return taskParallelBatchSecondAppendV2{}, ErrTaskConflict
		}
		kind, wrapped = workflow.TaskParallelBatchSecondAttemptObservedV2, workflow.TaskParallelBatchSecondObservedPayloadV2{TaskParallelObservedPayloadV2: p, ExecutionDigest: digest}
	case workflow.TaskParallelFinishedV2:
		p, ok := payload.(workflow.TaskParallelFinishedPayloadV2)
		if !ok {
			return taskParallelBatchSecondAppendV2{}, ErrTaskConflict
		}
		kind, wrapped = workflow.TaskParallelBatchSecondFinishedV2, workflow.TaskParallelBatchSecondFinishedPayloadV2{TaskParallelFinishedPayloadV2: p, ExecutionDigest: digest}
	default:
		return taskParallelBatchSecondAppendV2{}, ErrTaskConflict
	}
	raw, err := workflow.EncodeTaskParallelPayloadV2(wrapped)
	if err != nil {
		return taskParallelBatchSecondAppendV2{}, err
	}
	return taskParallelBatchSecondAppendV2{Head: taskParallelExecutionHeadV1(s), Kind: kind, Raw: raw}, nil
}

// appendTaskParallelBatchSecondExecutionV2 保留原尝试回执（含不确定提交），不自动重试或补建。
// 目前不接任何实际调用方；未来调用必须先验证真实 Task、来源、租约与 Run Journal。
func appendTaskParallelBatchSecondExecutionV2(ctx context.Context, store *workflowsqlite.Store, r taskParallelExecutionReadV1, a taskParallelBatchSecondArtifactsV2, kind workflow.EventType, payload any) (workflowsqlite.TaskParallelAppendReceiptV2, error) {
	prepared, err := prepareTaskParallelBatchSecondAppendV2(r, a, kind, payload)
	if err != nil {
		return workflowsqlite.TaskParallelAppendReceiptV2{}, err
	}
	if store == nil {
		return workflowsqlite.TaskParallelAppendReceiptV2{}, ErrStateCorrupt
	}
	s := r.Snapshot
	receipt, err := store.AppendTaskParallelBatchSecondV2(ctx, prepared.Head, workflow.EventDraft{
		WorkflowID: s.WorkflowID, WorkspaceHash: s.WorkspaceHash, Type: prepared.Kind, OccurredAt: time.Now().UTC(), Payload: prepared.Raw,
	}, domain.NewID("wfe"), a.DefinitionJSON, a.BatchPlanJSON, a.SourceReceiptJSON, a.MaterialJSON)
	if err != nil {
		return receipt, err
	}
	if !receipt.Confirmed {
		return receipt, workflowsqlite.ErrTaskParallelCommitUnconfirmedV2
	}
	return receipt, nil
}
