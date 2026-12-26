// [INPUT]: 验证记录、已冻结的计划和当前观察。
// [OUTPUT]: 中断、取消和反馈缺口的收尾。
// [POS]: 已结算命令不可重复执行，环境漂移时停止。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
)

// repairIncompleteVerification 从既有命令终态继续冻结验证；已执行命令绝不
// 重跑，失败终态只补 finished 与反馈，成功终态从下一命令继续。
func (loop *Loop) repairIncompleteVerification(ctx context.Context, projection *domain.RunProjection, input RunInput, events []domain.Event) (bool, error) {
	verification, found, err := latestIncompleteVerification(events)
	if err != nil {
		return false, err
	}
	if !found {
		return loop.repairMissingVerificationFeedback(ctx, projection, input, events)
	}
	if projection.CurrentTurn == nil || *projection.CurrentTurn != verification.turnID {
		return false, nil
	}
	operations, err := verificationOperations(events, verification)
	if err != nil {
		return false, err
	}
	if len(operations) != 0 {
		latest := operations[len(operations)-1]
		if latest.hasResult && latest.terminal.Type == domain.EventOperationCancelled {
			return false, nil
		}
	}
	verificationID := verification.verificationID
	planRef := verification.planRef
	if verificationID == "" && len(operations) != 0 {
		verificationID = operations[0].proposal.VerificationID
	}
	if planRef == nil && len(operations) != 0 {
		planRef = operations[0].proposal.PlanRef
	}
	commands, acceptance, err := loop.verificationCommands(verificationID, planRef, verification.commandsFingerprint)
	if err != nil {
		return false, err
	}
	if len(operations) == 0 {
		if len(commands) != 0 {
			if err := loop.requireFrozenVerificationObservation(verification, projection); err != nil {
				return false, err
			}
			runErr := loop.runVerificationCommands(ctx, projection, input, verification.turnID, verificationID, planRef, verification.commandsFingerprint, 0, verification.workspaceObservation, verification.lastMutationSeq)
			var failure *ports.VerificationFailureError
			if errors.As(runErr, &failure) {
				return true, nil
			}
			return true, runErr
		}
		commitContext, cancel := loop.commitContext(ctx)
		defer cancel()
		if err := loop.append(commitContext, projection, domain.EventDraft{
			RunID:         input.RunID,
			WorkspaceHash: input.WorkspaceHash,
			Type:          domain.EventVerificationFinished,
			TurnID:        &verification.turnID,
			Payload:       mustJSON(domain.VerificationFinishedPayload{VerificationID: verificationID, OK: false}),
		}); err != nil {
			return false, &verificationPersistenceError{cause: err}
		}
		return true, nil
	}
	latest := operations[len(operations)-1]
	if !latest.hasResult {
		if latest.started {
			return false, nil
		}
		if err := loop.requireFrozenVerificationObservation(verification, projection); err != nil {
			return false, err
		}
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if latest.proposal.CommandIndex >= len(commands) {
			return false, errors.New("verification command index exceeds frozen plan")
		}
		command := commands[latest.proposal.CommandIndex]
		if latest.policyAsked && !latest.authorized {
			if latest.approvalRequested {
				return false, nil
			}
			decision := AuthorizationDecision{Effect: AuthorizationAsk, Fingerprint: latest.policyFingerprint, Summary: latest.policySummary}
			if err := loop.append(ctx, projection, approvalRequestedDraft(input, verification.turnID, latest.operationID, decision)); err != nil {
				return false, err
			}
			return true, &ports.WaitingApprovalError{RunID: input.RunID, OperationID: latest.operationID, Fingerprint: latest.policyFingerprint, Summary: latest.policySummary}
		}
		observation, err := loop.verificationObservation()
		if err != nil {
			return false, fmt.Errorf("observe workspace before resuming verification: %w", err)
		}
		planSHA := ""
		if planRef != nil {
			planSHA = planRef.SHA256
		}
		decision, err := loop.decideVerification(command.Arguments, planSHA, latest.proposal.CommandIndex, observation)
		if err != nil {
			return false, err
		}
		decision = freshApprovalDecision(*projection, decision)
		if !latest.authorized {
			if err := loop.append(ctx, projection, policyDecisionDraft(input, verification.turnID, latest.operationID, decision)); err != nil {
				return false, err
			}
			switch decision.Effect {
			case AuthorizationAsk:
				if err := loop.append(ctx, projection, approvalRequestedDraft(input, verification.turnID, latest.operationID, decision)); err != nil {
					return false, err
				}
				return true, &ports.WaitingApprovalError{RunID: input.RunID, OperationID: latest.operationID, Fingerprint: decision.Fingerprint, Summary: decision.Summary}
			case AuthorizationDeny:
				result := policyFailureResult(decision)
				feedback := "Verification command was denied by policy. Inspect the frozen command and policy before retrying."
				if err := loop.finishUnstartedVerification(ctx, projection, input, verification.turnID, latest.operationID, verificationID, result, feedback); err != nil {
					return false, err
				}
				return true, nil
			}
		} else {
			if !verificationAuthorizationMatches(latest, decision) {
				reason := "approval expired because the command, policy, or workspace observation changed; re-decision required"
				result := contract.ToolFailure("approval_stale", reason)
				feedback := "Verification approval expired after workspace drift. Re-inspect the workspace and decide whether to repair or rerun verification."
				if err := loop.finishUnstartedVerification(ctx, projection, input, verification.turnID, latest.operationID, verificationID, result, feedback); err != nil {
					return false, err
				}
				return true, nil
			}
			if !latest.policyAuthorized {
				if latest.approvalFingerprint == "" {
					return false, errors.New("approved verification command has no persisted approval fingerprint")
				}
				approved := AuthorizationDecision{Effect: AuthorizationAllow, RuleID: "approved_once", Fingerprint: latest.approvalFingerprint}
				if err := loop.append(ctx, projection, policyDecisionDraft(input, verification.turnID, latest.operationID, approved)); err != nil {
					return false, err
				}
			}
		}
		runErr := loop.executeVerificationCommand(ctx, projection, input, verification.turnID, latest.operationID, command, observation)
		var failure *ports.VerificationFailureError
		if errors.As(runErr, &failure) {
			return true, nil
		}
		if runErr != nil {
			return true, runErr
		}
		runErr = loop.runVerificationCommands(ctx, projection, input, verification.turnID, verificationID, planRef, verification.commandsFingerprint, latest.proposal.CommandIndex+1, verification.workspaceObservation, verification.lastMutationSeq)
		if errors.As(runErr, &failure) {
			return true, nil
		}
		return true, runErr
	}
	if latest.proposal.CommandIndex >= len(commands) {
		return false, errors.New("verification command index exceeds frozen plan")
	}
	result, succeeded, err := verificationTerminalResult(latest.terminal)
	if err != nil {
		return false, err
	}
	_, cancelled, err := verificationCancellationCause(latest.terminal)
	if err != nil {
		return false, err
	}
	if succeeded {
		if err := loop.requireFrozenVerificationObservation(verification, projection); err != nil {
			return false, err
		}
		nextIndex := latest.proposal.CommandIndex + 1
		if nextIndex < len(commands) {
			runErr := loop.runVerificationCommands(ctx, projection, input, verification.turnID, verificationID, planRef, verification.commandsFingerprint, nextIndex, verification.workspaceObservation, verification.lastMutationSeq)
			var failure *ports.VerificationFailureError
			if errors.As(runErr, &failure) {
				return true, nil
			}
			return true, runErr
		}
		if err := loop.appendSuccessfulVerification(ctx, projection, input, verification.turnID, verificationID, planRef, verification.commandsFingerprint, commands, acceptance, verification.workspaceObservation, verification.lastMutationSeq); err != nil {
			return false, err
		}
		return true, nil
	}
	command := commands[latest.proposal.CommandIndex]
	feedback := verificationFailureFeedback(command.ID, result)
	commitContext, cancel := loop.commitContext(ctx)
	defer cancel()
	if err := loop.append(commitContext, projection, domain.EventDraft{
		RunID:         input.RunID,
		WorkspaceHash: input.WorkspaceHash,
		Type:          domain.EventVerificationFinished,
		TurnID:        &verification.turnID,
		Payload: mustJSON(domain.VerificationFinishedPayload{
			VerificationID:    verificationID,
			OK:                false,
			ResultFingerprint: stableToolResultFingerprint(result),
		}),
	}); err != nil {
		return false, &verificationPersistenceError{cause: err}
	}
	if cancelled {
		return true, nil
	}
	if result.Code == "approval_denied" || latest.policyDenied {
		return true, nil
	}
	if result.Code == "approval_stale" {
		feedback = "Verification approval expired after workspace drift. Re-inspect the workspace and decide whether to repair or rerun verification."
	}
	operationID := *latest.terminal.OperationID
	if err := loop.append(commitContext, projection, domain.EventDraft{
		RunID:         input.RunID,
		WorkspaceHash: input.WorkspaceHash,
		Type:          domain.EventVerificationFeedbackAppended,
		TurnID:        &verification.turnID,
		OperationID:   &operationID,
		Payload: mustJSON(struct {
			Text string `json:"text"`
		}{Text: feedback}),
	}); err != nil {
		return false, &verificationPersistenceError{cause: err}
	}
	return true, nil
}

// verificationAuthorizationMatches 判断恢复时重算的策略结论是否仍与持久化授权
// 完全一致；人工审批必须仍是同一 ask 指纹，直接授权必须仍是同一 allow 指纹。
func verificationAuthorizationMatches(record verificationOperationRecord, decision AuthorizationDecision) bool {
	if record.approvalFingerprint != "" {
		return decision.Effect == AuthorizationAsk && decision.Fingerprint == record.approvalFingerprint
	}
	return record.policyAuthorized &&
		record.policyFingerprint != "" &&
		decision.Effect == AuthorizationAllow &&
		decision.Fingerprint == record.policyFingerprint
}

// finishUnstartedVerification 将未进入 operation_started 的验证命令闭合为失败，
// 并同步关闭验证覆盖层；可选反馈仅用于需要模型重新决策的非取消场景。
func (loop *Loop) finishUnstartedVerification(ctx context.Context, projection *domain.RunProjection, input RunInput, turnID domain.TurnID, operationID domain.OperationID, verificationID string, result contract.ToolResult, feedback string) error {
	commitContext, cancel := loop.commitContext(ctx)
	defer cancel()
	if err := loop.append(commitContext, projection, domain.EventDraft{
		RunID:         input.RunID,
		WorkspaceHash: input.WorkspaceHash,
		Type:          domain.EventOperationFailed,
		TurnID:        &turnID,
		OperationID:   &operationID,
		Payload:       mustJSON(operationPayload{ToolName: "exec_command", Result: result}),
	}); err != nil {
		return &verificationPersistenceError{cause: err}
	}
	if err := loop.append(commitContext, projection, domain.EventDraft{
		RunID:         input.RunID,
		WorkspaceHash: input.WorkspaceHash,
		Type:          domain.EventVerificationFinished,
		TurnID:        &turnID,
		Payload: mustJSON(domain.VerificationFinishedPayload{
			VerificationID:    verificationID,
			OK:                false,
			ResultFingerprint: stableToolResultFingerprint(result),
		}),
	}); err != nil {
		return &verificationPersistenceError{cause: err}
	}
	if feedback == "" {
		return nil
	}
	if err := loop.append(commitContext, projection, domain.EventDraft{
		RunID:         input.RunID,
		WorkspaceHash: input.WorkspaceHash,
		Type:          domain.EventVerificationFeedbackAppended,
		TurnID:        &turnID,
		OperationID:   &operationID,
		Payload: mustJSON(struct {
			Text string `json:"text"`
		}{Text: feedback}),
	}); err != nil {
		return &verificationPersistenceError{cause: err}
	}
	return nil
}

// finishVerificationForCancellation 在运行取消兜底中安全关闭尚未完成的验证：
// 已授权但未启动的命令记为取消；已有命令终态时只关闭验证覆盖层，绝不执行
// 冻结计划中的后续命令。
func (loop *Loop) finishVerificationForCancellation(ctx context.Context, projection *domain.RunProjection, input RunInput, events []domain.Event) (bool, error) {
	verification, found, err := latestIncompleteVerification(events)
	if err != nil {
		return false, err
	}
	if !found || projection.CurrentTurn == nil || *projection.CurrentTurn != verification.turnID {
		return false, nil
	}
	operations, err := verificationOperations(events, verification)
	if err != nil {
		return false, err
	}
	if len(operations) == 0 {
		return false, nil
	}
	latest := operations[len(operations)-1]
	verificationID := verification.verificationID
	if verificationID == "" {
		verificationID = latest.proposal.VerificationID
	}
	if latest.hasResult {
		result, _, err := verificationTerminalResult(latest.terminal)
		if err != nil {
			return false, err
		}
		commitContext, cancel := loop.commitContext(ctx)
		defer cancel()
		if err := loop.append(commitContext, projection, domain.EventDraft{
			RunID:         input.RunID,
			WorkspaceHash: input.WorkspaceHash,
			Type:          domain.EventVerificationFinished,
			TurnID:        &verification.turnID,
			Payload: mustJSON(domain.VerificationFinishedPayload{
				VerificationID:    verificationID,
				OK:                false,
				ResultFingerprint: stableToolResultFingerprint(result),
			}),
		}); err != nil {
			return false, &verificationPersistenceError{cause: err}
		}
		return true, nil
	}
	if latest.started || !latest.authorized {
		return false, nil
	}
	result := contract.ToolFailure("user_interrupt", "verification command was cancelled before execution because the run was stopping")
	result.Data = mustJSON(struct {
		StopCause string `json:"stop_cause"`
	}{StopCause: "user_interrupt"})
	if err := loop.finishUnstartedVerification(ctx, projection, input, verification.turnID, latest.operationID, verificationID, result, ""); err != nil {
		return false, err
	}
	return true, nil
}

// requireCompletedVerificationObservation 在复用成功验证或补写完成前，
// 用该 finished 对应的持久化 started 核对当前工作区，绝不重跑旧命令。
func (loop *Loop) requireCompletedVerificationObservation(events []domain.Event, turnID domain.TurnID, projection *domain.RunProjection) error {
	for index := len(events) - 1; index >= 0; index-- {
		event := events[index]
		if event.Type != domain.EventVerificationFinished || event.TurnID == nil || *event.TurnID != turnID {
			continue
		}
		var payload domain.VerificationFinishedPayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return fmt.Errorf("decode completed verification: %w", err)
		}
		if !payload.OK {
			return nil
		}
		verification, found, err := latestIncompleteVerification(events[:index])
		if err != nil {
			return err
		}
		if !found || verification.turnID != turnID || (payload.VerificationID != "" && payload.VerificationID != verification.verificationID) {
			return errors.New("completed verification has no matching persisted start")
		}
		return loop.requireFrozenVerificationObservation(verification, projection)
	}
	return nil
}

// requireFrozenVerificationObservation 在续跑或认可成功终态前，确认工作区与
// 验证开始时同一视图；失败终态的如实收束不调用它。
func (loop *Loop) requireFrozenVerificationObservation(verification incompleteVerificationRecord, projection *domain.RunProjection) error {
	if verification.lastMutationSeq != projection.LastMutationSeq {
		return errors.New("workspace mutation sequence changed since verification started")
	}
	if verification.workspaceObservation == "" {
		return errors.New("verification has no persisted workspace observation")
	}
	observation, err := loop.verificationObservation()
	if err != nil {
		return fmt.Errorf("observe workspace before resuming verification: %w", err)
	}
	if observation != verification.workspaceObservation {
		return errors.New("workspace changed since verification started; restore it before resuming verification")
	}
	return nil
}

// repairMissingVerificationFeedback 补写失败验证在 verification_finished 之后
// 遗漏的模型反馈；它只消费既有操作终态，不重新执行命令，也不把人工拒绝或
// 策略拒绝伪装为验证命令执行失败。
func (loop *Loop) repairMissingVerificationFeedback(ctx context.Context, projection *domain.RunProjection, input RunInput, events []domain.Event) (bool, error) {
	if projection.CurrentTurn == nil {
		return false, nil
	}
	turnID := *projection.CurrentTurn
	finishedIndex := -1
	var finished domain.VerificationFinishedPayload
	for index := len(events) - 1; index >= 0; index-- {
		event := events[index]
		if event.Type != domain.EventVerificationFinished || event.TurnID == nil || *event.TurnID != turnID {
			continue
		}
		if err := json.Unmarshal(event.Payload, &finished); err != nil {
			return false, fmt.Errorf("decode verification_finished payload: %w", err)
		}
		finishedIndex = index
		break
	}
	if finishedIndex < 0 || finished.OK {
		return false, nil
	}
	for index := finishedIndex + 1; index < len(events); index++ {
		event := events[index]
		if event.Type == domain.EventVerificationFeedbackAppended && event.TurnID != nil && *event.TurnID == turnID {
			return false, nil
		}
	}
	var verification incompleteVerificationRecord
	foundStart := false
	for index := finishedIndex - 1; index >= 0; index-- {
		event := events[index]
		if event.Type != domain.EventVerificationStarted || event.TurnID == nil || *event.TurnID != turnID {
			continue
		}
		var payload struct {
			VerificationID      string        `json:"verification_id"`
			PlanRef             *contract.Ref `json:"plan_ref"`
			CommandsFingerprint string        `json:"commands_fingerprint"`
			LastMutationSeq     uint64        `json:"last_mutation_seq"`
		}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return false, fmt.Errorf("decode verification_started payload: %w", err)
		}
		if finished.VerificationID != "" && payload.VerificationID != "" && finished.VerificationID != payload.VerificationID {
			continue
		}
		verification = incompleteVerificationRecord{
			turnID:              turnID,
			startIndex:          index,
			verificationID:      payload.VerificationID,
			planRef:             payload.PlanRef,
			commandsFingerprint: payload.CommandsFingerprint,
			lastMutationSeq:     payload.LastMutationSeq,
		}
		foundStart = true
		break
	}
	if !foundStart {
		return false, nil
	}
	operations, err := verificationOperations(events[:finishedIndex], verification)
	if err != nil {
		return false, err
	}
	if len(operations) == 0 {
		return false, nil
	}
	latest := operations[len(operations)-1]
	if !latest.hasResult || latest.terminal.OperationID == nil {
		return false, nil
	}
	result, succeeded, err := verificationTerminalResult(latest.terminal)
	if err != nil {
		return false, err
	}
	_, cancelled, err := verificationCancellationCause(latest.terminal)
	if err != nil {
		return false, err
	}
	if cancelled {
		return false, nil
	}
	if succeeded || result.Code == "approval_denied" || latest.policyDenied {
		return false, nil
	}
	verificationID := verification.verificationID
	planRef := verification.planRef
	if verificationID == "" {
		verificationID = latest.proposal.VerificationID
	}
	if planRef == nil {
		planRef = latest.proposal.PlanRef
	}
	command, err := loop.verificationCommand(verificationID, planRef, verification.commandsFingerprint, latest.proposal.CommandIndex)
	if err != nil {
		return false, err
	}
	feedback := fmt.Sprintf("Verification command %s failed (%s). Inspect the persisted result, repair the workspace, and run the configured verification again. Evidence: %s", command.ID, result.Code, result.Preview)
	if result.Code == "approval_stale" {
		feedback = "Verification approval expired after workspace drift. Re-inspect the workspace and decide whether to repair or rerun verification."
	}
	operationID := *latest.terminal.OperationID
	commitContext, cancel := loop.commitContext(ctx)
	defer cancel()
	if err := loop.append(commitContext, projection, domain.EventDraft{
		RunID:         input.RunID,
		WorkspaceHash: input.WorkspaceHash,
		Type:          domain.EventVerificationFeedbackAppended,
		TurnID:        &turnID,
		OperationID:   &operationID,
		Payload: mustJSON(struct {
			Text string `json:"text"`
		}{Text: feedback}),
	}); err != nil {
		return false, &verificationPersistenceError{cause: err}
	}
	return true, nil
}
