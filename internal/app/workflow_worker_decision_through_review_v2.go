// [INPUT]: 已准备的 schema6 隔离任务、冻结真实准入和原唯一 Host 选择，以及两个独立明确审批回调。
// [OUTPUT]: 双独立研究、唯一明确写入、原程序和独立审查；运行停在人审，独立完成读者复用原不可变证据。
// [POS]: 仅显式原生隔离入口；无默认运行、恢复/重派、人工验收、TaskComplete、Goal 推进或 Memory。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"reflect"
	"slices"

	"github.com/fxbin/cairn/internal/canonicaljson"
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

// WorkerDecisionThroughReviewLaunchReviewV2 冻结原单项准备和实际准入；两个审批范围不是实际同意。
type WorkerDecisionThroughReviewLaunchReviewV2 struct {
	Version                    int                                       `json:"version"`
	Prepared                   WorkerDecisionDeliveryPreparationReviewV2 `json:"prepared"`
	Provider                   TaskParallelModelPilotProviderReviewV1    `json:"provider"`
	AdmissionDecision          string                                    `json:"admission_decision"`
	AdmissionEvidence          string                                    `json:"admission_evidence"`
	RootPromptSHA256           [2]string                                 `json:"root_prompt_sha256"`
	D1                         workflow.WorkerDecisionHandoffProposalV1  `json:"d1"`
	D2                         workflow.WorkerDecisionHandoffProposalV1  `json:"d2"`
	WriterApprovalScopeDigest  string                                    `json:"writer_approval_scope_digest"`
	ProgramApprovalScopeDigest string                                    `json:"program_approval_scope_digest"`
	ModelRequestCap            uint64                                    `json:"model_request_cap"`
	Digest                     string                                    `json:"digest"`
}

// WorkerDecisionThroughReviewRunEvidenceV2 仅实际 Run/dispatch/终态和原物理回执的安全元数据。
type WorkerDecisionThroughReviewRunEvidenceV2 struct {
	StepID              string                                                  `json:"step_id"`
	RunID               domain.RunID                                            `json:"run_id"`
	CreationAnchor      workflow.RunAnchor                                      `json:"creation_anchor"`
	RunHead             workflow.RunAnchor                                      `json:"run_head"`
	ModelRequests       uint64                                                  `json:"model_requests"`
	Dispatches          []workflow.TaskParallelDecisionDeliveryDispatchRecordV2 `json:"dispatches,omitempty"`
	PhysicalReceiptRefs []contract.Ref                                          `json:"physical_receipt_refs,omitempty"`
	PhysicalRequests    []TaskParallelModelPilotPhysicalRequestV1               `json:"physical_requests,omitempty"`
	Output              contract.Ref                                            `json:"output"`
}

// WorkerDecisionThroughReviewEvidenceV2 为已验证待人工审查，不表示接受、任务完成、授权恢复或推进 Goal。
type WorkerDecisionThroughReviewEvidenceV2 struct {
	Version                  int                                                              `json:"version"`
	WorkflowID               workflow.ID                                                      `json:"workflow_id"`
	TaskID                   TaskID                                                           `json:"task_id"`
	TaskRevision             uint64                                                           `json:"task_revision"`
	GoalID                   TaskID                                                           `json:"goal_id"`
	GoalRevision             uint64                                                           `json:"goal_revision"`
	ExecutionDigest          string                                                           `json:"execution_digest"`
	Sequence                 uint64                                                           `json:"sequence"`
	HeadHash                 string                                                           `json:"head_hash"`
	Phase                    string                                                           `json:"phase"`
	Delivery                 workflow.WorkerDecisionDeliveryPinV2                             `json:"delivery"`
	WriterAsk                workflow.TaskParallelDecisionDeliveryAskPayloadV2                `json:"writer_ask"`
	WriterApproval           workflow.TaskParallelDecisionDeliveryApprovalPayloadV2           `json:"writer_approval"`
	WriterObserved           workflow.TaskParallelDecisionDeliveryWriterObservedPayloadV2     `json:"writer_observed"`
	ProgramAsk               workflow.TaskParallelDecisionDeliveryAskPayloadV2                `json:"program_ask"`
	ProgramApproval          workflow.TaskParallelDecisionDeliveryApprovalPayloadV2           `json:"program_approval"`
	ProgramObserved          workflow.TaskParallelDecisionDeliveryProgramObservedPayloadV2    `json:"program_observed"`
	ReviewRead               workflow.TaskParallelDecisionDeliveryReviewReadObservedPayloadV2 `json:"review_read"`
	ReviewerObserved         workflow.TaskParallelDecisionDeliveryReviewerObservedPayloadV2   `json:"reviewer_observed"`
	Runs                     []WorkerDecisionThroughReviewRunEvidenceV2                       `json:"runs"`
	ReportRef                contract.Ref                                                     `json:"report_ref"`
	VerificationDigest       string                                                           `json:"verification_digest"`
	ResearchProvenanceDigest string                                                           `json:"research_provenance_digest"`
	WorkspaceObservation     string                                                           `json:"workspace_observation"`
	ActualModelRequests      uint64                                                           `json:"actual_model_requests"`
	HumanAccepted            bool                                                             `json:"human_accepted"`
	TaskCompleted            bool                                                             `json:"task_completed"`
	GoalAdvanced             bool                                                             `json:"goal_advanced"`
}

// WorkerDecisionThroughReviewExecutionV2 保留实际物理尝试证据；只有完整冷核才有 Evidence。
type WorkerDecisionThroughReviewExecutionV2 struct {
	PhysicalRequests []TaskParallelModelPilotPhysicalRequestV1 `json:"physical_requests"`
	Evidence         *WorkerDecisionThroughReviewEvidenceV2    `json:"evidence,omitempty"`
}

func decisionThroughReviewLaunchDigestV2(v WorkerDecisionThroughReviewLaunchReviewV2) (string, error) {
	v.Digest = ""
	return canonicaljson.Fingerprint("cairn-app-decision-through-review-launch-v2", v)
}

// 仅从已确认实际准入和新独立准备生成本次审阅，不读取凭据。
func decisionThroughReviewLaunchFromPreparedV2(a workerDecisionDeliveryTaskArtifactsV2, provider TaskParallelModelPilotProviderReviewV1) (WorkerDecisionThroughReviewLaunchReviewV2, error) {
	if a.Definition.ValidateTaskParallelV2() != nil || a.Definition.ParallelBudgets == nil || *a.Definition.ParallelBudgets != (workflow.TaskParallelBudgetsV2{ResearchA: 1, ResearchB: 1, Worker: 2, Review: 2}) ||
		a.Definition.MaxModelRequests != 6 || validateTaskParallelDecisionThroughReviewProviderV2(a.Scope.Config, provider) != nil || a.Review.Identity.ProviderReviewDigest != provider.Digest || len(a.Definition.Nodes) != 6 {
		return WorkerDecisionThroughReviewLaunchReviewV2{}, ErrTaskConflict
	}
	d, ev, e := taskParallelModelPilotAdmissionV1(a.Scope, a.WorkspaceHash, provider)
	w, e2 := workflow.TaskParallelDecisionDeliveryApprovalScopeDigestV2("worker")
	p, e3 := workflow.TaskParallelDecisionDeliveryApprovalScopeDigestV2("program")
	if e != nil || e2 != nil || e3 != nil {
		return WorkerDecisionThroughReviewLaunchReviewV2{}, errors.Join(ErrTaskConflict, e, e2, e3)
	}
	v := WorkerDecisionThroughReviewLaunchReviewV2{Version: 2, Prepared: a.Review, Provider: provider, AdmissionDecision: d, AdmissionEvidence: ev,
		RootPromptSHA256:          [2]string{taskParallelEvidenceDigestV2([]byte(a.Definition.Nodes[0].Prompt)), taskParallelEvidenceDigestV2([]byte(a.Definition.Nodes[1].Prompt))},
		D1:                        workflow.WorkerDecisionHandoffProposalV1{Text: "fixture-old-choice", Rationale: "Superseded synthetic local proposal only; no authority."},
		D2:                        workflow.WorkerDecisionHandoffProposalV1{Text: "fixture-result", Rationale: "Explicit pre-reviewed synthetic replacement; non-authorizing data, requires original separate approval."},
		WriterApprovalScopeDigest: w, ProgramApprovalScopeDigest: p, ModelRequestCap: workflow.TaskParallelDecisionDeliveryDispatchCapV2}
	v.Digest, e = decisionThroughReviewLaunchDigestV2(v)
	return v, e
}

// ReviewWorkerDecisionThroughReviewLaunchV2 冷读原新 Task 和实际准入；不挂接或请求。
func (service Service) ReviewWorkerDecisionThroughReviewLaunchV2(ctx context.Context, scope TaskScope, id TaskID, handoff []byte, providerReview TaskParallelModelPilotProviderReviewV1) (WorkerDecisionThroughReviewLaunchReviewV2, error) {
	if e := requireDecisionDeliveryThroughReviewProgramConfinementV2(scope); e != nil {
		return WorkerDecisionThroughReviewLaunchReviewV2{}, e
	}
	a, e := readWorkerDecisionDeliveryTaskV2(ctx, scope, id, handoff, providerReview, false, false)
	if e != nil {
		return WorkerDecisionThroughReviewLaunchReviewV2{}, e
	}
	store, e := openWorkflowStoreReadOnly(a.Scope.StateDir, a.WorkspaceHash)
	if e != nil {
		return WorkerDecisionThroughReviewLaunchReviewV2{}, e
	}
	_, e = store.ReadTaskParallelDecisionDeliveryV2(ctx, a.Review.WorkflowID, a.DefinitionJSON)
	ce := store.Close()
	if !errors.Is(e, sql.ErrNoRows) || ce != nil {
		return WorkerDecisionThroughReviewLaunchReviewV2{}, errors.Join(ErrTaskConflict, ce)
	}
	return decisionThroughReviewLaunchFromPreparedV2(a, providerReview)
}

func decisionThroughReviewCreatedV2(a workerDecisionDeliveryTaskArtifactsV2, gate *RuntimeHostParallelV2ClaimGate, choice WorkerDecisionThroughReviewLaunchReviewV2) (workflow.TaskParallelDecisionDeliveryCreatedPayloadV2, map[string]config.Config, error) {
	var z workflow.TaskParallelDecisionDeliveryCreatedPayloadV2
	id := a.Review.Identity
	if choice.Prepared != a.Review || !validIssueDigest(choice.Digest) {
		return z, nil, ErrTaskConflict
	}
	configs, eff, e := taskParallelConfigsV2(a.Scope.Config, a.Definition)
	if e != nil {
		return z, nil, e
	}
	created := workflow.TaskParallelDecisionDeliveryCreatedPayloadV2{TaskParallelCreatedPayloadV2: workflow.TaskParallelCreatedPayloadV2{PlanMode: workflow.TaskParallelDecisionDeliveryModeV2, TaskID: id.TaskID, AuthorizedRevision: id.AuthorizedRevision, PreparedRevision: a.Task.Revision, ReviewedPlanDigest: id.ReviewedPlanDigest, GoalID: id.GoalID, GoalRevision: id.GoalRevision, GoalSequenceDigest: id.GoalSequenceDigest, HostLaunch: gate.LaunchRecord(), Definition: id.Definition, AcceptanceDigest: id.AcceptanceDigest, BaseConfigFingerprint: id.BaseConfigFingerprint, EffectiveConfigs: eff, AuthorizationSource: workflow.TaskWorkflowAuthorization}, Delivery: workflow.TaskParallelDecisionDeliveryBindingV2{Version: 2, StateScopeHash: id.StateScopeHash, ProviderReviewDigest: id.ProviderReviewDigest, DispatchCap: id.DispatchCap}, LaunchReviewDigest: choice.Digest, WriterApprovalScopeDigest: choice.WriterApprovalScopeDigest, ProgramApprovalScopeDigest: choice.ProgramApprovalScopeDigest}
	created.ExecutionDigest, e = workflow.TaskParallelDecisionDeliveryExecutionDigestV2(a.Review.WorkflowID, a.WorkspaceHash, created)
	return created, configs, e
}

// 现时阶段再核原工作区和原归属，严格由实际上游成功解锁下一独立波。
func decisionThroughReviewClaimWaveV2(ctx context.Context, a workerDecisionDeliveryTaskArtifactsV2, store *workflowsqlite.Store, gate *RuntimeHostParallelV2ClaimGate, lease *lock.Lock, choice WorkerDecisionThroughReviewLaunchReviewV2, handoff []byte, configs map[string]config.Config, head uint64, roles []string, approve TaskParallelDecisionThroughReviewApproverV2, audit *taskParallelPilotAuditV1) (*taskParallelWaveV2, error) {
	r, e := store.ReadTaskParallelDecisionDeliveryV2(ctx, a.Review.WorkflowID, a.DefinitionJSON)
	if e != nil || r.Snapshot == nil || r.Snapshot.HeadSeq != head || !slices.Equal(r.Snapshot.ReadyNodes, roles) || r.Snapshot.Created.HostLaunch != gate.LaunchRecord() || r.Snapshot.Created.LaunchReviewDigest != choice.Digest {
		return nil, errors.Join(ErrTaskConflict, e)
	}
	s := r.Snapshot
	after := head >= 18
	current, e := readWorkerDecisionDeliveryTaskV2(ctx, a.Scope, a.Task.ID, handoff, choice.Provider, true, after)
	if e != nil || current.Review != a.Review || current.Task.Revision != a.Task.Revision {
		return nil, errors.Join(ErrTaskConflict, e)
	}
	locked, e := decisionThroughReviewLaunchFromPreparedV2(current, choice.Provider)
	if e != nil || locked != choice {
		return nil, errors.Join(ErrTaskConflict, e)
	}
	obs, e := decisionThroughReviewObservationV2(a.Scope)
	if e != nil {
		return nil, e
	}
	if after {
		if s.WriterObserved == nil || requireDecisionThroughReviewCurrentMarkerV2(a.Scope, s.WriterObserved.WorkspaceObservation) != nil {
			return nil, ErrVerifierTarget
		}
		if head == 18 {
			if e = requireDecisionDeliveryThroughReviewProgramConfinementV2(a.Scope); e != nil {
				return nil, e
			}
		}
	} else if head == 11 && obs != s.RootObservation {
		return nil, ErrVerifierTarget
	}
	var prompts = map[string]string{}
	var pin *workflow.WorkerDecisionDeliveryPinV2
	claims := []workflow.TaskParallelClaimV2{}
	for _, role := range roles {
		p, v, e := decisionThroughReviewPromptV2(ctx, a.Scope.StateDir, s, a.Definition, role, r.Events, a.DefinitionJSON, choice.Provider)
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
		session := ""
		if role != "review" {
			session = domain.NewID("session")
		}
		claims = append(claims, workflow.TaskParallelClaimV2{StepID: role, Attempt: 1, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), SessionID: session, ConfigFingerprint: configs[role].Fingerprint(), Allowance: decisionThroughReviewRoleAllowanceV2(role), Dependencies: deps})
	}
	wave := workflow.TaskParallelDecisionDeliveryWavePayloadV2{TaskParallelWavePayloadV2: workflow.TaskParallelWavePayloadV2{AttachedRevision: a.Task.Revision, WorkspaceObservation: obs, Claims: claims}, ExecutionDigest: s.Created.ExecutionDigest, Delivery: pin}
	wave.ClaimDigest, e = s.WaveDigestV2(wave)
	if e != nil {
		return nil, e
	}
	e = gate.WithHostClaimGate(ctx, func() error {
		// 在原短 CAS 门内重新核对 Task/Goal、冻结入场和目标；不持门等待模型或工具。
		again, x := readWorkerDecisionDeliveryTaskV2(ctx, a.Scope, a.Task.ID, handoff, choice.Provider, true, after)
		if x != nil || again.Review != a.Review || !reflect.DeepEqual(again.Task, current.Task) || !reflect.DeepEqual(again.Goal, current.Goal) || !bytes.Equal(again.DefinitionJSON, a.DefinitionJSON) {
			return errors.Join(ErrTaskConflict, x)
		}
		review, x := decisionThroughReviewLaunchFromPreparedV2(again, choice.Provider)
		if x != nil || review != choice {
			return errors.Join(ErrTaskConflict, x)
		}
		fresh, x := store.ReadTaskParallelDecisionDeliveryV2(ctx, s.WorkflowID, a.DefinitionJSON)
		if x != nil || fresh.Snapshot == nil || decisionThroughReviewHeadV2(fresh.Snapshot) != decisionThroughReviewHeadV2(s) {
			return errors.Join(ErrTaskConflict, x)
		}
		if after {
			if s.WriterObserved == nil || obs != s.WriterObserved.WorkspaceObservation {
				return ErrVerifierTarget
			}
			if x = requireDecisionThroughReviewCurrentMarkerV2(a.Scope, obs); x != nil {
				return x
			}
		} else {
			now, x := decisionThroughReviewObservationV2(a.Scope)
			if x != nil || now != obs {
				return errors.Join(ErrVerifierTarget, x)
			}
		}
		_, x = appendDecisionThroughReviewV2(ctx, store, s, s.WorkflowID, s.WorkspaceHash, a.DefinitionJSON, workflow.TaskParallelDecisionDeliveryWaveClaimedV2, wave)
		return x
	})
	if e != nil {
		return nil, e
	}
	claimed, e := store.ReadTaskParallelDecisionDeliveryV2(ctx, s.WorkflowID, a.DefinitionJSON)
	if e != nil || claimed.Snapshot.HeadSeq != head+1 {
		return nil, errors.Join(ErrTaskUnverified, e)
	}
	w := &taskParallelWaveV2{scope: a.Scope, hash: a.WorkspaceHash, id: s.WorkflowID, body: a.DefinitionJSON, store: store, gate: gate, lease: lease, active: true, members: map[domain.RunID]*taskParallelRunV2{}, bootsReady: make(chan struct{}), boundReady: make(chan struct{}), deliveryReview: &decisionDeliveryThroughReviewWaveV2{created: s.Created, definition: a.Definition, choice: choice, handoff: bytes.Clone(handoff), approve: approve, audit: audit, providers: map[domain.RunID]*decisionDeliveryThroughReviewProviderV2{}, dispatchReady: make(chan struct{}), dispatches: map[workflow.TaskParallelDecisionDeliveryDispatchKeyV2]workflow.TaskParallelDecisionDeliveryDispatchRecordV2{}}}
	for _, claim := range claims {
		n, e := decisionThroughReviewNodeV2(claimed.Snapshot, claim.StepID)
		if e != nil || n.Claim == nil || !reflect.DeepEqual(*n.Claim, claim) || n.State != workflow.TaskParallelClaimedV2 {
			return nil, errors.Join(ErrTaskUnverified, e)
		}
		p := &taskParallelRunV2{wave: w, node: n, config: configs[n.ID], prompt: prompts[n.ID]}
		if n.ID == "program" {
			plan, e := decisionThroughReviewScriptV2(claimed.Snapshot, a.Definition, n)
			if e != nil {
				return nil, e
			}
			p.plan = &plan
		}
		w.members[claim.RunID] = p
	}
	return w, nil
}

// Program 永无模型入口。原脚本 Boot 即使装配该对象，意外 Stream 也明确失败。
type decisionThroughReviewNoModelV2 struct{}

func (decisionThroughReviewNoModelV2) Stream(context.Context, ports.ModelRequest, func(ports.ModelEvent) error) error {
	return ErrTaskConflict
}

// 当前波使用实际原 Service/Boot；Writer 和 Program Ask 的一次显式批准在原内部 Resume 入口处理。
func (service Service) runDecisionThroughReviewWaveV2(ctx context.Context, w *taskParallelWaveV2, secret string, onEvent EventSink) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer func() { w.mu.Lock(); w.active = false; w.mu.Unlock() }()
	for _, p := range w.members {
		if p.node.ID == "program" {
			continue
		}
		v, e := newDecisionDeliveryThroughReviewProviderV2(p.config, w.deliveryReview.choice.Provider, p.node.ID, p.prompt, w.deliveryReview.choice.D2.Text, secret, w.deliveryReview.audit, p.deliveryReviewPreSendV2)
		if e != nil {
			return e
		}
		w.deliveryReview.providers[p.node.Claim.RunID] = v
	}
	results := make(chan error, len(w.members))
	for _, p := range w.members {
		go func(p *taskParallelRunV2) {
			runner := service
			runner.goalWorkerMemory = nil
			assembled := false
			runner.NewProvider = func(cfg config.Config) (ports.Provider, error) {
				if cfg.Fingerprint() != p.config.Fingerprint() || assembled {
					return nil, ErrConfigDrift
				}
				assembled = true
				if p.node.ID == "program" {
					return decisionThroughReviewNoModelV2{}, nil
				}
				actual := w.deliveryReview.providers[p.node.Claim.RunID]
				if actual == nil {
					return nil, ErrTaskConflict
				}
				return actual, nil
			}
			opts := RunOptions{Task: p.prompt, Workspace: w.scope.Workspace, StateDir: w.scope.StateDir, Config: p.config, DisableUserInstructions: true, SessionID: p.node.Claim.SessionID, PreassignedRunID: p.node.Claim.RunID, taskParallelV2: p, OnEvent: onEvent}
			if p.plan != nil {
				opts.workflowScript = p.plan
				opts.Acceptance = p.plan.Acceptance
			}
			result, e := runner.run(runCtx, opts, nil)
			if e != nil || result.ID != p.node.Claim.RunID {
				results <- errors.Join(ErrWorkflowAttemptUnconfirmed, e)
				return
			}
			results <- p.deliveryReviewObserveV2(runCtx, nil)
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

// 只有两根实际终态及物理回执、实际原问题与 B 独立发现全核对后才形成 D1→D2。
func decisionThroughReviewRecordChoicesV2(ctx context.Context, a workerDecisionDeliveryTaskArtifactsV2, store *workflowsqlite.Store, gate *RuntimeHostParallelV2ClaimGate, choice WorkerDecisionThroughReviewLaunchReviewV2) error {
	r, e := store.ReadTaskParallelDecisionDeliveryV2(ctx, a.Review.WorkflowID, a.DefinitionJSON)
	if e != nil || r.Snapshot.HeadSeq != 8 {
		return errors.Join(ErrTaskUnverified, e)
	}
	s := r.Snapshot
	var question string
	for _, id := range []string{"research-a", "research-b"} {
		n, run, events, e := decisionThroughReviewCompletedV2(ctx, a.Scope.StateDir, s, a.Definition, id, r.Events, a.DefinitionJSON, choice.Provider)
		if e != nil {
			return e
		}
		out, e := verifyTaskParallelRootOutputV2(a.Scope.StateDir, a.WorkspaceHash, run, events, *n.Output)
		ob, ok := s.RootReceipts[id]
		if e != nil || !ok || out.Truncated || decisionDeliveryRootAnswerV1(id, []byte(out.Response)) != nil || ob.OutputTextSHA256 != taskParallelEvidenceDigestV2([]byte(out.Response)) || ob.OutputTextBytes != int64(len(out.Response)) {
			return errors.Join(ErrTaskUnverified, e)
		}
		if _, e = readDecisionThroughReviewPhysicalV2(a.Scope.StateDir, s, n, events, 1, ob.PhysicalReceiptRef, ob.ResponseAnchor, choice.Provider); e != nil {
			return e
		}
		if id == "research-a" {
			question, e = workflow.DecodeWorkerDecisionHandoffQuestionV1([]byte(out.Response))
			if e != nil {
				return e
			}
		}
	}
	source, e := s.QuestionSourceV2(question)
	if e != nil {
		return e
	}
	digest, e := source.Digest()
	if e != nil {
		return e
	}
	appendChoice := func(kind workflow.EventType, p any) (workflow.Event, error) {
		var ev workflow.Event
		err := gate.WithHostClaimGate(ctx, func() error {
			var x error
			ev, x = appendDecisionThroughReviewV2(ctx, store, s, s.WorkflowID, s.WorkspaceHash, a.DefinitionJSON, kind, p)
			return x
		})
		if err != nil {
			return ev, err
		}
		fresh, err := store.ReadTaskParallelDecisionDeliveryV2(ctx, s.WorkflowID, a.DefinitionJSON)
		if err != nil || fresh.Snapshot.HeadSeq != ev.Seq || fresh.Snapshot.HeadHash != ev.EventHash {
			return ev, errors.Join(ErrWorkflowAttemptUnconfirmed, err)
		}
		s = fresh.Snapshot
		return ev, nil
	}
	q, e := appendChoice(workflow.TaskParallelDecisionDeliveryQuestionV2, workflow.TaskParallelDecisionDeliveryQuestionPayloadV2{ExecutionDigest: s.Created.ExecutionDigest, Source: source, Question: question})
	if e != nil {
		return e
	}
	d1, e := appendChoice(workflow.TaskParallelDecisionDeliveryProposalV2, workflow.TaskParallelDecisionDeliveryProposalPayloadV2{ExecutionDigest: s.Created.ExecutionDigest, SourceDigest: digest, PriorEventHash: q.EventHash, Proposal: choice.D1})
	if e != nil {
		return e
	}
	_, e = appendChoice(workflow.TaskParallelDecisionDeliverySupersessionV2, workflow.TaskParallelDecisionDeliveryProposalPayloadV2{ExecutionDigest: s.Created.ExecutionDigest, SourceDigest: digest, PriorEventHash: d1.EventHash, Proposal: choice.D2})
	return e
}

// StartWorkerDecisionThroughReviewV2 仅新隔离明确审阅入口；全程同一原 Host 及两把显式锁。
// 任何未知或停止均停止，两个实际工具 Ask 各自独立，不自动接受最终人门。
func (service Service) StartWorkerDecisionThroughReviewV2(ctx context.Context, scope TaskScope, handoff []byte, choice WorkerDecisionThroughReviewLaunchReviewV2, expectedDigest, hostID string, host *os.Root, onEvent EventSink, approve TaskParallelDecisionThroughReviewApproverV2) (out WorkerDecisionThroughReviewExecutionV2, err error) {
	audit := &taskParallelPilotAuditV1{}
	defer func() { out.PhysicalRequests = audit.snapshot() }()
	if approve == nil || expectedDigest == "" || expectedDigest != choice.Digest || choice.ModelRequestCap != 6 {
		return out, ErrTaskConflict
	}
	if e := requireDecisionDeliveryThroughReviewProgramConfinementV2(scope); e != nil {
		return out, e
	}
	id := TaskID(choice.Prepared.Identity.TaskID)
	initial, e := service.ReviewWorkerDecisionThroughReviewLaunchV2(ctx, scope, id, handoff, choice.Provider)
	if e != nil || initial != choice {
		return out, errors.Join(ErrTaskConflict, e)
	}
	a, e := readWorkerDecisionDeliveryTaskV2(ctx, scope, id, handoff, choice.Provider, false, false)
	if e != nil {
		return out, e
	}
	selection := RuntimeHostSelectedTask{Task: id, Revision: a.Task.Revision, Workflow: string(a.Review.WorkflowID), DefinitionRevision: a.DefinitionRef.Revision}
	gate, e := OpenRuntimeHostParallelDecisionDeliveryThroughReviewClaimGateV2(ctx, a.Scope.Workspace, a.Scope.StateDir, hostID, selection, host)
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
	a, e = readWorkerDecisionDeliveryTaskV2(ctx, scope, id, handoff, choice.Provider, false, false)
	if e != nil {
		return out, e
	}
	locked, e := decisionThroughReviewLaunchFromPreparedV2(a, choice.Provider)
	if e != nil || locked != choice || gate.check(ctx) != nil {
		return out, ErrTaskConflict
	}
	store, e := openWorkflowStoreExisting(a.Scope.StateDir, a.WorkspaceHash)
	if e != nil {
		return out, e
	}
	defer func() { err = errors.Join(err, store.Close()) }()
	if _, e = store.ReadTaskParallelDecisionDeliveryV2(ctx, a.Review.WorkflowID, a.DefinitionJSON); !errors.Is(e, sql.ErrNoRows) {
		return out, ErrTaskConflict
	}
	j, e := openReadOnlyJournalContext(ctx, a.Scope.StateDir, a.WorkspaceHash)
	if e == nil {
		active, le := j.NonTerminalRuns(ctx, a.WorkspaceHash)
		ce := j.Close()
		if le != nil || ce != nil || len(active) != 0 {
			return out, errors.Join(ErrActiveRun, le, ce)
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return out, e
	}
	secret, e := taskParallelDecisionThroughReviewCredentialV2(a.Scope.Config, choice.Provider)
	if e != nil {
		return out, ErrTaskConflict
	}
	created, configs, e := decisionThroughReviewCreatedV2(a, gate, choice)
	if e != nil {
		return out, e
	}
	e = gate.WithHostClaimGate(ctx, func() error {
		_, x := appendDecisionThroughReviewV2(ctx, store, nil, a.Review.WorkflowID, a.WorkspaceHash, a.DefinitionJSON, workflow.TaskParallelDecisionDeliveryCreatedV2, created)
		return x
	})
	if e != nil {
		return out, e
	}
	a, e = service.attachWorkerDecisionDeliveryTaskLockedV2(ctx, a.Scope, id, handoff, choice.Provider, gate, choice.Digest)
	if e != nil {
		return out, e
	}
	w, e := decisionThroughReviewClaimWaveV2(ctx, a, store, gate, lease, choice, handoff, configs, 1, []string{"research-a", "research-b"}, approve, audit)
	if e != nil {
		return out, e
	}
	if e = service.runDecisionThroughReviewWaveV2(ctx, w, secret, onEvent); e != nil {
		return out, e
	}
	if e = decisionThroughReviewRecordChoicesV2(ctx, a, store, gate, choice); e != nil {
		return out, e
	}
	for _, phase := range []struct {
		head uint64
		role string
	}{{11, "worker"}, {18, "program"}, {23, "review"}} {
		w, e = decisionThroughReviewClaimWaveV2(ctx, a, store, gate, lease, choice, handoff, configs, phase.head, []string{phase.role}, approve, audit)
		if e != nil {
			return out, e
		}
		if e = service.runDecisionThroughReviewWaveV2(ctx, w, secret, onEvent); e != nil {
			return out, e
		}
	}
	if e = gate.check(ctx); e != nil {
		return out, e
	}
	proof, e := service.ReadWorkerDecisionThroughReviewEvidenceV2(ctx, a.Scope, handoff, choice)
	if e != nil || len(audit.snapshot()) != 6 {
		return out, errors.Join(ErrTaskUnverified, e)
	}
	out.Evidence = &proof
	return out, nil
}

// ReadWorkerDecisionThroughReviewEvidenceV2 只读同一新模式已到 waiting_human 的真实事实。
// 不接收旧 Ask、历史恢复、已人工接受或变更目标的证明。
func (service Service) ReadWorkerDecisionThroughReviewEvidenceV2(ctx context.Context, scope TaskScope, handoff []byte, choice WorkerDecisionThroughReviewLaunchReviewV2) (WorkerDecisionThroughReviewEvidenceV2, error) {
	var zero WorkerDecisionThroughReviewEvidenceV2
	a, e := readWorkerDecisionDeliveryTaskV2(ctx, scope, TaskID(choice.Prepared.Identity.TaskID), handoff, choice.Provider, true, true)
	if e != nil {
		return zero, e
	}
	return service.readDecisionThroughReviewHistoryV3(ctx, scope, handoff, choice, a, false)
}

// readDecisionThroughReviewHistoryV3 复用真实原29事件、五个 Run 和制品核验。
// 仅专属已验收读者可传真实 Task4；返回的执行证据仍标记原 Created 所绑定的历史挂接修订，不宣告当前任务状态。
func (service Service) readDecisionThroughReviewHistoryV3(ctx context.Context, scope TaskScope, handoff []byte, choice WorkerDecisionThroughReviewLaunchReviewV2, a workerDecisionDeliveryTaskArtifactsV2, accepted bool) (WorkerDecisionThroughReviewEvidenceV2, error) {
	var zero WorkerDecisionThroughReviewEvidenceV2
	if accepted {
		if a.Task.SchemaVersion != task.WorkerDecisionDeliveryAcceptedSchemaVersionV3 || a.Task.State != task.Completed || a.Task.Revision != 4 || a.Task.Completion == nil || a.Task.ValidateSchema() != nil {
			return zero, ErrTaskUnverified
		}
	} else if a.Task.SchemaVersion != task.WorkerDecisionDeliverySchemaVersionV2 || a.Task.State != task.Active || a.Task.Revision != 3 || a.Task.Completion != nil {
		return zero, ErrTaskUnverified
	}
	locked, e := decisionThroughReviewLaunchFromPreparedV2(a, choice.Provider)
	if e != nil || locked != choice {
		return zero, ErrTaskConflict
	}
	store, e := openWorkflowStoreReadOnly(a.Scope.StateDir, a.WorkspaceHash)
	if e != nil {
		return zero, e
	}
	defer store.Close()
	r, e := store.ReadTaskParallelDecisionDeliveryV2(ctx, a.Review.WorkflowID, a.DefinitionJSON)
	if e != nil || r.Snapshot == nil {
		return zero, errors.Join(ErrTaskUnverified, e)
	}
	s := r.Snapshot
	if s.HeadSeq != 29 || !s.HumanReview || s.Finished || s.Created.IdentityV2(s.WorkspaceHash) != a.Review.Identity || s.Created.LaunchReviewDigest != choice.Digest ||
		len(s.Dispatches) != 6 || s.Delivery == nil || s.WriterAsk == nil || s.WriterApproval == nil || s.WriterObserved == nil || s.ProgramAsk == nil || s.ProgramApproval == nil || s.ProgramObserved == nil || s.ReviewRead == nil || s.ReviewerObserved == nil || s.Proposal == nil || s.Supersession == nil ||
		s.Proposal.Proposal != choice.D1 || s.Supersession.Proposal != choice.D2 || s.Created.PreparedRevision+1 != 3 || a.Goal.Completion != nil || a.Goal.Revision != choice.Prepared.Identity.GoalRevision {
		return zero, ErrTaskUnverified
	}
	if e = requireDecisionThroughReviewCurrentMarkerV2(a.Scope, s.WriterObserved.WorkspaceObservation); e != nil {
		return zero, e
	}
	out := WorkerDecisionThroughReviewEvidenceV2{Version: 2, WorkflowID: s.WorkflowID, TaskID: a.Task.ID, TaskRevision: s.Created.PreparedRevision + 1, GoalID: a.Goal.ID, GoalRevision: a.Goal.Revision, ExecutionDigest: s.Created.ExecutionDigest, Sequence: s.HeadSeq, HeadHash: s.HeadHash, Phase: "waiting_human", Delivery: *s.Delivery, WriterAsk: *s.WriterAsk, WriterApproval: *s.WriterApproval, WriterObserved: *s.WriterObserved, ProgramAsk: *s.ProgramAsk, ProgramApproval: *s.ProgramApproval, ProgramObserved: *s.ProgramObserved, ReviewRead: *s.ReviewRead, ReviewerObserved: *s.ReviewerObserved, ReportRef: s.ReviewerObserved.ReportRef, WorkspaceObservation: s.WriterObserved.WorkspaceObservation, ActualModelRequests: 6}
	for _, role := range []string{"research-a", "research-b", "worker", "program", "review"} {
		n, run, events, e := decisionThroughReviewCompletedV2(ctx, a.Scope.StateDir, s, a.Definition, role, r.Events, a.DefinitionJSON, choice.Provider)
		if e != nil {
			return zero, e
		}
		owner, e := store.ReadTaskParallelDecisionDeliveryRunOwnerV2(ctx, a.WorkspaceHash, n.Claim.RunID, a.DefinitionJSON)
		if e != nil || owner.WorkflowID != s.WorkflowID || owner.Head != decisionThroughReviewHeadV2(s) || !reflect.DeepEqual(owner.Created, s.Created) || !reflect.DeepEqual(owner.Node, n) {
			return zero, errors.Join(ErrTaskUnverified, e)
		}
		row := WorkerDecisionThroughReviewRunEvidenceV2{StepID: role, RunID: run.ID, CreationAnchor: *n.CreationAnchor, RunHead: *n.RunHead, ModelRequests: n.ModelRequests, Output: *n.Output}
		for ord := uint64(1); ord <= n.Claim.Allowance; ord++ {
			d, ok := s.Dispatches[decisionThroughReviewDispatchKeyV2(role, ord)]
			if !ok {
				return zero, ErrTaskUnverified
			}
			var ref contract.Ref
			var anchor workflow.RunAnchor
			switch role {
			case "research-a", "research-b":
				ob, ok := s.RootReceipts[role]
				if !ok {
					return zero, ErrTaskUnverified
				}
				ref, anchor = ob.PhysicalReceiptRef, ob.ResponseAnchor
				resp, e := verifyTaskParallelRootOutputV2(a.Scope.StateDir, a.WorkspaceHash, run, events, *n.Output)
				if e != nil || decisionDeliveryRootAnswerV1(role, []byte(resp.Response)) != nil || ob.OutputTextSHA256 != taskParallelEvidenceDigestV2([]byte(resp.Response)) || ob.OutputTextBytes != int64(len(resp.Response)) {
					return zero, ErrTaskUnverified
				}
			case "worker":
				if ord == 1 {
					if s.WriterAsk.PhysicalReceiptRef == nil || s.WriterAsk.ResponseAnchor == nil {
						return zero, ErrTaskUnverified
					}
					ref, anchor = *s.WriterAsk.PhysicalReceiptRef, *s.WriterAsk.ResponseAnchor
				} else {
					ref, anchor = s.WriterObserved.PhysicalReceiptRef, s.WriterObserved.ResponseAnchor
				}
			case "review":
				if ord == 1 {
					ref, anchor = s.ReviewRead.PhysicalReceiptRef, s.ReviewRead.ResponseAnchor
				} else {
					ref, anchor = s.ReviewerObserved.PhysicalReceiptRef, s.ReviewerObserved.ResponseAnchor
				}
			default:
				return zero, ErrTaskUnverified
			}
			receipt, e := readDecisionThroughReviewPhysicalV2(a.Scope.StateDir, s, n, events, ord, ref, anchor, choice.Provider)
			if e != nil || receipt.Semantic.Usage.CompletionTokens > choice.Provider.MaxOutputTokens {
				return zero, errors.Join(ErrTaskUnverified, e)
			}
			row.Dispatches = append(row.Dispatches, d)
			row.PhysicalReceiptRefs = append(row.PhysicalReceiptRefs, ref)
			row.PhysicalRequests = append(row.PhysicalRequests, receipt.Physical)
		}
		if role == "review" {
			report, receipt, e := decisionThroughReviewBuildReportV2(ctx, a.Scope.StateDir, s, a.Definition, r.Events, a.DefinitionJSON, run, events, choice.Provider)
			if e != nil {
				return zero, e
			}
			ab := artifact.Store{Root: manifestArtifactRoot(a.Scope.StateDir, a.WorkspaceHash)}
			raw, e := decisionThroughReviewReadArtifactV2(&ab, s.ReviewerObserved.ReportRef, 64<<10)
			want, e2 := canonicaljson.Marshal(report)
			if e != nil || e2 != nil || !bytes.Equal(raw, want) {
				return zero, ErrStateCorrupt
			}
			rr := contract.Ref{SHA256: taskParallelEvidenceDigestV2(receipt), Bytes: int64(len(receipt)), MediaType: "application/json"}
			actual, e := decisionThroughReviewReadArtifactV2(&ab, rr, 64<<10)
			if e != nil || !bytes.Equal(actual, receipt) {
				return zero, ErrStateCorrupt
			}
			if _, e = verifyTaskParallelOutputV2(a.Scope.StateDir, a.WorkspaceHash, run, events, role, &report.Report, *n.Output); e != nil {
				return zero, e
			}
			digest, e := canonicaljson.Fingerprint("cairn-decision-through-review-provenance-v2", report.Delivery)
			if e != nil || digest != n.ResearchProvenanceDigest || n.VerificationDigest != s.ReviewerObserved.ReportRef.SHA256 {
				return zero, ErrStateCorrupt
			}
			out.VerificationDigest, out.ResearchProvenanceDigest = n.VerificationDigest, digest
		}
		out.Runs = append(out.Runs, row)
	}
	if e = requireDecisionThroughReviewCurrentMarkerV2(a.Scope, s.WriterObserved.WorkspaceObservation); e != nil {
		return zero, e
	}
	var again workerDecisionDeliveryTaskArtifactsV2
	if accepted {
		again, e = readAcceptedWorkerDecisionDeliveryTaskV3(ctx, scope, a.Task.ID, handoff, choice.Provider)
	} else {
		again, e = readWorkerDecisionDeliveryTaskV2(ctx, scope, a.Task.ID, handoff, choice.Provider, true, true)
	}
	if e != nil || !reflect.DeepEqual(again.Task, a.Task) || !reflect.DeepEqual(again.Goal, a.Goal) || again.Review != a.Review {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	fresh, e := store.ReadTaskParallelDecisionDeliveryV2(ctx, a.Review.WorkflowID, a.DefinitionJSON)
	if e != nil || fresh.Snapshot == nil || decisionThroughReviewHeadV2(fresh.Snapshot) != decisionThroughReviewHeadV2(s) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	return out, nil
}
