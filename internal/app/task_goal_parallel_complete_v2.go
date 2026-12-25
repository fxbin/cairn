// [INPUT]: 原显式 V2 目标交接、真实已完成并获人工门批准的专属事件链及独立审查报告。
// [OUTPUT]: 只读确切验收选择；明确确认后通过原 Task CAS 保存验收证据，供原目标前缀重验。
// [POS]: 只消费既有实际 Run、不可变制品和人工门；不创建或批准运行，不代表父目标达成，不捕获记忆或派发下一项。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

// GoalParallelTaskCompletionV2 是操作者实际看到的同一 Task、目标与人工门选择；
// ReviewOnly 不授予许可，写入方必须明确提交并在原锁内重新推导全部字段。
type GoalParallelTaskCompletionV2 struct {
	TaskID                   TaskID       `json:"task_id"`
	TaskRevision             uint64       `json:"task_revision"`
	GoalTaskID               TaskID       `json:"goal_task_id"`
	GoalRevision             uint64       `json:"goal_revision"`
	GoalSequenceDigest       string       `json:"goal_sequence_digest"`
	PlanMode                 string       `json:"plan_mode"`
	ReviewedPlanDigest       string       `json:"reviewed_plan_digest"`
	DefinitionRevision       uint64       `json:"definition_revision"`
	DefinitionSHA256         string       `json:"definition_sha256"`
	ConfigFingerprint        string       `json:"config_fingerprint"`
	WorkflowID               workflow.ID  `json:"workflow_id"`
	WorkflowSequence         uint64       `json:"workflow_sequence"`
	WorkflowHeadHash         string       `json:"workflow_head_hash"`
	GateSequence             uint64       `json:"gate_sequence"`
	GateEventHash            string       `json:"gate_event_hash"`
	GateReviewDigest         string       `json:"gate_review_digest"`
	VerificationDigest       string       `json:"verification_digest"`
	ResearchProvenanceDigest string       `json:"research_provenance_digest"`
	WorkspaceObservation     string       `json:"workspace_observation"`
	ReviewRunID              domain.RunID `json:"review_run_id"`
	ReviewTerminalSequence   uint64       `json:"review_terminal_sequence"`
	ReviewTerminalEventHash  string       `json:"review_terminal_event_hash"`
	AcceptanceDigest         string       `json:"acceptance_digest"`
	EvidenceSHA256           string       `json:"evidence_sha256"`
	ReviewOnly               bool         `json:"review_only"`
}

type taskParallelCompletionProofV2 struct {
	created            workflow.TaskParallelCreatedPayloadV2
	evidence           *task.Evidence
	report             *WorkflowVerificationReport
	headSeq            uint64
	headHash           string
	gateSeq            uint64
	gateEventHash      string
	gateReviewDigest   string
	verificationDigest string
	researchDigest     string
	observation        string
}

// readTaskParallelCompletionProofV2 从原实际 Task 所有权和专属持久链冷重建完整报告与证据。
// 旧版完成证据使用原线性读取；V2 永不以展示的步骤终态或人工决定字符串代替真实链。
func readTaskParallelCompletionProofV2(ctx context.Context, stateDir, hash string, view TaskView) (taskParallelCompletionProofV2, error) {
	var empty taskParallelCompletionProofV2
	b, w := view.WorkflowBinding, view.Workflow
	if b == nil || b.PlanMode != workflow.TaskParallelPlanMode || !b.Attached || b.GoalSequenceDigest == "" || b.GoalSequenceDigest != b.PreparedGoalSequenceDigest ||
		view.WorkspaceHash != hash || len(view.Assignments) != 0 || w == nil || w.PlanMode != workflow.TaskParallelPlanMode || w.ParallelV2 == nil ||
		w.TaskID != string(view.ID) || w.WorkflowID != b.WorkflowID || w.WorkspaceHash != hash || w.ConfigFingerprint != b.ConfigFingerprint || w.PlanSHA256 != b.ReviewedPlanDigest || w.TaskState != string(view.State) || w.Paused ||
		w.Definition == nil || *w.Definition != taskWorkflowDefinitionRef(*b) || !w.Finished || w.FinishState != workflow.RunStateCompleted ||
		w.PendingApproval != nil || w.PendingReconcile != nil || len(w.RequiresReconcile) != 0 {
		return empty, ErrTaskUnverified
	}
	_, _, read, err := taskParallelOwnedReadV2(ctx, stateDir, hash, view.Task)
	if err != nil {
		return empty, err
	}
	s := read.Snapshot
	if s == nil || !s.Finished || s.FinishState != workflow.RunStateCompleted || s.WorkflowID != workflow.ID(b.WorkflowID) ||
		s.HeadSeq != w.Sequence || s.HeadHash != w.ParallelV2.HeadHash || w.HostLaunch == nil || *w.HostLaunch != s.Created.HostLaunch ||
		w.Authorization != workflow.TaskWorkflowAuthorization || len(s.ReadyNodes) != 0 || len(w.ParallelV2.ActiveNodes) != 0 || len(w.ParallelV2.ReadyNodes) != 0 ||
		len(read.Events) < 2 {
		return empty, ErrStateCorrupt
	}
	last := read.Events[len(read.Events)-1]
	gateEvent := read.Events[len(read.Events)-2]
	if last.Type != workflow.TaskParallelFinishedV2 || last.Seq != s.HeadSeq || last.EventHash != s.HeadHash ||
		gateEvent.Type != workflow.TaskParallelGateDecidedV2 || gateEvent.Seq+1 != last.Seq || gateEvent.WorkflowID != s.WorkflowID {
		return empty, ErrStateCorrupt
	}
	// 该 Event 已由完整专属事件链规范解码和重新计算 gate review digest；这里只提取确切选择坐标。
	var gate workflow.TaskParallelGatePayloadV2
	if err := json.Unmarshal(gateEvent.Payload, &gate); err != nil || gate.Decision != workflow.GateApproved || gate.StepID != "accept" || gate.Attempt != 1 {
		return empty, ErrTaskUnverified
	}
	report, err := taskParallelAcceptedReportV2(ctx, stateDir, s)
	if err != nil {
		return empty, err
	}
	if report.Evaluation.Verdict != contract.VerdictPassed || report.Evaluation.AcceptanceDigest != view.Definition.AcceptanceDigest ||
		report.Evaluation.AcceptanceDigest != s.Created.AcceptanceDigest || report.ResearchProvenance == nil || report.ReviewRunID == "" {
		return empty, ErrTaskUnverified
	}
	verificationDigest, err := workflowVerificationDigest(report)
	if err != nil {
		return empty, err
	}
	researchDigest, err := taskParallelResearchDigestV2(report)
	if err != nil {
		return empty, err
	}
	subject, ok := report.Scope.Object(workflowReviewCoverageID)
	if !ok || subject.Version == "" || gate.WorkspaceObservation != subject.Version || gate.VerificationDigest != verificationDigest ||
		gate.ResearchProvenanceDigest != researchDigest || !validIssueDigest(gate.ReviewDigest) || w.Verification == nil {
		return empty, ErrStateCorrupt
	}
	projectedDigest, err := workflowVerificationDigest(w.Verification)
	if err != nil || projectedDigest != verificationDigest {
		return empty, ErrStateCorrupt
	}
	// M4 已对同一 typed snapshot 的实际 Review Run、终态及报告制品执行完整冷核，
	// 此处从已核验原节点提取证据坐标，避免重新读取同一 Journal。
	if len(s.Nodes) != 6 {
		return empty, ErrStateCorrupt
	}
	review := s.Nodes[4]
	if review.ID != "review" || review.State != workflow.TaskParallelSucceededV2 || review.Claim == nil || review.RunHead == nil || review.CreationAnchor == nil || review.Output == nil ||
		review.Claim.RunID != report.ReviewRunID || review.RunHead.Sequence == 0 || review.RunHead.EventHash == "" ||
		review.WorkspaceObservation != subject.Version || review.VerificationDigest != verificationDigest || review.ResearchProvenanceDigest != researchDigest ||
		review.Output.MediaType != "application/json" || review.Output.Bytes <= 0 || !validIssueDigest(review.Output.SHA256) {
		return empty, ErrStateCorrupt
	}
	ref := *review.Output
	ref.TruncatedPreview = ""
	evidence := &task.Evidence{WorkflowID: b.WorkflowID, RunID: report.ReviewRunID, Sequence: review.RunHead.Sequence, EventHash: review.RunHead.EventHash, AcceptanceDigest: report.Evaluation.AcceptanceDigest, EvidenceRef: &ref}
	return taskParallelCompletionProofV2{created: s.Created, evidence: evidence, report: report, headSeq: s.HeadSeq, headHash: s.HeadHash, gateSeq: gateEvent.Seq, gateEventHash: gateEvent.EventHash, gateReviewDigest: gate.ReviewDigest, verificationDigest: verificationDigest, researchDigest: researchDigest, observation: subject.Version}, nil
}

// taskParallelCompletedEvidenceV2 供已完成 Task 的冷读取使用，不从工作区当前文本推断历史验收。
func taskParallelCompletedEvidenceV2(ctx context.Context, stateDir, hash string, view TaskView) (*task.Evidence, error) {
	proof, err := readTaskParallelCompletionProofV2(ctx, stateDir, hash, view)
	if err != nil {
		return nil, err
	}
	return proof.evidence, nil
}

// deriveGoalTaskParallelCompletionV2 核对原目标当前项、完整有序清单、准备/挂接锚点及真实最终证据。
// 写调用在原工作区 Task CAS 锁内复用；只读审阅只是采样，不能代替最终重验。
func (service Service) deriveGoalTaskParallelCompletionV2(ctx context.Context, scope TaskScope, hash string, view TaskView, handoff []byte, sequenceDigest string) (GoalParallelTaskCompletionV2, *task.Evidence, *WorkflowVerificationReport, error) {
	var empty GoalParallelTaskCompletionV2
	if view.State != task.Active || view.Completion != nil || view.Definition.IssueSource != nil || len(view.Assignments) != 0 || !validIssueDigest(sequenceDigest) {
		return empty, nil, nil, ErrTaskConflict
	}
	b := view.WorkflowBinding
	if b == nil || b.PlanMode != workflow.TaskParallelPlanMode || !b.Attached || b.PreparedGoalSequenceDigest != sequenceDigest || b.GoalSequenceDigest != sequenceDigest || b.ConfigFingerprint != scope.Config.Fingerprint() {
		return empty, nil, nil, ErrTaskConflict
	}
	scan, err := service.scanGoalParallelHandoffV2(ctx, scope, handoff)
	if err != nil {
		return empty, nil, nil, err
	}
	next := scan.preview
	if next.SequenceVersion != goalParallelVersionV2 || next.Status != goalNextBlocked || next.TaskID != view.ID || next.SequenceDigest != sequenceDigest ||
		next.AcceptedPrefix < 0 || next.AcceptedPrefix >= len(scan.candidates) {
		return empty, nil, nil, ErrTaskConflict
	}
	plan := scan.candidates[next.AcceptedPrefix].Plan
	if plan.TaskRevision != b.AuthorizedRevision || plan.DefinitionRevision != b.DefinitionRevision || plan.Digest != b.ReviewedPlanDigest {
		return empty, nil, nil, ErrTaskConflict
	}
	// 同一次专属事件链冷读复核最初绑定的 Goal 和完整人门/Review 证据。
	proof, err := readTaskParallelCompletionProofV2(ctx, scope.StateDir, hash, view)
	if err != nil {
		return empty, nil, nil, err
	}
	if proof.created.GoalID != string(next.GoalTaskID) || proof.created.GoalRevision != next.GoalRevision || proof.created.GoalSequenceDigest != next.SequenceDigest || proof.created.TaskID != string(next.TaskID) {
		return empty, nil, nil, fmt.Errorf("%w: task parallel V2 creation belongs to a different goal", ErrTaskConflict)
	}
	if err := requireCurrentWorkflowVerification(scope.Workspace, scope.Config, proof.report); err != nil {
		return empty, nil, nil, err
	}
	choice := GoalParallelTaskCompletionV2{
		TaskID: view.ID, TaskRevision: view.Revision, GoalTaskID: next.GoalTaskID, GoalRevision: next.GoalRevision, GoalSequenceDigest: sequenceDigest,
		PlanMode: b.PlanMode, ReviewedPlanDigest: b.ReviewedPlanDigest, DefinitionRevision: b.DefinitionRevision, DefinitionSHA256: b.DefinitionArtifact.SHA256, ConfigFingerprint: b.ConfigFingerprint,
		WorkflowID: workflow.ID(b.WorkflowID), WorkflowSequence: proof.headSeq, WorkflowHeadHash: proof.headHash, GateSequence: proof.gateSeq, GateEventHash: proof.gateEventHash, GateReviewDigest: proof.gateReviewDigest,
		VerificationDigest: proof.verificationDigest, ResearchProvenanceDigest: proof.researchDigest, WorkspaceObservation: proof.observation, ReviewRunID: proof.evidence.RunID,
		ReviewTerminalSequence: proof.evidence.Sequence, ReviewTerminalEventHash: proof.evidence.EventHash, AcceptanceDigest: proof.evidence.AcceptanceDigest, EvidenceSHA256: proof.evidence.EvidenceRef.SHA256, ReviewOnly: true,
	}
	return choice, proof.evidence, proof.report, nil
}

// ReviewGoalTaskParallelCompletionV2 返回只读的完整验收选择；不完成任务或改变人门状态。
func (service Service) ReviewGoalTaskParallelCompletionV2(ctx context.Context, scope TaskScope, id TaskID, handoff []byte, sequenceDigest string) (GoalParallelTaskCompletionV2, error) {
	scope, hash, err := taskParallelExecutionScopeV2(scope)
	if err != nil {
		return GoalParallelTaskCompletionV2{}, err
	}
	view, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return GoalParallelTaskCompletionV2{}, err
	}
	choice, _, _, err := service.deriveGoalTaskParallelCompletionV2(ctx, scope, hash, view, handoff, sequenceDigest)
	if err != nil {
		return GoalParallelTaskCompletionV2{}, err
	}
	latest, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return GoalParallelTaskCompletionV2{}, err
	}
	if latest.Revision != choice.TaskRevision || latest.State != task.Active || latest.Workflow == nil || latest.Workflow.ParallelV2 == nil ||
		latest.Workflow.Sequence != choice.WorkflowSequence || latest.Workflow.ParallelV2.HeadHash != choice.WorkflowHeadHash {
		return GoalParallelTaskCompletionV2{}, ErrTaskConflict
	}
	return choice, nil
}

// CompleteGoalTaskParallelV2 只在单独显式确认精确审阅选择后，通过原 Task CAS 记录真实 V2 完成证据。
// 不写工作流事件、不审批、不执行或接受父目标；下次进度读取才依据新 Task 事实计算前缀。
func (service Service) CompleteGoalTaskParallelV2(ctx context.Context, scope TaskScope, handoff []byte, choice GoalParallelTaskCompletionV2) (Task, error) {
	if !choice.ReviewOnly || !taskPlannerTextAllowed(string(choice.TaskID)) || choice.TaskRevision == 0 || choice.PlanMode != workflow.TaskParallelPlanMode || !validIssueDigest(choice.GoalSequenceDigest) {
		return Task{}, ErrTaskConflict
	}
	scope, hash, err := taskParallelExecutionScopeV2(scope)
	if err != nil {
		return Task{}, err
	}
	return service.changeTask(ctx, scope, choice.TaskID, choice.TaskRevision, func(view *TaskView) error {
		actual, evidence, report, err := service.deriveGoalTaskParallelCompletionV2(ctx, scope, hash, *view, handoff, choice.GoalSequenceDigest)
		if err != nil {
			return err
		}
		if actual != choice {
			return fmt.Errorf("%w: task parallel V2 completion review changed", ErrTaskConflict)
		}
		if err := view.requireSettledAssignments(); err != nil {
			return err
		}
		// derive 已在同一工作区锁内核对当前工作区版本。保留原进度清理和生命周期条件。
		view.Progress.Remaining = remainingAfterWorkflowAcceptance(view.Definition, view.Progress.Remaining, report.Evaluation)
		return view.Transition(task.Completed, evidence)
	})
}
