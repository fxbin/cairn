// [INPUT]: 明确的原 V2 目标交接、有序已验收前缀、精确任务修订与通过标准。
// [OUTPUT]: 独立的 V2 已验收来源锚和只读结构化 Run 候选审阅摘要。
// [POS]: 仅从真实 Task/Workflow/Run 证据推导；不打开或写入记忆库，不注入上下文，不授予执行或晋升权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"time"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/memory"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

// TaskParallelMemorySelectionV2 只选择原已验收 V2 任务及精确标准；不能自报来源 Run 或验收证据。
type TaskParallelMemorySelectionV2 struct {
	TaskID             TaskID
	TaskRevision       uint64
	WorkflowID         workflow.ID
	GoalSequenceDigest string
	CriterionID        string
	TTL                time.Duration
}

// TaskParallelAcceptedCriterionV2 与旧线性来源合同分版；仅保留可重新核验的原证据定位和标准摘要。
type TaskParallelAcceptedCriterionV2 struct {
	Version                  int          `json:"version"`
	PlanMode                 string       `json:"plan_mode"`
	WorkspaceHash            string       `json:"workspace_hash"`
	TaskID                   TaskID       `json:"task_id"`
	TaskRevision             uint64       `json:"task_revision"`
	GoalTaskID               TaskID       `json:"goal_task_id"`
	GoalRevision             uint64       `json:"goal_revision"`
	GoalSequenceDigest       string       `json:"goal_sequence_digest"`
	GoalPosition             int          `json:"goal_position"`
	GoalCriterionID          string       `json:"goal_criterion_id"`
	WorkflowID               workflow.ID  `json:"workflow_id"`
	WorkflowSequence         uint64       `json:"workflow_sequence"`
	WorkflowHeadHash         string       `json:"workflow_head_hash"`
	DefinitionRevision       uint64       `json:"definition_revision"`
	DefinitionSHA256         string       `json:"definition_sha256"`
	ReviewedPlanDigest       string       `json:"reviewed_plan_digest"`
	ConfigFingerprint        string       `json:"config_fingerprint"`
	HostLaunchSHA256         string       `json:"host_launch_sha256"`
	GateSequence             uint64       `json:"gate_sequence"`
	GateEventHash            string       `json:"gate_event_hash"`
	GateReviewDigest         string       `json:"gate_review_digest"`
	VerificationDigest       string       `json:"verification_digest"`
	ResearchProvenanceDigest string       `json:"research_provenance_digest"`
	WorkspaceObservation     string       `json:"workspace_observation"`
	ReviewRunID              domain.RunID `json:"review_run_id"`
	ReviewTerminalSequence   uint64       `json:"review_terminal_sequence"`
	ReviewTerminalEventHash  string       `json:"review_terminal_event_hash"`
	ReviewOutputSHA256       string       `json:"review_output_sha256"`
	ReviewOutputBytes        int64        `json:"review_output_bytes"`
	AcceptanceDigest         string       `json:"acceptance_digest"`
	CriterionID              string       `json:"criterion_id"`
	CriterionStatementSHA256 string       `json:"criterion_statement_sha256"`
	CriterionStatementBytes  int          `json:"criterion_statement_bytes"`
	CriterionRequired        bool         `json:"criterion_required"`
	CriterionCheckIDs        []string     `json:"criterion_check_ids"`
}

// TaskParallelMemoryReviewV2 只表示此次拟议候选的来源审阅，不能说明库内已有记录、实际收益或准许捕获。
type TaskParallelMemoryReviewV2 struct {
	Version                      int                             `json:"version"`
	Source                       TaskParallelAcceptedCriterionV2 `json:"source"`
	CandidateID                  string                          `json:"candidate_id"`
	CandidateKind                string                          `json:"candidate_kind"`
	CandidateCreatedAt           time.Time                       `json:"candidate_created_at"`
	ExpiresAt                    time.Time                       `json:"expires_at"`
	CandidateTrustedVerification bool                            `json:"candidate_trusted_verification"`
	ProposedCandidateDigest      string                          `json:"proposed_candidate_digest"`
	ReviewOnly                   bool                            `json:"review_only"`
	PersistedByThisReview        bool                            `json:"persisted_by_this_review"`
	Digest                       string                          `json:"digest"`
}

// readAcceptedTaskParallelCriterionV2 只从原 V2 交接已核验的前缀选择当前明确的 Task，
// 再复核真实完成记录与独立人门。跨目标、跨序列、未完成或旧模式来源一律拒绝。
func (service Service) readAcceptedTaskParallelCriterionV2(ctx context.Context, scope TaskScope, hash string, originalHandoff []byte, selection TaskParallelMemorySelectionV2) (TaskParallelAcceptedCriterionV2, error) {
	var empty TaskParallelAcceptedCriterionV2
	scan, err := service.scanGoalParallelHandoffV2(ctx, scope, originalHandoff)
	if err != nil {
		return empty, err
	}
	preview := scan.preview
	if preview.SequenceVersion != goalParallelVersionV2 || preview.SequenceDigest != selection.GoalSequenceDigest ||
		preview.AcceptedPrefix <= 0 || preview.AcceptedPrefix > len(scan.candidates) {
		return empty, fmt.Errorf("%w: expected original accepted V2 goal sequence", ErrTaskConflict)
	}
	position := slices.IndexFunc(scan.candidates, func(c goalNextCandidate) bool { return c.TaskID == selection.TaskID })
	if position < 0 || position >= preview.AcceptedPrefix {
		return empty, fmt.Errorf("%w: selected task is not in this exact accepted V2 prefix", ErrTaskConflict)
	}
	item := scan.candidates[position]
	var current TaskView
	// 最近一次前缀扫描已冷读其最后一项；其余显式选中的历史项独立再读。
	if scan.predecessor != nil && scan.predecessor.ID == selection.TaskID {
		current = *scan.predecessor
	} else {
		current, err = service.GetTask(ctx, scope, selection.TaskID)
		if err != nil {
			return empty, err
		}
	}
	b := current.WorkflowBinding
	if current.ID != selection.TaskID || current.Revision != selection.TaskRevision || current.WorkspaceHash != hash ||
		current.State != task.Completed || current.Completion == nil || current.Definition.IssueSource != nil ||
		b == nil || !b.Attached || b.PlanMode != workflow.TaskParallelPlanMode ||
		b.WorkflowID != string(selection.WorkflowID) || b.PreparedGoalSequenceDigest != preview.SequenceDigest || b.GoalSequenceDigest != preview.SequenceDigest ||
		b.AuthorizedRevision != item.Plan.TaskRevision || b.DefinitionRevision != item.Plan.DefinitionRevision || b.ReviewedPlanDigest != item.Plan.Digest {
		return empty, fmt.Errorf("%w: selected accepted V2 task revision or original plan differs", ErrTaskConflict)
	}
	proof, err := readTaskParallelCompletionProofV2(ctx, scope.StateDir, hash, current)
	if err != nil {
		return empty, err
	}
	if proof.evidence == nil || !current.Completion.Equal(*proof.evidence) || proof.evidence.EvidenceRef == nil ||
		proof.created.TaskID != string(current.ID) || proof.created.GoalID != string(preview.GoalTaskID) ||
		proof.created.GoalRevision != preview.GoalRevision || proof.created.GoalSequenceDigest != preview.SequenceDigest ||
		proof.report == nil || proof.report.ResearchProvenance == nil || proof.report.Evaluation.Verdict != contract.VerdictPassed {
		return empty, fmt.Errorf("%w: accepted V2 task has no matching original evidence", ErrTaskUnverified)
	}
	acceptance, found, err := current.Definition.Contract()
	if err != nil || !found || acceptance.Digest != proof.report.Evaluation.AcceptanceDigest || acceptance.Digest != proof.evidence.AcceptanceDigest {
		return empty, fmt.Errorf("%w: accepted V2 contract differs", ErrStateCorrupt)
	}
	criterionIndex := slices.IndexFunc(acceptance.Criteria, func(c contract.AcceptanceCriterion) bool { return c.ID == selection.CriterionID })
	verdictIndex := slices.IndexFunc(proof.report.Evaluation.Criteria, func(c contract.CriterionVerdict) bool { return c.CriterionID == selection.CriterionID })
	if criterionIndex < 0 || verdictIndex < 0 {
		return empty, fmt.Errorf("%w: selected criterion is not part of this accepted V2 task", ErrTaskUnverified)
	}
	criterion := acceptance.Criteria[criterionIndex]
	verdict := proof.report.Evaluation.Criteria[verdictIndex]
	if verdict.Verdict != contract.VerdictPassed || verdict.Required != criterion.Required {
		return empty, fmt.Errorf("%w: selected criterion was not passed by this accepted V2 task", ErrTaskUnverified)
	}
	return TaskParallelAcceptedCriterionV2{
		Version: 2, PlanMode: workflow.TaskParallelPlanMode, WorkspaceHash: hash, TaskID: current.ID, TaskRevision: current.Revision,
		GoalTaskID: preview.GoalTaskID, GoalRevision: preview.GoalRevision, GoalSequenceDigest: preview.SequenceDigest, GoalPosition: position + 1, GoalCriterionID: item.CriterionID,
		WorkflowID: selection.WorkflowID, WorkflowSequence: proof.headSeq, WorkflowHeadHash: proof.headHash,
		DefinitionRevision: b.DefinitionRevision, DefinitionSHA256: b.DefinitionArtifact.SHA256, ReviewedPlanDigest: b.ReviewedPlanDigest,
		ConfigFingerprint: b.ConfigFingerprint, HostLaunchSHA256: proof.created.HostLaunch.LaunchSHA256,
		GateSequence: proof.gateSeq, GateEventHash: proof.gateEventHash, GateReviewDigest: proof.gateReviewDigest,
		VerificationDigest: proof.verificationDigest, ResearchProvenanceDigest: proof.researchDigest, WorkspaceObservation: proof.observation,
		ReviewRunID: proof.evidence.RunID, ReviewTerminalSequence: proof.evidence.Sequence, ReviewTerminalEventHash: proof.evidence.EventHash,
		ReviewOutputSHA256: proof.evidence.EvidenceRef.SHA256, ReviewOutputBytes: proof.evidence.EvidenceRef.Bytes, AcceptanceDigest: acceptance.Digest,
		CriterionID: criterion.ID, CriterionStatementSHA256: taskParallelEvidenceDigestV2([]byte(criterion.Statement)), CriterionStatementBytes: len(criterion.Statement),
		CriterionRequired: criterion.Required, CriterionCheckIDs: slices.Clone(criterion.Checks),
	}, nil
}

// PreviewTaskParallelMemoryV2 仅审阅原已验收 V2 Task 的独立 Review Run 候选。
// 不读或写 Memory Store，不继承任何运行授权；候选自己的可信验证仍来自该 Run，而不是 Task 的验收等级。
func (service Service) PreviewTaskParallelMemoryV2(ctx context.Context, input TaskScope, originalHandoff []byte, selection TaskParallelMemorySelectionV2) (TaskParallelMemoryReviewV2, error) {
	var empty TaskParallelMemoryReviewV2
	if !taskPlannerTextAllowed(string(selection.TaskID)) || selection.TaskRevision == 0 ||
		!workflow.IsTaskParallelWorkflowIDV2(selection.WorkflowID) || !validIssueDigest(selection.GoalSequenceDigest) ||
		!contract.ValidAcceptanceIdentifier(selection.CriterionID) {
		return empty, fmt.Errorf("%w: explicit accepted V2 task revision, workflow, original sequence and criterion required", ErrTaskConflict)
	}
	ttl, err := memory.NormalizeTTL(selection.TTL)
	if err != nil {
		return empty, err
	}
	scope, hash, err := taskMemoryScope(input)
	if err != nil {
		return empty, err
	}
	source, err := service.readAcceptedTaskParallelCriterionV2(ctx, scope, hash, originalHandoff, selection)
	if err != nil {
		return empty, err
	}
	candidate, err := readRunMemoryCandidate(ctx, MemoryCaptureOptions{StateDir: scope.StateDir, RunID: source.ReviewRunID}, hash, ttl)
	if err != nil {
		return empty, err
	}
	if !matchesAcceptedRunMemory(candidate, hash, string(source.ReviewRunID), source.ReviewTerminalSequence, source.ReviewTerminalEventHash) ||
		candidate.RunID != string(source.ReviewRunID) || candidate.TrustedVerification ||
		candidate.ID != memory.CandidateID(hash, string(source.ReviewRunID)) {
		return empty, fmt.Errorf("%w: V2 review candidate differs from the original independent Review", ErrStateCorrupt)
	}
	proposedDigest, err := canonicaljson.Fingerprint("cairn.memory.task-parallel-v2.proposed-run-outcome.v1", candidate)
	if err != nil {
		return empty, err
	}
	// 再次冷核同一目标前缀、选中任务及完整来源，避免审阅期间更新导致混用不同锚点。
	confirmed, err := service.readAcceptedTaskParallelCriterionV2(ctx, scope, hash, originalHandoff, selection)
	if err != nil {
		return empty, err
	}
	if !reflect.DeepEqual(source, confirmed) || !candidate.ExpiresAt.After(time.Now().UTC()) {
		return empty, fmt.Errorf("%w: V2 source changed during review or proposed retention expired", memory.ErrConflict)
	}
	review := TaskParallelMemoryReviewV2{
		Version: 2, Source: source, CandidateID: candidate.ID, CandidateKind: candidate.Kind, CandidateCreatedAt: candidate.CreatedAt,
		ExpiresAt: candidate.ExpiresAt, CandidateTrustedVerification: candidate.TrustedVerification, ProposedCandidateDigest: proposedDigest,
		ReviewOnly: true, PersistedByThisReview: false,
	}
	digest, err := canonicaljson.Fingerprint("cairn.memory.task-parallel-v2.source-review.v1", struct {
		StateDir string                     `json:"state_dir"`
		Review   TaskParallelMemoryReviewV2 `json:"review"`
	}{scope.StateDir, review})
	if err != nil {
		return empty, err
	}
	review.Digest = digest
	return review, nil
}
