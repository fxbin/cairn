// [INPUT]: 审批决定、已授权命令和环境检查端口。
// [OUTPUT]: 审批事件草稿与一次命令执行回执。
// [POS]: 同一执行路径复核边界与命令后的观察。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
)

// policyDecisionDraft 将策略决定编码为可追加的领域事件草稿。
func policyDecisionDraft(input RunInput, turnID domain.TurnID, operationID domain.OperationID, decision AuthorizationDecision) domain.EventDraft {
	return domain.EventDraft{
		RunID:         input.RunID,
		WorkspaceHash: input.WorkspaceHash,
		Type:          domain.EventPolicyDecided,
		TurnID:        &turnID,
		OperationID:   &operationID,
		Payload: mustJSON(policyDecisionPayload{
			Effect:      string(decision.Effect),
			Rule:        decision.RuleID,
			Fingerprint: decision.Fingerprint,
			Summary:     decision.Summary,
			FailureCode: decision.FailureCode,
			FailureData: append(json.RawMessage(nil), decision.FailureData...),
		}),
	}
}

// approvalRequestedDraft 将待审批操作编码为可追加的领域事件草稿。
func approvalRequestedDraft(input RunInput, turnID domain.TurnID, operationID domain.OperationID, decision AuthorizationDecision) domain.EventDraft {
	return domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventApprovalRequested, TurnID: &turnID, OperationID: &operationID, Payload: mustJSON(struct {
		Fingerprint string `json:"fingerprint"`
		Summary     string `json:"summary"`
		Rule        string `json:"rule"`
	}{Fingerprint: decision.Fingerprint, Summary: decision.Summary, Rule: decision.RuleID})}
}

// verificationEnvironmentReady 在固定验证命令启动前核对执行环境。工具注册表实现了
// VerificationEnvironmentGuard 时由它判定；没有实现时不做额外核对，行为与此前一致。
func (loop *Loop) verificationEnvironmentReady(ctx context.Context, arguments json.RawMessage) error {
	guard, ok := loop.Tools.(VerificationEnvironmentGuard)
	if !ok {
		return nil
	}
	return guard.VerificationEnvironmentReady(ctx, "exec_command", arguments)
}

// executeVerificationCommand 在策略授权后执行单条冻结验证命令并记录证据。
// beforeObservation 是调用方在审批决定时已计算的同一 verifier 视图观察值；
// 两次计算之间只发生事件追加（工作区已加锁且无工具执行），因此可安全复用，
// 避免同一无变更窗口内的重复全树扫描。
func (loop *Loop) executeVerificationCommand(ctx context.Context, projection *domain.RunProjection, input RunInput, turnID domain.TurnID, operationID domain.OperationID, command VerificationCommand, beforeObservation string) error {
	if err := loop.ensureToolBudget(ctx, input.RunID); err != nil {
		return err
	}
	if loop.Gate == nil {
		return errors.New("policy gate is required for verification")
	}
	events, err := loop.Journal.Load(context.WithoutCancel(ctx), input.RunID)
	if err != nil {
		return fmt.Errorf("load verification proposal before command execution: %w", err)
	}
	proposal, found := proposedVerificationCommand(events, operationID)
	if !found {
		return errors.New("verification operation has no replayable proposal")
	}
	if !equalVerificationArguments(proposal.Arguments, command.Arguments) {
		return errors.New("verification command arguments do not match the persisted proposal")
	}
	// 环境核对在 operation_started 之前：核对失败时没有悬挂的已启动操作，运行直接失败关闭。
	if err := loop.verificationEnvironmentReady(ctx, command.Arguments); err != nil {
		return err
	}
	if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventOperationStarted, TurnID: &turnID, OperationID: &operationID, Payload: mustJSON(loop.startedOperationPayload("exec_command", contract.SideEffectProcess, false))}); err != nil {
		return err
	}
	return loop.executeStartedVerificationCommandV1(ctx, projection, input, turnID, operationID, command, beforeObservation, proposal, time.Time{}, time.Time{})
}

// executeStartedVerificationCommandV1 复用真实已启动固定验证操作；新模式在专属门内先确认 started。
func (loop *Loop) executeStartedVerificationCommandV1(ctx context.Context, projection *domain.RunProjection, input RunInput, turnID domain.TurnID, operationID domain.OperationID, command VerificationCommand, beforeObservation string, proposal verificationProposalPayload, grantExpiresAt, grantDeadline time.Time) error {
	commandContext := loop.withProcessStartObserver(ports.WithFixedVerificationCommand(ctx), projection)
	if !grantExpiresAt.IsZero() && (ctx.Err() != nil || !boundedApprovalDeadlineCurrentV1(time.Now(), grantDeadline, grantExpiresAt)) {
		return errBoundedApprovalV1
	}
	result := redactToolResult(loop.Tools.Execute(commandContext, "exec_command", command.Arguments))
	if result.Code == contract.CodeTerminationUnconfirmed {
		return &ports.WaitingReconcileError{RunID: input.RunID, OperationID: operationID, Reason: result.Preview}
	}
	eventType := domain.EventOperationSucceeded
	cancelled := result.Code == "cancelled" && ctx.Err() != nil
	if cancelled {
		eventType = domain.EventOperationCancelled
	} else if !result.OK {
		eventType = domain.EventOperationFailed
	}
	if result.OK {
		afterObservation, observationErr := loop.verificationObservation()
		if observationErr != nil {
			return fmt.Errorf("observe workspace after verification: %w", observationErr)
		}
		if afterObservation != beforeObservation {
			result = contract.ToolFailure("verification_mutated_workspace", "verification command modified the tool-visible workspace; repair or rerun verification before completion")
			eventType = domain.EventOperationFailed
		}
	}
	resultContext, cancel := loop.commitContext(ctx)
	defer cancel()
	payload := loop.resultPayload("exec_command", result)
	if err := loop.append(resultContext, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: eventType, TurnID: &turnID, OperationID: &operationID, Payload: mustJSON(payload)}); err != nil {
		return err
	}
	if cancelled {
		return ctx.Err()
	}
	if result.OK {
		return nil
	}
	commitContext, cancel := loop.commitContext(ctx)
	defer cancel()
	if err := loop.append(commitContext, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventVerificationFinished, TurnID: &turnID, Payload: mustJSON(domain.VerificationFinishedPayload{VerificationID: proposal.VerificationID, OK: false, ResultFingerprint: stableToolResultFingerprint(result)})}); err != nil {
		return &verificationPersistenceError{cause: err}
	}
	feedback := fmt.Sprintf("Verification command %s failed (%s). Inspect the result, repair the workspace, and run the configured verification again. Evidence: %s", command.ID, result.Code, result.Preview)
	if err := loop.append(commitContext, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventVerificationFeedbackAppended, TurnID: &turnID, OperationID: &operationID, Payload: mustJSON(struct {
		Text string `json:"text"`
	}{Text: feedback})}); err != nil {
		return &verificationPersistenceError{cause: err}
	}
	if err := loop.currentOperationFailureGuard(ctx, input.RunID); err != nil {
		return err
	}
	return &ports.VerificationFailureError{CommandID: command.ID, Feedback: feedback}
}
