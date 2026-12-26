// [INPUT]: 实际准备/挂接的 V2 Task、冻结 Goal 交接、原私有 Host 控制及实际 workflow.db。
// [OUTPUT]: 一次原子双研究领取、独立真实 Run 绑定和按 Journal 收束的只读状态。
// [POS]: 当前明确固定响应隔离范围；无通用恢复、返工、委派或生产入口。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/artifact"
	"github.com/fxbin/cairn/internal/runtime/lock"
)

const taskParallelNoCredentialV2 = "CAIRN_TASK_PARALLEL_V2_NO_KEY"

// TaskParallelStatusV2 是逐节点持久事实的只读回显，不复用线性恢复下标。
type TaskParallelStatusV2 struct {
	HeadHash                 string                     `json:"head_hash"`
	ReadyNodes               []string                   `json:"ready_nodes"`
	ActiveNodes              []string                   `json:"active_nodes"`
	Nodes                    []TaskParallelNodeStatusV2 `json:"nodes"`
	VerificationDigest       string                     `json:"verification_digest,omitempty"`
	ResearchProvenanceDigest string                     `json:"research_provenance_digest,omitempty"`
	WorkspaceObservation     string                     `json:"workspace_observation,omitempty"`
}

// TaskParallelNodeStatusV2 区别领取、已创建绑定及真实已观察头；不推断进程存活。
type TaskParallelNodeStatusV2 struct {
	StepID          string              `json:"step_id"`
	State           string              `json:"state"`
	RunID           domain.RunID        `json:"run_id,omitempty"`
	ClaimEventHash  string              `json:"claim_event_hash,omitempty"`
	CreationEventID string              `json:"creation_event_id,omitempty"`
	SessionID       string              `json:"session_id,omitempty"`
	CreationAnchor  *workflow.RunAnchor `json:"creation_anchor,omitempty"`
	RunHead         *workflow.RunAnchor `json:"run_head,omitempty"`
	Allowance       uint64              `json:"allowance,omitempty"`
	ModelRequests   uint64              `json:"model_requests,omitempty"`
	Output          *contract.Ref       `json:"output,omitempty"`
	RunPhase        string              `json:"run_phase,omitempty"`
}

// taskParallelExecutionScopeV2 仅容许明确隔离的固定响应本机范围；不借真实工作区、凭据或默认目录。
func taskParallelExecutionScopeV2(input TaskScope) (TaskScope, string, error) {
	cfg := input.Config
	dest, err := url.Parse(cfg.Provider.BaseURL)
	if err != nil || dest == nil || dest.Scheme != "http" || !net.ParseIP(dest.Hostname()).IsLoopback() || dest.Port() == "" ||
		dest.User != nil || dest.RawQuery != "" || dest.Fragment != "" || cfg.Provider.Admission != config.ProviderAdmissionRequired ||
		cfg.Provider.APIKeyEnv != taskParallelNoCredentialV2 || cfg.Provider.Protocol != config.ProtocolOpenAIChatCompletions ||
		cfg.Preset != config.PresetCoding || cfg.Policy.Write != "ask" || cfg.Policy.Exec != "ask" || cfg.Tools != (config.ToolsConfig{}) ||
		cfg.MCP != nil || cfg.Skills != nil || len(cfg.Hooks) != 0 || cfg.Telemetry.Enabled || cfg.Context.TaskHandoff != nil ||
		len(cfg.Verification.VolatilePaths) != 0 {
		return TaskScope{}, "", fmt.Errorf("%w: task parallel V2 requires a credential-free admitted loopback fixture, without optional capabilities", ErrTaskTransition)
	}
	return taskParallelDisposableScopeV2(input)
}

// taskParallelDisposableScopeV2 共用旧固定私有目录边界；不会单独授予任何 Provider 权限。
func taskParallelDisposableScopeV2(input TaskScope) (TaskScope, string, error) {
	workspace, state := input.Workspace, input.StateDir
	parent := filepath.Dir(workspace)
	if !filepath.IsAbs(workspace) || !filepath.IsAbs(state) || filepath.Clean(workspace) != workspace || filepath.Clean(state) != state ||
		filepath.Base(workspace) != "workspace" || filepath.Base(state) != "state" || filepath.Dir(state) != parent ||
		filepath.Base(filepath.Dir(parent)) != "task-parallel-v2-proof" || filepath.Base(filepath.Dir(filepath.Dir(parent))) != ".vidt" {
		return TaskScope{}, "", fmt.Errorf("%w: task parallel V2 requires explicit private disposable sibling roots", ErrTaskConflict)
	}
	for _, path := range []string{filepath.Dir(parent), parent, workspace, state} {
		canonical, err := filepath.EvalSymlinks(path)
		info, infoErr := os.Lstat(path)
		if err != nil || canonical != path || infoErr != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
			return TaskScope{}, "", fmt.Errorf("%w: task parallel V2 fixture root is not canonical and private", ErrTaskConflict)
		}
	}
	scope, hash, err := taskParallelPlanScope(input)
	if err != nil || scope.Workspace != workspace || scope.StateDir != state {
		return TaskScope{}, "", errors.Join(ErrTaskConflict, err)
	}
	return scope, hash, nil
}

// taskParallelNodeConfigV2 以真实冻结节点角色派生有效权限，不使用旧线性位置猜测 Worker。
func taskParallelNodeConfigV2(base config.Config, definition WorkflowDefinition, node WorkflowNode) (config.Config, error) {
	if err := definition.ValidateTaskParallelV2(); err != nil {
		return config.Config{}, err
	}
	matched := false
	for _, n := range definition.Nodes {
		if reflect.DeepEqual(n, node) {
			matched = true
			break
		}
	}
	if !matched {
		return config.Config{}, ErrTaskConflict
	}
	switch node.ID {
	case "research-a", "research-b", "review":
		return verifierConfig(base)
	case "worker":
		base.Verification.Commands = nil
		base.Verification.AutoAfterPatch = false
		return base, config.Validate(base)
	case "program":
		return base, config.Validate(base)
	default:
		return config.Config{}, ErrTaskConflict
	}
}

// taskParallelConfigsV2 核对所有执行角色的冻结有效配置；人工门没有 Run。
func taskParallelConfigsV2(base config.Config, definition WorkflowDefinition) (map[string]config.Config, workflow.TaskParallelConfigFingerprintsV2, error) {
	configs := make(map[string]config.Config, 5)
	for _, n := range definition.Nodes {
		if n.Kind == workflow.StepKindAccept {
			continue
		}
		c, err := taskParallelNodeConfigV2(base, definition, n)
		if err != nil {
			return nil, workflow.TaskParallelConfigFingerprintsV2{}, err
		}
		configs[n.ID] = c
	}
	return configs, workflow.TaskParallelConfigFingerprintsV2{
		ResearchA: configs["research-a"].Fingerprint(), ResearchB: configs["research-b"].Fingerprint(),
		Worker: configs["worker"].Fingerprint(), Program: configs["program"].Fingerprint(), Review: configs["review"].Fingerprint(),
	}, nil
}

// taskParallelDefinitionBodyV2 读取原定义制品，不生成替代定义或用最新修订回填。
func taskParallelDefinitionBodyV2(stateDir, hash string, ref WorkflowDefinitionRef) (WorkflowDefinition, []byte, error) {
	def, err := readWorkflowDefinitionArtifact(stateDir, hash, ref)
	if err != nil {
		return WorkflowDefinition{}, nil, err
	}
	if err := def.ValidateTaskParallelV2(); err != nil {
		return WorkflowDefinition{}, nil, err
	}
	body, err := (&artifact.Store{Root: manifestArtifactRoot(stateDir, hash)}).OpenBounded(ref.Artifact, workflow.MaxDefinitionArtifactBytes)
	if err != nil || int64(len(body)) != ref.Artifact.Bytes {
		return WorkflowDefinition{}, nil, errors.Join(ErrStateCorrupt, err)
	}
	return def, body, nil
}

// taskParallelHeadV2 由完整真实存储回读取得预期链头。
func taskParallelHeadV2(s *workflow.TaskParallelSnapshotV2) workflowsqlite.TaskParallelHeadV2 {
	return workflowsqlite.TaskParallelHeadV2{Sequence: s.HeadSeq, Hash: s.HeadHash}
}

// appendTaskParallelV2 一次提交当前实际链头及唯一事件；任何未知回执停止推进。
func appendTaskParallelV2(ctx context.Context, store *workflowsqlite.Store, id workflow.ID, hash string, head workflowsqlite.TaskParallelHeadV2, body []byte, kind workflow.EventType, payload any) error {
	raw, err := workflow.EncodeTaskParallelPayloadV2(payload)
	if err != nil {
		return err
	}
	r, err := store.AppendTaskParallelV2(ctx, head, workflow.EventDraft{WorkflowID: id, WorkspaceHash: hash, Type: kind, OccurredAt: time.Now().UTC(), Payload: raw}, domain.NewID("wfe"), body)
	if err != nil {
		return err
	}
	if !r.Confirmed {
		return workflowsqlite.ErrTaskParallelCommitUnconfirmedV2
	}
	return nil
}

// createTaskParallelInstanceV2 仅供原 Task 挂接锁内核验后调用；创建事实本身不能启动根。
func createTaskParallelInstanceV2(ctx context.Context, scope TaskScope, current task.Task, definition WorkflowDefinition, ref WorkflowDefinitionRef, goalID TaskID, goalRevision uint64, goalSeq string, gate *RuntimeHostParallelV2ClaimGate) error {
	return createTaskParallelInstanceWithPilotV1(ctx, scope, current, definition, ref, goalID, goalRevision, goalSeq, gate, nil)
}

func createTaskParallelInstanceWithPilotV1(ctx context.Context, scope TaskScope, current task.Task, definition WorkflowDefinition, ref WorkflowDefinitionRef, goalID TaskID, goalRevision uint64, goalSeq string, gate *RuntimeHostParallelV2ClaimGate, pilot *taskParallelModelPilotRuntimeV1) error {
	scope, hash, err := taskParallelScopeWithPilotV1(scope, pilot)
	if err != nil {
		return err
	}
	b := current.WorkflowBinding
	if b == nil || b.PlanMode != workflow.TaskParallelPlanMode || b.Attached || current.State != task.Active || current.WorkspaceHash != hash ||
		current.Revision != b.AuthorizedRevision+1 || b.PreparedGoalSequenceDigest != goalSeq || b.GoalSequenceDigest != "" ||
		b.ConfigFingerprint != scope.Config.Fingerprint() || ref != taskWorkflowDefinitionRef(*b) || gate == nil ||
		gate.scope.Workspace != scope.Workspace || gate.scope.StateDir != scope.StateDir || gate.selection.Task != current.ID ||
		gate.selection.Revision != current.Revision || gate.selection.Workflow != b.WorkflowID || gate.selection.DefinitionRevision != b.DefinitionRevision {
		return ErrTaskConflict
	}
	if err := validateTaskWorkflowBinding(current); err != nil {
		return err
	}
	if err := validateTaskWorkflowDefinition(current, &definition); err != nil {
		return err
	}
	actual, body, err := taskParallelDefinitionBodyV2(scope.StateDir, hash, ref)
	if err != nil || !reflect.DeepEqual(actual, definition) {
		return errors.Join(ErrStateCorrupt, err)
	}
	configs, fingerprints, err := taskParallelConfigsV2(scope.Config, definition)
	if err != nil {
		return err
	}
	for _, id := range []string{"research-a", "research-b", "worker", "review"} {
		if err := enforceAdmissionGate(scope.StateDir, hash, configs[id]); err != nil {
			return err
		}
	}
	if err := gate.check(ctx); err != nil {
		return err
	}
	store, err := openWorkflowStoreExisting(scope.StateDir, hash)
	if err != nil {
		return err
	}
	defer store.Close()
	if _, err := store.ReadTaskParallelV2(ctx, workflow.ID(b.WorkflowID), body); !errors.Is(err, sql.ErrNoRows) {
		return errors.Join(ErrTaskConflict, err)
	}
	payload := workflow.TaskParallelCreatedPayloadV2{PlanMode: b.PlanMode, TaskID: string(current.ID), AuthorizedRevision: b.AuthorizedRevision, PreparedRevision: current.Revision,
		ReviewedPlanDigest: b.ReviewedPlanDigest, GoalID: string(goalID), GoalRevision: goalRevision, GoalSequenceDigest: goalSeq, HostLaunch: gate.LaunchRecord(), Definition: ref,
		AcceptanceDigest: current.Definition.AcceptanceDigest, BaseConfigFingerprint: b.ConfigFingerprint, EffectiveConfigs: fingerprints, AuthorizationSource: workflow.TaskWorkflowAuthorization}
	if err := appendTaskParallelV2(ctx, store, workflow.ID(b.WorkflowID), hash, workflowsqlite.TaskParallelHeadV2{Hash: workflow.GenesisHash}, body, workflow.TaskParallelCreatedV2, payload); err != nil {
		return err
	}
	return gate.check(ctx)
}

// taskParallelOwnedReadV2 冷读实际已挂接 Task、原冻结计划及唯一 V2 创建事实，不读排练库。
func taskParallelOwnedReadV2(ctx context.Context, stateDir, hash string, current task.Task) (WorkflowDefinition, []byte, workflowsqlite.TaskParallelReadV2, error) {
	b := current.WorkflowBinding
	if b == nil || b.PlanMode != workflow.TaskParallelPlanMode || !b.Attached || current.WorkspaceHash != hash {
		return WorkflowDefinition{}, nil, workflowsqlite.TaskParallelReadV2{}, ErrTaskConflict
	}
	if err := validateTaskWorkflowBinding(current); err != nil {
		return WorkflowDefinition{}, nil, workflowsqlite.TaskParallelReadV2{}, err
	}
	ref := taskWorkflowDefinitionRef(*b)
	def, body, err := taskParallelDefinitionBodyV2(stateDir, hash, ref)
	if err != nil {
		return def, nil, workflowsqlite.TaskParallelReadV2{}, err
	}
	if err := validateTaskWorkflowDefinition(current, &def); err != nil {
		return def, nil, workflowsqlite.TaskParallelReadV2{}, err
	}
	store, err := openWorkflowStoreReadOnly(stateDir, hash)
	if err != nil {
		return def, nil, workflowsqlite.TaskParallelReadV2{}, err
	}
	defer store.Close()
	r, err := store.ReadTaskParallelV2(ctx, workflow.ID(b.WorkflowID), body)
	if err != nil {
		return def, nil, r, err
	}
	s, c := r.Snapshot, r.Snapshot.Created
	if s.WorkspaceHash != hash || s.WorkflowID != workflow.ID(b.WorkflowID) || c.TaskID != string(current.ID) || c.AuthorizedRevision != b.AuthorizedRevision ||
		c.PreparedRevision != b.AuthorizedRevision+1 || c.GoalSequenceDigest != b.PreparedGoalSequenceDigest || c.GoalSequenceDigest != b.GoalSequenceDigest ||
		c.ReviewedPlanDigest != b.ReviewedPlanDigest || c.Definition != ref || c.BaseConfigFingerprint != b.ConfigFingerprint ||
		c.AcceptanceDigest != current.Definition.AcceptanceDigest || c.AuthorizationSource != workflow.TaskWorkflowAuthorization {
		return def, nil, r, ErrStateCorrupt
	}
	return def, body, r, nil
}

// taskParallelNodeV2From 只取实际重放中的原节点，拒绝没有声明的 Run 身份。
func taskParallelNodeV2From(s *workflow.TaskParallelSnapshotV2, id string) (workflow.TaskParallelNodeV2, error) {
	for _, n := range s.Nodes {
		if n.ID == id {
			return n, nil
		}
	}
	return workflow.TaskParallelNodeV2{}, ErrStateCorrupt
}

// projectTaskParallelWorkflowV2 按真实存储和 Journal 核查逐根状态，没有执行或自动结算副作用。
func projectTaskParallelWorkflowV2(ctx context.Context, stateDir, hash string, current task.Task) (*WorkflowStatusView, error) {
	def, _, read, err := taskParallelOwnedReadV2(ctx, stateDir, hash, current)
	if err != nil {
		return nil, err
	}
	return projectTaskParallelExecutionV1(ctx, stateDir, hash, current, def, read.Events, taskParallelExecutionStateFromV2(read.Snapshot))
}

// projectTaskParallelExecutionV1 只从实际世代、真实 Run Journal 与原制品重建公共节点状态。
func projectTaskParallelExecutionV1(ctx context.Context, stateDir, hash string, current task.Task, def WorkflowDefinition, events []workflow.Event, s *taskParallelExecutionStateV1) (*WorkflowStatusView, error) {
	if !s.valid() || len(events) == 0 {
		return nil, ErrStateCorrupt
	}
	status := &TaskParallelStatusV2{HeadHash: s.HeadHash, ReadyNodes: slices.Clone(s.ReadyNodes), ActiveNodes: []string{}, Nodes: []TaskParallelNodeStatusV2{}}
	view := &WorkflowStatusView{WorkflowID: string(s.WorkflowID), TaskID: string(current.ID), HostLaunch: &s.Created.HostLaunch, Definition: &s.Created.Definition,
		DefinitionName: def.Name, WorkspaceHash: hash, ConfigFingerprint: s.Created.BaseConfigFingerprint, PlanSHA256: s.Created.ReviewedPlanDigest, Authorization: s.Created.AuthorizationSource,
		CreatedAt: events[0].OccurredAt, Sequence: s.HeadSeq, Finished: s.Finished, FinishState: s.FinishState, FinishReason: s.FinishReason, ResumeIndex: -1, TaskState: string(current.State),
		PlanMode: s.Created.PlanMode, Phase: "parallel_ready"}
	for i, n := range s.Nodes {
		step := WorkflowStepView{ID: n.ID, Index: i, Kind: n.Kind, State: n.State, ErrorClass: n.ErrorClass}
		row := TaskParallelNodeStatusV2{StepID: n.ID, State: n.State, CreationAnchor: n.CreationAnchor, RunHead: n.RunHead, ModelRequests: n.ModelRequests, Output: n.Output}
		if n.Claim != nil {
			row.RunID, row.ClaimEventHash, row.CreationEventID, row.SessionID, row.Allowance = n.Claim.RunID, n.ClaimEventHash, n.Claim.CreationEventID, n.Claim.SessionID, n.Claim.Allowance
			step.RunID = n.Claim.RunID
			run, events, readErr := loadTaskParallelExecutionRunV1(ctx, stateDir, s, n)
			if readErr != nil {
				if n.State == workflow.TaskParallelClaimedV2 && (errors.Is(readErr, ErrWorkflowAttemptUnconfirmed) || errors.Is(readErr, os.ErrNotExist)) {
					row.RunPhase = "binding_unconfirmed"
				} else {
					return nil, readErr
				}
			} else {
				row.RunPhase = run.Phase()
				if n.State == workflow.TaskParallelClaimedV2 {
					row.RunPhase = "creation_unconfirmed"
				}
				if n.State == workflow.TaskParallelBoundV2 && run.Terminal() {
					row.RunPhase = "settlement_unconfirmed"
				}
				if i < 2 && run.Task != def.Nodes[i].Prompt {
					return nil, ErrStateCorrupt
				}
				if i < 2 && n.State == workflow.TaskParallelSucceededV2 {
					if n.Output == nil {
						return nil, ErrStateCorrupt
					}
					if _, err := verifyTaskParallelRootOutputV2(stateDir, hash, run, events, *n.Output); err != nil {
						return nil, err
					}
					observed, err := workflowObservedRunVersion(run, events)
					if err != nil || observed != n.WorkspaceObservation || observed != s.RootObservation {
						return nil, errors.Join(ErrStateCorrupt, err)
					}
				}
				if i >= 2 && n.State == workflow.TaskParallelSucceededV2 {
					if n.Output == nil {
						return nil, ErrStateCorrupt
					}
					observed, err := workflowObservedRunVersion(run, events)
					if err != nil || observed != n.WorkspaceObservation {
						return nil, errors.Join(ErrStateCorrupt, err)
					}
					switch n.ID {
					case "worker":
						prompt, err := taskParallelExecutionJoinPromptV1(ctx, stateDir, s)
						if err != nil || prompt != run.Task {
							return nil, errors.Join(ErrStateCorrupt, err)
						}
						if _, err := verifyTaskParallelExecutionWriterV1(stateDir, hash, s, run, events); err != nil {
							return nil, err
						}
						if _, err := verifyTaskParallelOutputV2(stateDir, hash, run, events, n.ID, nil, *n.Output); err != nil {
							return nil, err
						}
					case "program":
						if !run.VerificationSucceeded || run.LastMutationSeq != 0 || n.ModelRequests != 0 {
							return nil, ErrStateCorrupt
						}
						if _, err := verifyTaskParallelOutputV2(stateDir, hash, run, events, n.ID, nil, *n.Output); err != nil {
							return nil, err
						}
						if _, err := readTaskParallelExecutionReviewSourcesV1(ctx, stateDir, s); err != nil {
							return nil, err
						}
					case "review":
						var report *WorkflowVerificationReport
						if s.Finished && s.FinishState == workflow.RunStateCompleted {
							report, err = taskParallelExecutionAcceptedReportV1(ctx, stateDir, s)
						} else {
							report, err = taskParallelExecutionVerifiedReportV1(ctx, stateDir, s)
						}
						if err != nil {
							return nil, err
						}
						view.Verification = report
						status.VerificationDigest = n.VerificationDigest
						status.ResearchProvenanceDigest = n.ResearchProvenanceDigest
						status.WorkspaceObservation = n.WorkspaceObservation
					}
				}
			}
			step.RunPhase = row.RunPhase
			if n.State == workflow.TaskParallelClaimedV2 || n.State == workflow.TaskParallelBoundV2 || n.State == workflow.TaskParallelUncertainV2 {
				status.ActiveNodes = append(status.ActiveNodes, n.ID)
				view.Phase = "parallel_unsettled"
			}
			if n.State == workflow.TaskParallelUncertainV2 {
				view.RequiresReconcile = append(view.RequiresReconcile, n.ID)
			}
			if n.State == workflow.TaskParallelSucceededV2 && n.Output != nil {
				step.Output = workflow.StepIO{Ref: n.Output.SHA256, SHA: n.Output.SHA256, Summary: "run " + string(n.Claim.RunID)}
			}
		}
		view.Steps = append(view.Steps, step)
		status.Nodes = append(status.Nodes, row)
	}
	switch {
	case s.Finished:
		view.Phase = s.FinishState
	case len(status.ActiveNodes) != 0:
	case s.HumanReview:
		view.Phase = "waiting_human"
	case slices.Equal(s.ReadyNodes, []string{"worker"}):
		view.Phase = "parallel_join_ready"
	case len(s.ReadyNodes) == 0:
		view.Phase = "parallel_blocked"
	}
	if s.batch != nil {
		view.ParallelBatchV1 = &TaskParallelBatchStatusV1{TaskParallelStatusV2: *status, Batch: s.batch.Created.Batch, ExecutionDigest: s.batch.Created.ExecutionDigest}
	} else {
		view.ParallelV2 = status
	}
	return view, nil
}

// taskParallelWaveV2 仅在同一真实前台宿主与工作区排他锁存续期间允许原领取成员借锁。
type taskParallelWaveV2 struct {
	scope                  TaskScope
	hash                   string
	id                     workflow.ID
	body                   []byte
	planBody               []byte
	target                 *workflow.TaskParallelBatchTargetPinV1
	store                  *workflowsqlite.Store
	gate                   taskParallelLiveClaimGateV1
	lease                  *lock.Lock
	mu                     sync.Mutex
	assemblyMu             sync.Mutex
	active                 bool
	members                map[domain.RunID]*taskParallelRunV2
	assembled, bound       int
	bootsReady, boundReady chan struct{}
	second                 *taskParallelBatchSecondRootWaveV2
	pilot                  *taskParallelModelPilotRuntimeV1
	delivery               *decisionDeliveryWaveV1
	deliveryReview         *decisionDeliveryThroughReviewWaveV2
	deliveryBoundedReview  *decisionDeliveryThroughReviewBoundedWaveV3
}

// taskParallelRunV2 私有运行桥只由实际 V2 原子领取构造；不作为通用借锁入口。
type taskParallelRunV2 struct {
	wave                              *taskParallelWaveV2
	node                              workflow.TaskParallelNodeV2
	config                            config.Config
	prompt                            string
	plan                              *workflowScriptPlan
	approve                           TaskParallelToolApproverV2
	secondApprove                     TaskParallelBatchSecondToolApproverV2
	deliveryReviewApprovalUsed        bool
	deliveryBoundedReviewApprovalUsed bool
}

// checkScope 核对仍在持锁的本波实际成员与精确工作区、状态与有效配置。
func (p *taskParallelRunV2) checkScope(workspace, state, hash string, cfg config.Config) error {
	w := p.wave
	w.mu.Lock()
	defer w.mu.Unlock()
	if workflow.IsTaskParallelDecisionDeliveryWorkflowIDV3(w.id) != (w.deliveryBoundedReview != nil) || w.deliveryBoundedReview != nil && (!decisionDeliveryThroughReviewPlatformSupportedV2() || w.deliveryReview != nil || w.delivery != nil || w.second != nil || w.pilot != nil || !p.deliveryBoundedReviewRoleV3()) {
		return ErrTaskConflict
	}
	if workflow.IsTaskParallelDecisionDeliveryWorkflowIDV2(w.id) != (w.deliveryReview != nil) || w.deliveryReview != nil && (!decisionDeliveryThroughReviewPlatformSupportedV2() || w.delivery != nil || w.second != nil || w.pilot != nil || !p.deliveryReviewRoleV2()) {
		return ErrTaskConflict
	}
	if workflow.IsTaskParallelDecisionDeliveryWorkflowIDV1(w.id) != (w.delivery != nil) || w.delivery != nil && !p.deliveryRoleV1() {
		return ErrTaskConflict
	}
	if workflow.IsTaskParallelBatchSecondWorkflowIDV2(w.id) != (w.second != nil) ||
		w.second != nil && (w.second.gate == nil || w.gate != w.second.gate || !p.secondRoleAllowedV2()) || w.second == nil && p.secondApprove != nil {
		return ErrTaskConflict
	}
	if !w.active || w.lease == nil || p.node.Claim == nil || w.members[p.node.Claim.RunID] != p ||
		workspace != w.scope.Workspace || state != w.scope.StateDir || hash != w.hash || cfg.Fingerprint() != p.node.Claim.ConfigFingerprint {
		return ErrTaskConflict
	}
	return nil
}

// validateOptions 禁止普通续链、委派、审批制品及隐式记忆进入两个固定只读根。
func (p *taskParallelRunV2) validateOptions(o RunOptions) error {
	c := p.node.Claim
	if c == nil || o.Task != p.prompt || o.PreassignedRunID != c.RunID ||
		o.SessionID != c.SessionID || o.ParentRunID != "" || o.PrevRunID != "" || len(o.ParentTools) != 0 || o.RequireSessionTail ||
		o.ForkSource != nil || o.PriorContext != "" || o.PriorContextRef != nil || o.Steering != nil || o.workflowLink != nil ||
		o.sideAdmissionStateDir != nil || !o.DisableUserInstructions {
		return ErrTaskConflict
	}
	if p.wave.deliveryBoundedReview != nil {
		if !p.deliveryBoundedReviewRoleV3() || p.approve != nil || p.secondApprove != nil {
			return ErrTaskConflict
		}
		if p.node.ID == "program" {
			if c.Allowance != 0 || p.plan == nil || !reflect.DeepEqual(p.plan, o.workflowScript) || !reflect.DeepEqual(p.plan.Acceptance, o.Acceptance) {
				return ErrTaskConflict
			}
		} else if p.plan != nil || o.Acceptance != nil || o.workflowScript != nil {
			return ErrTaskConflict
		}
		return p.checkScope(o.Workspace, o.StateDir, p.wave.hash, o.Config)
	}
	if p.wave.deliveryReview != nil {
		if !p.deliveryReviewRoleV2() || p.approve != nil || p.secondApprove != nil {
			return ErrTaskConflict
		}
		if p.node.ID == "program" {
			if c.Allowance != 0 || p.plan == nil || !reflect.DeepEqual(p.plan, o.workflowScript) || !reflect.DeepEqual(p.plan.Acceptance, o.Acceptance) {
				return ErrTaskConflict
			}
		} else if p.plan != nil || o.Acceptance != nil || o.workflowScript != nil {
			return ErrTaskConflict
		}
		return p.checkScope(o.Workspace, o.StateDir, p.wave.hash, o.Config)
	}
	if p.wave.delivery != nil {
		if !p.deliveryRoleV1() || o.Acceptance != nil || o.workflowScript != nil {
			return ErrTaskConflict
		}
		return p.checkScope(o.Workspace, o.StateDir, p.wave.hash, o.Config)
	}
	switch p.node.ID {
	case "research-a", "research-b", "review":
		if p.approve != nil || p.secondApprove != nil || p.plan != nil || o.Acceptance != nil || o.workflowScript != nil {
			return ErrTaskConflict
		}
	case "worker":
		if !p.exactApproverV2() || p.plan != nil || o.Acceptance != nil || o.workflowScript != nil {
			return ErrTaskConflict
		}
	case "program":
		if !p.exactApproverV2() || p.plan == nil || !reflect.DeepEqual(p.plan, o.workflowScript) || !reflect.DeepEqual(p.plan.Acceptance, o.Acceptance) || c.Allowance != 0 {
			return ErrTaskConflict
		}
	default:
		return ErrTaskConflict
	}
	return p.checkScope(o.Workspace, o.StateDir, p.wave.hash, o.Config)
}

// assembleBoot 串行装配真实 Journal/Boot，防止初始化竞态，不串行 Run。
func (p *taskParallelRunV2) assembleBoot(service Service, o RunOptions) (*Boot, error) {
	p.wave.assemblyMu.Lock()
	defer p.wave.assemblyMu.Unlock()
	return service.assembleBootWithWaveScope(o.Workspace, o.StateDir, o.Config, o.OnEvent, false, p)
}

// awaitBoot 在任何活跃集读取和 Run 创建前等待全波真实装配。
func (p *taskParallelRunV2) awaitBoot(ctx context.Context) error {
	w := p.wave
	w.mu.Lock()
	w.assembled++
	if w.assembled == len(w.members) {
		close(w.bootsReady)
	}
	w.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-w.bootsReady:
		return w.gate.check(ctx)
	}
}

// validateActive 只允许同一次领取的现有真实兄弟身份，不借 delegate 或任意活跃 Run。
func (p *taskParallelRunV2) validateActive(ctx context.Context, boot *Boot, active []domain.RunProjection) error {
	w := p.wave
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.deliveryBoundedReview != nil {
		return p.deliveryBoundedReviewValidateActiveLockedV3(ctx, boot, active)
	}
	if w.deliveryReview != nil {
		return p.deliveryReviewValidateActiveLockedV2(ctx, boot, active)
	}
	if w.delivery != nil {
		return p.deliveryValidateActiveLockedV1(ctx, boot, active)
	}
	read, err := w.read(ctx)
	if err != nil {
		return err
	}
	for _, run := range active {
		member := w.members[run.ID]
		if member == nil || member == p {
			return ErrActiveRun
		}
		n, err := w.executionNodeV2(read.Snapshot, member.node.ID)
		if err != nil || n.Claim == nil || n.Claim.RunID != run.ID || n.ClaimEventHash != p.node.ClaimEventHash {
			return errors.Join(ErrActiveRun, err)
		}
		events, err := boot.Journal.Load(ctx, run.ID)
		if err != nil {
			return err
		}
		if _, err := w.readRunV2(ctx, read, n, events); err != nil {
			return errors.Join(ErrActiveRun, err)
		}
	}
	return nil
}

// storeLink 写入与已领取节点完全一致的反向归属及本 Run 独立请求预算。
func (p *taskParallelRunV2) storeLink(ctx context.Context, boot *Boot) (contract.Ref, error) {
	w := p.wave
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.deliveryBoundedReview != nil {
		return p.deliveryBoundedReviewStoreLinkLockedV3(ctx, boot)
	}
	if w.deliveryReview != nil {
		return p.deliveryReviewStoreLinkLockedV2(ctx, boot)
	}
	if w.delivery != nil {
		return p.deliveryStoreLinkLockedV1(ctx, boot)
	}
	r, err := w.read(ctx)
	if err != nil {
		return contract.Ref{}, err
	}
	n, err := w.executionNodeV2(r.Snapshot, p.node.ID)
	if err != nil || !reflect.DeepEqual(n, p.node) {
		return contract.Ref{}, errors.Join(ErrTaskConflict, err)
	}
	if err := requireWorkflowVerificationVersion(boot, n.ClaimObservation); err != nil {
		return contract.Ref{}, err
	}
	if w.second != nil {
		if w.second.tailStep != "" {
			return p.storeSecondTailLinkV2(ctx, r, n, boot)
		}
		return p.storeSecondRootLinkV2(r, n, boot)
	}
	reference, err := expectedTaskParallelExecutionReferenceV1(w.scope.StateDir, r.Snapshot, n)
	if err != nil {
		return contract.Ref{}, err
	}
	if n.ID == "program" {
		if reference.script == nil || p.plan == nil || !reflect.DeepEqual(*reference.script, *p.plan) {
			return contract.Ref{}, ErrStateCorrupt
		}
		if err := requireWorkflowVerificationVersion(boot, reference.script.SubjectVersion); err != nil {
			return contract.Ref{}, err
		}
	}
	ref, err := boot.Artifacts.Put(contract.MustEncodeRedactedJSON(reference.body), "application/json")
	ref.MediaType, ref.TruncatedPreview = reference.media, ""
	return ref, err
}

// bindCreated 在真实 RunCreated 已持久化后复核唯一新世代领取和原 Journal；全绑定前不得进入 Loop。
func (p *taskParallelRunV2) bindCreated(ctx context.Context, boot *Boot, first domain.Event) error {
	w := p.wave
	err := func() error {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.deliveryBoundedReview != nil {
			if err := p.deliveryBoundedReviewBindCreatedLockedV3(ctx, boot, first); err != nil {
				return err
			}
			w.bound++
			if w.bound == len(w.members) {
				close(w.boundReady)
			}
			return nil
		}
		if w.deliveryReview != nil {
			if err := p.deliveryReviewBindCreatedLockedV2(ctx, boot, first); err != nil {
				return err
			}
			w.bound++
			if w.bound == len(w.members) {
				close(w.boundReady)
			}
			return nil
		}
		if w.delivery != nil {
			if err := p.deliveryBindCreatedLockedV1(ctx, boot, first); err != nil {
				return err
			}
			w.bound++
			if w.bound == len(w.members) {
				close(w.boundReady)
			}
			return nil
		}
		read, err := w.read(ctx)
		if err != nil {
			return err
		}
		n, err := w.executionNodeV2(read.Snapshot, p.node.ID)
		if err != nil || !reflect.DeepEqual(n, p.node) || n.State != workflow.TaskParallelClaimedV2 {
			return errors.Join(ErrTaskConflict, err)
		}
		if w.second != nil {
			if err := w.verifySecondRootOwnerV2(ctx, read, n); err != nil {
				return err
			}
		} else if read.Snapshot.batch != nil {
			owner, err := w.store.ReadTaskParallelBatchRunOwnerV1(ctx, w.hash, n.Claim.RunID, w.body, w.planBody)
			if err != nil || owner.WorkflowID != w.id || !reflect.DeepEqual(owner.Node, n) || !reflect.DeepEqual(owner.Created, read.Snapshot.batch.Created) {
				return errors.Join(ErrStateCorrupt, err)
			}
		} else {
			owner, err := w.store.ReadTaskParallelRunOwnerV2(ctx, w.hash, n.Claim.RunID, w.body)
			if err != nil || owner.WorkflowID != w.id || !reflect.DeepEqual(owner.Node, n) {
				return errors.Join(ErrStateCorrupt, err)
			}
		}
		events, err := boot.Journal.Load(ctx, n.Claim.RunID)
		if err != nil || len(events) != 1 || events[0].EventHash != first.EventHash {
			return errors.Join(ErrStateCorrupt, err)
		}
		if _, err := w.readRunV2(ctx, read, n, events); err != nil {
			return err
		}
		if err := requireWorkflowVerificationVersion(boot, n.ClaimObservation); err != nil {
			return err
		}
		payload := workflow.TaskParallelBoundPayloadV2{ClaimEventHash: n.ClaimEventHash, StepID: n.ID, Attempt: 1, RunID: n.Claim.RunID,
			CreationEventID: n.Claim.CreationEventID, SessionID: n.Claim.SessionID, WorkspaceHash: w.hash, ConfigFingerprint: n.Claim.ConfigFingerprint,
			CreationAnchor: workflow.RunAnchor{Sequence: first.Seq, EventHash: first.EventHash}}
		if err := w.append(ctx, read.Snapshot, workflow.TaskParallelRunBoundV2, payload); err != nil {
			return err
		}
		w.bound++
		if w.bound == len(w.members) {
			close(w.boundReady)
		}
		return nil
	}()
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-w.boundReady:
		return w.gate.check(ctx)
	}
}

// taskParallelRootProviderV2 收窄实际固定 loopback 请求到三个原生只读工具，不改变 Policy。
type taskParallelRootProviderV2 struct {
	run *taskParallelRunV2
	ports.Provider
}

// Stream 不允许重定向的真实适配器；逐请求检查现有 Host 停止回执及完整只读工具面。
func (p taskParallelRootProviderV2) Stream(ctx context.Context, request ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	if err := p.run.wave.gate.check(ctx); err != nil {
		return err
	}
	if p.run.wave.second != nil {
		if p.run.wave.second.tailStep != "" {
			if err := p.run.checkSecondTailRequestV2(ctx, request); err != nil {
				return err
			}
		} else if err := p.run.checkSecondRootRequestV2(ctx, request); err != nil {
			return err
		}
	}
	if !slices.ContainsFunc(request.Messages, func(m ports.Message) bool { return m.Role == "user" && m.Content == p.run.prompt }) {
		return ErrVerifierTarget
	}
	if p.run.node.ID == "program" {
		return ErrTaskConflict
	}
	if p.run.wave.pilot != nil {
		return p.run.wave.pilot.streamRoot(ctx, p.run, p.Provider, request, emit)
	}
	writer := p.run.node.ID == "worker"
	allowed := func(name string) bool { return goalFanoutReadTool(name) || writer && name == "apply_patch" }
	if writer {
		request.Tools = slices.DeleteFunc(slices.Clone(request.Tools), func(t ports.ToolSpec) bool { return !allowed(t.Name) })
	}
	want := 3
	if writer {
		want = 4
	}
	if len(request.Tools) != want {
		return ErrTaskConflict
	}
	seen := map[string]bool{}
	for _, t := range request.Tools {
		if !allowed(t.Name) || seen[t.Name] {
			return ErrTaskConflict
		}
		seen[t.Name] = true
	}
	return p.Provider.Stream(ctx, request, func(event ports.ModelEvent) error {
		if event.ToolCall != nil {
			if !allowed(event.ToolCall.Name) || event.ToolCall.Name == "apply_patch" && !p.run.wave.patchAllowed(event.ToolCall.Arguments) {
				return ErrTaskConflict
			}
		}
		return emit(event)
	})
}

// settle 只从真实 Journal 冷读已绑定运行；未知或错证据不猜终态、不补领。
func (p *taskParallelRunV2) settle(ctx context.Context) (workflow.StepState, error) {
	w := p.wave
	if w.delivery != nil {
		return "", ErrTaskConflict
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	r, err := w.read(ctx)
	if err != nil {
		return "", err
	}
	n, err := w.executionNodeV2(r.Snapshot, p.node.ID)
	if err != nil || n.State != workflow.TaskParallelBoundV2 {
		return "", errors.Join(ErrWorkflowAttemptUnconfirmed, err)
	}
	run, events, err := w.loadRunV2(ctx, r, n)
	if err != nil {
		return "", err
	}
	if run.Task != p.prompt {
		return "", ErrStateCorrupt
	}
	last := events[len(events)-1]
	obs := workflow.TaskParallelObservedPayloadV2{ClaimEventHash: n.ClaimEventHash, StepID: n.ID, Attempt: 1, RunID: n.Claim.RunID, RunHead: workflow.RunAnchor{Sequence: last.Seq, EventHash: last.EventHash}}
	for _, e := range events {
		if e.Type == domain.EventModelRequestStarted {
			obs.ModelRequests++
		}
	}
	if !run.Terminal() {
		if last.Seq > 1 && w.bound == len(w.members) {
			obs.State = workflow.StepUncertain
			if err := w.append(ctx, r.Snapshot, workflow.TaskParallelAttemptObservedV2, obs); err != nil {
				return "", err
			}
		}
		return "", ErrWorkflowAttemptUnconfirmed
	}
	switch run.State {
	case domain.RunCompleted:
		if last.Type != domain.EventRunCompleted {
			return "", ErrStateCorrupt
		}
		version, err := workflowObservedRunVersion(run, events)
		if err != nil || n.ID != "worker" && version != n.ClaimObservation {
			return "", errors.Join(ErrStateCorrupt, err)
		}
		ws, _, err := workspaceFor(w.scope.Workspace, w.scope.Config)
		if err != nil {
			return "", err
		}
		actual, err := ws.ObservationView(w.scope.Config.Verification.VolatilePaths).Observation()
		if err != nil || actual != version {
			return "", errors.Join(ErrVerifierTarget, err)
		}
		if n.ID == "worker" {
			var evidence taskParallelWriterEvidenceV2
			if w.second != nil {
				evidence, err = verifyTaskParallelWriterExecutionForTargetV2(w.scope.StateDir, w.hash, run, events, &w.second.created.Batch.Target, false)
			} else {
				evidence, err = verifyTaskParallelExecutionWriterV1(w.scope.StateDir, w.hash, r.Snapshot, run, events)
			}
			if errors.Is(err, ErrVerifierTarget) {
				obs.State, obs.ErrorClass = workflow.StepFailed, "writer_patch_unverified"
				break
			}
			if err != nil {
				return "", err
			}
			if w.second != nil {
				if err := requireTaskParallelBatchSecondMarkerV2(w.scope, w.second.created.Batch.Target); err != nil {
					return "", err
				}
				if err := w.gate.check(ctx); err != nil {
					return "", err
				}
			} else if r.Snapshot.batch != nil {
				if err := requireTaskParallelBatchMarkerV1(w.scope, r.Snapshot.batch.Created.Batch.Target); err != nil {
					return "", err
				}
			} else if err := requireTaskParallelWriterMarkerV2(ws, evidence); err != nil {
				return "", err
			}
			current, err := ws.ObservationView(w.scope.Config.Verification.VolatilePaths).Observation()
			if err != nil || current != version {
				return "", errors.Join(ErrVerifierTarget, err)
			}
		}
		if n.ID == "program" {
			if !run.VerificationSucceeded {
				obs.State, obs.ErrorClass = workflow.StepFailed, "program_verification_failed"
				break
			}
			if w.second != nil {
				if err := verifyTaskParallelBatchSecondProgramV2(w.scope.StateDir, w.hash, r.Snapshot.second, run, events); err != nil {
					return "", err
				}
			} else if err := verifyTaskParallelExecutionProgramV1(w.scope.StateDir, w.hash, r.Snapshot, run, events); err != nil {
				return "", err
			}
			if p.plan == nil || p.plan.Acceptance == nil {
				return "", ErrStateCorrupt
			}
			criteria, err := verifierProgramContext(events, run, version, VerifierRequest{TargetRunID: run.ID, StateDir: w.scope.StateDir, Acceptance: *p.plan.Acceptance}, w.hash)
			if err != nil || len(criteria) == 0 {
				return "", errors.Join(ErrStateCorrupt, err)
			}
		}
		var report *WorkflowVerificationReport
		a, err := openArtifactStore(w.scope.StateDir, w.hash, w.scope.Config.Output)
		if err != nil {
			return "", err
		}
		if n.ID == "review" {
			var receipt []byte
			if w.second != nil {
				a, rawErr := w.secondRootRawV2()
				if rawErr != nil {
					return "", rawErr
				}
				report, receipt, err = taskParallelBatchSecondVerificationV2(ctx, w.scope.StateDir, taskParallelBatchSecondReadV2(r), a)
			} else {
				report, receipt, err = taskParallelExecutionVerificationV1(ctx, w.scope.StateDir, r.Snapshot)
			}
			if err != nil {
				if errors.Is(err, ErrVerifierTarget) {
					obs.State, obs.ErrorClass = workflow.StepFailed, "independent_review_unverified"
					break
				}
				return "", err
			}
			reviewRef, err := a.Put(receipt, "application/json")
			if err != nil {
				return "", err
			}
			reviewRef.TruncatedPreview = ""
			found := false
			for _, entry := range report.Coverage.Entries {
				if entry.ObjectID == workflowReviewCoverageID && entry.EvidenceRef != nil && *entry.EvidenceRef == reviewRef {
					found = true
				}
			}
			if !found {
				return "", ErrStateCorrupt
			}
			obs.VerificationDigest, err = workflowVerificationDigest(report)
			if err != nil {
				return "", err
			}
			if w.second != nil {
				obs.ResearchProvenanceDigest, err = taskParallelBatchSecondResearchDigestV2(report)
			} else {
				obs.ResearchProvenanceDigest, err = taskParallelExecutionResearchDigestV1(r.Snapshot, report)
			}
			if err != nil {
				return "", err
			}
		}
		raw, err := taskParallelOutputBytesV2(run, events, n.ID, report)
		if err != nil {
			return "", err
		}
		ref, err := a.Put(raw, "application/json")
		if err != nil {
			return "", err
		}
		ref.TruncatedPreview = ""
		if _, err := verifyTaskParallelOutputV2(w.scope.StateDir, w.hash, run, events, n.ID, report, ref); err != nil {
			return "", err
		}
		if (n.ID == "research-a" || n.ID == "research-b") && version != r.Snapshot.RootObservation {
			return "", ErrStateCorrupt
		}
		obs.State, obs.Output, obs.WorkspaceObservation = workflow.StepSucceeded, &ref, version
	case domain.RunFailed:
		if last.Type != domain.EventRunFailed {
			return "", ErrStateCorrupt
		}
		obs.State, obs.ErrorClass = workflow.StepFailed, "run_failed"
	case domain.RunCancelled:
		if last.Type != domain.EventRunCancelled {
			return "", ErrStateCorrupt
		}
		obs.State, obs.ErrorClass = workflow.StepCancelled, "cancelled"
	default:
		return "", ErrStateCorrupt
	}
	if err := w.append(ctx, r.Snapshot, workflow.TaskParallelAttemptObservedV2, obs); err != nil {
		return "", err
	}
	return obs.State, nil
}

// driveTaskParallelRootsV2 仅从实际已挂接的新 V2 实例的创建头一次派发双根；当前阶段停在唯一 Writer 前。
func (service Service) driveTaskParallelRootsV2(ctx context.Context, scope TaskScope, view TaskView, gate *RuntimeHostParallelV2ClaimGate, handoff []byte, goalSeq string, onEvent EventSink) (TaskView, error) {
	return service.driveTaskParallelV2(ctx, scope, view, gate, handoff, goalSeq, onEvent, nil)
}

// driveTaskParallelV2 在同一原实例和工作区租约内，可选由明确当前审批回调推进真实尾链。
func (service Service) driveTaskParallelV2(ctx context.Context, scope TaskScope, view TaskView, gate *RuntimeHostParallelV2ClaimGate, handoff []byte, goalSeq string, onEvent EventSink, approve TaskParallelToolApproverV2) (TaskView, error) {
	return service.driveTaskParallelV2WithQuiescence(ctx, scope, view, gate, handoff, goalSeq, onEvent, approve, nil)
}

func (service Service) driveTaskParallelV2WithQuiescence(ctx context.Context, scope TaskScope, view TaskView, gate *RuntimeHostParallelV2ClaimGate, handoff []byte, goalSeq string, onEvent EventSink, approve TaskParallelToolApproverV2, recorder **RuntimeHostV2ClosureRecorderV1) (TaskView, error) {
	return service.driveTaskParallelV2WithPilot(ctx, scope, view, gate, handoff, goalSeq, onEvent, approve, recorder, nil)
}

func (service Service) driveTaskParallelV2WithPilot(ctx context.Context, scope TaskScope, view TaskView, gate *RuntimeHostParallelV2ClaimGate, handoff []byte, goalSeq string, onEvent EventSink, approve TaskParallelToolApproverV2, recorder **RuntimeHostV2ClosureRecorderV1, pilot *taskParallelModelPilotRuntimeV1) (TaskView, error) {
	if (recorder != nil && approve != nil) || (pilot != nil && (approve != nil || recorder != nil)) {
		return view, ErrTaskConflict
	}
	scope, hash, err := taskParallelScopeWithPilotV1(scope, pilot)
	if err != nil || gate == nil || view.WorkflowBinding == nil {
		return view, errors.Join(ErrTaskConflict, err)
	}
	id := workflow.ID(view.WorkflowBinding.WorkflowID)
	instance, err := lockWorkflowInstance(scope.StateDir, hash, id)
	if err != nil {
		return view, err
	}
	defer instance.Release()
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return view, err
	}
	defer lease.Release()
	current, err := service.GetTask(ctx, scope, view.ID)
	if err != nil {
		return view, err
	}
	b := current.WorkflowBinding
	if b == nil || b.PlanMode != workflow.TaskParallelPlanMode || !b.Attached || current.State != task.Active || current.Revision != view.Revision ||
		b.WorkflowID != string(id) || b.ConfigFingerprint != scope.Config.Fingerprint() || b.GoalSequenceDigest != goalSeq ||
		gate.scope.Workspace != scope.Workspace || gate.scope.StateDir != scope.StateDir || gate.selection.Task != current.ID || gate.selection.Workflow != string(id) ||
		gate.selection.DefinitionRevision != b.DefinitionRevision || gate.selection.Revision+1 != current.Revision {
		return view, ErrTaskConflict
	}
	def, body, read, err := taskParallelOwnedReadV2(ctx, scope.StateDir, hash, current.Task)
	if err != nil {
		return view, err
	}
	s := read.Snapshot
	if s.HeadSeq != 1 || s.Created.HostLaunch != gate.LaunchRecord() || s.Created.GoalSequenceDigest != goalSeq || !slices.Equal(s.ReadyNodes, []string{"research-a", "research-b"}) {
		return view, ErrTaskConflict
	}
	scan, err := service.scanGoalParallelHandoffV2(ctx, scope, handoff)
	if err != nil || scan.preview.Status != goalNextBlocked || scan.preview.TaskID != current.ID || scan.preview.SequenceDigest != goalSeq ||
		string(scan.preview.GoalTaskID) != s.Created.GoalID || scan.preview.GoalRevision != s.Created.GoalRevision {
		return view, errors.Join(ErrTaskConflict, err)
	}
	configs, effective, err := taskParallelConfigsV2(scope.Config, def)
	if err != nil || effective != s.Created.EffectiveConfigs {
		return view, errors.Join(ErrConfigDrift, err)
	}
	for _, k := range []string{"research-a", "research-b", "worker", "review"} {
		if err := enforceAdmissionGate(scope.StateDir, hash, configs[k]); err != nil {
			return view, err
		}
	}
	j, err := openReadOnlyJournalContext(ctx, scope.StateDir, hash)
	if err == nil {
		active, loadErr := j.NonTerminalRuns(ctx, hash)
		closeErr := j.Close()
		if loadErr != nil || closeErr != nil {
			return view, errors.Join(loadErr, closeErr)
		}
		if len(active) != 0 {
			return view, ErrActiveRun
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return view, err
	}
	ws, _, err := workspaceFor(scope.Workspace, scope.Config)
	if err != nil {
		return view, err
	}
	observation, err := ws.ObservationView(scope.Config.Verification.VolatilePaths).Observation()
	if err != nil {
		return view, err
	}
	claim := workflow.TaskParallelWavePayloadV2{AttachedRevision: current.Revision, WorkspaceObservation: observation, Claims: []workflow.TaskParallelClaimV2{}}
	for _, k := range s.ReadyNodes {
		deps, err := s.Dependencies(k)
		if err != nil {
			return view, err
		}
		allowance := def.ParallelBudgets.ResearchA
		if k == "research-b" {
			allowance = def.ParallelBudgets.ResearchB
		}
		claim.Claims = append(claim.Claims, workflow.TaskParallelClaimV2{StepID: k, Attempt: 1, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), SessionID: domain.NewID("session"), ConfigFingerprint: configs[k].Fingerprint(), Allowance: allowance, Dependencies: deps})
	}
	claim.ClaimDigest, err = s.WaveDigestV2(claim)
	if err != nil {
		return view, err
	}
	store, err := openWorkflowStoreExisting(scope.StateDir, hash)
	if err != nil {
		return view, err
	}
	defer store.Close()
	err = gate.WithHostClaimGate(ctx, func() error {
		if pilot != nil {
			if err := pilot.checkLocked(scope, hash, current.Task, def, s.Created.Definition, goalSeq, handoff, true); err != nil || observation != pilot.review.WorkspaceObservation {
				return errors.Join(ErrTaskConflict, err)
			}
		}
		if approve != nil {
			if err := requireTaskParallelFixtureMarkerAbsentV2(scope); err != nil {
				return err
			}
		}
		return appendTaskParallelV2(ctx, store, id, hash, taskParallelHeadV2(s), body, workflow.TaskParallelWaveClaimedV2, claim)
	})
	if err != nil {
		return view, err
	}
	claimed, err := store.ReadTaskParallelV2(ctx, id, body)
	if err != nil {
		return view, err
	}
	w := &taskParallelWaveV2{scope: scope, hash: hash, id: id, body: body, store: store, gate: gate, lease: lease, active: true, members: map[domain.RunID]*taskParallelRunV2{}, bootsReady: make(chan struct{}), boundReady: make(chan struct{}), pilot: pilot}
	sink, runErr, setupErr := service.runTaskParallelClaimedRootsV1(ctx, w, taskParallelExecutionStateFromV2(claimed.Snapshot), claim, def, configs, onEvent)
	if setupErr != nil {
		return view, setupErr
	}
	if approve != nil && runErr == nil && ctx.Err() == nil {
		runErr = service.driveTaskParallelTailV2(ctx, scope, current, def, body, store, lease, gate, handoff, goalSeq, configs, sink, approve)
	}
	observe, stop := context.WithTimeout(context.WithoutCancel(ctx), workflowCommitTimeout)
	defer stop()
	// 如果两根均实际结算且任一失败/取消，只记录整链已证终态；未决不能收束。
	if readback, readErr := store.ReadTaskParallelV2(observe, id, body); readErr == nil {
		a, b := readback.Snapshot.Nodes[0], readback.Snapshot.Nodes[1]
		settled := func(n workflow.TaskParallelNodeV2) bool {
			return n.State == workflow.TaskParallelSucceededV2 || n.State == workflow.TaskParallelFailedV2 || n.State == workflow.TaskParallelCancelledV2
		}
		if !readback.Snapshot.Finished && settled(a) && settled(b) {
			state := ""
			if a.State == workflow.TaskParallelFailedV2 || b.State == workflow.TaskParallelFailedV2 {
				state = workflow.RunStateFailed
			} else if a.State == workflow.TaskParallelCancelledV2 || b.State == workflow.TaskParallelCancelledV2 {
				state = workflow.RunStateCancelled
			}
			if state != "" {
				runErr = errors.Join(runErr, appendTaskParallelV2(observe, store, id, hash, taskParallelHeadV2(readback.Snapshot), body, workflow.TaskParallelFinishedV2, workflow.TaskParallelFinishedPayloadV2{State: state, Reason: "已观察双研究根实际终态，停止后续节点"}))
			}
		}
	} else {
		runErr = errors.Join(runErr, readErr)
	}
	latest, err := service.GetTask(observe, scope, current.ID)
	if err != nil {
		return view, errors.Join(runErr, err)
	}

	if recorder != nil && runErr == nil {
		captured, err := service.captureRuntimeHostV2Quiescence(ctx, scope, latest, gate, handoff, goalSeq, instance, lease)
		if err != nil {
			return latest, err
		}
		*recorder = captured
	}
	return latest, runErr
}

// runTaskParallelClaimedRootsV1 只派发同一实际已持久原子领取的两根，保留全装配及全绑定门；不领取、不授权。
func (service Service) runTaskParallelClaimedRootsV1(ctx context.Context, w *taskParallelWaveV2, claimed *taskParallelExecutionStateV1, claim workflow.TaskParallelWavePayloadV2, def WorkflowDefinition, configs map[string]config.Config, onEvent EventSink) (EventSink, error, error) {
	if !claimed.valid() || w == nil || len(claim.Claims) != 2 || !reflect.DeepEqual([]string{claim.Claims[0].StepID, claim.Claims[1].StepID}, []string{"research-a", "research-b"}) {
		return nil, nil, ErrTaskConflict
	}
	for i, c := range claim.Claims {
		n, err := taskParallelExecutionNodeV1(claimed, c.StepID)
		if err != nil || n.State != workflow.TaskParallelClaimedV2 || n.Claim == nil || !reflect.DeepEqual(*n.Claim, c) {
			return nil, nil, errors.Join(ErrTaskConflict, err)
		}
		w.members[c.RunID] = &taskParallelRunV2{wave: w, node: n, config: configs[c.StepID], prompt: def.Nodes[i].Prompt}
	}
	return service.runTaskParallelRootMembersV2(ctx, w, onEvent)
}

// runTaskParallelRootMembersV2 只复用已由各专属领取构造的真实根成员和原两阶段绑定屏障。
func (service Service) runTaskParallelRootMembersV2(ctx context.Context, w *taskParallelWaveV2, onEvent EventSink) (EventSink, error, error) {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	errs := make(chan error, len(w.members))
	var sinkMu sync.Mutex
	var sink EventSink
	if onEvent != nil {
		sink = func(e domain.Event) { sinkMu.Lock(); defer sinkMu.Unlock(); onEvent(e) }
	}
	for _, member := range w.members {
		wg.Add(1)
		go func(p *taskParallelRunV2) {
			defer wg.Done()
			if err := w.gate.check(runCtx); err != nil {
				cancel()
				errs <- err
				return
			}
			runner := service
			runner.goalWorkerMemory = nil
			runner.NewProvider = func(cfg config.Config) (ports.Provider, error) {
				if cfg.Fingerprint() != p.config.Fingerprint() {
					return nil, ErrConfigDrift
				}
				var provider ports.Provider
				var err error
				if w.pilot != nil {
					provider, err = w.pilot.rootProvider(cfg, p)
				} else {
					provider, err = (Service{}).providerWithRequestPolicy(cfg, w.scope.Workspace, refuseBuilderRedirect, true, true)
				}
				if err != nil {
					return nil, err
				}
				return taskParallelRootProviderV2{run: p, Provider: provider}, nil
			}
			_, runErr := runner.run(runCtx, RunOptions{Task: p.prompt, Workspace: w.scope.Workspace, StateDir: w.scope.StateDir, Config: p.config, DisableUserInstructions: true,
				SessionID: p.node.Claim.SessionID, PreassignedRunID: p.node.Claim.RunID, taskParallelV2: p, OnEvent: sink}, nil)
			observe, stop := context.WithTimeout(context.WithoutCancel(runCtx), workflowCommitTimeout)
			defer stop()
			state, settleErr := p.settle(observe)
			if settleErr != nil {
				cancel()
				errs <- errors.Join(runErr, settleErr)
				return
			}
			if state != workflow.StepSucceeded {
				errs <- errors.Join(ErrTaskTransition, runErr)
				return
			}
			errs <- runErr
		}(member)
	}
	wg.Wait()
	close(errs)
	w.mu.Lock()
	w.active = false
	w.mu.Unlock()
	var runErr error
	for e := range errs {
		runErr = errors.Join(runErr, e)
	}
	return sink, runErr, nil
}
