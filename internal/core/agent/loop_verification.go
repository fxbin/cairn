// [INPUT]: 冻结命令、验收合同与环境摘要。
// [OUTPUT]: 验证计划、依序执行、证据绑定与终态。
// [POS]: 保留完成与可信的区分，先确认资源释放。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
)

const automaticVerificationResponse = "Cairn runtime: frozen verification passed after successful apply_patch."

// VerificationCommand 是 Loop 在完成前按配置执行的冻结命令。
type VerificationCommand struct {
	ID        string
	Arguments json.RawMessage
}

// verificationPlan 是持久化为制品并绑定审批的验证计划快照。
type verificationPlan struct {
	Version             string                       `json:"version"`
	VerificationID      string                       `json:"verification_id"`
	ConfigFingerprint   string                       `json:"config_fingerprint"`
	LastMutationSeq     uint64                       `json:"last_mutation_seq"`
	CommandsFingerprint string                       `json:"commands_fingerprint"`
	Commands            []VerificationCommand        `json:"commands"`
	Acceptance          *contract.AcceptanceContract `json:"acceptance,omitempty"`
}

// verificationProposalPayload 是验证命令提议事件的可回放载荷。
type verificationProposalPayload struct {
	VerificationID string          `json:"verification_id"`
	CommandIndex   int             `json:"command_index"`
	PlanRef        *contract.Ref   `json:"plan_ref,omitempty"`
	Arguments      json.RawMessage `json:"arguments"`
}

// verificationPersistenceError 表示验证已留下可恢复的持久化事实，但后续
// finished 或 feedback 证据写入失败；调用方必须保留开放 Run 供 Resume 补齐。
type verificationPersistenceError struct {
	cause error
}

// Error 返回不包含验证输出正文的稳定持久化失败说明。
func (err *verificationPersistenceError) Error() string {
	return fmt.Sprintf("persist verification evidence: %v", err.cause)
}

// Unwrap 暴露底层存储错误，便于调用方保留原始失败分类。
func (err *verificationPersistenceError) Unwrap() error {
	return err.cause
}

// runVerification 创建并执行冻结验证计划，任何失败都会反馈给后续模型轮次。
func (loop *Loop) runVerification(ctx context.Context, projection *domain.RunProjection, input RunInput, turnID domain.TurnID) error {
	if err := loop.quiesceResources(ctx, projection, input); err != nil {
		return err
	}
	events, err := loop.Journal.Load(context.WithoutCancel(ctx), input.RunID)
	if err != nil {
		return fmt.Errorf("load run before verification: %w", err)
	}
	if outcome, found, outcomeErr := completedVerificationForTurn(events, turnID); outcomeErr != nil {
		return outcomeErr
	} else if found {
		if outcome.OK {
			return loop.requireCompletedVerificationObservation(events, turnID, projection)
		}
		if !outcome.OK && outcome.Feedback != "" {
			return &ports.VerificationFailureError{CommandID: outcome.CommandID, Feedback: outcome.Feedback}
		}
		return nil
	}
	// 冻结计划无命令时一律以 OK:false 完成（ADR-0017：完成与可信分离）。
	// 有命令时必须真实执行，包括 last_mutation_seq==0：零变更不能跳过验证，
	// 否则模型可在未修复时拿到可信完成（发布阻断）。
	if len(loop.Verification) == 0 {
		return loop.finishUnverifiedRun(ctx, projection, input, turnID)
	}
	verificationID := domain.NewID("verify")
	plan, planRef, err := loop.createVerificationPlan(verificationID, projection.LastMutationSeq)
	if err != nil {
		return err
	}
	observation, err := loop.verificationObservation()
	if err != nil {
		return fmt.Errorf("observe workspace before verification plan: %w", err)
	}
	if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventVerificationStarted, TurnID: &turnID, Payload: mustJSON(struct {
		VerificationID       string        `json:"verification_id"`
		MutationSeq          uint64        `json:"last_mutation_seq"`
		PlanRef              *contract.Ref `json:"plan_ref,omitempty"`
		CommandsFingerprint  string        `json:"commands_fingerprint"`
		WorkspaceObservation string        `json:"workspace_observation"`
	}{VerificationID: verificationID, MutationSeq: projection.LastMutationSeq, PlanRef: planRef, CommandsFingerprint: plan.CommandsFingerprint, WorkspaceObservation: observation})}); err != nil {
		return err
	}
	return loop.runVerificationCommands(ctx, projection, input, turnID, verificationID, planRef, plan.CommandsFingerprint, 0, observation, projection.LastMutationSeq)
}

// finishUnverifiedRun 处理"有工作区变更但未配置验证命令"的完成（ADR-0017）：
// 完成事实与可信等级分离——如实发出零命令验证的 started 与 finished
// {OK:false}（变更未经验证），随后按既有路径落 run_completed。完成可信
// 判定公式将自动把该完成归为不可信，证据等级不弱化。
func (loop *Loop) finishUnverifiedRun(ctx context.Context, projection *domain.RunProjection, input RunInput, turnID domain.TurnID) error {
	verificationID := domain.NewID("verify")
	plan, planRef, err := loop.createVerificationPlan(verificationID, projection.LastMutationSeq)
	if err != nil {
		return err
	}
	observation, err := loop.verificationObservation()
	if err != nil {
		return fmt.Errorf("observe workspace before verification plan: %w", err)
	}
	if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventVerificationStarted, TurnID: &turnID, Payload: mustJSON(struct {
		VerificationID       string        `json:"verification_id"`
		MutationSeq          uint64        `json:"last_mutation_seq"`
		PlanRef              *contract.Ref `json:"plan_ref,omitempty"`
		CommandsFingerprint  string        `json:"commands_fingerprint"`
		WorkspaceObservation string        `json:"workspace_observation"`
	}{VerificationID: verificationID, MutationSeq: projection.LastMutationSeq, PlanRef: planRef, CommandsFingerprint: plan.CommandsFingerprint, WorkspaceObservation: observation})}); err != nil {
		return err
	}
	commitContext, cancel := loop.commitContext(ctx)
	defer cancel()
	if err := loop.append(commitContext, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventVerificationFinished, TurnID: &turnID, Payload: mustJSON(domain.VerificationFinishedPayload{VerificationID: verificationID, OK: false})}); err != nil {
		return &verificationPersistenceError{cause: err}
	}
	return nil
}

// createVerificationPlan 冻结验证命令及配置指纹，并将计划作为脱敏制品保存。
// 有验收合同时，必需标准的全部检查必须由已知命令覆盖，否则在写任何验证事件
// 前失败关闭，避免生成覆盖不完整的证据。
func (loop *Loop) createVerificationPlan(verificationID string, lastMutationSeq uint64) (verificationPlan, *contract.Ref, error) {
	commandsFingerprint, err := fingerprintVerificationCommands(loop.Verification)
	if err != nil {
		return verificationPlan{}, nil, err
	}
	var acceptance *contract.AcceptanceContract
	if loop.Acceptance != nil {
		cloned := loop.Acceptance.Clone()
		if err := cloned.Validate(); err != nil {
			return verificationPlan{}, nil, fmt.Errorf("acceptance contract: %w", err)
		}
		if len(cloned.RequiredCheckIDs()) == 0 {
			return verificationPlan{}, nil, errors.New("acceptance contract has no required checks")
		}
		known := make(map[string]struct{}, len(loop.Verification))
		for _, command := range loop.Verification {
			known[command.ID] = struct{}{}
		}
		for _, checkID := range cloned.RequiredCheckIDs() {
			if _, found := known[checkID]; !found {
				return verificationPlan{}, nil, fmt.Errorf("acceptance check %q has no verification command", checkID)
			}
		}
		acceptance = &cloned
	}
	plan := verificationPlan{
		Version:             contract.VerificationPlanVersion,
		VerificationID:      verificationID,
		ConfigFingerprint:   loop.ConfigFingerprint,
		LastMutationSeq:     lastMutationSeq,
		CommandsFingerprint: commandsFingerprint,
		Commands:            append([]VerificationCommand(nil), loop.Verification...),
		Acceptance:          acceptance,
	}
	if loop.Artifacts == nil {
		return plan, nil, nil
	}
	encoded, err := json.Marshal(plan)
	if err != nil {
		return verificationPlan{}, nil, fmt.Errorf("encode verification plan: %w", err)
	}
	ref, err := loop.Artifacts.Put(encoded, "application/json")
	if err != nil {
		return verificationPlan{}, nil, fmt.Errorf("store verification plan: %w", err)
	}
	return plan, &ref, nil
}

// runVerificationCommands 从指定索引顺序执行冻结计划中的验证命令。
func (loop *Loop) runVerificationCommands(ctx context.Context, projection *domain.RunProjection, input RunInput, turnID domain.TurnID, verificationID string, planRef *contract.Ref, commandsFingerprint string, startIndex int, startObservation string, verifiedMutationSeq uint64) error {
	commands, acceptance, err := loop.verificationCommands(verificationID, planRef, commandsFingerprint)
	if err != nil {
		return err
	}
	if startIndex < 0 || startIndex > len(commands) {
		return fmt.Errorf("verification command start index %d is outside frozen plan", startIndex)
	}
	for index := startIndex; index < len(commands); index++ {
		if err := loop.ensureToolBudget(ctx, input.RunID); err != nil {
			return err
		}
		command := commands[index]
		operationID := domain.NewOperationID()
		if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventVerificationCommandProposed, TurnID: &turnID, OperationID: &operationID, Payload: mustJSON(verificationProposalPayload{VerificationID: verificationID, CommandIndex: index, PlanRef: planRef, Arguments: command.Arguments})}); err != nil {
			return err
		}
		planSHA := ""
		if planRef != nil {
			planSHA = planRef.SHA256
		}
		observation, err := loop.verificationObservation()
		if err != nil {
			return fmt.Errorf("observe workspace for verification approval: %w", err)
		}
		decision, err := loop.decideVerification(command.Arguments, planSHA, index, observation)
		if err != nil {
			return err
		}
		decision = freshApprovalDecision(*projection, decision)
		if err := loop.append(ctx, projection, policyDecisionDraft(input, turnID, operationID, decision)); err != nil {
			return err
		}
		if decision.Effect == AuthorizationAsk {
			if err := loop.append(ctx, projection, approvalRequestedDraft(input, turnID, operationID, decision)); err != nil {
				return err
			}
			return &ports.WaitingApprovalError{RunID: input.RunID, OperationID: operationID, Fingerprint: decision.Fingerprint, Summary: decision.Summary}
		}
		if decision.Effect == AuthorizationDeny {
			result := policyFailureResult(decision)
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
			return &ports.PolicyDeniedError{Summary: decision.Summary}
		}
		if err := loop.executeVerificationCommand(ctx, projection, input, turnID, operationID, command, observation); err != nil {
			return err
		}
	}
	return loop.appendSuccessfulVerification(ctx, projection, input, turnID, verificationID, planRef, commandsFingerprint, commands, acceptance, startObservation, verifiedMutationSeq)
}

// appendSuccessfulVerification 在一次成功验证的终态写入标准级证据，再落
// verification_finished。证据制品先于事件写入；任一失败都映射为持久化错误，
// 绝不产生"事件成功但证据缺失"的可信完成。
func (loop *Loop) appendSuccessfulVerification(ctx context.Context, projection *domain.RunProjection, input RunInput, turnID domain.TurnID, verificationID string, planRef *contract.Ref, commandsFingerprint string, commands []VerificationCommand, acceptance *contract.AcceptanceContract, startObservation string, verifiedMutationSeq uint64) error {
	payload := domain.VerificationFinishedPayload{VerificationID: verificationID, OK: true}
	if acceptance != nil {
		// 仅在任务验收场景写入可选绑定字段，保持既有脚本化/普通 Run 的事件字节不变。
		if startObservation != "" {
			payload.WorkspaceObservation = startObservation
		}
		// 验收场景必须写入该字段，包含 0：零变更验证是合法场景，消费端以
		// 该字段与 verification_started.last_mutation_seq 严格比对，省略会
		// 让合法任务被误判为状态损坏而永久无法验收。
		seq := verifiedMutationSeq
		payload.VerifiedMutationSeq = &seq
		if loop.Artifacts == nil {
			return &verificationPersistenceError{cause: errors.New("artifact store is required for acceptance evidence")}
		}
		results := make([]contract.AcceptanceCheckResult, 0, len(commands))
		for _, command := range commands {
			results = append(results, contract.AcceptanceCheckResult{CheckID: command.ID, Executed: true, Passed: true})
		}
		criteria, coverage, conclusion := contract.EvaluateAcceptance(*acceptance, results)
		evidence := contract.AcceptanceEvidence{
			Version:          contract.AcceptanceEvidenceVersion,
			RunID:            string(input.RunID),
			AcceptanceDigest: acceptance.Digest,
			Subject:          contract.EvidenceSubject{Kind: contract.EvidenceKindWorkspace, ID: input.WorkspaceHash, Version: startObservation},
			Producer:         contract.EvidenceProducer{Kind: contract.EvidenceProducerEngine, ID: contract.EvidenceProducerID},
			Source:           contract.EvidenceSource{VerificationID: verificationID, PlanRef: planRef, CommandsFingerprint: commandsFingerprint},
			Criteria:         criteria,
			Coverage:         coverage,
			Conclusion:       conclusion,
		}
		if err := evidence.Validate(); err != nil {
			return &verificationPersistenceError{cause: fmt.Errorf("build acceptance evidence: %w", err)}
		}
		if conclusion != contract.ConclusionPassed {
			return &verificationPersistenceError{cause: fmt.Errorf("acceptance evidence conclusion is %s", conclusion)}
		}
		encoded, err := json.Marshal(evidence)
		if err != nil {
			return &verificationPersistenceError{cause: fmt.Errorf("encode acceptance evidence: %w", err)}
		}
		reference, err := loop.Artifacts.Put(encoded, "application/json")
		if err != nil {
			return &verificationPersistenceError{cause: fmt.Errorf("store acceptance evidence: %w", err)}
		}
		payload.EvidenceRef = mustJSON(reference)
	}
	commitContext, cancel := loop.commitContext(ctx)
	defer cancel()
	if err := loop.append(commitContext, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventVerificationFinished, TurnID: &turnID, Payload: mustJSON(payload)}); err != nil {
		return &verificationPersistenceError{cause: err}
	}
	return nil
}

// verificationCommands 从持久化计划恢复冻结命令与随计划冻结的验收合同；没有
// 制品引用时仅在当前配置摘要与 started 事件一致时兼容恢复，缺少摘要或发生
// 漂移均失败关闭。
func (loop *Loop) verificationCommands(verificationID string, planRef *contract.Ref, commandsFingerprint string) ([]VerificationCommand, *contract.AcceptanceContract, error) {
	if planRef == nil {
		commands := append([]VerificationCommand(nil), loop.Verification...)
		if err := validateVerificationCommands(commands); err != nil {
			return nil, nil, err
		}
		if commandsFingerprint == "" {
			return nil, nil, errors.New("verification plan has neither an artifact reference nor a persisted command fingerprint")
		}
		currentFingerprint, err := fingerprintVerificationCommands(commands)
		if err != nil {
			return nil, nil, err
		}
		if currentFingerprint != commandsFingerprint {
			return nil, nil, errors.New("current verification commands do not match the persisted command fingerprint")
		}
		return commands, loop.Acceptance, nil
	}
	if loop.Artifacts == nil {
		return nil, nil, errors.New("artifact store is required to resume a frozen verification plan")
	}
	content, err := loop.Artifacts.Open(*planRef)
	if err != nil {
		return nil, nil, fmt.Errorf("open frozen verification plan: %w", err)
	}
	var plan verificationPlan
	if err := json.Unmarshal(content, &plan); err != nil {
		return nil, nil, fmt.Errorf("decode frozen verification plan: %w", err)
	}
	if plan.Version != contract.VerificationPlanVersion || plan.VerificationID != verificationID {
		return nil, nil, errors.New("frozen verification plan identity does not match the persisted verification")
	}
	if err := validateVerificationCommands(plan.Commands); err != nil {
		return nil, nil, err
	}
	actualFingerprint, err := fingerprintVerificationCommands(plan.Commands)
	if err != nil {
		return nil, nil, err
	}
	if plan.CommandsFingerprint != actualFingerprint {
		return nil, nil, errors.New("frozen verification plan command fingerprint mismatch")
	}
	if commandsFingerprint != "" && plan.CommandsFingerprint != commandsFingerprint {
		return nil, nil, errors.New("frozen verification plan does not match the persisted command fingerprint")
	}
	var acceptance *contract.AcceptanceContract
	if plan.Acceptance != nil {
		cloned := plan.Acceptance.Clone()
		if err := cloned.Validate(); err != nil {
			return nil, nil, fmt.Errorf("frozen acceptance contract: %w", err)
		}
		acceptance = &cloned
	}
	return append([]VerificationCommand(nil), plan.Commands...), acceptance, nil
}

// verificationStartBinding 从持久化 started 事件读取证据绑定所需的观测与
// 变更序号。恢复续跑必须与 started 事件取同一值，否则证据主体版本会与计划
// 漂移而被任务侧拒绝；缺失或身份不符时失败关闭。
func verificationStartBinding(events []domain.Event, turnID domain.TurnID, verificationID string) (string, uint64, error) {
	for index := len(events) - 1; index >= 0; index-- {
		event := events[index]
		if event.Type != domain.EventVerificationStarted || event.TurnID == nil || *event.TurnID != turnID {
			continue
		}
		var payload struct {
			VerificationID       string `json:"verification_id"`
			LastMutationSeq      uint64 `json:"last_mutation_seq"`
			WorkspaceObservation string `json:"workspace_observation"`
		}
		if json.Unmarshal(event.Payload, &payload) != nil || payload.VerificationID != verificationID {
			continue
		}
		return payload.WorkspaceObservation, payload.LastMutationSeq, nil
	}
	return "", 0, errors.New("verification start binding not found for persisted verification")
}

// fingerprintVerificationCommands 为验证命令序列计算稳定摘要，用于在无制品
// 存储时检测恢复配置漂移，并校验制品内计划未被替换。
func fingerprintVerificationCommands(commands []VerificationCommand) (string, error) {
	projection := make([]contract.VerificationCommandSpec, 0, len(commands))
	for _, command := range commands {
		projection = append(projection, contract.VerificationCommandSpec{ID: command.ID, Arguments: command.Arguments})
	}
	return contract.FingerprintVerificationCommands(projection)
}

// FingerprintVerificationCommands 返回冻结验证命令序列的规范化稳定摘要，
// 供应用层能力清单与事件侧指纹比对共用同一算法。
func FingerprintVerificationCommands(commands []VerificationCommand) (string, error) {
	return fingerprintVerificationCommands(commands)
}

// validateVerificationCommands 拒绝无法安全重放的冻结命令。
func validateVerificationCommands(commands []VerificationCommand) error {
	for index, command := range commands {
		if strings.TrimSpace(command.ID) == "" || !json.Valid(command.Arguments) {
			return fmt.Errorf("verification command %d is incomplete", index)
		}
	}
	return nil
}

// verificationCommand 返回冻结计划中的指定命令。
func (loop *Loop) verificationCommand(verificationID string, planRef *contract.Ref, commandsFingerprint string, index int) (VerificationCommand, error) {
	commands, _, err := loop.verificationCommands(verificationID, planRef, commandsFingerprint)
	if err != nil {
		return VerificationCommand{}, err
	}
	if index < 0 || index >= len(commands) {
		return VerificationCommand{}, errors.New("verification command index does not match frozen plan")
	}
	return commands[index], nil
}

// finishAutomaticVerification 在同一模型响应的所有工具调用成功结束且有补丁写入后，
// 执行冻结 verifier；通过时直接完成，失败时保留既有证据并返回给下一模型轮次。
func (loop *Loop) finishAutomaticVerification(ctx context.Context, projection *domain.RunProjection, input RunInput, turnID domain.TurnID) (Result, string, error) {
	if err := loop.runVerification(ctx, projection, input, turnID); err != nil {
		var persistence *verificationPersistenceError
		if errors.As(err, &persistence) {
			return Result{RunID: input.RunID}, "", err
		}
		if errors.Is(err, ports.ErrWaitingReconcile) {
			return Result{RunID: input.RunID}, "", err
		}
		if ctx.Err() != nil {
			result, cancellationErr := loop.persistCancellation(ctx, projection, input, &turnID)
			return result, "", cancellationErr
		}
		var waiting *ports.WaitingApprovalError
		if errors.As(err, &waiting) {
			return Result{RunID: input.RunID}, "", waiting
		}
		var budget *ports.BudgetExceededError
		if errors.As(err, &budget) {
			result, budgetErr := loop.persistBudgetExceeded(ctx, projection, input, budget.Dimension)
			return result, "", budgetErr
		}
		var guard *ports.LoopGuardExceededError
		if errors.As(err, &guard) {
			return Result{RunID: input.RunID}, "", loop.persistLoopGuardExceeded(ctx, projection, input, guard.Reason)
		}
		var verificationFailure *ports.VerificationFailureError
		if errors.As(err, &verificationFailure) {
			return Result{RunID: input.RunID}, verificationFailure.Feedback, nil
		}
		result, failureErr := loop.failCurrentTurn(ctx, projection, input, turnID, err)
		return result, "", failureErr
	}
	result, completionErr := loop.completeAutomaticVerification(ctx, projection, input, turnID)
	return result, "", completionErr
}

// completeAutomaticVerification 以明确标记的运行时结论关闭已通过自动验证的运行，
// 不将空工具调用响应伪装为模型最终文本。
func (loop *Loop) completeAutomaticVerification(ctx context.Context, projection *domain.RunProjection, input RunInput, turnID domain.TurnID) (Result, error) {
	response := loop.completionResponse(*projection)
	if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventTurnClosed, TurnID: &turnID, Payload: mustJSON(domain.TurnClosedPayload{Outcome: "final"})}); err != nil {
		return Result{RunID: input.RunID}, err
	}
	if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventRunCompleted, Payload: mustJSON(domain.RunCompletedPayload{FinalResponse: response})}); err != nil {
		return Result{RunID: input.RunID}, err
	}
	return Result{RunID: input.RunID, Response: response}, nil
}

// completionResponse 返回已持久化的模型最终消息；自动验证没有模型最终文本时，
// 返回可辨识的 Cairn 运行时结论。
func (loop *Loop) completionResponse(projection domain.RunProjection) string {
	if strings.TrimSpace(projection.LastAssistantMessage) != "" {
		return projection.LastAssistantMessage
	}
	return automaticVerificationResponse
}
