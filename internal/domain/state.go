// [INPUT]: 已校验的事件链与运行草稿。
// [OUTPUT]: 运行投影、草稿检查、重放和生命周期判断。
// [POS]: 单一事件转换入口，不访问宿主资源。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"time"
)

// RunState 表示一次 Agent 运行在回放状态机中的生命周期阶段。
type RunState string

const (
	RunCreated    RunState = "created"
	RunRunning    RunState = "running"
	RunCancelling RunState = "cancelling"
	RunCompleted  RunState = "completed"
	RunFailed     RunState = "failed"
	RunCancelled  RunState = "cancelled"
)

// RunProjection 是由事件序列重放得到的当前运行状态与恢复依据。
type RunProjection struct {
	ID                            RunID
	Task                          string
	Workspace                     string
	WorkspaceHash                 string
	ConfigFingerprint             string         `json:"config_fingerprint,omitempty"`
	Build                         *BuildIdentity `json:"build,omitempty"`
	SessionID                     string
	PrevRunID                     RunID
	ParentRunID                   RunID
	ForkSource                    *SessionForkSource
	CreatedAt                     time.Time
	UpdatedAt                     time.Time
	WorkspaceObservation          string
	State                         RunState
	LastSeq                       uint64
	CurrentTurn                   *TurnID
	LastAssistantMessage          string
	VerificationSucceeded         bool
	LastVerificationSeq           uint64
	LastMutationSeq               uint64
	LastContextCompactSeq         uint64
	ContextCompactedThrough       uint64
	PendingManualCompactionSeq    uint64                  `json:"pending_manual_compaction_seq,omitempty"`
	PendingManualCompactionAnchor ContextCompactionAnchor `json:"-"`
	PendingContextCompactionRange ContextCompactionRange  `json:"-"`
	ContextRangeCheckpointSeq     uint64                  `json:"context_range_checkpoint_seq,omitempty"`
	ContextRangeStart             uint64                  `json:"-"`
	PendingApproval               *PendingApproval
	PendingOperation              *PendingOperation
	unfinishedVerification        *TurnID
	unfinishedVerificationID      string
	boundedApprovalMediaV1        string
	boundedApprovalUsedV1         bool
	boundedApprovalExpiresAtV1    time.Time
	operationFingerprints         map[OperationID]string
	reconciledFingerprints        map[string]struct{}
	operations                    map[OperationID]*operationRecord
	contextMerges                 map[string]contextMergeState
	contextPins                   map[string]ContextPinRecord
	// Children 记录父子运行身份与子任务结果投影；不改变父 run 终态。
	Children map[string]SubagentRecord
}

// SubagentRecord 是子智能体运行的只读投影。
type SubagentRecord struct {
	ChildRunID string
	State      string
	Outcome    string
}

// ValidateDraft 在不改变当前投影的前提下校验一条待追加事件的 payload 与状态迁移。
// 它让调用方能够在写入不可变 Journal 之前拒绝非法事件，避免留下不可回放的日志。
func (projection RunProjection) ValidateDraft(draft EventDraft) error {
	event, err := NewEvent(draft, projection.LastSeq+1, GenesisHash)
	if err != nil {
		return err
	}
	if err := validatePayload(event.Type, event.Payload); err != nil {
		return fmt.Errorf("event payload: %w", err)
	}
	if event.Type == EventOperationStarted {
		var payload struct {
			SideEffectClass *string `json:"side_effect_class"`
		}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return fmt.Errorf("decode operation_started draft: %w", err)
		}
		if payload.SideEffectClass == nil || !oneOf(*payload.SideEffectClass, "none", "workspace", "process") {
			return errors.New("operation_started draft requires a valid side_effect_class")
		}
	}
	if event.Type == EventRunCancelRequested {
		var payload struct {
			ExpectedTerminal *string `json:"expected_terminal"`
		}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return fmt.Errorf("decode run_cancel_requested draft: %w", err)
		}
		if payload.ExpectedTerminal == nil || !oneOf(*payload.ExpectedTerminal, "failed", "cancelled") {
			return errors.New("run_cancel_requested draft requires a valid expected_terminal")
		}
	}
	candidate := projection.clone()
	return candidate.Apply(event)
}

// clone 复制投影及其内部可变映射，供写前校验模拟状态迁移使用。
func (projection RunProjection) clone() RunProjection {
	copyTurn := func(source *TurnID) *TurnID {
		if source == nil {
			return nil
		}
		value := *source
		return &value
	}
	copyApproval := func(source *PendingApproval) *PendingApproval {
		if source == nil {
			return nil
		}
		value := *source
		return &value
	}
	copyOperation := func(source *PendingOperation) *PendingOperation {
		if source == nil {
			return nil
		}
		value := *source
		return &value
	}
	copyBuild := func(source *BuildIdentity) *BuildIdentity {
		if source == nil {
			return nil
		}
		value := *source
		return &value
	}
	copyForkSource := func(source *SessionForkSource) *SessionForkSource {
		if source == nil {
			return nil
		}
		value := *source
		return &value
	}
	candidate := projection
	candidate.contextMerges = maps.Clone(projection.contextMerges)
	candidate.contextPins = maps.Clone(projection.contextPins)
	if projection.Children != nil {
		candidate.Children = make(map[string]SubagentRecord, len(projection.Children))
		for id, record := range projection.Children {
			candidate.Children[id] = record
		}
	}
	candidate.CurrentTurn = copyTurn(projection.CurrentTurn)
	candidate.PendingApproval = copyApproval(projection.PendingApproval)
	candidate.PendingOperation = copyOperation(projection.PendingOperation)
	candidate.unfinishedVerification = copyTurn(projection.unfinishedVerification)
	candidate.Build = copyBuild(projection.Build)
	candidate.ForkSource = copyForkSource(projection.ForkSource)
	if projection.operationFingerprints != nil {
		candidate.operationFingerprints = make(map[OperationID]string, len(projection.operationFingerprints))
		for id, fingerprint := range projection.operationFingerprints {
			candidate.operationFingerprints[id] = fingerprint
		}
	}
	if projection.reconciledFingerprints != nil {
		candidate.reconciledFingerprints = make(map[string]struct{}, len(projection.reconciledFingerprints))
		for fingerprint := range projection.reconciledFingerprints {
			candidate.reconciledFingerprints[fingerprint] = struct{}{}
		}
	}
	if projection.operations != nil {
		candidate.operations = make(map[OperationID]*operationRecord, len(projection.operations))
		for id, record := range projection.operations {
			copyRecord := *record
			candidate.operations[id] = &copyRecord
		}
	}
	return candidate
}

// Replay 先校验哈希链，再按顺序应用事件得到运行投影。
func Replay(events []Event) (RunProjection, error) {
	if err := VerifyChain(events); err != nil {
		return RunProjection{}, err
	}
	var projection RunProjection
	for _, event := range events {
		if err := projection.Apply(event); err != nil {
			return RunProjection{}, err
		}
	}
	return projection, nil
}

// Apply 将单个合法事件应用到投影，并拒绝非法状态迁移。
func (projection *RunProjection) Apply(event Event) error {
	if event.Seq != projection.LastSeq+1 {
		return fmt.Errorf("apply event sequence %d after %d", event.Seq, projection.LastSeq)
	}
	if projection.ID != "" && event.RunID != projection.ID {
		return fmt.Errorf("event run id %q does not match projection run id %q", event.RunID, projection.ID)
	}
	if projection.ID != "" && event.WorkspaceHash != projection.WorkspaceHash {
		return fmt.Errorf("event workspace hash %q does not match projection workspace hash %q", event.WorkspaceHash, projection.WorkspaceHash)
	}
	switch event.Type {
	case EventRunCreated:
		if projection.ID != "" || event.Seq != 1 {
			return fmt.Errorf("run_created must be the first event")
		}
		var payload RunCreatedPayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return fmt.Errorf("decode run_created payload: %w", err)
		}
		if err := payload.Build.Validate(); err != nil {
			return err
		}
		projection.boundedApprovalMediaV1 = BoundedApprovalCreatedMediaV1(event)
		projection.ID = event.RunID
		projection.Task = payload.Task
		projection.Workspace = payload.Workspace
		projection.WorkspaceHash = event.WorkspaceHash
		projection.ConfigFingerprint = payload.ConfigFingerprint
		projection.SessionID = payload.SessionID
		projection.PrevRunID = payload.PrevRunID
		projection.ParentRunID = payload.ParentRunID
		if payload.ForkSource != nil {
			source := *payload.ForkSource
			projection.ForkSource = &source
		}
		projection.CreatedAt = event.OccurredAt
		if payload.Build != nil {
			build := *payload.Build
			projection.Build = &build
		}
		projection.State = RunCreated
	case EventRunStarted:
		if projection.State != RunCreated {
			return fmt.Errorf("run_started from %s", projection.State)
		}
		projection.State = RunRunning
	case EventRunResumed:
		if projection.boundedApprovalUsedV1 && !event.OccurredAt.Before(projection.boundedApprovalExpiresAtV1) {
			return errors.New("bounded resume after grant expiry")
		}
		if projection.State != RunRunning || projection.PendingApproval != nil || hasInFlightOperation(projection) {
			return fmt.Errorf("run_resumed from %s", projection.State)
		}
		var payload struct {
			Invocation           string `json:"invocation"`
			FromSeq              uint64 `json:"from_seq"`
			WorkspaceObservation string `json:"workspace_observation"`
		}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return fmt.Errorf("decode run_resumed payload: %w", err)
		}
		if payload.Invocation == "" || payload.WorkspaceObservation == "" || payload.FromSeq >= event.Seq {
			return errors.New("run_resumed payload is incomplete")
		}
		projection.WorkspaceObservation = payload.WorkspaceObservation
	case EventTurnOpened:
		if projection.State != RunRunning || event.TurnID == nil || projection.CurrentTurn != nil {
			return fmt.Errorf("turn_opened is not legal for run state %s", projection.State)
		}
		turnID := *event.TurnID
		projection.CurrentTurn = &turnID
	case EventTurnClosed:
		if (projection.State != RunRunning && projection.State != RunCancelling) || event.TurnID == nil || projection.CurrentTurn == nil || *event.TurnID != *projection.CurrentTurn || projection.PendingApproval != nil || hasInFlightOperation(projection) {
			return fmt.Errorf("turn_closed does not match current turn")
		}
		var payload TurnClosedPayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return fmt.Errorf("decode turn_closed payload: %w", err)
		}
		if payload.Outcome != "continue" && payload.Outcome != "final" && payload.Outcome != "failed" && payload.Outcome != "cancelled" {
			return fmt.Errorf("turn_closed has invalid outcome %q", payload.Outcome)
		}
		if payload.Outcome == "continue" || payload.Outcome == "final" {
			for operationID, record := range projection.operations {
				if record.turnID == *event.TurnID && record.requiresToolResult && record.state == operationTerminal && !record.toolResultAppended {
					return fmt.Errorf("turn_closed leaves tool result for operation %s unappended", operationID)
				}
			}
		}
		projection.CurrentTurn = nil
	case EventToolCallProposed, EventVerificationCommandProposed:
		if projection.State != RunRunning || event.TurnID == nil || projection.CurrentTurn == nil || *event.TurnID != *projection.CurrentTurn || event.OperationID == nil {
			return fmt.Errorf("%s requires the current running turn and operation id", event.Type)
		}
		if projection.operations == nil {
			projection.operations = make(map[OperationID]*operationRecord)
		}
		if _, exists := projection.operations[*event.OperationID]; exists {
			return fmt.Errorf("operation %s was proposed more than once", *event.OperationID)
		}
		projection.operations[*event.OperationID] = &operationRecord{state: operationProposed, turnID: *event.TurnID, requiresToolResult: event.Type == EventToolCallProposed}
		if projection.boundedApprovalMediaV1 != "" {
			projection.operations[*event.OperationID].boundedProposalV1 = boundedApprovalProposalFromEventV1(event)
		}
	case EventAssistantMessageAppended:
		if projection.State != RunRunning || event.TurnID == nil || projection.CurrentTurn == nil || *event.TurnID != *projection.CurrentTurn {
			return fmt.Errorf("assistant_message_appended requires the current running turn")
		}
		var payload AssistantMessagePayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return fmt.Errorf("decode assistant message: %w", err)
		}
		projection.LastAssistantMessage = payload.Text
	case EventVerificationFinished:
		var payload VerificationFinishedPayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return fmt.Errorf("decode verification result: %w", err)
		}
		matchesVerification := projection.unfinishedVerification == nil ||
			(projection.unfinishedVerificationID == "" || payload.VerificationID == "" || payload.VerificationID == projection.unfinishedVerificationID)
		activeTurn := event.TurnID != nil && projection.CurrentTurn != nil &&
			*event.TurnID == *projection.CurrentTurn && matchesVerification
		closedUnfinishedTurn := event.TurnID != nil && projection.CurrentTurn == nil &&
			projection.unfinishedVerification != nil && *event.TurnID == *projection.unfinishedVerification &&
			matchesVerification
		if (projection.State != RunRunning && projection.State != RunCancelling) || (!activeTurn && !closedUnfinishedTurn) {
			return fmt.Errorf("verification_finished requires the current running turn or its unfinished closed verification")
		}
		projection.VerificationSucceeded = payload.OK
		projection.LastVerificationSeq = event.Seq
		projection.unfinishedVerification = nil
		projection.unfinishedVerificationID = ""
	case EventContextPinAdded, EventContextPinRemoved:
		if err := projection.applyContextPin(event); err != nil {
			return err
		}
	case EventContextCompactionRequested, EventContextCompactionSkipped:
		if err := projection.applyContextCompactionControl(event); err != nil {
			return err
		}
	case EventContextRangeCompactionRequested, EventContextRangeCompacted:
		if err := projection.applyContextRangeCompaction(event); err != nil {
			return err
		}
	case EventContextCompacted:
		if projection.State != RunRunning || projection.CurrentTurn != nil || projection.PendingApproval != nil || hasInFlightOperation(projection) {
			return fmt.Errorf("context_compacted is not legal for run state %s", projection.State)
		}
		var payload ContextCompactedPayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return fmt.Errorf("decode context compacted payload: %w", err)
		}
		if payload.ThroughSeq == 0 || payload.ThroughSeq >= event.Seq || payload.Summary == "" || payload.EstimatedTokensBefore < 1 || payload.EstimatedTokensAfter < 1 || payload.EstimatedTokensAfter > payload.EstimatedTokensBefore || payload.Strategy == "" {
			return errors.New("context_compacted payload is incomplete")
		}
		// 证据字段"出现即必须合法"：版本不超过当前摘要格式版本，枚举取值
		// 受限，计数非负；缺省（旧事件）不参与校验。
		if payload.SummaryVersion < 0 || payload.SummaryVersion > ContextSummaryVersion {
			return fmt.Errorf("context_compacted summary_version %d is unsupported", payload.SummaryVersion)
		}
		if err := validateContextCompactionTrigger(payload.Trigger, payload.RequestSeq); err != nil {
			return err
		}
		if payload.UnitsSource != "" && payload.UnitsSource != ContextUnitsSourceEstimateBytesDiv2 {
			return fmt.Errorf("context_compacted units_source %q is unsupported", payload.UnitsSource)
		}
		if payload.LastProviderPromptTokens < 0 {
			return errors.New("context_compacted last_provider_prompt_tokens must not be negative")
		}
		// v1 摘要格式不保留任何完整轮次；声明非空 retained 清单即是矛盾证据。
		if payload.SummaryVersion == ContextSummaryVersion && len(payload.RetainedTurnIDs) != 0 {
			return errors.New("context_compacted summary v1 must not retain full turns")
		}
		if projection.ContextRangeStart != 0 && payload.ThroughSeq >= projection.ContextRangeStart {
			return errors.New("prefix checkpoint overlaps the preserved range checkpoint")
		}
		if payload.RequestSeq != 0 {
			if projection.PendingContextCompactionRange.First.CloseSeq != 0 {
				return errors.New("prefix checkpoint cannot satisfy a range request")
			}
			anchor := projection.PendingManualCompactionAnchor
			if anchor.ThroughSeq != 0 && anchor.ThroughSeq != payload.ThroughSeq {
				return errors.New("selective compaction checkpoint differs from the requested cut")
			}
			if anchor.ThroughSeq == 0 && payload.RequestSeq > payload.ThroughSeq {
				return errors.New("manual compaction checkpoint precedes its request")
			}
			if err := projection.finishManualCompaction(payload.RequestSeq, event.Seq); err != nil {
				return err
			}
		}
		projection.LastContextCompactSeq = event.Seq
		projection.ContextCompactedThrough = payload.ThroughSeq
	case EventOperationStarted:
		if projection.State != RunRunning {
			return fmt.Errorf("operation_started is not legal for run state %s", projection.State)
		}
		if event.OperationID == nil {
			return fmt.Errorf("operation_started requires operation id")
		}
		record, exists := projection.operations[*event.OperationID]
		if !exists || record.state != operationAuthorized {
			return fmt.Errorf("operation_started requires an authorized proposal")
		}
		var payload struct {
			ToolName        string `json:"tool_name"`
			SideEffectClass string `json:"side_effect_class"`
			MutationBarrier bool   `json:"mutation_barrier"`
			PlannedPath     string `json:"planned_path"`
			PlannedBefore   string `json:"planned_before"`
			PlannedAfter    string `json:"planned_after"`
			OwnerPID        int    `json:"owner_pid"`
			OwnerScope      string `json:"owner_scope"`
		}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return fmt.Errorf("decode operation start: %w", err)
		}
		sideEffect := payload.SideEffectClass == "workspace" || payload.SideEffectClass == "process"
		if record.boundedGrantedV1 {
			if !event.OccurredAt.Before(record.boundedGrantExpiresAtV1) {
				return errors.New("bounded start after grant expiry")
			}
			q := record.boundedProposalV1
			h := sha256.Sum256([]byte("fixture-result\n"))
			marker := "sha256:" + hex.EncodeToString(h[:])
			switch q.tool {
			case "apply_patch":
				if payload.ToolName != q.tool || payload.SideEffectClass != "workspace" || payload.MutationBarrier || payload.PlannedPath != "answer.txt" || payload.PlannedBefore != "absent" || payload.PlannedAfter != marker {
					return errors.New("bounded Writer start differs from grant")
				}
			case "exec_command":
				if payload.ToolName != q.tool || payload.SideEffectClass != "process" || payload.MutationBarrier || payload.PlannedPath != "" || payload.PlannedBefore != "" || payload.PlannedAfter != "" {
					return errors.New("bounded Program start differs from grant")
				}
			default:
				return errors.New("invalid bounded start")
			}
		}
		if projection.boundedApprovalMediaV1 != "" && sideEffect && !record.boundedGrantedV1 {
			return errors.New("bounded mode side effect requires bound approval")
		}
		// 只读操作（none）可并发 started；副作用操作仍保持单飞行。副作用启动
		// 要求当前无任何已 started 操作，只读启动要求无副作用飞行中。
		if sideEffect {
			if projection.PendingOperation != nil {
				return fmt.Errorf("operation_started is not legal while a side-effect operation is pending")
			}
			if hasStartedOperation(projection) {
				return fmt.Errorf("operation_started side-effect requires no in-flight operations")
			}
		} else if projection.PendingOperation != nil {
			return fmt.Errorf("operation_started is not legal for run state %s", projection.State)
		}
		if payload.SideEffectClass == "workspace" || (payload.SideEffectClass == "process" && payload.MutationBarrier) {
			projection.LastMutationSeq = event.Seq
		}
		if sideEffect {
			projection.PendingOperation = &PendingOperation{
				StartedEventHash: event.EventHash, Owner: OperationProcessOwner{PID: payload.OwnerPID, Scope: payload.OwnerScope},
				ID: *event.OperationID, ToolName: payload.ToolName, SideEffectClass: payload.SideEffectClass, MutationBarrier: payload.MutationBarrier,
				PlannedPath: payload.PlannedPath, PlannedBefore: payload.PlannedBefore, PlannedAfter: payload.PlannedAfter,
			}
		}
		record.toolName = payload.ToolName
		record.sideEffectClass = payload.SideEffectClass
		record.state = operationStarted
	case EventPolicyDecided:
		if event.OperationID == nil {
			return fmt.Errorf("policy_decided requires operation id")
		}
		record, exists := projection.operations[*event.OperationID]
		if !exists {
			return fmt.Errorf("policy_decided requires a proposed operation")
		}
		var payload struct {
			Effect      string `json:"effect"`
			Fingerprint string `json:"fingerprint"`
			Rule        string `json:"rule"`
		}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return fmt.Errorf("decode policy decision: %w", err)
		}
		if record.boundedGrantedV1 {
			if !event.OccurredAt.Before(record.boundedGrantExpiresAtV1) {
				return errors.New("bounded policy after grant expiry")
			}
			if payload.Effect != "allow" || payload.Rule != BoundedApprovalPolicyRuleV1 || payload.Fingerprint != projection.operationFingerprints[*event.OperationID] {
				return errors.New("bound policy source mismatch")
			}
		} else if payload.Rule == BoundedApprovalPolicyRuleV1 {
			return errors.New("bounded allow requires bound grant")
		}
		if payload.Fingerprint != "" {
			if projection.operationFingerprints == nil {
				projection.operationFingerprints = make(map[OperationID]string)
			}
			projection.operationFingerprints[*event.OperationID] = payload.Fingerprint
		}
		switch payload.Effect {
		case "allow":
			if record.state != operationProposed && record.state != operationApprovalGranted {
				return fmt.Errorf("policy allow requires a proposed or approved operation")
			}
			record.state = operationAuthorized
		case "ask":
			if record.state != operationProposed {
				return fmt.Errorf("policy ask requires a proposed operation")
			}
			record.state = operationAwaitingApprove
		case "deny":
			if record.state != operationProposed {
				return fmt.Errorf("policy deny requires a proposed operation")
			}
			record.state = operationDenied
		default:
			return fmt.Errorf("policy_decided has invalid effect %q", payload.Effect)
		}
	case EventOperationSucceeded, EventOperationFailed, EventOperationCancelled:
		if event.OperationID == nil {
			return fmt.Errorf("operation terminal event requires operation id")
		}
		record, exists := projection.operations[*event.OperationID]
		if !exists || record == nil {
			return fmt.Errorf("%s requires a proposed operation", event.Type)
		}
		failedBeforeStart := event.Type == EventOperationFailed &&
			(record.state == operationDenied || record.state == operationApprovalGranted || record.state == operationAuthorized)
		if record.state != operationStarted && !failedBeforeStart {
			return fmt.Errorf("%s requires a started operation or a pre-start failure decision", event.Type)
		}
		record.state = operationTerminal
		if projection.PendingOperation != nil && projection.PendingOperation.ID == *event.OperationID {
			projection.PendingOperation = nil
		}
	case EventOperationReconciled:
		if event.OperationID == nil || projection.PendingOperation == nil || projection.PendingOperation.ID != *event.OperationID {
			return fmt.Errorf("operation_reconciled requires the pending operation")
		}
		record, exists := projection.operations[*event.OperationID]
		if !exists || record.state != operationStarted {
			return fmt.Errorf("operation_reconciled requires a started operation")
		}
		if fingerprint := projection.operationFingerprints[*event.OperationID]; fingerprint != "" {
			if projection.reconciledFingerprints == nil {
				projection.reconciledFingerprints = make(map[string]struct{})
			}
			projection.reconciledFingerprints[fingerprint] = struct{}{}
		}
		projection.PendingOperation = nil
		record.state = operationTerminal
	case EventApprovalRequested:
		if projection.State != RunRunning || projection.PendingApproval != nil {
			return fmt.Errorf("approval_requested is not legal for run state %s", projection.State)
		}
		if event.OperationID == nil {
			return fmt.Errorf("approval_requested requires operation id")
		}
		record, exists := projection.operations[*event.OperationID]
		if !exists || record.state != operationAwaitingApprove {
			return fmt.Errorf("approval_requested requires an ask decision")
		}
		var payload struct {
			Fingerprint string `json:"fingerprint"`
			Summary     string `json:"summary"`
		}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return fmt.Errorf("decode approval request: %w", err)
		}
		projection.PendingApproval = &PendingApproval{OperationID: *event.OperationID, Fingerprint: payload.Fingerprint, Summary: payload.Summary}
		if projection.boundedApprovalMediaV1 != "" {
			record.boundedAskSequenceV1 = event.Seq
			record.boundedAskHashV1 = event.EventHash
		}
	case EventApprovalGrantedBoundedV1:
		if projection.boundedApprovalMediaV1 == "" || projection.boundedApprovalUsedV1 || event.OperationID == nil || event.TurnID == nil || projection.PendingApproval == nil || projection.PendingApproval.OperationID != *event.OperationID || projection.CurrentTurn == nil || *projection.CurrentTurn != *event.TurnID {
			return errors.New("bounded approval requires sole dedicated pending Ask")
		}
		record, exists := projection.operations[*event.OperationID]
		var p BoundedApprovalGrantedPayloadV1
		if !exists || record.state != operationAwaitingApprove || json.Unmarshal(event.Payload, &p) != nil || p.Validate() != nil || !event.OccurredAt.Before(p.GrantExpiresAt) {
			return errors.New("invalid current bounded approval")
		}
		q := record.boundedProposalV1
		if p.Fingerprint != projection.PendingApproval.Fingerprint || p.Fingerprint != projection.operationFingerprints[*event.OperationID] || p.ConfigFingerprint != projection.ConfigFingerprint || p.RunAskSequence != record.boundedAskSequenceV1 || p.RunAskEventHash != record.boundedAskHashV1 || event.Seq != p.RunAskSequence+1 ||
			p.ToolName != q.tool || p.ArgumentsSHA256 != q.argsHash || p.ArgumentsBytes != q.argsBytes || p.VerificationID != q.verificationID || p.PlanSHA256 != q.planSHA || p.CommandIndex != q.commandIndex ||
			(p.SlotIndex == 1 && projection.boundedApprovalMediaV1 != BoundedApprovalRunMediaV1) || (p.SlotIndex == 2 && projection.boundedApprovalMediaV1 != BoundedApprovalProgramMediaV1) {
			return errors.New("bounded approval differs from original Ask")
		}
		projection.PendingApproval = nil
		projection.boundedApprovalUsedV1 = true
		projection.boundedApprovalExpiresAtV1 = p.GrantExpiresAt
		record.boundedGrantedV1 = true
		record.boundedGrantExpiresAtV1 = p.GrantExpiresAt
		record.state = operationApprovalGranted
	case EventApprovalGranted, EventApprovalDenied:
		if event.Type == EventApprovalGranted && projection.boundedApprovalMediaV1 != "" {
			return errors.New("dedicated bounded mode cannot use ordinary approval")
		}
		if event.OperationID == nil || projection.PendingApproval == nil || projection.PendingApproval.OperationID != *event.OperationID {
			return fmt.Errorf("%s does not match a pending approval", event.Type)
		}
		record, exists := projection.operations[*event.OperationID]
		if !exists || record.state != operationAwaitingApprove {
			return fmt.Errorf("%s requires an operation waiting for approval", event.Type)
		}
		var payload struct {
			Fingerprint string `json:"fingerprint"`
		}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return fmt.Errorf("decode approval result: %w", err)
		}
		if payload.Fingerprint == "" || payload.Fingerprint != projection.PendingApproval.Fingerprint {
			return fmt.Errorf("approval fingerprint does not match pending operation")
		}
		projection.PendingApproval = nil
		if event.Type == EventApprovalGranted {
			record.state = operationApprovalGranted
		} else {
			record.state = operationDenied
		}
	case EventToolResultAppended:
		if event.OperationID == nil {
			return fmt.Errorf("tool_result_appended requires operation id")
		}
		record, exists := projection.operations[*event.OperationID]
		if !exists || record.state != operationTerminal || record.toolResultAppended {
			return fmt.Errorf("tool_result_appended requires one terminal operation result")
		}
		record.toolResultAppended = true
	case EventRunCancelRequested:
		if projection.State != RunCreated && projection.State != RunRunning {
			return fmt.Errorf("run_cancel_requested from %s", projection.State)
		}
		projection.State = RunCancelling
	case EventRunCompleted:
		// ADR-0017：完成的结构前置是"验证已收束"——验证事件存在且覆盖最后
		// 变更；验证是否成功不影响完成合法性，完成可信等级由
		// contract.CompletionTrusted 依据 VerificationSucceeded 分离判定。
		if projection.State != RunRunning || projection.CurrentTurn != nil || projection.PendingApproval != nil || hasInFlightOperation(projection) || projection.LastVerificationSeq == 0 || (projection.LastMutationSeq != 0 && projection.LastVerificationSeq <= projection.LastMutationSeq) {
			return fmt.Errorf("run_completed without a closed verification")
		}
		projection.State = RunCompleted
	case EventRunFailed:
		// 终态事件只允许一次：completed/cancelled 为不相容终态，failed 自身
		// 也不得重复进入；created/running/cancelling 是合法失败起点
		//（Abort 可中止未启动的 run，预算耗尽先经 cancel_requested 进入 cancelling）。
		if projection.State == RunCompleted || projection.State == RunCancelled || projection.State == RunFailed || projection.PendingApproval != nil || hasInFlightOperation(projection) {
			return fmt.Errorf("run_failed from terminal state %s", projection.State)
		}
		projection.State = RunFailed
	case EventRunCancelled:
		if projection.State != RunCancelling || projection.CurrentTurn != nil || projection.PendingApproval != nil || hasInFlightOperation(projection) {
			return fmt.Errorf("run_cancelled from terminal state %s", projection.State)
		}
		projection.State = RunCancelled
	case EventModelRequestStarted, EventModelResponseFinished, EventModelRequestFailed:
		// 模型遥测事件只补充审计证据，不改变投影状态；负载合法性由写入路径的
		// 封闭 payload schema 与哈希链保证，恢复逻辑直接按事件流读取。
	case EventVerificationStarted:
		// verification_started 的观察摘要是最近一次 verifier 视图；它不参与终态
		// 判定，却让 inspect 能解释验证时看到的工作区而无需重新扫描或写入状态。
		var payload struct {
			VerificationID       string `json:"verification_id"`
			WorkspaceObservation string `json:"workspace_observation"`
		}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return fmt.Errorf("decode verification start: %w", err)
		}
		if event.TurnID != nil {
			turnID := *event.TurnID
			projection.unfinishedVerification = &turnID
			projection.unfinishedVerificationID = payload.VerificationID
		}
		if payload.WorkspaceObservation != "" {
			projection.WorkspaceObservation = payload.WorkspaceObservation
		}
	case EventVerificationFeedbackAppended:
		// 验证反馈仅补充模型上下文；终态判定只依赖 verification_finished。
	case EventSubagentDelegated, EventSubagentCompleted:
		// 父子运行身份与结果记录；不改变父 run 终态，只更新子任务投影。
		if projection.Children == nil {
			projection.Children = map[string]SubagentRecord{}
		}
		var payload struct {
			ChildRunID string `json:"child_run_id"`
			Outcome    string `json:"outcome"`
		}
		if json.Unmarshal(event.Payload, &payload) == nil && payload.ChildRunID != "" {
			record := projection.Children[payload.ChildRunID]
			record.ChildRunID = payload.ChildRunID
			if event.Type == EventSubagentDelegated {
				record.State = "delegated"
			} else {
				record.State = "completed"
				record.Outcome = payload.Outcome
			}
			projection.Children[payload.ChildRunID] = record
		}
	case EventSteeringInputSubmitted, EventSteeringInputConsumed:
		// 安全点 steering 输入/消费只补充审计证据与模型上下文，不改变运行终态；
		// 幂等标识与内容引用由 payload schema 保证，恢复按事件流重放。
		if projection.State != RunRunning {
			return fmt.Errorf("%s is not legal for run state %s", event.Type, projection.State)
		}
		if err := projection.applyContextMerge(event); err != nil {
			return err
		}
	case EventQueueInputSubmitted, EventQueueInputConsumed, EventQueueInputCancelled:
		// 队列事件属于 workspace 级 queue 命名空间，不得混入 run 链。
		return fmt.Errorf("%s must not appear in a run event chain", event.Type)
	default:
		return fmt.Errorf("unhandled event type %q", event.Type)
	}
	projection.LastSeq = event.Seq
	projection.UpdatedAt = event.OccurredAt
	return nil
}

// Terminal 报告运行是否已经进入不可继续的终态。
func (projection RunProjection) Terminal() bool {
	return projection.State == RunCompleted || projection.State == RunFailed || projection.State == RunCancelled
}

// Cancelling 报告运行是否处于收尾取消中：已请求终止但仍有未关闭轮次或待决操作。
func (projection RunProjection) Cancelling() bool {
	return projection.State == RunCancelling
}

// RequiresFreshApproval 在同一指纹曾因不确定副作用被对账后返回 true；
// 回放历史绝不能再次授予执行权限。
func (projection RunProjection) RequiresFreshApproval(fingerprint string) bool {
	_, exists := projection.reconciledFingerprints[fingerprint]
	return fingerprint != "" && exists
}

// Phase 返回对外可见的恢复阶段；悬而未决的副作用操作不会在回放后被静默重试。
func (projection RunProjection) Phase() string {
	if projection.PendingOperation != nil && (projection.PendingOperation.SideEffectClass == "workspace" || projection.PendingOperation.SideEffectClass == "process") {
		return "waiting_reconcile"
	}
	if projection.PendingApproval != nil {
		return "waiting_approval"
	}
	return string(projection.State)
}
