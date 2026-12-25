// [INPUT]: 原批双配置、原第一项准备选择、实际专属 Host gate 与冻结制品。
// [OUTPUT]: 原工作区锁内真实 schema3 Created 的冷证实和专属 Task 挂接 CAS。
// [POS]: 不领取或执行节点；未知创建/挂接拒绝补派，后续 Host 另由实际专属调度。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"slices"
	"time"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	tasksqlite "github.com/fxbin/cairn/internal/capabilities/task/sqlite"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/runtime/artifact"
)

// readGoalParallelBatchAnchorHandoffV1 保留最初0/2审阅，不从外部检查点推断已验收事实。
func readGoalParallelBatchAnchorHandoffV1(raw []byte) (GoalParallelBatchHandoffV1, error) {
	var h GoalParallelBatchHandoffV1
	if decodeGoalParallelBatchJSONV1(raw, &h) != nil || h.Version != GoalParallelBatchVersionV1 || h.Mode != GoalParallelBatchModeV1 || !h.Review.ReviewOnly || validateGoalParallelBatchFrozenPlanV1(h.Review.Plan) != nil {
		return h, ErrTaskConflict
	}
	digest, err := canonicaljson.Fingerprint(goalParallelBatchDigestDomainV1, h.Review.Plan)
	if err != nil || digest != h.Review.Digest || h.Checkpoint != goalParallelBatchCheckpointV1(h.Review) {
		return h, ErrTaskConflict
	}
	return h, nil
}

// goalParallelBatchExecutionScopesV1 核对两份冻结配置和目标声明，不把执行后的 A 错判为必须缺失。
func goalParallelBatchExecutionScopesV1(input GoalParallelBatchScopeV1, p GoalParallelBatchPlanV1) ([2]TaskScope, string, error) {
	var scopes [2]TaskScope
	if err := validateGoalParallelBatchFrozenPlanV1(p); err != nil {
		return scopes, "", err
	}
	for i, cfg := range input.Configs {
		pin, err := validateGoalParallelBatchConfigV1(i+1, cfg)
		if err != nil {
			return scopes, "", err
		}
		scope, h, err := taskParallelExecutionScopeV2(TaskScope{Workspace: input.Workspace, StateDir: input.StateDir, Config: cfg})
		if err != nil {
			return scopes, "", err
		}
		if h != p.WorkspaceHash || pin != p.Items[i].Target || cfg.Fingerprint() != p.Items[i].ConfigFingerprint {
			return scopes, "", ErrTaskConflict
		}
		scopes[i] = scope
	}
	if scopes[0].Workspace != scopes[1].Workspace || scopes[0].StateDir != scopes[1].StateDir {
		return scopes, "", ErrTaskConflict
	}
	return scopes, p.WorkspaceHash, nil
}

// checkGoalParallelBatchRemainingMetadataV1 第一项专属阶段仍固定原 Goal 与完全未准备的第二项。
func (service Service) checkGoalParallelBatchRemainingMetadataV1(ctx context.Context, scopes [2]TaskScope, p GoalParallelBatchPlanV1) error {
	goal, err := service.GetTask(ctx, scopes[0], p.GoalTaskID)
	if err != nil {
		return err
	}
	if !goalParallelBatchUnstartedV1(goal) || goal.Revision != p.GoalRevision || goal.Definition.AcceptanceDigest != p.GoalAcceptanceDigest {
		return ErrTaskConflict
	}
	acceptance, structured, err := goal.Definition.Contract()
	if err != nil || !structured || acceptance.Digest != p.GoalAcceptanceDigest {
		return ErrTaskConflict
	}
	b := p.Items[1]
	child, err := service.GetTask(ctx, scopes[1], b.TaskID)
	if err != nil {
		return err
	}
	if !goalParallelBatchUnstartedV1(child) || child.Revision != b.Plan.TaskRevision || child.Definition.AcceptanceDigest != b.AcceptanceDigest {
		return ErrTaskConflict
	}
	planned, ref, err := service.readSavedTaskParallelPlanV2(ctx, scopes[1], b.TaskID, b.Plan.TaskRevision, b.Plan.DefinitionRevision)
	if err != nil {
		return err
	}
	ref.Artifact.TruncatedPreview = ""
	if planned.Digest != b.Plan.Digest || ref != b.Definition {
		return ErrTaskConflict
	}
	admission, err := service.checkTaskParallelGoalAdmissionV2(ctx, scopes[1], b.TaskID, b.Plan)
	if err != nil {
		return err
	}
	if admission.ConfigFingerprint != b.ConfigFingerprint || admission.MaxModelRequests != b.MaxModelRequests {
		return ErrTaskConflict
	}
	return nil
}

// checkGoalParallelBatchAttachedV1 是原锁调用方复用的只读元数据重核，不替代专属实际事件/Journal/目标观察。
// 第一项已执行后允许 A 存在，第二项仍必须完全未开始且目标缺失。
func (service Service) checkGoalParallelBatchAttachedV1(ctx context.Context, input GoalParallelBatchScopeV1, current task.Task, handoff []byte, batchDigest string) (TaskScope, string, GoalParallelBatchPlanV1, error) {
	var empty GoalParallelBatchPlanV1
	h, err := readGoalParallelBatchAnchorHandoffV1(handoff)
	if err != nil || h.Review.Digest != batchDigest {
		return TaskScope{}, "", empty, ErrTaskConflict
	}
	p := h.Review.Plan
	scopes, hash, err := goalParallelBatchExecutionScopesV1(input, p)
	if err != nil {
		return TaskScope{}, "", empty, err
	}
	a := p.Items[0]
	b := current.WorkflowBinding
	if current.ID != a.TaskID || current.State != task.Active || current.Revision != a.Plan.TaskRevision+2 || current.Completion != nil ||
		b == nil || b.PlanMode != task.GoalParallelBatchBindingModeV1 || !b.Attached || b.GoalSequenceDigest != batchDigest || b.PreparedGoalSequenceDigest != batchDigest || b.GoalParallelBatch == nil {
		return TaskScope{}, "", empty, ErrTaskConflict
	}
	if err := validateTaskWorkflowBinding(current); err != nil {
		return TaskScope{}, "", empty, err
	}
	frozen, err := readGoalParallelBatchPreparedPlanV1(scopes[0].StateDir, hash, current)
	if err != nil || !reflect.DeepEqual(frozen, p) {
		return TaskScope{}, "", empty, ErrTaskConflict
	}
	// 直接重读原 Task，不递归调用实际工作流投影。
	store, err := tasksqlite.Open(ctx, scopes[0].databasePath(hash), true)
	if err != nil {
		return TaskScope{}, "", empty, err
	}
	defer store.Close()
	fresh, assignments, err := store.Read(ctx, current.ID)
	if err != nil {
		return TaskScope{}, "", empty, err
	}
	if !reflect.DeepEqual(fresh, current) || len(assignments) != 0 {
		return TaskScope{}, "", empty, ErrTaskConflict
	}
	if err := service.checkGoalParallelBatchRemainingMetadataV1(ctx, scopes, p); err != nil {
		return TaskScope{}, "", empty, err
	}
	if err := checkGoalParallelBatchTargetAbsentV1(scopes[1], p.Items[1].Target); err != nil {
		return TaskScope{}, "", empty, err
	}
	return scopes[0], hash, p, nil
}

// readGoalParallelBatchCreationV1 冷读实际 schema3 原始事件，不用旧专属 V2 解码或展示替代。
func readGoalParallelBatchCreationV1(ctx context.Context, scope TaskScope, hash string, id workflow.ID, definitionRaw, planRaw []byte) (workflowsqlite.TaskParallelBatchReadV1, error) {
	store, err := openWorkflowStoreReadOnly(scope.StateDir, hash)
	if err != nil {
		return workflowsqlite.TaskParallelBatchReadV1{}, err
	}
	defer store.Close()
	return store.ReadTaskParallelBatchV1(ctx, id, definitionRaw, planRaw)
}

// attachPreparedGoalParallelBatchFirstV1 只使用真实新模式 Host 与已确认原 A 准备，先创建实际声明再独立 Task CAS。
func (service Service) attachPreparedGoalParallelBatchFirstV1(ctx context.Context, input GoalParallelBatchScopeV1, id TaskID, options PreparedTaskFirstStartOptions, raw []byte, batchDigest string, gate *RuntimeHostParallelBatchV1ClaimGate) (TaskView, error) {
	if gate == nil || id == "" || options.Revision == 0 || options.WorkflowID == "" || options.DefinitionRevision == 0 ||
		options.recurringClaim != nil || options.goal != nil || options.manualHost || options.hostLaunchDigest != "" || options.fanoutRoots != nil ||
		!validIssueDigest(batchDigest) || !workflow.IsTaskParallelBatchWorkflowIDV1(options.WorkflowID) {
		return TaskView{}, ErrTaskConflict
	}
	h, err := readGoalParallelBatchAnchorHandoffV1(raw)
	if err != nil || h.Review.Digest != batchDigest || h.Review.Plan.Items[0].TaskID != id {
		return TaskView{}, ErrTaskConflict
	}
	scopes, hash, err := goalParallelBatchPreparedScopesV1(input, h.Review.Plan)
	if err != nil {
		return TaskView{}, err
	}
	scope := scopes[0]
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return TaskView{}, err
	}
	defer lease.Release()
	loc, err := service.LocatePreparedGoalParallelBatchFirstV1(ctx, input, raw)
	if err != nil {
		return TaskView{}, err
	}
	if loc.TaskID != id || loc.TaskRevision != options.Revision || loc.WorkflowID != options.WorkflowID || loc.DefinitionRevision != options.DefinitionRevision ||
		loc.BatchDigest != batchDigest || loc.Ordinal != 1 || loc.AcceptedPrefix != 0 || loc.ExecutionAvailable || loc.Attached || loc.InstanceObserved || !loc.ReviewOnly {
		return TaskView{}, ErrTaskConflict
	}
	store, err := tasksqlite.Open(ctx, scope.databasePath(hash), false)
	if err != nil {
		return TaskView{}, err
	}
	defer store.Close()
	current, err := readTaskView(ctx, store, scope.StateDir, hash, id)
	if err != nil {
		return TaskView{}, err
	}
	b := current.WorkflowBinding
	if current.Revision != loc.TaskRevision || current.State != task.Active || current.Workflow != nil || current.Completion != nil || len(current.Assignments) != 0 ||
		b == nil || b.PlanMode != task.GoalParallelBatchBindingModeV1 || b.Attached || b.GoalParallelBatch == nil ||
		b.PreparedGoalSequenceDigest != batchDigest || b.GoalSequenceDigest != "" || b.WorkflowID != string(loc.WorkflowID) || b.ConfigFingerprint != loc.ConfigFingerprint ||
		b.GoalParallelBatch.BatchPlanRef != loc.BatchPlanRef || b.GoalParallelBatch.TargetPinDigest != loc.TargetPinDigest {
		return TaskView{}, ErrTaskConflict
	}
	plan, err := readGoalParallelBatchPreparedPlanV1(scope.StateDir, hash, current.Task)
	if err != nil || !reflect.DeepEqual(plan, h.Review.Plan) {
		return TaskView{}, ErrTaskConflict
	}
	ref := taskWorkflowDefinitionRef(*b)
	definition, definitionRaw, err := taskParallelDefinitionBodyV2(scope.StateDir, hash, ref)
	if err != nil {
		return TaskView{}, err
	}
	planRaw, err := (&artifact.Store{Root: manifestArtifactRoot(scope.StateDir, hash)}).OpenBounded(loc.BatchPlanRef, TaskPlannerCandidateMaxBytes)
	if err != nil {
		return TaskView{}, err
	}
	if err := workflow.ValidateTaskParallelBatchPlanArtifactV1(loc.BatchPlanRef, batchDigest, planRaw); err != nil {
		return TaskView{}, ErrStateCorrupt
	}
	// 只接受原专属不存在；创建存在或未知不能进入自动恢复。
	if _, err := readGoalParallelBatchCreationV1(ctx, scope, hash, loc.WorkflowID, definitionRaw, planRaw); !errors.Is(err, sql.ErrNoRows) {
		if err != nil {
			return TaskView{}, err
		}
		return TaskView{}, ErrTaskConflict
	}
	if err := gate.checkBatchBinding(ctx, input, current.Task, plan, false); err != nil {
		return TaskView{}, err
	}
	launch := gate.LaunchRecord()
	if launch.PreparedRevision != loc.TaskRevision || !validIssueDigest(launch.LaunchSHA256) {
		return TaskView{}, ErrTaskConflict
	}
	if err := createTaskParallelBatchInstanceV1(ctx, scope, current.Task, definition, ref, gate); err != nil {
		return TaskView{}, err
	}
	if err := gate.checkBatchBinding(ctx, input, current.Task, plan, false); err != nil {
		return TaskView{}, err
	}
	read, err := readGoalParallelBatchCreationV1(ctx, scope, hash, loc.WorkflowID, definitionRaw, planRaw)
	if err != nil {
		return TaskView{}, err
	}
	s := read.Snapshot
	if s == nil || len(read.Events) != 1 || read.Events[0].Type != workflow.TaskParallelBatchCreatedV1 || read.Events[0].SchemaVersion != workflow.TaskParallelBatchEventSchemaV1 ||
		s.WorkflowID != loc.WorkflowID || s.WorkspaceHash != hash || s.HeadSeq != 1 || s.HeadHash != read.Events[0].EventHash ||
		s.Created.HostLaunch != launch || s.Created.PlanMode != workflow.TaskParallelBatchModeV1 || s.Created.TaskID != string(id) || s.Created.PreparedRevision != loc.TaskRevision ||
		s.Created.GoalSequenceDigest != batchDigest || s.Created.Batch.BatchPlanRef != loc.BatchPlanRef || s.Created.Batch.BatchPlanDomainDigest != batchDigest ||
		s.Created.Batch.Ordinal != 1 || s.Created.Batch.TargetPinDigest != loc.TargetPinDigest || s.Created.Batch.PredecessorSourceRef != nil || !validIssueDigest(s.Created.ExecutionDigest) ||
		!slices.Equal(s.ReadyNodes, []string{"research-a", "research-b"}) || s.Finished || s.HumanReview || len(s.Nodes) != 6 {
		return TaskView{}, ErrStateCorrupt
	}
	for _, node := range s.Nodes {
		if node.Claim != nil || node.CreationAnchor != nil || node.RunHead != nil || node.State != workflow.TaskParallelPendingV2 {
			return TaskView{}, ErrStateCorrupt
		}
	}
	if err := gate.checkBatchBinding(ctx, input, current.Task, plan, false); err != nil {
		return TaskView{}, err
	}
	if err := current.AttachGoalParallelBatchWorkflowV1(string(loc.WorkflowID), batchDigest); err != nil {
		return TaskView{}, err
	}
	current.UpdatedAt = time.Now().UTC()
	if err := store.CommitGoalParallelBatchAttachmentV1(ctx, current.Task); err != nil {
		return TaskView{}, err
	}
	current.Revision++
	actual, err := readTaskView(ctx, store, scope.StateDir, hash, id)
	if err != nil {
		return TaskView{}, err
	}
	w := actual.Workflow
	if actual.Revision != current.Revision || actual.State != task.Active || actual.Completion != nil || len(actual.Assignments) != 0 ||
		!reflect.DeepEqual(actual.WorkflowBinding, current.WorkflowBinding) || w == nil || w.PlanMode != workflow.TaskParallelBatchModeV1 || w.ParallelV2 != nil || w.ParallelBatchV1 == nil ||
		w.WorkflowID != string(loc.WorkflowID) || w.Sequence != 1 || w.ParallelBatchV1.HeadHash != s.HeadHash || w.ParallelBatchV1.ExecutionDigest != s.Created.ExecutionDigest ||
		!reflect.DeepEqual(w.ParallelBatchV1.Batch, s.Created.Batch) || w.HostLaunch == nil || *w.HostLaunch != launch || !slices.Equal(w.ParallelBatchV1.ReadyNodes, s.ReadyNodes) ||
		len(w.ParallelBatchV1.ActiveNodes) != 0 {
		return TaskView{}, ErrStateCorrupt
	}
	if err := gate.checkBatchBinding(ctx, input, actual.Task, plan, true); err != nil {
		return TaskView{}, err
	}
	return actual, nil
}
