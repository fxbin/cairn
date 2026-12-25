// [INPUT]: 实际已挂接第二项首个 Created、原四制品、原 A 验收观察和专属 Host/实例/工作区租约。
// [OUTPUT]: 私有 schema4 原子双根领取、实际 Run 归属/全波绑定/只读请求和已观察根结果。
// [POS]: 仅供未来同一 Host 完整链内部使用；没有独立根 Host 入口，尾节点须另经同一私有领取和真实审批；不恢复。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"bytes"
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
	"github.com/fxbin/cairn/internal/runtime/artifact"
	"github.com/fxbin/cairn/internal/runtime/lock"
)

// TaskParallelBatchSecondToolApprovalRequestV2 预留第二项独立实际尾链的待审批坐标；双根绝不调用。
type TaskParallelBatchSecondToolApprovalRequestV2 struct {
	TaskParallelToolApprovalRequestV2
	WorkflowID      workflow.ID `json:"workflow_id"`
	ExecutionDigest string      `json:"execution_digest"`
}
type TaskParallelBatchSecondToolApprovalDecisionV2 struct {
	TaskParallelToolApprovalDecisionV2
	WorkflowID      workflow.ID `json:"workflow_id"`
	ExecutionDigest string      `json:"execution_digest"`
	ArgumentsSHA256 string      `json:"arguments_sha256"`
}
type TaskParallelBatchSecondToolApproverV2 func(context.Context, TaskParallelBatchSecondToolApprovalRequestV2) (TaskParallelBatchSecondToolApprovalDecisionV2, error)

// taskParallelBatchSecondRootWaveV2 保存原 B 私有真实波次身份；默认仅双根，尾节点另核专属位置。
type taskParallelBatchSecondRootWaveV2 struct {
	current       task.Task
	created       workflow.TaskParallelBatchSecondCreatedPayloadV2
	artifacts     taskParallelBatchSecondArtifactsV2
	claimHash     string
	tailStep      string
	claimSequence uint64
	gate          *RuntimeHostParallelBatchSecondV2ClaimGate
}

// taskParallelBatchSecondFirstWaveV2 仅由精确首 Created 和两个独立领取声明计算 B 专属首波摘要。
func taskParallelBatchSecondFirstWaveV2(read workflowsqlite.TaskParallelBatchSecondReadV2, def WorkflowDefinition, revision uint64, observation string, claims []workflow.TaskParallelClaimV2) (workflow.TaskParallelBatchSecondWavePayloadV2, error) {
	if !taskParallelBatchSecondHeadOneV2(read, def) || revision != 3 || len(claims) != 2 ||
		claims[0].StepID != "research-a" || claims[1].StepID != "research-b" {
		return workflow.TaskParallelBatchSecondWavePayloadV2{}, ErrTaskConflict
	}
	s := read.Snapshot
	source := s.Created.Batch.Source
	p := workflow.TaskParallelBatchSecondWavePayloadV2{
		TaskParallelWavePayloadV2: workflow.TaskParallelWavePayloadV2{AttachedRevision: revision, WorkspaceObservation: observation, Claims: claims},
		ExecutionDigest:           s.Created.ExecutionDigest, ResearchAPredecessor: &source,
	}
	digest, err := s.WaveDigestV2(p)
	if err != nil {
		return workflow.TaskParallelBatchSecondWavePayloadV2{}, err
	}
	p.ClaimDigest = digest
	return p, nil
}

// reopenTaskParallelBatchSecondRawV2 再核保存的原四制品与领取时冻结字节；不读取任意路径或替换源。
func reopenTaskParallelBatchSecondRawV2(stateDir, hash string, created workflow.TaskParallelBatchSecondCreatedPayloadV2, expected taskParallelBatchSecondArtifactsV2) (taskParallelBatchSecondArtifactsV2, error) {
	refs := []struct {
		ref contract.Ref
		max int64
		raw []byte
	}{
		{created.Definition.Artifact, 8192, expected.DefinitionJSON},
		{created.Batch.BatchPlanRef, TaskPlannerCandidateMaxBytes, expected.BatchPlanJSON},
		{created.Batch.Source.SourceReceiptRef, goalParallelBatchPredecessorReceiptMaxV1, expected.SourceReceiptJSON},
		{created.Batch.Source.MaterialRef, goalParallelBatchPredecessorMaterialMaxV1, expected.MaterialJSON},
	}
	store := artifact.Store{Root: manifestArtifactRoot(stateDir, hash)}
	var raws [4][]byte
	for i, item := range refs {
		actual, err := store.OpenBounded(item.ref, item.max)
		if err != nil || int64(len(actual)) != item.ref.Bytes || !bytes.Equal(actual, item.raw) {
			return taskParallelBatchSecondArtifactsV2{}, errors.Join(ErrStateCorrupt, err)
		}
		raws[i] = actual
	}
	return taskParallelBatchSecondArtifactsV2{DefinitionJSON: raws[0], BatchPlanJSON: raws[1], SourceReceiptJSON: raws[2], MaterialJSON: raws[3]}, nil
}

func (w *taskParallelWaveV2) secondRootRawV2() (taskParallelBatchSecondArtifactsV2, error) {
	if w.second == nil || w.second.gate == nil || w.gate != w.second.gate || !workflow.IsTaskParallelBatchSecondWorkflowIDV2(w.id) ||
		w.second.current.WorkflowBinding == nil || w.second.current.WorkflowBinding.WorkflowID != string(w.id) ||
		w.second.current.Revision != 3 || w.second.current.WorkspaceHash != w.hash || w.second.created.HostLaunch != w.second.gate.LaunchRecord() {
		return taskParallelBatchSecondArtifactsV2{}, ErrTaskConflict
	}
	return reopenTaskParallelBatchSecondRawV2(w.scope.StateDir, w.hash, w.second.created, w.second.artifacts)
}

// readSecondRootWaveV2 冷读只允许原首波的两个节点；收束时即使 Host 已停止仍可观察原持久事实。
func (w *taskParallelWaveV2) readSecondRootWaveV2(ctx context.Context) (taskParallelExecutionReadV1, error) {
	a, err := w.secondRootRawV2()
	if err != nil {
		return taskParallelExecutionReadV1{}, err
	}
	if err := requireTaskParallelBatchSecondCurrentV2(ctx, w.scope.StateDir, w.hash, w.second.current); err != nil {
		return taskParallelExecutionReadV1{}, err
	}
	r, err := readTaskParallelExecutionLedgerV2(ctx, w.store, w.id, a)
	if err != nil {
		return taskParallelExecutionReadV1{}, err
	}
	s := r.Snapshot
	if !s.validSecondV2() || s.WorkspaceHash != w.hash || !reflect.DeepEqual(s.second.Created, w.second.created) ||
		len(r.Events) < 2 || len(r.Events) > 7 || r.Events[1].Type != workflow.TaskParallelBatchSecondWaveClaimedV2 ||
		r.Events[1].EventHash != w.second.claimHash || len(s.Nodes) != 6 {
		return taskParallelExecutionReadV1{}, ErrStateCorrupt
	}
	for i, n := range s.Nodes {
		if i < 2 {
			if n.Claim == nil || n.ClaimEventHash != w.second.claimHash || n.ID != []string{"research-a", "research-b"}[i] {
				return taskParallelExecutionReadV1{}, ErrStateCorrupt
			}
		} else if n.Claim != nil || n.State != workflow.TaskParallelPendingV2 {
			return taskParallelExecutionReadV1{}, ErrStateCorrupt
		}
	}
	return r, nil
}

// appendSecondRootWaveV2 仅共享原专属波次绑定、观察和失败/取消收束，原确切 CAS 回执不明即停。
func (w *taskParallelWaveV2) appendSecondRootWaveV2(ctx context.Context, s *taskParallelExecutionStateV1, kind workflow.EventType, p any) error {
	if !s.validSecondV2() {
		return ErrStateCorrupt
	}
	if kind == workflow.TaskParallelFinishedV2 {
		finish, ok := p.(workflow.TaskParallelFinishedPayloadV2)
		if !ok || (finish.State != workflow.RunStateFailed && finish.State != workflow.RunStateCancelled) {
			return ErrTaskConflict
		}
	}
	r, err := w.read(ctx)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(s.second, r.Snapshot.second) {
		return workflow.ErrConflict
	}
	a, err := w.secondRootRawV2()
	if err != nil {
		return err
	}
	receipt, err := appendTaskParallelBatchSecondExecutionV2(ctx, w.store, r, a, kind, p)
	if err != nil {
		if receipt.Attempted.EventID != "" {
			return fmt.Errorf("原第二项事件尝试 %s/%s: %w", receipt.Attempted.EventID, receipt.Attempted.EventHash, err)
		}
		return err
	}
	if !receipt.Confirmed || receipt.ReadbackHead.Sequence != s.HeadSeq+1 || receipt.ReadbackHead.Hash != receipt.Attempted.EventHash {
		return workflowsqlite.ErrTaskParallelCommitUnconfirmedV2
	}
	return nil
}

// executionNodeV2 对 B 只读取实际 schema4 双根节点；旧路径仍使用原专属选择器。
func (w *taskParallelWaveV2) executionNodeV2(s *taskParallelExecutionStateV1, id string) (workflow.TaskParallelNodeV2, error) {
	if w.second == nil {
		return taskParallelExecutionNodeV1(s, id)
	}
	if s.validSecondV2() && s.WorkflowID == w.id && (w.second.tailStep == "" && (id == "research-a" || id == "research-b") || w.second.tailStep == id) {
		for _, n := range s.second.Nodes {
			if n.ID == id && n.Claim != nil && n.ClaimEventHash == w.second.claimHash {
				return n, nil
			}
		}
	}
	return workflow.TaskParallelNodeV2{}, ErrStateCorrupt
}

func (w *taskParallelWaveV2) secondExpectedRootV2(r taskParallelExecutionReadV1, n workflow.TaskParallelNodeV2) (taskParallelBatchSecondExpectedRunV2, error) {
	actual, err := w.executionNodeV2(r.Snapshot, n.ID)
	if err != nil || !reflect.DeepEqual(actual, n) || w.second == nil {
		return taskParallelBatchSecondExpectedRunV2{}, errors.Join(ErrStateCorrupt, err)
	}
	a, err := w.secondRootRawV2()
	if err != nil {
		return taskParallelBatchSecondExpectedRunV2{}, err
	}
	expected, err := taskParallelBatchSecondExpectedRunReferenceV2(r.Events, a, n.ID)
	if err != nil || expected.RootTask == "" || expected.Link.RunID != n.Claim.RunID || expected.Link.ClaimEventHash != w.second.claimHash ||
		expected.Reference.media != taskParallelBatchSecondRunMediaTypeV2 || expected.Reference.script != nil {
		return taskParallelBatchSecondExpectedRunV2{}, errors.Join(ErrStateCorrupt, err)
	}
	return expected, nil
}

// readRunV2 核实际 Journal，B 使用独立媒体/实际 Task 字节，旧调用原函数。
func (w *taskParallelWaveV2) readRunV2(ctx context.Context, r taskParallelExecutionReadV1, n workflow.TaskParallelNodeV2, events []domain.Event) (domain.RunProjection, error) {
	if w.second == nil {
		return readTaskParallelExecutionRunV1(ctx, w.scope.StateDir, r.Snapshot, n, events)
	}
	if w.second.tailStep != "" {
		a, err := w.secondRootRawV2()
		if err != nil {
			return domain.RunProjection{}, err
		}
		expected, prompt, err := taskParallelBatchSecondExpectedTaskV2(ctx, w.scope.StateDir, taskParallelBatchSecondReadV2(r), a, n)
		if err != nil {
			return domain.RunProjection{}, err
		}
		return readTaskParallelExecutionRunWithTaskV2(ctx, w.scope.StateDir, r.Snapshot, n, events, &expected, prompt)
	}
	expected, err := w.secondExpectedRootV2(r, n)
	if err != nil {
		return domain.RunProjection{}, err
	}
	return readTaskParallelExecutionRunWithExpectedV2(ctx, w.scope.StateDir, r.Snapshot, n, events, &expected)
}
func (w *taskParallelWaveV2) loadRunV2(ctx context.Context, r taskParallelExecutionReadV1, n workflow.TaskParallelNodeV2) (domain.RunProjection, []domain.Event, error) {
	if w.second == nil {
		return loadTaskParallelExecutionRunV1(ctx, w.scope.StateDir, r.Snapshot, n)
	}
	if _, err := w.executionNodeV2(r.Snapshot, n.ID); err != nil || n.Claim == nil {
		return domain.RunProjection{}, nil, errors.Join(ErrStateCorrupt, err)
	}
	j, err := openReadOnlyJournalContext(ctx, w.scope.StateDir, w.hash)
	if err != nil {
		return domain.RunProjection{}, nil, err
	}
	events, readErr := j.Load(ctx, n.Claim.RunID)
	if err := errors.Join(readErr, j.Close()); err != nil {
		return domain.RunProjection{}, nil, err
	}
	run, err := w.readRunV2(ctx, r, n, events)
	if err != nil {
		return domain.RunProjection{}, nil, err
	}
	return run, events, nil
}

func (p *taskParallelRunV2) storeSecondRootLinkV2(r taskParallelExecutionReadV1, n workflow.TaskParallelNodeV2, boot *Boot) (contract.Ref, error) {
	expected, err := p.wave.secondExpectedRootV2(r, n)
	if err != nil || expected.RootTask != p.prompt {
		return contract.Ref{}, errors.Join(ErrStateCorrupt, err)
	}
	ref, err := boot.Artifacts.Put(expected.Raw, "application/json")
	if err != nil {
		return contract.Ref{}, err
	}
	if ref.SHA256 != taskParallelEvidenceDigestV2(expected.Raw) || ref.Bytes != int64(len(expected.Raw)) {
		return contract.Ref{}, ErrStateCorrupt
	}
	ref.MediaType, ref.TruncatedPreview = taskParallelBatchSecondRunMediaTypeV2, ""
	return ref, nil
}

func (w *taskParallelWaveV2) verifySecondRootOwnerV2(ctx context.Context, r taskParallelExecutionReadV1, n workflow.TaskParallelNodeV2) error {
	a, err := w.secondRootRawV2()
	if err != nil {
		return err
	}
	owner, err := w.store.ReadTaskParallelBatchSecondRunOwnerV2(ctx, w.hash, n.Claim.RunID, a.DefinitionJSON, a.BatchPlanJSON, a.SourceReceiptJSON, a.MaterialJSON)
	if err != nil || owner.WorkflowID != w.id || owner.WorkspaceHash != w.hash || owner.Head != taskParallelExecutionHeadV1(r.Snapshot) ||
		!reflect.DeepEqual(owner.Node, n) || !reflect.DeepEqual(owner.Created, r.Snapshot.second.Created) {
		return errors.Join(ErrStateCorrupt, err)
	}
	return nil
}

// taskParallelBatchSecondRootMessagesV2 逐请求核唯一原用户任务；其它消息不得出现直接前序材料标记。
func taskParallelBatchSecondRootMessagesV2(expected taskParallelBatchSecondExpectedRunV2, messages []ports.Message) bool {
	if expected.RootTask == "" || (expected.Link.StepID != "research-a" && expected.Link.StepID != "research-b") ||
		(expected.Link.StepID == "research-a") != (expected.Link.ResearchAPredecessor != nil) {
		return false
	}
	users := 0
	for _, m := range messages {
		if m.Role == "user" {
			users++
			if m.Content != expected.RootTask {
				return false
			}
		} else if strings.Contains(m.Content, taskParallelBatchSecondHistoryOpenV2) || strings.Contains(m.Content, taskParallelBatchSecondHistoryCloseV2) {
			return false
		}
	}
	return users == 1
}

// checkSecondRootRequestV2 在实际发送前冷读原领取、原四制品、实际 RunCreated.Task 和全绑定事实，不以预期链接代替实际请求。
func (p *taskParallelRunV2) checkSecondRootRequestV2(ctx context.Context, request ports.ModelRequest) error {
	w := p.wave
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.active || w.bound != len(w.members) || len(w.members) != 2 || p.node.Claim == nil || w.members[p.node.Claim.RunID] != p {
		return ErrTaskConflict
	}
	r, err := w.readSecondRootWaveV2(ctx)
	if err != nil {
		return err
	}
	n, err := w.executionNodeV2(r.Snapshot, p.node.ID)
	if err != nil || n.State != workflow.TaskParallelBoundV2 || n.Claim.RunID != p.node.Claim.RunID || n.CreationAnchor == nil {
		return errors.Join(ErrStateCorrupt, err)
	}
	expected, err := w.secondExpectedRootV2(r, n)
	if err != nil || p.prompt != expected.RootTask || !taskParallelBatchSecondRootMessagesV2(expected, request.Messages) {
		return errors.Join(ErrVerifierTarget, err)
	}
	run, _, err := w.loadRunV2(ctx, r, n)
	if err != nil || run.Task != expected.RootTask {
		return errors.Join(ErrStateCorrupt, err)
	}
	if err := requireObservedWorkflowVersion(w.scope.Workspace, w.scope.Config, n.ClaimObservation); err != nil {
		return err
	}
	return w.gate.check(ctx)
}

// runTaskParallelBatchSecondRootsInLeaseV2 仅供后来完整同一 Host 驱动在原实例锁、工作区锁中使用。
// 该私有阶段不取得新 Host、不释放调用者租约、不自动进入 Writer 或回传虚构成功状态。
func (service Service) runTaskParallelBatchSecondRootsInLeaseV2(ctx context.Context, input GoalParallelBatchScopeV1, current task.Task, gate *RuntimeHostParallelBatchSecondV2ClaimGate, handoff []byte, batchDigest string, instance, lease *lock.Lock, onEvent EventSink) (result taskParallelExecutionReadV1, sink EventSink, err error) {
	if instance == nil || lease == nil || instance == lease || gate == nil || current.Revision != 3 || current.State != task.Active || current.Completion != nil ||
		current.WorkflowBinding == nil || current.WorkflowBinding.ValidateGoalParallelBatchSecondAttachedV2() != nil {
		return result, nil, ErrTaskConflict
	}
	scope, hash, plan, err := service.checkGoalParallelBatchSecondAttachedV2(ctx, input, current, handoff, batchDigest)
	if err != nil {
		return result, nil, err
	}
	scopes, actualHash, err := goalParallelBatchExecutionScopesV1(input, plan)
	if err != nil || actualHash != hash || scope.Workspace != scopes[1].Workspace || scope.StateDir != scopes[1].StateDir || scope.Config.Fingerprint() != scopes[1].Config.Fingerprint() {
		return result, nil, errors.Join(ErrTaskConflict, err)
	}
	frozen, err := readGoalParallelBatchSecondFrozenArtifactsV2(ctx, scope.StateDir, hash, current)
	if err != nil || !reflect.DeepEqual(frozen.plan, plan) {
		return result, nil, errors.Join(ErrTaskConflict, err)
	}
	read, err := readTaskParallelBatchSecondCreationV2(ctx, scope.StateDir, hash, current, frozen)
	if err != nil || !taskParallelBatchSecondHeadOneV2(read, frozen.definition) || read.Snapshot.Created.HostLaunch != gate.LaunchRecord() {
		return result, nil, errors.Join(ErrTaskConflict, err)
	}
	s := read.Snapshot
	if err := gate.checkBatchSecondBinding(ctx, input, current, plan, true); err != nil {
		return result, nil, err
	}
	configs, fps, err := taskParallelConfigsV2(scope.Config, frozen.definition)
	if err != nil || fps != s.Created.EffectiveConfigs {
		return result, nil, errors.Join(ErrConfigDrift, err)
	}
	for _, id := range []string{"research-a", "research-b", "worker", "review"} {
		cfg, ok := configs[id]
		if !ok || cfg.Provider.Admission != config.ProviderAdmissionRequired {
			return result, nil, ErrTaskConflict
		}
		if err := enforceAdmissionGate(scope.StateDir, hash, cfg); err != nil {
			return result, nil, err
		}
	}
	if err := requireTaskParallelBatchNoActiveV1(ctx, scope, hash, false); err != nil {
		return result, nil, err
	}
	if err := gate.checkBatchSecondFirstTarget(ctx, input, plan); err != nil {
		return result, nil, err
	}
	if err := requireCurrentWorkflowVerification(scopes[0].Workspace, scopes[0].Config, frozen.accepted.report); err != nil {
		return result, nil, err
	}
	observation, err := taskParallelBatchObservationV1(scope)
	if err != nil || observation != s.SourceWorkspaceObservation {
		return result, nil, errors.Join(ErrVerifierTarget, err)
	}
	claims := []workflow.TaskParallelClaimV2{}
	for _, id := range []string{"research-a", "research-b"} {
		deps, err := s.Dependencies(id)
		if err != nil {
			return result, nil, err
		}
		cap := frozen.definition.ParallelBudgets.ResearchA
		if id == "research-b" {
			cap = frozen.definition.ParallelBudgets.ResearchB
		}
		claims = append(claims, workflow.TaskParallelClaimV2{StepID: id, Attempt: 1, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), SessionID: domain.NewID("session"), ConfigFingerprint: configs[id].Fingerprint(), Allowance: cap, Dependencies: deps})
	}
	wave, err := taskParallelBatchSecondFirstWaveV2(read, frozen.definition, current.Revision, observation, claims)
	if err != nil {
		return result, nil, err
	}
	payload, err := workflow.EncodeTaskParallelPayloadV2(wave)
	if err != nil {
		return result, nil, err
	}
	a := taskParallelBatchSecondRawArtifactsV2(frozen)
	store, err := openWorkflowStoreExisting(scope.StateDir, hash)
	if err != nil {
		return result, nil, err
	}
	defer func() { err = errors.Join(err, store.Close()) }()
	var receipt workflowsqlite.TaskParallelAppendReceiptV2
	if claimErr := gate.WithHostClaimGate(ctx, func() error {
		if err := gate.checkBatchSecondFirstTarget(ctx, input, plan); err != nil {
			return err
		}
		if err := requireCurrentWorkflowVerification(scopes[0].Workspace, scopes[0].Config, frozen.accepted.report); err != nil {
			return err
		}
		if err := requireObservedWorkflowVersion(scope.Workspace, scope.Config, observation); err != nil {
			return err
		}
		if err := requireTaskParallelBatchSecondCurrentV2(ctx, scope.StateDir, hash, current); err != nil {
			return err
		}
		exact, err := reopenTaskParallelBatchSecondRawV2(scope.StateDir, hash, s.Created, a)
		if err != nil {
			return err
		}
		receipt, err = store.AppendTaskParallelBatchSecondV2(ctx, workflowsqlite.TaskParallelHeadV2{Sequence: s.HeadSeq, Hash: s.HeadHash}, workflow.EventDraft{
			WorkflowID: s.WorkflowID, WorkspaceHash: hash, Type: workflow.TaskParallelBatchSecondWaveClaimedV2, OccurredAt: time.Now().UTC(), Payload: payload,
		}, domain.NewID("wfe"), exact.DefinitionJSON, exact.BatchPlanJSON, exact.SourceReceiptJSON, exact.MaterialJSON)
		if err != nil {
			return err
		}
		if !receipt.Confirmed || receipt.ReadbackHead.Sequence != 2 || receipt.ReadbackHead.Hash != receipt.Attempted.EventHash {
			return workflowsqlite.ErrTaskParallelCommitUnconfirmedV2
		}
		return nil
	}); claimErr != nil {
		if receipt.Attempted.EventID != "" {
			return result, nil, fmt.Errorf("原第二项双根领取尝试 %s/%s: %w", receipt.Attempted.EventID, receipt.Attempted.EventHash, claimErr)
		}
		return result, nil, claimErr
	}
	pinned := taskParallelBatchSecondArtifactsV2{DefinitionJSON: slices.Clone(a.DefinitionJSON), BatchPlanJSON: slices.Clone(a.BatchPlanJSON), SourceReceiptJSON: slices.Clone(a.SourceReceiptJSON), MaterialJSON: slices.Clone(a.MaterialJSON)}
	w := &taskParallelWaveV2{scope: scope, hash: hash, id: s.WorkflowID, store: store, gate: gate, lease: lease, active: true, members: map[domain.RunID]*taskParallelRunV2{}, bootsReady: make(chan struct{}), boundReady: make(chan struct{}),
		second: &taskParallelBatchSecondRootWaveV2{current: current, created: s.Created, artifacts: pinned, claimHash: receipt.Attempted.EventHash, gate: gate}}
	claimed, err := w.readSecondRootWaveV2(ctx)
	if err != nil || len(claimed.Events) != 2 || !sameTaskParallelBatchSecondCreatedEventV2(claimed.Events[1], receipt.Attempted) {
		return result, nil, errors.Join(workflowsqlite.ErrTaskParallelCommitUnconfirmedV2, err)
	}
	for _, c := range claims {
		n, err := w.executionNodeV2(claimed.Snapshot, c.StepID)
		if err != nil || n.State != workflow.TaskParallelClaimedV2 || !reflect.DeepEqual(*n.Claim, c) {
			return result, nil, errors.Join(ErrTaskConflict, err)
		}
		expected, err := w.secondExpectedRootV2(claimed, n)
		if err != nil {
			return result, nil, err
		}
		w.members[c.RunID] = &taskParallelRunV2{wave: w, node: n, config: configs[c.StepID], prompt: expected.RootTask}
	}
	if len(w.members) != 2 {
		return result, nil, ErrTaskConflict
	}
	sink, runErr, setupErr := service.runTaskParallelRootMembersV2(ctx, w, onEvent)
	if setupErr != nil {
		return result, sink, errors.Join(runErr, setupErr)
	}
	observe, stop := context.WithTimeout(context.WithoutCancel(ctx), workflowCommitTimeout)
	defer stop()
	r, err := w.readSecondRootWaveV2(observe)
	if err != nil {
		return result, sink, errors.Join(runErr, err)
	}
	aNode, bNode := r.Snapshot.Nodes[0], r.Snapshot.Nodes[1]
	settled := func(n workflow.TaskParallelNodeV2) bool {
		return n.State == workflow.TaskParallelSucceededV2 || n.State == workflow.TaskParallelFailedV2 || n.State == workflow.TaskParallelCancelledV2
	}
	if settled(aNode) && settled(bNode) {
		state := ""
		if aNode.State == workflow.TaskParallelFailedV2 || bNode.State == workflow.TaskParallelFailedV2 {
			state = workflow.RunStateFailed
		} else if aNode.State == workflow.TaskParallelCancelledV2 || bNode.State == workflow.TaskParallelCancelledV2 {
			state = workflow.RunStateCancelled
		}
		if state != "" {
			if e := w.appendSecondRootWaveV2(observe, r.Snapshot, workflow.TaskParallelFinishedV2, workflow.TaskParallelFinishedPayloadV2{State: state, Reason: "已观察第二项两研究根实际终态，停止后续节点"}); e != nil {
				return r, sink, errors.Join(runErr, e)
			}
			r, err = w.readSecondRootWaveV2(observe)
			return r, sink, errors.Join(ErrTaskTransition, runErr, err)
		}
	}
	if runErr != nil || ctx.Err() != nil || !settled(aNode) || !settled(bNode) || aNode.State != workflow.TaskParallelSucceededV2 || bNode.State != workflow.TaskParallelSucceededV2 ||
		!slices.Equal(r.Snapshot.ReadyNodes, []string{"worker"}) || r.Snapshot.Finished {
		return r, sink, errors.Join(ErrWorkflowAttemptUnconfirmed, runErr, ctx.Err())
	}
	// 双根真实结果复核后才向未来同一租约尾驱动交还私有事实；不调用 GetTask 虚构后续状态。
	for _, n := range []workflow.TaskParallelNodeV2{aNode, bNode} {
		run, events, err := w.loadRunV2(observe, r, n)
		if err != nil || n.Output == nil {
			return r, sink, errors.Join(ErrStateCorrupt, err)
		}
		if _, err := verifyTaskParallelOutputV2(scope.StateDir, hash, run, events, n.ID, nil, *n.Output); err != nil {
			return r, sink, err
		}
	}
	if err := gate.checkBatchSecondFirstTarget(ctx, input, plan); err != nil {
		return r, sink, err
	}
	if err := requireCurrentWorkflowVerification(scopes[0].Workspace, scopes[0].Config, frozen.accepted.report); err != nil {
		return r, sink, err
	}
	return r, sink, nil
}
