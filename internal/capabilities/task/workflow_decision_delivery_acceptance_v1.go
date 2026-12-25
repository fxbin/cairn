// [INPUT]: 原 schema4 已挂接 Task、独立实际验收审阅及明确用户接受声明。
// [OUTPUT]: 仅一次 schema5 完成形状及原 Task3 的可复核语义摘要；不写工作流或 Goal。
// [POS]: 纯 Task 领域；应用层负责原证据、用户决定和排他租约的真实性核验。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package task

import (
	"encoding/hex"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/fxbin/cairn/internal/canonicaljson"
)

const (
	// WorkerDecisionDeliveryAcceptedSchemaVersionV3 让不理解专属完成的新旧客户端拒读而非忽略接受凭据。
	WorkerDecisionDeliveryAcceptedSchemaVersionV3 = 5
	// WorkerDecisionThroughReviewCASCompleteV1 只允许同一专属任务的一次人工接受和完成 CAS。
	WorkerDecisionThroughReviewCASCompleteV1 GoalParallelBatchCASActionV1 = "accept_complete_decision_through_review_v1"
	// workerDecisionThroughReviewFinalSequenceV1 保持原 schema6 工作流29个事实不变。
	workerDecisionThroughReviewFinalSequenceV1 = 29
	// workerDecisionThroughReviewMaxReportBytesV1 与原专属报告制品边界相同。
	workerDecisionThroughReviewMaxReportBytesV1 = 256 * 1024
)

// WorkerDecisionThroughReviewAcceptanceV1 保存用户明确接受与原完成依据在同一 Task 行的不可变坐标，不自行认证权限。
type WorkerDecisionThroughReviewAcceptanceV1 struct {
	Version                  int       `json:"version"`
	TaskID                   ID        `json:"task_id"`
	TaskRevision             uint64    `json:"task_revision"`
	PriorTaskDigest          string    `json:"prior_task_digest"`
	PriorTaskUpdatedAt       time.Time `json:"prior_task_updated_at"`
	GoalID                   ID        `json:"goal_id"`
	GoalRevision             uint64    `json:"goal_revision"`
	GoalDigest               string    `json:"goal_digest"`
	GoalSequenceDigest       string    `json:"goal_sequence_digest"`
	WorkspaceHash            string    `json:"workspace_hash"`
	StateScopeHash           string    `json:"state_scope_hash"`
	WorkflowID               string    `json:"workflow_id"`
	WorkflowHeadSequence     uint64    `json:"workflow_head_sequence"`
	WorkflowHeadHash         string    `json:"workflow_head_hash"`
	LaunchReviewDigest       string    `json:"launch_review_digest"`
	ExecutionDigest          string    `json:"execution_digest"`
	WorkspaceObservation     string    `json:"workspace_observation"`
	VerificationDigest       string    `json:"verification_digest"`
	ResearchProvenanceDigest string    `json:"research_provenance_digest"`
	ReviewDigest             string    `json:"review_digest"`
	DecisionDigest           string    `json:"decision_digest"`
	Accepted                 bool      `json:"accepted"`
	Reason                   string    `json:"reason"`
	AcceptedAt               time.Time `json:"accepted_at"`
	Evidence                 Evidence  `json:"evidence"`
}

// hasWorkerDecisionThroughReviewAcceptanceV1 同时拒绝只带保留版本或只带凭据的残缺声明。
func (current Task) hasWorkerDecisionThroughReviewAcceptanceV1() bool {
	return current.SchemaVersion == WorkerDecisionDeliveryAcceptedSchemaVersionV3 || current.WorkerDecisionThroughReviewAcceptance != nil
}

// WorkerDecisionDeliveryTaskDigestV3 固定持久任务的完整有类型语义，不使用外部返回的摘要或任意 JSON。
func WorkerDecisionDeliveryTaskDigestV3(current Task) (string, error) {
	if err := current.ValidateSchema(); err != nil {
		return "", err
	}
	return canonicaljson.Fingerprint("cairn.task.worker-decision-delivery-row.v3", current)
}

// workerDecisionThroughReviewBareHashV1 校验原工作流及 Run 的非初始裸小写哈希。
func workerDecisionThroughReviewBareHashV1(value string) bool {
	raw, err := hex.DecodeString(value)
	return err == nil && len(raw) == 32 && hex.EncodeToString(raw) == value && strings.Trim(value, "0") != ""
}

// validateWorkerDecisionThroughReviewReceiptV1 校验准确的完成坐标和原绑定；实际证据和明确决定由应用层重读。
func validateWorkerDecisionThroughReviewReceiptV1(current Task, r WorkerDecisionThroughReviewAcceptanceV1) error {
	b := current.WorkflowBinding
	if b == nil || !b.HasWorkerDecisionDeliveryV2() || b.ValidateWorkerDecisionDeliveryV2() != nil || !b.Attached || b.AuthorizedRevision != 1 ||
		r.Version != 1 || !r.Accepted || r.TaskID != current.ID || r.TaskRevision != 3 || r.GoalID != b.DecisionThroughReview.GoalID ||
		r.GoalRevision != b.DecisionThroughReview.GoalRevision || r.GoalRevision != 1 || r.GoalSequenceDigest != b.GoalSequenceDigest ||
		r.WorkspaceHash != current.WorkspaceHash || r.StateScopeHash != b.DecisionThroughReview.StateScopeHash || r.WorkflowID != b.WorkflowID ||
		r.WorkflowHeadSequence != workerDecisionThroughReviewFinalSequenceV1 || !workerDecisionThroughReviewBareHashV1(r.WorkflowHeadHash) ||
		r.AcceptedAt.IsZero() || r.AcceptedAt.Location() != time.UTC || r.PriorTaskUpdatedAt.IsZero() || !r.AcceptedAt.After(r.PriorTaskUpdatedAt) ||
		r.PriorTaskUpdatedAt.Before(current.CreatedAt) {
		return ErrConflict
	}
	reason, err := cleanText(r.Reason, false)
	if err != nil || reason != r.Reason || len(reason) > 1024 || strings.ContainsFunc(r.Reason, unicode.IsControl) {
		return ErrConflict
	}
	for _, value := range []string{r.PriorTaskDigest, r.GoalDigest, r.WorkspaceHash, r.StateScopeHash, r.GoalSequenceDigest, r.LaunchReviewDigest, r.ExecutionDigest,
		r.WorkspaceObservation, r.VerificationDigest, r.ResearchProvenanceDigest, r.ReviewDigest, r.DecisionDigest} {
		if !validGoalParallelBatchDigestV1(value) {
			return ErrConflict
		}
	}
	e := r.Evidence
	ref := e.EvidenceRef
	if !strings.HasPrefix(string(e.RunID), "run_") || len(e.RunID) <= 4 || len(e.RunID) > 128 || e.Sequence == 0 || e.Sequence > math.MaxInt64 ||
		!workerDecisionThroughReviewBareHashV1(e.EventHash) || e.WorkflowID != b.WorkflowID || e.AcceptanceDigest != b.DecisionThroughReview.AcceptanceDigest ||
		e.AcceptanceDigest != current.Definition.AcceptanceDigest || ref == nil || !validGoalParallelBatchDigestV1(ref.SHA256) ||
		ref.MediaType != "application/json" || ref.Bytes <= 0 || ref.Bytes > workerDecisionThroughReviewMaxReportBytesV1 || ref.TruncatedPreview != "" {
		return ErrConflict
	}
	if _, found, e := current.Definition.Contract(); e != nil || !found {
		return ErrConflict
	}
	return nil
}

// workerDecisionThroughReviewPriorTaskV1 由当前已完成行恢复原冻结准备事实，并核摘要；仅供独立对照。
func workerDecisionThroughReviewPriorTaskV1(current Task) (Task, error) {
	r := current.WorkerDecisionThroughReviewAcceptance
	if r == nil {
		return Task{}, ErrConflict
	}
	prior := current
	prior.SchemaVersion = WorkerDecisionDeliverySchemaVersionV2
	prior.Revision = r.TaskRevision
	prior.State = Active
	prior.Completion = nil
	prior.WorkerDecisionThroughReviewAcceptance = nil
	prior.Progress.Remaining = append([]string(nil), current.Definition.Acceptance...)
	prior.UpdatedAt = r.PriorTaskUpdatedAt
	if err := validateWorkerDecisionDeliveryTaskV2(prior); err != nil {
		return Task{}, err
	}
	digest, err := WorkerDecisionDeliveryTaskDigestV3(prior)
	if err != nil || digest != r.PriorTaskDigest {
		return Task{}, ErrConflict
	}
	return prior, nil
}

// validateWorkerDecisionThroughReviewCompletedV1 拒绝旧版本夹带、丢失凭据、非终态或非原 Task3 的完成。
func validateWorkerDecisionThroughReviewCompletedV1(current Task) error {
	r := current.WorkerDecisionThroughReviewAcceptance
	if current.SchemaVersion != WorkerDecisionDeliveryAcceptedSchemaVersionV3 || r == nil || current.State != Completed || current.Revision != 4 ||
		current.Completion == nil || current.Progress.Remaining != nil || current.Progress.Summary != "" || current.Definition.IssueSource != nil ||
		!current.UpdatedAt.Equal(r.AcceptedAt) || !current.Completion.Equal(r.Evidence) ||
		validateWorkerDecisionThroughReviewReceiptV1(current, *r) != nil {
		return ErrConflict
	}
	_, err := workerDecisionThroughReviewPriorTaskV1(current)
	return err
}

// WorkerDecisionThroughReviewPriorTaskV1 从真实已完成行验证并还原原任务语义摘要；不把旧修订当作当前持久状态或执行权限。
func WorkerDecisionThroughReviewPriorTaskV1(current Task) (Task, error) {
	if err := validateWorkerDecisionThroughReviewCompletedV1(current); err != nil {
		return Task{}, err
	}
	return workerDecisionThroughReviewPriorTaskV1(current)
}

// CompleteWorkerDecisionThroughReviewV1 仅构造一次专属完成候选，保留原修订供 SQLite 验收 CAS；不触及 Goal 或工作流。
func (current *Task) CompleteWorkerDecisionThroughReviewV1(receipt WorkerDecisionThroughReviewAcceptanceV1, evidence Evidence) error {
	if validateWorkerDecisionDeliveryTaskV2(*current) != nil || current.Revision != 3 || !current.WorkflowBinding.Attached ||
		current.Progress.Summary != "" || !slices.Equal(current.Progress.Remaining, current.Definition.Acceptance) ||
		!current.UpdatedAt.Equal(receipt.PriorTaskUpdatedAt) || !evidence.Equal(receipt.Evidence) ||
		validateWorkerDecisionThroughReviewReceiptV1(*current, receipt) != nil {
		return ErrConflict
	}
	digest, err := WorkerDecisionDeliveryTaskDigestV3(*current)
	if err != nil || digest != receipt.PriorTaskDigest {
		return ErrConflict
	}
	next := *current
	next.SchemaVersion = WorkerDecisionDeliveryAcceptedSchemaVersionV3
	next.State = Completed
	next.Progress.Remaining = nil
	next.UpdatedAt = receipt.AcceptedAt
	next.Completion = cloneEvidence(&evidence)
	receipt.Evidence = *cloneEvidence(&receipt.Evidence)
	next.WorkerDecisionThroughReviewAcceptance = &receipt
	check := next
	check.Revision++
	if err = validateWorkerDecisionThroughReviewCompletedV1(check); err != nil {
		return err
	}
	*current = next
	return nil
}

// validateWorkerDecisionThroughReviewTransitionV1 在同一 CAS 中维持原冻结定义与绑定、时间和唯一验收证明。
func validateWorkerDecisionThroughReviewTransitionV1(prior, next Task, assigned bool, action GoalParallelBatchCASActionV1) error {
	if action != WorkerDecisionThroughReviewCASCompleteV1 || assigned || validateWorkerDecisionDeliveryTaskV2(prior) != nil ||
		validateWorkerDecisionThroughReviewCompletedV1(next) != nil || prior.Revision != 3 ||
		prior.Progress.Summary != "" || !slices.Equal(prior.Progress.Remaining, prior.Definition.Acceptance) {
		return ErrConflict
	}
	original, err := workerDecisionThroughReviewPriorTaskV1(next)
	if err != nil || !reflect.DeepEqual(prior, original) {
		return ErrConflict
	}
	return nil
}
