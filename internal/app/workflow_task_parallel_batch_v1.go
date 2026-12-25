// [INPUT]: 原批计划、第一项实际已准备/挂接任务、独立 Host 领取门及冻结制品。
// [OUTPUT]: schema3 专属原链、实际 Run 双向归属、同租约尾链、独立人门；旧 ledger 入口拒新世代。
// [POS]: 只允许固定私有第一项；不准备第二项、不批准工具、不自动接受或通用恢复。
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
	"time"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/runtime/artifact"
	"github.com/fxbin/cairn/internal/runtime/lock"
)

// taskParallelLiveClaimGateV1 仅供已有专属实际 Host 门借用原成员装配/绑定检查，外部不可实现私有 check。
type taskParallelLiveClaimGateV1 interface {
	check(context.Context) error
	LaunchRecord() workflow.HostLaunchRecordV1
	WithHostClaimGate(context.Context, func() error) error
}

// TaskParallelBatchStatusV1 明确区分新批原事实的只读投影，旧 V2 回显不作为批次身份。
type TaskParallelBatchStatusV1 struct {
	TaskParallelStatusV2
	Batch           workflow.TaskParallelBatchExecutionBindingV1 `json:"batch"`
	ExecutionDigest string                                       `json:"execution_digest"`
}

// TaskParallelBatchGateDecisionV1 明确提交原完整只读选择和实际决定，不默填理由或批准。
type TaskParallelBatchGateDecisionV1 struct {
	Review   GoalParallelBatchGateReviewV1 `json:"review"`
	Decision string                        `json:"decision"`
	Reason   string                        `json:"reason"`
}

// taskParallelExecutionReadV1 保留实际原始事件与各自严格类型的领域投影；不代表真实挂接。
type taskParallelExecutionReadV1 struct {
	Events   []workflow.Event
	Snapshot *taskParallelExecutionStateV1
}

// taskParallelExecutionHeadV1 取真实当前链头供准确 CAS。
func taskParallelExecutionHeadV1(s *taskParallelExecutionStateV1) workflowsqlite.TaskParallelHeadV2 {
	return workflowsqlite.TaskParallelHeadV2{Sequence: s.HeadSeq, Hash: s.HeadHash}
}

// readTaskParallelExecutionLedgerV1 明确按保留子域及实际批计划正文选择专属读取，拒绝缺失或混合。
func readTaskParallelExecutionLedgerV1(ctx context.Context, store *workflowsqlite.Store, id workflow.ID, body, planBody []byte) (taskParallelExecutionReadV1, error) {
	var out taskParallelExecutionReadV1
	if workflow.IsTaskParallelBatchSecondWorkflowIDV2(id) {
		return out, ErrTaskConflict
	}
	if workflow.IsTaskParallelBatchWorkflowIDV1(id) {
		if len(planBody) == 0 {
			return out, ErrStateCorrupt
		}
		r, err := store.ReadTaskParallelBatchV1(ctx, id, body, planBody)
		if err != nil {
			return out, err
		}
		out.Events, out.Snapshot = r.Events, taskParallelExecutionStateFromBatchV1(r.Snapshot)
	} else {
		if len(planBody) != 0 {
			return out, ErrStateCorrupt
		}
		r, err := store.ReadTaskParallelV2(ctx, id, body)
		if err != nil {
			return out, err
		}
		out.Events, out.Snapshot = r.Events, taskParallelExecutionStateFromV2(r.Snapshot)
	}
	if !out.Snapshot.valid() {
		return taskParallelExecutionReadV1{}, ErrStateCorrupt
	}
	return out, nil
}

// appendTaskParallelBatchV1 只追加独立 schema3 声明，未知提交不重试。
func appendTaskParallelBatchV1(ctx context.Context, store *workflowsqlite.Store, id workflow.ID, hash string, head workflowsqlite.TaskParallelHeadV2, body, planBody []byte, kind workflow.EventType, payload any) error {
	raw, err := workflow.EncodeTaskParallelPayloadV2(payload)
	if err != nil {
		return err
	}
	r, err := store.AppendTaskParallelBatchV1(ctx, head, workflow.EventDraft{WorkflowID: id, WorkspaceHash: hash, Type: kind, OccurredAt: time.Now().UTC(), Payload: raw}, domain.NewID("wfe"), body, planBody)
	if err != nil {
		return err
	}
	if !r.Confirmed {
		return workflowsqlite.ErrTaskParallelCommitUnconfirmedV2
	}
	return nil
}

// appendTaskParallelExecutionV1 共享实际 Run 绑定/收束事实，严格映射本次实际世代；领取/人门保持专属摘要。
func appendTaskParallelExecutionV1(ctx context.Context, store *workflowsqlite.Store, s *taskParallelExecutionStateV1, body, planBody []byte, kind workflow.EventType, payload any) error {
	if !s.valid() {
		return ErrStateCorrupt
	}
	h := taskParallelExecutionHeadV1(s)
	if s.batch == nil {
		if len(planBody) != 0 {
			return ErrStateCorrupt
		}
		return appendTaskParallelV2(ctx, store, s.WorkflowID, s.WorkspaceHash, h, body, kind, payload)
	}
	switch kind {
	case workflow.TaskParallelRunBoundV2:
		kind = workflow.TaskParallelBatchRunBoundV1
	case workflow.TaskParallelAttemptObservedV2:
		kind = workflow.TaskParallelBatchAttemptObservedV1
	case workflow.TaskParallelFinishedV2:
		kind = workflow.TaskParallelBatchFinishedV1
	default:
		return ErrTaskConflict
	}
	return appendTaskParallelBatchV1(ctx, store, s.WorkflowID, s.WorkspaceHash, h, body, planBody, kind, payload)
}

// taskParallelBatchPlanBodyV1 冷读真实 prepared/attached 绑定中的原批计划字节，不接受自报正文。
func taskParallelBatchPlanBodyV1(stateDir, hash string, current task.Task) (GoalParallelBatchPlanV1, []byte, error) {
	p, err := readGoalParallelBatchPreparedPlanV1(stateDir, hash, current)
	if err != nil {
		return p, nil, err
	}
	b := current.WorkflowBinding
	if b == nil || b.GoalParallelBatch == nil || b.PlanMode != workflow.TaskParallelBatchModeV1 {
		return p, nil, ErrStateCorrupt
	}
	ref := b.GoalParallelBatch.BatchPlanRef
	raw, err := (&artifact.Store{Root: manifestArtifactRoot(stateDir, hash)}).OpenBounded(ref, TaskPlannerCandidateMaxBytes)
	if err != nil || workflow.ValidateTaskParallelBatchPlanArtifactV1(ref, b.GoalParallelBatch.BatchPlanDomainDigest, raw) != nil {
		return p, nil, errors.Join(ErrStateCorrupt, err)
	}
	return p, raw, nil
}

// createTaskParallelBatchInstanceV1 仅供 M3 的原挂接排他锁内调用；实际 Host 与两配置已独立冷审。
func createTaskParallelBatchInstanceV1(ctx context.Context, scope TaskScope, current task.Task, definition WorkflowDefinition, ref WorkflowDefinitionRef, gate *RuntimeHostParallelBatchV1ClaimGate) error {
	scope, hash, err := taskParallelExecutionScopeV2(scope)
	if err != nil {
		return err
	}
	b := current.WorkflowBinding
	if b == nil || b.GoalParallelBatch == nil || b.PlanMode != workflow.TaskParallelBatchModeV1 || b.Attached || current.State != task.Active || current.WorkspaceHash != hash ||
		current.Revision != b.AuthorizedRevision+1 || b.PreparedGoalSequenceDigest == "" || b.GoalSequenceDigest != "" || b.ConfigFingerprint != scope.Config.Fingerprint() || ref != taskWorkflowDefinitionRef(*b) || gate == nil {
		return ErrTaskConflict
	}
	if err := validateTaskWorkflowBinding(current); err != nil {
		return err
	}
	if err := validateTaskWorkflowDefinition(current, &definition); err != nil {
		return err
	}
	p, planBody, err := taskParallelBatchPlanBodyV1(scope.StateDir, hash, current)
	if err != nil {
		return err
	}
	sel := gate.selection
	q := b.GoalParallelBatch
	if gate.scope.Workspace != scope.Workspace || gate.scope.StateDir != scope.StateDir ||
		sel.Version != 1 || sel.PlanMode != workflow.TaskParallelBatchModeV1 || sel.Ordinal != 1 || sel.AcceptedPrefix != 0 || sel.Total != 2 || sel.PredecessorSourceRef != nil ||
		sel.Task.Task != current.ID || sel.Task.Revision != current.Revision || sel.Task.Workflow != b.WorkflowID || sel.Task.DefinitionRevision != b.DefinitionRevision ||
		sel.GoalTaskID != p.GoalTaskID || sel.GoalRevision != p.GoalRevision || sel.BatchDigest != q.BatchPlanDomainDigest || sel.BatchPlanRef != q.BatchPlanRef || sel.TargetPinDigest != q.TargetPinDigest ||
		sel.ConfigFingerprints != ([2]string{p.Items[0].ConfigFingerprint, p.Items[1].ConfigFingerprint}) {
		return ErrTaskConflict
	}
	if err := checkGoalParallelBatchTargetAbsentV1(scope, p.Items[0].Target); err != nil {
		return err
	}
	if err := checkGoalParallelBatchTargetAbsentV1(scope, p.Items[1].Target); err != nil {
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
		if configs[id].Provider.Admission != config.ProviderAdmissionRequired {
			return ErrTaskConflict
		}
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
	id := workflow.ID(b.WorkflowID)
	if _, err := store.ReadTaskParallelBatchV1(ctx, id, body, planBody); !errors.Is(err, sql.ErrNoRows) {
		return errors.Join(ErrTaskConflict, err)
	}
	target := workflow.TaskParallelBatchTargetPinV1(p.Items[0].Target)
	payload := workflow.TaskParallelBatchCreatedPayloadV1{
		TaskParallelCreatedPayloadV2: workflow.TaskParallelCreatedPayloadV2{PlanMode: b.PlanMode, TaskID: string(current.ID), AuthorizedRevision: b.AuthorizedRevision, PreparedRevision: current.Revision,
			ReviewedPlanDigest: b.ReviewedPlanDigest, GoalID: string(p.GoalTaskID), GoalRevision: p.GoalRevision, GoalSequenceDigest: q.BatchPlanDomainDigest, HostLaunch: gate.LaunchRecord(), Definition: ref,
			AcceptanceDigest: current.Definition.AcceptanceDigest, BaseConfigFingerprint: b.ConfigFingerprint, EffectiveConfigs: fingerprints, AuthorizationSource: workflow.TaskWorkflowAuthorization},
		Batch: workflow.TaskParallelBatchExecutionBindingV1{Version: 1, BatchPlanRef: q.BatchPlanRef, BatchPlanDomainDigest: q.BatchPlanDomainDigest, Ordinal: 1, Target: target, TargetPinDigest: q.TargetPinDigest,
			RowCap: p.Items[0].MaxModelRequests, TotalCap: p.MaxModelRequests, RootPrompts: workflow.TaskParallelBatchRootPromptsV1{ResearchA: taskParallelEvidenceDigestV2([]byte(definition.Nodes[0].Prompt)), ResearchB: taskParallelEvidenceDigestV2([]byte(definition.Nodes[1].Prompt))}},
	}
	payload.ExecutionDigest, err = workflow.TaskParallelBatchExecutionDigestV1(id, hash, payload)
	if err != nil {
		return err
	}
	if err := appendTaskParallelBatchV1(ctx, store, id, hash, workflowsqlite.TaskParallelHeadV2{Hash: workflow.GenesisHash}, body, planBody, workflow.TaskParallelBatchCreatedV1, payload); err != nil {
		return err
	}
	return gate.check(ctx)
}

// taskParallelBatchOwnedReadV1 核对实际已挂接 Task、原冻结定义及真实批首项完整原链。
func taskParallelBatchOwnedReadV1(ctx context.Context, stateDir, hash string, current task.Task) (WorkflowDefinition, []byte, []byte, workflowsqlite.TaskParallelBatchReadV1, error) {
	empty := workflowsqlite.TaskParallelBatchReadV1{}
	b := current.WorkflowBinding
	if b == nil || b.GoalParallelBatch == nil || b.PlanMode != workflow.TaskParallelBatchModeV1 || !b.Attached || current.WorkspaceHash != hash {
		return WorkflowDefinition{}, nil, nil, empty, ErrTaskConflict
	}
	if err := validateTaskWorkflowBinding(current); err != nil {
		return WorkflowDefinition{}, nil, nil, empty, err
	}
	p, planBody, err := taskParallelBatchPlanBodyV1(stateDir, hash, current)
	if err != nil {
		return WorkflowDefinition{}, nil, nil, empty, err
	}
	ref := taskWorkflowDefinitionRef(*b)
	def, body, err := taskParallelDefinitionBodyV2(stateDir, hash, ref)
	if err != nil {
		return def, nil, nil, empty, err
	}
	if err := validateTaskWorkflowDefinition(current, &def); err != nil {
		return def, nil, nil, empty, err
	}
	store, err := openWorkflowStoreReadOnly(stateDir, hash)
	if err != nil {
		return def, nil, nil, empty, err
	}
	defer store.Close()
	r, err := store.ReadTaskParallelBatchV1(ctx, workflow.ID(b.WorkflowID), body, planBody)
	if err != nil {
		return def, nil, nil, r, err
	}
	s, c := r.Snapshot, r.Snapshot.Created
	q := b.GoalParallelBatch
	if s.WorkspaceHash != hash || s.WorkflowID != workflow.ID(b.WorkflowID) || c.TaskID != string(current.ID) || c.AuthorizedRevision != b.AuthorizedRevision ||
		c.PreparedRevision != b.AuthorizedRevision+1 || c.GoalID != string(p.GoalTaskID) || c.GoalRevision != p.GoalRevision || c.GoalSequenceDigest != b.PreparedGoalSequenceDigest ||
		c.GoalSequenceDigest != b.GoalSequenceDigest || c.ReviewedPlanDigest != b.ReviewedPlanDigest || c.Definition != ref || c.BaseConfigFingerprint != b.ConfigFingerprint ||
		c.AcceptanceDigest != current.Definition.AcceptanceDigest || c.AuthorizationSource != workflow.TaskWorkflowAuthorization || c.Batch.BatchPlanRef != q.BatchPlanRef ||
		c.Batch.BatchPlanDomainDigest != q.BatchPlanDomainDigest || c.Batch.Ordinal != 1 || c.Batch.TargetPinDigest != q.TargetPinDigest || c.Batch.Target != workflow.TaskParallelBatchTargetPinV1(p.Items[0].Target) ||
		c.Batch.RowCap != b.MaxModelRequests || c.Batch.TotalCap != p.MaxModelRequests || c.Batch.PredecessorSourceRef != nil {
		return def, nil, nil, r, ErrStateCorrupt
	}
	return def, body, planBody, r, nil
}

// projectTaskParallelBatchWorkflowV1 只有实际新世代重放与真实 Journal 冷证据才返回批专属状态。
func projectTaskParallelBatchWorkflowV1(ctx context.Context, stateDir, hash string, current task.Task) (*WorkflowStatusView, error) {
	def, _, _, read, err := taskParallelBatchOwnedReadV1(ctx, stateDir, hash, current)
	if err != nil {
		return nil, err
	}
	return projectTaskParallelExecutionV1(ctx, stateDir, hash, current, def, read.Events, taskParallelExecutionStateFromBatchV1(read.Snapshot))
}

// read 仅选择本波已经核验的真实 ledger 世代。
func (w *taskParallelWaveV2) read(ctx context.Context) (taskParallelExecutionReadV1, error) {
	if w.second != nil || workflow.IsTaskParallelBatchSecondWorkflowIDV2(w.id) {
		if w.second != nil && w.second.tailStep != "" {
			return w.readSecondTailWaveV2(ctx)
		}
		return w.readSecondRootWaveV2(ctx)
	}
	return readTaskParallelExecutionLedgerV1(ctx, w.store, w.id, w.body, w.planBody)
}

// append 绑定与收束共享原 CAS，不重新构造批次或单任务身份。
func (w *taskParallelWaveV2) append(ctx context.Context, s *taskParallelExecutionStateV1, kind workflow.EventType, payload any) error {
	if w.second != nil || workflow.IsTaskParallelBatchSecondWorkflowIDV2(w.id) {
		return w.appendSecondRootWaveV2(ctx, s, kind, payload)
	}
	return appendTaskParallelExecutionV1(ctx, w.store, s, w.body, w.planBody, kind, payload)
}

// patchAllowed 第一项必须匹配预审内容；原 V2 操作形状不改变。
func (w *taskParallelWaveV2) patchAllowed(raw []byte) bool {
	if w.second != nil || workflow.IsTaskParallelBatchSecondWorkflowIDV2(w.id) {
		return w.second != nil && w.second.tailStep == "worker" && workflow.IsTaskParallelBatchSecondWorkflowIDV2(w.id) && taskParallelBatchSecondPatchV2(raw, w.second.created.Batch.Target)
	}
	if len(w.planBody) == 0 {
		return w.target == nil && taskParallelFixturePatchV2(raw)
	}
	return w.target != nil && taskParallelBatchPatchV1(raw, *w.target)
}

// programAllowed 第一项必须匹配预审原命令参数，不扩大原 V2 范围。
func (w *taskParallelWaveV2) programAllowed(raw []byte) bool {
	if w.second != nil || workflow.IsTaskParallelBatchSecondWorkflowIDV2(w.id) {
		return w.second != nil && w.second.tailStep == "program" && workflow.IsTaskParallelBatchSecondWorkflowIDV2(w.id) && taskParallelBatchSecondProgramV2(raw, w.second.created.Batch.Target)
	}
	if len(w.planBody) == 0 {
		return w.target == nil && taskParallelFixtureProgramV2(raw)
	}
	return w.target != nil && taskParallelBatchProgramV1(raw, *w.target)
}

// requireTaskParallelBatchNoActiveV1 拒绝工作区内任何已有不完整 Run；仅首波可尚无 Journal。
func requireTaskParallelBatchNoActiveV1(ctx context.Context, scope TaskScope, hash string, allowMissing bool) error {
	j, err := openReadOnlyJournalContext(ctx, scope.StateDir, hash)
	if allowMissing && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	active, loadErr := j.NonTerminalRuns(ctx, hash)
	if err := errors.Join(loadErr, j.Close()); err != nil {
		return err
	}
	if len(active) != 0 {
		return ErrActiveRun
	}
	return nil
}

// taskParallelBatchObservationV1 取得现有原工作区观察，不使用调用者宣称的版本。
func taskParallelBatchObservationV1(scope TaskScope) (string, error) {
	ws, _, err := workspaceFor(scope.Workspace, scope.Config)
	if err != nil {
		return "", err
	}
	return ws.ObservationView(scope.Config.Verification.VolatilePaths).Observation()
}

// checkTaskParallelBatchClaimTargetsV1 在每次实际领取门内确认 B 仍缺失，A 仅在首/Writer 前缺失。
// 继后只读核对 A 的确切预审内容与本次实际工作区观察。
func checkTaskParallelBatchClaimTargetsV1(scope TaskScope, plan GoalParallelBatchPlanV1, step, observation string) error {
	if len(plan.Items) != 2 {
		return ErrTaskConflict
	}
	if err := checkGoalParallelBatchTargetAbsentV1(scope, plan.Items[1].Target); err != nil {
		return err
	}
	switch step {
	case "research-a", "worker":
		if err := checkGoalParallelBatchTargetAbsentV1(scope, plan.Items[0].Target); err != nil {
			return err
		}
	case "program", "review":
		if err := requireTaskParallelBatchMarkerV1(scope, workflow.TaskParallelBatchTargetPinV1(plan.Items[0].Target)); err != nil {
			return err
		}
	default:
		return ErrTaskConflict
	}
	now, err := taskParallelBatchObservationV1(scope)
	if err != nil || now != observation {
		return errors.Join(ErrVerifierTarget, err)
	}
	return nil
}

// taskParallelBatchWaveV1 只从 actual schema3 已核原链及原租约构造现有私有 Run 适配器。
func taskParallelBatchWaveV1(scope TaskScope, hash string, store *workflowsqlite.Store, body, planBody []byte, s *taskParallelExecutionStateV1, gate *RuntimeHostParallelBatchV1ClaimGate, lease *lock.Lock) (*taskParallelWaveV2, error) {
	if !s.valid() || s.batch == nil || gate == nil || lease == nil || len(planBody) == 0 || s.WorkspaceHash != hash || !taskParallelBatchFirstTargetV1(s.batch.Created.Batch.Target) {
		return nil, ErrTaskConflict
	}
	target := s.batch.Created.Batch.Target
	return &taskParallelWaveV2{scope: scope, hash: hash, id: s.WorkflowID, body: body, planBody: planBody, target: &target, store: store, gate: gate, lease: lease, active: true, members: map[domain.RunID]*taskParallelRunV2{}, bootsReady: make(chan struct{}), boundReady: make(chan struct{})}, nil
}

// checkTaskParallelBatchAttachedExecutionV1 复核原已挂接任务、完整两配置、专属 Host 选择与真实冻结链。
// 只用 actual A 的配置装配；B 始终为只读审阅身份。
func (service Service) checkTaskParallelBatchAttachedExecutionV1(ctx context.Context, input GoalParallelBatchScopeV1, current task.Task, handoff []byte, batchDigest string, gate *RuntimeHostParallelBatchV1ClaimGate) (TaskScope, string, GoalParallelBatchPlanV1, WorkflowDefinition, []byte, []byte, workflowsqlite.TaskParallelBatchReadV1, error) {
	scope, hash, plan, err := service.checkGoalParallelBatchAttachedV1(ctx, input, current, handoff, batchDigest)
	var empty workflowsqlite.TaskParallelBatchReadV1
	if err != nil {
		return scope, hash, plan, WorkflowDefinition{}, nil, nil, empty, err
	}
	if gate == nil {
		return scope, hash, plan, WorkflowDefinition{}, nil, nil, empty, ErrTaskConflict
	}
	if err := gate.checkBatchBinding(ctx, input, current, plan, true); err != nil {
		return scope, hash, plan, WorkflowDefinition{}, nil, nil, empty, err
	}
	def, body, planBody, r, err := taskParallelBatchOwnedReadV1(ctx, scope.StateDir, hash, current)
	if err != nil {
		return scope, hash, plan, def, nil, nil, r, err
	}
	if r.Snapshot.Created.HostLaunch != gate.LaunchRecord() || r.Snapshot.Created.Batch.BatchPlanDomainDigest != batchDigest ||
		r.Snapshot.Created.Batch.BatchPlanRef != gate.selection.BatchPlanRef || r.Snapshot.Created.Batch.TargetPinDigest != gate.selection.TargetPinDigest {
		return scope, hash, plan, def, nil, nil, r, ErrTaskConflict
	}
	return scope, hash, plan, def, body, planBody, r, nil
}

// driveTaskParallelBatchFirstThroughReviewV1 只在同一专属真实 Host/Task/工作区租约内推进第一项至独立人门。
// 不自动执行人门，不完成 Task，不准备/启动第二项、不通用恢复或续代。
func (service Service) driveTaskParallelBatchFirstThroughReviewV1(ctx context.Context, input GoalParallelBatchScopeV1, view TaskView, gate *RuntimeHostParallelBatchV1ClaimGate, handoff []byte, batchDigest string, onEvent EventSink, approve TaskParallelToolApproverV2) (TaskView, error) {
	scope, hash, err := taskParallelExecutionScopeV2(TaskScope{Workspace: input.Workspace, StateDir: input.StateDir, Config: input.Configs[0]})
	if err != nil || approve == nil || gate == nil || view.WorkflowBinding == nil || view.WorkflowBinding.PlanMode != workflow.TaskParallelBatchModeV1 {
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
	if current.Revision != view.Revision || current.State != task.Active || !reflect.DeepEqual(current.WorkflowBinding, view.WorkflowBinding) {
		return view, ErrTaskConflict
	}
	actualScope, actualHash, plan, def, body, planBody, read, err := service.checkTaskParallelBatchAttachedExecutionV1(ctx, input, current.Task, handoff, batchDigest, gate)
	if err != nil {
		return view, err
	}
	if actualScope.Workspace != scope.Workspace || actualScope.StateDir != scope.StateDir || actualHash != hash || actualScope.Config.Fingerprint() != scope.Config.Fingerprint() {
		return view, ErrTaskConflict
	}
	s := read.Snapshot
	if s.HeadSeq != 1 || !slices.Equal(s.ReadyNodes, []string{"research-a", "research-b"}) || s.Finished {
		return view, ErrTaskConflict
	}
	if err := checkTaskParallelTailFixtureV2(scope); err != nil {
		return view, err
	}
	configs, effective, err := taskParallelConfigsV2(scope.Config, def)
	if err != nil || effective != s.Created.EffectiveConfigs {
		return view, errors.Join(ErrConfigDrift, err)
	}
	for _, k := range []string{"research-a", "research-b", "worker", "review"} {
		if configs[k].Provider.Admission != config.ProviderAdmissionRequired {
			return view, ErrTaskConflict
		}
		if err := enforceAdmissionGate(scope.StateDir, hash, configs[k]); err != nil {
			return view, err
		}
	}
	if err := requireTaskParallelBatchNoActiveV1(ctx, scope, hash, true); err != nil {
		return view, err
	}
	observation, err := taskParallelBatchObservationV1(scope)
	if err != nil {
		return view, err
	}
	wave := workflow.TaskParallelBatchWavePayloadV1{ExecutionDigest: s.Created.ExecutionDigest, TaskParallelWavePayloadV2: workflow.TaskParallelWavePayloadV2{AttachedRevision: current.Revision, WorkspaceObservation: observation, Claims: []workflow.TaskParallelClaimV2{}}}
	for _, k := range s.ReadyNodes {
		deps, err := s.Dependencies(k)
		if err != nil {
			return view, err
		}
		allowance := def.ParallelBudgets.ResearchA
		if k == "research-b" {
			allowance = def.ParallelBudgets.ResearchB
		}
		wave.Claims = append(wave.Claims, workflow.TaskParallelClaimV2{StepID: k, Attempt: 1, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), SessionID: domain.NewID("session"), ConfigFingerprint: configs[k].Fingerprint(), Allowance: allowance, Dependencies: deps})
	}
	wave.ClaimDigest, err = s.WaveDigestV1(wave)
	if err != nil {
		return view, err
	}
	store, err := openWorkflowStoreExisting(scope.StateDir, hash)
	if err != nil {
		return view, err
	}
	defer store.Close()
	if err := gate.WithHostClaimGate(ctx, func() error {
		if err := checkTaskParallelBatchClaimTargetsV1(scope, plan, "research-a", observation); err != nil {
			return err
		}
		return appendTaskParallelBatchV1(ctx, store, id, hash, workflowsqlite.TaskParallelHeadV2{Sequence: s.HeadSeq, Hash: s.HeadHash}, body, planBody, workflow.TaskParallelBatchWaveClaimedV1, wave)
	}); err != nil {
		return view, err
	}
	claimed, err := readTaskParallelExecutionLedgerV1(ctx, store, id, body, planBody)
	if err != nil {
		return view, err
	}
	w, err := taskParallelBatchWaveV1(scope, hash, store, body, planBody, claimed.Snapshot, gate, lease)
	if err != nil {
		return view, err
	}
	sink, runErr, setupErr := service.runTaskParallelClaimedRootsV1(ctx, w, claimed.Snapshot, wave.TaskParallelWavePayloadV2, def, configs, onEvent)
	if setupErr != nil {
		return view, setupErr
	}
	if runErr == nil && ctx.Err() == nil {
		runErr = service.driveTaskParallelBatchTailV1(ctx, input, scope, current, def, body, planBody, store, lease, gate, handoff, batchDigest, configs, sink, approve)
	}
	observe, stop := context.WithTimeout(context.WithoutCancel(ctx), workflowCommitTimeout)
	defer stop()
	if readback, readErr := readTaskParallelExecutionLedgerV1(observe, store, id, body, planBody); readErr == nil {
		st := readback.Snapshot
		a, b := st.Nodes[0], st.Nodes[1]
		settled := func(n workflow.TaskParallelNodeV2) bool {
			return n.State == workflow.TaskParallelSucceededV2 || n.State == workflow.TaskParallelFailedV2 || n.State == workflow.TaskParallelCancelledV2
		}
		if !st.Finished && settled(a) && settled(b) {
			state := ""
			if a.State == workflow.TaskParallelFailedV2 || b.State == workflow.TaskParallelFailedV2 {
				state = workflow.RunStateFailed
			} else if a.State == workflow.TaskParallelCancelledV2 || b.State == workflow.TaskParallelCancelledV2 {
				state = workflow.RunStateCancelled
			}
			if state != "" {
				runErr = errors.Join(runErr, appendTaskParallelExecutionV1(observe, store, st, body, planBody, workflow.TaskParallelFinishedV2, workflow.TaskParallelFinishedPayloadV2{State: state, Reason: "已观察第一项两研究根实际终态，停止后续节点"}))
			}
		}
	} else {
		runErr = errors.Join(runErr, readErr)
	}
	latest, err := service.GetTask(observe, scope, current.ID)
	if err != nil {
		return view, errors.Join(runErr, err)
	}
	if runErr == nil && (latest.Workflow == nil || latest.Workflow.PlanMode != workflow.TaskParallelBatchModeV1 || latest.Workflow.ParallelBatchV1 == nil || latest.Workflow.Phase != "waiting_human" || latest.Workflow.Finished || latest.Workflow.Verification == nil) {
		return latest, ErrStateCorrupt
	}
	return latest, runErr
}

// driveTaskParallelBatchTailV1 每个独立尾阶段重复核原批/Goal/Task/Host、前序真实证据及冻结目标，
// 仅已领取的实际成员借原租约装配；无重派或自动人门。
func (service Service) driveTaskParallelBatchTailV1(ctx context.Context, input GoalParallelBatchScopeV1, scope TaskScope, current TaskView, def WorkflowDefinition, body, planBody []byte, store *workflowsqlite.Store, lease *lock.Lock, gate *RuntimeHostParallelBatchV1ClaimGate, handoff []byte, batchDigest string, configs map[string]config.Config, onEvent EventSink, approve TaskParallelToolApproverV2) error {
	if lease == nil || gate == nil || approve == nil {
		return ErrTaskConflict
	}
	id, hash := workflow.ID(current.WorkflowBinding.WorkflowID), current.WorkspaceHash
	for _, step := range []string{"worker", "program", "review"} {
		latest, err := service.GetTask(ctx, scope, current.ID)
		if err != nil || latest.Revision != current.Revision || latest.State != task.Active || !reflect.DeepEqual(latest.WorkflowBinding, current.WorkflowBinding) {
			return errors.Join(ErrTaskConflict, err)
		}
		actualScope, actualHash, plan, actualDef, actualBody, actualPlanBody, read, err := service.checkTaskParallelBatchAttachedExecutionV1(ctx, input, latest.Task, handoff, batchDigest, gate)
		if err != nil {
			return err
		}
		if actualScope.Workspace != scope.Workspace || actualScope.StateDir != scope.StateDir || actualHash != hash || actualScope.Config.Fingerprint() != scope.Config.Fingerprint() ||
			!reflect.DeepEqual(def, actualDef) || !bytes.Equal(body, actualBody) || !bytes.Equal(planBody, actualPlanBody) {
			return ErrStateCorrupt
		}
		s := read.Snapshot
		if s.Finished || !slices.Equal(s.ReadyNodes, []string{step}) {
			return ErrTaskConflict
		}
		st := taskParallelExecutionStateFromBatchV1(s)
		if err := requireTaskParallelBatchNoActiveV1(ctx, scope, hash, false); err != nil {
			return err
		}
		observation, err := taskParallelBatchObservationV1(scope)
		if err != nil {
			return err
		}
		var prompt string
		var allowance uint64
		switch step {
		case "worker":
			allowance = def.ParallelBudgets.Worker
			if observation != s.RootObservation {
				return ErrVerifierTarget
			}
			prompt, err = taskParallelExecutionJoinPromptV1(ctx, scope.StateDir, st)
		case "program":
			if observation != s.Nodes[2].WorkspaceObservation {
				return ErrVerifierTarget
			}
			prompt = "工作流独立验证：program"
		case "review":
			allowance = def.ParallelBudgets.Review
			if observation != s.Nodes[2].WorkspaceObservation {
				return ErrVerifierTarget
			}
			prompt, err = taskParallelExecutionReviewPromptV1(ctx, scope.StateDir, st)
		}
		if err != nil || prompt == "" {
			return errors.Join(ErrStateCorrupt, err)
		}
		cfg := configs[step]
		if err := enforceAdmissionGate(scope.StateDir, hash, cfg); err != nil {
			return err
		}
		deps, err := s.Dependencies(step)
		if err != nil {
			return err
		}
		session := domain.NewID("session")
		if step == "review" {
			session = ""
		}
		claim := workflow.TaskParallelClaimV2{StepID: step, Attempt: 1, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), SessionID: session, ConfigFingerprint: cfg.Fingerprint(), Allowance: allowance, Dependencies: deps}
		wave := workflow.TaskParallelBatchWavePayloadV1{ExecutionDigest: s.Created.ExecutionDigest, TaskParallelWavePayloadV2: workflow.TaskParallelWavePayloadV2{AttachedRevision: current.Revision, WorkspaceObservation: observation, Claims: []workflow.TaskParallelClaimV2{claim}}}
		wave.ClaimDigest, err = s.WaveDigestV1(wave)
		if err != nil {
			return err
		}
		if err := gate.WithHostClaimGate(ctx, func() error {
			if err := checkTaskParallelBatchClaimTargetsV1(scope, plan, step, observation); err != nil {
				return err
			}
			return appendTaskParallelBatchV1(ctx, store, id, hash, taskParallelExecutionHeadV1(st), body, planBody, workflow.TaskParallelBatchWaveClaimedV1, wave)
		}); err != nil {
			return err
		}
		claimed, err := readTaskParallelExecutionLedgerV1(ctx, store, id, body, planBody)
		if err != nil {
			return err
		}
		w, err := taskParallelBatchWaveV1(scope, hash, store, body, planBody, claimed.Snapshot, gate, lease)
		if err != nil {
			return err
		}
		state, runErr, settleErr, observe, stop, setupErr := service.runTaskParallelClaimedMemberV1(ctx, w, claimed.Snapshot, claim, prompt, cfg, onEvent, approve)
		if setupErr != nil {
			return setupErr
		}
		if settleErr == nil && state != workflow.StepSucceeded {
			fresh, err := readTaskParallelExecutionLedgerV1(observe, store, id, body, planBody)
			if err != nil {
				settleErr = err
			} else {
				terminal := workflow.RunStateFailed
				if state == workflow.StepCancelled {
					terminal = workflow.RunStateCancelled
				}
				settleErr = appendTaskParallelExecutionV1(observe, store, fresh.Snapshot, body, planBody, workflow.TaskParallelFinishedV2, workflow.TaskParallelFinishedPayloadV2{State: terminal, Reason: "第一项后续角色已有真实结算失败或取消"})
			}
			runErr = errors.Join(runErr, ErrTaskTransition)
		}
		stop()
		if runErr != nil || settleErr != nil {
			return errors.Join(runErr, settleErr)
		}
	}
	final, err := store.ReadTaskParallelBatchV1(ctx, id, body, planBody)
	if err != nil || !final.Snapshot.HumanReview || final.Snapshot.Finished {
		return errors.Join(ErrStateCorrupt, err)
	}
	_, err = taskParallelBatchVerifiedReportV1(ctx, scope.StateDir, final.Snapshot)
	return err
}

// DecideTaskParallelBatchGateV1 使用明确提交的原完整只读选择与显式决定；其前后都不能自动完成 Task。
// 只能第一项；原工作区和实例租约内重新派生真实 Gate choice，原审批或其它批次不可复用。
func (service Service) DecideTaskParallelBatchGateV1(ctx context.Context, input GoalParallelBatchScopeV1, id TaskID, revision uint64, handoff []byte, decision TaskParallelBatchGateDecisionV1) (TaskView, error) {
	scope, hash, err := taskParallelExecutionScopeV2(TaskScope{Workspace: input.Workspace, StateDir: input.StateDir, Config: input.Configs[0]})
	anchor := decision.Review.Anchor
	if err != nil || revision == 0 || !decision.Review.ReviewOnly || anchor.TaskID != id || anchor.TaskRevision != revision ||
		anchor.PlanMode != workflow.TaskParallelBatchModeV1 || !workflow.IsTaskParallelBatchWorkflowIDV1(anchor.WorkflowID) || anchor.Ordinal != 1 ||
		(decision.Decision != workflow.GateApproved && decision.Decision != workflow.GateRejected) {
		return TaskView{}, errors.Join(ErrTaskConflict, err)
	}
	instance, err := lockWorkflowInstance(scope.StateDir, hash, anchor.WorkflowID)
	if err != nil {
		return TaskView{}, err
	}
	defer instance.Release()
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return TaskView{}, err
	}
	defer lease.Release()
	current, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return TaskView{}, err
	}
	if current.Revision != revision || current.State != task.Active || current.WorkflowBinding == nil || current.WorkflowBinding.WorkflowID != string(anchor.WorkflowID) {
		return current, ErrTaskConflict
	}
	actual, err := service.deriveGoalParallelBatchGateReviewV1(ctx, input, current, handoff, anchor.BatchPlanDomainDigest)
	if err != nil || !reflect.DeepEqual(actual, decision.Review) {
		return current, errors.Join(ErrTaskConflict, err)
	}
	_, body, planBody, read, err := taskParallelBatchOwnedReadV1(ctx, scope.StateDir, hash, current.Task)
	if err != nil {
		return current, err
	}
	s := read.Snapshot
	if !s.HumanReview || s.Finished || s.HeadSeq != anchor.Sequence || s.HeadHash != anchor.HeadHash || s.Created.ExecutionDigest != anchor.ExecutionDigest ||
		s.Created.Batch.BatchPlanRef != anchor.BatchPlanRef || s.Created.Batch.BatchPlanDomainDigest != anchor.BatchPlanDomainDigest || s.Created.Batch.TargetPinDigest != anchor.TargetPinDigest {
		return current, ErrTaskConflict
	}
	report, err := taskParallelBatchVerifiedReportV1(ctx, scope.StateDir, s)
	if err != nil {
		return current, err
	}
	reportDigest, err := workflowVerificationDigest(report)
	if err != nil || reportDigest != anchor.VerificationDigest {
		return current, errors.Join(ErrTaskConflict, err)
	}
	researchDigest, err := taskParallelBatchResearchDigestV1(report)
	if err != nil || researchDigest != anchor.ResearchProvenanceDigest {
		return current, errors.Join(ErrTaskConflict, err)
	}
	if anchor.WorkspaceObservation != s.Nodes[2].WorkspaceObservation {
		return current, ErrVerifierTarget
	}
	if err := requireTaskParallelBatchMarkerV1(scope, s.Created.Batch.Target); err != nil {
		return current, err
	}
	if err := requireCurrentWorkflowVerification(scope.Workspace, scope.Config, report); err != nil {
		return current, err
	}
	deps, err := s.Dependencies("accept")
	if err != nil {
		return current, err
	}
	payload := workflow.TaskParallelBatchGatePayloadV1{ExecutionDigest: s.Created.ExecutionDigest, TaskParallelGatePayloadV2: workflow.TaskParallelGatePayloadV2{StepID: "accept", Attempt: 1, Decision: decision.Decision, Reason: decision.Reason, Dependencies: deps, WorkspaceObservation: anchor.WorkspaceObservation, VerificationDigest: reportDigest, ResearchProvenanceDigest: researchDigest}}
	payload.ReviewDigest, err = s.GateDigestV1(payload)
	if err != nil {
		return current, err
	}
	store, err := openWorkflowStoreExisting(scope.StateDir, hash)
	if err != nil {
		return current, err
	}
	defer store.Close()
	if err := appendTaskParallelBatchV1(ctx, store, s.WorkflowID, hash, workflowsqlite.TaskParallelHeadV2{Sequence: s.HeadSeq, Hash: s.HeadHash}, body, planBody, workflow.TaskParallelBatchGateDecidedV1, payload); err != nil {
		return current, err
	}
	after, err := store.ReadTaskParallelBatchV1(ctx, s.WorkflowID, body, planBody)
	if err != nil {
		return current, err
	}
	state := workflow.RunStateCompleted
	if decision.Decision == workflow.GateRejected {
		state = workflow.RunStateFailed
	}
	if err := appendTaskParallelBatchV1(ctx, store, s.WorkflowID, hash, workflowsqlite.TaskParallelHeadV2{Sequence: after.Snapshot.HeadSeq, Hash: after.Snapshot.HeadHash}, body, planBody, workflow.TaskParallelBatchFinishedV1, workflow.TaskParallelFinishedPayloadV2{State: state, Reason: "明确原批第一项人工审阅决定已持久化"}); err != nil {
		return current, err
	}
	return service.GetTask(ctx, scope, id)
}
