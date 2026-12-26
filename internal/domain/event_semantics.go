// [INPUT]: 已通过形状校验的事件类型与载荷。
// [OUTPUT]: 逐事件核对类型、证据关系与取值范围。
// [POS]: 创建和回放共用，不推断存储状态。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// validatePayloadSemantics 对事件执行强类型和业务语义校验；可选证据字段只在
// 出现时校验，以保持历史事件可回放。不按版本拆分实现。
func validatePayloadSemantics(eventType EventType, raw json.RawMessage, object map[string]json.RawMessage) error {
	switch eventType {
	case EventRunCreated:
		var payload struct {
			Task                   string             `json:"task"`
			TaskRef                json.RawMessage    `json:"task_ref"`
			Workspace              string             `json:"workspace"`
			WorkspaceHash          *string            `json:"workspace_hash"`
			ConfigRef              json.RawMessage    `json:"config_ref"`
			ConfigFingerprint      *string            `json:"config_fingerprint"`
			Build                  *BuildIdentity     `json:"build"`
			Budget                 json.RawMessage    `json:"budget"`
			SessionID              *string            `json:"session_id"`
			PrevRunID              *string            `json:"prev_run_id"`
			ParentRunID            *string            `json:"parent_run_id,omitempty"`
			PriorContextRef        json.RawMessage    `json:"prior_context_ref"`
			ProjectInstructionsRef json.RawMessage    `json:"project_instructions_ref"`
			ForkSource             *SessionForkSource `json:"fork_source"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return fmt.Errorf("decode run_created payload semantics: %w", err)
		}
		if err := requirePayloadFields(eventType, object, "task", "workspace"); err != nil {
			return err
		}
		if strings.TrimSpace(payload.Task) == "" || strings.TrimSpace(payload.Workspace) == "" {
			return fmt.Errorf("%s task and workspace must not be empty", eventType)
		}
		if err := validateOptionalPayloadDigest(eventType, "workspace_hash", payload.WorkspaceHash); err != nil {
			return err
		}
		if err := validateOptionalPayloadDigest(eventType, "config_fingerprint", payload.ConfigFingerprint); err != nil {
			return err
		}
		if payload.Build != nil && payload.Build.Fingerprint != "" {
			if err := validateDigest(payload.Build.Fingerprint); err != nil {
				return fmt.Errorf("%s build fingerprint: %w", eventType, err)
			}
		}
		for _, field := range []string{"task_ref", "config_ref", "budget", "prior_context_ref", "project_instructions_ref"} {
			if err := validateOptionalPayloadObject(eventType, object, field); err != nil {
				return err
			}
		}
		// 受限 Agent 必须带有可核对的工作流归属。缺省保持旧事件；显式零或 null 不得解除限制。
		if rawLimit, present := object["workflow_max_model_requests"]; present {
			var limit uint64
			if json.Unmarshal(rawLimit, &limit) != nil || limit == 0 {
				return fmt.Errorf("%s requires a positive workflow model request limit", eventType)
			}
			if err := validateRequiredPayloadObject(eventType, object, "task_ref"); err != nil {
				return err
			}
		}
		// fork_source 与 prev_run_id 互斥：跨会话来源边只允许出现在新分支根，
		// 不得用跨 session 的 prev_run_id 冒充分支。
		if payload.ForkSource != nil && payload.PrevRunID != nil && strings.TrimSpace(*payload.PrevRunID) != "" {
			return fmt.Errorf("%s fork_source is mutually exclusive with prev_run_id", eventType)
		}
		if err := validateSessionForkSource(eventType, object, payload.ForkSource); err != nil {
			return err
		}
	case EventRunStarted:
		for _, field := range []string{"invocation", "invocation_id"} {
			if _, err := validateOptionalPayloadString(eventType, object, field, false); err != nil {
				return err
			}
		}
	case EventRunResumed:
		var payload struct {
			Invocation           *string `json:"invocation"`
			InvocationID         *string `json:"invocation_id"`
			FromSeq              *uint64 `json:"from_seq"`
			WorkspaceObservation *string `json:"workspace_observation"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return fmt.Errorf("decode run_resumed payload semantics: %w", err)
		}
		if err := requirePayloadFields(eventType, object, "invocation", "from_seq", "workspace_observation"); err != nil {
			return err
		}
		if payload.Invocation == nil || strings.TrimSpace(*payload.Invocation) == "" || payload.FromSeq == nil || *payload.FromSeq == 0 {
			return fmt.Errorf("%s invocation and from_seq must be non-empty", eventType)
		}
		if err := validateOptionalPayloadDigest(eventType, "workspace_observation", payload.WorkspaceObservation); err != nil {
			return err
		}
		if _, err := validateOptionalPayloadString(eventType, object, "invocation_id", false); err != nil {
			return err
		}
	case EventRunCancelRequested:
		cause, err := validateRequiredPayloadString(eventType, object, "cause", false)
		if err != nil {
			return err
		}
		expectedTerminal, err := validateOptionalPayloadString(eventType, object, "expected_terminal", false)
		if err != nil {
			return err
		}
		if expectedTerminal != nil && !oneOf(*expectedTerminal, "failed", "cancelled") {
			return fmt.Errorf("%s has invalid expected_terminal %q", eventType, *expectedTerminal)
		}
		if err := validateOptionalBudgetDimension(eventType, object); err != nil {
			return err
		}
		budgetDimension, err := validateOptionalPayloadString(eventType, object, "budget_dimension", false)
		if err != nil {
			return err
		}
		if expectedTerminal != nil {
			switch *expectedTerminal {
			case "cancelled":
				if cause == "budget_exhausted" || budgetDimension != nil {
					return fmt.Errorf("%s cancelled terminal must not carry budget exhaustion fields", eventType)
				}
			case "failed":
				if cause != "budget_exhausted" || budgetDimension == nil {
					return fmt.Errorf("%s failed terminal requires budget_exhausted cause and budget_dimension", eventType)
				}
			}
		}
	case EventRunFailed:
		if err := requireAnyPayloadField(eventType, object, "error", "error_class", "reason", "reason_ref", "budget_dimension"); err != nil {
			return err
		}
		for _, field := range []string{"error", "error_class"} {
			if _, err := validateOptionalPayloadString(eventType, object, field, false); err != nil {
				return err
			}
		}
		if _, err := validateOptionalPayloadString(eventType, object, "reason", true); err != nil {
			return err
		}
		if err := validateOptionalPayloadObject(eventType, object, "reason_ref"); err != nil {
			return err
		}
		if err := validateOptionalBudgetDimension(eventType, object); err != nil {
			return err
		}
	case EventRunCancelled:
		if _, err := validateRequiredPayloadString(eventType, object, "cause", false); err != nil {
			return err
		}
		if err := validateOptionalPayloadObject(eventType, object, "evidence_ref"); err != nil {
			return err
		}
	case EventTurnOpened:
		for _, field := range []string{"turn", "turn_index"} {
			if _, err := validateOptionalPayloadInteger(eventType, object, field, 0); err != nil {
				return err
			}
		}
	case EventTurnClosed:
		var payload struct {
			Outcome             *string         `json:"outcome"`
			ModelResponseRef    json.RawMessage `json:"model_response_ref"`
			OperationSignature  *string         `json:"operation_signature"`
			ProgressFingerprint *string         `json:"progress_fingerprint"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return fmt.Errorf("decode turn_closed payload semantics: %w", err)
		}
		if payload.Outcome == nil {
			return fmt.Errorf("%s requires field %q", eventType, "outcome")
		}
		if !oneOf(*payload.Outcome, "continue", "final", "failed", "cancelled") {
			return fmt.Errorf("%s has invalid outcome %q", eventType, *payload.Outcome)
		}
		if err := validateOptionalPayloadObject(eventType, object, "model_response_ref"); err != nil {
			return err
		}
		if err := validateOptionalPayloadDigest(eventType, "operation_signature", payload.OperationSignature); err != nil {
			return err
		}
		if err := validateOptionalPayloadDigest(eventType, "progress_fingerprint", payload.ProgressFingerprint); err != nil {
			return err
		}
	case EventModelRequestStarted:
		var payload struct {
			Provider   *string         `json:"provider"`
			Model      *string         `json:"model"`
			RequestRef json.RawMessage `json:"request_ref"`
			RetryIndex *int            `json:"retry_index"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return fmt.Errorf("decode model_request_started payload semantics: %w", err)
		}
		if payload.Provider == nil || payload.Model == nil || strings.TrimSpace(*payload.Provider) == "" || strings.TrimSpace(*payload.Model) == "" {
			return fmt.Errorf("%s provider and model are required", eventType)
		}
		if payload.RetryIndex != nil && *payload.RetryIndex < 0 {
			return fmt.Errorf("%s retry_index must not be negative", eventType)
		}
		if err := validateOptionalPayloadObject(eventType, object, "request_ref"); err != nil {
			return err
		}
	case EventModelResponseFinished:
		if err := requireAnyPayloadField(eventType, object, "text", "tool_calls", "usage", "response_ref"); err != nil {
			return err
		}
		if _, err := validateOptionalPayloadString(eventType, object, "text", true); err != nil {
			return err
		}
		if rawCalls, exists := object["tool_calls"]; exists {
			var calls []struct {
				ID        *string         `json:"id"`
				Name      *string         `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if err := json.Unmarshal(rawCalls, &calls); err != nil || calls == nil {
				if err == nil {
					err = fmt.Errorf("value must be an array")
				}
				return fmt.Errorf("%s field %q: %w", eventType, "tool_calls", err)
			}
			seen := make(map[string]struct{}, len(calls))
			for index, call := range calls {
				if call.ID == nil || strings.TrimSpace(*call.ID) == "" || call.Name == nil || strings.TrimSpace(*call.Name) == "" {
					return fmt.Errorf("%s tool_calls[%d] requires non-empty id and name", eventType, index)
				}
				if _, duplicate := seen[*call.ID]; duplicate {
					return fmt.Errorf("%s tool_calls contains duplicate id %q", eventType, *call.ID)
				}
				seen[*call.ID] = struct{}{}
				if err := validateRawJSONObject(call.Arguments); err != nil {
					return fmt.Errorf("%s tool_calls[%d] arguments: %w", eventType, index, err)
				}
			}
		}
		if rawUsage, exists := object["usage"]; exists {
			if err := validateModelUsage(eventType, rawUsage); err != nil {
				return err
			}
		}
		if _, err := validateOptionalPayloadBool(eventType, object, "usage_estimated"); err != nil {
			return err
		}
		if _, err := validateOptionalPayloadString(eventType, object, "stop_reason", true); err != nil {
			return err
		}
		if err := validateOptionalPayloadObject(eventType, object, "response_ref"); err != nil {
			return err
		}
		if err := validateOptionalPayloadObject(eventType, object, "protocol_blocks_ref"); err != nil {
			return err
		}
		if _, err := validateOptionalPayloadInteger(eventType, object, "semantic_event_count", 0); err != nil {
			return err
		}
	case EventModelRequestFailed:
		if _, err := validateRequiredPayloadString(eventType, object, "error", false); err != nil {
			return err
		}
		if _, err := validateOptionalPayloadString(eventType, object, "error_class", false); err != nil {
			return err
		}
		if _, err := validateOptionalPayloadBool(eventType, object, "retryable"); err != nil {
			return err
		}
		if _, err := validateOptionalPayloadInteger(eventType, object, "semantic_event_count", 0); err != nil {
			return err
		}
		if err := validateOptionalPayloadObject(eventType, object, "reason_ref"); err != nil {
			return err
		}
	case EventToolCallProposed:
		if _, err := validateRequiredPayloadString(eventType, object, "call_id", false); err != nil {
			return err
		}
		if _, err := validateRequiredPayloadString(eventType, object, "tool_name", false); err != nil {
			return err
		}
		if err := validateRequiredPayloadObject(eventType, object, "arguments"); err != nil {
			return err
		}
		if _, err := validateOptionalPayloadString(eventType, object, "spec_version", false); err != nil {
			return err
		}
		if err := validateOptionalPayloadObject(eventType, object, "arguments_ref"); err != nil {
			return err
		}
		if err := validateOptionalPayloadDigestField(eventType, object, "fingerprint"); err != nil {
			return err
		}
	case EventVerificationCommandProposed:
		if _, err := validateRequiredPayloadString(eventType, object, "verification_id", false); err != nil {
			return err
		}
		if _, err := validateRequiredPayloadInteger(eventType, object, "command_index", 0); err != nil {
			return err
		}
		if err := validateRequiredPayloadObject(eventType, object, "arguments"); err != nil {
			return err
		}
		if _, err := validateOptionalPayloadString(eventType, object, "tool_name", false); err != nil {
			return err
		}
		for _, field := range []string{"arguments_ref", "plan_ref"} {
			if err := validateOptionalPayloadObject(eventType, object, field); err != nil {
				return err
			}
		}
		if err := validateOptionalPayloadDigestField(eventType, object, "fingerprint"); err != nil {
			return err
		}
	case EventPolicyDecided:
		var payload struct {
			Effect      *string `json:"effect"`
			Rule        *string `json:"rule"`
			RuleID      *string `json:"rule_id"`
			Fingerprint *string `json:"fingerprint"`
			Summary     *string `json:"summary"`
			Reason      *string `json:"reason"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return fmt.Errorf("decode policy_decided payload semantics: %w", err)
		}
		if payload.Effect == nil {
			return fmt.Errorf("%s requires field %q", eventType, "effect")
		}
		if !oneOf(*payload.Effect, "allow", "ask", "deny") {
			return fmt.Errorf("%s has invalid effect %q", eventType, *payload.Effect)
		}
		if err := validateOptionalPayloadDigest(eventType, "fingerprint", payload.Fingerprint); err != nil {
			return err
		}
		failureCode, err := validateOptionalPayloadString(eventType, object, "failure_code", false)
		if err != nil {
			return err
		}
		if err := validateOptionalPayloadObject(eventType, object, "failure_data"); err != nil {
			return err
		}
		if _, exists := object["failure_data"]; exists && failureCode == nil {
			return fmt.Errorf("%s field %q requires field %q", eventType, "failure_data", "failure_code")
		}
	case EventApprovalRequested:
		if err := validateRequiredPayloadDigest(eventType, object, "fingerprint"); err != nil {
			return err
		}
		if _, err := validateRequiredPayloadString(eventType, object, "summary", false); err != nil {
			return err
		}
		for _, field := range []string{"rule", "rule_id"} {
			if _, err := validateOptionalPayloadString(eventType, object, field, true); err != nil {
				return err
			}
		}
		if err := validateOptionalPayloadDigestField(eventType, object, "workspace_observation"); err != nil {
			return err
		}
	case EventApprovalGrantedBoundedV1:
		if len(object) != len(payloadSchemas[EventApprovalGrantedBoundedV1]) {
			return errors.New("incomplete bounded approval payload")
		}
		var p BoundedApprovalGrantedPayloadV1
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		return p.Validate()
	case EventApprovalGranted:
		if err := validateRequiredPayloadDigest(eventType, object, "fingerprint"); err != nil {
			return err
		}
		if _, err := validateOptionalPayloadString(eventType, object, "actor", false); err != nil {
			return err
		}
	case EventApprovalDenied:
		if err := validateRequiredPayloadDigest(eventType, object, "fingerprint"); err != nil {
			return err
		}
		for _, field := range []string{"actor", "reason", "stop_cause"} {
			if _, err := validateOptionalPayloadString(eventType, object, field, true); err != nil {
				return err
			}
		}
	case EventOperationStarted:
		var payload struct {
			ToolName         *string         `json:"tool_name"`
			Kind             *string         `json:"kind"`
			SideEffectClass  *string         `json:"side_effect_class"`
			MutationBarrier  *bool           `json:"mutation_barrier"`
			RequestRef       json.RawMessage `json:"request_ref"`
			PlannedPath      *string         `json:"planned_path"`
			PlannedBefore    *string         `json:"planned_before"`
			PlannedAfter     *string         `json:"planned_after"`
			PlannedBeforeRef json.RawMessage `json:"planned_before_ref"`
			OwnerPID         *int            `json:"owner_pid"`
			OwnerScope       *string         `json:"owner_scope"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return fmt.Errorf("decode operation_started payload semantics: %w", err)
		}
		if payload.ToolName == nil || strings.TrimSpace(*payload.ToolName) == "" {
			return fmt.Errorf("%s tool_name is required", eventType)
		}
		if payload.SideEffectClass != nil && !oneOf(*payload.SideEffectClass, "none", "workspace", "process") {
			return fmt.Errorf("%s has invalid side_effect_class %q", eventType, *payload.SideEffectClass)
		}
		_, hasOwnerPID := object["owner_pid"]
		_, hasOwnerScope := object["owner_scope"]
		if hasOwnerPID || hasOwnerScope {
			if *payload.ToolName != "exec_command" || payload.SideEffectClass == nil || *payload.SideEffectClass != "process" ||
				payload.OwnerPID == nil || *payload.OwnerPID <= 0 || *payload.OwnerPID > 1<<31-1 || payload.OwnerScope == nil {
				return fmt.Errorf("%s requires a valid host process owner for exec_command", eventType)
			}
			scope, ok := strings.CutPrefix(*payload.OwnerScope, "sha256:")
			if _, err := hex.DecodeString(scope); !ok || len(scope) != sha256.Size*2 || err != nil {
				return fmt.Errorf("%s owner_scope must be a SHA-256 digest", eventType)
			}
		}
		for _, field := range []string{"request_ref", "planned_before_ref"} {
			if err := validateOptionalPayloadObject(eventType, object, field); err != nil {
				return err
			}
		}
		for field, value := range map[string]*string{"planned_before": payload.PlannedBefore, "planned_after": payload.PlannedAfter} {
			if value != nil && *value != "absent" {
				if err := validateOptionalPayloadDigest(eventType, field, value); err != nil {
					return err
				}
			}
		}
	case EventOperationSucceeded, EventOperationFailed, EventOperationCancelled:
		resultOK, err := validateOperationTerminalPayload(eventType, object)
		if err != nil {
			return err
		}
		if resultOK != nil {
			if eventType == EventOperationSucceeded && !*resultOK {
				return fmt.Errorf("%s result must report ok=true", eventType)
			}
			if eventType != EventOperationSucceeded && *resultOK {
				return fmt.Errorf("%s result must report ok=false", eventType)
			}
		}
		if eventType == EventOperationFailed {
			if _, err := validateOptionalPayloadString(eventType, object, "error_class", false); err != nil {
				return err
			}
			if err := validateOptionalPayloadDigestField(eventType, object, "after_observation"); err != nil {
				return err
			}
		}
		if eventType == EventOperationCancelled {
			if _, err := validateOptionalPayloadString(eventType, object, "cause", true); err != nil {
				return err
			}
			if _, err := validateOptionalPayloadBool(eventType, object, "confirmed_stopped"); err != nil {
				return err
			}
		}
	case EventOperationReconciled:
		var payload struct {
			Verdict              *string         `json:"verdict"`
			Actor                *string         `json:"actor"`
			Note                 *string         `json:"note"`
			Evidence             *string         `json:"evidence"`
			EvidenceRef          json.RawMessage `json:"evidence_ref"`
			WorkspaceObservation *string         `json:"workspace_observation"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return fmt.Errorf("decode operation_reconciled payload semantics: %w", err)
		}
		if payload.Verdict == nil {
			return fmt.Errorf("%s requires field %q", eventType, "verdict")
		}
		if !oneOf(*payload.Verdict, "applied_success", "applied_failure", "not_applied", "abort_run") {
			return fmt.Errorf("%s has invalid verdict %q", eventType, *payload.Verdict)
		}
		if err := validateOptionalPayloadObject(eventType, object, "evidence_ref"); err != nil {
			return err
		}
		if err := validateOptionalPayloadDigest(eventType, "workspace_observation", payload.WorkspaceObservation); err != nil {
			return err
		}
	case EventToolResultAppended:
		if _, err := validateToolResultObject(eventType, object); err != nil {
			return err
		}
		if err := validateOptionalPayloadObject(eventType, object, "result_ref"); err != nil {
			return err
		}
		if _, err := validateOptionalPayloadBool(eventType, object, "is_error"); err != nil {
			return err
		}
	case EventAssistantMessageAppended:
		var payload struct {
			Text       *string         `json:"text"`
			MessageRef json.RawMessage `json:"message_ref"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return fmt.Errorf("decode assistant_message_appended payload semantics: %w", err)
		}
		if payload.Text == nil {
			return fmt.Errorf("%s requires field %q", eventType, "text")
		}
		if err := validateOptionalPayloadObject(eventType, object, "message_ref"); err != nil {
			return err
		}
	case EventVerificationFeedbackAppended:
		if _, err := validateRequiredPayloadString(eventType, object, "text", false); err != nil {
			return err
		}
	case EventContextPinAdded, EventContextPinRemoved:
		if _, err := decodeContextPin(eventType, raw); err != nil {
			return fmt.Errorf("%s payload: %w", eventType, err)
		}
	case EventContextCompactionRequested:
		if _, err := decodeContextCompactionAnchor(raw); err != nil {
			return err
		}
	case EventContextRangeCompactionRequested:
		if _, err := decodeContextRangeRequest(raw); err != nil {
			return err
		}
	case EventContextRangeCompacted:
		if _, err := DecodeContextRangeCompacted(raw); err != nil {
			return err
		}
	case EventContextCompactionSkipped:
		if _, err := validateContextCompactionSkip(raw); err != nil {
			return err
		}
	case EventContextCompacted:
		var payload struct {
			ThroughSeq               *uint64   `json:"through_seq"`
			Summary                  *string   `json:"summary"`
			EstimatedUnitsBefore     *int      `json:"estimated_units_before"`
			EstimatedUnitsAfter      *int      `json:"estimated_units_after"`
			Strategy                 *string   `json:"strategy"`
			SummaryVersion           *int      `json:"summary_version"`
			Trigger                  *string   `json:"trigger"`
			UnitsSource              *string   `json:"units_source"`
			LastProviderPromptTokens *int64    `json:"last_provider_prompt_tokens"`
			CompactedTurnIDs         *[]string `json:"compacted_turn_ids"`
			RetainedTurnIDs          *[]string `json:"retained_turn_ids"`
			RequestSeq               uint64    `json:"request_seq"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return fmt.Errorf("decode context_compacted payload semantics: %w", err)
		}
		if payload.ThroughSeq == nil || payload.Summary == nil || payload.EstimatedUnitsBefore == nil || payload.EstimatedUnitsAfter == nil || payload.Strategy == nil {
			return fmt.Errorf("%s required checkpoint fields are missing", eventType)
		}
		if *payload.ThroughSeq == 0 || strings.TrimSpace(*payload.Summary) == "" || *payload.EstimatedUnitsBefore < 1 || *payload.EstimatedUnitsAfter < 1 || *payload.EstimatedUnitsAfter > *payload.EstimatedUnitsBefore {
			return fmt.Errorf("%s checkpoint values are invalid", eventType)
		}
		if !oneOf(*payload.Strategy, "deterministic_journal_checkpoint_v4") {
			return fmt.Errorf("%s has invalid strategy %q", eventType, *payload.Strategy)
		}
		if payload.SummaryVersion != nil && (*payload.SummaryVersion < 0 || *payload.SummaryVersion > ContextSummaryVersion) {
			return fmt.Errorf("%s summary_version %d is unsupported", eventType, *payload.SummaryVersion)
		}
		trigger := ""
		if payload.Trigger != nil {
			trigger = *payload.Trigger
		}
		if err := validateContextCompactionTrigger(trigger, payload.RequestSeq); err != nil {
			return err
		}
		if payload.UnitsSource != nil && *payload.UnitsSource != ContextUnitsSourceEstimateBytesDiv2 {
			return fmt.Errorf("%s units_source %q is unsupported", eventType, *payload.UnitsSource)
		}
		if payload.LastProviderPromptTokens != nil && *payload.LastProviderPromptTokens < 0 {
			return fmt.Errorf("%s last_provider_prompt_tokens must not be negative", eventType)
		}
		if payload.SummaryVersion != nil && *payload.SummaryVersion == ContextSummaryVersion && payload.RetainedTurnIDs != nil && len(*payload.RetainedTurnIDs) != 0 {
			return fmt.Errorf("%s summary v1 must not retain full turns", eventType)
		}
	case EventVerificationStarted:
		var payload struct {
			VerificationID       *string         `json:"verification_id"`
			PlanRef              json.RawMessage `json:"plan_ref"`
			LastMutationSeq      *uint64         `json:"last_mutation_seq"`
			CommandsFingerprint  *string         `json:"commands_fingerprint"`
			WorkspaceObservation *string         `json:"workspace_observation"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return fmt.Errorf("decode verification_started payload semantics: %w", err)
		}
		if payload.VerificationID != nil && strings.TrimSpace(*payload.VerificationID) == "" {
			return fmt.Errorf("%s verification_id must not be empty", eventType)
		}
		if err := validateOptionalPayloadObject(eventType, object, "plan_ref"); err != nil {
			return err
		}
		if err := validateOptionalPayloadDigest(eventType, "commands_fingerprint", payload.CommandsFingerprint); err != nil {
			return err
		}
		if err := validateOptionalPayloadDigest(eventType, "workspace_observation", payload.WorkspaceObservation); err != nil {
			return err
		}
	case EventVerificationFinished:
		var payload struct {
			VerificationID       *string         `json:"verification_id"`
			OK                   *bool           `json:"ok"`
			EvidenceRef          json.RawMessage `json:"evidence_ref"`
			VerifiedMutationSeq  *uint64         `json:"verified_mutation_seq"`
			WorkspaceObservation *string         `json:"workspace_observation"`
			ResultFingerprint    *string         `json:"result_fingerprint"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return fmt.Errorf("decode verification_finished payload semantics: %w", err)
		}
		if payload.OK == nil {
			return fmt.Errorf("%s requires boolean field %q", eventType, "ok")
		}
		if payload.VerificationID != nil && strings.TrimSpace(*payload.VerificationID) == "" {
			return fmt.Errorf("%s verification_id must not be empty", eventType)
		}
		if err := validateOptionalPayloadObject(eventType, object, "evidence_ref"); err != nil {
			return err
		}
		if err := validateOptionalPayloadDigest(eventType, "workspace_observation", payload.WorkspaceObservation); err != nil {
			return err
		}
		if err := validateOptionalPayloadDigest(eventType, "result_fingerprint", payload.ResultFingerprint); err != nil {
			return err
		}
	case EventRunCompleted:
		var payload struct {
			FinalResponse    *string         `json:"final_response"`
			FinalResponseRef json.RawMessage `json:"final_response_ref"`
			VerificationSeq  *uint64         `json:"verification_seq"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return fmt.Errorf("decode run_completed payload semantics: %w", err)
		}
		if payload.FinalResponse == nil {
			return fmt.Errorf("%s requires string field %q", eventType, "final_response")
		}
		if err := validateOptionalPayloadObject(eventType, object, "final_response_ref"); err != nil {
			return err
		}
		if payload.VerificationSeq != nil && *payload.VerificationSeq == 0 {
			return fmt.Errorf("%s verification_seq must be positive when present", eventType)
		}
	case EventSubagentDelegated:
		var payload struct {
			ChildRunID *string `json:"child_run_id"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return fmt.Errorf("decode subagent_delegated payload semantics: %w", err)
		}
		if payload.ChildRunID == nil || strings.TrimSpace(*payload.ChildRunID) == "" {
			return fmt.Errorf("%s child_run_id must not be empty", eventType)
		}
	case EventSubagentCompleted:
		var payload struct {
			ChildRunID *string `json:"child_run_id"`
			Outcome    *string `json:"outcome"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return fmt.Errorf("decode subagent_completed payload semantics: %w", err)
		}
		if payload.ChildRunID == nil || strings.TrimSpace(*payload.ChildRunID) == "" {
			return fmt.Errorf("%s child_run_id must not be empty", eventType)
		}
		if payload.Outcome == nil || strings.TrimSpace(*payload.Outcome) == "" {
			return fmt.Errorf("%s outcome must not be empty", eventType)
		}
	case EventSteeringInputSubmitted:
		var payload struct {
			InputID    *string         `json:"input_id"`
			ContentRef json.RawMessage `json:"content_ref"`
			Kind       *string         `json:"kind"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return fmt.Errorf("decode steering_input_submitted payload semantics: %w", err)
		}
		if payload.InputID == nil || strings.TrimSpace(*payload.InputID) == "" {
			return fmt.Errorf("%s input_id must not be empty", eventType)
		}
		if err := validateOptionalPayloadObject(eventType, object, "content_ref"); err != nil {
			return err
		}
		if payload.Kind != nil && !oneOf(*payload.Kind, "steer", "subagent_result", ContextMergeKind) {
			return fmt.Errorf("%s kind %q is invalid", eventType, *payload.Kind)
		}
		if payload.Kind != nil && *payload.Kind == ContextMergeKind {
			return validateContextMergePayload(eventType, raw)
		}
		if _, exists := object["merge_source"]; exists {
			return fmt.Errorf("merge_source requires context_merge")
		}
	case EventSteeringInputConsumed:
		var payload struct {
			InputID    *string         `json:"input_id"`
			ContentRef json.RawMessage `json:"content_ref"`
			Outcome    *string         `json:"outcome"`
			Kind       *string         `json:"kind"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return fmt.Errorf("decode steering_input_consumed payload semantics: %w", err)
		}
		if payload.InputID == nil || strings.TrimSpace(*payload.InputID) == "" {
			return fmt.Errorf("%s input_id must not be empty", eventType)
		}
		if err := validateOptionalPayloadObject(eventType, object, "content_ref"); err != nil {
			return err
		}
		if payload.Outcome == nil || !oneOf(*payload.Outcome, "applied", "rejected") {
			return fmt.Errorf("%s outcome must be applied or rejected", eventType)
		}
		if payload.Kind != nil && !oneOf(*payload.Kind, "steer", "subagent_result", ContextMergeKind) {
			return fmt.Errorf("%s kind %q is invalid", eventType, *payload.Kind)
		}
		if payload.Kind != nil && *payload.Kind == ContextMergeKind {
			return validateContextMergePayload(eventType, raw)
		}
	case EventQueueInputSubmitted:
		var payload struct {
			InputID    *string         `json:"input_id"`
			ContentRef json.RawMessage `json:"content_ref"`
			Kind       *string         `json:"kind"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return fmt.Errorf("decode queue_input_submitted payload semantics: %w", err)
		}
		if payload.InputID == nil || strings.TrimSpace(*payload.InputID) == "" {
			return fmt.Errorf("%s input_id must not be empty", eventType)
		}
		if err := validateOptionalPayloadObject(eventType, object, "content_ref"); err != nil {
			return err
		}
		if payload.Kind != nil && !oneOf(*payload.Kind, "next_task") {
			return fmt.Errorf("%s kind %q is invalid", eventType, *payload.Kind)
		}
	case EventQueueInputConsumed:
		var payload struct {
			InputID     *string         `json:"input_id"`
			ContentRef  json.RawMessage `json:"content_ref"`
			Outcome     *string         `json:"outcome"`
			TargetRunID *string         `json:"target_run_id"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return fmt.Errorf("decode queue_input_consumed payload semantics: %w", err)
		}
		if payload.InputID == nil || strings.TrimSpace(*payload.InputID) == "" {
			return fmt.Errorf("%s input_id must not be empty", eventType)
		}
		if err := validateOptionalPayloadObject(eventType, object, "content_ref"); err != nil {
			return err
		}
		if payload.Outcome == nil || !oneOf(*payload.Outcome, "linked") {
			return fmt.Errorf("%s outcome must be linked", eventType)
		}
		if payload.TargetRunID == nil || strings.TrimSpace(*payload.TargetRunID) == "" {
			return fmt.Errorf("%s target_run_id must not be empty", eventType)
		}
	case EventQueueInputCancelled:
		var payload struct {
			InputID *string `json:"input_id"`
			Reason  *string `json:"reason"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return fmt.Errorf("decode queue_input_cancelled payload semantics: %w", err)
		}
		if payload.InputID == nil || strings.TrimSpace(*payload.InputID) == "" {
			return fmt.Errorf("%s input_id must not be empty", eventType)
		}
		if payload.Reason == nil || strings.TrimSpace(*payload.Reason) == "" {
			return fmt.Errorf("%s reason must not be empty", eventType)
		}
	default:
		return fmt.Errorf("event type %q has no payload semantic validator", eventType)
	}
	return nil
}
