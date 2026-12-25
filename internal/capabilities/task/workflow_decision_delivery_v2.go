// [INPUT]: 原普通本地任务、确切显式独立 schema6 执行绑定与下一修订。
// [OUTPUT]: 仅一次准备 schema1→4 与一次原创建后的专属挂接，不允许普通迁移。
// [POS]: 纯 Task 领域；调用方在原锁内核验真实计划、Host 和实例。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package task

import (
	"encoding/hex"
	"math"
	"reflect"
	"strings"
)

const (
	WorkerDecisionDeliverySchemaVersionV2                              = 4
	WorkerDecisionDeliveryBindingModeV2                                = "task-parallel-decision-through-review-v2"
	workerDecisionDeliveryPrefixV2                                     = "wf_task_parallel_v2_decision_through_review_v2_"
	WorkerDecisionDeliveryCASPrepareV2    GoalParallelBatchCASActionV1 = "prepare_decision_delivery_v2"
	WorkerDecisionDeliveryCASAttachV2     GoalParallelBatchCASActionV1 = "attach_decision_delivery_v2"
)

// WorkerDecisionDeliveryBindingV2 将明确隔离执行固定在原任务、目标、配置和审阅的真实坐标，不能自行授权。
type WorkerDecisionDeliveryBindingV2 struct {
	Version                 int    `json:"version"`
	GoalID                  ID     `json:"goal_id"`
	GoalRevision            uint64 `json:"goal_revision"`
	GoalSequenceDigest      string `json:"goal_sequence_digest"`
	StateScopeHash          string `json:"state_scope_hash"`
	ProviderReviewDigest    string `json:"provider_review_digest"`
	HandoffSHA256           string `json:"handoff_sha256"`
	PreparationReviewDigest string `json:"preparation_review_digest"`
	AcceptanceDigest        string `json:"acceptance_digest"`
	DispatchCap             uint64 `json:"dispatch_cap"`
}

// HasWorkerDecisionDeliveryV2 拒绝保留模式/前缀或残缺新信封进入普通旧路。
func (b *WorkflowBinding) HasWorkerDecisionDeliveryV2() bool {
	return b != nil && (b.DecisionThroughReview != nil || b.PlanMode == WorkerDecisionDeliveryBindingModeV2 || strings.HasPrefix(b.WorkflowID, workerDecisionDeliveryPrefixV2))
}

// ValidateWorkerDecisionDeliveryV2 仅校验已冻结声明形状，App 须独立重读原制品和实例。
func (b *WorkflowBinding) ValidateWorkerDecisionDeliveryV2() error {
	if b == nil || !b.HasWorkerDecisionDeliveryV2() {
		return nil
	}
	d := b.DecisionThroughReview
	if d == nil || b.PlanMode != WorkerDecisionDeliveryBindingModeV2 || b.GoalParallelBatch != nil || b.DecisionDelivery != nil || d.Version != 2 || d.DispatchCap != 6 || d.GoalRevision == 0 || d.GoalRevision > math.MaxInt64 || !strings.HasPrefix(string(d.GoalID), "task_") || len(d.GoalID) <= 5 || len(d.GoalID) > 128 || b.MaxModelRequests != 6 ||
		b.AuthorizedRevision == 0 || b.AuthorizedRevision > math.MaxInt64-2 || b.DefinitionRevision == 0 || b.DefinitionRevision > math.MaxInt64 || !strings.HasPrefix(b.DefinitionID, "wfl_task_parallel_v2_plan_task_") || len(b.DefinitionID) > 128 ||
		b.DefinitionArtifact.Bytes <= 0 || b.DefinitionArtifact.Bytes > 512*1024 || b.DefinitionArtifact.MediaType != "application/json" || b.DefinitionArtifact.TruncatedPreview != "" || b.ReworkAttempts != 0 || b.RecurringSeriesID != "" || b.RecurringSlotIndex != 0 ||
		b.PreparedGoalSequenceDigest != d.GoalSequenceDigest || (b.Attached && b.GoalSequenceDigest != d.GoalSequenceDigest) || (!b.Attached && b.GoalSequenceDigest != "") {
		return ErrConflict
	}
	tail, ok := strings.CutPrefix(b.WorkflowID, workerDecisionDeliveryPrefixV2)
	raw, err := hex.DecodeString(tail)
	if !ok || err != nil || len(raw) != 32 || hex.EncodeToString(raw) != tail || strings.Trim(tail, "0") == "" {
		return ErrConflict
	}
	for _, x := range []string{d.GoalSequenceDigest, d.StateScopeHash, d.ProviderReviewDigest, d.HandoffSHA256, d.PreparationReviewDigest, d.AcceptanceDigest, b.DefinitionArtifact.SHA256, b.ConfigFingerprint, b.ReviewedPlanDigest} {
		if !validGoalParallelBatchDigestV1(x) {
			return ErrConflict
		}
	}
	return nil
}
func validateWorkerDecisionDeliveryTaskV2(t Task) error {
	b := t.WorkflowBinding
	if t.hasWorkerDecisionThroughReviewAcceptanceV1() || t.SchemaVersion != WorkerDecisionDeliverySchemaVersionV2 || !b.HasWorkerDecisionDeliveryV2() || b.ValidateWorkerDecisionDeliveryV2() != nil || t.Definition.IssueSource != nil || t.State != Active || t.Completion != nil || t.Definition.AcceptanceDigest != b.DecisionThroughReview.AcceptanceDigest ||
		t.ID == b.DecisionThroughReview.GoalID || b.DefinitionID != "wfl_task_parallel_v2_plan_"+string(t.ID) || t.Revision != b.AuthorizedRevision+1 && t.Revision != b.AuthorizedRevision+2 || b.Attached != (t.Revision == b.AuthorizedRevision+2) {
		return ErrConflict
	}
	return nil
}

// PrepareWorkerDecisionDeliveryV2 仅由显式受审新模式入口使用；旧程序将拒绝新 schema4 而非丢弃字段。
func (t *Task) PrepareWorkerDecisionDeliveryV2(b WorkflowBinding) error {
	if t.hasWorkerDecisionThroughReviewAcceptanceV1() || t.SchemaVersion != SchemaVersion || t.Definition.IssueSource != nil || t.State != Active || t.Completion != nil || t.WorkflowBinding != nil || !b.HasWorkerDecisionDeliveryV2() || b.ValidateWorkerDecisionDeliveryV2() != nil || b.AuthorizedRevision != t.Revision || b.Attached || b.DecisionThroughReview.GoalID == t.ID || b.DecisionThroughReview.AcceptanceDigest != t.Definition.AcceptanceDigest || b.DefinitionID != "wfl_task_parallel_v2_plan_"+string(t.ID) {
		return ErrConflict
	}
	copyBinding := b
	value := *b.DecisionThroughReview
	copyBinding.DecisionThroughReview = &value
	t.SchemaVersion = WorkerDecisionDeliverySchemaVersionV2
	t.WorkflowBinding = &copyBinding
	return nil
}

// AttachWorkerDecisionDeliveryV2 仅在原已准备版本及精确新模式身份上挂接。
func (t *Task) AttachWorkerDecisionDeliveryV2(wid, sequence string) error {
	if validateWorkerDecisionDeliveryTaskV2(*t) != nil || t.WorkflowBinding.Attached || t.WorkflowBinding.WorkflowID != wid || t.WorkflowBinding.PreparedGoalSequenceDigest != sequence {
		return ErrConflict
	}
	b := *t.WorkflowBinding
	b.Attached = true
	b.GoalSequenceDigest = sequence
	t.WorkflowBinding = &b
	return nil
}

func validateWorkerDecisionDeliveryTransitionV2(prior, next Task, assigned bool, action GoalParallelBatchCASActionV1) error {
	if assigned || prior.ID != next.ID || prior.WorkspaceHash != next.WorkspaceHash || prior.Revision+1 != next.Revision || !reflect.DeepEqual(prior.Definition, next.Definition) || !reflect.DeepEqual(prior.Progress, next.Progress) || prior.State != Active || prior.Completion != nil || prior.ValidateSchema() != nil || validateWorkerDecisionDeliveryTaskV2(next) != nil {
		return ErrConflict
	}
	switch action {
	case WorkerDecisionDeliveryCASPrepareV2:
		if prior.SchemaVersion != SchemaVersion || prior.Definition.IssueSource != nil || prior.WorkflowBinding != nil || next.WorkflowBinding.Attached || next.WorkflowBinding.AuthorizedRevision != prior.Revision {
			return ErrConflict
		}
	case WorkerDecisionDeliveryCASAttachV2:
		if prior.SchemaVersion != WorkerDecisionDeliverySchemaVersionV2 || !prior.WorkflowBinding.HasWorkerDecisionDeliveryV2() || prior.WorkflowBinding.Attached || !next.WorkflowBinding.Attached {
			return ErrConflict
		}
		expected := *prior.WorkflowBinding
		expected.Attached = true
		expected.GoalSequenceDigest = expected.PreparedGoalSequenceDigest
		if !reflect.DeepEqual(&expected, next.WorkflowBinding) {
			return ErrConflict
		}
	default:
		return ErrConflict
	}
	return nil
}
