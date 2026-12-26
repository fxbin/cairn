// [INPUT]: 专属试点准入、冻结计划和双根工作流。
// [OUTPUT]: 试点启动、物理用量和 Run Journal 冷读。
// [POS]: 不接管普通工作流，也不替代 Task 验收。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"time"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/provider"
)

// TaskParallelModelPilotLaunchReviewV1 仅允许已准入同一原 V2 Task 的前两个研究节点。
// DefinitionCap=4 包含后续两个未获本次授权的角色，AuthorizedRootCap=2 才是实际波次上限。
type TaskParallelModelPilotLaunchReviewV1 struct {
	Provider                 TaskParallelModelPilotProviderReviewV1 `json:"provider"`
	AdmissionDecision        string                                 `json:"admission_decision"`
	AdmissionEvidence        string                                 `json:"admission_evidence"`
	TaskID                   TaskID                                 `json:"task_id"`
	TaskRevision             uint64                                 `json:"task_revision"`
	WorkflowID               workflow.ID                            `json:"workflow_id"`
	DefinitionRevision       uint64                                 `json:"definition_revision"`
	DefinitionSHA256         string                                 `json:"definition_sha256"`
	ReviewedPlanDigest       string                                 `json:"reviewed_plan_digest"`
	GoalSequenceDigest       string                                 `json:"goal_sequence_digest"`
	HandoffSHA256            string                                 `json:"handoff_sha256"`
	WorkspaceObservation     string                                 `json:"workspace_observation"`
	RootPromptSHA256         [2]string                              `json:"root_prompt_sha256"`
	ExpectedRootOutputSHA256 [2]string                              `json:"expected_root_output_sha256"`
	DefinitionCap            uint64                                 `json:"definition_cap"`
	AuthorizedRootCap        uint64                                 `json:"authorized_root_cap"`
	Digest                   string                                 `json:"digest"`
}

// taskParallelModelPilotLaunchDigestV1 把启动范围绑定到版本化的确认摘要。
func taskParallelModelPilotLaunchDigestV1(r TaskParallelModelPilotLaunchReviewV1) (string, error) {
	r.Digest = ""
	return canonicaljson.Fingerprint("cairn.task-parallel-model-pilot.launch.v1", r)
}

// taskParallelModelPilotAdmissionV1 核对准入决定、模型身份与冻结探测证据。
func taskParallelModelPilotAdmissionV1(scope TaskScope, hash string, r TaskParallelModelPilotProviderReviewV1) (string, string, error) {
	profile, fp, err := admissionProfile(scope.Config)
	if err != nil || fp != r.RequestProfileFingerprint {
		return "", "", ErrTaskConflict
	}
	decisions, err := provider.OpenDecisionStoreReadOnly(scope.StateDir, hash)
	if err != nil {
		return "", "", err
	}
	evidence, err := provider.OpenEvidenceStoreReadOnly(scope.StateDir, hash)
	if err != nil {
		return "", "", err
	}
	gate, err := provider.EvaluateAdmissionGate(decisions, evidence, profile, config.ProviderAdmissionRequired)
	if err != nil || !gate.Allowed || gate.Head == nil || gate.Head.Binding.ConfigFingerprint != r.ConfigFingerprint {
		return "", "", ErrTaskConflict
	}
	completed, err := readTaskParallelPilotProbeEvidenceV1(scope, r)
	if err != nil || completed != gate.Head.EvidenceFingerprint {
		return "", "", ErrTaskConflict
	}
	probe, err := evidence.Get(gate.Head.EvidenceFingerprint)
	if err != nil || probe.Outcome != provider.EvidenceOutcomeCompleted || probe.Observations.ToolRoundtrip != provider.RoundtripOK || probe.Observations.UsageStreamed != provider.ObservationObservedTrue {
		return "", "", ErrTaskConflict
	}
	return gate.Head.DecisionFingerprint, gate.Head.EvidenceFingerprint, nil
}

// taskParallelModelPilotBudgetV1 核对工作流定义中的双根与后续请求上限。
func taskParallelModelPilotBudgetV1(def WorkflowDefinition) bool {
	return def.ValidateTaskParallelV2() == nil && def.ParallelBudgets != nil && *def.ParallelBudgets == (workflow.TaskParallelBudgetsV2{ResearchA: 1, ResearchB: 1, Worker: 1, Review: 1}) && def.MaxModelRequests == 4
}

// 两个独立合成题的预期答案必须是不同、明确的摘要；不从模型答案倒推期望。
func taskParallelModelPilotExpectedOutputsV1(want [2]string) bool {
	return validIssueDigest(want[0]) && validIssueDigest(want[1]) && want[0] != want[1] && want[0] != taskParallelEvidenceDigestV2(nil) && want[1] != taskParallelEvidenceDigestV2(nil)
}

// ReviewTaskParallelModelPilotLaunchV1 冷读实际已准备定义、准入链头及合成工作区；不挂接/领取。
func (service Service) ReviewTaskParallelModelPilotLaunchV1(ctx context.Context, scope TaskScope, providerReview TaskParallelModelPilotProviderReviewV1, id TaskID, options PreparedTaskFirstStartOptions, handoff []byte, goalSeq string, expectedRootOutputSHA256 [2]string) (TaskParallelModelPilotLaunchReviewV1, error) {
	p, err := ReviewTaskParallelModelPilotProviderV1(scope, providerReview.Route)
	if err != nil || p != providerReview || service.NewProvider != nil || !taskParallelModelPilotExpectedOutputsV1(expectedRootOutputSHA256) {
		return TaskParallelModelPilotLaunchReviewV1{}, ErrTaskConflict
	}
	pilot := &taskParallelModelPilotRuntimeV1{review: TaskParallelModelPilotLaunchReviewV1{Provider: p}}
	scope, err = service.checkManualHostPreparedGoalParallelWithPilotV1(ctx, scope, id, options, handoff, goalSeq, pilot)
	if err != nil {
		return TaskParallelModelPilotLaunchReviewV1{}, err
	}
	current, err := service.GetTask(ctx, scope, id)
	if err != nil || current.WorkflowBinding == nil {
		return TaskParallelModelPilotLaunchReviewV1{}, ErrTaskConflict
	}
	ref := taskWorkflowDefinitionRef(*current.WorkflowBinding)
	def, _, err := taskParallelDefinitionBodyV2(scope.StateDir, p.WorkspaceHash, ref)
	if err != nil || !taskParallelModelPilotBudgetV1(def) {
		return TaskParallelModelPilotLaunchReviewV1{}, ErrTaskConflict
	}
	if len(def.Nodes[0].Prompt) > 8192 || len(def.Nodes[1].Prompt) > 8192 || def.Nodes[0].Prompt == def.Nodes[1].Prompt {
		return TaskParallelModelPilotLaunchReviewV1{}, ErrTaskConflict
	}
	decision, evidence, err := taskParallelModelPilotAdmissionV1(scope, p.WorkspaceHash, p)
	if err != nil {
		return TaskParallelModelPilotLaunchReviewV1{}, err
	}
	ws, _, err := workspaceFor(scope.Workspace, scope.Config)
	if err != nil {
		return TaskParallelModelPilotLaunchReviewV1{}, err
	}
	obs, err := ws.ObservationView(nil).Observation()
	if err != nil {
		return TaskParallelModelPilotLaunchReviewV1{}, err
	}
	r := TaskParallelModelPilotLaunchReviewV1{Provider: p, AdmissionDecision: decision, AdmissionEvidence: evidence, TaskID: id, TaskRevision: options.Revision, WorkflowID: options.WorkflowID, DefinitionRevision: options.DefinitionRevision, DefinitionSHA256: ref.Artifact.SHA256, ReviewedPlanDigest: current.WorkflowBinding.ReviewedPlanDigest, GoalSequenceDigest: goalSeq, HandoffSHA256: taskParallelEvidenceDigestV2(handoff), WorkspaceObservation: obs, RootPromptSHA256: [2]string{taskParallelEvidenceDigestV2([]byte(def.Nodes[0].Prompt)), taskParallelEvidenceDigestV2([]byte(def.Nodes[1].Prompt))}, ExpectedRootOutputSHA256: expectedRootOutputSHA256, DefinitionCap: 4, AuthorizedRootCap: taskParallelModelPilotRootCapV1}
	r.Digest, err = taskParallelModelPilotLaunchDigestV1(r)
	return r, err
}

// taskParallelModelPilotRuntimeV1 只在当前授权波次持有凭据和传输记录。
type taskParallelModelPilotRuntimeV1 struct {
	review TaskParallelModelPilotLaunchReviewV1
	audit  *taskParallelPilotAuditV1
	secret string
}

// taskParallelScopeWithPilotV1 选择普通执行或重验已审阅的试点范围。
func taskParallelScopeWithPilotV1(scope TaskScope, pilot *taskParallelModelPilotRuntimeV1) (TaskScope, string, error) {
	if pilot == nil {
		return taskParallelExecutionScopeV2(scope)
	}
	actual, err := ReviewTaskParallelModelPilotProviderV1(scope, pilot.review.Provider.Route)
	if err != nil || actual != pilot.review.Provider {
		return TaskScope{}, "", ErrTaskConflict
	}
	return scope, actual.WorkspaceHash, nil
}

// checkLocked 持锁核对任务修订、挂接阶段和工作区观察。
func (p *taskParallelModelPilotRuntimeV1) checkLocked(scope TaskScope, hash string, current task.Task, def WorkflowDefinition, ref WorkflowDefinitionRef, goalSeq string, handoff []byte, attached bool) error {
	r := p.review
	actual, err := ReviewTaskParallelModelPilotProviderV1(scope, r.Provider.Route)
	digest, digestErr := taskParallelModelPilotLaunchDigestV1(r)
	b := current.WorkflowBinding
	revision := r.TaskRevision
	if attached {
		revision++
	}
	if err != nil || actual != r.Provider || hash != r.Provider.WorkspaceHash || digestErr != nil || digest != r.Digest || r.DefinitionCap != 4 || r.AuthorizedRootCap != 2 || !taskParallelModelPilotExpectedOutputsV1(r.ExpectedRootOutputSHA256) || current.ID != r.TaskID || current.Revision != revision || current.State != task.Active || current.Completion != nil || b == nil || b.Attached != attached || b.WorkflowID != string(r.WorkflowID) || b.ReviewedPlanDigest != r.ReviewedPlanDigest || ref.Revision != r.DefinitionRevision || ref.Artifact.SHA256 != r.DefinitionSHA256 || !taskParallelModelPilotBudgetV1(def) || goalSeq != r.GoalSequenceDigest || taskParallelEvidenceDigestV2(handoff) != r.HandoffSHA256 || r.RootPromptSHA256 != ([2]string{taskParallelEvidenceDigestV2([]byte(def.Nodes[0].Prompt)), taskParallelEvidenceDigestV2([]byte(def.Nodes[1].Prompt))}) {
		return ErrTaskConflict
	}
	decision, evidence, err := taskParallelModelPilotAdmissionV1(scope, hash, r.Provider)
	if err != nil || decision != r.AdmissionDecision || evidence != r.AdmissionEvidence {
		return ErrTaskConflict
	}
	ws, _, err := workspaceFor(scope.Workspace, scope.Config)
	if err != nil {
		return err
	}
	obs, err := ws.ObservationView(nil).Observation()
	if err != nil || obs != r.WorkspaceObservation {
		return ErrTaskConflict
	}
	return nil
}

// rootProvider 为当前研究节点构造专属受限请求端口。
func (p *taskParallelModelPilotRuntimeV1) rootProvider(cfg config.Config, run *taskParallelRunV2) (ports.Provider, error) {
	if p.audit == nil || run.node.Claim == nil || run.node.Claim.Allowance != 1 || (run.node.ID != "research-a" && run.node.ID != "research-b") {
		return nil, ErrTaskConflict
	}
	return taskParallelPilotProviderForV1(cfg, p.review.Provider, run.node.ID, 1, p.audit, p.secret)
}

// streamRoot 在限定的研究范围内核对角色和响应。
func (p *taskParallelModelPilotRuntimeV1) streamRoot(ctx context.Context, run *taskParallelRunV2, client ports.Provider, request ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	index := 0
	if run.node.ID == "research-b" {
		index = 1
	} else if run.node.ID != "research-a" {
		return ErrTaskConflict
	}
	actual, err := ReviewTaskParallelModelPilotProviderV1(run.wave.scope, p.review.Provider.Route)
	if err != nil || actual != p.review.Provider || run.node.Claim == nil || run.node.Claim.Allowance != 1 || request.Model != p.review.Provider.Model || taskParallelEvidenceDigestV2([]byte(run.prompt)) != p.review.RootPromptSHA256[index] {
		return ErrTaskConflict
	}
	decision, evidence, err := taskParallelModelPilotAdmissionV1(run.wave.scope, actual.WorkspaceHash, actual)
	if err != nil || decision != p.review.AdmissionDecision || evidence != p.review.AdmissionEvidence {
		return ErrTaskConflict
	}
	// 根的系统权限仍是原只读 registry；本次文本实测不向模型暴露任何工具，也永不执行其工具提议。
	if len(request.Tools) != 3 {
		return ErrTaskConflict
	}
	seen := map[string]bool{}
	for _, tool := range request.Tools {
		if !goalFanoutReadTool(tool.Name) || seen[tool.Name] {
			return ErrTaskConflict
		}
		seen[tool.Name] = true
	}
	request.Tools = nil
	return taskParallelModelPilotRootStreamV1(ctx, client, request, p.review.Provider.Route, p.review.ExpectedRootOutputSHA256[index], p.review.Provider.MaxOutputTokens, emit)
}

// taskParallelModelPilotRootStreamV1 在 Core 记录成功响应之前验证固定有界期望、实报 usage 与正常结束。
// 空、交换、截断、工具建议、缺少 usage 的模型输出失败，不写成功根或进入第二次请求。
func taskParallelModelPilotRootStreamV1(ctx context.Context, client ports.Provider, request ports.ModelRequest, route, want string, maxOutputTokens int, emit func(ports.ModelEvent) error) error {
	if !validIssueDigest(want) || len(request.Tools) != 0 || maxOutputTokens <= 0 || maxOutputTokens > taskParallelModelPilotMaxOutputV1 {
		return ErrTaskConflict
	}
	hash := sha256.New()
	size := 0
	done := false
	usageSeen := false
	err := client.Stream(ctx, request, func(e ports.ModelEvent) error {
		if done || e.ToolCall != nil || e.Kind == ports.ToolCallEvent {
			return ErrTaskConflict
		}
		switch e.Kind {
		case ports.TextDelta:
			size += len(e.Text)
			if size > 8192 {
				return ErrTaskConflict
			}
			_, _ = io.WriteString(hash, e.Text)
		case ports.UsageEvent:
			if usageSeen || e.Usage == nil || e.Usage.PromptTokens <= 0 || e.Usage.CompletionTokens <= 0 || e.Usage.CompletionTokens > maxOutputTokens || e.Usage.TotalTokens != e.Usage.PromptTokens+e.Usage.CompletionTokens {
				return ErrTaskConflict
			}
			usageSeen = true
		case ports.Done:
			stop := "end_turn"
			if route == TaskParallelModelPilotLoopbackV1 {
				stop = contract.StopReasonStop
			}
			if !usageSeen || size == 0 || fmt.Sprintf("sha256:%x", hash.Sum(nil)) != want || e.StopReason != stop {
				return ErrTaskConflict
			}
			done = true
			e.ProtocolBlocks = nil
		default:
			return ErrTaskConflict
		}
		return emit(e)
	})
	if err != nil || !done {
		return ErrTaskConflict
	}
	return nil
}

// TaskParallelModelPilotRootEvidenceV1 来自独立冷读 Run/Workflow/制品，不含模型回复或提示正文。
type TaskParallelModelPilotRootEvidenceV1 struct {
	StepID              string             `json:"step_id"`
	RunID               domain.RunID       `json:"run_id"`
	SessionID           string             `json:"session_id"`
	CreationEventID     string             `json:"creation_event_id"`
	ClaimEventHash      string             `json:"claim_event_hash"`
	CreationAnchor      workflow.RunAnchor `json:"creation_anchor"`
	BoundAnchor         workflow.RunAnchor `json:"bound_anchor"`
	TerminalAnchor      workflow.RunAnchor `json:"terminal_anchor"`
	ModelRequestAnchor  workflow.RunAnchor `json:"model_request_anchor"`
	ModelResponseAnchor workflow.RunAnchor `json:"model_response_anchor"`
	ModelRequestAt      time.Time          `json:"model_request_at"`
	ModelResponseAt     time.Time          `json:"model_response_at"`
	AttemptID           string             `json:"attempt_id"`
	TurnID              string             `json:"turn_id"`
	PromptSHA256        string             `json:"prompt_sha256"`
	ResponseSHA256      string             `json:"response_sha256"`
	Output              contract.Ref       `json:"output"`
	Usage               ports.Usage        `json:"usage"`
}

// TaskParallelModelPilotEvidenceV1 汇集两个根节点的历史请求与结果元数据。
type TaskParallelModelPilotEvidenceV1 struct {
	WorkflowID                    workflow.ID                             `json:"workflow_id"`
	HeadSeq                       uint64                                  `json:"head_seq"`
	HeadHash                      string                                  `json:"head_hash"`
	Roots                         [2]TaskParallelModelPilotRootEvidenceV1 `json:"roots"`
	ModelRequests                 uint64                                  `json:"model_requests"`
	WriterDispatched              bool                                    `json:"writer_dispatched"`
	ProviderInternalModelVerified bool                                    `json:"provider_internal_model_verified"`
}

// taskParallelModelPilotColdResponseV1 短答案必须在实际响应事件中原样存在，禁止借外置正文/opaque reasoning 代替。
func taskParallelModelPilotColdResponseV1(payload []byte, route, want, last string, maxOutputTokens int) (ports.Usage, error) {
	var response struct {
		Text              string           `json:"text"`
		StopReason        string           `json:"stop_reason"`
		ResponseRef       *contract.Ref    `json:"response_ref"`
		ProtocolBlocksRef *contract.Ref    `json:"protocol_blocks_ref"`
		Usage             *ports.Usage     `json:"usage"`
		UsageEstimated    bool             `json:"usage_estimated"`
		ToolCalls         []ports.ToolCall `json:"tool_calls"`
	}
	stop := "end_turn"
	if route == TaskParallelModelPilotLoopbackV1 {
		stop = contract.StopReasonStop
	} else if route != TaskParallelModelPilotDirectV1 {
		return ports.Usage{}, ErrTaskConflict
	}
	if json.Unmarshal(payload, &response) != nil || response.ResponseRef != nil || response.ProtocolBlocksRef != nil || response.StopReason != stop || response.Text != last || last == "" || taskParallelEvidenceDigestV2([]byte(response.Text)) != want || response.Usage == nil || response.UsageEstimated || len(response.ToolCalls) != 0 || response.Usage.PromptTokens <= 0 || response.Usage.CompletionTokens <= 0 || response.Usage.CompletionTokens > maxOutputTokens || response.Usage.TotalTokens != response.Usage.PromptTokens+response.Usage.CompletionTokens {
		return ports.Usage{}, ErrTaskConflict
	}
	return *response.Usage, nil
}

// taskParallelModelPilotColdConfigPinsV1 把实际 Created 配置与原审阅的 Provider 及独立角色配置绑定。
func taskParallelModelPilotColdConfigPinsV1(s *workflow.TaskParallelSnapshotV2, r TaskParallelModelPilotLaunchReviewV1, effective workflow.TaskParallelConfigFingerprintsV2) bool {
	return s != nil && s.Created.BaseConfigFingerprint == r.Provider.ConfigFingerprint && s.Created.EffectiveConfigs == effective
}

// ReadTaskParallelModelPilotEvidenceV1 只认可两根真实成功结算且没有后续领取的原 6 事件前缀。
func (service Service) ReadTaskParallelModelPilotEvidenceV1(ctx context.Context, scope TaskScope, r TaskParallelModelPilotLaunchReviewV1) (TaskParallelModelPilotEvidenceV1, error) {
	p := &taskParallelModelPilotRuntimeV1{review: r}
	actual, err := ReviewTaskParallelModelPilotProviderV1(scope, r.Provider.Route)
	digest, digestErr := taskParallelModelPilotLaunchDigestV1(r)
	if err != nil || actual != r.Provider || digestErr != nil || r.Digest != digest || !taskParallelModelPilotExpectedOutputsV1(r.ExpectedRootOutputSHA256) {
		return TaskParallelModelPilotEvidenceV1{}, ErrTaskConflict
	}
	view, err := service.GetTask(ctx, scope, r.TaskID)
	if err != nil || view.Revision != r.TaskRevision+1 || view.State != task.Active || view.Completion != nil {
		return TaskParallelModelPilotEvidenceV1{}, ErrTaskConflict
	}
	def, _, read, err := taskParallelOwnedReadV2(ctx, scope.StateDir, actual.WorkspaceHash, view.Task)
	if err != nil {
		return TaskParallelModelPilotEvidenceV1{}, err
	}
	s := read.Snapshot
	_, effective, configErr := taskParallelConfigsV2(scope.Config, def)
	decision, evidence, admissionErr := taskParallelModelPilotAdmissionV1(scope, actual.WorkspaceHash, actual)
	if configErr != nil || !taskParallelModelPilotColdConfigPinsV1(s, r, effective) || admissionErr != nil || decision != r.AdmissionDecision || evidence != r.AdmissionEvidence {
		return TaskParallelModelPilotEvidenceV1{}, ErrTaskConflict
	}
	if s == nil || s.HeadSeq != 6 || len(read.Events) != 6 || s.WorkflowID != r.WorkflowID || s.Created.Definition.Artifact.SHA256 != r.DefinitionSHA256 || s.Created.Definition.Revision != r.DefinitionRevision || s.Created.ReviewedPlanDigest != r.ReviewedPlanDigest || s.Created.GoalSequenceDigest != r.GoalSequenceDigest || s.RootObservation != r.WorkspaceObservation || s.Finished || s.HumanReview || len(s.Nodes) != 6 || !taskParallelModelPilotBudgetV1(def) || p.review.AuthorizedRootCap != 2 {
		return TaskParallelModelPilotEvidenceV1{}, ErrTaskConflict
	}
	for _, n := range s.Nodes[2:] {
		if n.Claim != nil || n.State != string(workflow.StepPending) {
			return TaskParallelModelPilotEvidenceV1{}, ErrTaskConflict
		}
	}
	out := TaskParallelModelPilotEvidenceV1{WorkflowID: s.WorkflowID, HeadSeq: s.HeadSeq, HeadHash: s.HeadHash}
	var finalBindAt time.Time
	binds := map[string]workflow.Event{}
	for _, e := range read.Events {
		if e.Type == workflow.TaskParallelRunBoundV2 {
			var b workflow.TaskParallelBoundPayloadV2
			if json.Unmarshal(e.Payload, &b) != nil {
				return out, ErrStateCorrupt
			}
			binds[b.StepID] = e
			if e.OccurredAt.After(finalBindAt) {
				finalBindAt = e.OccurredAt
			}
		}
	}
	if len(binds) != 2 {
		return out, ErrStateCorrupt
	}
	for i, n := range s.Nodes[:2] {
		if n.Claim == nil || n.CreationAnchor == nil || n.RunHead == nil || n.Output == nil || n.State != workflow.TaskParallelSucceededV2 || n.ModelRequests != 1 || n.Claim.Allowance != 1 {
			return out, ErrTaskConflict
		}
		run, events, err := loadTaskParallelRunV2(ctx, scope.StateDir, s, n)
		if err != nil || !run.Terminal() || run.State != domain.RunCompleted || run.LastMutationSeq != 0 || taskParallelEvidenceDigestV2([]byte(run.Task)) != r.RootPromptSHA256[i] || taskParallelEvidenceDigestV2([]byte(run.LastAssistantMessage)) != r.ExpectedRootOutputSHA256[i] {
			return out, ErrTaskConflict
		}
		if _, err = verifyTaskParallelRootOutputV2(scope.StateDir, actual.WorkspaceHash, run, events, *n.Output); err != nil {
			return out, err
		}
		var start, finish *domain.Event
		for j := range events {
			e := &events[j]
			switch e.Type {
			case domain.EventModelRequestStarted:
				if start != nil {
					return out, ErrTaskConflict
				}
				start = e
			case domain.EventModelResponseFinished:
				if finish != nil {
					return out, ErrTaskConflict
				}
				finish = e
			case domain.EventModelRequestFailed, domain.EventToolCallProposed, domain.EventOperationStarted:
				return out, ErrTaskConflict
			}
		}
		if start == nil || finish == nil || start.AttemptID == nil || finish.AttemptID == nil || *start.AttemptID != *finish.AttemptID || start.TurnID == nil || finish.TurnID == nil || *start.TurnID != *finish.TurnID || !start.OccurredAt.Before(finish.OccurredAt) || start.OccurredAt.Before(finalBindAt) {
			return out, ErrTaskConflict
		}
		var request struct {
			Provider string `json:"provider"`
			Model    string `json:"model"`
		}
		usage, responseErr := taskParallelModelPilotColdResponseV1(finish.Payload, actual.Route, r.ExpectedRootOutputSHA256[i], run.LastAssistantMessage, actual.MaxOutputTokens)
		if json.Unmarshal(start.Payload, &request) != nil || request.Model != actual.Model || request.Provider != providerKindForProtocol(actual.Protocol) || responseErr != nil {
			return out, ErrTaskConflict
		}
		bind := binds[n.ID]
		if bind.EventHash == "" {
			return out, ErrStateCorrupt
		}
		out.Roots[i] = TaskParallelModelPilotRootEvidenceV1{StepID: n.ID, RunID: n.Claim.RunID, SessionID: n.Claim.SessionID, CreationEventID: n.Claim.CreationEventID, ClaimEventHash: n.ClaimEventHash, CreationAnchor: *n.CreationAnchor, BoundAnchor: workflow.RunAnchor{Sequence: bind.Seq, EventHash: bind.EventHash}, TerminalAnchor: *n.RunHead, ModelRequestAnchor: workflow.RunAnchor{Sequence: start.Seq, EventHash: start.EventHash}, ModelResponseAnchor: workflow.RunAnchor{Sequence: finish.Seq, EventHash: finish.EventHash}, ModelRequestAt: start.OccurredAt, ModelResponseAt: finish.OccurredAt, AttemptID: string(*start.AttemptID), TurnID: string(*start.TurnID), PromptSHA256: r.RootPromptSHA256[i], ResponseSHA256: taskParallelEvidenceDigestV2([]byte(run.LastAssistantMessage)), Output: *n.Output, Usage: usage}
		out.ModelRequests++
	}
	if out.Roots[0].RunID == out.Roots[1].RunID || out.Roots[0].SessionID == out.Roots[1].SessionID || out.Roots[0].CreationEventID == out.Roots[1].CreationEventID || out.Roots[0].AttemptID == out.Roots[1].AttemptID || out.Roots[0].TurnID == out.Roots[1].TurnID || out.Roots[0].ClaimEventHash != out.Roots[1].ClaimEventHash {
		return out, ErrTaskConflict
	}
	return out, nil
}

// TaskParallelModelPilotResultV1 分开呈现物理传输与工作流证据。
type TaskParallelModelPilotResultV1 struct {
	Evidence               *TaskParallelModelPilotEvidenceV1         `json:"evidence,omitempty"`
	PhysicalRequests       []TaskParallelModelPilotPhysicalRequestV1 `json:"physical_requests"`
	ClientIntervalsOverlap bool                                      `json:"client_intervals_overlap"`
}

// taskParallelModelPilotPhysicalPairV1 核对两个独立角色的完成记录与时间交集。
func taskParallelModelPilotPhysicalPairV1(rows []TaskParallelModelPilotPhysicalRequestV1) (bool, error) {
	if len(rows) != 2 || rows[0].Role == rows[1].Role || rows[0].BodySHA256 == rows[1].BodySHA256 {
		return false, ErrTaskConflict
	}
	for _, row := range rows {
		if (row.Role != "research-a" && row.Role != "research-b") || row.Ordinal != 1 || row.Failed || !row.Closed || row.HTTPStatus != http.StatusOK || row.StartAt.IsZero() || !row.StartAt.Before(row.EndAt) || !validIssueDigest(row.BodySHA256) || row.BodyBytes <= 0 {
			return false, ErrTaskConflict
		}
	}
	return rows[0].StartAt.Before(rows[1].EndAt) && rows[1].StartAt.Before(rows[0].EndAt), nil
}

// StartTaskParallelModelPilotV1 是显式本地 Host 首次双根入口。实际挂接、领取、Journal/双绑定屏障复用 V2；绝不启动尾链。
func (service Service) StartTaskParallelModelPilotV1(ctx context.Context, scope TaskScope, r TaskParallelModelPilotLaunchReviewV1, expectedDigest string, handoff []byte, hostID string, root *os.Root, onEvent EventSink) (TaskParallelModelPilotResultV1, error) {
	options := PreparedTaskFirstStartOptions{Revision: r.TaskRevision, WorkflowID: r.WorkflowID, DefinitionRevision: r.DefinitionRevision, OnEvent: onEvent}
	actual, err := service.ReviewTaskParallelModelPilotLaunchV1(ctx, scope, r.Provider, r.TaskID, options, handoff, r.GoalSequenceDigest, r.ExpectedRootOutputSHA256)
	if err != nil || !reflect.DeepEqual(actual, r) || expectedDigest != r.Digest || !validIssueDigest(expectedDigest) {
		return TaskParallelModelPilotResultV1{}, ErrTaskConflict
	}
	selection := RuntimeHostSelectedTask{Task: r.TaskID, Revision: r.TaskRevision, Workflow: string(r.WorkflowID), DefinitionRevision: r.DefinitionRevision}
	gate, err := OpenRuntimeHostParallelV2ClaimGate(ctx, scope.Workspace, scope.StateDir, hostID, workflow.TaskParallelPlanMode, selection, root)
	if err != nil {
		return TaskParallelModelPilotResultV1{}, err
	}
	secret, err := taskParallelPilotCredentialV1(scope.Config, r.Provider)
	if err != nil {
		return TaskParallelModelPilotResultV1{}, err
	}
	pilot := &taskParallelModelPilotRuntimeV1{review: r, audit: &taskParallelPilotAuditV1{}, secret: secret}
	view, err := service.attachPreparedGoalTaskParallelWithPilotV1(ctx, scope, r.TaskID, options, handoff, r.GoalSequenceDigest, gate, false, pilot)
	if err != nil {
		return TaskParallelModelPilotResultV1{}, err
	}
	_, err = service.driveTaskParallelV2WithPilot(ctx, scope, view, gate, handoff, r.GoalSequenceDigest, onEvent, nil, nil, pilot)
	out := TaskParallelModelPilotResultV1{PhysicalRequests: pilot.audit.snapshot()}
	if err != nil {
		return out, err
	}
	out.ClientIntervalsOverlap, err = taskParallelModelPilotPhysicalPairV1(out.PhysicalRequests)
	if err != nil {
		return out, err
	}
	evidence, err := service.ReadTaskParallelModelPilotEvidenceV1(ctx, scope, r)
	if err != nil {
		return out, err
	}
	for _, physical := range out.PhysicalRequests {
		matched := false
		for _, run := range evidence.Roots {
			if physical.Role == run.StepID && !physical.StartAt.Before(run.ModelRequestAt) && !physical.EndAt.After(run.ModelResponseAt) {
				matched = true
			}
		}
		if !matched {
			return out, ErrTaskConflict
		}
	}
	out.Evidence = &evidence
	return out, nil
}
