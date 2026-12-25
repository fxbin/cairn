// [INPUT]: 原新批第一项实际 schema3 挂接、独立报告、显式人门及真实终态。
// [OUTPUT]: 专属只读人门核对、独立 Task 完成 CAS 和首项已验收前缀事实。
// [POS]: 不批准人门、不创建或调度 Run、不准备第二项或捕获记忆；历史完成不等于目标达成。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"context"
	"encoding/json"
	"reflect"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/task"
	tasksqlite "github.com/fxbin/cairn/internal/capabilities/task/sqlite"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

// GoalParallelBatchExecutionProofAnchorV1 只返回实际专属链、原计划和独立 Review 的证据坐标。
type GoalParallelBatchExecutionProofAnchorV1 struct {
	TaskID                   TaskID                `json:"task_id"`
	TaskRevision             uint64                `json:"task_revision"`
	GoalTaskID               TaskID                `json:"goal_task_id"`
	GoalRevision             uint64                `json:"goal_revision"`
	PlanMode                 string                `json:"plan_mode"`
	BatchPlanRef             contract.Ref          `json:"batch_plan_ref"`
	BatchPlanDomainDigest    string                `json:"batch_plan_domain_digest"`
	Ordinal                  int                   `json:"ordinal"`
	TargetPinDigest          string                `json:"target_pin_digest"`
	ReviewedPlanDigest       string                `json:"reviewed_plan_digest"`
	Definition               WorkflowDefinitionRef `json:"definition"`
	ConfigFingerprint        string                `json:"config_fingerprint"`
	WorkflowID               workflow.ID           `json:"workflow_id"`
	CreatedEventHash         string                `json:"created_event_hash"`
	ExecutionDigest          string                `json:"execution_digest"`
	Sequence                 uint64                `json:"sequence"`
	HeadHash                 string                `json:"head_hash"`
	VerificationDigest       string                `json:"verification_digest"`
	ResearchProvenanceDigest string                `json:"research_provenance_digest"`
	WorkspaceObservation     string                `json:"workspace_observation"`
	ReviewRunID              domain.RunID          `json:"review_run_id"`
	ReviewCreationAnchor     workflow.RunAnchor    `json:"review_creation_anchor"`
	ReviewTerminalAnchor     workflow.RunAnchor    `json:"review_terminal_anchor"`
	ReviewOutputRef          contract.Ref          `json:"review_output_ref"`
}

// GoalParallelBatchGateReviewV1 尚无人工决定；明确人门动作应独立比较本次全部事实。
type GoalParallelBatchGateReviewV1 struct {
	Anchor     GoalParallelBatchExecutionProofAnchorV1 `json:"anchor"`
	ReviewOnly bool                                    `json:"review_only"`
}

type GoalParallelBatchTaskCompletionV1 struct {
	Anchor           GoalParallelBatchExecutionProofAnchorV1 `json:"anchor"`
	GateSequence     uint64                                  `json:"gate_sequence"`
	GateEventHash    string                                  `json:"gate_event_hash"`
	GateReviewDigest string                                  `json:"gate_review_digest"`
	Evidence         task.Evidence                           `json:"evidence"`
	ReviewOnly       bool                                    `json:"review_only"`
}

type taskParallelBatchCompletionProofV1 struct {
	choice GoalParallelBatchTaskCompletionV1
	report *WorkflowVerificationReport
}

// goalParallelBatchExecutionAnchorV1 校验真实新模式投影与已由专属 reader 重核过实际五个 Journal 的报告。
// 不将旧 V2 摘要域或展示字符串用作新批证据。
func goalParallelBatchExecutionAnchorV1(view TaskView, read workflowsqlite.TaskParallelBatchReadV1, report *WorkflowVerificationReport) (GoalParallelBatchExecutionProofAnchorV1, error) {
	var empty GoalParallelBatchExecutionProofAnchorV1
	s, w, b := read.Snapshot, view.Workflow, view.WorkflowBinding
	if s == nil || w == nil || b == nil || b.PlanMode != task.GoalParallelBatchBindingModeV1 || !b.Attached || b.GoalParallelBatch == nil || len(view.Assignments) != 0 ||
		w.PlanMode != workflow.TaskParallelBatchModeV1 || w.ParallelV2 != nil || w.ParallelBatchV1 == nil || w.WorkflowID != b.WorkflowID ||
		w.TaskID != string(view.ID) || w.WorkspaceHash != view.WorkspaceHash || w.ConfigFingerprint != b.ConfigFingerprint || w.PlanSHA256 != b.ReviewedPlanDigest ||
		w.TaskState != string(view.State) || w.Definition == nil || *w.Definition != taskWorkflowDefinitionRef(*b) || w.HostLaunch == nil || *w.HostLaunch != s.Created.HostLaunch ||
		w.Authorization != workflow.TaskWorkflowAuthorization || w.Sequence != s.HeadSeq || w.ParallelBatchV1.HeadHash != s.HeadHash ||
		w.Finished != s.Finished || w.FinishState != s.FinishState ||
		w.ParallelBatchV1.ExecutionDigest != s.Created.ExecutionDigest || !reflect.DeepEqual(w.ParallelBatchV1.Batch, s.Created.Batch) ||
		s.WorkflowID != workflow.ID(b.WorkflowID) || s.WorkspaceHash != view.WorkspaceHash || s.Created.TaskID != string(view.ID) ||
		s.Created.Batch.BatchPlanRef != b.GoalParallelBatch.BatchPlanRef || s.Created.Batch.BatchPlanDomainDigest != b.GoalSequenceDigest ||
		b.GoalSequenceDigest != b.PreparedGoalSequenceDigest || s.Created.Batch.Ordinal != 1 || s.Created.Batch.TargetPinDigest != b.GoalParallelBatch.TargetPinDigest ||
		s.Created.Batch.PredecessorSourceRef != nil || len(s.Nodes) != 6 || len(s.ReadyNodes) != 0 || len(w.ParallelBatchV1.ActiveNodes) != 0 || len(w.ParallelBatchV1.ReadyNodes) != 0 ||
		w.Paused || w.PendingApproval != nil || w.PendingReconcile != nil || len(w.RequiresReconcile) != 0 || len(read.Events) < 2 ||
		report == nil || w.Verification == nil || !reflect.DeepEqual(w.Verification, report) || report.Evaluation.Verdict != contract.VerdictPassed ||
		report.Evaluation.AcceptanceDigest != view.Definition.AcceptanceDigest || report.Evaluation.AcceptanceDigest != s.Created.AcceptanceDigest ||
		report.ResearchProvenance != nil || report.BatchResearchProvenance == nil ||
		!reflect.DeepEqual(report.BatchResearchProvenance.Batch, s.Created.Batch) || report.BatchResearchProvenance.ExecutionDigest != s.Created.ExecutionDigest {
		return empty, ErrTaskUnverified
	}
	first := read.Events[0]
	if first.Type != workflow.TaskParallelBatchCreatedV1 || first.SchemaVersion != workflow.TaskParallelBatchEventSchemaV1 || first.Seq != 1 || first.WorkflowID != s.WorkflowID || first.EventHash == "" {
		return empty, ErrStateCorrupt
	}
	n := s.Nodes[4]
	if n.ID != "review" || n.State != workflow.TaskParallelSucceededV2 || n.Claim == nil || n.CreationAnchor == nil || n.RunHead == nil || n.Output == nil ||
		n.Claim.RunID != report.ReviewRunID || n.RunHead.Sequence == 0 || n.RunHead.EventHash == "" || n.Output.MediaType != "application/json" || n.Output.Bytes <= 0 || !validIssueDigest(n.Output.SHA256) ||
		!validIssueDigest(n.VerificationDigest) || !validIssueDigest(n.ResearchProvenanceDigest) ||
		w.ParallelBatchV1.VerificationDigest != n.VerificationDigest || w.ParallelBatchV1.ResearchProvenanceDigest != n.ResearchProvenanceDigest || w.ParallelBatchV1.WorkspaceObservation != n.WorkspaceObservation {
		return empty, ErrStateCorrupt
	}
	verificationDigest, err := workflowVerificationDigest(report)
	if err != nil || verificationDigest != n.VerificationDigest {
		return empty, ErrStateCorrupt
	}
	researchDigest, err := taskParallelBatchResearchDigestV1(report)
	if err != nil || researchDigest != n.ResearchProvenanceDigest {
		return empty, ErrStateCorrupt
	}
	subject, ok := report.Scope.Object(workflowReviewCoverageID)
	if !ok || subject.Version == "" || subject.Version != n.WorkspaceObservation {
		return empty, ErrStateCorrupt
	}
	ref := *n.Output
	ref.TruncatedPreview = ""
	return GoalParallelBatchExecutionProofAnchorV1{TaskID: view.ID, TaskRevision: view.Revision, GoalTaskID: TaskID(s.Created.GoalID), GoalRevision: s.Created.GoalRevision,
		PlanMode: b.PlanMode, BatchPlanRef: s.Created.Batch.BatchPlanRef, BatchPlanDomainDigest: s.Created.Batch.BatchPlanDomainDigest, Ordinal: s.Created.Batch.Ordinal, TargetPinDigest: s.Created.Batch.TargetPinDigest,
		ReviewedPlanDigest: b.ReviewedPlanDigest, Definition: taskWorkflowDefinitionRef(*b), ConfigFingerprint: b.ConfigFingerprint, WorkflowID: s.WorkflowID, CreatedEventHash: first.EventHash, ExecutionDigest: s.Created.ExecutionDigest,
		Sequence: s.HeadSeq, HeadHash: s.HeadHash, VerificationDigest: n.VerificationDigest, ResearchProvenanceDigest: n.ResearchProvenanceDigest, WorkspaceObservation: subject.Version, ReviewRunID: n.Claim.RunID,
		ReviewCreationAnchor: *n.CreationAnchor, ReviewTerminalAnchor: *n.RunHead, ReviewOutputRef: ref}, nil
}

// deriveGoalParallelBatchGateReviewV1 由显式只读入口和 Factory 原锁内人门动作共同使用。
func (service Service) deriveGoalParallelBatchGateReviewV1(ctx context.Context, input GoalParallelBatchScopeV1, current TaskView, raw []byte, batchDigest string) (GoalParallelBatchGateReviewV1, error) {
	var empty GoalParallelBatchGateReviewV1
	scope, hash, p, err := service.checkGoalParallelBatchAttachedV1(ctx, input, current.Task, raw, batchDigest)
	if err != nil {
		return empty, err
	}
	_, _, _, read, err := taskParallelBatchOwnedReadV1(ctx, scope.StateDir, hash, current.Task)
	if err != nil {
		return empty, err
	}
	s := read.Snapshot
	if s == nil || !s.HumanReview || s.Finished || s.Created.GoalID != string(p.GoalTaskID) || s.Created.GoalRevision != p.GoalRevision {
		return empty, ErrTaskConflict
	}
	report, err := taskParallelBatchVerifiedReportV1(ctx, scope.StateDir, s)
	if err != nil {
		return empty, err
	}
	anchor, err := goalParallelBatchExecutionAnchorV1(current, read, report)
	if err != nil {
		return empty, err
	}
	if err := requireTaskParallelBatchMarkerV1(scope, s.Created.Batch.Target); err != nil {
		return empty, err
	}
	if err := requireCurrentWorkflowVerification(scope.Workspace, scope.Config, report); err != nil {
		return empty, err
	}
	return GoalParallelBatchGateReviewV1{Anchor: anchor, ReviewOnly: true}, nil
}

// ReviewGoalParallelBatchGateV1 读取原第一项独立人门事实，不作决定或持久化。
func (service Service) ReviewGoalParallelBatchGateV1(ctx context.Context, input GoalParallelBatchScopeV1, id TaskID, raw []byte, batchDigest string) (GoalParallelBatchGateReviewV1, error) {
	var empty GoalParallelBatchGateReviewV1
	h, err := readGoalParallelBatchAnchorHandoffV1(raw)
	if err != nil || h.Review.Digest != batchDigest || h.Review.Plan.Items[0].TaskID != id {
		return empty, ErrTaskConflict
	}
	scopes, _, err := goalParallelBatchExecutionScopesV1(input, h.Review.Plan)
	if err != nil {
		return empty, err
	}
	current, err := service.GetTask(ctx, scopes[0], id)
	if err != nil {
		return empty, err
	}
	review, err := service.deriveGoalParallelBatchGateReviewV1(ctx, input, current, raw, batchDigest)
	if err != nil {
		return empty, err
	}
	if err := service.checkGoalParallelBatchReviewStillCurrentV1(ctx, scopes[0], review.Anchor); err != nil {
		return empty, err
	}
	return review, nil
}

// 只读选择返回前重核原 Task 与链头；实际写入仍在原锁内重新推导。
func (service Service) checkGoalParallelBatchReviewStillCurrentV1(ctx context.Context, scope TaskScope, a GoalParallelBatchExecutionProofAnchorV1) error {
	latest, err := service.GetTask(ctx, scope, a.TaskID)
	if err != nil {
		return err
	}
	if latest.Revision != a.TaskRevision || latest.State != task.Active || latest.Workflow == nil || latest.Workflow.ParallelBatchV1 == nil ||
		latest.Workflow.WorkflowID != string(a.WorkflowID) || latest.Workflow.Sequence != a.Sequence || latest.Workflow.ParallelBatchV1.HeadHash != a.HeadHash ||
		latest.Workflow.ParallelBatchV1.ExecutionDigest != a.ExecutionDigest {
		return ErrTaskConflict
	}
	return nil
}

// readTaskParallelBatchCompletionProofV1 历史验收只核实际终态和人门，不要求之后工作区仍为过去的全文版本。
func readTaskParallelBatchCompletionProofV1(ctx context.Context, stateDir, hash string, view TaskView) (taskParallelBatchCompletionProofV1, error) {
	var empty taskParallelBatchCompletionProofV1
	_, _, _, read, err := taskParallelBatchOwnedReadV1(ctx, stateDir, hash, view.Task)
	if err != nil {
		return empty, err
	}
	s := read.Snapshot
	if s == nil || !s.Finished || s.FinishState != workflow.RunStateCompleted || view.Workflow == nil || !view.Workflow.Finished || view.Workflow.FinishState != workflow.RunStateCompleted || len(read.Events) < 2 {
		return empty, ErrTaskUnverified
	}
	report, err := taskParallelBatchAcceptedReportV1(ctx, stateDir, s)
	if err != nil {
		return empty, err
	}
	anchor, err := goalParallelBatchExecutionAnchorV1(view, read, report)
	if err != nil {
		return empty, err
	}
	last, gateEvent := read.Events[len(read.Events)-1], read.Events[len(read.Events)-2]
	if last.Type != workflow.TaskParallelBatchFinishedV1 || last.Seq != s.HeadSeq || last.EventHash != s.HeadHash ||
		gateEvent.Type != workflow.TaskParallelBatchGateDecidedV1 || gateEvent.Seq+1 != last.Seq || gateEvent.WorkflowID != s.WorkflowID {
		return empty, ErrStateCorrupt
	}
	var gate workflow.TaskParallelBatchGatePayloadV1
	if json.Unmarshal(gateEvent.Payload, &gate) != nil || gate.Decision != workflow.GateApproved || gate.ExecutionDigest != anchor.ExecutionDigest ||
		gate.VerificationDigest != anchor.VerificationDigest || gate.ResearchProvenanceDigest != anchor.ResearchProvenanceDigest || gate.WorkspaceObservation != anchor.WorkspaceObservation ||
		!validIssueDigest(gate.ReviewDigest) {
		return empty, ErrTaskUnverified
	}
	accept := s.Nodes[5]
	if accept.ID != "accept" || accept.State != workflow.TaskParallelSucceededV2 || accept.GateDecision != workflow.GateApproved || accept.GateEvidenceDigest != anchor.VerificationDigest {
		return empty, ErrStateCorrupt
	}
	ref := anchor.ReviewOutputRef
	evidence := task.Evidence{WorkflowID: string(anchor.WorkflowID), RunID: anchor.ReviewRunID, Sequence: anchor.ReviewTerminalAnchor.Sequence, EventHash: anchor.ReviewTerminalAnchor.EventHash, AcceptanceDigest: report.Evaluation.AcceptanceDigest, EvidenceRef: &ref}
	return taskParallelBatchCompletionProofV1{choice: GoalParallelBatchTaskCompletionV1{Anchor: anchor, GateSequence: gateEvent.Seq, GateEventHash: gateEvent.EventHash, GateReviewDigest: gate.ReviewDigest, Evidence: evidence, ReviewOnly: true}, report: report}, nil
}

func taskParallelBatchCompletedEvidenceV1(ctx context.Context, stateDir, hash string, view TaskView) (*task.Evidence, error) {
	proof, err := readTaskParallelBatchCompletionProofV1(ctx, stateDir, hash, view)
	if err != nil {
		return nil, err
	}
	return &proof.choice.Evidence, nil
}

func (service Service) deriveGoalParallelBatchCompletionV1(ctx context.Context, input GoalParallelBatchScopeV1, view TaskView, raw []byte, batchDigest string) (taskParallelBatchCompletionProofV1, error) {
	var empty taskParallelBatchCompletionProofV1
	scope, hash, p, err := service.checkGoalParallelBatchAttachedV1(ctx, input, view.Task, raw, batchDigest)
	if err != nil {
		return empty, err
	}
	proof, err := readTaskParallelBatchCompletionProofV1(ctx, scope.StateDir, hash, view)
	if err != nil {
		return empty, err
	}
	a := proof.choice.Anchor
	if a.GoalTaskID != p.GoalTaskID || a.GoalRevision != p.GoalRevision || a.BatchPlanDomainDigest != batchDigest || a.TaskID != p.Items[0].TaskID {
		return empty, ErrTaskConflict
	}
	if err := requireTaskParallelBatchMarkerV1(scope, workflow.TaskParallelBatchTargetPinV1(p.Items[0].Target)); err != nil {
		return empty, err
	}
	if err := requireCurrentWorkflowVerification(scope.Workspace, scope.Config, proof.report); err != nil {
		return empty, err
	}
	return proof, nil
}

// ReviewGoalParallelBatchTaskCompletionV1 原人门结束后另行读取实际第一项验收选择，不完成 Task。
func (service Service) ReviewGoalParallelBatchTaskCompletionV1(ctx context.Context, input GoalParallelBatchScopeV1, id TaskID, raw []byte, batchDigest string) (GoalParallelBatchTaskCompletionV1, error) {
	var empty GoalParallelBatchTaskCompletionV1
	h, err := readGoalParallelBatchAnchorHandoffV1(raw)
	if err != nil || h.Review.Digest != batchDigest || h.Review.Plan.Items[0].TaskID != id {
		return empty, ErrTaskConflict
	}
	scopes, _, err := goalParallelBatchExecutionScopesV1(input, h.Review.Plan)
	if err != nil {
		return empty, err
	}
	view, err := service.GetTask(ctx, scopes[0], id)
	if err != nil {
		return empty, err
	}
	proof, err := service.deriveGoalParallelBatchCompletionV1(ctx, input, view, raw, batchDigest)
	if err != nil {
		return empty, err
	}
	if err := service.checkGoalParallelBatchReviewStillCurrentV1(ctx, scopes[0], proof.choice.Anchor); err != nil {
		return empty, err
	}
	return proof.choice, nil
}

// CompleteGoalParallelBatchTaskV1 只显式提交当前真实 Gate 后独立核验选择，通过原 Task CAS 保存完成。
func (service Service) CompleteGoalParallelBatchTaskV1(ctx context.Context, input GoalParallelBatchScopeV1, raw []byte, choice GoalParallelBatchTaskCompletionV1) (Task, error) {
	a := choice.Anchor
	if !choice.ReviewOnly || a.PlanMode != workflow.TaskParallelBatchModeV1 || a.Ordinal != 1 || a.TaskRevision == 0 || !validIssueDigest(a.BatchPlanDomainDigest) {
		return Task{}, ErrTaskConflict
	}
	h, err := readGoalParallelBatchAnchorHandoffV1(raw)
	if err != nil || h.Review.Digest != a.BatchPlanDomainDigest || h.Review.Plan.Items[0].TaskID != a.TaskID {
		return Task{}, ErrTaskConflict
	}
	scopes, hash, err := goalParallelBatchExecutionScopesV1(input, h.Review.Plan)
	if err != nil {
		return Task{}, err
	}
	scope := scopes[0]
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
	view, err := readTaskView(ctx, store, scope.StateDir, hash, a.TaskID)
	if err != nil {
		return Task{}, err
	}
	if view.Revision != a.TaskRevision {
		return Task{}, ErrTaskConflict
	}
	proof, err := service.deriveGoalParallelBatchCompletionV1(ctx, input, view, raw, a.BatchPlanDomainDigest)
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
	if err := view.Transition(task.Completed, &proof.choice.Evidence); err != nil {
		return Task{}, err
	}
	view.UpdatedAt = time.Now().UTC()
	if err := store.CommitGoalParallelBatchCompletionV1(ctx, view.Task); err != nil {
		return Task{}, err
	}
	view.Revision++
	actual, err := readTaskView(ctx, store, scope.StateDir, hash, a.TaskID)
	if err != nil {
		return Task{}, err
	}
	if actual.Revision != view.Revision || actual.State != task.Completed || actual.Completion == nil || !actual.Completion.Equal(proof.choice.Evidence) || !reflect.DeepEqual(actual.WorkflowBinding, view.WorkflowBinding) {
		return Task{}, ErrStateCorrupt
	}
	return actual.Task, nil
}

// ReadGoalParallelBatchProgressV1 只按实际 Task 完成冷证据读取首项前缀；第二项来源与准备仍未接线。
func (service Service) ReadGoalParallelBatchProgressV1(ctx context.Context, input GoalParallelBatchScopeV1, raw []byte) (GoalProgressView, error) {
	h, err := readGoalParallelBatchAnchorHandoffV1(raw)
	if err != nil {
		return GoalProgressView{}, err
	}
	p := h.Review.Plan
	scopes, hash, err := goalParallelBatchExecutionScopesV1(input, p)
	if err != nil {
		return GoalProgressView{}, err
	}
	if err := service.checkGoalParallelBatchRemainingMetadataV1(ctx, scopes, p); err != nil {
		return GoalProgressView{}, err
	}
	current, err := service.GetTask(ctx, scopes[0], p.Items[0].TaskID)
	if err != nil {
		return GoalProgressView{}, err
	}
	if current.WorkflowBinding == nil {
		return GoalProgressView{}, ErrTaskConflict
	}
	frozen, err := readGoalParallelBatchPreparedPlanV1(scopes[0].StateDir, hash, current.Task)
	if err != nil || !reflect.DeepEqual(frozen, p) {
		return GoalProgressView{}, ErrTaskConflict
	}
	preview := goalParallelBatchCheckpointV1(h.Review)
	preview.Status = goalNextBlocked
	items := []GoalProgressItem{{Position: 1, TaskID: p.Items[0].TaskID, CriterionID: p.Items[0].CriterionID, Status: goalNextBlocked, Blocker: &GoalProgressBlocker{Reason: "batch_first_requires_explicit_acceptance", TaskState: current.State, WorkflowID: current.WorkflowBinding.WorkflowID}}, {Position: 2, TaskID: p.Items[1].TaskID, CriterionID: p.Items[1].CriterionID, Status: "not_evaluated"}}
	if current.State == task.Completed {
		proof, err := readTaskParallelBatchCompletionProofV1(ctx, scopes[0].StateDir, hash, current)
		if err != nil || current.Completion == nil || !current.Completion.Equal(proof.choice.Evidence) ||
			proof.choice.Anchor.GoalTaskID != p.GoalTaskID || proof.choice.Anchor.GoalRevision != p.GoalRevision || proof.choice.Anchor.BatchPlanDomainDigest != h.Review.Digest {
			return GoalProgressView{}, ErrStateCorrupt
		}
		preview.AcceptedPrefix = 1
		preview.TaskID = p.Items[1].TaskID
		preview.CriterionID = p.Items[1].CriterionID
		items[0].Status = "accepted"
		items[0].Blocker = nil
		items[1].Status = goalNextBlocked
		items[1].Blocker = &GoalProgressBlocker{Reason: "batch_second_requires_explicit_source_review", TaskState: task.Active}
	}
	return GoalProgressView{Preview: preview, Items: items}, nil
}
