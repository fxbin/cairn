// [INPUT]: 原普通合成任务、独立有界授权计划和实际 Created 的唯一同意坐标。
// [OUTPUT]: 专属 Task schema1→6 准备、一次精确挂接，不提供完成、恢复或审批权。
// [POS]: 纯领域合同；App 认证同意，SQLite 核原 Task 和 Goal 比较。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package task

import (
	"math"
	"reflect"
	"slices"
	"strings"
	"time"
)

const (
	WorkerDecisionDeliveryBoundedSchemaVersionV3                              = 6
	WorkerDecisionDeliveryBoundedBindingModeV3                                = "task-parallel-decision-through-review-bounded-v3"
	workerDecisionDeliveryBoundedPrefixV3                                     = "wf_task_parallel_v2_decision_through_review_bounded_v3_"
	WorkerDecisionDeliveryBoundedCASPrepareV3    GoalParallelBatchCASActionV1 = "prepare_decision_delivery_bounded_v3"
	WorkerDecisionDeliveryBoundedCASAttachV3     GoalParallelBatchCASActionV1 = "attach_decision_delivery_bounded_v3"
)

// WorkerDecisionDeliveryBoundedConsentPinV3 仅复制实际专属 Created 的同意和物理库身份，不授予工具权限。
type WorkerDecisionDeliveryBoundedConsentPinV3 struct {
	GrantDigest             string    `json:"grant_digest"`
	ConsentReviewDigest     string    `json:"consent_review_digest"`
	UserDecisionID          string    `json:"user_decision_id"`
	UserDecisionProofSHA256 string    `json:"user_decision_proof_sha256"`
	PreparedTaskDigest      string    `json:"prepared_task_digest"`
	GoalDigest              string    `json:"goal_digest"`
	ProcessEpochDigest      string    `json:"process_epoch_digest"`
	ChallengeSHA256         string    `json:"challenge_sha256"`
	StoreDevice             uint64    `json:"store_device"`
	StoreInode              uint64    `json:"store_inode"`
	IssuedAt                time.Time `json:"issued_at"`
	ExpiresAt               time.Time `json:"expires_at"`
}

// WorkerDecisionDeliveryBoundedBindingV3 冻结新模式的 Task、Goal、计划、来源和同意坐标。
type WorkerDecisionDeliveryBoundedBindingV3 struct {
	Version                 int                                        `json:"version"`
	GoalID                  ID                                         `json:"goal_id"`
	GoalRevision            uint64                                     `json:"goal_revision"`
	GoalDigest              string                                     `json:"goal_digest"`
	GoalSequenceDigest      string                                     `json:"goal_sequence_digest"`
	StateScopeHash          string                                     `json:"state_scope_hash"`
	ProviderReviewDigest    string                                     `json:"provider_review_digest"`
	HandoffSHA256           string                                     `json:"handoff_sha256"`
	PreparationReviewDigest string                                     `json:"preparation_review_digest"`
	AcceptanceDigest        string                                     `json:"acceptance_digest"`
	DispatchCap             uint64                                     `json:"dispatch_cap"`
	Consent                 *WorkerDecisionDeliveryBoundedConsentPinV3 `json:"consent,omitempty"`
	PreparedUpdatedAt       *time.Time                                 `json:"prepared_task_updated_at,omitempty"`
}

// HasWorkerDecisionDeliveryBoundedV3 同时识别保留前缀、模式及新指针，残缺声明拒绝普通旧路。
func (b *WorkflowBinding) HasWorkerDecisionDeliveryBoundedV3() bool {
	return b != nil && (b.DecisionThroughReviewBounded != nil || b.PlanMode == WorkerDecisionDeliveryBoundedBindingModeV3 || strings.HasPrefix(b.WorkflowID, workerDecisionDeliveryBoundedPrefixV3))
}

func validWorkerDecisionDeliveryBoundedConsentV3(p WorkerDecisionDeliveryBoundedConsentPinV3) bool {
	if !strings.HasPrefix(p.UserDecisionID, "consent_") || len(p.UserDecisionID) <= len("consent_") || len(p.UserDecisionID) > 128 || p.StoreDevice == 0 || p.StoreInode == 0 ||
		p.IssuedAt.IsZero() || p.ExpiresAt.IsZero() || p.IssuedAt.Location() != time.UTC || p.ExpiresAt.Location() != time.UTC || !p.ExpiresAt.After(p.IssuedAt) || p.ExpiresAt.Sub(p.IssuedAt) > 15*time.Minute {
		return false
	}
	for _, ch := range p.UserDecisionID {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '_' || ch == '-') {
			return false
		}
	}
	for _, d := range []string{p.GrantDigest, p.ConsentReviewDigest, p.UserDecisionProofSHA256, p.PreparedTaskDigest, p.GoalDigest, p.ProcessEpochDigest, p.ChallengeSHA256} {
		if !validGoalParallelBatchDigestV1(d) {
			return false
		}
	}
	return p.GrantDigest != p.ConsentReviewDigest && p.ProcessEpochDigest != p.ChallengeSHA256
}

// ValidateWorkerDecisionDeliveryBoundedV3 只验证冻结字段，实际原计划、Host 与同意事实由 App 核对。
func (b *WorkflowBinding) ValidateWorkerDecisionDeliveryBoundedV3() error {
	if b == nil || !b.HasWorkerDecisionDeliveryBoundedV3() {
		return nil
	}
	d := b.DecisionThroughReviewBounded
	if d == nil || b.PlanMode != WorkerDecisionDeliveryBoundedBindingModeV3 || b.GoalParallelBatch != nil || b.DecisionDelivery != nil || b.DecisionThroughReview != nil ||
		d.Version != 3 || d.DispatchCap != 6 || d.GoalRevision != 1 || !validGoalParallelBatchSecondTaskIDV2(d.GoalID) || b.MaxModelRequests != 6 ||
		b.AuthorizedRevision != 1 || b.DefinitionRevision != 1 || b.DefinitionRevision > math.MaxInt64 || !strings.HasPrefix(b.DefinitionID, "wfl_task_parallel_v2_plan_task_") || len(b.DefinitionID) > 128 ||
		b.DefinitionArtifact.Bytes <= 0 || b.DefinitionArtifact.Bytes > 512*1024 || b.DefinitionArtifact.MediaType != "application/json" || b.DefinitionArtifact.TruncatedPreview != "" ||
		b.ReworkAttempts != 0 || b.RecurringSeriesID != "" || b.RecurringSlotIndex != 0 || b.PreparedGoalSequenceDigest != d.GoalSequenceDigest ||
		!validGoalParallelBatchSecondWorkflowShapeV2(b.WorkflowID, workerDecisionDeliveryBoundedPrefixV3) {
		return ErrConflict
	}
	for _, h := range []string{d.GoalDigest, d.GoalSequenceDigest, d.StateScopeHash, d.ProviderReviewDigest, d.HandoffSHA256, d.PreparationReviewDigest, d.AcceptanceDigest, b.DefinitionArtifact.SHA256, b.ConfigFingerprint, b.ReviewedPlanDigest} {
		if !validGoalParallelBatchDigestV1(h) {
			return ErrConflict
		}
	}
	if b.Attached {
		if b.GoalSequenceDigest != d.GoalSequenceDigest || d.Consent == nil || d.PreparedUpdatedAt == nil || d.PreparedUpdatedAt.IsZero() || !validWorkerDecisionDeliveryBoundedConsentV3(*d.Consent) || d.Consent.GoalDigest != d.GoalDigest {
			return ErrConflict
		}
	} else if d.Consent != nil || d.PreparedUpdatedAt != nil || b.GoalSequenceDigest != "" {
		return ErrConflict
	}
	return nil
}

func validateWorkerDecisionDeliveryBoundedTaskV3(t Task) error {
	b := t.WorkflowBinding
	if t.SchemaVersion != WorkerDecisionDeliveryBoundedSchemaVersionV3 || t.WorkerDecisionThroughReviewAcceptance != nil || !b.HasWorkerDecisionDeliveryBoundedV3() ||
		b.ValidateWorkerDecisionDeliveryBoundedV3() != nil || t.Definition.IssueSource != nil || t.State != Active || t.Completion != nil ||
		t.Definition.AcceptanceDigest != b.DecisionThroughReviewBounded.AcceptanceDigest || t.ID == b.DecisionThroughReviewBounded.GoalID || b.DefinitionID != "wfl_task_parallel_v2_plan_"+string(t.ID) ||
		t.Progress.Summary != "" || !slices.Equal(t.Progress.Remaining, t.Definition.Acceptance) || !validGoalParallelBatchDigestV1(t.WorkspaceHash) ||
		t.Revision != b.AuthorizedRevision+1 && t.Revision != b.AuthorizedRevision+2 || b.Attached != (t.Revision == b.AuthorizedRevision+2) {
		return ErrConflict
	}
	if _, found, e := t.Definition.Contract(); e != nil || !found {
		return ErrConflict
	}
	// 已挂接行由真实保留的原时间和冻结 binding 重建 Task2，仅作原摘要校验，不伪造当前旧状态。
	if b.Attached {
		d := b.DecisionThroughReviewBounded
		if d.PreparedUpdatedAt.Before(t.CreatedAt) || d.PreparedUpdatedAt.After(d.Consent.IssuedAt) || t.UpdatedAt.Before(*d.PreparedUpdatedAt) {
			return ErrConflict
		}
		prior := t
		binding := *b
		source := *d
		source.Consent = nil
		source.PreparedUpdatedAt = nil
		binding.DecisionThroughReviewBounded = &source
		binding.Attached = false
		binding.GoalSequenceDigest = ""
		prior.WorkflowBinding = &binding
		prior.Revision = 2
		prior.UpdatedAt = *d.PreparedUpdatedAt
		digest, err := WorkerDecisionDeliveryTaskDigestV3(prior)
		if err != nil || digest != d.Consent.PreparedTaskDigest {
			return ErrConflict
		}
	}
	return nil
}

// PrepareWorkerDecisionDeliveryBoundedV3 在原普通 Task1 上冻结明确模式，不创建同意或实例。
func (t *Task) PrepareWorkerDecisionDeliveryBoundedV3(b WorkflowBinding) error {
	if t.SchemaVersion != SchemaVersion || t.WorkerDecisionThroughReviewAcceptance != nil || t.Definition.IssueSource != nil || t.State != Active || t.Completion != nil ||
		t.WorkflowBinding != nil || !b.HasWorkerDecisionDeliveryBoundedV3() || b.ValidateWorkerDecisionDeliveryBoundedV3() != nil || b.AuthorizedRevision != t.Revision || b.Attached ||
		b.DecisionThroughReviewBounded.GoalID == t.ID || b.DecisionThroughReviewBounded.AcceptanceDigest != t.Definition.AcceptanceDigest ||
		b.DefinitionID != "wfl_task_parallel_v2_plan_"+string(t.ID) || t.Progress.Summary != "" || !slices.Equal(t.Progress.Remaining, t.Definition.Acceptance) {
		return ErrConflict
	}
	c := b
	p := *b.DecisionThroughReviewBounded
	c.DecisionThroughReviewBounded = &p
	t.SchemaVersion = WorkerDecisionDeliveryBoundedSchemaVersionV3
	t.WorkflowBinding = &c
	return nil
}

// AttachWorkerDecisionDeliveryBoundedV3 在原 Task2 上保留经过 App 核验的实际 Created 同意 pin。
func (t *Task) AttachWorkerDecisionDeliveryBoundedV3(wid, sequence string, pin WorkerDecisionDeliveryBoundedConsentPinV3) error {
	if validateWorkerDecisionDeliveryBoundedTaskV3(*t) != nil || t.Revision != 2 || t.WorkflowBinding.Attached || t.WorkflowBinding.WorkflowID != wid || t.WorkflowBinding.PreparedGoalSequenceDigest != sequence ||
		!validWorkerDecisionDeliveryBoundedConsentV3(pin) || pin.GoalDigest != t.WorkflowBinding.DecisionThroughReviewBounded.GoalDigest {
		return ErrConflict
	}
	d, err := WorkerDecisionDeliveryTaskDigestV3(*t)
	if err != nil || d != pin.PreparedTaskDigest {
		return ErrConflict
	}
	b := *t.WorkflowBinding
	source := *b.DecisionThroughReviewBounded
	source.Consent = &pin
	preparedAt := t.UpdatedAt
	source.PreparedUpdatedAt = &preparedAt
	b.DecisionThroughReviewBounded = &source
	b.Attached = true
	b.GoalSequenceDigest = sequence
	t.WorkflowBinding = &b
	return nil
}

func validateWorkerDecisionDeliveryBoundedTransitionV3(prior, next Task, assigned bool, action GoalParallelBatchCASActionV1) error {
	if assigned || prior.ID != next.ID || prior.WorkspaceHash != next.WorkspaceHash || prior.Revision+1 != next.Revision || !prior.CreatedAt.Equal(next.CreatedAt) ||
		!reflect.DeepEqual(prior.Definition, next.Definition) || !reflect.DeepEqual(prior.Progress, next.Progress) || prior.State != Active || prior.Completion != nil ||
		prior.ValidateSchema() != nil || validateWorkerDecisionDeliveryBoundedTaskV3(next) != nil {
		return ErrConflict
	}
	switch action {
	case WorkerDecisionDeliveryBoundedCASPrepareV3:
		if prior.SchemaVersion != SchemaVersion || prior.Definition.IssueSource != nil || prior.WorkflowBinding != nil || next.WorkflowBinding.Attached || next.WorkflowBinding.AuthorizedRevision != prior.Revision {
			return ErrConflict
		}
	case WorkerDecisionDeliveryBoundedCASAttachV3:
		if prior.SchemaVersion != WorkerDecisionDeliveryBoundedSchemaVersionV3 || !prior.WorkflowBinding.HasWorkerDecisionDeliveryBoundedV3() || prior.WorkflowBinding.Attached || !next.WorkflowBinding.Attached {
			return ErrConflict
		}
		expected := prior
		if expected.AttachWorkerDecisionDeliveryBoundedV3(next.WorkflowBinding.WorkflowID, next.WorkflowBinding.GoalSequenceDigest, *next.WorkflowBinding.DecisionThroughReviewBounded.Consent) != nil ||
			!reflect.DeepEqual(expected.WorkflowBinding, next.WorkflowBinding) {
			return ErrConflict
		}
	default:
		return ErrConflict
	}
	return nil
}
