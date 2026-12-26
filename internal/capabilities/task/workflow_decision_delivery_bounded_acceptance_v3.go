// [INPUT]: 原 schema6 已挂接 Task、原 schema7 证据及明确独立人工接受。
// [OUTPUT]: 专属 schema7 Task4 和原 Task3 语义复核，拒绝通用完成。
// [POS]: App 验证真实证据，SQLite 单次 CAS；不授予执行权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package task

import (
	"github.com/fxbin/cairn/internal/contract"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	WorkerDecisionDeliveryBoundedAcceptedSchemaVersionV3                              = 7
	WorkerDecisionThroughReviewBoundedCASCompleteV3      GoalParallelBatchCASActionV1 = "accept_complete_decision_through_review_bounded_v3"
)

// validateWorkerDecisionThroughReviewBoundedReceiptV3 校验准确的完成坐标和原绑定；实际证据和明确决定由应用层重读。
func validateWorkerDecisionThroughReviewBoundedReceiptV3(current Task, r WorkerDecisionThroughReviewAcceptanceV1) error {
	b := current.WorkflowBinding
	if b == nil || !b.HasWorkerDecisionDeliveryBoundedV3() || b.ValidateWorkerDecisionDeliveryBoundedV3() != nil || !b.Attached || b.AuthorizedRevision != 1 ||
		r.Version != 2 || !r.Accepted || r.TaskID != current.ID || r.TaskRevision != 3 || r.GoalID != b.DecisionThroughReviewBounded.GoalID ||
		r.GoalRevision != b.DecisionThroughReviewBounded.GoalRevision || r.GoalRevision != 1 || r.GoalDigest != b.DecisionThroughReviewBounded.GoalDigest || r.GoalSequenceDigest != b.GoalSequenceDigest ||
		r.WorkspaceHash != current.WorkspaceHash || r.StateScopeHash != b.DecisionThroughReviewBounded.StateScopeHash || r.WorkflowID != b.WorkflowID ||
		r.WorkflowHeadSequence != workerDecisionThroughReviewFinalSequenceV1 || !workerDecisionThroughReviewBareHashV1(r.WorkflowHeadHash) ||
		r.AcceptedAt.IsZero() || r.AcceptedAt.Location() != time.UTC || r.PriorTaskUpdatedAt.IsZero() || !r.AcceptedAt.After(r.PriorTaskUpdatedAt) ||
		r.PriorTaskUpdatedAt.Before(current.CreatedAt) {
		return ErrConflict
	}
	reason, err := cleanText(r.Reason, false)
	if err != nil || reason != r.Reason || len(reason) > 1024 || !utf8.ValidString(reason) || string(contract.Redact([]byte(reason))) != reason || strings.ContainsFunc(r.Reason, unicode.IsControl) {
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
		!workerDecisionThroughReviewBareHashV1(e.EventHash) || e.WorkflowID != b.WorkflowID || e.AcceptanceDigest != b.DecisionThroughReviewBounded.AcceptanceDigest ||
		e.AcceptanceDigest != current.Definition.AcceptanceDigest || ref == nil || !validGoalParallelBatchDigestV1(ref.SHA256) ||
		ref.SHA256 != r.VerificationDigest || ref.MediaType != "application/json" || ref.Bytes <= 0 || ref.Bytes > workerDecisionThroughReviewMaxReportBytesV1 || ref.TruncatedPreview != "" {
		return ErrConflict
	}
	if _, found, e := current.Definition.Contract(); e != nil || !found {
		return ErrConflict
	}
	return nil
}

// workerDecisionThroughReviewBoundedPriorTaskV3 由当前已完成行恢复原冻结准备事实，并核摘要；仅供独立对照。
func workerDecisionThroughReviewBoundedPriorTaskV3(current Task) (Task, error) {
	r := current.WorkerDecisionThroughReviewAcceptance
	if r == nil {
		return Task{}, ErrConflict
	}
	prior := current
	prior.SchemaVersion = WorkerDecisionDeliveryBoundedSchemaVersionV3
	prior.Revision = r.TaskRevision
	prior.State = Active
	prior.Completion = nil
	prior.WorkerDecisionThroughReviewAcceptance = nil
	prior.Progress.Remaining = append([]string(nil), current.Definition.Acceptance...)
	prior.UpdatedAt = r.PriorTaskUpdatedAt
	if err := validateWorkerDecisionDeliveryBoundedTaskV3(prior); err != nil {
		return Task{}, err
	}
	digest, err := WorkerDecisionDeliveryTaskDigestV3(prior)
	if err != nil || digest != r.PriorTaskDigest {
		return Task{}, ErrConflict
	}
	return prior, nil
}

// validateWorkerDecisionThroughReviewBoundedCompletedV3 拒绝旧版本夹带、丢失凭据、非终态或非原 Task3 的完成。
func validateWorkerDecisionThroughReviewBoundedCompletedV3(current Task) error {
	r := current.WorkerDecisionThroughReviewAcceptance
	if current.SchemaVersion != WorkerDecisionDeliveryBoundedAcceptedSchemaVersionV3 || r == nil || current.State != Completed || current.Revision != 4 ||
		current.Completion == nil || current.Progress.Remaining != nil || current.Progress.Summary != "" || current.Definition.IssueSource != nil ||
		!current.UpdatedAt.Equal(r.AcceptedAt) || !current.Completion.Equal(r.Evidence) ||
		validateWorkerDecisionThroughReviewBoundedReceiptV3(current, *r) != nil {
		return ErrConflict
	}
	_, err := workerDecisionThroughReviewBoundedPriorTaskV3(current)
	return err
}

// WorkerDecisionThroughReviewBoundedPriorTaskV3 从真实已完成行验证并还原原任务语义摘要；不把旧修订当作当前持久状态或执行权限。
func WorkerDecisionThroughReviewBoundedPriorTaskV3(current Task) (Task, error) {
	if err := validateWorkerDecisionThroughReviewBoundedCompletedV3(current); err != nil {
		return Task{}, err
	}
	return workerDecisionThroughReviewBoundedPriorTaskV3(current)
}

// CompleteWorkerDecisionThroughReviewBoundedV3 仅构造一次专属完成候选，保留原修订供 SQLite 验收 CAS；不触及 Goal 或工作流。
func (current *Task) CompleteWorkerDecisionThroughReviewBoundedV3(receipt WorkerDecisionThroughReviewAcceptanceV1, evidence Evidence) error {
	if validateWorkerDecisionDeliveryBoundedTaskV3(*current) != nil || current.Revision != 3 || !current.WorkflowBinding.Attached ||
		current.Progress.Summary != "" || !slices.Equal(current.Progress.Remaining, current.Definition.Acceptance) ||
		!current.UpdatedAt.Equal(receipt.PriorTaskUpdatedAt) || !evidence.Equal(receipt.Evidence) ||
		validateWorkerDecisionThroughReviewBoundedReceiptV3(*current, receipt) != nil {
		return ErrConflict
	}
	digest, err := WorkerDecisionDeliveryTaskDigestV3(*current)
	if err != nil || digest != receipt.PriorTaskDigest {
		return ErrConflict
	}
	next := *current
	next.SchemaVersion = WorkerDecisionDeliveryBoundedAcceptedSchemaVersionV3
	next.State = Completed
	next.Progress.Remaining = nil
	next.UpdatedAt = receipt.AcceptedAt
	next.Completion = cloneEvidence(&evidence)
	receipt.Evidence = *cloneEvidence(&receipt.Evidence)
	next.WorkerDecisionThroughReviewAcceptance = &receipt
	check := next
	check.Revision++
	if err = validateWorkerDecisionThroughReviewBoundedCompletedV3(check); err != nil {
		return err
	}
	*current = next
	return nil
}

// validateWorkerDecisionThroughReviewBoundedTransitionV3 在同一 CAS 中维持原冻结定义与绑定、时间和唯一验收证明。
func validateWorkerDecisionThroughReviewBoundedTransitionV3(prior, next Task, assigned bool, action GoalParallelBatchCASActionV1) error {
	if action != WorkerDecisionThroughReviewBoundedCASCompleteV3 || assigned || validateWorkerDecisionDeliveryBoundedTaskV3(prior) != nil ||
		validateWorkerDecisionThroughReviewBoundedCompletedV3(next) != nil || prior.Revision != 3 ||
		prior.Progress.Summary != "" || !slices.Equal(prior.Progress.Remaining, prior.Definition.Acceptance) {
		return ErrConflict
	}
	original, err := workerDecisionThroughReviewBoundedPriorTaskV3(next)
	if err != nil || !reflect.DeepEqual(prior, original) {
		return ErrConflict
	}
	return nil
}
