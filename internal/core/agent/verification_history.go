// [INPUT]: 验证、审批和操作事件。
// [OUTPUT]: 完整与未闭合验证记录、操作索引和参数比对。
// [POS]: 只读历史，不能重派命令。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

// completedVerificationOutcome 描述当前轮次已经落盘的验证结果及可选反馈。
type completedVerificationOutcome struct {
	OK        bool
	CommandID string
	Feedback  string
}

// completedVerificationForTurn 返回同一轮次最新的验证完成事实；只消费该完成
// 事件之后的反馈，避免旧验证失败污染后续成功验证。
func completedVerificationForTurn(events []domain.Event, turnID domain.TurnID) (completedVerificationOutcome, bool, error) {
	finishedIndex := -1
	var outcome completedVerificationOutcome
	for index := len(events) - 1; index >= 0; index-- {
		event := events[index]
		if event.Type != domain.EventVerificationFinished || event.TurnID == nil || *event.TurnID != turnID {
			continue
		}
		var payload domain.VerificationFinishedPayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return completedVerificationOutcome{}, false, fmt.Errorf("decode verification_finished payload: %w", err)
		}
		outcome.OK = payload.OK
		finishedIndex = index
		break
	}
	if finishedIndex < 0 {
		return completedVerificationOutcome{}, false, nil
	}
	for index := finishedIndex + 1; index < len(events); index++ {
		event := events[index]
		if event.Type != domain.EventVerificationFeedbackAppended || event.TurnID == nil || *event.TurnID != turnID {
			continue
		}
		var payload struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return completedVerificationOutcome{}, false, fmt.Errorf("decode verification feedback: %w", err)
		}
		outcome.Feedback = payload.Text
	}
	return outcome, true, nil
}

// incompleteVerificationRecord 保存最近一次尚无 finished 事件的验证计划。
type incompleteVerificationRecord struct {
	turnID               domain.TurnID
	startIndex           int
	verificationID       string
	planRef              *contract.Ref
	commandsFingerprint  string
	lastMutationSeq      uint64
	workspaceObservation string
}

// latestIncompleteVerification 按事件顺序配对 started/finished；旧 finished 未带
// verification_id 时仍关闭同轮次最近一次验证。
func latestIncompleteVerification(events []domain.Event) (incompleteVerificationRecord, bool, error) {
	var active *incompleteVerificationRecord
	for index, event := range events {
		switch event.Type {
		case domain.EventVerificationStarted:
			if event.TurnID == nil {
				continue
			}
			var payload struct {
				VerificationID       string        `json:"verification_id"`
				PlanRef              *contract.Ref `json:"plan_ref"`
				CommandsFingerprint  string        `json:"commands_fingerprint"`
				LastMutationSeq      uint64        `json:"last_mutation_seq"`
				WorkspaceObservation string        `json:"workspace_observation"`
			}
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				return incompleteVerificationRecord{}, false, fmt.Errorf("decode verification_started payload: %w", err)
			}
			active = &incompleteVerificationRecord{
				turnID:               *event.TurnID,
				startIndex:           index,
				verificationID:       payload.VerificationID,
				planRef:              payload.PlanRef,
				commandsFingerprint:  payload.CommandsFingerprint,
				lastMutationSeq:      payload.LastMutationSeq,
				workspaceObservation: payload.WorkspaceObservation,
			}
		case domain.EventVerificationFinished:
			if active == nil || event.TurnID == nil || *event.TurnID != active.turnID {
				continue
			}
			var payload domain.VerificationFinishedPayload
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				return incompleteVerificationRecord{}, false, fmt.Errorf("decode verification_finished payload: %w", err)
			}
			if payload.VerificationID == "" || active.verificationID == "" || payload.VerificationID == active.verificationID {
				active = nil
			}
		}
	}
	if active == nil {
		return incompleteVerificationRecord{}, false, nil
	}
	return *active, true, nil
}

// verificationOperationRecord 关联冻结命令提议与其既有操作终态。
type verificationOperationRecord struct {
	operationID         domain.OperationID
	proposal            verificationProposalPayload
	terminal            domain.Event
	approvalFingerprint string
	policyFingerprint   string
	policySummary       string
	policyAsked         bool
	approvalRequested   bool
	hasResult           bool
	authorized          bool
	policyAuthorized    bool
	started             bool
	policyDenied        bool
}

// verificationOperations 返回未完成验证中按 command_index 排列的命令记录。
func verificationOperations(events []domain.Event, verification incompleteVerificationRecord) ([]verificationOperationRecord, error) {
	records := make(map[domain.OperationID]*verificationOperationRecord)
	maxIndex := -1
	for index := verification.startIndex + 1; index < len(events); index++ {
		event := events[index]
		if event.OperationID == nil || event.TurnID == nil || *event.TurnID != verification.turnID {
			continue
		}
		operationID := *event.OperationID
		switch event.Type {
		case domain.EventVerificationCommandProposed:
			var payload verificationProposalPayload
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				return nil, fmt.Errorf("decode verification command proposal: %w", err)
			}
			if verification.verificationID != "" && payload.VerificationID != verification.verificationID {
				continue
			}
			if payload.CommandIndex < 0 {
				return nil, errors.New("verification command index must not be negative")
			}
			copyRecord := &verificationOperationRecord{operationID: operationID, proposal: payload}
			records[operationID] = copyRecord
			if payload.CommandIndex > maxIndex {
				maxIndex = payload.CommandIndex
			}
		case domain.EventPolicyDecided:
			record, found := records[operationID]
			if !found {
				continue
			}
			var payload policyDecisionPayload
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				return nil, fmt.Errorf("decode verification policy decision: %w", err)
			}
			record.policyFingerprint = payload.Fingerprint
			record.policySummary = payload.Summary
			switch payload.Effect {
			case string(AuthorizationAllow):
				record.authorized = true
				record.policyAuthorized = true
			case string(AuthorizationAsk):
				record.policyAsked = true
			case string(AuthorizationDeny):
				record.policyDenied = true
			}
		case domain.EventApprovalRequested:
			if record, found := records[operationID]; found {
				record.approvalRequested = true
			}
		case domain.EventApprovalGranted, domain.EventApprovalGrantedBoundedV1:
			record, found := records[operationID]
			if !found {
				continue
			}
			var payload struct {
				Fingerprint string `json:"fingerprint"`
			}
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				return nil, fmt.Errorf("decode verification approval grant: %w", err)
			}
			record.approvalFingerprint = payload.Fingerprint
			record.authorized = true
		case domain.EventOperationStarted:
			if record, found := records[operationID]; found {
				record.started = true
			}
		case domain.EventOperationSucceeded, domain.EventOperationFailed, domain.EventOperationCancelled, domain.EventOperationReconciled:
			if record, found := records[operationID]; found {
				record.terminal = event
				record.hasResult = true
			}
		}
	}
	if maxIndex < 0 {
		return nil, nil
	}
	ordered := make([]verificationOperationRecord, maxIndex+1)
	seen := make([]bool, maxIndex+1)
	for _, record := range records {
		commandIndex := record.proposal.CommandIndex
		if seen[commandIndex] {
			return nil, fmt.Errorf("verification command index %d was proposed more than once", commandIndex)
		}
		ordered[commandIndex] = *record
		seen[commandIndex] = true
	}
	for index, exists := range seen {
		if !exists {
			return nil, fmt.Errorf("verification command index %d is missing before a later proposal", index)
		}
	}
	return ordered, nil
}

// verificationTerminalResult 将验证操作终态归一化为结果与成功标志。
func verificationTerminalResult(event domain.Event) (contract.ToolResult, bool, error) {
	if event.Type == domain.EventOperationReconciled {
		var payload struct {
			Verdict string `json:"verdict"`
			Note    string `json:"note"`
		}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return contract.ToolResult{}, false, fmt.Errorf("decode operation_reconciled payload: %w", err)
		}
		switch payload.Verdict {
		case "applied_success":
			result := contract.ToolResult{OK: true, Code: "reconciled_applied_success", Preview: payload.Note}
			return result, true, nil
		case "applied_failure", "not_applied", "abort_run":
			result := contract.ToolResult{OK: false, Code: "reconciled_" + payload.Verdict, Preview: payload.Note}
			return result, false, nil
		default:
			return contract.ToolResult{}, false, fmt.Errorf("operation_reconciled has invalid verdict %q", payload.Verdict)
		}
	}
	result, err := toolResultFromOperationTerminal(event)
	if err != nil {
		return contract.ToolResult{}, false, err
	}
	return result, event.Type == domain.EventOperationSucceeded && result.OK, nil
}

// verificationCancellationCause 从未启动验证的失败终态中提取结构化取消原因；
// 仅 user_interrupt 可接管运行终态，普通验证失败不能由文本或失败码推断为取消。
func verificationCancellationCause(event domain.Event) (string, bool, error) {
	if event.Type != domain.EventOperationFailed {
		return "", false, nil
	}
	var payload struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return "", false, fmt.Errorf("decode verification cancellation operation: %w", err)
	}
	if len(payload.Result) == 0 || string(payload.Result) == "null" {
		return "", false, nil
	}
	var result contract.ToolResult
	if err := json.Unmarshal(payload.Result, &result); err != nil {
		return "", false, fmt.Errorf("decode verification cancellation result: %w", err)
	}
	if len(result.Data) == 0 || string(result.Data) == "null" {
		return "", false, nil
	}
	var data struct {
		StopCause string `json:"stop_cause"`
	}
	if err := json.Unmarshal(result.Data, &data); err != nil {
		return "", false, fmt.Errorf("decode verification cancellation data: %w", err)
	}
	if data.StopCause != "user_interrupt" {
		return "", false, nil
	}
	return data.StopCause, true, nil
}

// hasRecoverableTerminalGap 报告取消处理前必须优先补齐的既有终态证据。
func hasRecoverableTerminalGap(events []domain.Event) bool {
	repairs, err := PendingUnstartedOperationRepairs(events)
	if err != nil || len(repairs) != 0 {
		return true
	}
	type toolRecord struct {
		terminal bool
		result   bool
	}
	toolsByOperation := make(map[domain.OperationID]*toolRecord)
	for _, event := range events {
		if event.OperationID == nil {
			continue
		}
		operationID := *event.OperationID
		switch event.Type {
		case domain.EventToolCallProposed:
			toolsByOperation[operationID] = &toolRecord{}
		case domain.EventOperationSucceeded, domain.EventOperationFailed, domain.EventOperationCancelled, domain.EventOperationReconciled:
			if record, found := toolsByOperation[operationID]; found {
				record.terminal = true
			}
		case domain.EventToolResultAppended:
			if record, found := toolsByOperation[operationID]; found {
				record.result = true
			}
		}
	}
	for _, record := range toolsByOperation {
		if record.terminal && !record.result {
			return true
		}
	}
	verification, found, err := latestIncompleteVerification(events)
	if err != nil || !found {
		return err != nil
	}
	operations, err := verificationOperations(events, verification)
	if err != nil {
		return true
	}
	for _, operation := range operations {
		if operation.authorized && !operation.started && !operation.hasResult {
			return true
		}
		if operation.hasResult && operation.terminal.Type != domain.EventOperationCancelled {
			return true
		}
	}
	return false
}

// persistedVerificationCommandsFingerprint 返回当前验证计划在 started 事件中
// 持久化的命令摘要；制品引用存在时允许旧事件缺省摘要。
func persistedVerificationCommandsFingerprint(events []domain.Event, turnID domain.TurnID, verificationID string) (string, error) {
	for index := len(events) - 1; index >= 0; index-- {
		event := events[index]
		if event.Type != domain.EventVerificationStarted || event.TurnID == nil || *event.TurnID != turnID {
			continue
		}
		var payload struct {
			VerificationID      string `json:"verification_id"`
			CommandsFingerprint string `json:"commands_fingerprint"`
		}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return "", fmt.Errorf("decode verification_started payload: %w", err)
		}
		if verificationID != "" && payload.VerificationID != "" && payload.VerificationID != verificationID {
			continue
		}
		return payload.CommandsFingerprint, nil
	}
	return "", errors.New("verification proposal has no matching started event")
}

// equalVerificationArguments 对合法 JSON 参数做空白无关的字节比较，确保执行
// 的命令仍与已持久化提议一致。
func equalVerificationArguments(proposed json.RawMessage, command json.RawMessage) bool {
	var proposedCompact bytes.Buffer
	if err := json.Compact(&proposedCompact, proposed); err != nil {
		return false
	}
	var commandCompact bytes.Buffer
	if err := json.Compact(&commandCompact, command); err != nil {
		return false
	}
	return bytes.Equal(proposedCompact.Bytes(), commandCompact.Bytes())
}
