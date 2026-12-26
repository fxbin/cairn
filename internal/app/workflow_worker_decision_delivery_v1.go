// [INPUT]: 宿主控制用例提供本机身份核验。专属新模式已审原合成 Task、独立 MiniMax 准入及同一显式 active Host。
// [OUTPUT]: 两个真实研究 Run、原来源绑定 D1/D2、唯一实际 Writer 原 Ask、独立冷读证据。
// [POS]: 显式合成试点入口；不授权或执行工具、恢复、尾链、Task/Goal 完成；旧路由不变。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	hostctrl "github.com/fxbin/cairn/internal/app/internal/host"
	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/lock"
)

// WorkerDecisionDeliveryLaunchReviewV1 仅审阅确定的本地合成替代策略及三次有界模型派发。
// 实际 Q/B 必须先产生并被冷核；此处没有伪造结果、工具批准或恢复权。
type WorkerDecisionDeliveryLaunchReviewV1 struct {
	Version           int                                       `json:"version"`
	Prepared          WorkerDecisionDeliveryPreparationReviewV1 `json:"prepared"`
	Provider          TaskParallelModelPilotProviderReviewV1    `json:"provider"`
	AdmissionDecision string                                    `json:"admission_decision"`
	AdmissionEvidence string                                    `json:"admission_evidence"`
	RootPromptSHA256  [2]string                                 `json:"root_prompt_sha256"`
	D1                workflow.WorkerDecisionHandoffProposalV1  `json:"d1"`
	D2                workflow.WorkerDecisionHandoffProposalV1  `json:"d2"`
	ModelRequestCap   uint64                                    `json:"model_request_cap"`
	Digest            string                                    `json:"digest"`
}

type WorkerDecisionDeliveryRunEvidenceV1 struct {
	StepID             string                                                `json:"step_id"`
	RunID              domain.RunID                                          `json:"run_id"`
	CreationAnchor     workflow.RunAnchor                                    `json:"creation_anchor"`
	RunHead            workflow.RunAnchor                                    `json:"run_head"`
	Dispatch           workflow.TaskParallelDecisionDeliveryDispatchRecordV1 `json:"dispatch"`
	PhysicalReceiptRef contract.Ref                                          `json:"physical_receipt_ref"`
	Physical           TaskParallelDecisionDeliveryPhysicalReceiptV1         `json:"physical"`
	Output             *contract.Ref                                         `json:"output,omitempty"`
}

// WorkerDecisionDeliveryEvidenceV1 是冷查的专属三角色事实，不表示任务验收、批准或活性。
type WorkerDecisionDeliveryEvidenceV1 struct {
	Version             int                                                     `json:"version"`
	WorkflowID          workflow.ID                                             `json:"workflow_id"`
	TaskID              TaskID                                                  `json:"task_id"`
	TaskRevision        uint64                                                  `json:"task_revision"`
	ExecutionDigest     string                                                  `json:"execution_digest"`
	Sequence            uint64                                                  `json:"sequence"`
	HeadHash            string                                                  `json:"head_hash"`
	Phase               string                                                  `json:"phase"`
	Runs                []WorkerDecisionDeliveryRunEvidenceV1                   `json:"runs"`
	SourceDigest        string                                                  `json:"source_digest"`
	SelectedD2EventHash string                                                  `json:"selected_d2_event_hash"`
	Delivery            workflow.WorkerDecisionDeliveryPinV1                    `json:"delivery"`
	WriterAsk           workflow.TaskParallelDecisionDeliveryWriterAskPayloadV1 `json:"writer_ask"`
	ActualModelRequests uint64                                                  `json:"actual_model_requests"`
	ToolApproved        bool                                                    `json:"tool_approved"`
	ToolExecuted        bool                                                    `json:"tool_executed"`
	GoalAdvanced        bool                                                    `json:"goal_advanced"`
}
type WorkerDecisionDeliveryExecutionV1 struct {
	PhysicalRequests []TaskParallelModelPilotPhysicalRequestV1 `json:"physical_requests"`
	Evidence         *WorkerDecisionDeliveryEvidenceV1         `json:"evidence,omitempty"`
}

func decisionDeliveryLaunchDigestV1(v WorkerDecisionDeliveryLaunchReviewV1) (string, error) {
	v.Digest = ""
	return canonicaljson.Fingerprint("cairn.worker-decision-delivery.launch-review.v1", v)
}

func decisionDeliveryLaunchFromPreparedV1(a workerDecisionDeliveryTaskArtifactsV1, provider TaskParallelModelPilotProviderReviewV1) (WorkerDecisionDeliveryLaunchReviewV1, error) {
	if a.Definition.ParallelBudgets == nil || !taskParallelModelPilotBudgetV1(a.Definition) || provider.Route != TaskParallelModelPilotDirectV1 ||
		a.Review.Identity.ProviderReviewDigest != provider.Digest || a.Review.WorkflowID == "" || len(a.Definition.Nodes) != 6 {
		return WorkerDecisionDeliveryLaunchReviewV1{}, ErrTaskConflict
	}
	decision, evidence, e := taskParallelModelPilotAdmissionV1(a.Scope, a.WorkspaceHash, provider)
	if e != nil {
		return WorkerDecisionDeliveryLaunchReviewV1{}, e
	}
	v := WorkerDecisionDeliveryLaunchReviewV1{Version: 1, Prepared: a.Review, Provider: provider, AdmissionDecision: decision, AdmissionEvidence: evidence,
		RootPromptSHA256: [2]string{taskParallelEvidenceDigestV2([]byte(a.Definition.Nodes[0].Prompt)), taskParallelEvidenceDigestV2([]byte(a.Definition.Nodes[1].Prompt))},
		D1:               workflow.WorkerDecisionHandoffProposalV1{Text: "fixture-old-choice", Rationale: "Superseded synthetic local proposal only; no authority."},
		D2:               workflow.WorkerDecisionHandoffProposalV1{Text: "fixture-result", Rationale: "Explicit pre-reviewed synthetic replacement; propose the absent marker only, without approval or execution."},
		ModelRequestCap:  workflow.TaskParallelDecisionDeliveryDispatchCapV1}
	v.Digest, e = decisionDeliveryLaunchDigestV1(v)
	return v, e
}

// ReviewWorkerDecisionDeliveryLaunchV1 只读核验新准备及本轮实际独立准入；不读取凭据或发请求。
func (service Service) ReviewWorkerDecisionDeliveryLaunchV1(ctx context.Context, scope TaskScope, id TaskID, handoff []byte, providerReview TaskParallelModelPilotProviderReviewV1) (WorkerDecisionDeliveryLaunchReviewV1, error) {
	a, e := readWorkerDecisionDeliveryTaskV1(ctx, scope, id, handoff, providerReview, false)
	if e != nil {
		return WorkerDecisionDeliveryLaunchReviewV1{}, e
	}
	store, e := openWorkflowStoreReadOnly(a.Scope.StateDir, a.WorkspaceHash)
	if e != nil {
		return WorkerDecisionDeliveryLaunchReviewV1{}, e
	}
	_, e = store.ReadTaskParallelDecisionDeliveryV1(ctx, a.Review.WorkflowID, a.DefinitionJSON)
	closeErr := store.Close()
	if !errors.Is(e, sql.ErrNoRows) || closeErr != nil {
		return WorkerDecisionDeliveryLaunchReviewV1{}, errors.Join(ErrTaskConflict, closeErr)
	}
	return decisionDeliveryLaunchFromPreparedV1(a, providerReview)
}

// OpenRuntimeHostParallelDecisionDeliveryClaimGateV1 是独立新身份入口，复用原控制文件实体验证。
// 不允许旧入口接受新 WID；仅已审新模式实际开始路径可调用。
func OpenRuntimeHostParallelDecisionDeliveryClaimGateV1(ctx context.Context, workspace, stateDir, hostID string, selection RuntimeHostSelectedTask, root *os.Root) (*RuntimeHostParallelV2ClaimGate, error) {
	if !workerDecisionDeliveryPlatformSupportedV1() {
		return nil, ErrWorkerDecisionDeliveryPlatformUnavailable
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	tail, ok := strings.CutPrefix(selection.Workflow, workflow.TaskParallelDecisionDeliveryWorkflowIDPrefixV1)
	raw, decodeErr := hex.DecodeString(tail)
	if root == nil || !ValidRuntimeHostControlID(hostID) || !hostctrl.ValidSelection(selection) || !ok || decodeErr != nil || len(raw) != 32 || hex.EncodeToString(raw) != tail || tail == workflow.GenesisHash {
		return nil, ErrRuntimeHostParallelV2Control
	}
	scope, e := ResolveRuntimeHostControlScope(workspace, stateDir)
	if e != nil || filepath.Clean(root.Name()) != hostctrl.ControlPath(scope, hostID) {
		return nil, ErrRuntimeHostParallelV2Control
	}
	base, e := scope.OpenRuntimeHostControlBase(false)
	if e != nil {
		return nil, ErrRuntimeHostParallelV2Control
	}
	defer base.Close()
	baseInfo, e := base.Stat(".")
	if e != nil {
		return nil, ErrRuntimeHostParallelV2Control
	}
	rootInfo, e := root.Stat(".")
	if e != nil || !rootInfo.IsDir() || rootInfo.Mode().Perm() != 0700 {
		return nil, ErrRuntimeHostParallelV2Control
	}
	si, e := root.Lstat(hostctrl.SelectionFile)
	if e != nil {
		return nil, ErrRuntimeHostParallelV2Control
	}
	li, e := root.Lstat(HostControlDispatchLock)
	if e != nil {
		return nil, ErrRuntimeHostParallelV2Control
	}
	gate := &RuntimeHostParallelV2ClaimGate{scope: scope, root: root, hostID: hostID, selection: selection, baseInfo: baseInfo, rootInfo: rootInfo, selectionInfo: si, lockInfo: li}
	if e = gate.check(ctx); e != nil {
		return nil, e
	}
	return gate, nil
}

func decisionDeliveryCreatedV1(a workerDecisionDeliveryTaskArtifactsV1, gate *RuntimeHostParallelV2ClaimGate, choice WorkerDecisionDeliveryLaunchReviewV1) (workflow.TaskParallelDecisionDeliveryCreatedPayloadV1, map[string]config.Config, error) {
	id := a.Review.Identity
	if choice.Prepared != a.Review || !validIssueDigest(choice.Digest) {
		return workflow.TaskParallelDecisionDeliveryCreatedPayloadV1{}, nil, ErrTaskConflict
	}
	configs, eff, e := taskParallelConfigsV2(a.Scope.Config, a.Definition)
	if e != nil {
		return workflow.TaskParallelDecisionDeliveryCreatedPayloadV1{}, nil, e
	}
	created := workflow.TaskParallelDecisionDeliveryCreatedPayloadV1{TaskParallelCreatedPayloadV2: workflow.TaskParallelCreatedPayloadV2{PlanMode: workflow.TaskParallelDecisionDeliveryModeV1, TaskID: id.TaskID, AuthorizedRevision: id.AuthorizedRevision, PreparedRevision: a.Task.Revision, ReviewedPlanDigest: id.ReviewedPlanDigest, GoalID: id.GoalID, GoalRevision: id.GoalRevision, GoalSequenceDigest: id.GoalSequenceDigest, HostLaunch: gate.LaunchRecord(), Definition: id.Definition, AcceptanceDigest: id.AcceptanceDigest, BaseConfigFingerprint: id.BaseConfigFingerprint, EffectiveConfigs: eff, AuthorizationSource: workflow.TaskWorkflowAuthorization}, Delivery: workflow.TaskParallelDecisionDeliveryBindingV1{Version: 1, StateScopeHash: id.StateScopeHash, ProviderReviewDigest: id.ProviderReviewDigest, DispatchCap: id.DispatchCap}, LaunchReviewDigest: choice.Digest}
	created.ExecutionDigest, e = workflow.TaskParallelDecisionDeliveryExecutionDigestV1(a.Review.WorkflowID, a.WorkspaceHash, created)
	return created, configs, e
}

func decisionDeliveryClaimWaveV1(ctx context.Context, a workerDecisionDeliveryTaskArtifactsV1, store *workflowsqlite.Store, gate *RuntimeHostParallelV2ClaimGate, lease *lock.Lock, choice WorkerDecisionDeliveryLaunchReviewV1, handoff []byte, configs map[string]config.Config, head uint64, roles []string) (*taskParallelWaveV2, error) {
	r, e := store.ReadTaskParallelDecisionDeliveryV1(ctx, a.Review.WorkflowID, a.DefinitionJSON)
	if e != nil || r.Snapshot.HeadSeq != head || !slices.Equal(r.Snapshot.ReadyNodes, roles) || r.Snapshot.Created.HostLaunch != gate.LaunchRecord() || r.Snapshot.Created.LaunchReviewDigest != choice.Digest {
		return nil, errors.Join(ErrTaskConflict, e)
	}
	s := r.Snapshot
	ws, _, e := workspaceFor(a.Scope.Workspace, a.Scope.Config)
	if e != nil {
		return nil, e
	}
	obs, e := ws.ObservationView(nil).Observation()
	if e != nil {
		return nil, e
	}
	// 每个阶段仍要求原合成 workspace 空且准入完全一致。
	review, e := ReviewTaskParallelModelPilotProviderV1(a.Scope, choice.Provider.Route)
	if e != nil || review != choice.Provider {
		return nil, ErrTaskConflict
	}
	d, ev, e := taskParallelModelPilotAdmissionV1(a.Scope, a.WorkspaceHash, choice.Provider)
	if e != nil || d != choice.AdmissionDecision || ev != choice.AdmissionEvidence {
		return nil, ErrTaskConflict
	}
	var prompts = map[string]string{}
	var pin *workflow.WorkerDecisionDeliveryPinV1
	claims := []workflow.TaskParallelClaimV2{}
	for _, role := range roles {
		p, v, e := decisionDeliveryPromptV1(ctx, a.Scope.StateDir, s, a.Definition, role, r.Events, a.DefinitionJSON)
		if e != nil {
			return nil, e
		}
		if role == "worker" {
			pin = v
		} else if v != nil {
			return nil, ErrTaskConflict
		}
		prompts[role] = p
		deps, e := s.Dependencies(role)
		if e != nil {
			return nil, e
		}
		if e = enforceAdmissionGate(a.Scope.StateDir, a.WorkspaceHash, configs[role]); e != nil {
			return nil, e
		}
		claims = append(claims, workflow.TaskParallelClaimV2{StepID: role, Attempt: 1, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), SessionID: domain.NewID("session"), ConfigFingerprint: configs[role].Fingerprint(), Allowance: 1, Dependencies: deps})
	}
	wave := workflow.TaskParallelDecisionDeliveryWavePayloadV1{TaskParallelWavePayloadV2: workflow.TaskParallelWavePayloadV2{AttachedRevision: a.Task.Revision, WorkspaceObservation: obs, Claims: claims}, ExecutionDigest: s.Created.ExecutionDigest, Delivery: pin}
	wave.ClaimDigest, e = s.WaveDigestV1(wave)
	if e != nil {
		return nil, e
	}
	if e = gate.WithHostClaimGate(ctx, func() error {
		_, err := appendDecisionDeliveryV1(ctx, store, s.WorkflowID, s.WorkspaceHash, decisionDeliveryHeadV1(s), a.DefinitionJSON, workflow.TaskParallelDecisionDeliveryWaveClaimedV1, wave)
		return err
	}); e != nil {
		return nil, e
	}
	claimed, e := store.ReadTaskParallelDecisionDeliveryV1(ctx, s.WorkflowID, a.DefinitionJSON)
	if e != nil || claimed.Snapshot.HeadSeq != head+1 {
		return nil, errors.Join(ErrTaskUnverified, e)
	}
	w := &taskParallelWaveV2{scope: a.Scope, hash: a.WorkspaceHash, id: s.WorkflowID, body: a.DefinitionJSON, store: store, gate: gate, lease: lease, active: true, members: map[domain.RunID]*taskParallelRunV2{}, bootsReady: make(chan struct{}), boundReady: make(chan struct{}), delivery: &decisionDeliveryWaveV1{created: s.Created, definition: a.Definition, dispatchReady: make(chan struct{}), dispatches: map[string]workflow.TaskParallelDecisionDeliveryDispatchRecordV1{}, choice: choice, handoff: bytes.Clone(handoff)}}
	for _, claim := range claims {
		n, e := decisionDeliveryNodeV1(claimed.Snapshot, claim.StepID)
		if e != nil || n.Claim == nil || !reflect.DeepEqual(*n.Claim, claim) || n.State != workflow.TaskParallelClaimedV2 {
			return nil, errors.Join(ErrTaskUnverified, e)
		}
		w.members[claim.RunID] = &taskParallelRunV2{wave: w, node: n, config: configs[n.ID], prompt: prompts[n.ID]}
	}
	return w, nil
}

func (service Service) runDecisionDeliveryWaveV1(ctx context.Context, w *taskParallelWaveV2, choice WorkerDecisionDeliveryLaunchReviewV1, secret string, audit *taskParallelPilotAuditV1, onEvent EventSink) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer func() { w.mu.Lock(); w.active = false; w.mu.Unlock() }()
	results := make(chan error, len(w.members))
	for _, p := range w.members {
		go func(p *taskParallelRunV2) {
			runner := service
			runner.goalWorkerMemory = nil
			var actual *decisionDeliveryProviderV1
			runner.NewProvider = func(cfg config.Config) (ports.Provider, error) {
				if cfg.Fingerprint() != p.config.Fingerprint() || actual != nil {
					return nil, ErrConfigDrift
				}
				v, e := newDecisionDeliveryProviderV1(cfg, choice.Provider, p.node.ID, p.prompt, choice.D2.Text, secret, audit, p.deliveryPreSendV1)
				if e == nil {
					actual = v
				}
				return v, e
			}
			r, runErr := runner.run(runCtx, RunOptions{Task: p.prompt, Workspace: w.scope.Workspace, StateDir: w.scope.StateDir, Config: p.config, DisableUserInstructions: true, SessionID: p.node.Claim.SessionID, PreassignedRunID: p.node.Claim.RunID, taskParallelV2: p, OnEvent: onEvent}, nil)
			if actual == nil || r.ID != p.node.Claim.RunID {
				results <- ErrWorkflowAttemptUnconfirmed
				return
			}
			results <- p.deliveryObserveV1(runCtx, actual, audit, runErr)
		}(p)
	}
	var all error
	for range w.members {
		if e := <-results; e != nil {
			cancel()
			all = errors.Join(all, e)
		}
	}
	return all
}

func decisionDeliveryRecordChoicesV1(ctx context.Context, a workerDecisionDeliveryTaskArtifactsV1, store *workflowsqlite.Store, gate *RuntimeHostParallelV2ClaimGate, choice WorkerDecisionDeliveryLaunchReviewV1) error {
	r, e := store.ReadTaskParallelDecisionDeliveryV1(ctx, a.Review.WorkflowID, a.DefinitionJSON)
	if e != nil || r.Snapshot.HeadSeq != 8 {
		return errors.Join(ErrTaskUnverified, e)
	}
	s := r.Snapshot
	var question string
	for _, id := range []string{"research-a", "research-b"} {
		n, e := decisionDeliveryNodeV1(s, id)
		if e != nil || n.Claim == nil || n.Output == nil {
			return errors.Join(ErrTaskUnverified, e)
		}
		events, e := decisionDeliveryReadJournalV1(ctx, a.Scope.StateDir, a.WorkspaceHash, n.Claim.RunID)
		if e != nil {
			return e
		}
		prompt, _, e := decisionDeliveryPromptV1(ctx, a.Scope.StateDir, s, a.Definition, id, nil, nil)
		if e != nil {
			return e
		}
		run, e := readDecisionDeliveryRunV1(ctx, a.Scope.StateDir, s, n, prompt, nil, events)
		if e != nil {
			return e
		}
		output, e := verifyTaskParallelRootOutputV2(a.Scope.StateDir, a.WorkspaceHash, run, events, *n.Output)
		if e != nil {
			return e
		}
		if decisionDeliveryRootAnswerV1(id, []byte(output.Response)) != nil || output.Truncated {
			return ErrTaskUnverified
		}
		ob, ok := s.RootReceipts[id]
		if !ok || ob.OutputTextSHA256 != taskParallelEvidenceDigestV2([]byte(output.Response)) || ob.OutputTextBytes != int64(len(output.Response)) {
			return ErrTaskUnverified
		}
		if _, e = readDecisionDeliveryPhysicalV1(a.Scope.StateDir, s, n, events, ob.PhysicalReceiptRef, ob.ResponseAnchor); e != nil {
			return e
		}
		if id == "research-a" {
			question, e = workflow.DecodeWorkerDecisionHandoffQuestionV1([]byte(output.Response))
			if e != nil {
				return e
			}
		}
	}
	source, e := s.QuestionSourceV1(question)
	if e != nil {
		return e
	}
	digest, e := source.Digest()
	if e != nil {
		return e
	}
	appendChoice := func(kind workflow.EventType, payload any) (workflow.Event, error) {
		var ev workflow.Event
		err := gate.WithHostClaimGate(ctx, func() error {
			var x error
			ev, x = appendDecisionDeliveryV1(ctx, store, s.WorkflowID, s.WorkspaceHash, decisionDeliveryHeadV1(s), a.DefinitionJSON, kind, payload)
			return x
		})
		if err != nil {
			return ev, err
		}
		fresh, err := store.ReadTaskParallelDecisionDeliveryV1(ctx, s.WorkflowID, a.DefinitionJSON)
		if err != nil || fresh.Snapshot.HeadSeq != ev.Seq || fresh.Snapshot.HeadHash != ev.EventHash {
			return ev, errors.Join(ErrWorkflowAttemptUnconfirmed, err)
		}
		s = fresh.Snapshot
		return ev, nil
	}
	q, e := appendChoice(workflow.TaskParallelDecisionDeliveryQuestionV1, workflow.TaskParallelDecisionDeliveryQuestionPayloadV1{ExecutionDigest: s.Created.ExecutionDigest, Source: source, Question: question})
	if e != nil {
		return e
	}
	d1, e := appendChoice(workflow.TaskParallelDecisionDeliveryProposalV1, workflow.TaskParallelDecisionDeliveryProposalPayloadV1{ExecutionDigest: s.Created.ExecutionDigest, SourceDigest: digest, PriorEventHash: q.EventHash, Proposal: choice.D1})
	if e != nil {
		return e
	}
	_, e = appendChoice(workflow.TaskParallelDecisionDeliverySupersessionV1, workflow.TaskParallelDecisionDeliveryProposalPayloadV1{ExecutionDigest: s.Created.ExecutionDigest, SourceDigest: digest, PriorEventHash: d1.EventHash, Proposal: choice.D2})
	return e
}

// StartWorkerDecisionDeliveryV1 只接受新准备、已审精确本地策略及原真实两次准入；同一前台持锁到 Writer Ask。
// 任一提交/网络/结果未知后停止；真实工具批准或执行、重派、后续节点均不在此入口。
func (service Service) StartWorkerDecisionDeliveryV1(ctx context.Context, scope TaskScope, handoff []byte, choice WorkerDecisionDeliveryLaunchReviewV1, expectedDigest, hostID string, host *os.Root, onEvent EventSink) (out WorkerDecisionDeliveryExecutionV1, err error) {
	if !workerDecisionDeliveryPlatformSupportedV1() {
		return out, ErrWorkerDecisionDeliveryPlatformUnavailable
	}
	audit := &taskParallelPilotAuditV1{}
	defer func() { out.PhysicalRequests = audit.snapshot() }()
	if expectedDigest == "" || choice.Digest != expectedDigest || choice.ModelRequestCap != 3 {
		return out, ErrTaskConflict
	}
	id := TaskID(choice.Prepared.Identity.TaskID)
	initial, e := service.ReviewWorkerDecisionDeliveryLaunchV1(ctx, scope, id, handoff, choice.Provider)
	if e != nil || initial != choice {
		return out, errors.Join(ErrTaskConflict, e)
	}
	a, e := readWorkerDecisionDeliveryTaskV1(ctx, scope, id, handoff, choice.Provider, false)
	if e != nil {
		return out, e
	}
	selection := RuntimeHostSelectedTask{Task: id, Revision: a.Task.Revision, Workflow: string(a.Review.WorkflowID), DefinitionRevision: a.DefinitionRef.Revision}
	gate, e := OpenRuntimeHostParallelDecisionDeliveryClaimGateV1(ctx, a.Scope.Workspace, a.Scope.StateDir, hostID, selection, host)
	if e != nil {
		return out, e
	}
	instance, e := lockWorkflowInstance(a.Scope.StateDir, a.WorkspaceHash, a.Review.WorkflowID)
	if e != nil {
		return out, e
	}
	defer func() { err = errors.Join(err, instance.Release()) }()
	lease, e := acquireWorkspaceLock(a.Scope.StateDir, a.WorkspaceHash)
	if e != nil {
		return out, e
	}
	defer func() { err = errors.Join(err, lease.Release()) }()
	a, e = readWorkerDecisionDeliveryTaskV1(ctx, scope, id, handoff, choice.Provider, false)
	if e != nil {
		return out, e
	}
	locked, e := decisionDeliveryLaunchFromPreparedV1(a, choice.Provider)
	if e != nil || locked != choice || gate.check(ctx) != nil {
		return out, ErrTaskConflict
	}
	store, e := openWorkflowStoreExisting(a.Scope.StateDir, a.WorkspaceHash)
	if e != nil {
		return out, e
	}
	defer func() { err = errors.Join(err, store.Close()) }()
	_, e = store.ReadTaskParallelDecisionDeliveryV1(ctx, a.Review.WorkflowID, a.DefinitionJSON)
	if !errors.Is(e, sql.ErrNoRows) {
		return out, ErrTaskConflict
	}
	j, e := openReadOnlyJournalContext(ctx, a.Scope.StateDir, a.WorkspaceHash)
	if e == nil {
		active, loadErr := j.NonTerminalRuns(ctx, a.WorkspaceHash)
		closeErr := j.Close()
		if loadErr != nil || closeErr != nil || len(active) != 0 {
			return out, errors.Join(ErrActiveRun, loadErr, closeErr)
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return out, e
	}
	// 不回退、不打印、不读取任意凭据文件；仅实际显式启动解析已审的进程环境引用。
	secret, e := taskParallelPilotCredentialV1(a.Scope.Config, choice.Provider)
	if e != nil {
		return out, ErrTaskConflict
	}
	created, configs, e := decisionDeliveryCreatedV1(a, gate, choice)
	if e != nil {
		return out, e
	}
	e = gate.WithHostClaimGate(ctx, func() error {
		_, x := appendDecisionDeliveryV1(ctx, store, a.Review.WorkflowID, a.WorkspaceHash, workflowsqlite.TaskParallelHeadV2{Sequence: 0, Hash: workflow.GenesisHash}, a.DefinitionJSON, workflow.TaskParallelDecisionDeliveryCreatedV1, created)
		return x
	})
	if e != nil {
		return out, e
	}
	a, e = service.attachWorkerDecisionDeliveryTaskLockedV1(ctx, a.Scope, id, handoff, choice.Provider, gate, choice.Digest)
	if e != nil {
		return out, e
	}
	w, e := decisionDeliveryClaimWaveV1(ctx, a, store, gate, lease, choice, handoff, configs, 1, []string{"research-a", "research-b"})
	if e != nil {
		return out, e
	}
	if e = service.runDecisionDeliveryWaveV1(ctx, w, choice, secret, audit, onEvent); e != nil {
		return out, e
	}
	if e = decisionDeliveryRecordChoicesV1(ctx, a, store, gate, choice); e != nil {
		return out, e
	}
	w, e = decisionDeliveryClaimWaveV1(ctx, a, store, gate, lease, choice, handoff, configs, 11, []string{"worker"})
	if e != nil {
		return out, e
	}
	if e = service.runDecisionDeliveryWaveV1(ctx, w, choice, secret, audit, onEvent); e != nil {
		return out, e
	}
	if e = gate.check(ctx); e != nil {
		return out, e
	}
	proof, e := service.ReadWorkerDecisionDeliveryEvidenceV1(ctx, a.Scope, handoff, choice)
	if e != nil || len(audit.snapshot()) != 3 {
		return out, errors.Join(ErrTaskUnverified, e)
	}
	out.Evidence = &proof
	return out, nil
}

// ReadWorkerDecisionDeliveryEvidenceV1 冷读完整实际 Ask，不能恢复 Host/派发或批准。
func (service Service) ReadWorkerDecisionDeliveryEvidenceV1(ctx context.Context, scope TaskScope, handoff []byte, choice WorkerDecisionDeliveryLaunchReviewV1) (WorkerDecisionDeliveryEvidenceV1, error) {
	var out WorkerDecisionDeliveryEvidenceV1
	a, e := readWorkerDecisionDeliveryTaskV1(ctx, scope, TaskID(choice.Prepared.Identity.TaskID), handoff, choice.Provider, true)
	if e != nil {
		return out, e
	}
	locked, e := decisionDeliveryLaunchFromPreparedV1(a, choice.Provider)
	if e != nil || locked != choice {
		return out, ErrTaskConflict
	}
	store, e := openWorkflowStoreReadOnly(a.Scope.StateDir, a.WorkspaceHash)
	if e != nil {
		return out, e
	}
	defer store.Close()
	r, e := store.ReadTaskParallelDecisionDeliveryV1(ctx, a.Review.WorkflowID, a.DefinitionJSON)
	if e != nil || r.Snapshot.HeadSeq != 15 || r.Snapshot.WriterAsk == nil || r.Snapshot.Delivery == nil || r.Snapshot.Supersession == nil || r.Snapshot.Supersession.Proposal != choice.D2 || r.Snapshot.Proposal == nil || r.Snapshot.Proposal.Proposal != choice.D1 {
		return out, errors.Join(ErrTaskUnverified, e)
	}
	s := r.Snapshot
	if s.Created.IdentityV1(s.WorkspaceHash) != a.Review.Identity || len(s.Dispatches) != 3 || s.Created.LaunchReviewDigest != choice.Digest {
		return out, ErrTaskUnverified
	}
	out = WorkerDecisionDeliveryEvidenceV1{Version: 1, WorkflowID: s.WorkflowID, TaskID: a.Task.ID, TaskRevision: a.Task.Revision, ExecutionDigest: s.Created.ExecutionDigest, Sequence: s.HeadSeq, HeadHash: s.HeadHash, Phase: "writer_waiting_approval", SourceDigest: s.Delivery.SourceDigest, SelectedD2EventHash: s.Delivery.SelectedD2EventHash, Delivery: *s.Delivery, WriterAsk: *s.WriterAsk, ActualModelRequests: 3}
	for _, id := range []string{"research-a", "research-b", "worker"} {
		n, e := decisionDeliveryNodeV1(s, id)
		if e != nil || n.Claim == nil || n.CreationAnchor == nil {
			return out, ErrTaskUnverified
		}
		owner, e := store.ReadTaskParallelDecisionDeliveryRunOwnerV1(ctx, a.WorkspaceHash, n.Claim.RunID, a.DefinitionJSON)
		if e != nil || owner.WorkflowID != s.WorkflowID || owner.Head != decisionDeliveryHeadV1(s) || !reflect.DeepEqual(owner.Created, s.Created) || !reflect.DeepEqual(owner.Node, n) {
			return out, ErrTaskUnverified
		}
		prompt, pin, e := decisionDeliveryPromptV1(ctx, a.Scope.StateDir, s, a.Definition, id, r.Events, a.DefinitionJSON)
		if e != nil {
			return out, e
		}
		events, e := decisionDeliveryReadJournalV1(ctx, a.Scope.StateDir, a.WorkspaceHash, n.Claim.RunID)
		if e != nil {
			return out, e
		}
		run, e := readDecisionDeliveryRunV1(ctx, a.Scope.StateDir, s, n, prompt, pin, events)
		if e != nil {
			return out, e
		}
		row := WorkerDecisionDeliveryRunEvidenceV1{StepID: id, RunID: n.Claim.RunID, CreationAnchor: *n.CreationAnchor, RunHead: decisionDeliveryAnchorV1(events[len(events)-1]), Dispatch: s.Dispatches[id], Output: n.Output}
		var response workflow.RunAnchor
		if decisionDeliveryRootRoleV1(id) {
			ob, ok := s.RootReceipts[id]
			if !ok || n.RunHead == nil || n.State != workflow.TaskParallelSucceededV2 || n.Output == nil || row.RunHead != *n.RunHead {
				return out, ErrTaskUnverified
			}
			output, e := verifyTaskParallelRootOutputV2(a.Scope.StateDir, a.WorkspaceHash, run, events, *n.Output)
			if e != nil || decisionDeliveryRootAnswerV1(id, []byte(output.Response)) != nil || ob.OutputTextSHA256 != taskParallelEvidenceDigestV2([]byte(output.Response)) || ob.OutputTextBytes != int64(len(output.Response)) {
				return out, ErrTaskUnverified
			}
			row.PhysicalReceiptRef, response = ob.PhysicalReceiptRef, ob.ResponseAnchor
		} else {
			row.PhysicalReceiptRef, response = s.WriterAsk.PhysicalReceiptRef, s.WriterAsk.ResponseAnchor
			ask, e := decisionDeliveryAskV1(s, n, run, events, row.PhysicalReceiptRef, response)
			if e != nil || ask != *s.WriterAsk {
				return out, ErrTaskUnverified
			}
		}
		row.Physical, e = readDecisionDeliveryPhysicalV1(a.Scope.StateDir, s, n, events, row.PhysicalReceiptRef, response)
		if e != nil || row.Physical.Semantic.Usage.CompletionTokens > choice.Provider.MaxOutputTokens {
			return out, errors.Join(ErrTaskUnverified, e)
		}
		out.Runs = append(out.Runs, row)
	}
	if a.Task.Revision != 3 || a.Task.Completion != nil || a.Goal.Completion != nil || a.Goal.Revision != choice.Prepared.Identity.GoalRevision {
		return out, ErrTaskUnverified
	}
	return out, nil
}
