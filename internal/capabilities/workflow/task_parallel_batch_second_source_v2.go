// [INPUT]: 原 B1 审阅来源及结构化材料的规范原字节、原冻结批计划及定义。
// [OUTPUT]: 第二项独立身份与精确来源 wire 一致性核验，不签发真实验收或执行许可。
// [POS]: 纯领域；历史 A 实际 Journal、Task、目标及授权由显式 App 另行核验。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package workflow

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

const (
	TaskParallelBatchSecondWorkflowIDPrefixV2    = TaskParallelWorkflowIDPrefixV2 + "batch_second_v2_"
	TaskParallelBatchSecondModeV2                = "task-parallel-batch-second-v2"
	taskParallelBatchSecondIdentityDomainV2      = "cairn-task-parallel-batch-second-v2"
	taskParallelBatchSecondAcceptedProofDomainV1 = "cairn-task-parallel-batch-accepted-proof-v1"
	taskParallelBatchSecondSourceDomainV1        = "cairn-task-parallel-batch-predecessor-source-v1"
	taskParallelBatchSecondMaterialDomainV1      = "cairn-task-parallel-batch-predecessor-material-v1"
	taskParallelBatchSecondMaterialKindV1        = "accepted-workflow-report-summary-v1"
	taskParallelBatchSecondRecipientV1           = "research-a"
	taskParallelBatchSecondReceiptMaxV1          = 8192
	taskParallelBatchSecondDefinitionMaxV2       = 8192
	taskParallelBatchSecondMaterialMaxV1         = 4096
)

// TaskParallelBatchSecondSourceBindingV1 固定第二项的唯一 B1 来源声明；不是验收证明。
// 字段与 Task 版本化绑定的第二项来源 wire 一致，不依赖 Task 包或 App。
type TaskParallelBatchSecondSourceBindingV1 struct {
	Version                  int          `json:"version"`
	GoalTaskID               string       `json:"goal_task_id"`
	GoalRevision             uint64       `json:"goal_revision"`
	SourceTaskID             string       `json:"source_task_id"`
	SourceTaskRevision       uint64       `json:"source_task_revision"`
	SourceWorkflowID         ID           `json:"source_workflow_id"`
	SourceReceiptRef         contract.Ref `json:"source_receipt_ref"`
	SourceReviewDomainDigest string       `json:"source_review_domain_digest"`
	AcceptedProofDigest      string       `json:"accepted_proof_digest"`
	MaterialRef              contract.Ref `json:"material_ref"`
	MaterialDomainDigest     string       `json:"material_domain_digest"`
	Recipient                string       `json:"recipient"`
	RecipientPromptSHA256    string       `json:"recipient_prompt_sha256"`
}

// TaskParallelBatchSecondIdentityV2 固定原第二项的完整冻结身份和独立预算。
// 不重写第一项，也不由第一项剩余额度、门决定或 Run 身份推导第二项。
type TaskParallelBatchSecondIdentityV2 struct {
	WorkspaceHash         string                                 `json:"workspace_hash"`
	TaskID                string                                 `json:"task_id"`
	AuthorizedRevision    uint64                                 `json:"authorized_revision"`
	BatchPlanRef          contract.Ref                           `json:"batch_plan_ref"`
	BatchPlanDomainDigest string                                 `json:"batch_plan_domain_digest"`
	Ordinal               int                                    `json:"ordinal"`
	ReviewedPlanDigest    string                                 `json:"reviewed_plan_digest"`
	Definition            DefinitionRef                          `json:"definition"`
	ConfigFingerprint     string                                 `json:"config_fingerprint"`
	TargetPinDigest       string                                 `json:"target_pin_digest"`
	RowCap                uint64                                 `json:"row_cap"`
	TotalCap              uint64                                 `json:"total_cap"`
	Source                TaskParallelBatchSecondSourceBindingV1 `json:"source"`
}

// IsTaskParallelBatchSecondWorkflowIDV2 识别必须专用处理的保留前缀，包括损坏后缀。
func IsTaskParallelBatchSecondWorkflowIDV2(id ID) bool {
	return strings.HasPrefix(string(id), TaskParallelBatchSecondWorkflowIDPrefixV2)
}

func taskParallelBatchSecondExactIDV2(id ID, prefix string) bool {
	suffix, ok := strings.CutPrefix(string(id), prefix)
	return ok && parallelBareHash(suffix) && suffix != GenesisHash
}

func taskParallelBatchSecondRefV2(ref contract.Ref, max int64) bool {
	return parallelDigest(ref.SHA256) && ref.MediaType == "application/json" && ref.Bytes > 0 && ref.Bytes <= max && ref.TruncatedPreview == ""
}

// TaskParallelBatchSecondWorkflowIDV2 从完整 typed pins 生成独立实例身份，不创建任何 Run。
func TaskParallelBatchSecondWorkflowIDV2(identity TaskParallelBatchSecondIdentityV2) (ID, error) {
	s := identity.Source
	if identity.AuthorizedRevision != 1 || identity.Ordinal != 2 || identity.RowCap != 9 || identity.TotalCap != 18 ||
		!validDefinitionID(identity.TaskID) || !strings.HasPrefix(identity.TaskID, "task_") || !parallelDigest(identity.WorkspaceHash) ||
		!taskParallelBatchSecondRefV2(identity.BatchPlanRef, taskParallelBatchPlanMaxBytesV1) || !parallelDigest(identity.BatchPlanDomainDigest) ||
		!parallelDigest(identity.ReviewedPlanDigest) || identity.Definition.Validate() != nil ||
		identity.Definition.ID != DefinitionID(TaskParallelPlanDefinitionPrefix+identity.TaskID) || !taskParallelBatchSecondRefV2(identity.Definition.Artifact, taskParallelBatchSecondDefinitionMaxV2) ||
		!parallelDigest(identity.ConfigFingerprint) || !parallelDigest(identity.TargetPinDigest) ||
		s.Version != 1 || !validDefinitionID(s.GoalTaskID) || !validDefinitionID(s.SourceTaskID) ||
		!strings.HasPrefix(s.GoalTaskID, "task_") || !strings.HasPrefix(s.SourceTaskID, "task_") ||
		s.GoalTaskID == s.SourceTaskID || s.GoalTaskID == identity.TaskID || s.SourceTaskID == identity.TaskID ||
		s.GoalRevision != 1 || s.SourceTaskRevision != 4 || !taskParallelBatchSecondExactIDV2(s.SourceWorkflowID, TaskParallelBatchWorkflowIDPrefixV1) ||
		!taskParallelBatchSecondRefV2(s.SourceReceiptRef, taskParallelBatchSecondReceiptMaxV1) || !taskParallelBatchSecondRefV2(s.MaterialRef, taskParallelBatchSecondMaterialMaxV1) ||
		s.SourceReceiptRef.SHA256 == s.MaterialRef.SHA256 || !parallelDigest(s.SourceReviewDomainDigest) ||
		!parallelDigest(s.AcceptedProofDigest) || !parallelDigest(s.MaterialDomainDigest) ||
		s.Recipient != taskParallelBatchSecondRecipientV1 || !parallelDigest(s.RecipientPromptSHA256) {
		return "", errors.New("task parallel batch second requires exact reviewed identity and source pins")
	}
	d, err := canonicaljson.Fingerprint(taskParallelBatchSecondIdentityDomainV2, identity)
	if err != nil {
		return "", err
	}
	return ID(TaskParallelBatchSecondWorkflowIDPrefixV2 + strings.TrimPrefix(d, "sha256:")), nil
}

// 下列私有 wire 与已冻结 B1 规范来源审阅字段精确对应；不导入 App 或 Task。
// 严格 typed 规范字节核验可拒绝增加任意模型文本、遗漏字段及伪造新格式。
type taskParallelBatchSecondAcceptedAnchorV1 struct {
	TaskID                   string        `json:"task_id"`
	TaskRevision             uint64        `json:"task_revision"`
	GoalTaskID               string        `json:"goal_task_id"`
	GoalRevision             uint64        `json:"goal_revision"`
	PlanMode                 string        `json:"plan_mode"`
	BatchPlanRef             contract.Ref  `json:"batch_plan_ref"`
	BatchPlanDomainDigest    string        `json:"batch_plan_domain_digest"`
	Ordinal                  int           `json:"ordinal"`
	TargetPinDigest          string        `json:"target_pin_digest"`
	ReviewedPlanDigest       string        `json:"reviewed_plan_digest"`
	Definition               DefinitionRef `json:"definition"`
	ConfigFingerprint        string        `json:"config_fingerprint"`
	WorkflowID               ID            `json:"workflow_id"`
	CreatedEventHash         string        `json:"created_event_hash"`
	ExecutionDigest          string        `json:"execution_digest"`
	Sequence                 uint64        `json:"sequence"`
	HeadHash                 string        `json:"head_hash"`
	VerificationDigest       string        `json:"verification_digest"`
	ResearchProvenanceDigest string        `json:"research_provenance_digest"`
	WorkspaceObservation     string        `json:"workspace_observation"`
	ReviewRunID              domain.RunID  `json:"review_run_id"`
	ReviewCreationAnchor     RunAnchor     `json:"review_creation_anchor"`
	ReviewTerminalAnchor     RunAnchor     `json:"review_terminal_anchor"`
	ReviewOutputRef          contract.Ref  `json:"review_output_ref"`
}

type taskParallelBatchSecondAcceptedEvidenceV1 struct {
	RunID            domain.RunID  `json:"run_id"`
	Sequence         uint64        `json:"seq"`
	EventHash        string        `json:"event_hash"`
	AcceptanceDigest string        `json:"acceptance_digest,omitempty"`
	EvidenceRef      *contract.Ref `json:"evidence_ref,omitempty"`
	WorkflowID       string        `json:"workflow_id,omitempty"`
}

type taskParallelBatchSecondAcceptedProofV1 struct {
	Anchor           taskParallelBatchSecondAcceptedAnchorV1   `json:"anchor"`
	GateSequence     uint64                                    `json:"gate_sequence"`
	GateEventHash    string                                    `json:"gate_event_hash"`
	GateReviewDigest string                                    `json:"gate_review_digest"`
	Evidence         taskParallelBatchSecondAcceptedEvidenceV1 `json:"evidence"`
	ReviewOnly       bool                                      `json:"review_only"`
}

type taskParallelBatchSecondSourceMarkerV1 struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Bytes  uint64 `json:"bytes"`
}

type taskParallelBatchSecondSourceUsageV1 struct {
	StepID        string       `json:"step_id"`
	RunID         domain.RunID `json:"run_id"`
	Allowance     uint64       `json:"allowance"`
	ModelRequests uint64       `json:"model_requests"`
}

type taskParallelBatchSecondSourceReceiptV1 struct {
	Version                    int                                    `json:"version"`
	MaterialKind               string                                 `json:"material_kind"`
	WorkspaceHash              string                                 `json:"workspace_hash"`
	GoalTaskID                 string                                 `json:"goal_task_id"`
	GoalRevision               uint64                                 `json:"goal_revision"`
	GoalAcceptanceDigest       string                                 `json:"goal_acceptance_digest"`
	BatchPlanRef               contract.Ref                           `json:"batch_plan_ref"`
	BatchPlanDomainDigest      string                                 `json:"batch_plan_domain_digest"`
	AcceptedPrefix             int                                    `json:"accepted_prefix"`
	SourceOrdinal              int                                    `json:"source_ordinal"`
	DestinationOrdinal         int                                    `json:"destination_ordinal"`
	AcceptedA                  taskParallelBatchSecondAcceptedProofV1 `json:"accepted_a"`
	AcceptedProofDigest        string                                 `json:"accepted_proof_digest"`
	SourceGoalCriterionID      string                                 `json:"source_goal_criterion_id"`
	SourceTaskCriterionID      string                                 `json:"source_task_criterion_id"`
	SourceTarget               TaskParallelBatchTargetPinV1           `json:"source_target"`
	SourceTargetPinDigest      string                                 `json:"source_target_pin_digest"`
	SourceMarker               taskParallelBatchSecondSourceMarkerV1  `json:"source_marker"`
	SourceWorkspaceObservation string                                 `json:"source_workspace_observation"`
	SourceNodeUsage            []taskParallelBatchSecondSourceUsageV1 `json:"source_node_usage"`
	SourceMaxModelRequests     uint64                                 `json:"source_max_model_requests"`
	SourceActualModelRequests  uint64                                 `json:"source_actual_model_requests"`
	BatchMaxModelRequests      uint64                                 `json:"batch_max_model_requests"`
	AdmissionProbesIncluded    bool                                   `json:"admission_probes_included"`
	Destination                taskParallelBatchPlanItemV1            `json:"destination"`
	DestinationTaskCriterionID string                                 `json:"destination_task_criterion_id"`
	Recipient                  string                                 `json:"recipient"`
	RecipientPromptSHA256      string                                 `json:"recipient_prompt_sha256"`
	MaxMaterialBytes           uint64                                 `json:"max_material_bytes"`
	MaterialSHA256             string                                 `json:"material_sha256"`
	MaterialBytes              uint64                                 `json:"material_bytes"`
	MaterialDigest             string                                 `json:"material_digest"`
	ReviewOnly                 bool                                   `json:"review_only"`
	ExecutionAvailable         bool                                   `json:"execution_available"`
	PersistedByThisReview      bool                                   `json:"persisted_by_this_review"`
}

type taskParallelBatchSecondSourceCriterionV1 struct {
	CriterionID string                     `json:"criterion_id"`
	Required    bool                       `json:"required"`
	Verdict     contract.EvaluationVerdict `json:"verdict"`
	Checks      []string                   `json:"checks"`
}

type taskParallelBatchSecondSourceCoverageV1 struct {
	ObjectID       string                  `json:"object_id"`
	Status         contract.CoverageStatus `json:"status"`
	RunID          domain.RunID            `json:"run_id"`
	SubjectVersion string                  `json:"subject_version"`
	EvidenceSHA256 string                  `json:"evidence_sha256"`
	EvidenceBytes  int64                   `json:"evidence_bytes"`
}

type taskParallelBatchSecondSourceMaterialV1 struct {
	Version                        int                                        `json:"version"`
	MaterialKind                   string                                     `json:"material_kind"`
	BatchPlanDomainDigest          string                                     `json:"batch_plan_domain_digest"`
	GoalTaskID                     string                                     `json:"goal_task_id"`
	GoalRevision                   uint64                                     `json:"goal_revision"`
	AcceptedPrefix                 int                                        `json:"accepted_prefix"`
	SourceOrdinal                  int                                        `json:"source_ordinal"`
	SourceTaskID                   string                                     `json:"source_task_id"`
	SourceTaskRevision             uint64                                     `json:"source_task_revision"`
	SourceWorkflowID               ID                                         `json:"source_workflow_id"`
	AcceptedProofDigest            string                                     `json:"accepted_proof_digest"`
	SourceAcceptanceDigest         string                                     `json:"source_acceptance_digest"`
	SourceVerificationDigest       string                                     `json:"source_verification_digest"`
	SourceResearchProvenanceDigest string                                     `json:"source_research_provenance_digest"`
	SourceWorkspaceObservation     string                                     `json:"source_workspace_observation"`
	SourceGoalCriterionID          string                                     `json:"source_goal_criterion_id"`
	Criteria                       []taskParallelBatchSecondSourceCriterionV1 `json:"criteria"`
	Coverage                       []taskParallelBatchSecondSourceCoverageV1  `json:"coverage"`
	SourceMarker                   taskParallelBatchSecondSourceMarkerV1      `json:"source_marker"`
	DestinationOrdinal             int                                        `json:"destination_ordinal"`
	DestinationTaskID              string                                     `json:"destination_task_id"`
	DestinationTaskRevision        uint64                                     `json:"destination_task_revision"`
	DestinationGoalCriterionID     string                                     `json:"destination_goal_criterion_id"`
	DestinationTaskCriterionID     string                                     `json:"destination_task_criterion_id"`
	DestinationTargetPinDigest     string                                     `json:"destination_target_pin_digest"`
	Recipient                      string                                     `json:"recipient"`
	RecipientPromptSHA256          string                                     `json:"recipient_prompt_sha256"`
	ExecutionAuthority             bool                                       `json:"execution_authority"`
}

// taskParallelBatchSecondArtifactV2 核验原制品的内容寻址身份、严格 typed wire、规范脱敏字节与独立域。
func taskParallelBatchSecondArtifactV2(ref contract.Ref, digest, domainName string, raw []byte, max int64, dest any) error {
	if !taskParallelBatchSecondRefV2(ref, max) || int64(len(raw)) != ref.Bytes || taskParallelBatchSHA256V1(raw) != ref.SHA256 ||
		!parallelDigest(digest) || taskParallelDecodeV2(raw, dest, true) != nil || !bytes.Equal(raw, contract.RedactJSON(raw)) {
		return errors.New("task parallel batch second source artifact bytes or exact wire mismatch")
	}
	d, err := canonicaljson.Fingerprint(domainName, dest)
	if err != nil || d != digest {
		return errors.New("task parallel batch second source artifact domain mismatch")
	}
	return nil
}

// taskParallelBatchSecondAcceptedV2 只校验 B1 中的第一项已接受声明坐标。
// 不能以此等价于真正的 A Gate/TaskComplete/Journal；未来 App 必须独立重核。
func taskParallelBatchSecondAcceptedV2(id TaskParallelBatchSecondIdentityV2, plan taskParallelBatchPlanV1, receipt taskParallelBatchSecondSourceReceiptV1) error {
	x := receipt.AcceptedA.Anchor
	proof := receipt.AcceptedA
	a := plan.Items[0]
	source := id.Source
	wid, err := TaskParallelBatchWorkflowIDV1(a.TaskID, id.BatchPlanDomainDigest, id.BatchPlanRef.SHA256, 1, a.Plan.Digest, a.Definition.Artifact.SHA256, a.ConfigFingerprint, a.TargetPinDigest, a.MaxModelRequests)
	digest, digestErr := canonicaljson.Fingerprint(taskParallelBatchSecondAcceptedProofDomainV1, proof)
	if err != nil || digestErr != nil || digest != receipt.AcceptedProofDigest || digest != source.AcceptedProofDigest ||
		wid != source.SourceWorkflowID || x.WorkflowID != wid || x.PlanMode != TaskParallelBatchModeV1 ||
		x.TaskID != a.TaskID || x.TaskID != source.SourceTaskID || x.TaskRevision != source.SourceTaskRevision ||
		x.GoalTaskID != plan.GoalTaskID || x.GoalRevision != plan.GoalRevision || x.Ordinal != 1 || x.BatchPlanRef != id.BatchPlanRef ||
		x.BatchPlanDomainDigest != id.BatchPlanDomainDigest || x.TargetPinDigest != a.TargetPinDigest ||
		x.ReviewedPlanDigest != a.Plan.Digest || x.Definition != a.Definition || x.ConfigFingerprint != a.ConfigFingerprint ||
		x.Sequence < 17 || x.Sequence > taskParallelMaxEventsV2 || proof.GateSequence != x.Sequence-1 || !proof.ReviewOnly ||
		!parallelDigest(x.ExecutionDigest) || !parallelDigest(x.VerificationDigest) || !parallelDigest(x.ResearchProvenanceDigest) ||
		!parallelDigest(x.WorkspaceObservation) || x.WorkspaceObservation != receipt.SourceWorkspaceObservation ||
		!parallelDigest(proof.GateReviewDigest) || !validDefinitionID(string(x.ReviewRunID)) ||
		x.ReviewCreationAnchor.Sequence != 1 || !parallelAnchor(x.ReviewCreationAnchor) || !parallelAnchor(x.ReviewTerminalAnchor) ||
		x.ReviewTerminalAnchor.Sequence <= 1 || x.ReviewCreationAnchor.EventHash == x.ReviewTerminalAnchor.EventHash ||
		!parallelOutput(&x.ReviewOutputRef) || receipt.SourceMarker != (taskParallelBatchSecondSourceMarkerV1{Path: a.Target.Path, SHA256: a.Target.ExpectedAfterSHA256, Bytes: a.Target.ExpectedAfterBytes}) {
		return errors.New("task parallel batch second source accepted proof coordinates mismatch")
	}
	seenHash := map[string]bool{}
	for _, h := range []string{x.CreatedEventHash, x.HeadHash, proof.GateEventHash, x.ReviewCreationAnchor.EventHash, x.ReviewTerminalAnchor.EventHash} {
		if !parallelBareHash(h) || h == GenesisHash || seenHash[h] {
			return errors.New("task parallel batch second source accepted anchor collision")
		}
		seenHash[h] = true
	}
	e := proof.Evidence
	if e.RunID != x.ReviewRunID || e.Sequence != x.ReviewTerminalAnchor.Sequence || e.EventHash != x.ReviewTerminalAnchor.EventHash ||
		e.AcceptanceDigest != a.AcceptanceDigest || e.EvidenceRef == nil || *e.EvidenceRef != x.ReviewOutputRef || e.WorkflowID != string(wid) {
		return errors.New("task parallel batch second source acceptance evidence mismatch")
	}
	roles := [5]string{"research-a", "research-b", "worker", "program", "review"}
	caps := [5]uint64{2, 2, 3, 0, 2}
	if len(receipt.SourceNodeUsage) != len(roles) {
		return errors.New("task parallel batch second source usage missing")
	}
	used := uint64(0)
	seenRuns := map[domain.RunID]bool{}
	for i, n := range receipt.SourceNodeUsage {
		if n.StepID != roles[i] || !validDefinitionID(string(n.RunID)) || seenRuns[n.RunID] || n.Allowance != caps[i] ||
			n.ModelRequests > n.Allowance || i != 3 && n.ModelRequests == 0 || i == 4 && n.RunID != x.ReviewRunID {
			return errors.New("task parallel batch second source usage declaration mismatch")
		}
		used += n.ModelRequests
		seenRuns[n.RunID] = true
	}
	if used != receipt.SourceActualModelRequests || used > 9 {
		return errors.New("task parallel batch second source usage total mismatch")
	}
	return nil
}

// taskParallelBatchSecondSourceV2 对照 exact B1 规范 bytes，仅解释有限结构化前序来源声明。
func taskParallelBatchSecondSourceV2(id TaskParallelBatchSecondIdentityV2, plan taskParallelBatchPlanV1, d Definition, receiptRaw, materialRaw []byte) (taskParallelBatchSecondSourceReceiptV1, error) {
	var r taskParallelBatchSecondSourceReceiptV1
	var m taskParallelBatchSecondSourceMaterialV1
	invalid := errors.New("task parallel batch second predecessor source or material does not match frozen original rows")
	s := id.Source
	a, b := plan.Items[0], plan.Items[1]
	if err := taskParallelBatchSecondArtifactV2(s.SourceReceiptRef, s.SourceReviewDomainDigest, taskParallelBatchSecondSourceDomainV1, receiptRaw, taskParallelBatchSecondReceiptMaxV1, &r); err != nil {
		return r, err
	}
	if err := taskParallelBatchSecondArtifactV2(s.MaterialRef, s.MaterialDomainDigest, taskParallelBatchSecondMaterialDomainV1, materialRaw, taskParallelBatchSecondMaterialMaxV1, &m); err != nil {
		return r, err
	}
	if r.Version != 1 || r.MaterialKind != taskParallelBatchSecondMaterialKindV1 || r.WorkspaceHash != id.WorkspaceHash ||
		r.GoalTaskID != plan.GoalTaskID || r.GoalRevision != plan.GoalRevision || r.GoalAcceptanceDigest != plan.GoalAcceptanceDigest ||
		r.BatchPlanRef != id.BatchPlanRef || r.BatchPlanDomainDigest != id.BatchPlanDomainDigest || r.AcceptedPrefix != 1 ||
		r.SourceOrdinal != 1 || r.DestinationOrdinal != 2 || r.SourceGoalCriterionID != a.CriterionID ||
		!contract.ValidAcceptanceIdentifier(r.SourceTaskCriterionID) || !contract.ValidAcceptanceIdentifier(r.DestinationTaskCriterionID) ||
		r.SourceTarget != a.Target || r.SourceTargetPinDigest != a.TargetPinDigest || r.SourceMaxModelRequests != 9 || r.BatchMaxModelRequests != 18 || r.AdmissionProbesIncluded ||
		!reflect.DeepEqual(r.Destination, b) || r.Recipient != s.Recipient || r.RecipientPromptSHA256 != s.RecipientPromptSHA256 ||
		r.RecipientPromptSHA256 != taskParallelBatchSHA256V1([]byte(d.Nodes[0].Prompt)) || r.MaxMaterialBytes != taskParallelBatchSecondMaterialMaxV1 ||
		r.MaterialSHA256 != s.MaterialRef.SHA256 || r.MaterialBytes != uint64(s.MaterialRef.Bytes) || r.MaterialDigest != s.MaterialDomainDigest ||
		!r.ReviewOnly || r.ExecutionAvailable || r.PersistedByThisReview {
		return r, invalid
	}
	if len(d.Verification.Criteria) != 1 || d.Verification.Criteria[0].ID != r.DestinationTaskCriterionID ||
		!d.Verification.Criteria[0].Required || !slices.Equal(d.Verification.Criteria[0].Checks, []string{"check"}) ||
		d.Verification.Criteria[0].Statement != "answer-next.txt contains exactly fixture-result-next followed by one newline" {
		return r, invalid
	}
	if err := taskParallelBatchSecondAcceptedV2(id, plan, r); err != nil {
		return r, err
	}
	x := r.AcceptedA.Anchor
	if m.Version != 1 || m.MaterialKind != r.MaterialKind || m.BatchPlanDomainDigest != id.BatchPlanDomainDigest || m.GoalTaskID != r.GoalTaskID ||
		m.GoalRevision != r.GoalRevision || m.AcceptedPrefix != 1 || m.SourceOrdinal != 1 || m.SourceTaskID != s.SourceTaskID ||
		m.SourceTaskRevision != s.SourceTaskRevision || m.SourceWorkflowID != s.SourceWorkflowID || m.AcceptedProofDigest != s.AcceptedProofDigest ||
		m.SourceAcceptanceDigest != a.AcceptanceDigest || m.SourceVerificationDigest != x.VerificationDigest ||
		m.SourceResearchProvenanceDigest != x.ResearchProvenanceDigest || m.SourceWorkspaceObservation != x.WorkspaceObservation ||
		m.SourceGoalCriterionID != r.SourceGoalCriterionID || m.SourceMarker != r.SourceMarker ||
		m.DestinationOrdinal != 2 || m.DestinationTaskID != b.TaskID || m.DestinationTaskRevision != b.Plan.TaskRevision ||
		m.DestinationGoalCriterionID != b.CriterionID || m.DestinationTaskCriterionID != r.DestinationTaskCriterionID ||
		m.DestinationTargetPinDigest != b.TargetPinDigest || m.Recipient != s.Recipient || m.RecipientPromptSHA256 != s.RecipientPromptSHA256 ||
		m.ExecutionAuthority || len(m.Criteria) != 1 || len(m.Coverage) != 2 {
		return r, invalid
	}
	c := m.Criteria[0]
	if c.CriterionID != r.SourceTaskCriterionID || !c.Required || c.Verdict != contract.VerdictPassed || !slices.Equal(c.Checks, []string{"check"}) {
		return r, invalid
	}
	for i, role := range []string{"program", "review"} {
		v := m.Coverage[i]
		if v.ObjectID != role || v.Status != contract.CoverageCompleted || v.RunID != r.SourceNodeUsage[i+3].RunID ||
			v.SubjectVersion != x.WorkspaceObservation || !parallelDigest(v.EvidenceSHA256) || v.EvidenceBytes <= 0 {
			return r, invalid
		}
	}
	if m.Coverage[0].EvidenceSHA256 == m.Coverage[1].EvidenceSHA256 {
		return r, invalid
	}
	return r, nil
}

// taskParallelBatchSecondPlanV2 精确核对第二项的冻结原批次；源审阅在 A 验收后另由 App 真实核验。
func taskParallelBatchSecondPlanV2(id TaskParallelBatchSecondIdentityV2, d Definition, batchRaw, receiptRaw, materialRaw []byte) (taskParallelBatchSecondSourceReceiptV1, error) {
	var empty taskParallelBatchSecondSourceReceiptV1
	if _, err := TaskParallelBatchSecondWorkflowIDV2(id); err != nil {
		return empty, err
	}
	p, err := taskParallelBatchPlanFromArtifactV1(id.BatchPlanRef, id.BatchPlanDomainDigest, batchRaw)
	if err != nil {
		return empty, err
	}
	a, b := p.Items[0], p.Items[1]
	if p.WorkspaceHash != id.WorkspaceHash || p.GoalTaskID != id.Source.GoalTaskID || p.GoalRevision != id.Source.GoalRevision ||
		a.TaskID != id.Source.SourceTaskID || a.Plan.TaskRevision != 1 || b.TaskID != id.TaskID || b.Plan.TaskRevision != id.AuthorizedRevision ||
		b.Plan.Digest != id.ReviewedPlanDigest || b.Definition != id.Definition || b.ConfigFingerprint != id.ConfigFingerprint ||
		b.TargetPinDigest != id.TargetPinDigest || b.MaxModelRequests != id.RowCap || p.MaxModelRequests != id.TotalCap ||
		d.Verification == nil || d.Verification.Digest != b.AcceptanceDigest || d.ParallelBudgets == nil || *d.ParallelBudgets != b.NodeLimits || d.MaxModelRequests != id.RowCap {
		return empty, fmt.Errorf("task parallel batch second original frozen rows or budget mismatch")
	}
	return taskParallelBatchSecondSourceV2(id, p, d, receiptRaw, materialRaw)
}

// taskParallelBatchSecondPreparedArtifactFactsV2 只核原第二项定义、批次、来源与材料的规范声明。
// 调用方不能由此推断实际 Task、Host、历史验收或派发；Created 仍有独立真实事件形状约束。
func taskParallelBatchSecondPreparedArtifactFactsV2(id TaskParallelBatchSecondIdentityV2, definitionRaw, batchRaw, receiptRaw, materialRaw []byte) (Definition, taskParallelBatchSecondSourceReceiptV1, [2]string, error) {
	var d Definition
	var r taskParallelBatchSecondSourceReceiptV1
	var coverage [2]string
	if _, err := TaskParallelBatchSecondWorkflowIDV2(id); err != nil {
		return d, r, coverage, err
	}
	ref := id.Definition.Artifact
	if !taskParallelBatchSecondRefV2(ref, taskParallelBatchSecondDefinitionMaxV2) || int64(len(definitionRaw)) != ref.Bytes ||
		taskParallelBatchSHA256V1(definitionRaw) != ref.SHA256 || taskParallelDecodeV2(definitionRaw, &d, true) != nil ||
		!bytes.Equal(definitionRaw, contract.RedactJSON(definitionRaw)) || d.ValidateTaskParallelV2() != nil ||
		d.ID != id.Definition.ID || d.Revision != id.Definition.Revision || d.WorkspaceHash != id.WorkspaceHash {
		return Definition{}, r, coverage, errors.New("task parallel batch second original prepared definition artifact mismatch")
	}
	r, err := taskParallelBatchSecondPlanV2(id, d, batchRaw, receiptRaw, materialRaw)
	if err != nil {
		return Definition{}, taskParallelBatchSecondSourceReceiptV1{}, coverage, err
	}
	// 同一已由专属 source checker 验证的规范材料，其原 A 两个覆盖证据摘要也不能成为 B 自身产出。
	// 此处仅提取已经核验的坐标，不另行解释或放宽材料合同。
	var m taskParallelBatchSecondSourceMaterialV1
	if err := taskParallelDecodeV2(materialRaw, &m, true); err != nil || len(m.Coverage) != 2 {
		return Definition{}, taskParallelBatchSecondSourceReceiptV1{}, coverage, errors.New("task parallel batch second source coverage missing")
	}
	coverage = [2]string{m.Coverage[0].EvidenceSHA256, m.Coverage[1].EvidenceSHA256}
	return d, r, coverage, nil
}

// ValidateTaskParallelBatchSecondPreparedArtifactsV2 供第二项准备、入场和事件重放共用完全相同的原始制品校验。
// 不构造事件或运行，也不证明实际来源、准备绑定、准入或授权。
func ValidateTaskParallelBatchSecondPreparedArtifactsV2(id TaskParallelBatchSecondIdentityV2, definitionJSON, batchPlanJSON, sourceReceiptJSON, materialJSON []byte) error {
	_, _, _, err := taskParallelBatchSecondPreparedArtifactFactsV2(id, definitionJSON, batchPlanJSON, sourceReceiptJSON, materialJSON)
	return err
}
