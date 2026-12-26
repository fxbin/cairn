// [INPUT]: 依赖当前工作流尝试、Run 审批及副作用控制。
// [OUTPUT]: 将精确审批和对账委托给绑定 Run。审批过期时返回稳定错误。
// [POS]: 工作流只校验关联与操作身份，不解释工具授权。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件连接工作流节点与 Run 的人工决定。
// Author: fxbin
package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/lock"
)

// ErrWorkflowApprovalStale 表示客户端看到的工具审批已过期或不存在。
var ErrWorkflowApprovalStale = errors.New("workflow tool approval is stale or no longer pending")

// ErrWorkflowApprovalBusy 表示实例正在处理操作，无法核验新的工具审批。
var ErrWorkflowApprovalBusy = errors.New("workflow is already processing an operation")

// decideWorkflowRunApproval 仅授予当前实例及尝试内的精确审批提议。
func (execution workflowExecution) decideWorkflowRunApproval(ctx context.Context, snapshot *workflow.Snapshot, options WorkflowDecisionOptions, approve bool, reason string) (WorkflowOutcome, error) {
	node, attempt, err := execution.workflowActionAttempt(snapshot, options.StepID)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	run, _, err := execution.loadVersionedStepRun(ctx, builderAgentAttemptSession(snapshot, node.ID, node.Kind), attempt)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	pending := run.PendingApproval
	if pending == nil || run.Phase() != "waiting_approval" || run.ID != options.RunID ||
		pending.OperationID != options.OperationID || pending.Fingerprint != options.Fingerprint {
		return WorkflowOutcome{}, ErrWorkflowApprovalStale
	}
	configuration, err := workflowConfiguredNode(execution.configuration, execution.definition, node)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	resumeSubject, err := execution.workflowResumeSubject(ctx, snapshot, node, run)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	_, runErr := execution.service.Resume(ctx, ResumeOptions{
		RunID: run.ID, Workspace: execution.workspacePath, StateDir: execution.stateDir,
		Config: configuration, OnEvent: execution.onEvent, ExpectedApprovalOperationID: pending.OperationID,
		verificationSubject: resumeSubject,
		Approval:            ports.Approval{Fingerprint: pending.Fingerprint, Approve: approve, Reason: reason},
	})
	// 版本拒绝发生在审批提交前。保留原审批，同时返回真实阻塞原因。
	if errors.Is(runErr, ErrWorkflowRunControlled) {
		return WorkflowOutcome{}, runErr
	}
	if errors.Is(runErr, ErrVerifierTarget) {
		return execution.versionedWorkflowOutcome(ctx, snapshot.WorkflowID, "", runErr)
	}
	if err := execution.observeVersionedStepRun(ctx, snapshot.WorkflowID, node, attempt, builderAgentAttemptSession(snapshot, node.ID, node.Kind), runErr); err != nil {
		return execution.versionedWorkflowOutcome(ctx, snapshot.WorkflowID, "", err)
	}
	return execution.advance(ctx, snapshot.WorkflowID)
}

// ReconcileWorkflowStep 使用原有 Run 对账入口，并保持本次尝试绑定。
func (service Service) ReconcileWorkflowStep(ctx context.Context, options WorkflowReconcileOptions) (WorkflowOutcome, error) {
	if err := rejectResidentMiniMaxControlV1(options.Scope.StateDir); err != nil {
		return WorkflowOutcome{}, err
	}
	if options.ExpectedStartedEventHash != "" && options.Verdict != "abort_run" {
		return WorkflowOutcome{}, errors.New("expected start hash is only supported for abort_run")
	}
	outcome, err := service.changeWorkflow(ctx, options.WorkflowControlOptions, func(execution workflowExecution, snapshot *workflow.Snapshot, reason string) (WorkflowOutcome, error) {
		node, attempt, err := execution.workflowActionAttempt(snapshot, options.StepID)
		if err != nil {
			return WorkflowOutcome{}, err
		}
		run, _, err := execution.loadVersionedStepRun(ctx, builderAgentAttemptSession(snapshot, node.ID, node.Kind), attempt)
		if err != nil {
			return WorkflowOutcome{}, err
		}
		if run.PendingOperation == nil || run.PendingOperation.ID != options.OperationID || run.ID != options.RunID || run.Phase() != "waiting_reconcile" {
			return WorkflowOutcome{}, ErrWaitingReconcile
		}
		if snapshot.Paused && options.Verdict != "abort_run" {
			return WorkflowOutcome{}, errors.New("continue the paused workflow before reconciling with execution")
		}
		configuration, err := workflowConfiguredNode(execution.configuration, execution.definition, node)
		if err != nil {
			return WorkflowOutcome{}, err
		}
		_, runErr := service.Reconcile(ctx, ReconcileOptions{
			RunID: run.ID, OperationID: options.OperationID, Verdict: options.Verdict, Note: reason, Evidence: options.Evidence,
			ExpectedStartedEventHash: options.ExpectedStartedEventHash,
			Workspace:                execution.workspacePath, StateDir: execution.stateDir, Config: configuration, OnEvent: execution.onEvent,
		})
		// 身份不符属于拒绝，不投影或结算当前工作流尝试。
		if errors.Is(runErr, ErrWorkflowRunControlled) || errors.Is(runErr, ErrReconcileBusy) || errors.Is(runErr, ErrRuntimeRecoveryStart) {
			return WorkflowOutcome{}, runErr
		}
		// 缺少证据时，保留原对账状态和具体原因；不推进步骤或追加结算事件。
		if errors.Is(runErr, ErrReconcileEvidenceRequired) {
			return execution.versionedWorkflowOutcome(ctx, snapshot.WorkflowID, "provide external process evidence before reconciliation",
				fmt.Errorf("%w: %w", ErrWaitingReconcile, runErr))
		}
		if err := execution.observeVersionedStepRun(ctx, snapshot.WorkflowID, node, attempt, builderAgentAttemptSession(snapshot, node.ID, node.Kind), runErr); err != nil {
			return execution.versionedWorkflowOutcome(ctx, snapshot.WorkflowID, "", err)
		}
		return execution.advance(ctx, snapshot.WorkflowID)
	})
	if errors.Is(err, lock.ErrHeld) && !errors.Is(err, ErrReconcileBusy) {
		return WorkflowOutcome{}, fmt.Errorf("%w: %w", ErrReconcileBusy, err)
	}
	return outcome, err
}
