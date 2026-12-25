// [INPUT]: 已重放的 Task V2 领取、实际 Run Journal 及冻结制品。
// [OUTPUT]: 核对 Run 与原任务、工作流、宿主、领取及配置的精确双向归属；Program 另冻结独立脚本。
// [POS]: 只读核验证据；创建锚点存在不表示已派发，不恢复或产生运行权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/runtime/artifact"
)

// taskParallelV2RunLink 保留每个真实 Run 的独立反向归属与冻结预算。
type taskParallelV2RunLink struct {
	PlanMode           string      `json:"plan_mode"`
	TaskID             string      `json:"task_id"`
	WorkflowID         workflow.ID `json:"workflow_id"`
	StepID             string      `json:"step_id"`
	Attempt            int         `json:"attempt"`
	ClaimEventHash     string      `json:"claim_event_hash"`
	GoalSequenceDigest string      `json:"goal_sequence_digest"`
	ReviewedPlanDigest string      `json:"reviewed_plan_digest"`
	DefinitionSHA256   string      `json:"definition_sha256"`
	HostLaunchSHA256   string      `json:"host_launch_sha256"`
	WorkspaceHash      string      `json:"workspace_hash"`
	ConfigFingerprint  string      `json:"config_fingerprint"`
	CreationEventID    string      `json:"creation_event_id"`
	SessionID          string      `json:"session_id"`
	MaxModelRequests   uint64      `json:"max_model_requests"`
	TotalModelRequests uint64      `json:"total_model_requests"`
}

// taskParallelEvidenceDigestV2 使用同一规范 SHA-256 字符串记录原字节。
func taskParallelEvidenceDigestV2(raw []byte) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
}

// expectedTaskParallelRunLinkV2 从精确领取和冻结定义派生唯一归属，不接受调用者自报额度。
func expectedTaskParallelRunLinkV2(stateDir string, s *workflow.TaskParallelSnapshotV2, n workflow.TaskParallelNodeV2) (taskParallelV2RunLink, error) {
	return expectedTaskParallelExecutionLinkV1(stateDir, taskParallelExecutionStateFromV2(s), n)
}

// expectedTaskParallelExecutionLinkV1 核共享真实领取，保留原实际模式；调用者另选择准确世代媒体。
func expectedTaskParallelExecutionLinkV1(stateDir string, s *taskParallelExecutionStateV1, n workflow.TaskParallelNodeV2) (taskParallelV2RunLink, error) {
	if stateDir == "" || !s.valid() || n.Claim == nil ||
		n.ClaimEventHash == "" || n.Claim.StepID != n.ID || n.Claim.Attempt != 1 {
		return taskParallelV2RunLink{}, fmt.Errorf("%w: task parallel V2 run claim missing", ErrStateCorrupt)
	}
	found := false
	for _, node := range s.Nodes {
		if node.ID == n.ID && reflect.DeepEqual(node, n) {
			found = true
			break
		}
	}
	if !found {
		return taskParallelV2RunLink{}, fmt.Errorf("%w: task parallel V2 claim differs from original projection", ErrStateCorrupt)
	}
	def, err := readWorkflowDefinitionArtifact(stateDir, s.WorkspaceHash, s.Created.Definition)
	if err != nil {
		return taskParallelV2RunLink{}, err
	}
	if def.ValidateTaskParallelV2() != nil || def.Verification.Digest != s.Created.AcceptanceDigest {
		return taskParallelV2RunLink{}, fmt.Errorf("%w: task parallel V2 definition binding mismatch", ErrStateCorrupt)
	}
	return taskParallelV2RunLink{
		PlanMode: s.Created.PlanMode, TaskID: s.Created.TaskID, WorkflowID: s.WorkflowID,
		StepID: n.ID, Attempt: n.Claim.Attempt, ClaimEventHash: n.ClaimEventHash,
		GoalSequenceDigest: s.Created.GoalSequenceDigest, ReviewedPlanDigest: s.Created.ReviewedPlanDigest,
		DefinitionSHA256: s.Created.Definition.Artifact.SHA256, HostLaunchSHA256: s.Created.HostLaunch.LaunchSHA256,
		WorkspaceHash: s.WorkspaceHash, ConfigFingerprint: n.Claim.ConfigFingerprint,
		CreationEventID: n.Claim.CreationEventID, SessionID: n.Claim.SessionID,
		MaxModelRequests: n.Claim.Allowance, TotalModelRequests: def.MaxModelRequests,
	}, nil
}

// taskParallelProgramPlanMediaTypeV2 独立于旧脚本媒体，普通 Run 控制不得借此恢复或回退至模型。
const taskParallelProgramPlanMediaTypeV2 = "application/vnd.cairn.task-parallel-program-v2+json"

// taskParallelProgramPlanV2 在同一创建制品内封闭实际 Program 的逐 Run 归属和冻结脚本。
// 旧 workflowScriptPlan 类型和旧媒体字节保持不变。
type taskParallelProgramPlanV2 struct {
	Link   taskParallelV2RunLink `json:"link"`
	Script workflowScriptPlan    `json:"script"`
}

// expectedTaskParallelProgramPlanV2 只从原领取及保存定义派生 Program 脚本，拒绝任意 argv、标准或版本来源。
func expectedTaskParallelProgramPlanV2(stateDir string, s *workflow.TaskParallelSnapshotV2, n workflow.TaskParallelNodeV2) (taskParallelProgramPlanV2, error) {
	return expectedTaskParallelExecutionProgramV1(stateDir, taskParallelExecutionStateFromV2(s), n)
}

// expectedTaskParallelExecutionProgramV1 共享原冻结脚本正文，批次另有专属媒体与链接。
func expectedTaskParallelExecutionProgramV1(stateDir string, s *taskParallelExecutionStateV1, n workflow.TaskParallelNodeV2) (taskParallelProgramPlanV2, error) {
	link, err := expectedTaskParallelExecutionLinkV1(stateDir, s, n)
	if err != nil {
		return taskParallelProgramPlanV2{}, err
	}
	if n.ID != "program" || n.Kind != workflow.StepKindVerify || link.MaxModelRequests != 0 || n.ClaimObservation == "" {
		return taskParallelProgramPlanV2{}, fmt.Errorf("%w: task parallel V2 program claim mismatch", ErrStateCorrupt)
	}
	def, err := readWorkflowDefinitionArtifact(stateDir, s.WorkspaceHash, s.Created.Definition)
	if err != nil {
		return taskParallelProgramPlanV2{}, err
	}
	if def.ValidateTaskParallelV2() != nil || def.Verification.Digest != s.Created.AcceptanceDigest {
		return taskParallelProgramPlanV2{}, fmt.Errorf("%w: task parallel V2 program acceptance mismatch", ErrStateCorrupt)
	}
	acceptance := def.Verification.Clone()
	script := workflowScriptPlan{
		Version: workflowScriptPlanVersion, Kind: workflowVerifyPlanKind, WorkflowID: string(s.WorkflowID), StepID: n.ID,
		Acceptance: &acceptance, SubjectVersion: n.ClaimObservation,
	}
	if calls, err := script.calls(); err != nil || len(calls) != 0 {
		return taskParallelProgramPlanV2{}, fmt.Errorf("%w: task parallel V2 program cannot produce arbitrary scripted calls", ErrStateCorrupt)
	}
	return taskParallelProgramPlanV2{Link: link, Script: script}, nil
}

// readTaskParallelRunV2 核对真实 Journal；尚未绑定的原领取只允许看到创建事实。
func readTaskParallelRunV2(ctx context.Context, stateDir string, s *workflow.TaskParallelSnapshotV2, n workflow.TaskParallelNodeV2, events []domain.Event) (domain.RunProjection, error) {
	return readTaskParallelExecutionRunV1(ctx, stateDir, taskParallelExecutionStateFromV2(s), n, events)
}

// readTaskParallelExecutionRunV1 在原真实 Journal 上核对应世代准确创建链接和逐节点证据。
func readTaskParallelExecutionRunV1(ctx context.Context, stateDir string, s *taskParallelExecutionStateV1, n workflow.TaskParallelNodeV2, events []domain.Event) (domain.RunProjection, error) {
	return readTaskParallelExecutionRunWithExpectedV2(ctx, stateDir, s, n, events, nil)
}

// readTaskParallelExecutionRunWithExpectedV2 共享原 Journal/冻结配置/预算核验；B 双根使用其独立已重放预期链接；尾节点必须另核实际来源任务。
func readTaskParallelExecutionRunWithExpectedV2(ctx context.Context, stateDir string, s *taskParallelExecutionStateV1, n workflow.TaskParallelNodeV2, events []domain.Event, second *taskParallelBatchSecondExpectedRunV2) (domain.RunProjection, error) {
	prompt := ""
	if second != nil {
		prompt = second.RootTask
	}
	return readTaskParallelExecutionRunWithTaskV2(ctx, stateDir, s, n, events, second, prompt)
}

// readTaskParallelExecutionRunWithTaskV2 核实际 B 精确任务及独立角色媒体，旧证据仍走原入口。
func readTaskParallelExecutionRunWithTaskV2(ctx context.Context, stateDir string, s *taskParallelExecutionStateV1, n workflow.TaskParallelNodeV2, events []domain.Event, second *taskParallelBatchSecondExpectedRunV2, prompt string) (domain.RunProjection, error) {

	if err := ctx.Err(); err != nil {
		return domain.RunProjection{}, err
	}
	var expected taskParallelV2RunLink
	if second == nil {
		var err error
		expected, err = expectedTaskParallelExecutionLinkV1(stateDir, s, n)
		if err != nil {
			return domain.RunProjection{}, err
		}
	} else {
		if !s.validSecondV2() || n.Claim == nil || n.ID == "accept" || prompt == "" ||
			((n.ID == "research-a" || n.ID == "research-b") && second.RootTask != prompt) || second.Link.WorkflowID != s.WorkflowID || second.Link.StepID != n.ID ||
			second.Link.RunID != n.Claim.RunID || second.Link.ClaimEventHash != n.ClaimEventHash ||
			second.Link.ExecutionDigest != s.second.Created.ExecutionDigest || second.Link.PlanMode != s.Created.PlanMode {
			return domain.RunProjection{}, ErrStateCorrupt
		}
		expected = second.Link.taskParallelV2RunLink
	}
	bad := func(reason string) (domain.RunProjection, error) {
		return domain.RunProjection{}, fmt.Errorf("%w: task parallel V2 %s: %s", ErrStateCorrupt, n.ID, reason)
	}
	if len(events) == 0 {
		return domain.RunProjection{}, ErrWorkflowAttemptUnconfirmed
	}
	run, err := domain.Replay(events)
	if err != nil {
		return domain.RunProjection{}, fmt.Errorf("%w: task parallel V2 replay: %w", ErrStateCorrupt, err)
	}
	first := events[0]
	if first.Type != domain.EventRunCreated || first.Seq != 1 || first.EventID != expected.CreationEventID ||
		run.ID != n.Claim.RunID || run.WorkspaceHash != s.WorkspaceHash || taskParallelEvidenceDigestV2([]byte(run.Workspace)) != s.WorkspaceHash ||
		run.ConfigFingerprint != expected.ConfigFingerprint || run.SessionID != expected.SessionID || run.PrevRunID != "" || run.ParentRunID != "" || run.ForkSource != nil {
		return bad("creation identity mismatch")
	}
	if second != nil && run.Task != prompt {
		return bad("batch second actual root Task or tail Task differs from exact source application")
	}
	if n.CreationAnchor == nil {
		if n.State != workflow.TaskParallelClaimedV2 || len(events) != 1 {
			return bad("unbound claim has more than original creation")
		}
	} else if n.CreationAnchor.Sequence != first.Seq || n.CreationAnchor.EventHash != first.EventHash {
		return bad("creation anchor mismatch")
	}
	var created struct {
		TaskRef *contract.Ref   `json:"task_ref"`
		Limit   *uint64         `json:"workflow_max_model_requests"`
		Prior   json.RawMessage `json:"prior_context_ref"`
	}
	if json.Unmarshal(first.Payload, &created) != nil || created.TaskRef == nil || len(created.Prior) != 0 ||
		(expected.MaxModelRequests == 0 && created.Limit != nil) ||
		(expected.MaxModelRequests != 0 && (created.Limit == nil || *created.Limit != expected.MaxModelRequests)) {
		return bad("missing or drifted run link, allowance or prior context")
	}
	ref := *created.TaskRef
	var r taskParallelRunReferenceV1
	if second == nil {
		r, err = expectedTaskParallelExecutionReferenceV1(stateDir, s, n)
		if err != nil {
			return domain.RunProjection{}, err
		}
	} else {
		r = second.Reference
		if (n.ID == "program" && (r.media != taskParallelBatchSecondProgramMediaTypeV2 || r.script == nil) || n.ID != "program" && (r.media != taskParallelBatchSecondRunMediaTypeV2 || r.script != nil)) || ref.SHA256 != taskParallelEvidenceDigestV2(second.Raw) {
			return bad("batch second root link media or digest mismatch")
		}
	}
	if ref.MediaType != r.media || ref.TruncatedPreview != "" || ref.Bytes <= 0 || ref.Bytes > r.maximum {
		return bad("invalid V2 run link reference")
	}
	store := artifact.Store{Root: manifestArtifactRoot(stateDir, s.WorkspaceHash)}
	raw, err := store.OpenBounded(ref, r.maximum)
	if err != nil || int64(len(raw)) != ref.Bytes || !exactTaskParallelRunBodyV1(raw, r.body) || second != nil && !bytes.Equal(raw, second.Raw) {
		return bad("run link differs from exact originating claim or frozen program plan")
	}
	if err := checkRunArtifactReferences(events, stateDir, s.WorkspaceHash); err != nil {
		return domain.RunProjection{}, err
	}
	frozenRaw, err := readFrozenRunConfig(events, stateDir, s.WorkspaceHash)
	if err != nil {
		return domain.RunProjection{}, err
	}
	var frozen contract.FrozenRunConfig
	if len(frozenRaw) == 0 || json.Unmarshal(frozenRaw, &frozen) != nil {
		return bad("frozen effective config missing")
	}
	readOnly := n.ID == "research-a" || n.ID == "research-b" || n.ID == "review"
	if readOnly && (frozen.Projection.Preset != config.PresetReadOnly || frozen.Projection.Policy.Write != "deny" ||
		frozen.Projection.Policy.Exec != "deny" || frozen.Projection.Verification.Commands != 0 || run.LastMutationSeq != 0) {
		return bad("read-only stage has mutable effective config or history")
	}
	if n.ID == "program" && (frozen.Projection.Verification.Commands == 0 || run.LastMutationSeq != 0) {
		return bad("program has no frozen commands or mutated its subject")
	}
	var requests uint64
	var programVerificationSeen, programVerificationActive bool
	programOperations := make(map[domain.OperationID]bool)
	for _, event := range events {
		if second != nil && readOnly {
			switch event.Type {
			case domain.EventApprovalRequested, domain.EventApprovalGranted, domain.EventApprovalDenied, domain.EventVerificationCommandProposed:
				return bad("batch second read-only role has approval or program operation")
			case domain.EventToolCallProposed:
				var proposal struct {
					ToolName string `json:"tool_name"`
				}
				if json.Unmarshal(event.Payload, &proposal) != nil || !goalFanoutReadTool(proposal.ToolName) {
					return bad("batch second read-only role proposed non-read tool")
				}
			}
		}
		if n.ID == "program" {
			switch event.Type {
			case domain.EventVerificationStarted:
				if programVerificationSeen {
					return bad("program attempted more than its single frozen verification")
				}
				programVerificationSeen, programVerificationActive = true, true
			case domain.EventVerificationFinished:
				if !programVerificationActive {
					return bad("program finished without its active frozen verification")
				}
				programVerificationActive = false
			case domain.EventVerificationCommandProposed:
				if !programVerificationActive || event.OperationID == nil || programOperations[*event.OperationID] || len(programOperations) >= frozen.Projection.Verification.Commands {
					return bad("program operation has no unique frozen verification proposal")
				}
				if s.batch != nil {
					var proposal struct {
						Arguments json.RawMessage `json:"arguments"`
					}
					if json.Unmarshal(event.Payload, &proposal) != nil || !taskParallelBatchProgramV1(proposal.Arguments, s.batch.Created.Batch.Target) {
						return bad("batch program arguments differ from frozen target")
					}
				}
				if second != nil {
					var proposal struct {
						Arguments json.RawMessage `json:"arguments"`
					}
					if json.Unmarshal(event.Payload, &proposal) != nil || !taskParallelBatchSecondProgramV2(proposal.Arguments, s.second.Created.Batch.Target) {
						return bad("batch second program arguments differ from frozen target")
					}
				}
				programOperations[*event.OperationID] = true
			case domain.EventToolCallProposed:
				return bad("program proposed a non-verification tool")
			case domain.EventOperationStarted:
				var operation struct {
					ToolName        string `json:"tool_name"`
					SideEffectClass string `json:"side_effect_class"`
					MutationBarrier bool   `json:"mutation_barrier"`
				}
				if json.Unmarshal(event.Payload, &operation) != nil || !programVerificationActive || event.OperationID == nil ||
					!programOperations[*event.OperationID] || operation.ToolName != "exec_command" ||
					operation.SideEffectClass != string(contract.SideEffectProcess) || operation.MutationBarrier {
					return bad("program operation exceeds its frozen verification boundary")
				}
			}
		}
		if second != nil && n.ID == "worker" && event.Type == domain.EventToolCallProposed {
			var proposal struct {
				ToolName  string          `json:"tool_name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if json.Unmarshal(event.Payload, &proposal) != nil || !(goalFanoutReadTool(proposal.ToolName) || proposal.ToolName == "apply_patch" && taskParallelBatchSecondPatchV2(proposal.Arguments, s.second.Created.Batch.Target)) {
				return bad("batch second writer proposal outside fixed target")
			}
		}
		if s.batch != nil && n.ID == "worker" && event.Type == domain.EventToolCallProposed {
			var proposal struct {
				ToolName  string          `json:"tool_name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if json.Unmarshal(event.Payload, &proposal) != nil || proposal.ToolName == "apply_patch" && !taskParallelBatchPatchV1(proposal.Arguments, s.batch.Created.Batch.Target) {
				return bad("batch writer arguments differ from frozen target")
			}
		}
		switch event.Type {
		case domain.EventModelRequestStarted:
			requests++
		case domain.EventSubagentDelegated, domain.EventSubagentCompleted, domain.EventSteeringInputSubmitted,
			domain.EventSteeringInputConsumed, domain.EventContextPinAdded, domain.EventContextPinRemoved:
			return bad("unexpected delegation, steering or context pin")
		case domain.EventOperationStarted:
			if readOnly {
				var operation struct {
					ToolName        string `json:"tool_name"`
					SideEffectClass string `json:"side_effect_class"`
					MutationBarrier bool   `json:"mutation_barrier"`
				}
				if json.Unmarshal(event.Payload, &operation) != nil || operation.SideEffectClass != string(contract.SideEffectNone) ||
					operation.MutationBarrier || (operation.ToolName != "read_file" && operation.ToolName != "list_files" && operation.ToolName != "search_text") {
					return bad("read-only operation exceeds frozen tool boundary")
				}
			}
		}
		if n.RunHead != nil && event.Seq == n.RunHead.Sequence {
			if event.EventHash != n.RunHead.EventHash || requests != n.ModelRequests {
				return bad("observed head or request count mismatch")
			}
		}
	}
	if requests > expected.MaxModelRequests || (n.RunHead != nil && n.RunHead.Sequence > run.LastSeq) {
		return bad("run exceeded frozen allowance or lacks observed head")
	}
	if n.State == workflow.TaskParallelSucceededV2 || n.State == workflow.TaskParallelFailedV2 || n.State == workflow.TaskParallelCancelledV2 {
		if n.RunHead == nil || n.RunHead.Sequence != run.LastSeq || !run.Terminal() ||
			(n.State == workflow.TaskParallelSucceededV2 && run.State != domain.RunCompleted) ||
			(n.State == workflow.TaskParallelCancelledV2 && run.State != domain.RunCancelled) ||
			(second != nil && (n.ID == "research-a" || n.ID == "research-b") && n.State == workflow.TaskParallelFailedV2 && run.State != domain.RunFailed) {
			return bad("settled run does not match actual terminal")
		}
	}
	return run, nil
}

// loadTaskParallelRunV2 从工作区原 Journal 冷读已领取 Run，不从 proof 或调用者提供的正文倒推记录。
func loadTaskParallelRunV2(ctx context.Context, stateDir string, s *workflow.TaskParallelSnapshotV2, n workflow.TaskParallelNodeV2) (domain.RunProjection, []domain.Event, error) {
	return loadTaskParallelExecutionRunV1(ctx, stateDir, taskParallelExecutionStateFromV2(s), n)
}

// loadTaskParallelExecutionRunV1 只读取原工作区真实 Journal 并使用专属反向归属核验。
func loadTaskParallelExecutionRunV1(ctx context.Context, stateDir string, s *taskParallelExecutionStateV1, n workflow.TaskParallelNodeV2) (domain.RunProjection, []domain.Event, error) {
	if !s.valid() || n.Claim == nil {
		return domain.RunProjection{}, nil, ErrStateCorrupt
	}
	j, err := openReadOnlyJournalContext(ctx, stateDir, s.WorkspaceHash)
	if err != nil {
		return domain.RunProjection{}, nil, err
	}
	defer j.Close()
	events, err := j.Load(ctx, n.Claim.RunID)
	if err != nil {
		return domain.RunProjection{}, nil, err
	}
	run, err := readTaskParallelExecutionRunV1(ctx, stateDir, s, n, events)
	if err != nil {
		return domain.RunProjection{}, nil, err
	}
	return run, events, nil
}
