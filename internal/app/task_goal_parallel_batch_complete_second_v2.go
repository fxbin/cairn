// [INPUT]: 原第二项实际 schema4 账本、冻结来源、独立报告与明确人门。
// [OUTPUT]: 第二项专属只读人门/完成审阅和原修订唯一 Task 完成 CAS。
// [POS]: 不批准人门、不启动或调度 Run、不重用第一项验收或终结父 Goal。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/task"
	tasksqlite "github.com/fxbin/cairn/internal/capabilities/task/sqlite"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

// GoalParallelBatchSecondExecutionProofAnchorV2 固定第二项独立实际证据选择及原前序来源坐标。
// 不把选择或历史材料作为批准或运行授权。
type GoalParallelBatchSecondExecutionProofAnchorV2 struct {
	TaskID                   TaskID                                      `json:"task_id"`
	TaskRevision             uint64                                      `json:"task_revision"`
	GoalTaskID               TaskID                                      `json:"goal_task_id"`
	GoalRevision             uint64                                      `json:"goal_revision"`
	PlanMode                 string                                      `json:"plan_mode"`
	BatchPlanRef             contract.Ref                                `json:"batch_plan_ref"`
	BatchPlanDomainDigest    string                                      `json:"batch_plan_domain_digest"`
	Ordinal                  int                                         `json:"ordinal"`
	TargetPinDigest          string                                      `json:"target_pin_digest"`
	SecondSource             task.GoalParallelBatchSecondSourceBindingV1 `json:"second_source"`
	ReviewedPlanDigest       string                                      `json:"reviewed_plan_digest"`
	Definition               WorkflowDefinitionRef                       `json:"definition"`
	ConfigFingerprint        string                                      `json:"config_fingerprint"`
	HostLaunch               workflow.HostLaunchRecordV1                 `json:"host_launch"`
	WorkflowID               workflow.ID                                 `json:"workflow_id"`
	CreatedEventHash         string                                      `json:"created_event_hash"`
	ExecutionDigest          string                                      `json:"execution_digest"`
	Sequence                 uint64                                      `json:"sequence"`
	HeadHash                 string                                      `json:"head_hash"`
	VerificationDigest       string                                      `json:"verification_digest"`
	ResearchProvenanceDigest string                                      `json:"research_provenance_digest"`
	WorkspaceObservation     string                                      `json:"workspace_observation"`
	ReviewRunID              domain.RunID                                `json:"review_run_id"`
	ReviewCreationAnchor     workflow.RunAnchor                          `json:"review_creation_anchor"`
	ReviewTerminalAnchor     workflow.RunAnchor                          `json:"review_terminal_anchor"`
	ReviewOutputRef          contract.Ref                                `json:"review_output_ref"`
}

type GoalParallelBatchSecondGateReviewV2 struct {
	Anchor     GoalParallelBatchSecondExecutionProofAnchorV2 `json:"anchor"`
	ReviewOnly bool                                          `json:"review_only"`
}

type GoalParallelBatchSecondTaskCompletionV2 struct {
	Anchor           GoalParallelBatchSecondExecutionProofAnchorV2 `json:"anchor"`
	GateSequence     uint64                                        `json:"gate_sequence"`
	GateEventHash    string                                        `json:"gate_event_hash"`
	GateReviewDigest string                                        `json:"gate_review_digest"`
	Evidence         task.Evidence                                 `json:"evidence"`
	ReviewOnly       bool                                          `json:"review_only"`
}

type taskParallelBatchSecondCompletionProofV2 struct {
	choice GoalParallelBatchSecondTaskCompletionV2
	report *WorkflowVerificationReport
}

// goalParallelBatchSecondExecutionAnchorV2 比较真实专属状态、完整 typed ledger 及已由独立 reader 核验的报告。
// 第二项 Review、根材料与 Join 证据不可用第一项报告或旧模式代替。
func goalParallelBatchSecondExecutionAnchorV2(view TaskView, read workflowsqlite.TaskParallelBatchSecondReadV2, artifacts taskParallelBatchSecondArtifactsV2, report *WorkflowVerificationReport) (GoalParallelBatchSecondExecutionProofAnchorV2, error) {
	var empty GoalParallelBatchSecondExecutionProofAnchorV2
	s, w, b := read.Snapshot, view.Workflow, view.WorkflowBinding
	if s == nil || w == nil || b == nil || b.PlanMode != task.GoalParallelBatchSecondBindingModeV2 || !b.Attached ||
		b.GoalParallelBatch == nil || b.GoalParallelBatch.SecondSource == nil || len(view.Assignments) != 0 || validateTaskWorkflowBinding(view.Task) != nil ||
		w.PlanMode != workflow.TaskParallelBatchSecondModeV2 || w.ParallelV2 != nil || w.ParallelBatchV1 != nil || w.ParallelBatchSecondV2 == nil ||
		w.WorkflowID != b.WorkflowID || w.TaskID != string(view.ID) || w.TaskState != string(view.State) || w.WorkspaceHash != view.WorkspaceHash ||
		w.ConfigFingerprint != b.ConfigFingerprint || w.PlanSHA256 != b.ReviewedPlanDigest || w.Definition == nil || *w.Definition != taskWorkflowDefinitionRef(*b) ||
		w.HostLaunch == nil || *w.HostLaunch != s.Created.HostLaunch || w.Authorization != workflow.TaskWorkflowAuthorization || w.Sequence != s.HeadSeq ||
		w.ParallelBatchSecondV2.HeadHash != s.HeadHash || w.Finished != s.Finished || w.FinishState != s.FinishState ||
		w.ParallelBatchSecondV2.ExecutionDigest != s.Created.ExecutionDigest || !reflect.DeepEqual(w.ParallelBatchSecondV2.Batch, s.Created.Batch) ||
		s.WorkflowID != workflow.ID(b.WorkflowID) || s.Created.TaskID != string(view.ID) || s.WorkspaceHash != view.WorkspaceHash ||
		s.Created.Batch.BatchPlanRef != b.GoalParallelBatch.BatchPlanRef || s.Created.Batch.BatchPlanDomainDigest != b.GoalSequenceDigest ||
		b.GoalSequenceDigest != b.PreparedGoalSequenceDigest || s.Created.Batch.Ordinal != 2 || s.Created.Batch.TargetPinDigest != b.GoalParallelBatch.TargetPinDigest ||
		s.Created.Batch.RowCap != 9 || s.Created.Batch.TotalCap != 18 || len(s.Nodes) != 6 || len(w.ParallelBatchSecondV2.Nodes) != 6 || len(s.ReadyNodes) != 0 ||
		len(w.ParallelBatchSecondV2.ActiveNodes) != 0 || len(w.ParallelBatchSecondV2.ReadyNodes) != 0 ||
		w.Paused || w.PendingApproval != nil || w.PendingReconcile != nil || len(w.RequiresReconcile) != 0 || len(read.Events) < 15 ||
		report == nil || w.Verification == nil || !reflect.DeepEqual(w.Verification, report) || report.Evaluation.Verdict != contract.VerdictPassed ||
		report.Evaluation.AcceptanceDigest != view.Definition.AcceptanceDigest || report.Evaluation.AcceptanceDigest != s.Created.AcceptanceDigest ||
		report.ResearchProvenance != nil || report.BatchResearchProvenance != nil || report.BatchSecondResearchProvenance == nil {
		return empty, ErrTaskUnverified
	}
	identity, err := goalParallelBatchSecondIdentityPinsV2(view.Task, *b)
	if err != nil || identity.Source != s.Created.Batch.Source || s.Created.GoalID != identity.Source.GoalTaskID || s.Created.GoalRevision != identity.Source.GoalRevision {
		return empty, ErrStateCorrupt
	}
	prov := report.BatchSecondResearchProvenance
	if prov.Version != 2 || !reflect.DeepEqual(prov.Batch, s.Created.Batch) || prov.ExecutionDigest != s.Created.ExecutionDigest ||
		prov.PlanMode != s.Created.PlanMode || prov.TaskID != s.Created.TaskID || prov.WorkflowID != s.WorkflowID || prov.WorkspaceHash != s.WorkspaceHash ||
		prov.GoalSequenceDigest != s.Created.GoalSequenceDigest || prov.ReviewedPlanDigest != s.Created.ReviewedPlanDigest ||
		prov.DefinitionSHA256 != s.Created.Definition.Artifact.SHA256 || prov.HostLaunchSHA256 != s.Created.HostLaunch.LaunchSHA256 || prov.RootObservation != s.RootObservation ||
		prov.ResearchAApplication.Version != 1 || prov.ResearchAApplication.SourceBinding != identity.Source ||
		prov.ResearchAApplication.BasePromptSHA256 != identity.Source.RecipientPromptSHA256 ||
		!validIssueDigest(prov.ResearchAApplication.ComposedTaskSHA256) || prov.ResearchAApplication.ComposedTaskBytes == 0 || prov.ResearchAApplication.ExecutionAuthority {
		return empty, ErrTaskUnverified
	}
	first := read.Events[0]
	if first.Type != workflow.TaskParallelBatchSecondCreatedV2 || first.SchemaVersion != workflow.TaskParallelBatchSecondEventSchemaV2 ||
		first.Seq != 1 || first.WorkflowID != s.WorkflowID || !validIssueDigest("sha256:"+first.EventHash) {
		return empty, ErrStateCorrupt
	}
	ids := []string{"research-a", "research-b", "worker", "program", "review"}
	for i, id := range ids {
		n, v := s.Nodes[i], w.ParallelBatchSecondV2.Nodes[i]
		if n.ID != id || n.State != workflow.TaskParallelSucceededV2 || n.Claim == nil || n.CreationAnchor == nil || n.RunHead == nil || n.Output == nil ||
			v.StepID != id || v.State != n.State || v.RunID != n.Claim.RunID || v.ClaimEventHash != n.ClaimEventHash ||
			v.CreationAnchor == nil || *v.CreationAnchor != *n.CreationAnchor || v.RunHead == nil || *v.RunHead != *n.RunHead ||
			v.Output == nil || *v.Output != *n.Output || v.ModelRequests != n.ModelRequests || v.Allowance != n.Claim.Allowance {
			return empty, ErrTaskUnverified
		}
	}
	gateStatus := w.ParallelBatchSecondV2.Nodes[5]
	if gateStatus.StepID != "accept" || gateStatus.RunID != "" || gateStatus.State != s.Nodes[5].State {
		return empty, ErrStateCorrupt
	}
	n := s.Nodes[4]
	if n.Claim.RunID != report.ReviewRunID || n.RunHead.Sequence == 0 || !validIssueDigest("sha256:"+n.RunHead.EventHash) ||
		n.Output.MediaType != "application/json" || n.Output.Bytes <= 0 || !validIssueDigest(n.Output.SHA256) || n.Output.TruncatedPreview != "" ||
		!validIssueDigest(n.VerificationDigest) || !validIssueDigest(n.ResearchProvenanceDigest) ||
		w.ParallelBatchSecondV2.VerificationDigest != n.VerificationDigest || w.ParallelBatchSecondV2.ResearchProvenanceDigest != n.ResearchProvenanceDigest ||
		w.ParallelBatchSecondV2.WorkspaceObservation != n.WorkspaceObservation {
		return empty, ErrStateCorrupt
	}
	var source GoalParallelBatchPredecessorSourceReceiptV1
	if decodeGoalParallelBatchJSONV1(artifacts.SourceReceiptJSON, &source) != nil ||
		source.AcceptedProofDigest != identity.Source.AcceptedProofDigest ||
		string(source.AcceptedA.Anchor.TaskID) != identity.Source.SourceTaskID || source.AcceptedA.Anchor.WorkflowID != identity.Source.SourceWorkflowID ||
		source.AcceptedA.Anchor.ReviewRunID == n.Claim.RunID || source.AcceptedA.Anchor.ReviewOutputRef.SHA256 == n.Output.SHA256 ||
		source.AcceptedA.Anchor.VerificationDigest == n.VerificationDigest || source.AcceptedA.Anchor.ResearchProvenanceDigest == n.ResearchProvenanceDigest {
		return empty, ErrTaskUnverified
	}
	verificationDigest, err := workflowVerificationDigest(report)
	if err != nil || verificationDigest != n.VerificationDigest {
		return empty, ErrStateCorrupt
	}
	researchDigest, err := taskParallelBatchSecondResearchDigestV2(report)
	if err != nil || researchDigest != n.ResearchProvenanceDigest {
		return empty, ErrStateCorrupt
	}
	subject, ok := report.Scope.Object(workflowReviewCoverageID)
	if !ok || subject.Version == "" || subject.Version != n.WorkspaceObservation {
		return empty, ErrStateCorrupt
	}
	ref := *n.Output
	return GoalParallelBatchSecondExecutionProofAnchorV2{
		TaskID: view.ID, TaskRevision: view.Revision, GoalTaskID: TaskID(s.Created.GoalID), GoalRevision: s.Created.GoalRevision, PlanMode: b.PlanMode,
		BatchPlanRef: s.Created.Batch.BatchPlanRef, BatchPlanDomainDigest: s.Created.Batch.BatchPlanDomainDigest, Ordinal: 2, TargetPinDigest: s.Created.Batch.TargetPinDigest,
		SecondSource: *b.GoalParallelBatch.SecondSource, ReviewedPlanDigest: b.ReviewedPlanDigest, Definition: taskWorkflowDefinitionRef(*b), ConfigFingerprint: b.ConfigFingerprint,
		HostLaunch: s.Created.HostLaunch, WorkflowID: s.WorkflowID, CreatedEventHash: first.EventHash, ExecutionDigest: s.Created.ExecutionDigest, Sequence: s.HeadSeq, HeadHash: s.HeadHash,
		VerificationDigest: n.VerificationDigest, ResearchProvenanceDigest: n.ResearchProvenanceDigest, WorkspaceObservation: subject.Version, ReviewRunID: n.Claim.RunID,
		ReviewCreationAnchor: *n.CreationAnchor, ReviewTerminalAnchor: *n.RunHead, ReviewOutputRef: ref}, nil
}

// checkGoalParallelBatchSecondCurrentAcceptanceV2 用原双配置核实际 A 文件和 B 文件、B 自己的当前报告。
// A 的原完整工作区观察已由真实历史核验保留，不能在 B 写入后要求当前全文等于过去。
func checkGoalParallelBatchSecondCurrentAcceptanceV2(input GoalParallelBatchScopeV1, p GoalParallelBatchPlanV1, report *WorkflowVerificationReport) error {
	scopes, _, err := goalParallelBatchExecutionScopesV1(input, p)
	if err != nil {
		return err
	}
	if err := requireTaskParallelBatchMarkerV1(scopes[0], workflow.TaskParallelBatchTargetPinV1(p.Items[0].Target)); err != nil {
		return err
	}
	if err := requireTaskParallelBatchSecondMarkerV2(scopes[1], workflow.TaskParallelBatchTargetPinV1(p.Items[1].Target)); err != nil {
		return err
	}
	return requireCurrentWorkflowVerification(scopes[1].Workspace, scopes[1].Config, report)
}

// deriveGoalParallelBatchSecondGateReviewV2 供独立人门审阅和将来专属决定锁内共同重核。
// 此处不追加 Gate、Finish 或其它事件。
func (service Service) deriveGoalParallelBatchSecondGateReviewV2(ctx context.Context, input GoalParallelBatchScopeV1, current task.Task, raw []byte, batchDigest string) (GoalParallelBatchSecondGateReviewV2, error) {
	var empty GoalParallelBatchSecondGateReviewV2
	scope, hash, p, err := service.checkGoalParallelBatchSecondAttachedV2(ctx, input, current, raw, batchDigest)
	if err != nil {
		return empty, err
	}
	view, err := service.GetTask(ctx, scope, current.ID)
	if err != nil {
		return empty, err
	}
	if !reflect.DeepEqual(view.Task, current) || view.Workflow == nil || view.Workflow.Phase != "waiting_human" {
		return empty, ErrTaskConflict
	}
	_, artifacts, read, err := taskParallelBatchSecondOwnedReadV2(ctx, scope.StateDir, hash, current)
	if err != nil {
		return empty, err
	}
	s := read.Snapshot
	if s == nil || s.HeadSeq != 15 || len(read.Events) != 15 || !s.HumanReview || s.Finished || len(s.Nodes) != 6 ||
		read.Events[14].Type != workflow.TaskParallelBatchSecondAttemptObservedV2 ||
		s.Created.GoalID != string(p.GoalTaskID) || s.Created.GoalRevision != p.GoalRevision ||
		s.Nodes[5].ID != "accept" || s.Nodes[5].State != workflow.TaskParallelPendingV2 {
		return empty, ErrTaskConflict
	}
	report, err := taskParallelBatchSecondVerifiedReportV2(ctx, scope.StateDir, read, artifacts)
	if err != nil {
		return empty, err
	}
	anchor, err := goalParallelBatchSecondExecutionAnchorV2(view, read, artifacts, report)
	if err != nil {
		return empty, err
	}
	if err := checkGoalParallelBatchSecondCurrentAcceptanceV2(input, p, report); err != nil {
		return empty, err
	}
	return GoalParallelBatchSecondGateReviewV2{Anchor: anchor, ReviewOnly: true}, nil
}

// checkGoalParallelBatchSecondReviewStillCurrentV2 在只读选择返回前复核当前实际 Task 与链头。
// 真正的决定与完成动作必须在原锁内重新推导选择。
func (service Service) checkGoalParallelBatchSecondReviewStillCurrentV2(ctx context.Context, scope TaskScope, a GoalParallelBatchSecondExecutionProofAnchorV2) error {
	latest, err := service.GetTask(ctx, scope, a.TaskID)
	if err != nil {
		return err
	}
	w, b := latest.Workflow, latest.WorkflowBinding
	if latest.Revision != a.TaskRevision || latest.State != task.Active || b == nil || b.GoalParallelBatch == nil || b.GoalParallelBatch.SecondSource == nil ||
		*b.GoalParallelBatch.SecondSource != a.SecondSource || w == nil || w.ParallelBatchSecondV2 == nil ||
		w.PlanMode != workflow.TaskParallelBatchSecondModeV2 || w.WorkflowID != string(a.WorkflowID) ||
		w.Sequence != a.Sequence || w.ParallelBatchSecondV2.HeadHash != a.HeadHash || w.ParallelBatchSecondV2.ExecutionDigest != a.ExecutionDigest ||
		w.ParallelBatchSecondV2.VerificationDigest != a.VerificationDigest || w.ParallelBatchSecondV2.ResearchProvenanceDigest != a.ResearchProvenanceDigest ||
		w.HostLaunch == nil || *w.HostLaunch != a.HostLaunch {
		return ErrTaskConflict
	}
	return nil
}

// ReviewGoalParallelBatchSecondGateV2 只审阅实际第二项人门，不作决定。
func (service Service) ReviewGoalParallelBatchSecondGateV2(ctx context.Context, input GoalParallelBatchScopeV1, id TaskID, raw []byte, batchDigest string) (GoalParallelBatchSecondGateReviewV2, error) {
	var empty GoalParallelBatchSecondGateReviewV2
	h, err := readGoalParallelBatchAnchorHandoffV1(raw)
	if err != nil || h.Review.Digest != batchDigest || h.Review.Plan.Items[1].TaskID != id {
		return empty, ErrTaskConflict
	}
	scopes, _, err := goalParallelBatchExecutionScopesV1(input, h.Review.Plan)
	if err != nil {
		return empty, err
	}
	view, err := service.GetTask(ctx, scopes[1], id)
	if err != nil {
		return empty, err
	}
	review, err := service.deriveGoalParallelBatchSecondGateReviewV2(ctx, input, view.Task, raw, batchDigest)
	if err != nil {
		return empty, err
	}
	if err := service.checkGoalParallelBatchSecondReviewStillCurrentV2(ctx, scopes[1], review.Anchor); err != nil {
		return empty, err
	}
	return review, nil
}

// readTaskParallelBatchSecondCompletionProofV2 只从实际第二项独立验收链恢复历史证据。
// 不要求未来当前工作区仍与两项的旧版本相同，也不以 Task 状态声明替代 Journal/Gate。
func readTaskParallelBatchSecondCompletionProofV2(ctx context.Context, stateDir, hash string, view TaskView) (taskParallelBatchSecondCompletionProofV2, error) {
	var empty taskParallelBatchSecondCompletionProofV2
	_, artifacts, read, err := taskParallelBatchSecondOwnedReadV2(ctx, stateDir, hash, view.Task)
	if err != nil {
		return empty, err
	}
	s := read.Snapshot
	if s == nil || s.HeadSeq != 17 || len(read.Events) != 17 || !s.Finished || s.FinishState != workflow.RunStateCompleted ||
		view.Workflow == nil || !view.Workflow.Finished || view.Workflow.FinishState != workflow.RunStateCompleted {
		return empty, ErrTaskUnverified
	}
	report, err := taskParallelBatchSecondAcceptedReportV2(ctx, stateDir, read, artifacts)
	if err != nil {
		return empty, err
	}
	anchor, err := goalParallelBatchSecondExecutionAnchorV2(view, read, artifacts, report)
	if err != nil {
		return empty, err
	}
	gateEvent, last := read.Events[15], read.Events[16]
	if gateEvent.SchemaVersion != workflow.TaskParallelBatchSecondEventSchemaV2 || gateEvent.Type != workflow.TaskParallelBatchSecondGateDecidedV2 ||
		gateEvent.Seq != 16 || gateEvent.WorkflowID != s.WorkflowID || !validIssueDigest("sha256:"+gateEvent.EventHash) ||
		last.SchemaVersion != workflow.TaskParallelBatchSecondEventSchemaV2 || last.Type != workflow.TaskParallelBatchSecondFinishedV2 ||
		last.Seq != 17 || last.EventHash != s.HeadHash || last.PrevHash != gateEvent.EventHash || last.WorkflowID != s.WorkflowID {
		return empty, ErrStateCorrupt
	}
	var gate workflow.TaskParallelBatchSecondGatePayloadV2
	var finish workflow.TaskParallelBatchSecondFinishedPayloadV2
	if json.Unmarshal(gateEvent.Payload, &gate) != nil || json.Unmarshal(last.Payload, &finish) != nil ||
		gate.StepID != "accept" || gate.Attempt != 1 || gate.Decision != workflow.GateApproved || gate.ExecutionDigest != anchor.ExecutionDigest ||
		gate.VerificationDigest != anchor.VerificationDigest || gate.ResearchProvenanceDigest != anchor.ResearchProvenanceDigest ||
		gate.WorkspaceObservation != anchor.WorkspaceObservation || !validIssueDigest(gate.ReviewDigest) ||
		finish.State != workflow.RunStateCompleted || finish.ExecutionDigest != anchor.ExecutionDigest {
		return empty, ErrTaskUnverified
	}
	prior, err := workflow.ProjectTaskParallelBatchSecondV2(read.Events[:15], artifacts.DefinitionJSON, artifacts.BatchPlanJSON, artifacts.SourceReceiptJSON, artifacts.MaterialJSON)
	if err != nil || prior == nil || prior.HeadSeq != 15 || prior.HeadHash != gateEvent.PrevHash || prior.Finished || !prior.HumanReview {
		return empty, errors.Join(ErrStateCorrupt, err)
	}
	gateDigest, err := prior.GateDigestV2(gate)
	if err != nil || gateDigest != gate.ReviewDigest {
		return empty, ErrStateCorrupt
	}
	accept := s.Nodes[5]
	if accept.ID != "accept" || accept.State != workflow.TaskParallelSucceededV2 || accept.GateDecision != workflow.GateApproved || accept.GateEvidenceDigest != anchor.VerificationDigest {
		return empty, ErrStateCorrupt
	}
	ref := anchor.ReviewOutputRef
	evidence := task.Evidence{WorkflowID: string(anchor.WorkflowID), RunID: anchor.ReviewRunID, Sequence: anchor.ReviewTerminalAnchor.Sequence,
		EventHash: anchor.ReviewTerminalAnchor.EventHash, AcceptanceDigest: report.Evaluation.AcceptanceDigest, EvidenceRef: &ref}
	return taskParallelBatchSecondCompletionProofV2{choice: GoalParallelBatchSecondTaskCompletionV2{Anchor: anchor, GateSequence: 16, GateEventHash: gateEvent.EventHash,
		GateReviewDigest: gate.ReviewDigest, Evidence: evidence, ReviewOnly: true}, report: report}, nil
}

func taskParallelBatchSecondCompletedEvidenceV2(ctx context.Context, stateDir, hash string, view TaskView) (*task.Evidence, error) {
	proof, err := readTaskParallelBatchSecondCompletionProofV2(ctx, stateDir, hash, view)
	if err != nil {
		return nil, err
	}
	return &proof.choice.Evidence, nil
}

func (service Service) deriveGoalParallelBatchSecondCompletionV2(ctx context.Context, input GoalParallelBatchScopeV1, view TaskView, raw []byte, batchDigest string) (taskParallelBatchSecondCompletionProofV2, error) {
	var empty taskParallelBatchSecondCompletionProofV2
	scope, hash, p, err := service.checkGoalParallelBatchSecondAttachedV2(ctx, input, view.Task, raw, batchDigest)
	if err != nil {
		return empty, err
	}
	proof, err := readTaskParallelBatchSecondCompletionProofV2(ctx, scope.StateDir, hash, view)
	if err != nil {
		return empty, err
	}
	a := proof.choice.Anchor
	if a.GoalTaskID != p.GoalTaskID || a.GoalRevision != p.GoalRevision || a.BatchPlanDomainDigest != batchDigest || a.TaskID != p.Items[1].TaskID {
		return empty, ErrTaskConflict
	}
	if err := checkGoalParallelBatchSecondCurrentAcceptanceV2(input, p, proof.report); err != nil {
		return empty, err
	}
	return proof, nil
}

// ReviewGoalParallelBatchSecondTaskCompletionV2 在独立人门结束后另行读取第二项完成选择，不完成 Task。
func (service Service) ReviewGoalParallelBatchSecondTaskCompletionV2(ctx context.Context, input GoalParallelBatchScopeV1, id TaskID, raw []byte, batchDigest string) (GoalParallelBatchSecondTaskCompletionV2, error) {
	var empty GoalParallelBatchSecondTaskCompletionV2
	h, err := readGoalParallelBatchAnchorHandoffV1(raw)
	if err != nil || h.Review.Digest != batchDigest || h.Review.Plan.Items[1].TaskID != id {
		return empty, ErrTaskConflict
	}
	scopes, _, err := goalParallelBatchExecutionScopesV1(input, h.Review.Plan)
	if err != nil {
		return empty, err
	}
	view, err := service.GetTask(ctx, scopes[1], id)
	if err != nil {
		return empty, err
	}
	proof, err := service.deriveGoalParallelBatchSecondCompletionV2(ctx, input, view, raw, batchDigest)
	if err != nil {
		return empty, err
	}
	if err := service.checkGoalParallelBatchSecondReviewStillCurrentV2(ctx, scopes[1], proof.choice.Anchor); err != nil {
		return empty, err
	}
	return proof.choice, nil
}

// CompleteGoalParallelBatchSecondTaskV2 只允许原实际 Gate/Finish 后独立选择及原 rev3→4 Task CAS。
// 不替人决定 Gate、不终结 Goal、不创建或推进其它任务。未确认提交不能重试。
func (service Service) CompleteGoalParallelBatchSecondTaskV2(ctx context.Context, input GoalParallelBatchScopeV1, raw []byte, choice GoalParallelBatchSecondTaskCompletionV2) (Task, error) {
	a := choice.Anchor
	if !choice.ReviewOnly || a.PlanMode != workflow.TaskParallelBatchSecondModeV2 || a.Ordinal != 2 || a.TaskRevision != 3 || a.Sequence != 17 ||
		choice.GateSequence != 16 || !validIssueDigest(a.BatchPlanDomainDigest) {
		return Task{}, ErrTaskConflict
	}
	h, err := readGoalParallelBatchAnchorHandoffV1(raw)
	if err != nil || h.Review.Digest != a.BatchPlanDomainDigest || h.Review.Plan.Items[1].TaskID != a.TaskID {
		return Task{}, ErrTaskConflict
	}
	scopes, hash, err := goalParallelBatchExecutionScopesV1(input, h.Review.Plan)
	if err != nil {
		return Task{}, err
	}
	scope := scopes[1]
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return Task{}, err
	}
	defer lease.Release()
	store, err := tasksqlite.Open(ctx, scope.databasePath(hash), false)
	if err != nil {
		return Task{}, err
	}
	defer store.Close()
	// 真实完整 B 投影仍未接线时在 CAS 前失败，不能凭纯声明完成。
	view, err := readTaskView(ctx, store, scope.StateDir, hash, a.TaskID)
	if err != nil {
		return Task{}, err
	}
	if view.Revision != a.TaskRevision || view.State != task.Active || view.Completion != nil {
		return Task{}, ErrTaskConflict
	}
	proof, err := service.deriveGoalParallelBatchSecondCompletionV2(ctx, input, view, raw, a.BatchPlanDomainDigest)
	if err != nil {
		return Task{}, err
	}
	if !reflect.DeepEqual(proof.choice, choice) {
		return Task{}, ErrTaskConflict
	}
	if err := view.requireSettledAssignments(); err != nil {
		return Task{}, err
	}
	view.Progress.Remaining = remainingAfterWorkflowAcceptance(view.Definition, view.Progress.Remaining, proof.report.Evaluation)
	if len(view.Progress.Remaining) != 0 {
		return Task{}, ErrTaskUnverified
	}
	// 零项在持久化 JSON 中省略，保持完整冷读结构一致。
	view.Progress.Remaining = nil
	if err := view.CompleteGoalParallelBatchSecondWorkflowV2(proof.choice.Evidence); err != nil {
		return Task{}, err
	}
	view.UpdatedAt = time.Now().UTC()
	if err := store.CommitGoalParallelBatchSecondCompletionV2(ctx, view.Task); err != nil {
		return Task{}, fmt.Errorf("second-task completion CAS not confirmed; inspect original task, do not retry: %w", err)
	}
	view.Revision++
	actual, err := readTaskView(ctx, store, scope.StateDir, hash, a.TaskID)
	if err != nil {
		return Task{}, fmt.Errorf("second-task completed readback not confirmed; do not retry: %w", err)
	}
	if !reflect.DeepEqual(actual.Task, view.Task) || actual.State != task.Completed || actual.Completion == nil || !actual.Completion.Equal(proof.choice.Evidence) ||
		actual.Workflow == nil || actual.Workflow.ParallelBatchSecondV2 == nil || actual.Workflow.WorkflowID != string(a.WorkflowID) ||
		actual.Workflow.Sequence != a.Sequence || actual.Workflow.ParallelBatchSecondV2.HeadHash != a.HeadHash ||
		actual.Workflow.ParallelBatchSecondV2.ExecutionDigest != a.ExecutionDigest || len(actual.Assignments) != 0 {
		return Task{}, fmt.Errorf("second-task completed cold readback not exact; do not retry: %w", ErrStateCorrupt)
	}
	return actual.Task, nil
}
