// [INPUT]: 原 v3 批交接、已实际验收的第一项及仍未准备的第二项原冻结身份。
// [OUTPUT]: 专属真实前序审阅的规范摘要，以及明确重核后仅有限结构化材料。
// [POS]: 只读取实际 Task/Workflow/Run 和标记；不保存材料、授权、准备、派发或复用审批。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"slices"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

const (
	// GoalParallelBatchPredecessorVersionV1 仅适用于本次实际验收来源审阅，不是执行世代。
	GoalParallelBatchPredecessorVersionV1        = 1
	goalParallelBatchPredecessorKindV1           = "accepted-workflow-report-summary-v1"
	goalParallelBatchPredecessorRecipientV1      = "research-a"
	goalParallelBatchPredecessorMaterialMaxV1    = 4096
	goalParallelBatchPredecessorReceiptMaxV1     = 8192
	goalParallelBatchAcceptedProofDomainV1       = "cairn-task-parallel-batch-accepted-proof-v1"
	goalParallelBatchPredecessorSourceDomainV1   = "cairn-task-parallel-batch-predecessor-source-v1"
	goalParallelBatchPredecessorMaterialDomainV1 = "cairn-task-parallel-batch-predecessor-material-v1"
)

// GoalParallelBatchPredecessorSelectionV1 只允许原第一项已验收、原第二项仍未准备的惟一来源选择。
type GoalParallelBatchPredecessorSelectionV1 struct {
	BatchPlanDomainDigest   string `json:"batch_plan_domain_digest"`
	ExpectedAcceptedPrefix  int    `json:"expected_accepted_prefix"`
	SourceTaskID            TaskID `json:"source_task_id"`
	SourceTaskRevision      uint64 `json:"source_task_revision"`
	DestinationTaskID       TaskID `json:"destination_task_id"`
	DestinationTaskRevision uint64 `json:"destination_task_revision"`
	DestinationOrdinal      int    `json:"destination_ordinal"`
}

// GoalParallelBatchPredecessorMarkerV1 只描述已核第一项的实际目标文件身份，不携带文件正文。
type GoalParallelBatchPredecessorMarkerV1 struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Bytes  uint64 `json:"bytes"`
}

// GoalParallelBatchPredecessorUsageV1 描述原终态 Run 已核逻辑请求；不计探测、不允许后继借余额。
type GoalParallelBatchPredecessorUsageV1 struct {
	StepID        string       `json:"step_id"`
	RunID         domain.RunID `json:"run_id"`
	Allowance     uint64       `json:"allowance"`
	ModelRequests uint64       `json:"model_requests"`
}

// GoalParallelBatchPredecessorSourceReceiptV1 是完整来源审阅元数据；未持久化，不提供引用授权。
type GoalParallelBatchPredecessorSourceReceiptV1 struct {
	Version                    int                                   `json:"version"`
	MaterialKind               string                                `json:"material_kind"`
	WorkspaceHash              string                                `json:"workspace_hash"`
	GoalTaskID                 TaskID                                `json:"goal_task_id"`
	GoalRevision               uint64                                `json:"goal_revision"`
	GoalAcceptanceDigest       string                                `json:"goal_acceptance_digest"`
	BatchPlanRef               contract.Ref                          `json:"batch_plan_ref"`
	BatchPlanDomainDigest      string                                `json:"batch_plan_domain_digest"`
	AcceptedPrefix             int                                   `json:"accepted_prefix"`
	SourceOrdinal              int                                   `json:"source_ordinal"`
	DestinationOrdinal         int                                   `json:"destination_ordinal"`
	AcceptedA                  GoalParallelBatchTaskCompletionV1     `json:"accepted_a"`
	AcceptedProofDigest        string                                `json:"accepted_proof_digest"`
	SourceGoalCriterionID      string                                `json:"source_goal_criterion_id"`
	SourceTaskCriterionID      string                                `json:"source_task_criterion_id"`
	SourceTarget               GoalParallelBatchTargetPinV1          `json:"source_target"`
	SourceTargetPinDigest      string                                `json:"source_target_pin_digest"`
	SourceMarker               GoalParallelBatchPredecessorMarkerV1  `json:"source_marker"`
	SourceWorkspaceObservation string                                `json:"source_workspace_observation"`
	SourceNodeUsage            []GoalParallelBatchPredecessorUsageV1 `json:"source_node_usage"`
	SourceMaxModelRequests     uint64                                `json:"source_max_model_requests"`
	SourceActualModelRequests  uint64                                `json:"source_actual_model_requests"`
	BatchMaxModelRequests      uint64                                `json:"batch_max_model_requests"`
	AdmissionProbesIncluded    bool                                  `json:"admission_probes_included"`
	Destination                GoalParallelBatchItemV1               `json:"destination"`
	DestinationTaskCriterionID string                                `json:"destination_task_criterion_id"`
	Recipient                  string                                `json:"recipient"`
	RecipientPromptSHA256      string                                `json:"recipient_prompt_sha256"`
	MaxMaterialBytes           uint64                                `json:"max_material_bytes"`
	MaterialSHA256             string                                `json:"material_sha256"`
	MaterialBytes              uint64                                `json:"material_bytes"`
	MaterialDigest             string                                `json:"material_digest"`
	ReviewOnly                 bool                                  `json:"review_only"`
	ExecutionAvailable         bool                                  `json:"execution_available"`
	PersistedByThisReview      bool                                  `json:"persisted_by_this_review"`
}

// GoalParallelBatchPredecessorReviewV1 默认只返回可复核坐标及未来制品正文的摘要与长度，不伪造制品引用。
type GoalParallelBatchPredecessorReviewV1 struct {
	Version                  int                                         `json:"version"`
	SourceReceipt            GoalParallelBatchPredecessorSourceReceiptV1 `json:"source_receipt"`
	SourceReceiptSHA256      string                                      `json:"source_receipt_sha256"`
	SourceReceiptBytes       uint64                                      `json:"source_receipt_bytes"`
	SourceReviewDomainDigest string                                      `json:"source_review_domain_digest"`
	ReviewOnly               bool                                        `json:"review_only"`
	ExecutionAvailable       bool                                        `json:"execution_available"`
	PersistedByThisReview    bool                                        `json:"persisted_by_this_review"`
}

// GoalParallelBatchPredecessorCriterionV1 只包含实际必需且通过的稳定标准和冻结检查 ID。
type GoalParallelBatchPredecessorCriterionV1 struct {
	CriterionID string                     `json:"criterion_id"`
	Required    bool                       `json:"required"`
	Verdict     contract.EvaluationVerdict `json:"verdict"`
	Checks      []string                   `json:"checks"`
}

// GoalParallelBatchPredecessorCoverageV1 只保留真实 Program/Review 验证对象的摘要坐标。
type GoalParallelBatchPredecessorCoverageV1 struct {
	ObjectID       string                  `json:"object_id"`
	Status         contract.CoverageStatus `json:"status"`
	RunID          domain.RunID            `json:"run_id"`
	SubjectVersion string                  `json:"subject_version"`
	EvidenceSHA256 string                  `json:"evidence_sha256"`
	EvidenceBytes  int64                   `json:"evidence_bytes"`
}

// GoalParallelBatchPredecessorMaterialV1 不含任意模型正文、标准叙述、理由、发现文本或授权。
// 本阶段只供明确审阅，不注入任何 Run。
type GoalParallelBatchPredecessorMaterialV1 struct {
	Version                        int                                       `json:"version"`
	MaterialKind                   string                                    `json:"material_kind"`
	BatchPlanDomainDigest          string                                    `json:"batch_plan_domain_digest"`
	GoalTaskID                     TaskID                                    `json:"goal_task_id"`
	GoalRevision                   uint64                                    `json:"goal_revision"`
	AcceptedPrefix                 int                                       `json:"accepted_prefix"`
	SourceOrdinal                  int                                       `json:"source_ordinal"`
	SourceTaskID                   TaskID                                    `json:"source_task_id"`
	SourceTaskRevision             uint64                                    `json:"source_task_revision"`
	SourceWorkflowID               workflow.ID                               `json:"source_workflow_id"`
	AcceptedProofDigest            string                                    `json:"accepted_proof_digest"`
	SourceAcceptanceDigest         string                                    `json:"source_acceptance_digest"`
	SourceVerificationDigest       string                                    `json:"source_verification_digest"`
	SourceResearchProvenanceDigest string                                    `json:"source_research_provenance_digest"`
	SourceWorkspaceObservation     string                                    `json:"source_workspace_observation"`
	SourceGoalCriterionID          string                                    `json:"source_goal_criterion_id"`
	Criteria                       []GoalParallelBatchPredecessorCriterionV1 `json:"criteria"`
	Coverage                       []GoalParallelBatchPredecessorCoverageV1  `json:"coverage"`
	SourceMarker                   GoalParallelBatchPredecessorMarkerV1      `json:"source_marker"`
	DestinationOrdinal             int                                       `json:"destination_ordinal"`
	DestinationTaskID              TaskID                                    `json:"destination_task_id"`
	DestinationTaskRevision        uint64                                    `json:"destination_task_revision"`
	DestinationGoalCriterionID     string                                    `json:"destination_goal_criterion_id"`
	DestinationTaskCriterionID     string                                    `json:"destination_task_criterion_id"`
	DestinationTargetPinDigest     string                                    `json:"destination_target_pin_digest"`
	Recipient                      string                                    `json:"recipient"`
	RecipientPromptSHA256          string                                    `json:"recipient_prompt_sha256"`
	ExecutionAuthority             bool                                      `json:"execution_authority"`
}

// GoalParallelBatchPredecessorMaterialReviewV1 仅明确重核同一摘要才返回受限规范材料原字节。
type GoalParallelBatchPredecessorMaterialReviewV1 struct {
	Review   GoalParallelBatchPredecessorReviewV1 `json:"review"`
	Material json.RawMessage                      `json:"material"`
}

// encodeGoalParallelBatchPredecessorMaterialV1 拒绝超限、脱敏改变含义或非规范 typed 往返；不截断。
func encodeGoalParallelBatchPredecessorMaterialV1(material GoalParallelBatchPredecessorMaterialV1) ([]byte, string, error) {
	raw, err := canonicaljson.Marshal(material)
	if err != nil || len(raw) == 0 || len(raw) > goalParallelBatchPredecessorMaterialMaxV1 {
		return nil, "", ErrTaskConflict
	}
	raw = contract.RedactJSON(raw)
	var checked GoalParallelBatchPredecessorMaterialV1
	if len(raw) == 0 || len(raw) > goalParallelBatchPredecessorMaterialMaxV1 || decodeGoalParallelBatchJSONV1(raw, &checked) != nil || !reflect.DeepEqual(material, checked) {
		return nil, "", ErrTaskConflict
	}
	digest, err := canonicaljson.Fingerprint(goalParallelBatchPredecessorMaterialDomainV1, material)
	return raw, digest, err
}

// encodeGoalParallelBatchPredecessorReceiptV1 规范化完整来源审阅；正文仅在内存，后续准备另行授权。
func encodeGoalParallelBatchPredecessorReceiptV1(receipt GoalParallelBatchPredecessorSourceReceiptV1) ([]byte, string, error) {
	raw, err := canonicaljson.Marshal(receipt)
	if err != nil || len(raw) == 0 || len(raw) > goalParallelBatchPredecessorReceiptMaxV1 {
		return nil, "", ErrTaskConflict
	}
	raw = contract.RedactJSON(raw)
	var checked GoalParallelBatchPredecessorSourceReceiptV1
	if len(raw) == 0 || len(raw) > goalParallelBatchPredecessorReceiptMaxV1 || decodeGoalParallelBatchJSONV1(raw, &checked) != nil || !reflect.DeepEqual(receipt, checked) {
		return nil, "", ErrTaskConflict
	}
	digest, err := canonicaljson.Fingerprint(goalParallelBatchPredecessorSourceDomainV1, receipt)
	return raw, digest, err
}

// goalParallelBatchPredecessorCriteriaV1 重核原 Goal 和两个实际子任务的唯一冻结标准映射。
func goalParallelBatchPredecessorCriteriaV1(plan GoalParallelBatchPlanV1, goal, source, dest TaskView) ([2]contract.AcceptanceCriterion, error) {
	var out [2]contract.AcceptanceCriterion
	acceptance, ok, err := goal.Definition.Contract()
	if err != nil || !ok || acceptance.Digest != plan.GoalAcceptanceDigest || len(acceptance.Criteria) != 2 {
		return out, ErrTaskConflict
	}
	for i, view := range []TaskView{source, dest} {
		row := plan.Items[i]
		ch, ok, err := view.Definition.Contract()
		path, line, fixed := goalParallelBatchTargetV1(i + 1)
		statement := fmt.Sprintf("%s contains exactly %s followed by one newline", path, line)
		if err != nil || !ok || !fixed || ch.Digest != row.AcceptanceDigest || len(ch.Criteria) != 1 || !ch.Criteria[0].Required || ch.Criteria[0].Statement != statement || !slices.Equal(ch.Criteria[0].Checks, []string{"check"}) {
			return out, ErrTaskConflict
		}
		goalIndex := slices.IndexFunc(acceptance.Criteria, func(c contract.AcceptanceCriterion) bool { return c.ID == row.CriterionID })
		if goalIndex < 0 {
			return out, ErrTaskConflict
		}
		g := acceptance.Criteria[goalIndex]
		if !g.Required || g.Statement != statement || !slices.Equal(g.Checks, []string{"check"}) {
			return out, ErrTaskConflict
		}
		out[i] = ch.Criteria[0]
	}
	return out, nil
}

// goalParallelBatchPredecessorUsageV1 从相同真实已核账本逐节点读取原逻辑用量，Program 始终零。
func goalParallelBatchPredecessorUsageV1(snapshot *workflow.TaskParallelBatchSnapshotV1, proof GoalParallelBatchTaskCompletionV1) ([]GoalParallelBatchPredecessorUsageV1, uint64, error) {
	if snapshot == nil || snapshot.HeadSeq != proof.Anchor.Sequence || snapshot.HeadHash != proof.Anchor.HeadHash || snapshot.Created.ExecutionDigest != proof.Anchor.ExecutionDigest || !snapshot.Finished || snapshot.FinishState != workflow.RunStateCompleted || len(snapshot.Nodes) != 6 || snapshot.Created.Batch.RowCap != 9 {
		return nil, 0, ErrTaskUnverified
	}
	ids := [5]string{"research-a", "research-b", "worker", "program", "review"}
	caps := [5]uint64{2, 2, 3, 0, 2}
	var total uint64
	usage := make([]GoalParallelBatchPredecessorUsageV1, 0, len(ids))
	for i, id := range ids {
		n := snapshot.Nodes[i]
		if n.ID != id || n.State != workflow.TaskParallelSucceededV2 || n.Claim == nil || n.Claim.RunID == "" || n.CreationAnchor == nil || n.RunHead == nil || n.Output == nil ||
			n.Claim.Allowance != caps[i] || n.ModelRequests > caps[i] || (id != "program" && n.ModelRequests == 0) {
			return nil, 0, ErrTaskUnverified
		}
		total += n.ModelRequests
		usage = append(usage, GoalParallelBatchPredecessorUsageV1{StepID: id, RunID: n.Claim.RunID, Allowance: caps[i], ModelRequests: n.ModelRequests})
	}
	if total > 9 {
		return nil, 0, ErrTaskUnverified
	}
	return usage, total, nil
}

// goalParallelBatchPredecessorMaterialFromReportV1 只从真实已重新核验的独立报告取确定性有限字段。
func goalParallelBatchPredecessorMaterialFromReportV1(receipt GoalParallelBatchPredecessorSourceReceiptV1, criterion contract.AcceptanceCriterion, report *WorkflowVerificationReport) (GoalParallelBatchPredecessorMaterialV1, error) {
	var empty GoalParallelBatchPredecessorMaterialV1
	a := receipt.AcceptedA.Anchor
	if report == nil || report.Evaluation.Verdict != contract.VerdictPassed || report.Evaluation.AcceptanceDigest != receipt.AcceptedA.Evidence.AcceptanceDigest ||
		len(report.Evaluation.Criteria) != 1 || !criterion.Required || !slices.Equal(criterion.Checks, []string{"check"}) ||
		len(report.Scope.Objects) != 2 || len(report.Coverage.Entries) != 2 || report.ResearchProvenance != nil || report.BatchResearchProvenance == nil ||
		report.ReviewRunID != a.ReviewRunID || report.ProgramRunID == "" || report.ProgramRunID == report.ReviewRunID {
		return empty, ErrTaskUnverified
	}
	verdict := report.Evaluation.Criteria[0]
	if verdict.CriterionID != criterion.ID || !verdict.Required || verdict.Verdict != contract.VerdictPassed {
		return empty, ErrTaskUnverified
	}
	coverage := make([]GoalParallelBatchPredecessorCoverageV1, 0, 2)
	for i, id := range []string{workflowProgramCoverageID, workflowReviewCoverageID} {
		index := slices.IndexFunc(report.Coverage.Entries, func(e contract.CoverageEntry) bool { return e.ObjectID == id })
		obj, ok := report.Scope.Object(id)
		if index < 0 || !ok || !obj.Required || obj.Version != a.WorkspaceObservation || !slices.Equal(obj.Criteria, []string{criterion.ID}) {
			return empty, ErrTaskUnverified
		}
		entry := report.Coverage.Entries[index]
		if entry.Status != contract.CoverageCompleted || entry.SubjectVersion != a.WorkspaceObservation || entry.EvidenceRef == nil ||
			!validIssueDigest(entry.EvidenceRef.SHA256) || entry.EvidenceRef.Bytes <= 0 || entry.EvidenceRef.MediaType != "application/json" {
			return empty, ErrTaskUnverified
		}
		run := report.ProgramRunID
		if i == 1 {
			run = report.ReviewRunID
		}
		coverage = append(coverage, GoalParallelBatchPredecessorCoverageV1{ObjectID: id, Status: entry.Status, RunID: run, SubjectVersion: entry.SubjectVersion, EvidenceSHA256: entry.EvidenceRef.SHA256, EvidenceBytes: entry.EvidenceRef.Bytes})
	}
	return GoalParallelBatchPredecessorMaterialV1{Version: GoalParallelBatchPredecessorVersionV1, MaterialKind: goalParallelBatchPredecessorKindV1,
		BatchPlanDomainDigest: receipt.BatchPlanDomainDigest, GoalTaskID: receipt.GoalTaskID, GoalRevision: receipt.GoalRevision, AcceptedPrefix: 1, SourceOrdinal: 1,
		SourceTaskID: a.TaskID, SourceTaskRevision: a.TaskRevision, SourceWorkflowID: a.WorkflowID, AcceptedProofDigest: receipt.AcceptedProofDigest,
		SourceAcceptanceDigest: report.Evaluation.AcceptanceDigest, SourceVerificationDigest: a.VerificationDigest, SourceResearchProvenanceDigest: a.ResearchProvenanceDigest,
		SourceWorkspaceObservation: a.WorkspaceObservation, SourceGoalCriterionID: receipt.SourceGoalCriterionID,
		Criteria: []GoalParallelBatchPredecessorCriterionV1{{CriterionID: criterion.ID, Required: true, Verdict: contract.VerdictPassed, Checks: slices.Clone(criterion.Checks)}},
		Coverage: coverage, SourceMarker: receipt.SourceMarker, DestinationOrdinal: 2, DestinationTaskID: receipt.Destination.TaskID,
		DestinationTaskRevision: receipt.Destination.Plan.TaskRevision, DestinationGoalCriterionID: receipt.Destination.CriterionID, DestinationTaskCriterionID: receipt.DestinationTaskCriterionID,
		DestinationTargetPinDigest: receipt.Destination.TargetPinDigest, Recipient: receipt.Recipient, RecipientPromptSHA256: receipt.RecipientPromptSHA256}, nil
}

// observeGoalParallelBatchPredecessorV1 核真实已接受第一项及原第二项未准备状态，构造单次完整来源观察。
func (service Service) observeGoalParallelBatchPredecessorV1(ctx context.Context, input GoalParallelBatchScopeV1, handoff []byte, selection GoalParallelBatchPredecessorSelectionV1) (GoalParallelBatchPredecessorReviewV1, []byte, []byte, error) {
	var empty GoalParallelBatchPredecessorReviewV1
	if err := ctx.Err(); err != nil {
		return empty, nil, nil, err
	}
	h, err := readGoalParallelBatchAnchorHandoffV1(handoff)
	if err != nil {
		return empty, nil, nil, err
	}
	p := h.Review.Plan
	a, b := p.Items[0], p.Items[1]
	if selection.BatchPlanDomainDigest != h.Review.Digest || selection.ExpectedAcceptedPrefix != 1 || selection.DestinationOrdinal != 2 ||
		selection.SourceTaskID != a.TaskID || a.Plan.TaskRevision > math.MaxUint64-3 || selection.SourceTaskRevision != a.Plan.TaskRevision+3 ||
		selection.DestinationTaskID != b.TaskID || selection.DestinationTaskRevision != b.Plan.TaskRevision || a.TaskID == b.TaskID ||
		b.PredecessorRule == nil || *b.PredecessorRule != (GoalParallelBatchPredecessorRuleV1{SourceOrdinal: 1, Recipient: goalParallelBatchPredecessorRecipientV1, MaterialKind: goalParallelBatchPredecessorKindV1, MaxBytes: goalParallelBatchPredecessorMaterialMaxV1}) {
		return empty, nil, nil, ErrTaskConflict
	}
	scopes, hash, err := goalParallelBatchExecutionScopesV1(input, p)
	if err != nil {
		return empty, nil, nil, err
	}
	progress, err := service.ReadGoalParallelBatchProgressV1(ctx, input, handoff)
	if err != nil {
		return empty, nil, nil, err
	}
	if progress.Preview.SequenceDigest != selection.BatchPlanDomainDigest || progress.Preview.AcceptedPrefix != 1 || progress.Preview.Total != 2 ||
		progress.Preview.TaskID != b.TaskID || progress.Preview.CriterionID != b.CriterionID || progress.Preview.Status != goalNextBlocked ||
		len(progress.Items) != 2 || progress.Items[0].TaskID != a.TaskID || progress.Items[0].Status != "accepted" || progress.Items[0].Blocker != nil ||
		progress.Items[1].TaskID != b.TaskID || progress.Items[1].Status != goalNextBlocked || progress.Items[1].Blocker == nil ||
		progress.Items[1].Blocker.Reason != "batch_second_requires_explicit_source_review" {
		return empty, nil, nil, ErrTaskConflict
	}
	goal, err := service.GetTask(ctx, scopes[0], p.GoalTaskID)
	if err != nil {
		return empty, nil, nil, err
	}
	source, err := service.GetTask(ctx, scopes[0], a.TaskID)
	if err != nil {
		return empty, nil, nil, err
	}
	dest, err := service.GetTask(ctx, scopes[1], b.TaskID)
	if err != nil {
		return empty, nil, nil, err
	}
	if !goalParallelBatchUnstartedV1(goal) || goal.Revision != p.GoalRevision || source.State != task.Completed || source.Revision != selection.SourceTaskRevision ||
		source.WorkspaceHash != hash || source.Completion == nil || source.WorkflowBinding == nil || !source.WorkflowBinding.Attached || source.WorkflowBinding.PlanMode != workflow.TaskParallelBatchModeV1 ||
		source.WorkflowBinding.GoalParallelBatch == nil || len(source.Assignments) != 0 || !goalParallelBatchUnstartedV1(dest) || dest.Revision != selection.DestinationTaskRevision || dest.WorkspaceHash != hash {
		return empty, nil, nil, ErrTaskConflict
	}
	confirmedPlan, err := readGoalParallelBatchPreparedPlanV1(scopes[0].StateDir, hash, source.Task)
	if err != nil || !reflect.DeepEqual(confirmedPlan, p) {
		return empty, nil, nil, ErrStateCorrupt
	}
	criteria, err := goalParallelBatchPredecessorCriteriaV1(p, goal, source, dest)
	if err != nil {
		return empty, nil, nil, err
	}
	proof, err := readTaskParallelBatchCompletionProofV1(ctx, scopes[0].StateDir, hash, source)
	if err != nil {
		return empty, nil, nil, err
	}
	x := proof.choice.Anchor
	if !source.Completion.Equal(proof.choice.Evidence) || x.TaskID != a.TaskID || x.TaskRevision != source.Revision || x.GoalTaskID != p.GoalTaskID || x.GoalRevision != p.GoalRevision ||
		x.BatchPlanDomainDigest != selection.BatchPlanDomainDigest || x.Ordinal != 1 || x.BatchPlanRef != source.WorkflowBinding.GoalParallelBatch.BatchPlanRef || x.TargetPinDigest != a.TargetPinDigest ||
		x.Definition != a.Definition || x.ReviewedPlanDigest != a.Plan.Digest || x.ConfigFingerprint != a.ConfigFingerprint {
		return empty, nil, nil, ErrTaskUnverified
	}
	_, _, _, read, err := taskParallelBatchOwnedReadV1(ctx, scopes[0].StateDir, hash, source.Task)
	if err != nil {
		return empty, nil, nil, err
	}
	usage, total, err := goalParallelBatchPredecessorUsageV1(read.Snapshot, proof.choice)
	if err != nil {
		return empty, nil, nil, err
	}
	if read.Snapshot.Created.Batch.Target != workflow.TaskParallelBatchTargetPinV1(a.Target) || read.Snapshot.Created.Batch.TotalCap != p.MaxModelRequests || read.Snapshot.Created.Batch.PredecessorSourceRef != nil {
		return empty, nil, nil, ErrStateCorrupt
	}
	if err := requireTaskParallelBatchMarkerV1(scopes[0], workflow.TaskParallelBatchTargetPinV1(a.Target)); err != nil {
		return empty, nil, nil, err
	}
	if err := requireCurrentWorkflowVerification(scopes[0].Workspace, scopes[0].Config, proof.report); err != nil {
		return empty, nil, nil, err
	}
	if err := checkGoalParallelBatchTargetAbsentV1(scopes[1], b.Target); err != nil {
		return empty, nil, nil, err
	}
	active, err := service.ListActiveRuns(ctx, scopes[0].Workspace, scopes[0].StateDir, scopes[0].Config)
	if err != nil {
		return empty, nil, nil, err
	}
	if len(active) != 0 {
		return empty, nil, nil, ErrActiveRun
	}
	// 原 B 保存定义是只读材料接收的候选身份，绝不是准备或实际调用许可。
	saved, ref, err := service.readSavedTaskParallelPlanV2(ctx, scopes[1], b.TaskID, b.Plan.TaskRevision, b.Plan.DefinitionRevision)
	if err != nil {
		return empty, nil, nil, err
	}
	ref.Artifact.TruncatedPreview = ""
	if saved.Digest != b.Plan.Digest || ref != b.Definition || saved.Definition.ParallelBudgets == nil || *saved.Definition.ParallelBudgets != b.NodeLimits || saved.Definition.MaxModelRequests != b.MaxModelRequests {
		return empty, nil, nil, ErrTaskConflict
	}
	def, _, err := taskParallelDefinitionBodyV2(scopes[1].StateDir, hash, ref)
	if err != nil {
		return empty, nil, nil, err
	}
	if !reflect.DeepEqual(saved.Definition, def) || len(def.Nodes) != 6 || def.Nodes[0].ID != goalParallelBatchPredecessorRecipientV1 || !def.Nodes[0].ReadOnly || def.Nodes[0].Kind != workflow.StepKindExecute {
		return empty, nil, nil, ErrTaskConflict
	}
	proofDigest, err := canonicaljson.Fingerprint(goalParallelBatchAcceptedProofDomainV1, proof.choice)
	if err != nil {
		return empty, nil, nil, err
	}
	receipt := GoalParallelBatchPredecessorSourceReceiptV1{Version: GoalParallelBatchPredecessorVersionV1, MaterialKind: goalParallelBatchPredecessorKindV1, WorkspaceHash: hash,
		GoalTaskID: p.GoalTaskID, GoalRevision: p.GoalRevision, GoalAcceptanceDigest: p.GoalAcceptanceDigest, BatchPlanRef: x.BatchPlanRef, BatchPlanDomainDigest: x.BatchPlanDomainDigest,
		AcceptedPrefix: 1, SourceOrdinal: 1, DestinationOrdinal: 2, AcceptedA: proof.choice, AcceptedProofDigest: proofDigest,
		SourceGoalCriterionID: a.CriterionID, SourceTaskCriterionID: criteria[0].ID, SourceTarget: a.Target, SourceTargetPinDigest: a.TargetPinDigest,
		SourceMarker:               GoalParallelBatchPredecessorMarkerV1{Path: a.Target.Path, SHA256: a.Target.ExpectedAfterSHA256, Bytes: a.Target.ExpectedAfterBytes},
		SourceWorkspaceObservation: x.WorkspaceObservation, SourceNodeUsage: usage, SourceMaxModelRequests: a.MaxModelRequests, SourceActualModelRequests: total,
		BatchMaxModelRequests: p.MaxModelRequests, AdmissionProbesIncluded: p.AdmissionProbesIncluded, Destination: b, DestinationTaskCriterionID: criteria[1].ID,
		Recipient: goalParallelBatchPredecessorRecipientV1, RecipientPromptSHA256: taskParallelEvidenceDigestV2([]byte(def.Nodes[0].Prompt)), MaxMaterialBytes: goalParallelBatchPredecessorMaterialMaxV1, ReviewOnly: true}
	material, err := goalParallelBatchPredecessorMaterialFromReportV1(receipt, criteria[0], proof.report)
	if err != nil {
		return empty, nil, nil, err
	}
	materialRaw, materialDigest, err := encodeGoalParallelBatchPredecessorMaterialV1(material)
	if err != nil {
		return empty, nil, nil, err
	}
	receipt.MaterialSHA256, receipt.MaterialBytes, receipt.MaterialDigest = taskParallelEvidenceDigestV2(materialRaw), uint64(len(materialRaw)), materialDigest
	receiptRaw, reviewDigest, err := encodeGoalParallelBatchPredecessorReceiptV1(receipt)
	if err != nil {
		return empty, nil, nil, err
	}
	return GoalParallelBatchPredecessorReviewV1{Version: GoalParallelBatchPredecessorVersionV1, SourceReceipt: receipt, SourceReceiptSHA256: taskParallelEvidenceDigestV2(receiptRaw), SourceReceiptBytes: uint64(len(receiptRaw)), SourceReviewDomainDigest: reviewDigest, ReviewOnly: true}, receiptRaw, materialRaw, ctx.Err()
}

// deriveGoalParallelBatchPredecessorV1 双轮只读复核同一原始事实；不能称为锁或跨库事务。
// 后续准备的独立专属 CAS 必须在原排他锁内再次核验，不接任意来历的正文。
func (service Service) deriveGoalParallelBatchPredecessorV1(ctx context.Context, input GoalParallelBatchScopeV1, handoff []byte, selection GoalParallelBatchPredecessorSelectionV1) (GoalParallelBatchPredecessorReviewV1, []byte, []byte, error) {
	var empty GoalParallelBatchPredecessorReviewV1
	first, firstRaw, firstMaterial, err := service.observeGoalParallelBatchPredecessorV1(ctx, input, handoff, selection)
	if err != nil {
		return empty, nil, nil, err
	}
	second, secondRaw, secondMaterial, err := service.observeGoalParallelBatchPredecessorV1(ctx, input, handoff, selection)
	if err != nil {
		return empty, nil, nil, err
	}
	if !reflect.DeepEqual(first, second) || !bytes.Equal(firstRaw, secondRaw) || !bytes.Equal(firstMaterial, secondMaterial) {
		return empty, nil, nil, ErrTaskConflict
	}
	return second, secondRaw, secondMaterial, nil
}

// ReviewGoalParallelBatchPredecessorV1 默认仅提供真实来源审阅元数据和规范材料摘要；不持久化。
func (service Service) ReviewGoalParallelBatchPredecessorV1(ctx context.Context, input GoalParallelBatchScopeV1, handoff []byte, selection GoalParallelBatchPredecessorSelectionV1) (GoalParallelBatchPredecessorReviewV1, error) {
	review, _, _, err := service.deriveGoalParallelBatchPredecessorV1(ctx, input, handoff, selection)
	return review, err
}

// ReadGoalParallelBatchPredecessorMaterialV1 明确再次提交原审阅摘要，才显示同一限定结构化材料。
func (service Service) ReadGoalParallelBatchPredecessorMaterialV1(ctx context.Context, input GoalParallelBatchScopeV1, handoff []byte, selection GoalParallelBatchPredecessorSelectionV1, expectedSourceReviewDomainDigest string) (GoalParallelBatchPredecessorMaterialReviewV1, error) {
	var empty GoalParallelBatchPredecessorMaterialReviewV1
	if !validIssueDigest(expectedSourceReviewDomainDigest) {
		return empty, ErrTaskConflict
	}
	review, _, materialRaw, err := service.deriveGoalParallelBatchPredecessorV1(ctx, input, handoff, selection)
	if err != nil {
		return empty, err
	}
	if review.SourceReviewDomainDigest != expectedSourceReviewDomainDigest {
		return empty, ErrTaskConflict
	}
	return GoalParallelBatchPredecessorMaterialReviewV1{Review: review, Material: json.RawMessage(materialRaw)}, nil
}
