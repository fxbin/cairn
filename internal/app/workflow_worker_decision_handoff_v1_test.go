//go:build darwin || linux

// [INPUT]: 全新私有 V2 夹具、进程内确定性测试 Provider、显式审阅选择。
// [OUTPUT]: 实际成功双根 Journal 上的 Q/D1/D2 持久链、冷进程复查及失败关闭。
// [POS]: 不接网络/真实模型，不创建真实用户批准或消费、派发、Task 完成。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/provider"
)

const workerDecisionQuestionTestV1 = "Which fixture?"

type workerDecisionFixtureProviderV1 struct{ streams *atomic.Int32 }

func (p workerDecisionFixtureProviderV1) Stream(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	p.streams.Add(1)
	if err := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: `{"question":"Which fixture?"}`}); err != nil {
		return err
	}
	return emitTestCompletion(emit)
}

// Synthetic admission declarations only: these private test records do not claim real provider
// observations, approval, or user authority. Actual root Run events come from Service and the
// in-process deterministic fake. No network client exists in the fixture.
func workerDecisionHandoffTestAdmissionV1(t *testing.T, scope TaskScope, hash string, definition WorkflowDefinition) {
	t.Helper()
	configs, _, err := taskParallelConfigsV2(scope.Config, definition)
	if err != nil {
		t.Fatal(err)
	}
	evidenceStore, err := provider.OpenEvidenceStore(scope.StateDir, hash)
	if err != nil {
		t.Fatal(err)
	}
	decisions, err := provider.OpenDecisionStore(scope.StateDir, hash)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, role := range []string{"research-a", "research-b", "worker", "review"} {
		cfg := configs[role]
		profile, fp, err := admissionProfile(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if seen[fp] {
			continue
		}
		seen[fp] = true
		at := time.Now().UTC()
		ev := provider.ProviderProbeEvidence{SchemaVersion: 1, Selection: profile.Selection,
			ProbeContractVersion: provider.CurrentProbeContractVersion,
			Observations: provider.EvidenceObservations{UsageStreamed: provider.ObservationObservedTrue,
				StopReasonsState: provider.StateObserved, StopReasons: []string{"stop"}, ToolRoundtrip: provider.RoundtripSkipped,
				ModelRevisionState: provider.StateNotObserved}, Outcome: provider.EvidenceOutcomeCompleted, ProbedAt: at}
		ef, err := evidenceStore.Append(&ev)
		if err != nil {
			t.Fatal(err)
		}
		decision := provider.ProviderAdmissionDecision{SchemaVersion: 1, EvidenceFingerprint: ef,
			Binding:  provider.AdmissionBinding{RequestProfileFingerprint: fp, ConfigFingerprint: cfg.Fingerprint()},
			Decision: provider.DecisionAdmitted, DecidedAt: at.Add(time.Second), Authority: provider.AuthorityMaintainer,
			Reason: "synthetic offline in-process test fixture only"}
		if _, err := decisions.Append(&decision); err != nil {
			t.Fatal(err)
		}
	}
}

func workerDecisionTestHashV1(t *testing.T, path string) [sha256.Size]byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(raw)
}

type workerDecisionHandoffColdRequestV1 struct {
	Scope     TaskScope
	Selection WorkerDecisionHandoffSelectionV1
	Handoff   []byte
	Expected  WorkerDecisionHandoffInspectionV1
}

// Actual distinct process re-runs public Inspect, with no provider construction and no recovery.
func TestWorkerDecisionHandoffV1AppColdChild(t *testing.T) {
	path := os.Getenv("CAIRN_TEST_WORKER_DECISION_HANDOFF_COLD")
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var req workerDecisionHandoffColdRequestV1
	if err := json.Unmarshal(raw, &req); err != nil {
		t.Fatal(err)
	}
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { panic("cold inspection constructed provider") }}
	got, err := service.InspectWorkerDecisionHandoffV1(context.Background(), req.Scope, req.Selection, req.Handoff)
	if err != nil || !reflect.DeepEqual(got, req.Expected) {
		t.Fatalf("cold exact inspection: %v", err)
	}
	t.Logf("separate cold reader pid=%d verified head=%d/%s, dispatch=%v consumption=%v", os.Getpid(),
		got.History.Head.Sequence, got.History.Head.Hash, got.DispatchAuthorized, got.ConsumptionObserved)
}

// workerDecisionHandoffTestRootsV1 is a strictly test-only fixture builder. It uses the
// real original attach CAS, typed WaveClaimed append, reserved Run IDs, Run core,
// all-boot/all-bound gates, production Journal callback and terminal settlement. The
// only substituted component is the in-process fake behind the existing root wrapper.
func workerDecisionHandoffTestRootsV1(ctx context.Context, service Service, scope TaskScope, id TaskID, options PreparedTaskFirstStartOptions, handoff []byte, seq, hostID string, root *os.Root, streams *atomic.Int32) (view TaskView, err error) {
	scope, err = service.checkManualHostPreparedGoalParallelV2(ctx, scope, id, options, handoff, seq)
	if err != nil {
		return view, err
	}
	selection := RuntimeHostSelectedTask{Task: id, Revision: options.Revision, Workflow: string(options.WorkflowID), DefinitionRevision: options.DefinitionRevision}
	gate, err := OpenRuntimeHostParallelV2ClaimGate(ctx, scope.Workspace, scope.StateDir, hostID, workflow.TaskParallelPlanMode, selection, root)
	if err != nil {
		return view, err
	}
	view, err = service.attachPreparedGoalTaskParallelV2(ctx, scope, id, options, handoff, seq, gate, false)
	if err != nil {
		return view, err
	}
	scope, hash, err := taskParallelExecutionScopeV2(scope)
	if err != nil {
		return view, err
	}
	instance, err := lockWorkflowInstance(scope.StateDir, hash, options.WorkflowID)
	if err != nil {
		return view, err
	}
	defer func() { err = errors.Join(err, instance.Release()) }()
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return view, err
	}
	defer func() { err = errors.Join(err, lease.Release()) }()
	current, err := service.GetTask(ctx, scope, id)
	if err != nil || current.Revision != view.Revision || !reflect.DeepEqual(current.Task, view.Task) {
		return view, errors.Join(ErrTaskConflict, err)
	}
	def, body, read, err := taskParallelOwnedReadV2(ctx, scope.StateDir, hash, current.Task)
	if err != nil {
		return view, err
	}
	s := read.Snapshot
	if s.HeadSeq != 1 || s.Created.HostLaunch != gate.LaunchRecord() || !reflect.DeepEqual(s.ReadyNodes, []string{"research-a", "research-b"}) {
		return view, ErrTaskConflict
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
	defer func() { err = errors.Join(err, store.Close()) }()
	if err := gate.WithHostClaimGate(ctx, func() error {
		return appendTaskParallelV2(ctx, store, options.WorkflowID, hash, taskParallelHeadV2(s), body, workflow.TaskParallelWaveClaimedV2, claim)
	}); err != nil {
		return view, err
	}
	claimed, err := store.ReadTaskParallelV2(ctx, options.WorkflowID, body)
	if err != nil || claimed.Snapshot.HeadSeq != 2 {
		return view, errors.Join(ErrTaskConflict, err)
	}
	w := &taskParallelWaveV2{scope: scope, hash: hash, id: options.WorkflowID, body: body, store: store, gate: gate, lease: lease, active: true, members: map[domain.RunID]*taskParallelRunV2{}, bootsReady: make(chan struct{}), boundReady: make(chan struct{})}
	for i, c := range claim.Claims {
		n, err := taskParallelNodeV2From(claimed.Snapshot, c.StepID)
		if err != nil || n.Claim == nil || !reflect.DeepEqual(*n.Claim, c) || n.State != workflow.TaskParallelClaimedV2 {
			return view, errors.Join(ErrTaskConflict, err)
		}
		w.members[c.RunID] = &taskParallelRunV2{wave: w, node: n, config: configs[c.StepID], prompt: def.Nodes[i].Prompt}
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	errs := make(chan error, len(w.members))
	for _, member := range w.members {
		wg.Add(1)
		go func(p *taskParallelRunV2) {
			defer wg.Done()
			runner := service
			runner.NewProvider = func(cfg config.Config) (ports.Provider, error) {
				if cfg.Fingerprint() != p.config.Fingerprint() {
					return nil, ErrConfigDrift
				}
				// No transport factory call, no socket: the exact wrapper is the production guard.
				return taskParallelRootProviderV2{run: p, Provider: workerDecisionFixtureProviderV1{streams}}, nil
			}
			_, runErr := runner.run(runCtx, RunOptions{Task: p.prompt, Workspace: scope.Workspace, StateDir: scope.StateDir, Config: p.config, DisableUserInstructions: true, SessionID: p.node.Claim.SessionID, PreassignedRunID: p.node.Claim.RunID, taskParallelV2: p}, nil)
			if runErr != nil {
				cancel()
			}
			observe, stop := context.WithTimeout(context.WithoutCancel(runCtx), workflowCommitTimeout)
			defer stop()
			settled, settleErr := p.settle(observe)
			if settleErr != nil || settled != workflow.StepSucceeded {
				cancel()
				errs <- errors.Join(runErr, settleErr, ErrTaskUnverified)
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
	for e := range errs {
		err = errors.Join(err, e)
	}
	if err != nil {
		return view, err
	}
	return service.GetTask(ctx, scope, id)
}

func TestWorkerDecisionHandoffV1AppActualRoots(t *testing.T) {
	ctx := context.Background()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Optional explicit private proof root for a fresh independently auditable test fixture.
	// Normal test runs use t.TempDir. No existing fixture can be reopened.
	if preserved := os.Getenv("CAIRN_TEST_WORKER_DECISION_HANDOFF_FIXTURE_PARENT"); preserved != "" {
		if _, err := projectVerificationPairPrivateDir(preserved); err != nil {
			t.Fatal("private proof parent", err)
		}
		parent = filepath.Join(preserved, "actual-fixture")
		if err := os.Mkdir(parent, 0700); err != nil {
			t.Fatal("exclusive new fixture", err)
		}
	}
	root := filepath.Join(parent, ".vidt", "task-parallel-v2-proof", "decision-handoff")
	scope := TaskScope{Workspace: filepath.Join(root, "workspace"), StateDir: filepath.Join(root, "state")}
	for _, p := range []string{scope.Workspace, scope.StateDir} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	cfg := withTestProvider(config.Defaults())
	cfg.Provider.BaseURL = "http://127.0.0.1:1/v1"
	cfg.Provider.Admission = config.ProviderAdmissionRequired
	cfg.Provider.APIKeyEnv = taskParallelNoCredentialV2
	cfg.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	cfg.Provider.Capability.StopReasons = []string{"stop"}
	cfg.Policy.EnvAllow = nil
	cfg.Verification.VolatilePaths = nil
	cfg.Verification.Commands = []config.VerificationCommand{{ID: "check", Argv: []string{"/usr/bin/true"}, CWD: ".", Timeout: "1s", MaxOutputBytes: 1024}}
	scope.Config = cfg
	_, hash, err := taskParallelExecutionScopeV2(scope)
	if err != nil {
		t.Fatal("fixture scope", err)
	}

	var streams atomic.Int32
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { return workerDecisionFixtureProviderV1{&streams}, nil }}
	def := TaskDefinition{Goal: "Synthetic decision handoff fixture", Criteria: []contract.AcceptanceCriterion{
		{ID: "criterion", Statement: "Inspect the fixture", Required: true, Checks: []string{"check"}}}}
	goal, err := service.CreateTask(ctx, scope, def)
	if err != nil {
		t.Fatal("goal", err)
	}
	child, err := service.CreateTask(ctx, scope, def)
	if err != nil {
		t.Fatal("child", err)
	}
	budgets := workflow.TaskParallelBudgetsV2{ResearchA: 2, ResearchB: 2, Worker: 1, Review: 1}
	plan, err := service.PreviewTaskParallelPlanV2(ctx, scope, child.ID, 0, budgets)
	if err != nil {
		t.Fatal("plan", err)
	}
	saved, err := service.SaveTaskParallelPlanV2(ctx, scope, child.ID, child.Revision, 0, plan.Digest, budgets)
	if err != nil {
		t.Fatal("save", err)
	}
	manifest, err := service.BuildGoalSequenceParallelV2(ctx, scope, goal.ID, goal.Revision, []GoalSequenceItem{
		{TaskID: child.ID, CriterionID: "criterion", TaskRevision: child.Revision, DefinitionRevision: saved.Revision}})
	if err != nil {
		t.Fatal("sequence", err)
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	handoff, err := service.ExportGoalHandoffParallelV2(ctx, scope, goal.ID, goal.Revision, raw)
	if err != nil {
		t.Fatal("handoff", err)
	}
	raw, err = json.Marshal(handoff)
	if err != nil {
		t.Fatal(err)
	}
	seq := handoff.Checkpoint.SequenceDigest
	prepared, err := service.PrepareGoalNextTaskParallelV2(ctx, scope, raw, GoalNextPreparation{
		TaskID: child.ID, SequenceDigest: seq, PlanDigest: plan.Digest, ConfigFingerprint: cfg.Fingerprint()})
	if err != nil || prepared.WorkflowBinding == nil {
		t.Fatal("prepare", err)
	}
	wid := workflow.ID(prepared.WorkflowBinding.WorkflowID)
	options := PreparedTaskFirstStartOptions{Revision: prepared.Revision, WorkflowID: wid, DefinitionRevision: saved.Revision}
	selection := WorkerDecisionHandoffSelectionV1{TaskID: child.ID, TaskRevision: prepared.Revision, WorkflowID: wid,
		GoalSequenceDigest: seq, SourceHead: workflow.WorkerDecisionHandoffHeadV1{Sequence: 6, Hash: fmt.Sprintf("%064x", 42)}}
	q := WorkerDecisionHandoffIntentV1{Kind: workflow.WorkerDecisionHandoffQuestionKindV1}
	path := workerDecisionHandoffPathV1(scope, hash, wid)
	if _, err := service.PreviewWorkerDecisionHandoffV1(ctx, scope, selection, raw, q); err == nil {
		t.Fatal("unattached task accepted")
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) || streams.Load() != 0 {
		t.Fatal("unproven source created handoff or requested model", err)
	}

	workerDecisionHandoffTestAdmissionV1(t, scope, hash, saved)
	control, err := ResolveRuntimeHostControlScope(scope.Workspace, scope.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	base, err := control.OpenRuntimeHostControlBase(true)
	if err != nil {
		t.Fatal(err)
	}
	const hostID = "11111111111111111111111111111111"
	if err := base.Mkdir(hostID, 0700); err != nil {
		t.Fatal(err)
	}
	host, _, err := OpenRuntimeHostPrivateDirectory(base, hostID)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	defer host.Close()
	if err := WriteRuntimeHostSelection(host, hostID, RuntimeHostSelectedTask{Task: child.ID, Revision: prepared.Revision, Workflow: string(wid), DefinitionRevision: saved.Revision}); err != nil {
		t.Fatal(err)
	}
	if err := WriteRuntimeHostMarker(host, HostControlDispatchLock); err != nil {
		t.Fatal(err)
	}
	// The real public transport route intentionally overrides an injected Service Provider.
	// Use only this test helper to assemble the identical durable wave and Run callbacks
	// with a deterministic in-process fake; no HTTP adapter or socket is constructed.
	view, err := workerDecisionHandoffTestRootsV1(ctx, service, scope, child.ID, options, raw, seq, hostID, host, &streams)
	if err != nil {
		t.Fatal("actual two in-process fake-provider root Runs", err)
	}
	if view.Workflow == nil || view.Workflow.ParallelV2 == nil || view.Workflow.Sequence != 6 || view.Revision != 3 || streams.Load() != 2 {
		t.Fatalf("actual join-ready expected: revision=%d streams=%d", view.Revision, streams.Load())
	}
	if err := WriteRuntimeHostMarker(host, RuntimeHostClosedMarker); err != nil {
		t.Fatal(err)
	}
	selection.TaskRevision = view.Revision
	selection.SourceHead.Hash = view.Workflow.ParallelV2.HeadHash

	// Everything after source settlement must be proposal-only and independent of the Provider.
	service.NewProvider = func(config.Config) (ports.Provider, error) { panic("decision handoff constructed provider") }
	taskPath := scope.databasePath(hash)
	workflowPath := workflowDBPath(scope.StateDir, hash)
	taskBefore, workflowBefore := workerDecisionTestHashV1(t, taskPath), workerDecisionTestHashV1(t, workflowPath)
	_, definitionJSON, sourceBefore, err := taskParallelOwnedReadV2(ctx, scope.StateDir, hash, view.Task)
	if err != nil {
		t.Fatal(err)
	}

	if err := verifyWorkerDecisionHandoffOwnersV1(ctx, scope.StateDir, hash, definitionJSON, sourceBefore.Snapshot); err != nil {
		t.Fatal("real global owner", err)
	}
	foreignOwner := *sourceBefore.Snapshot
	foreignOwner.Nodes = append([]workflow.TaskParallelNodeV2(nil), foreignOwner.Nodes...)
	foreignClaim := *foreignOwner.Nodes[0].Claim
	foreignClaim.RunID = domain.NewRunID()
	foreignOwner.Nodes[0].Claim = &foreignClaim
	if err := verifyWorkerDecisionHandoffOwnersV1(ctx, scope.StateDir, hash, definitionJSON, &foreignOwner); err == nil {
		t.Fatal("unreserved Run accepted by global owner verifier")
	}
	_, _, stateScopeHash, err := workerDecisionHandoffScopeV1(scope)
	if err != nil {
		t.Fatal(err)
	}
	if err := recheckWorkerDecisionHandoffScopeV1(scope, hash, stateScopeHash); err != nil {
		t.Fatal(err)
	}
	if err := recheckWorkerDecisionHandoffScopeV1(scope, hash, fmt.Sprintf("sha256:%064x", 42)); err == nil {
		t.Fatal("stale physical scope digest accepted")
	}
	reviewQ, err := service.PreviewWorkerDecisionHandoffV1(ctx, scope, selection, raw, q)
	if err != nil || reviewQ.IndexObserved || reviewQ.Head.Sequence != 0 || reviewQ.Question != workerDecisionQuestionTestV1 ||
		reviewQ.Source.RunID == "" || reviewQ.Source.RecipientStepID != "worker" || reviewQ.WorkerDecisionHandoffAuthorityV1 != workerDecisionHandoffProposalOnlyV1() {
		t.Fatal("actual source review", err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("preview created database", err)
	}
	invalid := reviewQ
	invalid.DispatchAuthorized = true
	if _, err := service.RecordWorkerDecisionHandoffV1(ctx, scope, raw, invalid); err == nil {
		t.Fatal("forged authority accepted")
	}
	invalid = reviewQ
	invalid.ReviewDigest = reviewQ.SourceDigest
	if _, err := service.RecordWorkerDecisionHandoffV1(ctx, scope, raw, invalid); err == nil {
		t.Fatal("forged review digest accepted")
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("invalid review created database", err)
	}
	recordQ, err := service.RecordWorkerDecisionHandoffV1(ctx, scope, raw, reviewQ)
	if err != nil || !recordQ.Confirmed || recordQ.Attempted == nil || recordQ.ReadbackHead.Sequence != 1 {
		t.Fatal("actual question append", err)
	}
	qHash := workerDecisionTestHashV1(t, path)
	if _, err := service.RecordWorkerDecisionHandoffV1(ctx, scope, raw, reviewQ); err == nil || workerDecisionTestHashV1(t, path) != qHash {
		t.Fatal("stale question replay mutated history", err)
	}
	d1 := WorkerDecisionHandoffIntentV1{Kind: workflow.WorkerDecisionHandoffProposalKindV1,
		Proposal: &workflow.WorkerDecisionHandoffProposalV1{Text: "Inspect alpha", Rationale: "First synthetic proposal"}}
	reviewD1, err := service.PreviewWorkerDecisionHandoffV1(ctx, scope, selection, raw, d1)
	if err != nil || reviewD1.Head != recordQ.ReadbackHead {
		t.Fatal("proposal review", err)
	}
	recordD1, err := service.RecordWorkerDecisionHandoffV1(ctx, scope, raw, reviewD1)
	if err != nil || !recordD1.Confirmed || recordD1.Attempted == nil || recordD1.ReadbackHead.Sequence != 2 {
		t.Fatal("actual D1", err)
	}
	d1Hash := workerDecisionTestHashV1(t, path)
	d2 := WorkerDecisionHandoffIntentV1{Kind: workflow.WorkerDecisionHandoffSupersessionKindV1,
		Proposal: &workflow.WorkerDecisionHandoffProposalV1{Text: "Inspect beta", Rationale: "Second synthetic proposal"}, Supersedes: recordQ.ReadbackHead.Hash}
	if _, err := service.PreviewWorkerDecisionHandoffV1(ctx, scope, selection, raw, d2); err == nil {
		t.Fatal("wrong supersedes accepted")
	}
	foreign := selection
	foreign.SourceHead.Hash = recordQ.ReadbackHead.Hash
	if _, err := service.InspectWorkerDecisionHandoffV1(ctx, scope, foreign, raw); err == nil {
		t.Fatal("foreign source head accepted")
	}
	foreign = selection
	foreign.GoalSequenceDigest = reviewQ.SourceDigest
	if _, err := service.InspectWorkerDecisionHandoffV1(ctx, scope, foreign, raw); err == nil {
		t.Fatal("foreign goal accepted")
	}
	foreign = selection
	foreign.TaskRevision--
	if _, err := service.InspectWorkerDecisionHandoffV1(ctx, scope, foreign, raw); err == nil {
		t.Fatal("stale task accepted")
	}
	if _, err := service.RecordWorkerDecisionHandoffV1(ctx, scope, raw, reviewD1); err == nil || workerDecisionTestHashV1(t, path) != d1Hash {
		t.Fatal("stale D1 retry/negative mutated history", err)
	}
	d2.Supersedes = recordD1.ReadbackHead.Hash
	reviewD2, err := service.PreviewWorkerDecisionHandoffV1(ctx, scope, selection, raw, d2)
	if err != nil || reviewD2.Head != recordD1.ReadbackHead {
		t.Fatal("supersession review", err)
	}
	recordD2, err := service.RecordWorkerDecisionHandoffV1(ctx, scope, raw, reviewD2)
	if err != nil || !recordD2.Confirmed || recordD2.Attempted == nil || recordD2.ReadbackHead.Sequence != 3 {
		t.Fatal("actual D2", err)
	}
	inspection, err := service.InspectWorkerDecisionHandoffV1(ctx, scope, selection, raw)
	if err != nil || inspection.Status != "supersession_recorded" || inspection.History.Head != recordD2.ReadbackHead ||
		!reflect.DeepEqual(inspection.History.Question, recordQ.Attempted) || !reflect.DeepEqual(inspection.History.Proposal, recordD1.Attempted) ||
		!reflect.DeepEqual(inspection.History.Supersession, recordD2.Attempted) ||
		inspection.WorkerDecisionHandoffAuthorityV1 != workerDecisionHandoffProposalOnlyV1() {
		t.Fatal("actual immutable history", err)
	}
	finalHash := workerDecisionTestHashV1(t, path)
	if _, err := service.RecordWorkerDecisionHandoffV1(ctx, scope, raw, reviewD2); err == nil || workerDecisionTestHashV1(t, path) != finalHash {
		t.Fatal("final replay mutated history", err)
	}

	// No same-process cache is involved: an actual new OS process opens the same original
	// persisted source+handoff after all dedicated connections are closed.
	request, err := json.Marshal(workerDecisionHandoffColdRequestV1{scope, selection, raw, inspection})
	if err != nil {
		t.Fatal(err)
	}
	reqFile := filepath.Join(parent, "cold-request.json")
	if err := os.WriteFile(reqFile, request, 0600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestWorkerDecisionHandoffV1AppColdChild$", "-test.v")
	cmd.Env = append(os.Environ(), "CAIRN_TEST_WORKER_DECISION_HANDOFF_COLD="+reqFile)
	stdout, err := cmd.CombinedOutput()
	if err != nil || !bytes.Contains(stdout, []byte("separate cold reader pid=")) {
		t.Fatalf("cold process %v: %s", err, stdout)
	}
	t.Logf("parent pid=%d actual cold subprocess output: %s", os.Getpid(), stdout)
	if workerDecisionTestHashV1(t, path) != finalHash || workerDecisionTestHashV1(t, taskPath) != taskBefore ||
		workerDecisionTestHashV1(t, workflowPath) != workflowBefore || streams.Load() != 2 {
		t.Fatal("source or dedicated immutable history changed during readback")
	}
	current, err := service.GetTask(ctx, scope, child.ID)
	if err != nil || !reflect.DeepEqual(current.Task, view.Task) || current.State != task.Active || current.Completion != nil {
		t.Fatal("task acceptance/progress changed", err)
	}
	_, _, sourceAfter, err := taskParallelOwnedReadV2(ctx, scope.StateDir, hash, current.Task)
	if err != nil || !reflect.DeepEqual(sourceAfter, sourceBefore) {
		t.Fatal("workflow history changed", err)
	}
	goalAfter, err := service.GetTask(ctx, scope, goal.ID)
	if err != nil || !reflect.DeepEqual(goalAfter.Task, goal) || goalAfter.Completion != nil {
		t.Fatal("goal changed", err)
	}
	runs, err := service.ListRuns(ctx, scope.Workspace, scope.StateDir, scope.Config)
	if err != nil || len(runs) != 2 {
		t.Fatal("unexpected actual runs", err, len(runs))
	}
	t.Logf("actual 2 test-only successful root Runs, original workflow seq=%d, Task rev=%d/active, Goal rev=%d/active; immutable Q/D1/D2 head=%d/%s; no consumption/acceptance/dispatch", sourceAfter.Snapshot.HeadSeq, current.Revision, goalAfter.Revision, inspection.History.Head.Sequence, inspection.History.Head.Hash)
}
