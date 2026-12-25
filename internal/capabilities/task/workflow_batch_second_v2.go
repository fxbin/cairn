// [INPUT]: 第二项原任务修订、原批计划与显式来源坐标。
// [OUTPUT]: 版本2信封的专属准备、挂接、完成形状和精确原修订 CAS 边界。
// [POS]: 只核领域形状与迁移；真实来源、派生身份、Created、Gate、验收报告均须应用层独立验证。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package task

import (
	"math"
	"reflect"
	"strings"

	"github.com/fxbin/cairn/internal/contract"
)

const (
	// GoalParallelBatchSecondBindingModeV2 是独立第二项准备，不复用第一项或旧单任务模式。
	GoalParallelBatchSecondBindingModeV2          = "task-parallel-batch-second-v2"
	goalParallelBatchSecondWorkflowPrefixV2       = "wf_task_parallel_v2_batch_second_v2_"
	goalParallelBatchFirstWorkflowPrefixV1        = "wf_task_parallel_v2_batch_v1_"
	goalParallelBatchSecondReceiptMaxV1     int64 = 8192
	goalParallelBatchSecondMaterialMaxV1    int64 = 4096
)

// GoalParallelBatchSecondSourceBindingV1 固定由应用层另行核验的原第一项来源和限定研究根。
// 只保存坐标，不证明制品内容或授予首启、审批、记忆引用权限。
type GoalParallelBatchSecondSourceBindingV1 struct {
	Version                  int          `json:"version"`
	GoalTaskID               ID           `json:"goal_task_id"`
	GoalRevision             uint64       `json:"goal_revision"`
	SourceTaskID             ID           `json:"source_task_id"`
	SourceTaskRevision       uint64       `json:"source_task_revision"`
	SourceWorkflowID         string       `json:"source_workflow_id"`
	SourceReceiptRef         contract.Ref `json:"source_receipt_ref"`
	SourceReviewDomainDigest string       `json:"source_review_domain_digest"`
	AcceptedProofDigest      string       `json:"accepted_proof_digest"`
	MaterialRef              contract.Ref `json:"material_ref"`
	MaterialDomainDigest     string       `json:"material_domain_digest"`
	Recipient                string       `json:"recipient"`
	RecipientPromptSHA256    string       `json:"recipient_prompt_sha256"`
}

// HasGoalParallelBatchSecondV2 识别保留第二项模式、实例子域或任何残留第二项信封，含不完整形状。
// 只供失败关闭的路由；不能代替严格验证。
func (binding *WorkflowBinding) HasGoalParallelBatchSecondV2() bool {
	if binding == nil {
		return false
	}
	if binding.PlanMode == GoalParallelBatchSecondBindingModeV2 || strings.HasPrefix(binding.WorkflowID, goalParallelBatchSecondWorkflowPrefixV2) {
		return true
	}
	b := binding.GoalParallelBatch
	return b != nil && (b.Version == 2 || b.Ordinal == 2 || b.SecondSource != nil)
}

// validGoalParallelBatchSecondWorkflowShapeV2 只检保留子域及非零规范摘要，不派生实例名。
func validGoalParallelBatchSecondWorkflowShapeV2(id, prefix string) bool {
	s, ok := strings.CutPrefix(id, prefix)
	return ok && validGoalParallelBatchDigestV1("sha256:"+s)
}

// validGoalParallelBatchSecondTaskIDV2 限制原任务坐标为现有 Task 命名空间及 ASCII 身份字符。
func validGoalParallelBatchSecondTaskIDV2(id ID) bool {
	s := string(id)
	if !strings.HasPrefix(s, "task_") || len(s) <= len("task_") || len(s) > 128 || string(contract.Redact([]byte(s))) != s {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

// validGoalParallelBatchSecondRefV2 检查有界规范 JSON 坐标，不读取正文或推断来源可信。
func validGoalParallelBatchSecondRefV2(ref contract.Ref, maximum int64) bool {
	return validGoalParallelBatchDigestV1(ref.SHA256) && ref.Bytes > 0 && ref.Bytes <= maximum && ref.MediaType == "application/json" && ref.TruncatedPreview == ""
}

// validateGoalParallelBatchSecondBindingV2 校验三个专属生命周期状态共用的冻结坐标。
// 附着状态及原序列摘要另由各状态校验，不扩大旧准备入口。
func (binding *WorkflowBinding) validateGoalParallelBatchSecondBindingV2() error {
	if binding == nil || binding.PlanMode != GoalParallelBatchSecondBindingModeV2 || !validGoalParallelBatchSecondWorkflowShapeV2(binding.WorkflowID, goalParallelBatchSecondWorkflowPrefixV2) || binding.GoalParallelBatch == nil {
		return ErrConflict
	}
	b := binding.GoalParallelBatch
	if b.Version != 2 || b.Ordinal != 2 || b.SecondSource == nil ||
		!validGoalParallelBatchSecondRefV2(b.BatchPlanRef, goalParallelBatchSecondReceiptMaxV1) ||
		!validGoalParallelBatchDigestV1(b.BatchPlanDomainDigest) || !validGoalParallelBatchDigestV1(b.TargetPinDigest) ||
		binding.PreparedGoalSequenceDigest != b.BatchPlanDomainDigest ||
		binding.AuthorizedRevision != 1 || binding.DefinitionID == "" || len(binding.DefinitionID) > 128 || string(contract.Redact([]byte(binding.DefinitionID))) != binding.DefinitionID || binding.DefinitionRevision == 0 || binding.DefinitionRevision > math.MaxInt64 ||
		!validGoalParallelBatchSecondRefV2(binding.DefinitionArtifact, goalParallelBatchSecondReceiptMaxV1) ||
		!validGoalParallelBatchDigestV1(binding.ReviewedPlanDigest) || !validGoalParallelBatchDigestV1(binding.ConfigFingerprint) ||
		binding.MaxModelRequests != 9 || binding.ReworkAttempts != 0 || binding.RecurringSeriesID != "" || binding.RecurringSlotIndex != 0 {
		return ErrConflict
	}
	s := b.SecondSource
	if s.Version != 1 || !validGoalParallelBatchSecondTaskIDV2(s.GoalTaskID) || s.GoalRevision != 1 ||
		!validGoalParallelBatchSecondTaskIDV2(s.SourceTaskID) || s.SourceTaskID == s.GoalTaskID || s.SourceTaskRevision != 4 ||
		!validGoalParallelBatchSecondWorkflowShapeV2(s.SourceWorkflowID, goalParallelBatchFirstWorkflowPrefixV1) ||
		!validGoalParallelBatchSecondRefV2(s.SourceReceiptRef, goalParallelBatchSecondReceiptMaxV1) ||
		!validGoalParallelBatchSecondRefV2(s.MaterialRef, goalParallelBatchSecondMaterialMaxV1) || s.SourceReceiptRef.SHA256 == s.MaterialRef.SHA256 ||
		!validGoalParallelBatchDigestV1(s.SourceReviewDomainDigest) || !validGoalParallelBatchDigestV1(s.AcceptedProofDigest) ||
		!validGoalParallelBatchDigestV1(s.MaterialDomainDigest) || s.SourceReviewDomainDigest == s.MaterialDomainDigest ||
		s.Recipient != "research-a" || !validGoalParallelBatchDigestV1(s.RecipientPromptSHA256) {
		return ErrConflict
	}
	return nil
}

// ValidateGoalParallelBatchSecondV2 保持原第二项准备限定，不接受已挂接或完成形状。
// 实际来源正文及派生 WID 必须由独立应用层在原锁内核验。
func (binding *WorkflowBinding) ValidateGoalParallelBatchSecondV2() error {
	if binding.validateGoalParallelBatchSecondBindingV2() != nil || binding.Attached || binding.GoalSequenceDigest != "" {
		return ErrConflict
	}
	return nil
}

// ValidateGoalParallelBatchSecondAttachedV2 只接受原冻结第二项的专属挂接形状。
// 不以此断言实际 schema4 Created、Host 归属、Run 或验收已存在。
func (binding *WorkflowBinding) ValidateGoalParallelBatchSecondAttachedV2() error {
	if binding.validateGoalParallelBatchSecondBindingV2() != nil || !binding.Attached ||
		binding.GoalSequenceDigest != binding.GoalParallelBatch.BatchPlanDomainDigest {
		return ErrConflict
	}
	return nil
}

// validateGoalParallelBatchSecondTaskIdentityV2 对照任务自身的冻结身份与来源坐标。
func validateGoalParallelBatchSecondTaskIdentityV2(current Task) error {
	b := current.WorkflowBinding
	if b == nil || b.GoalParallelBatch == nil || b.GoalParallelBatch.SecondSource == nil ||
		current.SchemaVersion != SchemaVersion || current.Definition.IssueSource != nil ||
		!validGoalParallelBatchSecondTaskIDV2(current.ID) || !validGoalParallelBatchDigestV1(current.WorkspaceHash) ||
		b.DefinitionID != "wfl_task_parallel_v2_plan_"+string(current.ID) ||
		b.GoalParallelBatch.SecondSource.GoalTaskID == current.ID || b.GoalParallelBatch.SecondSource.SourceTaskID == current.ID {
		return ErrConflict
	}
	c, structured, err := current.Definition.Contract()
	if err != nil || !structured || c.Digest != current.Definition.AcceptanceDigest {
		return ErrConflict
	}
	return nil
}

// validateGoalParallelBatchSecondPreparedTaskV2 保持第二项 rev2 的原准备形状。
func validateGoalParallelBatchSecondPreparedTaskV2(current Task) error {
	if current.WorkflowBinding.ValidateGoalParallelBatchSecondV2() != nil ||
		current.Revision != 2 || current.State != Active || current.Completion != nil {
		return ErrConflict
	}
	return validateGoalParallelBatchSecondTaskIdentityV2(current)
}

// validateGoalParallelBatchSecondAttachedTaskV2 只接受 rev3 活动且尚无单独完成证据的第二项。
func validateGoalParallelBatchSecondAttachedTaskV2(current Task) error {
	if current.WorkflowBinding.ValidateGoalParallelBatchSecondAttachedV2() != nil ||
		current.Revision != 3 || current.State != Active || current.Completion != nil {
		return ErrConflict
	}
	return validateGoalParallelBatchSecondTaskIdentityV2(current)
}

// validGoalParallelBatchSecondReviewRunIDV2 仅核原生 Run 身份词元，实际 Review 归属由应用层核验。
func validGoalParallelBatchSecondReviewRunIDV2(id string) bool {
	if !strings.HasPrefix(id, "run_") || len(id) <= len("run_") || len(id) > 128 || string(contract.Redact([]byte(id))) != id {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

// validateGoalParallelBatchSecondCompletedTaskV2 只收 rev4、本项独立验收结构及已清空剩余事项。
// 制品坐标本身不证明实际 Gate、Finish 或 Review；不得用原来源制品充当本项报告。
func validateGoalParallelBatchSecondCompletedTaskV2(current Task) error {
	b, e := current.WorkflowBinding, current.Completion
	if b.ValidateGoalParallelBatchSecondAttachedV2() != nil || current.Revision != 4 || current.State != Completed ||
		e == nil || len(current.Progress.Remaining) != 0 ||
		validateGoalParallelBatchSecondTaskIdentityV2(current) != nil ||
		e.WorkflowID != b.WorkflowID || !validGoalParallelBatchSecondReviewRunIDV2(string(e.RunID)) ||
		e.Sequence == 0 || !validGoalParallelBatchDigestV1("sha256:"+e.EventHash) ||
		e.AcceptanceDigest != current.Definition.AcceptanceDigest || e.EvidenceRef == nil ||
		!validGoalParallelBatchDigestV1(e.EvidenceRef.SHA256) || e.EvidenceRef.Bytes <= 0 ||
		e.EvidenceRef.MediaType != "application/json" || e.EvidenceRef.TruncatedPreview != "" {
		return ErrConflict
	}
	q, source := b.GoalParallelBatch, b.GoalParallelBatch.SecondSource
	if e.EvidenceRef.SHA256 == q.BatchPlanRef.SHA256 || e.EvidenceRef.SHA256 == b.DefinitionArtifact.SHA256 ||
		e.EvidenceRef.SHA256 == source.SourceReceiptRef.SHA256 || e.EvidenceRef.SHA256 == source.MaterialRef.SHA256 {
		return ErrConflict
	}
	return nil
}

// validateGoalParallelBatchSecondTaskV2 拒绝其它修订或普通生命周期形状。
func validateGoalParallelBatchSecondTaskV2(current Task) error {
	switch current.Revision {
	case 2:
		return validateGoalParallelBatchSecondPreparedTaskV2(current)
	case 3:
		return validateGoalParallelBatchSecondAttachedTaskV2(current)
	case 4:
		return validateGoalParallelBatchSecondCompletedTaskV2(current)
	default:
		return ErrConflict
	}
}

// validateGoalParallelBatchSecondPreparationV2 仅允许原未绑定活动 Task 的专属一次准备 CAS。
// 普通提交、重复准备、跨世代挂接以及已准备后的元数据迁移均失败关闭。
func validateGoalParallelBatchSecondPreparationV2(previous, current Task, assigned bool, action GoalParallelBatchCASActionV1) error {
	if action != GoalParallelBatchCASPrepareSecondV2 || assigned || previous.ValidateSchema() != nil || current.ValidateSchema() != nil ||
		previous.SchemaVersion != SchemaVersion || previous.Definition.IssueSource != nil || previous.WorkflowBinding != nil ||
		previous.Revision != 1 || current.Revision != 2 || previous.State != Active || current.State != Active || previous.Completion != nil ||
		!current.WorkflowBinding.HasGoalParallelBatchSecondV2() ||
		previous.ID != current.ID || previous.WorkspaceHash != current.WorkspaceHash ||
		!reflect.DeepEqual(previous.Definition, current.Definition) || !reflect.DeepEqual(previous.Progress, current.Progress) ||
		!previous.CreatedAt.Equal(current.CreatedAt) || current.UpdatedAt.Before(previous.UpdatedAt) {
		return ErrConflict
	}
	return validateGoalParallelBatchSecondPreparedTaskV2(current)
}

// validateGoalParallelBatchSecondTransitionV2 只允许专属动作及其最小字段变化。
// 原 Store CAS 另核持久快照与分配，真实创建和验收由应用层核验；普通动作不能改变或撤销第二项任何修订。
func validateGoalParallelBatchSecondTransitionV2(previous, current Task, assigned bool, action GoalParallelBatchCASActionV1) error {
	if action == GoalParallelBatchCASPrepareSecondV2 {
		return validateGoalParallelBatchSecondPreparationV2(previous, current, assigned, action)
	}
	if action != GoalParallelBatchCASAttachSecondV2 && action != GoalParallelBatchCASCompleteSecondV2 ||
		assigned || previous.ValidateSchema() != nil || current.ValidateSchema() != nil ||
		previous.Revision+1 != current.Revision ||
		previous.ID != current.ID || previous.WorkspaceHash != current.WorkspaceHash ||
		!reflect.DeepEqual(previous.Definition, current.Definition) ||
		!previous.CreatedAt.Equal(current.CreatedAt) || current.UpdatedAt.Before(previous.UpdatedAt) {
		return ErrConflict
	}
	switch action {
	case GoalParallelBatchCASAttachSecondV2:
		if validateGoalParallelBatchSecondPreparedTaskV2(previous) != nil ||
			validateGoalParallelBatchSecondAttachedTaskV2(current) != nil || !reflect.DeepEqual(previous.Progress, current.Progress) {
			return ErrConflict
		}
		expected := *previous.WorkflowBinding
		expected.Attached = true
		expected.GoalSequenceDigest = expected.GoalParallelBatch.BatchPlanDomainDigest
		if !reflect.DeepEqual(&expected, current.WorkflowBinding) {
			return ErrConflict
		}
	case GoalParallelBatchCASCompleteSecondV2:
		if validateGoalParallelBatchSecondAttachedTaskV2(previous) != nil ||
			validateGoalParallelBatchSecondCompletedTaskV2(current) != nil ||
			!reflect.DeepEqual(previous.WorkflowBinding, current.WorkflowBinding) ||
			previous.Progress.Summary != current.Progress.Summary {
			return ErrConflict
		}
	default:
		return ErrConflict
	}
	return nil
}

// PrepareGoalParallelBatchSecondWorkflowV2 只构造原第二项准备快照，保全来源值，等待专属原修订 CAS。
// 调用方必须另行核验真实来源、原行以及派生实例身份；不能挂接或运行。
func (current *Task) PrepareGoalParallelBatchSecondWorkflowV2(binding WorkflowBinding) error {
	if current == nil || current.Revision != 1 || current.State != Active || current.WorkflowBinding != nil || current.Completion != nil {
		return ErrTransition
	}
	if binding.ValidateGoalParallelBatchSecondV2() != nil {
		return ErrConflict
	}
	// 不将外部可变指针带入原准备快照。
	b := *binding.GoalParallelBatch
	source := *b.SecondSource
	b.SecondSource = &source
	binding.GoalParallelBatch = &b
	prospective := *current
	prospective.WorkflowBinding = &binding
	prospective.Revision++
	if validateGoalParallelBatchSecondPreparationV2(*current, prospective, false, GoalParallelBatchCASPrepareSecondV2) != nil {
		return ErrConflict
	}
	current.WorkflowBinding = &binding
	return nil
}

// AttachGoalParallelBatchSecondWorkflowV2 只构造原专属挂接字段，保全全部来源值。
// 调用方必须在原锁内确认真实 schema4 Created、Host、来源和工作流归属。
func (current *Task) AttachGoalParallelBatchSecondWorkflowV2(expectedWorkflowID, expectedBatchDigest string, expectedSource GoalParallelBatchSecondSourceBindingV1) error {
	if current == nil || validateGoalParallelBatchSecondPreparedTaskV2(*current) != nil {
		return ErrTransition
	}
	b := *current.WorkflowBinding
	if b.WorkflowID != expectedWorkflowID || b.PreparedGoalSequenceDigest != expectedBatchDigest ||
		*b.GoalParallelBatch.SecondSource != expectedSource {
		return ErrConflict
	}
	q := *b.GoalParallelBatch
	source := *q.SecondSource
	q.SecondSource = &source
	b.GoalParallelBatch = &q
	b.Attached = true
	b.GoalSequenceDigest = expectedBatchDigest
	prospective := *current
	prospective.WorkflowBinding = &b
	prospective.Revision++
	if validateGoalParallelBatchSecondTransitionV2(*current, prospective, false, GoalParallelBatchCASAttachSecondV2) != nil {
		return ErrConflict
	}
	current.WorkflowBinding = &b
	return nil
}

// CompleteGoalParallelBatchSecondWorkflowV2 只构造已独立核验验收证据的专属完成字段。
// 调用者必须已按真实本项报告核清剩余事项；不替代 Gate、Finish、Review 或 Task CAS。
func (current *Task) CompleteGoalParallelBatchSecondWorkflowV2(evidence Evidence) error {
	if current == nil || validateGoalParallelBatchSecondAttachedTaskV2(*current) != nil || len(current.Progress.Remaining) != 0 {
		return ErrTransition
	}
	prospective := *current
	prospective.State = Completed
	prospective.Completion = cloneEvidence(&evidence)
	prospective.Revision++
	if validateGoalParallelBatchSecondTransitionV2(*current, prospective, false, GoalParallelBatchCASCompleteSecondV2) != nil {
		return ErrConflict
	}
	current.State = prospective.State
	current.Completion = prospective.Completion
	return nil
}
