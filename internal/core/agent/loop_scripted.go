// [INPUT]: 固定工具计划与同一授权、释放和执行端口。
// [OUTPUT]: 提供无模型请求的受审计执行。
// [POS]: 脚本计划从已记录的操作终态恢复。失败关闭运行。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
)

// RunScriptedToolPlan 在不调用模型的前提下，按固定顺序执行一组由调用方确定
// 的工具调用，并在完成后走既有验证收束完成运行。每个调用都完整经过
// 提议 → 策略 → 审批 → operation_started → 结果 → tool_result 事件链；等待
// 审批时返回 ports.WaitingApprovalError，由调用方携带审批决定再次进入本方法续跑。
// 已提议过的调用按事件日志去重，因此续跑是幂等的。
func (loop *Loop) RunScriptedToolPlan(ctx context.Context, input RunInput, approval ports.Approval, calls []ports.ToolCall) (Result, error) {
	result, err := loop.runScriptedToolPlan(ctx, input, approval, calls)
	return result, loop.persistCancellationIfInterrupted(ctx, input, err)
}

// runScriptedToolPlan 执行脚本化计划主流程：处理挂起审批与中断恢复，随后
// 依次执行剩余调用、运行冻结验证并以确定性结论收束运行。
func (loop *Loop) runScriptedToolPlan(ctx context.Context, input RunInput, approval ports.Approval, calls []ports.ToolCall) (Result, error) {
	// 与模型循环不同，脚本化计划不触碰 Provider；模型无关性是它存在的意义。
	if loop.Journal == nil {
		return Result{}, errors.New("agent loop dependencies and policy gate are required")
	}
	if err := loop.validateEnvironment(); err != nil {
		return Result{}, err
	}
	if input.RunID == "" || input.WorkspaceHash == "" {
		return Result{}, errors.New("run ID and workspace hash are required")
	}
	if err := validateScriptedCalls(calls); err != nil {
		return Result{}, err
	}
	events, err := loop.Journal.Load(context.WithoutCancel(ctx), input.RunID)
	if err != nil {
		return Result{}, err
	}
	if len(events) > 0 && domain.BoundedApprovalCreatedMediaV1(events[0]) != "" {
		if domain.BoundedApprovalCreatedMediaV1(events[0]) != domain.BoundedApprovalProgramMediaV1 || len(events) != 2 || events[1].Type != domain.EventRunStarted || len(calls) != 0 || approval != (ports.Approval{}) {
			return Result{RunID: input.RunID}, errBoundedApprovalV1
		}
	}
	projection, err := domain.Replay(events)
	if err != nil {
		return Result{}, err
	}
	if projection.Cancelling() {
		result, _, cancellationErr := loop.repairMissingCancellationTerminal(ctx, &projection, input, events)
		return result, cancellationErr
	}
	operationRepaired, err := loop.repairUnstartedOperationTerminals(ctx, &projection, input, events)
	if err != nil {
		return Result{RunID: input.RunID}, err
	}
	if operationRepaired {
		events, err = loop.Journal.Load(context.WithoutCancel(ctx), input.RunID)
		if err != nil {
			return Result{}, fmt.Errorf("reload scripted run after repairing unstarted operations: %w", err)
		}
		projection, err = domain.Replay(events)
		if err != nil {
			return Result{}, fmt.Errorf("replay scripted run after repairing unstarted operations: %w", err)
		}
	}
	repaired, err := loop.repairMissingToolResults(ctx, &projection, input, events)
	if err != nil {
		return Result{RunID: input.RunID}, err
	}
	if repaired {
		events, err = loop.Journal.Load(context.WithoutCancel(ctx), input.RunID)
		if err != nil {
			return Result{}, fmt.Errorf("reload scripted run after repairing tool results: %w", err)
		}
		projection, err = domain.Replay(events)
		if err != nil {
			return Result{}, fmt.Errorf("replay scripted run after repairing tool results: %w", err)
		}
	}
	if err := loop.restoreResultProjections(events); err != nil {
		return Result{}, err
	}
	if err := loop.restoreProjectInstructions(events); err != nil {
		return Result{}, err
	}
	verificationRepaired, err := loop.repairIncompleteVerification(ctx, &projection, input, events)
	if err != nil {
		return Result{RunID: input.RunID}, err
	}
	if verificationRepaired {
		events, err = loop.Journal.Load(context.WithoutCancel(ctx), input.RunID)
		if err != nil {
			return Result{}, fmt.Errorf("reload scripted run after repairing verification: %w", err)
		}
		projection, err = domain.Replay(events)
		if err != nil {
			return Result{}, fmt.Errorf("replay scripted run after repairing verification: %w", err)
		}
	}
	if result, handled, cancellationErr := loop.repairMissingCancellationTerminal(ctx, &projection, input, events); handled {
		return result, cancellationErr
	}
	proposed := loop.activeScriptedToolCallIDs(events)
	if projection.CurrentTurn == nil && projection.State == domain.RunRunning &&
		projection.PendingApproval == nil && projection.PendingOperation == nil && ctx.Err() == nil {
		if err := loop.healScriptedProposals(ctx, &projection, input, events, proposed); err != nil {
			return loop.persistRunFailure(ctx, &projection, input, nil, runFailurePayload{Error: err.Error()}, err)
		}
	}
	if result, handled, terminalErr := loop.repairMissingRunTerminal(ctx, &projection, input, events); handled {
		return result, terminalErr
	}
	if ctx.Err() != nil {
		return loop.persistCancellation(ctx, &projection, input, projection.CurrentTurn)
	}
	if projection.State != domain.RunRunning {
		return Result{}, fmt.Errorf("run %s is not runnable from state %s", input.RunID, projection.State)
	}
	if projection.PendingOperation != nil {
		if projection.PendingOperation.SideEffectClass == "workspace" || projection.PendingOperation.SideEffectClass == "process" {
			return Result{}, fmt.Errorf("run has a dangling side-effect operation that requires reconciliation")
		}
		return Result{}, errors.New("dangling read operation has no scripted continuation")
	}
	if projection.PendingApproval != nil {
		if approval.Approve && approval.Fingerprint != "" {
			// 已挂起的当前提议尚未取得授权。此前失败的脚本调用不能被审批覆盖。
			if pending, found := proposedToolCall(events, projection.PendingApproval.OperationID); found {
				delete(proposed, pending.ID)
			}
			if err := loop.healScriptedProposals(ctx, &projection, input, events, proposed); err != nil {
				return Result{RunID: input.RunID}, err
			}
		}
		return loop.resumeScriptedApproval(ctx, &projection, input, events, approval, calls)
	}
	if projection.CurrentTurn != nil {
		if err := loop.healScriptedProposals(ctx, &projection, input, events, proposed); err != nil {
			return loop.persistRunFailure(ctx, &projection, input, projection.CurrentTurn, runFailurePayload{Error: err.Error()}, err)
		}
	}
	if projection.CurrentTurn == nil {
		turnID := domain.NewTurnID()
		if err := loop.append(ctx, &projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventTurnOpened, TurnID: &turnID, Payload: mustJSON(struct {
			Turn int `json:"turn"`
		}{Turn: loop.openedTurnCount(events) + 1})}); err != nil {
			return Result{}, err
		}
	}
	turnID := *projection.CurrentTurn
	for _, call := range calls {
		if proposed[call.ID] {
			continue
		}
		if ctx.Err() != nil {
			return loop.persistCancellation(ctx, &projection, input, &turnID)
		}
		result, err := loop.executeTool(ctx, &projection, input, turnID, call)
		if err != nil {
			return loop.handleScriptedToolError(ctx, &projection, input, turnID, err)
		}
		if !result.OK {
			// 计划中的调用未生效即如实终态化：继续执行会让调用方误以为整份
			// 计划已完成，留下与计划不一致的工作区状态。
			return loop.failCurrentTurn(ctx, &projection, input, turnID, fmt.Errorf("scripted tool call %s did not take effect: %s", call.ID, result.Code))
		}
	}
	return loop.finishScriptedRun(ctx, &projection, input, turnID)
}

// finishScriptedRun 运行冻结验证并完成脚本化运行；验证失败按既有"完成与
// 可信分离"语义完成但不可信（验证已如实收束为未通过，文件效果是既成事实），
// 不伪造模型修复轮次。
func (loop *Loop) finishScriptedRun(ctx context.Context, projection *domain.RunProjection, input RunInput, turnID domain.TurnID) (Result, error) {
	if err := loop.runVerification(ctx, projection, input, turnID); err != nil {
		var persistence *verificationPersistenceError
		if errors.As(err, &persistence) {
			return Result{RunID: input.RunID}, err
		}
		if errors.Is(err, ports.ErrWaitingReconcile) {
			return Result{RunID: input.RunID}, err
		}
		if ctx.Err() != nil {
			return loop.persistCancellation(ctx, projection, input, &turnID)
		}
		var waiting *ports.WaitingApprovalError
		if errors.As(err, &waiting) {
			return Result{RunID: input.RunID}, waiting
		}
		var budget *ports.BudgetExceededError
		if errors.As(err, &budget) {
			return loop.persistBudgetExceeded(ctx, projection, input, budget.Dimension)
		}
		var guard *ports.LoopGuardExceededError
		if errors.As(err, &guard) {
			return Result{RunID: input.RunID}, loop.persistLoopGuardExceeded(ctx, projection, input, guard.Reason)
		}
		var verificationFailure *ports.VerificationFailureError
		if errors.As(err, &verificationFailure) {
			return loop.completeScriptedRun(ctx, projection, input, turnID)
		}
		return loop.failCurrentTurn(ctx, projection, input, turnID, err)
	}
	return loop.completeScriptedRun(ctx, projection, input, turnID)
}

// completeScriptedRun 关闭当前轮次并以运行时确定性结论完成运行。
func (loop *Loop) completeScriptedRun(ctx context.Context, projection *domain.RunProjection, input RunInput, turnID domain.TurnID) (Result, error) {
	response := loop.completionResponse(*projection)
	if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventTurnClosed, TurnID: &turnID, Payload: mustJSON(domain.TurnClosedPayload{Outcome: "final"})}); err != nil {
		return Result{RunID: input.RunID}, err
	}
	if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventRunCompleted, Payload: mustJSON(domain.RunCompletedPayload{FinalResponse: response})}); err != nil {
		return Result{RunID: input.RunID}, err
	}
	return Result{RunID: input.RunID, Response: response}, nil
}

// handleScriptedToolError 将执行期错误转换为与模型循环同型的终止路径。
func (loop *Loop) handleScriptedToolError(ctx context.Context, projection *domain.RunProjection, input RunInput, turnID domain.TurnID, err error) (Result, error) {
	var persistence *toolResultPersistenceError
	if errors.As(err, &persistence) {
		return Result{RunID: input.RunID}, err
	}
	if errors.Is(err, ports.ErrWaitingReconcile) {
		return Result{RunID: input.RunID}, err
	}
	if ctx.Err() != nil {
		return loop.persistCancellation(ctx, projection, input, &turnID)
	}
	var budget *ports.BudgetExceededError
	if errors.As(err, &budget) {
		return loop.persistBudgetExceeded(ctx, projection, input, budget.Dimension)
	}
	var guard *ports.LoopGuardExceededError
	if errors.As(err, &guard) {
		return Result{RunID: input.RunID}, loop.persistLoopGuardExceeded(ctx, projection, input, guard.Reason)
	}
	var waiting *ports.WaitingApprovalError
	if errors.As(err, &waiting) {
		return Result{RunID: input.RunID}, waiting
	}
	return loop.failCurrentTurn(ctx, projection, input, turnID, err)
}

// resumeScriptedApproval 处理脚本化运行的挂起审批：校验指纹后按用户决定拒绝
// 或授权执行，并继续剩余计划。工具提议与验证命令提议共用同一审批事件合同。
func (loop *Loop) resumeScriptedApproval(ctx context.Context, projection *domain.RunProjection, input RunInput, events []domain.Event, approval ports.Approval, calls []ports.ToolCall) (Result, error) {
	if projection.CurrentTurn == nil {
		return Result{}, errors.New("run is not waiting for an approval")
	}
	pending := projection.PendingApproval
	if approval.Fingerprint == "" || approval.Fingerprint != pending.Fingerprint {
		return Result{}, errors.New("approval fingerprint does not match the pending operation")
	}
	turnID := *projection.CurrentTurn
	call, modelProposal := proposedToolCall(events, pending.OperationID)
	verification, verificationProposal := proposedVerificationCommand(events, pending.OperationID)
	if !modelProposal && !verificationProposal {
		return Result{}, errors.New("pending approval has no replayable tool proposal")
	}
	if verificationProposal {
		call = ports.ToolCall{ID: string(pending.OperationID), Name: "exec_command", Arguments: verification.Arguments}
	}
	if !approval.Approve {
		return loop.denyScriptedApproval(ctx, projection, input, turnID, pending, call, verification, verificationProposal, approval.Reason)
	}
	// 审批判定与其后执行的观察值共享同一次 verifier 扫描（工作区已加锁）。
	if verificationProposal {
		observation, err := loop.verificationObservation()
		if err != nil {
			return Result{}, fmt.Errorf("observe workspace for verification approval: %w", err)
		}
		decision, err := loop.resumeDecision(*projection, call, verification, true, observation)
		if err != nil {
			return Result{}, err
		}
		if decision.Effect != AuthorizationAsk || decision.Fingerprint != pending.Fingerprint {
			return loop.expireScriptedApproval(ctx, projection, input, turnID, pending, call, verification, true)
		}
		return loop.grantScriptedVerification(ctx, projection, input, turnID, pending, verification, observation)
	}
	decision, err := loop.resumeDecision(*projection, call, verification, false, "")
	if err != nil {
		return Result{}, err
	}
	if decision.Effect != AuthorizationAsk || decision.Fingerprint != pending.Fingerprint {
		return loop.expireScriptedApproval(ctx, projection, input, turnID, pending, call, verification, false)
	}
	if err := loop.ensureToolBudget(ctx, input.RunID); err != nil {
		var budget *ports.BudgetExceededError
		if errors.As(err, &budget) {
			return loop.persistBudgetExceeded(ctx, projection, input, budget.Dimension)
		}
		return Result{}, err
	}
	if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventApprovalGranted, TurnID: &turnID, OperationID: &pending.OperationID, Payload: mustJSON(struct {
		Fingerprint string `json:"fingerprint"`
	}{Fingerprint: pending.Fingerprint})}); err != nil {
		return Result{}, err
	}
	if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventPolicyDecided, TurnID: &turnID, OperationID: &pending.OperationID, Payload: mustJSON(struct {
		Effect      string `json:"effect"`
		Rule        string `json:"rule"`
		Fingerprint string `json:"fingerprint"`
	}{Effect: "allow", Rule: "approved_once", Fingerprint: pending.Fingerprint})}); err != nil {
		return Result{}, err
	}
	// 以下授权执行序列与 Loop.resume 的工具审批分支语义一致（审批授予 → 策
	// 略回放 → operation_started 携带 before 快照 → 执行 → 终态 → 结果），
	// 差异仅在执行完毕后继续脚本化剩余计划而不是回放模型响应。
	startedPayload, err := loop.plannedOperationPayload(call)
	if err != nil {
		return Result{}, err
	}
	if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventOperationStarted, TurnID: &turnID, OperationID: &pending.OperationID, Payload: mustJSON(startedPayload)}); err != nil {
		return Result{}, err
	}
	result := loop.executeToolWithBinding(loop.withProcessStartObserver(ctx, projection), call.Name, call.Arguments, decision.ExecutionBinding)
	result = redactToolResult(result)
	if result.Code == contract.CodeTerminationUnconfirmed {
		return Result{RunID: input.RunID}, &ports.WaitingReconcileError{RunID: input.RunID, OperationID: pending.OperationID, Reason: result.Preview}
	}
	eventType := domain.EventOperationSucceeded
	cancelled := result.Code == "cancelled" && ctx.Err() != nil
	if cancelled {
		eventType = domain.EventOperationCancelled
	} else if !result.OK {
		eventType = domain.EventOperationFailed
	}
	resultContext, cancel := loop.commitContext(ctx)
	defer cancel()
	payload := loop.resultPayload(call.Name, result)
	if err := loop.append(resultContext, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: eventType, TurnID: &turnID, OperationID: &pending.OperationID, Payload: mustJSON(payload)}); err != nil {
		return Result{}, err
	}
	if err := loop.appendToolResult(ctx, projection, input, turnID, pending.OperationID, result); err != nil {
		return Result{RunID: input.RunID}, err
	}
	if err := loop.observeToolResult(call.Name, result); err != nil {
		return Result{}, err
	}
	if cancelled {
		return loop.persistCancellation(ctx, projection, input, &turnID)
	}
	if err := loop.currentOperationFailureGuard(ctx, input.RunID); err != nil {
		var guard *ports.LoopGuardExceededError
		if errors.As(err, &guard) {
			return Result{RunID: input.RunID}, loop.persistLoopGuardExceeded(ctx, projection, input, guard.Reason)
		}
		return Result{}, err
	}
	if !result.OK {
		return loop.failCurrentTurn(ctx, projection, input, turnID, fmt.Errorf("scripted tool call %s did not take effect: %s", call.ID, result.Code))
	}
	reloaded, err := loop.Journal.Load(context.WithoutCancel(ctx), input.RunID)
	if err != nil {
		return Result{}, err
	}
	return loop.runScriptedToolPlan(ctx, input, ports.Approval{}, loop.remainingScriptedCalls(reloaded, calls))
}

// grantScriptedVerification 批准并执行挂起的验证命令，随后收束剩余验证并
// 完成脚本化运行。
func (loop *Loop) grantScriptedVerification(ctx context.Context, projection *domain.RunProjection, input RunInput, turnID domain.TurnID, pending *domain.PendingApproval, verification verificationProposalPayload, observation string) (Result, error) {
	events, err := loop.Journal.Load(context.WithoutCancel(ctx), input.RunID)
	if err != nil {
		return Result{}, fmt.Errorf("load scripted verification plan evidence: %w", err)
	}
	commandsFingerprint, err := persistedVerificationCommandsFingerprint(events, turnID, verification.VerificationID)
	if err != nil {
		return Result{}, err
	}
	command, err := loop.verificationCommand(verification.VerificationID, verification.PlanRef, commandsFingerprint, verification.CommandIndex)
	if err != nil {
		return Result{}, err
	}
	if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventApprovalGranted, TurnID: &turnID, OperationID: &pending.OperationID, Payload: mustJSON(struct {
		Fingerprint string `json:"fingerprint"`
	}{Fingerprint: pending.Fingerprint})}); err != nil {
		return Result{}, err
	}
	if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventPolicyDecided, TurnID: &turnID, OperationID: &pending.OperationID, Payload: mustJSON(struct {
		Effect      string `json:"effect"`
		Rule        string `json:"rule"`
		Fingerprint string `json:"fingerprint"`
	}{Effect: "allow", Rule: "approved_once", Fingerprint: pending.Fingerprint})}); err != nil {
		return Result{}, err
	}
	if err := loop.executeVerificationCommand(ctx, projection, input, turnID, pending.OperationID, command, observation); err != nil {
		var persistence *verificationPersistenceError
		if errors.As(err, &persistence) {
			return Result{RunID: input.RunID}, err
		}
		if errors.Is(err, ports.ErrWaitingReconcile) {
			return Result{RunID: input.RunID}, err
		}
		if ctx.Err() != nil {
			return loop.persistCancellation(ctx, projection, input, &turnID)
		}
		var verificationFailure *ports.VerificationFailureError
		if errors.As(err, &verificationFailure) {
			return loop.completeScriptedRun(ctx, projection, input, turnID)
		}
		return loop.failCurrentTurn(ctx, projection, input, turnID, err)
	}
	startObservation, mutationSeq, bindingErr := verificationStartBinding(events, turnID, verification.VerificationID)
	if bindingErr != nil {
		return Result{}, bindingErr
	}
	if err := loop.runVerificationCommands(ctx, projection, input, turnID, verification.VerificationID, verification.PlanRef, commandsFingerprint, verification.CommandIndex+1, startObservation, mutationSeq); err != nil {
		var persistence *verificationPersistenceError
		if errors.As(err, &persistence) {
			return Result{RunID: input.RunID}, err
		}
		if errors.Is(err, ports.ErrWaitingReconcile) {
			return Result{RunID: input.RunID}, err
		}
		var waiting *ports.WaitingApprovalError
		if errors.As(err, &waiting) {
			return Result{RunID: input.RunID}, waiting
		}
		if ctx.Err() != nil {
			return loop.persistCancellation(ctx, projection, input, &turnID)
		}
		var verificationFailure *ports.VerificationFailureError
		if errors.As(err, &verificationFailure) {
			return loop.completeScriptedRun(ctx, projection, input, turnID)
		}
		return loop.failCurrentTurn(ctx, projection, input, turnID, err)
	}
	return loop.completeScriptedRun(ctx, projection, input, turnID)
}

// denyScriptedApproval 将用户拒绝持久化为可审计的审批与操作失败事件并终
// 态化运行；拒绝意味着回退中止，工作区停在拒绝点。
func (loop *Loop) denyScriptedApproval(ctx context.Context, projection *domain.RunProjection, input RunInput, turnID domain.TurnID, pending *domain.PendingApproval, call ports.ToolCall, verification verificationProposalPayload, verificationProposal bool, reason string) (Result, error) {
	denied := &ports.PolicyDeniedError{Summary: reason}
	result := contract.ToolFailure("approval_denied", reason)
	if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventApprovalDenied, TurnID: &turnID, OperationID: &pending.OperationID, Payload: mustJSON(struct {
		Fingerprint string `json:"fingerprint"`
		Actor       string `json:"actor"`
		Reason      string `json:"reason"`
	}{Fingerprint: pending.Fingerprint, Actor: "user", Reason: reason})}); err != nil {
		return Result{}, err
	}
	if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventOperationFailed, TurnID: &turnID, OperationID: &pending.OperationID, Payload: mustJSON(operationPayload{ToolName: call.Name, Result: result})}); err != nil {
		return Result{}, err
	}
	if verificationProposal {
		if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventVerificationFinished, TurnID: &turnID, Payload: mustJSON(domain.VerificationFinishedPayload{VerificationID: verification.VerificationID, OK: false})}); err != nil {
			return Result{RunID: input.RunID}, &verificationPersistenceError{cause: err}
		}
	} else if err := loop.appendToolResult(ctx, projection, input, turnID, pending.OperationID, result); err != nil {
		return Result{RunID: input.RunID}, err
	}
	return loop.persistRunFailure(ctx, projection, input, &turnID, runFailurePayload{Error: "approval denied", Reason: reason}, denied)
}

// expireScriptedApproval 将过期或不匹配的审批转换为可审计拒绝：命令、策略
// 或工作区观察已变化，原审批不再描述当前事实，脚本化计划就地终止。
func (loop *Loop) expireScriptedApproval(ctx context.Context, projection *domain.RunProjection, input RunInput, turnID domain.TurnID, pending *domain.PendingApproval, call ports.ToolCall, verification verificationProposalPayload, verificationProposal bool) (Result, error) {
	const reason = "approval expired because the command, policy, or workspace observation changed; re-decision required"
	if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventApprovalDenied, TurnID: &turnID, OperationID: &pending.OperationID, Payload: mustJSON(struct {
		Fingerprint string `json:"fingerprint"`
		Actor       string `json:"actor"`
		Reason      string `json:"reason"`
		StopCause   string `json:"stop_cause"`
	}{Fingerprint: pending.Fingerprint, Actor: "system", Reason: reason, StopCause: "approval_stale"})}); err != nil {
		return Result{}, err
	}
	result := contract.ToolFailure("approval_stale", reason)
	if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventOperationFailed, TurnID: &turnID, OperationID: &pending.OperationID, Payload: mustJSON(operationPayload{ToolName: call.Name, Result: result})}); err != nil {
		return Result{}, err
	}
	if verificationProposal {
		if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventVerificationFinished, TurnID: &turnID, Payload: mustJSON(domain.VerificationFinishedPayload{VerificationID: verification.VerificationID, OK: false})}); err != nil {
			return Result{RunID: input.RunID}, &verificationPersistenceError{cause: err}
		}
	} else if err := loop.appendToolResult(ctx, projection, input, turnID, pending.OperationID, result); err != nil {
		return Result{RunID: input.RunID}, err
	}
	cause := errors.New(reason)
	return loop.persistRunFailure(ctx, projection, input, &turnID, runFailurePayload{Error: reason, Reason: reason}, cause)
}

// healScriptedProposals 核验 Journal 中仍有效的调用，包含调用方已剔除的旧提议。
func (loop *Loop) healScriptedProposals(ctx context.Context, projection *domain.RunProjection, input RunInput, events []domain.Event, proposed map[string]bool) error {
	for _, callID := range slices.Sorted(maps.Keys(proposed)) {
		if err := loop.healScriptedProposal(ctx, projection, input, events, callID); err != nil {
			return err
		}
	}
	return nil
}

// healScriptedProposal 修复中断恢复窗口：从后向前选择同一 call ID 的最新有效
// 提议，避免 not_applied 后重试时误用旧 operation；已终态但结果事件缺失时，
// 从终态载荷重建 tool_result。已有结果回执也必须确认操作成功。
func (loop *Loop) healScriptedProposal(ctx context.Context, projection *domain.RunProjection, input RunInput, events []domain.Event, callID string) error {
	for index := len(events) - 1; index >= 0; index-- {
		event := events[index]
		if event.Type != domain.EventToolCallProposed || event.OperationID == nil {
			continue
		}
		var payload toolCallPayload
		if json.Unmarshal(event.Payload, &payload) != nil || payload.CallID != callID || loop.isLifecycleTool(payload.ToolName) {
			continue
		}
		operationID := *event.OperationID
		var terminal domain.Event
		appended := false
		for _, scan := range events {
			if scan.OperationID == nil || *scan.OperationID != operationID {
				continue
			}
			switch scan.Type {
			case domain.EventOperationSucceeded, domain.EventOperationFailed, domain.EventOperationCancelled, domain.EventOperationReconciled:
				terminal = scan
			case domain.EventToolResultAppended:
				appended = true
			}
		}
		if terminal.Type == "" {
			return fmt.Errorf("scripted call %s has an unresolved operation; abort the run before retrying", callID)
		}
		result, err := toolResultFromOperationTerminal(terminal)
		if err != nil {
			return fmt.Errorf("rebuild terminal result for scripted call %s: %w", callID, err)
		}
		if !appended {
			if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventToolResultAppended, TurnID: event.TurnID, OperationID: &operationID, Payload: mustJSON(result)}); err != nil {
				return err
			}
		}
		if !result.OK {
			return fmt.Errorf("scripted call %s did not take effect: %s", callID, result.Code)
		}
		return nil
	}
	return nil
}

// remainingScriptedCalls 返回计划中尚无有效提议的调用，供审批续跑后继续执行。
func (loop *Loop) remainingScriptedCalls(events []domain.Event, calls []ports.ToolCall) []ports.ToolCall {
	proposed := loop.activeScriptedToolCallIDs(events)
	remaining := make([]ports.ToolCall, 0, len(calls))
	for _, call := range calls {
		if !proposed[call.ID] {
			remaining = append(remaining, call)
		}
	}
	return remaining
}

// validateScriptedCalls 确保计划调用标识非空且唯一，防止一次入口内重复执行
// 同一确定性副作用。
func validateScriptedCalls(calls []ports.ToolCall) error {
	seen := make(map[string]struct{}, len(calls))
	for _, call := range calls {
		if call.ID == "" {
			return errors.New("scripted tool call ID is required")
		}
		if _, exists := seen[call.ID]; exists {
			return fmt.Errorf("duplicate scripted tool call ID %q", call.ID)
		}
		seen[call.ID] = struct{}{}
	}
	return nil
}

// activeScriptedToolCallIDs 返回仍应视为已提议的脚本调用；人工对账明确
// not_applied 的旧 operation 不具备副作用，允许同一确定性调用在新 operation
// 下重新提议和执行，其他提议保持防重语义。
func (loop *Loop) activeScriptedToolCallIDs(events []domain.Event) map[string]bool {
	operationCalls := make(map[domain.OperationID]string)
	active := make(map[string]bool)
	for _, event := range events {
		if event.Type == domain.EventToolCallProposed && event.OperationID != nil {
			var payload toolCallPayload
			if json.Unmarshal(event.Payload, &payload) == nil && payload.CallID != "" && !loop.isLifecycleTool(payload.ToolName) {
				operationCalls[*event.OperationID] = payload.CallID
				active[payload.CallID] = true
			}
			continue
		}
		if event.Type != domain.EventOperationReconciled || event.OperationID == nil {
			continue
		}
		var payload struct {
			Verdict string `json:"verdict"`
		}
		if json.Unmarshal(event.Payload, &payload) == nil && payload.Verdict == "not_applied" {
			delete(active, operationCalls[*event.OperationID])
		}
	}
	return active
}
