// [INPUT]: 实际挂接 B Task、原批/历史 A、四制品与唯一专属 Host。
// [OUTPUT]: 同一租约首波及唯一 Writer、固定 Program、独立 Review，真正停在独立人工门。
// [POS]: 仅私有固定隔离驱动；不注册入口、不自动批准、不恢复或完成 Task。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/lock"
)

// taskParallelBatchSecondTailClaimSeqV2 对应原固定两根后三个唯一领取位，不接受其它拓扑或补派。
func taskParallelBatchSecondTailClaimSeqV2(id string) uint64 {
	switch id {
	case "worker":
		return 7
	case "program":
		return 10
	case "review":
		return 13
	}
	return 0
}

// readSecondTailWaveV2 只读原同一 Host 单尾节点已领取链及当前 Task 与四制品。
func (w *taskParallelWaveV2) readSecondTailWaveV2(ctx context.Context) (taskParallelExecutionReadV1, error) {
	a, err := w.secondRootRawV2()
	if err != nil {
		return taskParallelExecutionReadV1{}, err
	}
	q := w.second
	seq := taskParallelBatchSecondTailClaimSeqV2(q.tailStep)
	if seq == 0 || q.claimSequence != seq {
		return taskParallelExecutionReadV1{}, ErrTaskConflict
	}
	if err := requireTaskParallelBatchSecondCurrentV2(ctx, w.scope.StateDir, w.hash, q.current); err != nil {
		return taskParallelExecutionReadV1{}, err
	}
	r, err := readTaskParallelExecutionLedgerV2(ctx, w.store, w.id, a)
	if err != nil {
		return taskParallelExecutionReadV1{}, err
	}
	s := r.Snapshot
	if !s.validSecondV2() || s.WorkspaceHash != w.hash || !reflect.DeepEqual(s.second.Created, q.created) || s.HeadSeq < seq || s.HeadSeq > seq+3 ||
		len(r.Events) < int(seq) || r.Events[seq-1].Type != workflow.TaskParallelBatchSecondWaveClaimedV2 || r.Events[seq-1].EventHash != q.claimHash || len(s.Nodes) != 6 {
		return taskParallelExecutionReadV1{}, ErrStateCorrupt
	}
	found := false
	for _, n := range s.Nodes {
		if n.ID == q.tailStep {
			if found || n.Claim == nil || n.ClaimEventHash != q.claimHash {
				return taskParallelExecutionReadV1{}, ErrStateCorrupt
			}
			found = true
		} else if !found {
			if n.State != workflow.TaskParallelSucceededV2 || n.Claim == nil {
				return taskParallelExecutionReadV1{}, ErrStateCorrupt
			}
		} else if n.Claim != nil || n.State != workflow.TaskParallelPendingV2 {
			return taskParallelExecutionReadV1{}, ErrStateCorrupt
		}
	}
	if !found {
		return taskParallelExecutionReadV1{}, ErrStateCorrupt
	}
	return r, nil
}

// exactApproverV2 旧与新授权回调互斥；不允许 B 借 A 的工具决定。
func (p *taskParallelRunV2) exactApproverV2() bool {
	if p.wave.second != nil {
		return p.secondApprove != nil && p.approve == nil
	}
	return p.approve != nil && p.secondApprove == nil
}

// secondRoleAllowedV2 核本波专属成员角色和唯一脚本/工具审批组合。
func (p *taskParallelRunV2) secondRoleAllowedV2() bool {
	q := p.wave.second
	if q == nil || p.approve != nil {
		return false
	}
	if q.tailStep == "" {
		return (p.node.ID == "research-a" || p.node.ID == "research-b") && p.plan == nil && p.secondApprove == nil
	}
	if q.tailStep != p.node.ID || q.claimSequence != taskParallelBatchSecondTailClaimSeqV2(p.node.ID) {
		return false
	}
	switch p.node.ID {
	case "worker":
		return p.plan == nil && p.secondApprove != nil
	case "program":
		return p.plan != nil && p.secondApprove != nil
	case "review":
		return p.plan == nil && p.secondApprove == nil
	}
	return false
}

// taskParallelBatchSecondApprovalMatchesV2 显式决定必须提交同一实际 Run/Op、完整执行摘要与原参数摘要。
func taskParallelBatchSecondApprovalMatchesV2(r TaskParallelBatchSecondToolApprovalRequestV2, d TaskParallelBatchSecondToolApprovalDecisionV2) bool {
	return workflow.IsTaskParallelBatchSecondWorkflowIDV2(r.WorkflowID) && r.ExecutionDigest != "" && r.ArgumentsSHA256 != "" &&
		d.WorkflowID == r.WorkflowID && d.ExecutionDigest == r.ExecutionDigest && d.ArgumentsSHA256 == r.ArgumentsSHA256 &&
		d.RunID == r.RunID && d.OperationID == r.OperationID && d.Fingerprint == r.Fingerprint
}

// storeSecondTailLinkV2 只制品化原实际领取派生的独立 B 反向链接/冻结脚本。
func (p *taskParallelRunV2) storeSecondTailLinkV2(ctx context.Context, r taskParallelExecutionReadV1, n workflow.TaskParallelNodeV2, boot *Boot) (contract.Ref, error) {
	w := p.wave
	a, err := w.secondRootRawV2()
	if err != nil {
		return contract.Ref{}, err
	}
	x, prompt, err := taskParallelBatchSecondExpectedTaskV2(ctx, w.scope.StateDir, taskParallelBatchSecondReadV2(r), a, n)
	if err != nil || prompt != p.prompt || x.Link.ClaimEventHash != w.second.claimHash || !reflect.DeepEqual(x.Reference.script, p.plan) {
		return contract.Ref{}, errors.Join(ErrStateCorrupt, err)
	}
	if p.plan != nil {
		if err := requireWorkflowVerificationVersion(boot, p.plan.SubjectVersion); err != nil {
			return contract.Ref{}, err
		}
	}
	ref, err := boot.Artifacts.Put(x.Raw, "application/json")
	if err != nil || ref.SHA256 != taskParallelEvidenceDigestV2(x.Raw) || ref.Bytes != int64(len(x.Raw)) {
		return contract.Ref{}, errors.Join(ErrStateCorrupt, err)
	}
	ref.MediaType, ref.TruncatedPreview = x.Reference.media, ""
	return ref, nil
}

// checkSecondPendingTargetV2 在每次原审批返回后再次核 A 不变及 B 的当前合法阶段。
func (p *taskParallelRunV2) checkSecondPendingTargetV2(ctx context.Context) error {
	w := p.wave
	if w.second == nil || !p.secondRoleAllowedV2() {
		return ErrTaskConflict
	}
	if err := w.gate.check(ctx); err != nil {
		return err
	}
	switch p.node.ID {
	case "worker":
		if err := checkGoalParallelBatchTargetAbsentV1(w.scope, GoalParallelBatchTargetPinV1(w.second.created.Batch.Target)); err != nil {
			return err
		}
	case "program":
		if err := requireTaskParallelBatchSecondMarkerV2(w.scope, w.second.created.Batch.Target); err != nil {
			return err
		}
	default:
		return ErrTaskConflict
	}
	return requireObservedWorkflowVersion(w.scope.Workspace, w.scope.Config, p.node.ClaimObservation)
}

// taskParallelBatchSecondTailMessagesV2 尾节点的原用户任务只能来自真实 B 依赖，不能直接重注入原来源。
func taskParallelBatchSecondTailMessagesV2(prompt string, material []byte, messages []ports.Message) bool {
	if prompt == "" || len(material) == 0 {
		return false
	}
	users := 0
	for _, m := range messages {
		if strings.Contains(m.Content, taskParallelBatchSecondHistoryOpenV2) || strings.Contains(m.Content, taskParallelBatchSecondHistoryCloseV2) || strings.Contains(m.Content, string(material)) {
			return false
		}
		if m.Role == "user" {
			users++
			if m.Content != prompt {
				return false
			}
		}
	}
	return users == 1
}

// checkSecondTailRequestV2 核真实已绑定角色、原用户任务、当前工作区阶段；Program 永不请求模型。
func (p *taskParallelRunV2) checkSecondTailRequestV2(ctx context.Context, request ports.ModelRequest) error {
	w := p.wave
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.active || w.bound != 1 || len(w.members) != 1 || p.node.Claim == nil || w.members[p.node.Claim.RunID] != p || !p.secondRoleAllowedV2() || p.node.ID == "program" {
		return ErrTaskConflict
	}
	r, err := w.readSecondTailWaveV2(ctx)
	if err != nil {
		return err
	}
	n, err := w.executionNodeV2(r.Snapshot, p.node.ID)
	if err != nil || n.State != workflow.TaskParallelBoundV2 || n.Claim.RunID != p.node.Claim.RunID || n.CreationAnchor == nil {
		return errors.Join(ErrStateCorrupt, err)
	}
	a, err := w.secondRootRawV2()
	if err != nil {
		return err
	}
	_, expected, err := taskParallelBatchSecondExpectedTaskV2(ctx, w.scope.StateDir, taskParallelBatchSecondReadV2(r), a, n)
	if err != nil || p.prompt != expected || !taskParallelBatchSecondTailMessagesV2(expected, a.MaterialJSON, request.Messages) {
		return errors.Join(ErrVerifierTarget, err)
	}
	run, events, err := w.loadRunV2(ctx, r, n)
	if err != nil || run.Task != expected {
		return errors.Join(ErrStateCorrupt, err)
	}
	if p.node.ID == "worker" && run.LastMutationSeq != 0 {
		if _, err := verifyTaskParallelWriterExecutionForTargetV2(w.scope.StateDir, w.hash, run, events, &w.second.created.Batch.Target, true); err != nil {
			return err
		}
		if err := requireTaskParallelBatchSecondMarkerV2(w.scope, w.second.created.Batch.Target); err != nil {
			return err
		}
	} else {
		if err := requireObservedWorkflowVersion(w.scope.Workspace, w.scope.Config, n.ClaimObservation); err != nil {
			return err
		}
		if p.node.ID == "worker" {
			if err := checkGoalParallelBatchTargetAbsentV1(w.scope, GoalParallelBatchTargetPinV1(w.second.created.Batch.Target)); err != nil {
				return err
			}
		}
		if p.node.ID == "review" {
			if err := requireTaskParallelBatchSecondMarkerV2(w.scope, w.second.created.Batch.Target); err != nil {
				return err
			}
		}
	}
	return w.gate.check(ctx)
}

// taskParallelBatchSecondTailWavePayloadV2 只为从未领取的唯一后继计算原 schema4 专属摘要。
func taskParallelBatchSecondTailWavePayloadV2(s *workflow.TaskParallelBatchSecondSnapshotV2, revision uint64, observation string, claim workflow.TaskParallelClaimV2) (workflow.TaskParallelBatchSecondWavePayloadV2, error) {
	if s == nil || revision != 3 || s.Finished || s.HeadSeq+1 != taskParallelBatchSecondTailClaimSeqV2(claim.StepID) || !slices.Equal(s.ReadyNodes, []string{claim.StepID}) {
		return workflow.TaskParallelBatchSecondWavePayloadV2{}, ErrTaskConflict
	}
	wave := workflow.TaskParallelBatchSecondWavePayloadV2{TaskParallelWavePayloadV2: workflow.TaskParallelWavePayloadV2{AttachedRevision: revision, WorkspaceObservation: observation, Claims: []workflow.TaskParallelClaimV2{claim}}, ExecutionDigest: s.Created.ExecutionDigest}
	digest, err := s.WaveDigestV2(wave)
	if err != nil {
		return workflow.TaskParallelBatchSecondWavePayloadV2{}, err
	}
	wave.ClaimDigest = digest
	return wave, nil
}

// checkSecondTailClaimTargetV2 在实际领取门核原当前 A 或 B 观察；不以历史 A 观察阻断 B 已成功变更。
func checkSecondTailClaimTargetV2(ctx context.Context, input GoalParallelBatchScopeV1, scope TaskScope, hash string, frozen goalParallelBatchSecondPreparedArtifactsV2, s *workflow.TaskParallelBatchSecondSnapshotV2, gate *RuntimeHostParallelBatchSecondV2ClaimGate, step, observation string) error {
	if gate == nil || s == nil || len(frozen.plan.Items) != 2 || !taskParallelBatchSecondTargetV2(s.Created.Batch.Target) {
		return ErrTaskConflict
	}
	if err := gate.check(ctx); err != nil {
		return err
	}
	if step == "worker" {
		if observation != s.RootObservation || observation != s.SourceWorkspaceObservation {
			return ErrVerifierTarget
		}
		if err := gate.checkBatchSecondFirstTarget(ctx, input, frozen.plan); err != nil {
			return err
		}
		scopes, actualHash, err := goalParallelBatchExecutionScopesV1(input, frozen.plan)
		if err != nil || actualHash != hash {
			return errors.Join(ErrTaskConflict, err)
		}
		if err := requireCurrentWorkflowVerification(scopes[0].Workspace, scopes[0].Config, frozen.accepted.report); err != nil {
			return err
		}
	} else if step == "program" || step == "review" {
		if len(s.Nodes) != 6 || s.Nodes[2].State != workflow.TaskParallelSucceededV2 || observation != s.Nodes[2].WorkspaceObservation {
			return ErrVerifierTarget
		}
		if err := requireTaskParallelBatchSecondMarkerV2(scope, s.Created.Batch.Target); err != nil {
			return err
		}
	} else {
		return ErrTaskConflict
	}
	return requireObservedWorkflowVersion(scope.Workspace, scope.Config, observation)
}

// driveTaskParallelBatchSecondThroughReviewV2 唯一未来私有完整 B 运行入口；原实例及工作区租约贯穿五个实际 Run。
// 仅从真实已挂接首头开始，任何不确定停止，不进入其它 Host、重派或决定人门。
func (service Service) driveTaskParallelBatchSecondThroughReviewV2(ctx context.Context, input GoalParallelBatchScopeV1, view TaskView, gate *RuntimeHostParallelBatchSecondV2ClaimGate, handoff []byte, batchDigest string, onEvent EventSink, approve TaskParallelBatchSecondToolApproverV2) (TaskView, error) {
	scope, hash, err := taskParallelExecutionScopeV2(TaskScope{Workspace: input.Workspace, StateDir: input.StateDir, Config: input.Configs[1]})
	if err != nil || gate == nil || approve == nil || view.WorkflowBinding == nil || view.WorkflowBinding.PlanMode != workflow.TaskParallelBatchSecondModeV2 || view.Revision != 3 {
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
	if err != nil || !reflect.DeepEqual(current.Task, view.Task) || len(current.Assignments) != 0 || current.Workflow == nil || current.Workflow.Sequence != 1 || current.Workflow.PlanMode != workflow.TaskParallelBatchSecondModeV2 {
		return view, errors.Join(ErrTaskConflict, err)
	}
	roots, sink, err := service.runTaskParallelBatchSecondRootsInLeaseV2(ctx, input, current.Task, gate, handoff, batchDigest, instance, lease, onEvent)
	if err != nil {
		return view, err
	}
	if !roots.Snapshot.validSecondV2() || roots.Snapshot.HeadSeq != 6 || !slices.Equal(roots.Snapshot.ReadyNodes, []string{"worker"}) {
		return view, ErrStateCorrupt
	}
	if err := service.driveTaskParallelBatchSecondTailV2(ctx, input, scope, hash, current.Task, roots, gate, handoff, batchDigest, lease, sink, approve); err != nil {
		return view, err
	}
	actual, err := service.GetTask(ctx, scope, current.ID)
	if err != nil {
		return view, err
	}
	if actual.Workflow == nil || actual.Workflow.Sequence != 15 || actual.Workflow.Phase != "waiting_human" || actual.Workflow.Verification == nil || actual.Workflow.ParallelBatchSecondV2 == nil || actual.State != task.Active || actual.Revision != 3 {
		return view, ErrStateCorrupt
	}
	return actual, nil
}

// driveTaskParallelBatchSecondTailV2 每个尾节点从当前原实际证据重新核准独一领取。
func (service Service) driveTaskParallelBatchSecondTailV2(ctx context.Context, input GoalParallelBatchScopeV1, scope TaskScope, hash string, current task.Task, rootRead taskParallelExecutionReadV1, gate *RuntimeHostParallelBatchSecondV2ClaimGate, handoff []byte, batchDigest string, lease *lock.Lock, onEvent EventSink, approve TaskParallelBatchSecondToolApproverV2) (err error) {
	if lease == nil || gate == nil || approve == nil || !rootRead.Snapshot.validSecondV2() || rootRead.Snapshot.HeadSeq != 6 {
		return ErrTaskConflict
	}
	id := rootRead.Snapshot.WorkflowID
	store, err := openWorkflowStoreExisting(scope.StateDir, hash)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, store.Close()) }()
	for _, step := range []string{"worker", "program", "review"} {
		actualScope, actualHash, plan, e := service.checkGoalParallelBatchSecondAttachedV2(ctx, input, current, handoff, batchDigest)
		if e != nil || actualHash != hash || actualScope.Workspace != scope.Workspace || actualScope.StateDir != scope.StateDir || actualScope.Config.Fingerprint() != scope.Config.Fingerprint() {
			return errors.Join(ErrTaskConflict, e)
		}
		frozen, e := readGoalParallelBatchSecondFrozenArtifactsV2(ctx, scope.StateDir, hash, current)
		if e != nil || !reflect.DeepEqual(frozen.plan, plan) {
			return errors.Join(ErrStateCorrupt, e)
		}
		a := taskParallelBatchSecondRawArtifactsV2(frozen)
		read, e := readTaskParallelExecutionLedgerV2(ctx, store, id, a)
		if e != nil {
			return e
		}
		s := read.Snapshot.second
		if !read.Snapshot.validSecondV2() || !reflect.DeepEqual(s.Created, rootRead.Snapshot.second.Created) || s.Created.HostLaunch != gate.LaunchRecord() || s.Finished ||
			s.HeadSeq+1 != taskParallelBatchSecondTailClaimSeqV2(step) || !slices.Equal(s.ReadyNodes, []string{step}) {
			return ErrTaskConflict
		}
		if e := gate.checkBatchSecondBinding(ctx, input, current, plan, true); e != nil {
			return e
		}
		if e := requireTaskParallelBatchNoActiveV1(ctx, scope, hash, false); e != nil {
			return e
		}
		configs, fps, e := taskParallelConfigsV2(scope.Config, frozen.definition)
		if e != nil || fps != s.Created.EffectiveConfigs {
			return errors.Join(ErrConfigDrift, e)
		}
		cfg, ok := configs[step]
		if !ok || cfg.Provider.Admission != config.ProviderAdmissionRequired {
			return ErrTaskConflict
		}
		if e := enforceAdmissionGate(scope.StateDir, hash, cfg); e != nil {
			return e
		}
		observation, e := taskParallelBatchObservationV1(scope)
		if e != nil {
			return e
		}
		if e := checkSecondTailClaimTargetV2(ctx, input, scope, hash, frozen, s, gate, step, observation); e != nil {
			return e
		}
		// 领取前核真实前驱；不以声明成功、旧 A 输出或未来 B 报告替代。
		var allowance uint64
		var prompt string
		typed := taskParallelBatchSecondReadV2(read)
		switch step {
		case "worker":
			allowance = frozen.definition.ParallelBudgets.Worker
			prompt, _, e = taskParallelBatchSecondResearchInputV2(ctx, scope.StateDir, typed, a)
		case "program":
			var worker domain.RunProjection
			var events []domain.Event
			var node workflow.TaskParallelNodeV2
			node, worker, events, e = taskParallelBatchSecondCompletedNodeV2(ctx, scope.StateDir, typed, a, "worker")
			if e == nil {
				_, e = verifyTaskParallelWriterExecutionForTargetV2(scope.StateDir, hash, worker, events, &s.Created.Batch.Target, false)
			}
			if e == nil {
				_, e = verifyTaskParallelOutputV2(scope.StateDir, hash, worker, events, "worker", nil, *node.Output)
			}
			commands, cmdErr := verificationCommands(cfg.Verification)
			if cmdErr != nil || len(commands) != 1 || !taskParallelBatchSecondProgramV2(commands[0].Arguments, s.Created.Batch.Target) {
				return errors.Join(ErrVerifierTarget, cmdErr)
			}
			prompt = "工作流独立验证：program"
		case "review":
			allowance = frozen.definition.ParallelBudgets.Review
			var source taskParallelReviewSourcesV2
			source, e = taskParallelBatchSecondReviewSourcesV2(ctx, scope.StateDir, typed, a)
			if e == nil {
				prompt, e = taskParallelExecutionReviewPromptFromSourcesV1(scope.StateDir, read.Snapshot, source)
			}
		}
		if e != nil || !taskParallelBatchSecondExactTaskTextV2(prompt) || strings.Contains(prompt, taskParallelBatchSecondHistoryOpenV2) || strings.Contains(prompt, taskParallelBatchSecondHistoryCloseV2) || strings.Contains(prompt, string(a.MaterialJSON)) {
			return errors.Join(ErrVerifierTarget, e)
		}
		deps, e := s.Dependencies(step)
		if e != nil {
			return e
		}
		session := domain.NewID("session")
		if step == "review" {
			session = ""
		}
		claim := workflow.TaskParallelClaimV2{StepID: step, Attempt: 1, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), SessionID: session, ConfigFingerprint: cfg.Fingerprint(), Allowance: allowance, Dependencies: deps}
		payload, e := taskParallelBatchSecondTailWavePayloadV2(s, current.Revision, observation, claim)
		if e != nil {
			return e
		}
		raw, e := workflow.EncodeTaskParallelPayloadV2(payload)
		if e != nil {
			return e
		}
		var receipt workflowsqlite.TaskParallelAppendReceiptV2
		e = gate.WithHostClaimGate(ctx, func() error {
			if e := checkSecondTailClaimTargetV2(ctx, input, scope, hash, frozen, s, gate, step, observation); e != nil {
				return e
			}
			if e := requireTaskParallelBatchSecondCurrentV2(ctx, scope.StateDir, hash, current); e != nil {
				return e
			}
			exact, e := reopenTaskParallelBatchSecondRawV2(scope.StateDir, hash, s.Created, a)
			if e != nil {
				return e
			}
			receipt, e = store.AppendTaskParallelBatchSecondV2(ctx, taskParallelExecutionHeadV1(read.Snapshot), workflow.EventDraft{WorkflowID: id, WorkspaceHash: hash, Type: workflow.TaskParallelBatchSecondWaveClaimedV2, OccurredAt: time.Now().UTC(), Payload: raw}, domain.NewID("wfe"), exact.DefinitionJSON, exact.BatchPlanJSON, exact.SourceReceiptJSON, exact.MaterialJSON)
			if e != nil {
				return e
			}
			if !receipt.Confirmed || receipt.ReadbackHead.Sequence != s.HeadSeq+1 || receipt.ReadbackHead.Hash != receipt.Attempted.EventHash {
				return workflowsqlite.ErrTaskParallelCommitUnconfirmedV2
			}
			return nil
		})
		if e != nil {
			if receipt.Attempted.EventID != "" {
				return fmt.Errorf("原第二项尾领取尝试 %s/%s: %w", receipt.Attempted.EventID, receipt.Attempted.EventHash, e)
			}
			return e
		}
		pinned := taskParallelBatchSecondArtifactsV2{DefinitionJSON: slices.Clone(a.DefinitionJSON), BatchPlanJSON: slices.Clone(a.BatchPlanJSON), SourceReceiptJSON: slices.Clone(a.SourceReceiptJSON), MaterialJSON: slices.Clone(a.MaterialJSON)}
		w := &taskParallelWaveV2{scope: scope, hash: hash, id: id, store: store, gate: gate, lease: lease, active: true, members: map[domain.RunID]*taskParallelRunV2{}, bootsReady: make(chan struct{}), boundReady: make(chan struct{}),
			second: &taskParallelBatchSecondRootWaveV2{current: current, created: s.Created, artifacts: pinned, claimHash: receipt.Attempted.EventHash, tailStep: step, claimSequence: s.HeadSeq + 1, gate: gate}}
		claimed, e := w.readSecondTailWaveV2(ctx)
		if e != nil || claimed.Snapshot.HeadSeq != s.HeadSeq+1 || !sameTaskParallelBatchSecondCreatedEventV2(claimed.Events[len(claimed.Events)-1], receipt.Attempted) {
			return errors.Join(workflowsqlite.ErrTaskParallelCommitUnconfirmedV2, e)
		}
		node, e := w.executionNodeV2(claimed.Snapshot, step)
		if e != nil || node.State != workflow.TaskParallelClaimedV2 || node.Claim == nil || !reflect.DeepEqual(*node.Claim, claim) {
			return errors.Join(ErrStateCorrupt, e)
		}
		x, actualPrompt, e := taskParallelBatchSecondExpectedTaskV2(ctx, scope.StateDir, taskParallelBatchSecondReadV2(claimed), pinned, node)
		if e != nil || actualPrompt != prompt || x.Link.ClaimEventHash != receipt.Attempted.EventHash {
			return errors.Join(ErrStateCorrupt, e)
		}
		member := &taskParallelRunV2{wave: w, node: node, config: cfg, prompt: prompt, plan: x.Reference.script}
		if step == "worker" || step == "program" {
			member.secondApprove = approve
		}
		if !member.secondRoleAllowedV2() {
			return ErrTaskConflict
		}
		state, runErr, settleErr, observe, stop, setupErr := service.runTaskParallelPreparedMemberV2(ctx, w, member, claim, prompt, cfg, onEvent)
		if setupErr != nil {
			return setupErr
		}
		if settleErr == nil && state != workflow.StepSucceeded {
			fresh, e := w.readSecondTailWaveV2(observe)
			if e != nil {
				settleErr = e
			} else {
				finish := workflow.RunStateFailed
				if state == workflow.StepCancelled {
					finish = workflow.RunStateCancelled
				}
				settleErr = w.appendSecondRootWaveV2(observe, fresh.Snapshot, workflow.TaskParallelFinishedV2, workflow.TaskParallelFinishedPayloadV2{State: finish, Reason: "第二项尾节点已观察真实失败或取消"})
			}
			runErr = errors.Join(runErr, ErrTaskTransition)
		}
		stop()
		if runErr != nil || settleErr != nil {
			return errors.Join(runErr, settleErr)
		}
	}
	frozen, e := readGoalParallelBatchSecondFrozenArtifactsV2(ctx, scope.StateDir, hash, current)
	if e != nil {
		return e
	}
	a := taskParallelBatchSecondRawArtifactsV2(frozen)
	final, e := readTaskParallelExecutionLedgerV2(ctx, store, id, a)
	if e != nil || !final.Snapshot.validSecondV2() || final.Snapshot.HeadSeq != 15 || !final.Snapshot.HumanReview || final.Snapshot.Finished {
		return errors.Join(ErrStateCorrupt, e)
	}
	report, e := taskParallelBatchSecondVerifiedReportV2(ctx, scope.StateDir, taskParallelBatchSecondReadV2(final), a)
	if e != nil {
		return e
	}
	if e := requireTaskParallelBatchSecondMarkerV2(scope, final.Snapshot.second.Created.Batch.Target); e != nil {
		return e
	}
	if e := requireCurrentWorkflowVerification(scope.Workspace, scope.Config, report); e != nil {
		return e
	}
	return gate.check(ctx)
}
