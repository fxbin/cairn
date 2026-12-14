// [INPUT]: 依赖同工作区任务、冻结定义、工作流尝试、原始检查证据和本地 Git 观察。
// [OUTPUT]: 暴露人工门前的只读候选核对，绑定精确工作流序号及提交。
// [POS]: 不创建验收、授权或新制品，也不替调用者制作候选。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件将已审一次性任务的独立核验与本地交付材料对齐。
// Author: fxbin
package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

// TaskDeliveryCheck 绑定本地候选与原有验证证据；不承诺验证时的 HEAD、仓库历史或跨平台权限。
type TaskDeliveryCheck struct {
	tools.LocalGitDelivery
	TaskID                TaskID       `json:"task_id"`
	TaskRevision          uint64       `json:"task_revision"`
	WorkflowID            string       `json:"workflow_id"`
	Sequence              uint64       `json:"sequence"`
	Phase                 string       `json:"phase"`
	WorkspaceHash         string       `json:"workspace_hash"`
	ConfigFingerprint     string       `json:"config_fingerprint"`
	RecurringSeriesID     string       `json:"recurring_series_id,omitempty"`
	RecurringSlotIndex    int          `json:"recurring_slot_index,omitempty"`
	ReviewedPlanDigest    string       `json:"reviewed_plan_digest"`
	DefinitionSHA256      string       `json:"definition_sha256"`
	WorkerRunID           domain.RunID `json:"worker_run_id"`
	ProgramRunID          domain.RunID `json:"program_run_id"`
	ReviewRunID           domain.RunID `json:"review_run_id"`
	ProgramEvidenceSHA256 string       `json:"program_evidence_sha256"`
	ReviewEvidenceSHA256  string       `json:"review_evidence_sha256"`
	VerificationDigest    string       `json:"verification_digest"`
}

// CheckTaskDelivery 前后重读任务与候选，任一观察不同即拒绝；这是本地采样而非排他锁或签发。
func (service Service) CheckTaskDelivery(ctx context.Context, scope TaskScope, id TaskID, head string, sequence uint64) (TaskDeliveryCheck, error) {
	var first, empty TaskDeliveryCheck
	scope, hash, err := scope.resolve()
	if err != nil {
		return empty, err
	}
	ws, _, err := workspaceFor(scope.Workspace, scope.Config)
	if err != nil {
		return empty, err
	}
	ws = ws.ObservationView(scope.Config.Verification.VolatilePaths)
	for pass := 0; pass < 2; pass++ {
		view, err := service.GetTask(ctx, scope, id)
		if err != nil {
			return empty, err
		}
		check, err := deliveryEvidence(ctx, scope, hash, view, sequence)
		if err != nil {
			return empty, err
		}
		candidate, err := ws.CheckGitDelivery(ctx, head)
		if err != nil {
			return empty, err
		}
		if candidate.Observation != check.Observation {
			return empty, fmt.Errorf("%w: Git candidate differs from reviewed workspace", ErrVerifierTarget)
		}
		check.LocalGitDelivery = candidate
		if pass > 0 && check != first {
			return empty, fmt.Errorf("%w: delivery changed during observation", ErrTaskConflict)
		}
		first = check
	}
	return first, nil
}

// deliveryEvidence 只接受当前人工门之前的已审计划，不从最近的历史报告或手工 Run 推断。
func deliveryEvidence(ctx context.Context, scope TaskScope, hash string, view TaskView, sequence uint64) (TaskDeliveryCheck, error) {
	var empty TaskDeliveryCheck
	b, w := view.WorkflowBinding, view.Workflow
	if view.WorkspaceHash != hash || view.State != task.Active || view.Completion != nil || len(view.Assignments) != 0 ||
		b == nil || !b.Attached || b.ReviewedPlanDigest == "" || b.ReworkAttempts != 0 || workflow.IsScheduleDispatchWorkflowID(workflow.ID(b.WorkflowID)) ||
		w == nil || w.TaskID != string(view.ID) || w.WorkspaceHash != hash || w.WorkflowID != b.WorkflowID || w.Definition == nil || *w.Definition != taskWorkflowDefinitionRef(*b) ||
		w.ConfigFingerprint != scope.Config.Fingerprint() || w.ConfigFingerprint != b.ConfigFingerprint {
		return empty, fmt.Errorf("%w: expected an attached reviewed task in this workspace and configuration", ErrTaskConflict)
	}
	if sequence == 0 || w.Sequence != sequence || w.Phase != "waiting_human" || w.Paused || w.Finished || w.PendingApproval != nil || w.PendingReconcile != nil || len(w.RequiresReconcile) != 0 ||
		len(w.Steps) != 4 || w.ResumeIndex != 3 || w.Steps[3].ID != "accept" || w.Steps[3].State != "pending" || len(w.Steps[3].Attempts) != 0 {
		return empty, fmt.Errorf("%w: expected exact workflow sequence at human acceptance", ErrTaskConflict)
	}
	definition, err := readWorkflowDefinitionArtifact(scope.StateDir, hash, *w.Definition)
	if err != nil {
		return empty, err
	}
	if err := validateDeliveryPlan(view.Task, &definition); err != nil {
		return empty, err
	}
	report := w.Verification
	if report == nil || report.Evaluation.Verdict != contract.VerdictPassed || len(report.Coverage.Entries) != 2 {
		return empty, ErrTaskUnverified
	}
	review, ok := report.Scope.Object(workflowReviewCoverageID)
	if !ok || review.Version == "" {
		return empty, ErrTaskUnverified
	}
	input := workflowVerificationInputs{Acceptance: *definition.Verification, WorkerRunID: report.WorkerRunID, ProgramRunID: report.ProgramRunID, ReviewRunID: report.ReviewRunID, WorkspaceVersion: review.Version}
	for _, e := range report.Coverage.Entries {
		if e.Status != contract.CoverageCompleted || e.EvidenceRef == nil || e.EvidenceRef.SHA256 == "" || e.EvidenceRef.Bytes <= 0 || e.SubjectVersion != review.Version {
			return empty, ErrTaskUnverified
		}
		if e.ObjectID == workflowReviewCoverageID {
			input.ReviewRef = e.EvidenceRef
		}
	}
	if input.ReviewRef == nil {
		return empty, ErrTaskUnverified
	}
	execution := workflowExecution{stateDir: scope.StateDir, workspaceHash: hash, definition: &definition}
	digest, err := execution.recheckDeliveryRuns(ctx, w, input)
	if err != nil {
		return empty, err
	}
	check := TaskDeliveryCheck{TaskID: view.ID, TaskRevision: view.Revision, WorkflowID: w.WorkflowID, Sequence: sequence, Phase: w.Phase, WorkspaceHash: hash, ConfigFingerprint: w.ConfigFingerprint, ReviewedPlanDigest: b.ReviewedPlanDigest, RecurringSeriesID: b.RecurringSeriesID, RecurringSlotIndex: b.RecurringSlotIndex, DefinitionSHA256: w.Definition.Artifact.SHA256, WorkerRunID: report.WorkerRunID, ProgramRunID: report.ProgramRunID, ReviewRunID: report.ReviewRunID, ReviewEvidenceSHA256: input.ReviewRef.SHA256, VerificationDigest: digest}
	check.Observation = review.Version
	for _, e := range report.Coverage.Entries {
		if e.ObjectID == workflowProgramCoverageID {
			check.ProgramEvidenceSHA256 = e.EvidenceRef.SHA256
		}
	}
	if check.ProgramEvidenceSHA256 == "" {
		return empty, ErrTaskUnverified
	}
	return check, nil
}

// validateDeliveryPlan 选择匹配的计划摘要合同；有限额周期的领取与原确认由每次 GetTask 冷读重验。
func validateDeliveryPlan(current task.Task, definition *WorkflowDefinition) error {
	b := current.WorkflowBinding
	if err := validateTaskWorkflowDefinition(current, definition); err != nil {
		return err
	}
	if strings.HasPrefix(b.WorkflowID, limitedRecurringPrefix) {
		if b.RecurringSeriesID == "" || b.RecurringSlotIndex < 1 || b.MaxModelRequests == 0 {
			return ErrStateCorrupt
		}
		return nil
	}
	if b.RecurringSeriesID != "" || b.RecurringSlotIndex != 0 {
		return ErrStateCorrupt
	}
	plan, err := reviewedTaskPlan(current, b.AuthorizedRevision, *definition)
	if err != nil || plan.Digest != b.ReviewedPlanDigest {
		return fmt.Errorf("%w: reviewed task plan changed", ErrStateCorrupt)
	}
	return nil
}

// recheckDeliveryRuns 从各自的终态重新提取程序与独立审查证据，复算报告而非只读取通过标志。
func (execution workflowExecution) recheckDeliveryRuns(ctx context.Context, w *WorkflowStatusView, input workflowVerificationInputs) (string, error) {
	journal, err := openReadOnlyJournalContext(ctx, execution.stateDir, execution.workspaceHash)
	if err != nil {
		return "", err
	}
	defer journal.Close()
	var workerEvents []domain.Event
	for i, id := range []domain.RunID{input.WorkerRunID, input.ProgramRunID, input.ReviewRunID} {
		step := w.Steps[i]
		node := execution.definition.Nodes[i]
		if id == "" || step.ID != node.ID || step.Kind != node.Kind || step.RunID != id || len(step.Attempts) != 1 || step.Attempts[0].RunID != id || step.Attempts[0].State != workflow.StepSucceeded || step.Attempts[0].Terminal == nil || step.Attempts[0].Output.Ref == "" {
			return "", ErrTaskUnverified
		}
		run, events, err := readWorkflowAttempt(ctx, journal, execution.workspaceHash, workflowAttemptSession(w.SessionID, step.Kind), step.Attempts[0])
		if err != nil {
			return "", err
		}
		if err := checkRunArtifactReferences(events, execution.stateDir, execution.workspaceHash); err != nil {
			return "", err
		}
		switch i {
		case workflowVerificationWorker:
			version, err := workflowObservedRunVersion(run, events)
			if err != nil || version != input.WorkspaceVersion {
				return "", ErrTaskUnverified
			}
			workerEvents = events
		case workflowVerificationProgram:
			input.ProgramEvidence, input.ProgramRef, err = execution.workflowProgramEvidence(run, events, input)
			if err != nil || input.ProgramEvidence == nil || input.ProgramRef == nil {
				return "", errors.Join(ErrTaskUnverified, err)
			}
		default:
			findings, err := verifiedWorkflowReview(run, events, workerEvents, input)
			if err != nil || findings == nil {
				return "", errors.Join(ErrTaskUnverified, err)
			}
			input.Findings = *findings
		}
	}
	rebuilt, err := buildWorkflowVerificationReport(input)
	if err != nil {
		return "", err
	}
	digest, err := workflowVerificationDigest(&rebuilt)
	if err != nil {
		return "", err
	}
	original, err := workflowVerificationDigest(w.Verification)
	if err != nil || original != digest {
		return "", fmt.Errorf("%w: delivery evidence does not reproduce the verification report", ErrStateCorrupt)
	}
	return digest, nil
}
