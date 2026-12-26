// [INPUT]: 依赖任务版本和冻结定义的制品引用。
// [OUTPUT]: 持久绑定工作流实例、可选总请求限额、有限周期定位；V2 单独固定已准备的目标清单摘要；新批各项另固定版本化审阅制品及专属挂接与验收迁移。
// [POS]: 任务先固定实例身份。应用层核验工作流创建事实后完成绑定。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件保存自主任务的工作流归属。
// Author: fxbin
package task

import (
	"reflect"
	"strings"

	"github.com/fxbin/cairn/internal/contract"
)

// GoalParallelBatchBindingModeV1 不复用单任务 V2 的准备或执行权限。
const GoalParallelBatchBindingModeV1 = "task-parallel-batch-v1"

// GoalParallelBatchBindingV1 保留原 JSON 信封。Version1 仅第一项，Version2 仅第二项准备及原来源坐标。
// 此制品不代表来源真实、执行许可或人工验收。
type GoalParallelBatchBindingV1 struct {
	Version               int                                     `json:"version"`
	BatchPlanRef          contract.Ref                            `json:"batch_plan_ref"`
	BatchPlanDomainDigest string                                  `json:"batch_plan_domain_digest"`
	Ordinal               int                                     `json:"ordinal"`
	TargetPinDigest       string                                  `json:"target_pin_digest"`
	SecondSource          *GoalParallelBatchSecondSourceBindingV1 `json:"second_source,omitempty"`
}

// WorkflowBinding 保留用户授权时的任务版本，以及唯一的实例和定义锚点。
type WorkflowBinding struct {
	WorkflowID                   string                                  `json:"workflow_id"`
	PlanMode                     string                                  `json:"plan_mode,omitempty"`
	DecisionDelivery             *WorkerDecisionDeliveryBindingV1        `json:"worker_decision_delivery_v1,omitempty"`
	DecisionThroughReview        *WorkerDecisionDeliveryBindingV2        `json:"worker_decision_delivery_v2,omitempty"`
	DecisionThroughReviewBounded *WorkerDecisionDeliveryBoundedBindingV3 `json:"worker_decision_delivery_bounded_v3,omitempty"`
	GoalParallelBatch            *GoalParallelBatchBindingV1             `json:"goal_parallel_batch_v1,omitempty"`
	PreparedGoalSequenceDigest   string                                  `json:"prepared_goal_sequence_digest,omitempty"`
	DefinitionID                 string                                  `json:"definition_id"`
	DefinitionRevision           uint64                                  `json:"definition_revision"`
	DefinitionArtifact           contract.Ref                            `json:"definition_artifact"`
	ConfigFingerprint            string                                  `json:"config_fingerprint"`
	AuthorizedRevision           uint64                                  `json:"authorized_revision"`
	ReworkAttempts               int                                     `json:"rework_attempts"`
	MaxModelRequests             uint64                                  `json:"max_model_requests,omitempty"`
	ReviewedPlanDigest           string                                  `json:"reviewed_plan_digest,omitempty"`
	RecurringSeriesID            string                                  `json:"recurring_series_id,omitempty"`
	RecurringSlotIndex           int                                     `json:"recurring_slot_index,omitempty"`
	Attached                     bool                                    `json:"attached"`
	GoalSequenceDigest           string                                  `json:"goal_sequence_digest,omitempty"`
}

// HasGoalParallelBatchV1 保留原批族识别（用于拒绝旧普通路径），包括第二项保留身份和不完整的新信封。
func (binding *WorkflowBinding) HasGoalParallelBatchV1() bool {
	return binding != nil && (binding.PlanMode == GoalParallelBatchBindingModeV1 || binding.GoalParallelBatch != nil || binding.HasGoalParallelBatchSecondV2())
}

func validGoalParallelBatchDigestV1(value string) bool {
	return issueRevisionDigest.MatchString(value) && strings.Trim(strings.TrimPrefix(value, "sha256:"), "0") != ""
}

// ValidateGoalParallelBatchV1 不变更旧绑定；只允许原第一项精确有限额及专属原批挂接。
func (binding *WorkflowBinding) ValidateGoalParallelBatchV1() error {
	if !binding.HasGoalParallelBatchV1() {
		return nil
	}
	b := binding.GoalParallelBatch
	if binding.PlanMode != GoalParallelBatchBindingModeV1 || b == nil || b.Version != 1 || b.Ordinal != 1 || b.SecondSource != nil ||
		!validGoalParallelBatchDigestV1(b.BatchPlanRef.SHA256) || b.BatchPlanRef.Bytes <= 0 || b.BatchPlanRef.Bytes > 8192 ||
		b.BatchPlanRef.MediaType != "application/json" || b.BatchPlanRef.TruncatedPreview != "" ||
		!validGoalParallelBatchDigestV1(b.BatchPlanDomainDigest) || !validGoalParallelBatchDigestV1(b.TargetPinDigest) ||
		binding.PreparedGoalSequenceDigest != b.BatchPlanDomainDigest ||
		binding.Attached && binding.GoalSequenceDigest != b.BatchPlanDomainDigest ||
		!binding.Attached && binding.GoalSequenceDigest != "" ||
		binding.MaxModelRequests != 9 || binding.ReworkAttempts != 0 || binding.RecurringSeriesID != "" || binding.RecurringSlotIndex != 0 ||
		!validGoalParallelBatchDigestV1(binding.ReviewedPlanDigest) || !validGoalParallelBatchDigestV1(binding.ConfigFingerprint) ||
		!validGoalParallelBatchDigestV1(binding.DefinitionArtifact.SHA256) {
		return ErrConflict
	}
	return nil
}

// GoalParallelBatchCASActionV1 区分普通元数据 CAS 与原批各项的专属准备、挂接和验收动作。
// 应用层必须在原锁内独立核验实际 Created 或完成证据，域层不作事实证明。
type GoalParallelBatchCASActionV1 string

const (
	GoalParallelBatchCASOrdinaryV1 GoalParallelBatchCASActionV1 = ""
	GoalParallelBatchCASAttachV1   GoalParallelBatchCASActionV1 = "attach"
	GoalParallelBatchCASCompleteV1 GoalParallelBatchCASActionV1 = "complete"
	// GoalParallelBatchCASPrepareSecondV2 仅为第二项独立准备 CAS；不是执行或验收。
	GoalParallelBatchCASPrepareSecondV2  GoalParallelBatchCASActionV1 = "prepare_second_v2"
	GoalParallelBatchCASAttachSecondV2   GoalParallelBatchCASActionV1 = "attach_second_v2"
	GoalParallelBatchCASCompleteSecondV2 GoalParallelBatchCASActionV1 = "complete_second_v2"
)

// ValidateGoalParallelBatchTransitionV1 保持既有普通 CAS 入口，只能准备或保全原绑定。
func ValidateGoalParallelBatchTransitionV1(previous, current Task, assigned bool) error {
	return ValidateGoalParallelBatchTransitionForV1(previous, current, assigned, GoalParallelBatchCASOrdinaryV1)
}

// ValidateGoalParallelBatchTransitionForV1 只允许各专属动作的精确字段变化，不从绑定推导实际执行或验收。
func ValidateGoalParallelBatchTransitionForV1(previous, current Task, assigned bool, action GoalParallelBatchCASActionV1) error {
	if previous.SchemaVersion == WorkerDecisionDeliveryBoundedAcceptedSchemaVersionV3 || current.SchemaVersion == WorkerDecisionDeliveryBoundedAcceptedSchemaVersionV3 || action == WorkerDecisionThroughReviewBoundedCASCompleteV3 {
		return validateWorkerDecisionThroughReviewBoundedTransitionV3(previous, current, assigned, action)
	}
	if previous.SchemaVersion == WorkerDecisionDeliveryBoundedSchemaVersionV3 || current.SchemaVersion == WorkerDecisionDeliveryBoundedSchemaVersionV3 || previous.WorkflowBinding.HasWorkerDecisionDeliveryBoundedV3() || current.WorkflowBinding.HasWorkerDecisionDeliveryBoundedV3() || action == WorkerDecisionDeliveryBoundedCASPrepareV3 || action == WorkerDecisionDeliveryBoundedCASAttachV3 {
		return validateWorkerDecisionDeliveryBoundedTransitionV3(previous, current, assigned, action)
	}
	if previous.hasWorkerDecisionThroughReviewAcceptanceV1() || current.hasWorkerDecisionThroughReviewAcceptanceV1() || action == WorkerDecisionThroughReviewCASCompleteV1 {
		return validateWorkerDecisionThroughReviewTransitionV1(previous, current, assigned, action)
	}
	if previous.SchemaVersion == WorkerDecisionDeliverySchemaVersionV2 || current.SchemaVersion == WorkerDecisionDeliverySchemaVersionV2 || previous.WorkflowBinding.HasWorkerDecisionDeliveryV2() || current.WorkflowBinding.HasWorkerDecisionDeliveryV2() || action == WorkerDecisionDeliveryCASPrepareV2 || action == WorkerDecisionDeliveryCASAttachV2 {
		return validateWorkerDecisionDeliveryTransitionV2(previous, current, assigned, action)
	}
	if previous.SchemaVersion == WorkerDecisionDeliverySchemaVersionV1 || current.SchemaVersion == WorkerDecisionDeliverySchemaVersionV1 || previous.WorkflowBinding.HasWorkerDecisionDeliveryV1() || current.WorkflowBinding.HasWorkerDecisionDeliveryV1() || action == WorkerDecisionDeliveryCASPrepareV1 || action == WorkerDecisionDeliveryCASAttachV1 {
		return validateWorkerDecisionDeliveryTransitionV1(previous, current, assigned, action)
	}
	if previous.WorkflowBinding.HasGoalParallelBatchSecondV2() || current.WorkflowBinding.HasGoalParallelBatchSecondV2() ||
		action == GoalParallelBatchCASPrepareSecondV2 || action == GoalParallelBatchCASAttachSecondV2 || action == GoalParallelBatchCASCompleteSecondV2 {
		return validateGoalParallelBatchSecondTransitionV2(previous, current, assigned, action)
	}
	prior, newBatch := previous.WorkflowBinding.HasGoalParallelBatchV1(), current.WorkflowBinding.HasGoalParallelBatchV1()
	if !prior && !newBatch {
		if action != GoalParallelBatchCASOrdinaryV1 {
			return ErrConflict
		}
		return nil
	}
	if assigned || !newBatch || current.ValidateSchema() != nil || previous.Revision+1 != current.Revision ||
		previous.ID != current.ID || previous.WorkspaceHash != current.WorkspaceHash || !reflect.DeepEqual(previous.Definition, current.Definition) {
		return ErrConflict
	}
	next := current.WorkflowBinding
	switch action {
	case GoalParallelBatchCASOrdinaryV1:
		if prior {
			if previous.State == Completed || !reflect.DeepEqual(previous.WorkflowBinding, next) || current.State == Completed {
				return ErrConflict
			}
			return nil
		}
		if previous.WorkflowBinding != nil || previous.State != Active || current.State != Active || previous.Completion != nil ||
			next.Attached || next.GoalSequenceDigest != "" || next.AuthorizedRevision != previous.Revision || !reflect.DeepEqual(previous.Progress, current.Progress) {
			return ErrConflict
		}
		return nil
	case GoalParallelBatchCASAttachV1:
		if !prior || previous.ValidateSchema() != nil || previous.State != Active || current.State != Active || previous.Completion != nil || current.Completion != nil ||
			previous.WorkflowBinding.Attached || !next.Attached || previous.Revision != next.AuthorizedRevision+1 ||
			!reflect.DeepEqual(previous.Progress, current.Progress) {
			return ErrConflict
		}
		expected := *previous.WorkflowBinding
		expected.Attached = true
		expected.GoalSequenceDigest = expected.GoalParallelBatch.BatchPlanDomainDigest
		if !reflect.DeepEqual(&expected, next) {
			return ErrConflict
		}
		return nil
	case GoalParallelBatchCASCompleteV1:
		if !prior || previous.ValidateSchema() != nil || !next.Attached || previous.State != Active || current.State != Completed ||
			previous.Completion != nil || current.Completion == nil || previous.Revision != next.AuthorizedRevision+2 ||
			!reflect.DeepEqual(previous.WorkflowBinding, next) || previous.Progress.Summary != current.Progress.Summary || len(current.Progress.Remaining) != 0 {
			return ErrConflict
		}
		return nil
	default:
		return ErrConflict
	}
}

// AttachGoalParallelBatchWorkflowV1 只改变已准备第一项的明确挂接字段。
// 调用者必须已在原锁内确认实际专属 Created，普通 AttachWorkflow 仍拒绝此模式。
func (current *Task) AttachGoalParallelBatchWorkflowV1(expectedWorkflowID, expectedBatchDigest string) error {
	b := current.WorkflowBinding
	if current.State != Active || b == nil || !b.HasGoalParallelBatchV1() || b.ValidateGoalParallelBatchV1() != nil || b.Attached ||
		b.WorkflowID != expectedWorkflowID || b.PreparedGoalSequenceDigest != expectedBatchDigest || current.Revision != b.AuthorizedRevision+1 {
		return ErrTransition
	}
	binding := *b
	binding.Attached = true
	binding.GoalSequenceDigest = expectedBatchDigest
	if binding.ValidateGoalParallelBatchV1() != nil {
		return ErrConflict
	}
	current.WorkflowBinding = &binding
	return nil
}

// PrepareWorkflow 固定实例身份。应用层先持久化此状态再创建工作流。
func (current *Task) PrepareWorkflow(binding WorkflowBinding) error {
	if current.SchemaVersion == WorkerDecisionDeliveryBoundedSchemaVersionV3 || current.WorkflowBinding.HasWorkerDecisionDeliveryBoundedV3() || binding.HasWorkerDecisionDeliveryBoundedV3() || current.hasWorkerDecisionThroughReviewAcceptanceV1() || binding.HasWorkerDecisionDeliveryV1() || binding.HasWorkerDecisionDeliveryV2() {
		return ErrTransition
	}
	if current.State != Active || current.WorkflowBinding != nil || current.Definition.AcceptanceDigest == "" {
		return ErrTransition
	}
	if binding.AuthorizedRevision != current.Revision || binding.Attached ||
		binding.WorkflowID == "" || binding.DefinitionID == "" || binding.DefinitionRevision == 0 ||
		binding.DefinitionArtifact.SHA256 == "" || binding.ConfigFingerprint == "" || binding.ReworkAttempts < 0 {
		return ErrConflict
	}
	if err := binding.ValidateGoalParallelBatchV1(); err != nil {
		return err
	}
	current.WorkflowBinding = &binding
	return nil
}

// AttachWorkflow 结束准备阶段。调用方必须先核验对应的创建事件。
func (current *Task) AttachWorkflow() error {
	if current.SchemaVersion == WorkerDecisionDeliveryBoundedSchemaVersionV3 || current.WorkflowBinding.HasWorkerDecisionDeliveryBoundedV3() || current.hasWorkerDecisionThroughReviewAcceptanceV1() || current.State != Active || current.WorkflowBinding == nil || current.WorkflowBinding.Attached ||
		current.WorkflowBinding.AuthorizedRevision >= current.Revision || current.WorkflowBinding.HasGoalParallelBatchV1() || current.WorkflowBinding.HasWorkerDecisionDeliveryV1() || current.WorkflowBinding.HasWorkerDecisionDeliveryV2() {
		return ErrTransition
	}
	binding := *current.WorkflowBinding
	binding.Attached = true
	current.WorkflowBinding = &binding
	return nil
}
