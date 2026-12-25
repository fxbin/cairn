// [INPUT]: 原批第二项实际准备/挂接 Task、原定义/批计划/来源/材料四制品、本批历史 A 证据及专属实际 Host 门。
// [OUTPUT]: 第二项原始 Created CAS、真实挂接首头及以后逐 Run 冷证据。
// [POS]: 不领取、不派发、不启动 Run、不批准或恢复；后续任何节点历史必须另行核验真实 Journal，不能借旧模式投影。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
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
	tasksqlite "github.com/fxbin/cairn/internal/capabilities/task/sqlite"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/domain"
)

// taskParallelBatchSecondRawArtifactsV2 只传递已由专属来源读取入口取得的原四制品。
func taskParallelBatchSecondRawArtifactsV2(frozen goalParallelBatchSecondPreparedArtifactsV2) taskParallelBatchSecondArtifactsV2 {
	return taskParallelBatchSecondArtifactsV2{
		DefinitionJSON: frozen.definitionRaw, BatchPlanJSON: frozen.planRaw,
		SourceReceiptJSON: frozen.receiptRaw, MaterialJSON: frozen.materialRaw,
	}
}

// requireTaskParallelBatchSecondCurrentV2 直接冷读原任务及普通分配，不递归调用任何工作流状态投影。
func requireTaskParallelBatchSecondCurrentV2(ctx context.Context, stateDir, hash string, current task.Task) error {
	if current.WorkspaceHash != hash || current.ValidateSchema() != nil || current.WorkflowBinding == nil ||
		current.WorkflowBinding.PlanMode != task.GoalParallelBatchSecondBindingModeV2 ||
		!workflow.IsTaskParallelBatchSecondWorkflowIDV2(workflow.ID(current.WorkflowBinding.WorkflowID)) {
		return ErrTaskConflict
	}
	store, err := tasksqlite.Open(ctx, (TaskScope{StateDir: stateDir}).databasePath(hash), true)
	if err != nil {
		return err
	}
	actual, assignments, readErr := store.Read(ctx, current.ID)
	if err := errors.Join(readErr, store.Close()); err != nil {
		return err
	}
	if !reflect.DeepEqual(actual, current) || len(assignments) != 0 {
		return ErrTaskConflict
	}
	return ctx.Err()
}

// expectedTaskParallelBatchSecondCreatedV2 从当前真实 Task 的冻结坐标和原四制品重建唯一专属声明。
// launch/configs 是实际创建或已重放的原声明坐标；这个纯比较本身不签发 Host/Run 权限。
func expectedTaskParallelBatchSecondCreatedV2(current task.Task, frozen goalParallelBatchSecondPreparedArtifactsV2, launch workflow.HostLaunchRecordV1, configs workflow.TaskParallelConfigFingerprintsV2) (workflow.TaskParallelBatchSecondCreatedPayloadV2, error) {
	var empty workflow.TaskParallelBatchSecondCreatedPayloadV2
	b := current.WorkflowBinding
	if b == nil || b.PlanMode != task.GoalParallelBatchSecondBindingModeV2 || current.ValidateSchema() != nil ||
		validateTaskWorkflowBinding(current) != nil || launch.PreparedRevision != b.AuthorizedRevision+1 ||
		!runtimeHostParallelBatchDigestV1(launch.LaunchSHA256) {
		return empty, ErrTaskConflict
	}
	identity, err := goalParallelBatchSecondIdentityPinsV2(current, *b)
	if err != nil {
		return empty, err
	}
	wid, err := workflow.TaskParallelBatchSecondWorkflowIDV2(identity)
	if err != nil || string(wid) != b.WorkflowID {
		return empty, ErrTaskConflict
	}
	artifacts := taskParallelBatchSecondRawArtifactsV2(frozen)
	def, err := taskParallelBatchSecondPreparedDefinitionV2(identity, artifacts)
	if err != nil || !reflect.DeepEqual(def, frozen.definition) || validateTaskWorkflowDefinition(current, &def) != nil {
		return empty, errors.Join(ErrStateCorrupt, err)
	}
	var plan GoalParallelBatchPlanV1
	var receipt GoalParallelBatchPredecessorSourceReceiptV1
	if decodeGoalParallelBatchJSONV1(artifacts.BatchPlanJSON, &plan) != nil || !reflect.DeepEqual(plan, frozen.plan) ||
		validateGoalParallelBatchFrozenPlanV1(plan) != nil ||
		decodeGoalParallelBatchJSONV1(artifacts.SourceReceiptJSON, &receipt) != nil || !reflect.DeepEqual(receipt, frozen.receipt) {
		return empty, ErrStateCorrupt
	}
	row := plan.Items[1]
	q := b.GoalParallelBatch
	if plan.WorkspaceHash != current.WorkspaceHash || plan.GoalTaskID != q.SecondSource.GoalTaskID || plan.GoalRevision != q.SecondSource.GoalRevision ||
		row.TaskID != current.ID || row.Plan.TaskRevision != b.AuthorizedRevision || row.Definition != identity.Definition ||
		row.Plan.Digest != b.ReviewedPlanDigest || row.ConfigFingerprint != b.ConfigFingerprint || row.TargetPinDigest != q.TargetPinDigest ||
		row.MaxModelRequests != b.MaxModelRequests || plan.MaxModelRequests != identity.TotalCap ||
		receipt.BatchPlanRef != q.BatchPlanRef || receipt.BatchPlanDomainDigest != q.BatchPlanDomainDigest {
		return empty, ErrStateCorrupt
	}
	for _, fp := range []string{configs.ResearchA, configs.ResearchB, configs.Worker, configs.Program, configs.Review} {
		if !runtimeHostParallelBatchDigestV1(fp) {
			return empty, ErrTaskConflict
		}
	}
	payload := workflow.TaskParallelBatchSecondCreatedPayloadV2{
		TaskParallelCreatedPayloadV2: workflow.TaskParallelCreatedPayloadV2{
			PlanMode: b.PlanMode, TaskID: string(current.ID), AuthorizedRevision: b.AuthorizedRevision, PreparedRevision: b.AuthorizedRevision + 1,
			ReviewedPlanDigest: b.ReviewedPlanDigest, GoalID: string(plan.GoalTaskID), GoalRevision: plan.GoalRevision,
			GoalSequenceDigest: q.BatchPlanDomainDigest, HostLaunch: launch, Definition: identity.Definition,
			AcceptanceDigest: current.Definition.AcceptanceDigest, BaseConfigFingerprint: b.ConfigFingerprint, EffectiveConfigs: configs,
			AuthorizationSource: workflow.TaskWorkflowAuthorization,
		},
		Batch: workflow.TaskParallelBatchSecondExecutionBindingV2{
			Version: 2, BatchPlanRef: q.BatchPlanRef, BatchPlanDomainDigest: q.BatchPlanDomainDigest, Ordinal: 2,
			Target: workflow.TaskParallelBatchTargetPinV1(row.Target), TargetPinDigest: q.TargetPinDigest,
			RowCap: identity.RowCap, TotalCap: identity.TotalCap, Source: identity.Source,
			RootPrompts: workflow.TaskParallelBatchRootPromptsV1{
				ResearchA: taskParallelEvidenceDigestV2([]byte(def.Nodes[0].Prompt)),
				ResearchB: taskParallelEvidenceDigestV2([]byte(def.Nodes[1].Prompt)),
			},
		},
	}
	payload.ExecutionDigest, err = workflow.TaskParallelBatchSecondExecutionDigestV2(wid, current.WorkspaceHash, payload)
	if err != nil {
		return empty, err
	}
	return payload, nil
}

// taskParallelBatchSecondHeadOneV2 仅完整真实 Created 的冷读才允许显示未领取状态。
// 此纯谓词依赖专属 Store 已完整重放的输入，不能代替实际 Task/历史来源/Host 核验。
func taskParallelBatchSecondHeadOneV2(read workflowsqlite.TaskParallelBatchSecondReadV2, def WorkflowDefinition) bool {
	s := read.Snapshot
	if s == nil || len(read.Events) != 1 || s.HeadSeq != 1 || s.HumanReview || s.Finished ||
		s.FinishState != "" || s.FinishReason != "" || s.RootObservation != "" || len(s.Nodes) != 6 || len(def.Nodes) != 6 ||
		!slices.Equal(s.ReadyNodes, []string{"research-a", "research-b"}) {
		return false
	}
	e := read.Events[0]
	if e.SchemaVersion != workflow.TaskParallelBatchSecondEventSchemaV2 || e.Type != workflow.TaskParallelBatchSecondCreatedV2 ||
		e.Seq != 1 || e.PrevHash != workflow.GenesisHash || e.EventHash != s.HeadHash ||
		e.WorkflowID != s.WorkflowID || e.WorkspaceHash != s.WorkspaceHash {
		return false
	}
	for i, n := range s.Nodes {
		if !reflect.DeepEqual(n, workflow.TaskParallelNodeV2{ID: def.Nodes[i].ID, Kind: def.Nodes[i].Kind, State: workflow.TaskParallelPendingV2}) {
			return false
		}
	}
	return true
}

// readTaskParallelBatchSecondCreationV2 从原四制品读取独立 schema4，核原 Task 与 Created 完整坐标。
// rev2 仅接受实际单个 Created（供原排他锁内挂接），不尝试恢复；rev3/4 返回声明历史非执行结果。
func readTaskParallelBatchSecondCreationV2(ctx context.Context, stateDir, hash string, current task.Task, frozen goalParallelBatchSecondPreparedArtifactsV2) (workflowsqlite.TaskParallelBatchSecondReadV2, error) {
	var empty workflowsqlite.TaskParallelBatchSecondReadV2
	if err := requireTaskParallelBatchSecondCurrentV2(ctx, stateDir, hash, current); err != nil {
		return empty, err
	}
	artifacts := taskParallelBatchSecondRawArtifactsV2(frozen)
	store, err := openWorkflowStoreReadOnly(stateDir, hash)
	if err != nil {
		return empty, err
	}
	id := workflow.ID(current.WorkflowBinding.WorkflowID)
	read, readErr := store.ReadTaskParallelBatchSecondV2(ctx, id, artifacts.DefinitionJSON, artifacts.BatchPlanJSON, artifacts.SourceReceiptJSON, artifacts.MaterialJSON)
	if err := errors.Join(readErr, store.Close()); err != nil {
		return empty, err
	}
	s := read.Snapshot
	if s == nil || len(read.Events) == 0 || s.WorkflowID != id || s.WorkspaceHash != hash ||
		s.HeadSeq != uint64(len(read.Events)) || s.HeadHash != read.Events[len(read.Events)-1].EventHash ||
		s.SourceWorkspaceObservation != frozen.receipt.SourceWorkspaceObservation {
		return empty, ErrStateCorrupt
	}
	expected, err := expectedTaskParallelBatchSecondCreatedV2(current, frozen, s.Created.HostLaunch, s.Created.EffectiveConfigs)
	if err != nil || !reflect.DeepEqual(expected, s.Created) {
		return empty, errors.Join(ErrStateCorrupt, err)
	}
	if current.Revision == 2 && !taskParallelBatchSecondHeadOneV2(read, frozen.definition) {
		return empty, ErrTaskConflict
	}
	if err := requireTaskParallelBatchSecondCurrentV2(ctx, stateDir, hash, current); err != nil {
		return empty, err
	}
	return read, nil
}

// sameTaskParallelBatchSecondCreatedEventV2 保全原尝试身份；不以同一任务的新事件替换不确定提交。
func sameTaskParallelBatchSecondCreatedEventV2(a, b workflow.Event) bool {
	return a.SchemaVersion == b.SchemaVersion && a.EventID == b.EventID && a.WorkflowID == b.WorkflowID &&
		a.WorkspaceHash == b.WorkspaceHash && a.Seq == b.Seq && a.OccurredAt.Equal(b.OccurredAt) &&
		a.Type == b.Type && bytes.Equal(a.Payload, b.Payload) && a.PrevHash == b.PrevHash && a.EventHash == b.EventHash
}

// createTaskParallelBatchSecondInstanceV2 只供 M3 已持有原工作区排他租约的显式挂接调用。
// 原 Task 与历史来源由真实读取入口重核，唯一 Genesis CAS；此处不产生领取或 Run，不重试不确定提交。
func createTaskParallelBatchSecondInstanceV2(ctx context.Context, input GoalParallelBatchScopeV1, current task.Task, handoff []byte, batchDigest string, gate *RuntimeHostParallelBatchSecondV2ClaimGate) (workflowsqlite.TaskParallelAppendReceiptV2, error) {
	var empty workflowsqlite.TaskParallelAppendReceiptV2
	b := current.WorkflowBinding
	if gate == nil || b == nil || b.PlanMode != task.GoalParallelBatchSecondBindingModeV2 || b.ValidateGoalParallelBatchSecondV2() != nil ||
		current.ValidateSchema() != nil || current.Revision != 2 || current.State != task.Active || current.Completion != nil ||
		!runtimeHostParallelBatchDigestV1(batchDigest) || b.PreparedGoalSequenceDigest != batchDigest {
		return empty, ErrTaskConflict
	}
	h, err := readGoalParallelBatchAnchorHandoffV1(handoff)
	if err != nil || h.Review.Digest != batchDigest || h.Review.Plan.Items[1].TaskID != current.ID {
		return empty, ErrTaskConflict
	}
	scopes, hash, err := goalParallelBatchExecutionScopesV1(input, h.Review.Plan)
	if err != nil {
		return empty, err
	}
	scope := scopes[1]
	if err := requireTaskParallelBatchSecondCurrentV2(ctx, scope.StateDir, hash, current); err != nil {
		return empty, err
	}
	loc, err := (Service{}).LocatePreparedGoalParallelBatchSecondV2(ctx, input, handoff)
	q := b.GoalParallelBatch
	if err != nil || loc.PlanMode != b.PlanMode || loc.Ordinal != 2 || loc.AcceptedPrefix != 1 || loc.Total != 2 ||
		loc.TaskID != current.ID || loc.TaskRevision != current.Revision || loc.WorkflowID != workflow.ID(b.WorkflowID) ||
		loc.DefinitionRevision != b.DefinitionRevision || loc.ConfigFingerprint != b.ConfigFingerprint ||
		loc.ConfigFingerprints != ([2]string{input.Configs[0].Fingerprint(), input.Configs[1].Fingerprint()}) ||
		loc.BatchDigest != batchDigest || loc.BatchPlanRef != q.BatchPlanRef || loc.TargetPinDigest != q.TargetPinDigest ||
		loc.SecondSource != *q.SecondSource || loc.Attached || loc.InstanceObserved || loc.ExecutionAvailable || !loc.ReviewOnly {
		return empty, errors.Join(ErrTaskConflict, err)
	}
	frozen, err := readGoalParallelBatchSecondPreparedArtifactsV2(ctx, scope.StateDir, hash, current)
	if err != nil || !reflect.DeepEqual(frozen.plan, h.Review.Plan) {
		return empty, errors.Join(ErrTaskConflict, err)
	}
	if err := gate.checkBatchSecondBinding(ctx, input, current, frozen.plan, false); err != nil {
		return empty, err
	}
	launch := gate.LaunchRecord()
	configs, fps, err := taskParallelConfigsV2(scope.Config, frozen.definition)
	if err != nil {
		return empty, err
	}
	// 只核 B 四个真实模型角色的现有准入，不使用 A 的准入或余额；Program 不调用 Provider。
	for _, id := range []string{"research-a", "research-b", "worker", "review"} {
		cfg, ok := configs[id]
		if !ok || cfg.Provider.Admission != config.ProviderAdmissionRequired {
			return empty, ErrTaskConflict
		}
		if err := enforceAdmissionGate(scope.StateDir, hash, cfg); err != nil {
			return empty, err
		}
	}
	payload, err := expectedTaskParallelBatchSecondCreatedV2(current, frozen, launch, fps)
	if err != nil {
		return empty, err
	}
	raw, err := workflow.EncodeTaskParallelPayloadV2(payload)
	if err != nil {
		return empty, err
	}
	artifacts := taskParallelBatchSecondRawArtifactsV2(frozen)
	id := workflow.ID(b.WorkflowID)
	// 只允许既有工作流库的专属不存在；损坏、未知或已有 Created 均停止。
	store, err := openWorkflowStoreExisting(scope.StateDir, hash)
	if err != nil {
		return empty, err
	}
	_, readErr := store.ReadTaskParallelBatchSecondV2(ctx, id, artifacts.DefinitionJSON, artifacts.BatchPlanJSON, artifacts.SourceReceiptJSON, artifacts.MaterialJSON)
	if !errors.Is(readErr, sql.ErrNoRows) {
		return empty, errors.Join(ErrTaskConflict, readErr, store.Close())
	}
	if err := requireTaskParallelBatchSecondCurrentV2(ctx, scope.StateDir, hash, current); err != nil {
		return empty, errors.Join(err, store.Close())
	}
	if err := requireTaskParallelBatchNoActiveV1(ctx, scope, hash, false); err != nil {
		return empty, errors.Join(err, store.Close())
	}
	if err := gate.checkBatchSecondBinding(ctx, input, current, frozen.plan, false); err != nil {
		return empty, errors.Join(err, store.Close())
	}
	if err := gate.checkBatchSecondFirstTarget(ctx, input, frozen.plan); err != nil {
		return empty, errors.Join(err, store.Close())
	}
	// A 的原始工作区验收必须用原配置 A 复核，不能以 B 的新目标或历史声明推测当前版本。
	if err := requireCurrentWorkflowVerification(scopes[0].Workspace, scopes[0].Config, frozen.accepted.report); err != nil {
		return empty, errors.Join(err, store.Close())
	}
	if err := gate.check(ctx); err != nil {
		return empty, errors.Join(err, store.Close())
	}
	receipt, appendErr := store.AppendTaskParallelBatchSecondV2(ctx, workflowsqlite.TaskParallelHeadV2{Sequence: 0, Hash: workflow.GenesisHash}, workflow.EventDraft{
		WorkflowID: id, WorkspaceHash: hash, Type: workflow.TaskParallelBatchSecondCreatedV2, OccurredAt: time.Now().UTC(), Payload: raw,
	}, domain.NewID("wfe"), artifacts.DefinitionJSON, artifacts.BatchPlanJSON, artifacts.SourceReceiptJSON, artifacts.MaterialJSON)
	closeErr := store.Close()
	if appendErr != nil {
		return receipt, errors.Join(appendErr, closeErr)
	}
	if closeErr != nil || !receipt.Confirmed || receipt.ReadbackHead.Sequence != 1 || receipt.ReadbackHead.Hash != receipt.Attempted.EventHash {
		return receipt, errors.Join(workflowsqlite.ErrTaskParallelCommitUnconfirmedV2, closeErr)
	}
	// 独立重读原四制品及历史 A，不再调用要求实例不存在的 prepared locator。
	cold, err := readGoalParallelBatchSecondFrozenArtifactsV2(ctx, scope.StateDir, hash, current)
	if err != nil {
		return receipt, errors.Join(workflowsqlite.ErrTaskParallelCommitUnconfirmedV2, err)
	}
	read, err := readTaskParallelBatchSecondCreationV2(ctx, scope.StateDir, hash, current, cold)
	if err != nil || !taskParallelBatchSecondHeadOneV2(read, cold.definition) ||
		!sameTaskParallelBatchSecondCreatedEventV2(read.Events[0], receipt.Attempted) ||
		!reflect.DeepEqual(read.Snapshot.Created, payload) || read.Snapshot.Created.HostLaunch != launch {
		return receipt, errors.Join(workflowsqlite.ErrTaskParallelCommitUnconfirmedV2, err)
	}
	if err := gate.checkBatchSecondBinding(ctx, input, current, cold.plan, false); err != nil {
		return receipt, err
	}
	if err := gate.checkBatchSecondFirstTarget(ctx, input, cold.plan); err != nil {
		return receipt, err
	}
	if err := requireCurrentWorkflowVerification(scopes[0].Workspace, scopes[0].Config, cold.accepted.report); err != nil {
		return receipt, err
	}
	return receipt, gate.check(ctx)
}

// taskParallelBatchSecondOwnedReadV2 只为实际已挂接原 Task 的私有专属声明冷读。
// 必须持续核历史 A 与真实原制品；历史读不以 B 写入后当前工作区版本替换 A 的原验收。
func taskParallelBatchSecondOwnedReadV2(ctx context.Context, stateDir, hash string, current task.Task) (WorkflowDefinition, taskParallelBatchSecondArtifactsV2, workflowsqlite.TaskParallelBatchSecondReadV2, error) {
	var def WorkflowDefinition
	var artifacts taskParallelBatchSecondArtifactsV2
	var read workflowsqlite.TaskParallelBatchSecondReadV2
	if current.WorkflowBinding == nil || current.WorkflowBinding.ValidateGoalParallelBatchSecondAttachedV2() != nil ||
		current.ValidateSchema() != nil || (current.Revision != 3 && current.Revision != 4) {
		return def, artifacts, read, ErrTaskConflict
	}
	if err := requireTaskParallelBatchSecondCurrentV2(ctx, stateDir, hash, current); err != nil {
		return def, artifacts, read, err
	}
	frozen, err := readGoalParallelBatchSecondFrozenArtifactsV2(ctx, stateDir, hash, current)
	if err != nil {
		return def, artifacts, read, err
	}
	read, err = readTaskParallelBatchSecondCreationV2(ctx, stateDir, hash, current, frozen)
	if err != nil {
		return def, artifacts, workflowsqlite.TaskParallelBatchSecondReadV2{}, err
	}
	return frozen.definition, taskParallelBatchSecondRawArtifactsV2(frozen), read, nil
}

// projectTaskParallelBatchSecondWorkflowV2 首头回显实际已挂接 rev3 待领取；以后由真实专属 Journal 冷核。
// 依赖就绪是原声明，不表示执行授权；任何领取/结算或已完成 Task 必须有真实 Journal/报告投影。
func projectTaskParallelBatchSecondWorkflowV2(ctx context.Context, stateDir, hash string, current task.Task) (*WorkflowStatusView, error) {
	def, artifacts, read, err := taskParallelBatchSecondOwnedReadV2(ctx, stateDir, hash, current)
	if err != nil {
		return nil, err
	}
	if read.Snapshot.HeadSeq != 1 {
		return projectTaskParallelBatchSecondHistoryV2(ctx, stateDir, hash, current, def, read, artifacts)
	}
	if current.Revision != 3 || current.State != task.Active || !taskParallelBatchSecondHeadOneV2(read, def) {
		return nil, ErrWorkflowAttemptUnconfirmed
	}
	s := read.Snapshot
	status := TaskParallelStatusV2{HeadHash: s.HeadHash, ReadyNodes: slices.Clone(s.ReadyNodes), ActiveNodes: []string{}, Nodes: []TaskParallelNodeStatusV2{}}
	view := &WorkflowStatusView{
		WorkflowID: string(s.WorkflowID), TaskID: string(current.ID), HostLaunch: &s.Created.HostLaunch, Definition: &s.Created.Definition,
		DefinitionName: def.Name, WorkspaceHash: hash, ConfigFingerprint: s.Created.BaseConfigFingerprint, PlanSHA256: s.Created.ReviewedPlanDigest,
		Authorization: s.Created.AuthorizationSource, CreatedAt: read.Events[0].OccurredAt, Sequence: 1, ResumeIndex: -1,
		TaskState: string(current.State), PlanMode: s.Created.PlanMode, Phase: "batch_second_attached", Steps: []WorkflowStepView{},
	}
	for i, n := range s.Nodes {
		status.Nodes = append(status.Nodes, TaskParallelNodeStatusV2{StepID: n.ID, State: n.State})
		view.Steps = append(view.Steps, WorkflowStepView{ID: n.ID, Index: i, Kind: n.Kind, State: n.State})
	}
	view.ParallelBatchSecondV2 = &TaskParallelBatchSecondStatusV2{TaskParallelStatusV2: status, Batch: s.Created.Batch, ExecutionDigest: s.Created.ExecutionDigest}
	return view, nil
}

// projectTaskParallelBatchSecondHistoryV2 只返回真实 B Journal 与报告核验所得的状态，不推测领取等于执行。
func projectTaskParallelBatchSecondHistoryV2(ctx context.Context, stateDir, hash string, current task.Task, def WorkflowDefinition, read workflowsqlite.TaskParallelBatchSecondReadV2, a taskParallelBatchSecondArtifactsV2) (*WorkflowStatusView, error) {
	s := read.Snapshot
	if taskParallelExecutionStateFromSecondV2(s) == nil || len(read.Events) == 0 || s.HeadSeq < 2 || (current.Revision != 3 && current.Revision != 4) || (current.Revision == 4 && (!s.Finished || s.FinishState != workflow.RunStateCompleted)) {
		return nil, ErrStateCorrupt
	}
	status := &TaskParallelStatusV2{HeadHash: s.HeadHash, ReadyNodes: slices.Clone(s.ReadyNodes), ActiveNodes: []string{}, Nodes: []TaskParallelNodeStatusV2{}}
	view := &WorkflowStatusView{WorkflowID: string(s.WorkflowID), TaskID: string(current.ID), HostLaunch: &s.Created.HostLaunch, Definition: &s.Created.Definition,
		DefinitionName: def.Name, WorkspaceHash: hash, ConfigFingerprint: s.Created.BaseConfigFingerprint, PlanSHA256: s.Created.ReviewedPlanDigest, Authorization: s.Created.AuthorizationSource,
		CreatedAt: read.Events[0].OccurredAt, Sequence: s.HeadSeq, Finished: s.Finished, FinishState: s.FinishState, FinishReason: s.FinishReason, ResumeIndex: -1, TaskState: string(current.State),
		PlanMode: s.Created.PlanMode, Phase: "parallel_ready"}
	for i, n := range s.Nodes {
		step := WorkflowStepView{ID: n.ID, Index: i, Kind: n.Kind, State: n.State, ErrorClass: n.ErrorClass}
		row := TaskParallelNodeStatusV2{StepID: n.ID, State: n.State, CreationAnchor: n.CreationAnchor, RunHead: n.RunHead, ModelRequests: n.ModelRequests, Output: n.Output}
		if n.Claim != nil {
			row.RunID, row.ClaimEventHash, row.CreationEventID, row.SessionID, row.Allowance = n.Claim.RunID, n.ClaimEventHash, n.Claim.CreationEventID, n.Claim.SessionID, n.Claim.Allowance
			step.RunID = n.Claim.RunID
			run, events, readErr := loadTaskParallelBatchSecondRunV2(ctx, stateDir, read, a, n)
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
						prompt, _, err := taskParallelBatchSecondResearchInputV2(ctx, stateDir, read, a)
						if err != nil || prompt != run.Task {
							return nil, errors.Join(ErrStateCorrupt, err)
						}
						if _, err := verifyTaskParallelWriterExecutionForTargetV2(stateDir, hash, run, events, &s.Created.Batch.Target, false); err != nil {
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
						if _, err := taskParallelBatchSecondReviewSourcesV2(ctx, stateDir, read, a); err != nil {
							return nil, err
						}
					case "review":
						var report *WorkflowVerificationReport
						if s.Finished && s.FinishState == workflow.RunStateCompleted {
							report, err = taskParallelBatchSecondAcceptedReportV2(ctx, stateDir, read, a)
						} else {
							report, err = taskParallelBatchSecondVerifiedReportV2(ctx, stateDir, read, a)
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
	view.ParallelBatchSecondV2 = &TaskParallelBatchSecondStatusV2{TaskParallelStatusV2: *status, Batch: s.Created.Batch, ExecutionDigest: s.Created.ExecutionDigest}
	if view.Verification != nil {
		view.VerificationCriteria = slices.Clone(def.Verification.Criteria)
	}

	return view, nil
}
