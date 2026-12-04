// [INPUT]: 单条已领取登记、现有任务与工作流事实、用户指定的续推截止时间。
// [OUTPUT]: 仅预览首个 Worker 之后程序检查与独立复核的冻结范围。
// [POS]: App 共享原有对账校验，不确认授权、不写入、不启动或继续任务。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/domain"
)

// scheduleContinuationPreviewLimit 限制首步后另行审阅的时间窗口，不延长原启动授权。
const scheduleContinuationPreviewLimit = time.Hour

// WorkflowScheduleContinuationStep 绑定范围内一个固定阶段，而不是允许重复执行的指令。
type WorkflowScheduleContinuationStep struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

// WorkflowScheduleContinuationTerms 将已结算 Worker、精确链头与仅有的两个后续候选步骤绑定。
type WorkflowScheduleContinuationTerms struct {
	Registration       workflow.ScheduleRegistration       `json:"registration"`
	OriginalDigest     string                              `json:"original_digest"`
	ClaimedAt          time.Time                           `json:"claimed_at"`
	TaskRevision       uint64                              `json:"task_revision"`
	WorkflowID         workflow.ID                         `json:"workflow_id"`
	WorkflowSequence   uint64                              `json:"workflow_sequence"`
	FirstRunID         domain.RunID                        `json:"first_run_id"`
	FirstCreationEvent string                              `json:"first_creation_event"`
	FirstTerminal      workflow.RunAnchor                  `json:"first_terminal"`
	Steps              [2]WorkflowScheduleContinuationStep `json:"steps"`
	ExpiresAt          time.Time                           `json:"expires_at"`
}

// WorkflowScheduleContinuationPreview 仅展示拟议范围，确认不由本入口提供。
type WorkflowScheduleContinuationPreview struct {
	Terms          WorkflowScheduleContinuationTerms `json:"terms"`
	ProposalDigest string                            `json:"proposal_digest"`
	Authorized     bool                              `json:"authorized"`
}

// PreviewWorkflowScheduleContinuation 对首个 Worker 已成功、后续尚未开始的当前状态生成独立摘要。
func (service Service) PreviewWorkflowScheduleContinuation(ctx context.Context, scope TaskScope, scheduleID string, expiresAt time.Time) (WorkflowScheduleContinuationPreview, error) {
	if err := config.Validate(scope.Config); err != nil {
		return WorkflowScheduleContinuationPreview{}, err
	}
	claim, err := service.ReadWorkflowScheduleDispatch(ctx, scope, scheduleID)
	if err != nil {
		return WorkflowScheduleContinuationPreview{}, err
	}
	consent, err := service.ReadWorkflowScheduleAuthorization(ctx, scope, scheduleID)
	if err != nil {
		return WorkflowScheduleContinuationPreview{}, err
	}
	if consent.RevokedAt != nil || scope.Config.Fingerprint() != consent.Terms.Registration.ConfigFingerprint {
		return WorkflowScheduleContinuationPreview{}, fmt.Errorf("%w: schedule confirmation revoked or configuration changed", workflow.ErrConflict)
	}
	current, err := service.GetTask(ctx, scope, claim.TaskID)
	if err != nil {
		return WorkflowScheduleContinuationPreview{}, err
	}
	proof, err := reconcileObservedScheduleDispatch(ctx, scope, claim, consent, current)
	if err != nil {
		return WorkflowScheduleContinuationPreview{}, err
	}
	worker, err := scheduleContinuationWorker(current, proof)
	if err != nil {
		return WorkflowScheduleContinuationPreview{}, err
	}
	expiresAt = expiresAt.UTC()
	now := time.Now().UTC()
	if !now.Before(expiresAt) || expiresAt.After(now.Add(scheduleContinuationPreviewLimit)) {
		return WorkflowScheduleContinuationPreview{}, fmt.Errorf("%w: continuation deadline must be within the next hour", workflow.ErrConflict)
	}
	terms := WorkflowScheduleContinuationTerms{
		Registration: consent.Terms.Registration, OriginalDigest: claim.ProposalDigest, ClaimedAt: claim.ClaimedAt,
		TaskRevision: current.Revision, WorkflowID: proof.WorkflowID, WorkflowSequence: current.Workflow.Sequence,
		FirstRunID: worker.RunID, FirstCreationEvent: worker.CreationEventID, FirstTerminal: *worker.Terminal,
		Steps:     [2]WorkflowScheduleContinuationStep{{ID: taskProgramStepID, Kind: workflow.StepKindVerify}, {ID: taskReviewStepID, Kind: workflow.StepKindReview}},
		ExpiresAt: expiresAt,
	}
	_, digest, err := encodeScheduleContinuationTerms(terms)
	return WorkflowScheduleContinuationPreview{Terms: terms, ProposalDigest: digest}, err
}

// encodeScheduleContinuationTerms 为预览、确认和冷读使用同一版本化编码。
func encodeScheduleContinuationTerms(terms WorkflowScheduleContinuationTerms) ([]byte, string, error) {
	body, err := json.Marshal(terms)
	if err != nil {
		return nil, "", err
	}
	digest := sha256.Sum256(append([]byte("cairn-schedule-continuation-preview-v1\x00"), body...))
	return body, fmt.Sprintf("sha256:%x", digest), nil
}

// scheduleContinuationWorker 要求精确四步形状、已核验的唯一 Worker 和未尝试的后续步骤。
func scheduleContinuationWorker(current TaskView, proof WorkflowScheduleReconciliation) (workflow.Attempt, error) {
	w := current.Workflow
	block := fmt.Errorf("%w: expected a settled scheduled worker and an untouched continuation", workflow.ErrConflict)
	if current.State != task.Active || proof.State != "workflow_verified" || proof.FirstRunID == "" ||
		w == nil || w.Sequence == 0 || w.Finished || w.Paused || w.PendingApproval != nil ||
		w.PendingReconcile != nil || len(w.RequiresReconcile) != 0 || w.ResumeIndex != 1 || len(w.Steps) != 4 {
		return workflow.Attempt{}, block
	}
	ids := [...]string{taskWorkerStepID, taskProgramStepID, taskReviewStepID, "accept"}
	kinds := [...]string{workflow.StepKindExecute, workflow.StepKindVerify, workflow.StepKindReview, workflow.StepKindAccept}
	for i, step := range w.Steps {
		if step.ID != ids[i] || step.Kind != kinds[i] ||
			(i > 0 && (step.State != string(workflow.StepPending) || len(step.Attempts) != 0)) {
			return workflow.Attempt{}, block
		}
	}
	first := w.Steps[0]
	if first.State != string(workflow.StepSucceeded) || len(first.Attempts) != 1 {
		return workflow.Attempt{}, block
	}
	worker := first.Attempts[0]
	if worker.State != workflow.StepSucceeded || worker.RunID != proof.FirstRunID ||
		worker.CreationEventID == "" || worker.Terminal == nil {
		return workflow.Attempt{}, block
	}
	return worker, nil
}
