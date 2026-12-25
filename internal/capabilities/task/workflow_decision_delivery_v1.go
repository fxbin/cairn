// [INPUT]: 原普通本地任务、确切显式独立 schema5 执行绑定与下一修订。
// [OUTPUT]: 仅一次准备 schema1→3 与一次原创建后的专属挂接，不允许普通迁移。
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
	WorkerDecisionDeliverySchemaVersionV1                              = 3
	WorkerDecisionDeliveryBindingModeV1                                = "task-parallel-decision-v1"
	workerDecisionDeliveryPrefixV1                                     = "wf_task_parallel_v2_decision_v1_"
	WorkerDecisionDeliveryCASPrepareV1    GoalParallelBatchCASActionV1 = "prepare_decision_delivery_v1"
	WorkerDecisionDeliveryCASAttachV1     GoalParallelBatchCASActionV1 = "attach_decision_delivery_v1"
)

// WorkerDecisionDeliveryBindingV1 将明确隔离执行固定在原任务、目标、配置和审阅的真实坐标，不能自行授权。
type WorkerDecisionDeliveryBindingV1 struct {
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

// HasWorkerDecisionDeliveryV1 拒绝保留模式/前缀或残缺新信封进入普通旧路。
func (b *WorkflowBinding) HasWorkerDecisionDeliveryV1() bool {
	return b != nil && (b.DecisionDelivery != nil || b.PlanMode == WorkerDecisionDeliveryBindingModeV1 || strings.HasPrefix(b.WorkflowID, workerDecisionDeliveryPrefixV1))
}

// ValidateWorkerDecisionDeliveryV1 仅校验已冻结声明形状，App 须独立重读原制品和实例。
func (b *WorkflowBinding) ValidateWorkerDecisionDeliveryV1() error {
	if b == nil || !b.HasWorkerDecisionDeliveryV1() {
		return nil
	}
	d := b.DecisionDelivery
	if d == nil || b.PlanMode != WorkerDecisionDeliveryBindingModeV1 || b.GoalParallelBatch != nil || d.Version != 1 || d.DispatchCap != 3 || d.GoalRevision == 0 || d.GoalRevision > math.MaxInt64 || !strings.HasPrefix(string(d.GoalID), "task_") || len(d.GoalID) <= 5 || len(d.GoalID) > 128 || b.MaxModelRequests != 4 ||
		b.AuthorizedRevision == 0 || b.AuthorizedRevision > math.MaxInt64-2 || b.DefinitionRevision == 0 || b.DefinitionRevision > math.MaxInt64 || !strings.HasPrefix(b.DefinitionID, "wfl_task_parallel_v2_plan_task_") || len(b.DefinitionID) > 128 ||
		b.DefinitionArtifact.Bytes <= 0 || b.DefinitionArtifact.Bytes > 512*1024 || b.DefinitionArtifact.MediaType != "application/json" || b.DefinitionArtifact.TruncatedPreview != "" || b.ReworkAttempts != 0 || b.RecurringSeriesID != "" || b.RecurringSlotIndex != 0 ||
		b.PreparedGoalSequenceDigest != d.GoalSequenceDigest || (b.Attached && b.GoalSequenceDigest != d.GoalSequenceDigest) || (!b.Attached && b.GoalSequenceDigest != "") {
		return ErrConflict
	}
	tail, ok := strings.CutPrefix(b.WorkflowID, workerDecisionDeliveryPrefixV1)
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
func validateWorkerDecisionDeliveryTaskV1(t Task) error {
	b := t.WorkflowBinding
	if t.SchemaVersion != WorkerDecisionDeliverySchemaVersionV1 || !b.HasWorkerDecisionDeliveryV1() || b.ValidateWorkerDecisionDeliveryV1() != nil || t.Definition.IssueSource != nil || t.State != Active || t.Completion != nil || t.Definition.AcceptanceDigest != b.DecisionDelivery.AcceptanceDigest ||
		t.ID == b.DecisionDelivery.GoalID || b.DefinitionID != "wfl_task_parallel_v2_plan_"+string(t.ID) || t.Revision != b.AuthorizedRevision+1 && t.Revision != b.AuthorizedRevision+2 || b.Attached != (t.Revision == b.AuthorizedRevision+2) {
		return ErrConflict
	}
	return nil
}

// PrepareWorkerDecisionDeliveryV1 仅由显式受审新模式入口使用；旧程序将拒绝新 schema3 而非丢弃字段。
func (t *Task) PrepareWorkerDecisionDeliveryV1(b WorkflowBinding) error {
	if t.SchemaVersion != SchemaVersion || t.Definition.IssueSource != nil || t.State != Active || t.Completion != nil || t.WorkflowBinding != nil || !b.HasWorkerDecisionDeliveryV1() || b.ValidateWorkerDecisionDeliveryV1() != nil || b.AuthorizedRevision != t.Revision || b.Attached || b.DecisionDelivery.GoalID == t.ID || b.DecisionDelivery.AcceptanceDigest != t.Definition.AcceptanceDigest || b.DefinitionID != "wfl_task_parallel_v2_plan_"+string(t.ID) {
		return ErrConflict
	}
	copyBinding := b
	value := *b.DecisionDelivery
	copyBinding.DecisionDelivery = &value
	t.SchemaVersion = WorkerDecisionDeliverySchemaVersionV1
	t.WorkflowBinding = &copyBinding
	return nil
}

// AttachWorkerDecisionDeliveryV1 仅在原已准备版本及精确新模式身份上挂接。
func (t *Task) AttachWorkerDecisionDeliveryV1(wid, sequence string) error {
	if validateWorkerDecisionDeliveryTaskV1(*t) != nil || t.WorkflowBinding.Attached || t.WorkflowBinding.WorkflowID != wid || t.WorkflowBinding.PreparedGoalSequenceDigest != sequence {
		return ErrConflict
	}
	b := *t.WorkflowBinding
	b.Attached = true
	b.GoalSequenceDigest = sequence
	t.WorkflowBinding = &b
	return nil
}

func validateWorkerDecisionDeliveryTransitionV1(prior, next Task, assigned bool, action GoalParallelBatchCASActionV1) error {
	if assigned || prior.ID != next.ID || prior.WorkspaceHash != next.WorkspaceHash || prior.Revision+1 != next.Revision || !reflect.DeepEqual(prior.Definition, next.Definition) || !reflect.DeepEqual(prior.Progress, next.Progress) || prior.State != Active || prior.Completion != nil || prior.ValidateSchema() != nil || validateWorkerDecisionDeliveryTaskV1(next) != nil {
		return ErrConflict
	}
	switch action {
	case WorkerDecisionDeliveryCASPrepareV1:
		if prior.SchemaVersion != SchemaVersion || prior.Definition.IssueSource != nil || prior.WorkflowBinding != nil || next.WorkflowBinding.Attached || next.WorkflowBinding.AuthorizedRevision != prior.Revision {
			return ErrConflict
		}
	case WorkerDecisionDeliveryCASAttachV1:
		if prior.SchemaVersion != WorkerDecisionDeliverySchemaVersionV1 || !prior.WorkflowBinding.HasWorkerDecisionDeliveryV1() || prior.WorkflowBinding.Attached || !next.WorkflowBinding.Attached {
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
