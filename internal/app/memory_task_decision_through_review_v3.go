// [INPUT]: 原决策交付通过审阅的明确已接受任务、同一完整原 scope/交接/启动审阅及独立标准选择。
// [OUTPUT]: 仅含真实原接受及独立审查来源的有界元数据审阅。
// [POS]: 不捕获、不导入、不召回任何 Memory；旧通用来源拒绝保持不变；不授予权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"reflect"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/memory"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

// WorkerDecisionThroughReviewMemorySourceSelectionV3 仅显式选择原独立已接受事实；
// 不接受调用者自报的正文、Run、验收结论、审批或新目标。
type WorkerDecisionThroughReviewMemorySourceSelectionV3 struct {
	TaskID                   TaskID
	TaskRevision             uint64
	WorkflowID               workflow.ID
	GoalSequenceDigest       string
	AcceptanceDecisionDigest string
	CriterionID              string
	TTL                      time.Duration
}

// WorkerDecisionThroughReviewMemorySourceV3 是新模式专属来源元数据，
// 无原报告、提示、用户接受理由、工具实参、候选正文或任何权限。
type WorkerDecisionThroughReviewMemorySourceV3 struct {
	Version                  int          `json:"version"`
	PlanMode                 string       `json:"plan_mode"`
	WorkspaceHash            string       `json:"workspace_hash"`
	StateScopeHash           string       `json:"state_scope_hash"`
	TaskID                   TaskID       `json:"task_id"`
	TaskRevision             uint64       `json:"task_revision"`
	TaskDigest               string       `json:"task_digest"`
	GoalID                   TaskID       `json:"goal_id"`
	GoalRevision             uint64       `json:"goal_revision"`
	GoalDigest               string       `json:"goal_digest"`
	GoalSequenceDigest       string       `json:"goal_sequence_digest"`
	WorkflowID               workflow.ID  `json:"workflow_id"`
	WorkflowHeadSequence     uint64       `json:"workflow_head_sequence"`
	WorkflowHeadHash         string       `json:"workflow_head_hash"`
	ExecutionDigest          string       `json:"execution_digest"`
	LaunchReviewDigest       string       `json:"launch_review_digest"`
	ProviderReviewDigest     string       `json:"provider_review_digest"`
	AcceptanceReviewDigest   string       `json:"acceptance_review_digest"`
	AcceptanceDecisionDigest string       `json:"acceptance_decision_digest"`
	AcceptanceReceiptDigest  string       `json:"acceptance_receipt_digest"`
	AcceptedAt               time.Time    `json:"accepted_at"`
	WorkspaceObservation     string       `json:"workspace_observation"`
	VerificationDigest       string       `json:"verification_digest"`
	ResearchProvenanceDigest string       `json:"research_provenance_digest"`
	ReportSHA256             string       `json:"report_sha256"`
	ReportBytes              int64        `json:"report_bytes"`
	MarkerSHA256             string       `json:"marker_sha256"`
	MarkerBytes              int64        `json:"marker_bytes"`
	ReviewOutputSHA256       string       `json:"review_output_sha256"`
	ReviewOutputBytes        int64        `json:"review_output_bytes"`
	ReviewRunID              domain.RunID `json:"review_run_id"`
	ReviewTerminalSequence   uint64       `json:"review_terminal_sequence"`
	ReviewTerminalEventHash  string       `json:"review_terminal_event_hash"`
	ReviewTerminalAt         time.Time    `json:"review_terminal_at"`
	AcceptanceDigest         string       `json:"acceptance_digest"`
	CriterionID              string       `json:"criterion_id"`
	CriterionStatementSHA256 string       `json:"criterion_statement_sha256"`
	CriterionStatementBytes  int          `json:"criterion_statement_bytes"`
	CriterionRequired        bool         `json:"criterion_required"`
	CriterionCheckIDs        []string     `json:"criterion_check_ids"`
}

// WorkerDecisionThroughReviewMemorySourceReviewV3 仅展示原现场仍可复核的来源。
// 不证明候选已保存、已应用或有效，更不表示后续 Run 获准。
type WorkerDecisionThroughReviewMemorySourceReviewV3 struct {
	Version               int                                       `json:"version"`
	Source                WorkerDecisionThroughReviewMemorySourceV3 `json:"source"`
	ExpiresAt             time.Time                                 `json:"expires_at"`
	ReviewOnly            bool                                      `json:"review_only"`
	PersistedByThisReview bool                                      `json:"persisted_by_this_review"`
	Applied               bool                                      `json:"applied"`
	Authority             bool                                      `json:"authority"`
	Digest                string                                    `json:"digest"`
}

func decisionThroughReviewMemoryBareHashV3(value string) bool {
	raw, err := hex.DecodeString(value)
	return err == nil && len(raw) == 32 && hex.EncodeToString(raw) == value &&
		validIssueDigest("sha256:"+value)
}

func validateDecisionThroughReviewMemorySelectionV3(selection WorkerDecisionThroughReviewMemorySourceSelectionV3) error {
	if !taskPlannerTextAllowed(string(selection.TaskID)) || selection.TaskRevision != 4 ||
		!workflow.IsTaskParallelDecisionDeliveryWorkflowIDV2(selection.WorkflowID) ||
		!validIssueDigest(selection.GoalSequenceDigest) || !validIssueDigest(selection.AcceptanceDecisionDigest) ||
		!contract.ValidAcceptanceIdentifier(selection.CriterionID) {
		return fmt.Errorf("%w: explicit accepted through-review source selection is required", ErrTaskConflict)
	}
	return nil
}

// projectDecisionThroughReviewMemorySourceV3 仅消费专属冷读结果中的已验证坐标。
// 它不是验证授权的入口；公开方法必须先后调用真实 accepted reader。
func projectDecisionThroughReviewMemorySourceV3(result WorkerDecisionThroughReviewAcceptanceResultV3, selection WorkerDecisionThroughReviewMemorySourceSelectionV3, ttl time.Duration, now time.Time) (WorkerDecisionThroughReviewMemorySourceReviewV3, error) {
	var empty WorkerDecisionThroughReviewMemorySourceReviewV3
	if err := validateDecisionThroughReviewMemorySelectionV3(selection); err != nil {
		return empty, err
	}
	normalized, err := memory.NormalizeTTL(ttl)
	if err != nil || normalized != ttl || ttl <= 0 || now.IsZero() || now.Location() != time.UTC {
		return empty, fmt.Errorf("%w: exact safe source retention is required", memory.ErrConflict)
	}
	a, r := result.Acceptance, result.Review
	evidence := r.Evidence
	if result.Version != 1 || r.Version != 1 || r.VisibleStatus != "waiting_human" || result.TaskID != selection.TaskID || result.TaskRevision != selection.TaskRevision || result.TaskState != task.Completed ||
		!result.HumanAccepted || !result.TaskCompleted || result.GoalAdvanced || result.WorkflowFinished || result.AcceptedPrefix != 1 || result.Total != 1 ||
		r.TaskID != result.TaskID || r.TaskRevision != 3 || result.GoalID == result.TaskID || result.GoalID != r.GoalID || result.GoalRevision != r.GoalRevision || result.GoalRevision != 1 ||
		r.WorkflowID != selection.WorkflowID || r.GoalSequenceDigest != selection.GoalSequenceDigest || r.WorkflowHeadSequence != 29 ||
		!r.HostClosed || r.RunCount != 5 || r.ActualModelRequests != 6 ||
		a.Version != 1 || !a.Accepted || a.TaskID != r.TaskID || a.TaskRevision != r.TaskRevision || a.GoalID != r.GoalID || a.GoalRevision != r.GoalRevision ||
		a.GoalSequenceDigest != r.GoalSequenceDigest || a.GoalDigest != r.GoalDigest || a.PriorTaskDigest != r.PriorTaskDigest ||
		!a.PriorTaskUpdatedAt.Equal(r.PriorTaskUpdatedAt) || a.WorkspaceHash != r.WorkspaceHash || a.StateScopeHash != r.StateScopeHash ||
		a.WorkflowID != string(r.WorkflowID) || a.WorkflowHeadSequence != r.WorkflowHeadSequence || a.WorkflowHeadHash != r.WorkflowHeadHash ||
		a.LaunchReviewDigest != r.LaunchReviewDigest || a.ExecutionDigest != r.ExecutionDigest || a.WorkspaceObservation != r.WorkspaceObservation ||
		a.VerificationDigest != r.VerificationDigest || a.ResearchProvenanceDigest != r.ResearchProvenanceDigest ||
		a.ReviewDigest != r.ReviewDigest || a.DecisionDigest != selection.AcceptanceDecisionDigest ||
		!a.Evidence.Equal(evidence) {
		return empty, fmt.Errorf("%w: no matching accepted through-review task source", ErrTaskUnverified)
	}
	wantReceipt, err := decisionThroughReviewAcceptanceReceiptV3(WorkerDecisionThroughReviewAcceptanceDecisionV3{Review: r, AcceptAndComplete: true, Reason: a.Reason, AcceptedAt: a.AcceptedAt})
	if err != nil || !reflect.DeepEqual(wantReceipt, a) {
		return empty, ErrTaskUnverified
	}
	for _, d := range []string{result.TaskDigest, r.PriorTaskDigest, r.GoalDigest, r.WorkspaceHash, r.StateScopeHash,
		r.GoalSequenceDigest, r.ExecutionDigest, r.LaunchReviewDigest, r.ProviderReviewDigest, r.ReviewDigest,
		r.VerificationDigest, r.ResearchProvenanceDigest, r.WorkspaceObservation, r.ExecutionEvidenceDigest,
		evidence.AcceptanceDigest, a.DecisionDigest} {
		if !validIssueDigest(d) {
			return empty, ErrTaskUnverified
		}
	}
	if !decisionThroughReviewMemoryBareHashV3(r.WorkflowHeadHash) || !decisionThroughReviewMemoryBareHashV3(evidence.EventHash) ||
		evidence.RunID == "" || evidence.Sequence == 0 || evidence.WorkflowID != string(r.WorkflowID) || evidence.EvidenceRef == nil ||
		*evidence.EvidenceRef != r.ReportRef || r.ReportRef.MediaType != "application/json" || r.ReportRef.TruncatedPreview != "" ||
		r.ReportRef.SHA256 != r.VerificationDigest || r.ReportRef.Bytes <= 0 ||
		r.Report.ReviewRunID != evidence.RunID || r.Report.WorkerRunID == "" || r.Report.ProgramRunID == "" ||
		r.Report.WorkerRunID == evidence.RunID || r.Report.ProgramRunID == evidence.RunID || r.Report.WorkerRunID == r.Report.ProgramRunID {
		return empty, ErrTaskUnverified
	}
	markerSHA, markerBytes := workflow.TaskParallelDecisionDeliveryExpectedMarkerV2()
	if r.MarkerSHA256 != markerSHA || r.MarkerBytes != markerBytes || len(r.Runs) != 5 {
		return empty, ErrTaskUnverified
	}
	roles := [5]string{"research-a", "research-b", "worker", "program", "review"}
	counts := [5]uint64{1, 1, 2, 0, 2}
	seen := make(map[domain.RunID]bool, 5)
	for i, row := range r.Runs {
		if row.StepID != roles[i] || row.RunID == "" || seen[row.RunID] || row.ModelRequests != counts[i] || row.PhysicalRequests != counts[i] ||
			row.CreationAnchor.Sequence != 1 || row.RunHead.Sequence <= row.CreationAnchor.Sequence ||
			!decisionThroughReviewMemoryBareHashV3(row.CreationAnchor.EventHash) || !decisionThroughReviewMemoryBareHashV3(row.RunHead.EventHash) ||
			!validIssueDigest(row.OutputRef.SHA256) || row.OutputRef.Bytes <= 0 || row.OutputRef.MediaType != "application/json" || row.OutputRef.TruncatedPreview != "" {
			return empty, ErrTaskUnverified
		}
		seen[row.RunID] = true
	}
	reviewer := r.Runs[4]
	if r.Runs[2].RunID != r.Report.WorkerRunID || r.Runs[3].RunID != r.Report.ProgramRunID || reviewer.RunID != evidence.RunID ||
		reviewer.RunHead.Sequence != evidence.Sequence || reviewer.RunHead.EventHash != evidence.EventHash {
		return empty, ErrTaskUnverified
	}
	// 专属合成入口仍由 accepted reader 复核当前完整原 Task 定义。
	// 旧通用 GetTask 不负责新模式；不可通过它读取或放宽资格。
	def := WorkerDecisionDeliverySyntheticTaskDefinitionV2()
	acceptance, err := contract.NewAcceptanceContract(def.Criteria)
	if err != nil || acceptance.Digest != evidence.AcceptanceDigest ||
		r.Report.Evaluation.AcceptanceDigest != acceptance.Digest || r.Report.Evaluation.Verdict != contract.VerdictPassed ||
		len(acceptance.Criteria) != 1 || len(r.Report.Evaluation.Criteria) != 1 {
		return empty, ErrTaskUnverified
	}
	criterion, verdict := acceptance.Criteria[0], r.Report.Evaluation.Criteria[0]
	if len(r.Remaining) != 1 || r.Remaining[0] != criterion.Statement || criterion.ID != selection.CriterionID || !criterion.Required || len(criterion.Checks) == 0 ||
		verdict.CriterionID != criterion.ID || !verdict.Required || verdict.Verdict != contract.VerdictPassed ||
		!utf8.ValidString(criterion.Statement) || len(criterion.Statement) == 0 || len(criterion.Statement) > 4096 ||
		!bytes.Equal([]byte(criterion.Statement), contract.Redact([]byte(criterion.Statement))) {
		return empty, ErrTaskUnverified
	}
	// 保留期从真实已验证的独立 Reviewer 终态 UTC 计算，不从再次审阅
	// 或用户后来接受的时间延长。未来时钟或未证实先后顺序一律停止。
	terminal := r.ReviewerTerminalAt
	accepted := a.AcceptedAt
	if terminal.IsZero() || terminal.Location() != time.UTC || accepted.IsZero() || accepted.Location() != time.UTC ||
		accepted.Before(terminal) || now.Before(accepted) {
		return empty, ErrTaskUnverified
	}
	expires := terminal.Add(ttl)
	if !expires.After(now) {
		return empty, fmt.Errorf("%w: original accepted source retention expired", memory.ErrConflict)
	}
	receiptDigest, err := canonicaljson.Fingerprint("cairn.memory.decision-through-review-v3.accepted-receipt.v1", a)
	if err != nil {
		return empty, err
	}
	source := WorkerDecisionThroughReviewMemorySourceV3{
		Version: 3, PlanMode: workflow.TaskParallelDecisionDeliveryModeV2,
		WorkspaceHash: r.WorkspaceHash, StateScopeHash: r.StateScopeHash,
		TaskID: result.TaskID, TaskRevision: result.TaskRevision, TaskDigest: result.TaskDigest,
		GoalID: result.GoalID, GoalRevision: result.GoalRevision, GoalDigest: r.GoalDigest, GoalSequenceDigest: r.GoalSequenceDigest,
		WorkflowID: r.WorkflowID, WorkflowHeadSequence: r.WorkflowHeadSequence, WorkflowHeadHash: r.WorkflowHeadHash,
		ExecutionDigest: r.ExecutionDigest, LaunchReviewDigest: r.LaunchReviewDigest, ProviderReviewDigest: r.ProviderReviewDigest,
		AcceptanceReviewDigest: a.ReviewDigest, AcceptanceDecisionDigest: a.DecisionDigest, AcceptanceReceiptDigest: receiptDigest, AcceptedAt: accepted,
		WorkspaceObservation: r.WorkspaceObservation, VerificationDigest: r.VerificationDigest, ResearchProvenanceDigest: r.ResearchProvenanceDigest,
		ReportSHA256: r.ReportRef.SHA256, ReportBytes: r.ReportRef.Bytes,
		MarkerSHA256: r.MarkerSHA256, MarkerBytes: r.MarkerBytes, ReviewOutputSHA256: reviewer.OutputRef.SHA256, ReviewOutputBytes: reviewer.OutputRef.Bytes,
		ReviewRunID: evidence.RunID, ReviewTerminalSequence: evidence.Sequence, ReviewTerminalEventHash: evidence.EventHash, ReviewTerminalAt: terminal,
		AcceptanceDigest: acceptance.Digest, CriterionID: criterion.ID, CriterionStatementSHA256: taskParallelEvidenceDigestV2([]byte(criterion.Statement)),
		CriterionStatementBytes: len(criterion.Statement), CriterionRequired: criterion.Required, CriterionCheckIDs: slices.Clone(criterion.Checks),
	}
	review := WorkerDecisionThroughReviewMemorySourceReviewV3{Version: 3, Source: source, ExpiresAt: expires, ReviewOnly: true}
	review.Digest, err = canonicaljson.Fingerprint("cairn.memory.decision-through-review-v3.source-review.v1", review)
	if err != nil {
		return empty, err
	}
	return review, nil
}

// PreviewWorkerDecisionThroughReviewMemorySourceV3 从真实专属已接受读取两次
// 复核原 scope、已接受 Task4及独立报告。只返回来源元数据；不会捕获、存储、
// 应用任何记忆，不改变等待人工验收的旧事实或生成权限。
func (service Service) PreviewWorkerDecisionThroughReviewMemorySourceV3(ctx context.Context, scope TaskScope, originalHandoff []byte, launch WorkerDecisionThroughReviewLaunchReviewV2, hostID string, selection WorkerDecisionThroughReviewMemorySourceSelectionV3) (WorkerDecisionThroughReviewMemorySourceReviewV3, error) {
	var empty WorkerDecisionThroughReviewMemorySourceReviewV3
	if err := validateDecisionThroughReviewMemorySelectionV3(selection); err != nil {
		return empty, err
	}
	if len(originalHandoff) == 0 || len(originalHandoff) > GoalHandoffMaxBytes || selection.TaskID != TaskID(launch.Prepared.Identity.TaskID) ||
		selection.WorkflowID != launch.Prepared.WorkflowID || selection.GoalSequenceDigest != launch.Prepared.Identity.GoalSequenceDigest {
		return empty, ErrTaskConflict
	}
	ttl, err := memory.NormalizeTTL(selection.TTL)
	if err != nil {
		return empty, err
	}
	handoff := slices.Clone(originalHandoff)
	first, err := service.ReadWorkerDecisionThroughReviewAcceptedV3(ctx, scope, handoff, launch, hostID)
	if err != nil {
		return empty, err
	}
	proposed, err := projectDecisionThroughReviewMemorySourceV3(first, selection, ttl, time.Now().UTC())
	if err != nil {
		return empty, err
	}
	second, err := service.ReadWorkerDecisionThroughReviewAcceptedV3(ctx, scope, handoff, launch, hostID)
	if err != nil {
		return empty, err
	}
	confirmed, err := projectDecisionThroughReviewMemorySourceV3(second, selection, ttl, time.Now().UTC())
	if err != nil {
		return empty, err
	}
	if !reflect.DeepEqual(first, second) || !reflect.DeepEqual(proposed, confirmed) {
		return empty, fmt.Errorf("%w: original accepted memory source changed during read", memory.ErrConflict)
	}
	return confirmed, nil
}
