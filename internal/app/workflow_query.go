/*
 * [INPUT]: 依赖workflow 历史投影与本模块只读存储入口。
 * [OUTPUT]: 提供工作流状态及可选的原创建来源，不推断执行事实。
 * [POS]: 只读应用用例；不启动步骤或调度器。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
// 工作流只读查询用例：从工作区专属 workflow 事件链重放唯一权威投影
// （ADR-0021 片 1）。本文件不提供执行路径；执行、恢复与审批入口随片 2 接入。
// Author: fxbin
package app

import (
	"context"
	"database/sql"
	"encoding/json"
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
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

// ErrWorkflowNotFound 表示目标工作流链在存储中不存在。
var ErrWorkflowNotFound = errors.New("workflow not found")

// WorkflowStepView 是状态视图中单个步骤的只读投影。
type WorkflowStepView struct {
	ID         string             `json:"id"`
	Index      int                `json:"index"`
	Kind       string             `json:"kind"`
	State      string             `json:"state"`
	Input      workflow.StepIO    `json:"input,omitempty"`
	Output     workflow.StepIO    `json:"output,omitempty"`
	ErrorClass string             `json:"error_class,omitempty"`
	StartedAt  time.Time          `json:"started_at,omitempty"`
	EndedAt    time.Time          `json:"ended_at,omitempty"`
	RunID      domain.RunID       `json:"run_id,omitempty"`
	RunPhase   string             `json:"run_phase,omitempty"`
	Attempts   []workflow.Attempt `json:"attempts,omitempty"`
}

// WorkflowApprovalView 只显示已持久化的 Run 审批提议。
type WorkflowApprovalView struct {
	RunID       domain.RunID       `json:"run_id"`
	OperationID domain.OperationID `json:"operation_id"`
	Fingerprint string             `json:"fingerprint"`
	Summary     string             `json:"summary,omitempty"`
}

// WorkflowReconcileView 显示当前 Run 待对账操作的精确身份。
type WorkflowReconcileView struct {
	RunID           domain.RunID       `json:"run_id"`
	OperationID     domain.OperationID `json:"operation_id"`
	ToolName        string             `json:"tool_name"`
	SideEffectClass string             `json:"side_effect_class"`
}

// WorkflowStatusView 是工作流链重放后的对外只读状态视图。
type WorkflowStatusView struct {
	PlanMode             string                         `json:"plan_mode,omitempty"`
	ParallelV2           *TaskParallelStatusV2          `json:"parallel_v2,omitempty"`
	ParallelBatchV1      *TaskParallelBatchStatusV1     `json:"parallel_batch_v1,omitempty"`
	WorkflowID           string                         `json:"workflow_id"`
	TaskID               string                         `json:"task_id,omitempty"`
	HostLaunch           *workflow.HostLaunchRecordV1   `json:"host_launch_v1,omitempty"`
	TaskState            string                         `json:"task_state,omitempty"`
	WorkspaceHash        string                         `json:"workspace_hash"`
	ConfigFingerprint    string                         `json:"config_fingerprint"`
	PlanSHA256           string                         `json:"plan_sha256"`
	Authorization        string                         `json:"authorization_source"`
	CreatedAt            time.Time                      `json:"created_at"`
	Finished             bool                           `json:"finished"`
	FinishState          string                         `json:"finish_state,omitempty"`
	ResumeIndex          int                            `json:"resume_index"`
	RequiresReconcile    []string                       `json:"requires_reconcile,omitempty"`
	Steps                []WorkflowStepView             `json:"steps"`
	Definition           *WorkflowDefinitionRef         `json:"definition,omitempty"`
	DefinitionName       string                         `json:"definition_name,omitempty"`
	SessionID            string                         `json:"session_id,omitempty"`
	Sequence             uint64                         `json:"sequence,omitempty"`
	Phase                string                         `json:"phase,omitempty"`
	PendingApproval      *WorkflowApprovalView          `json:"pending_approval,omitempty"`
	Paused               bool                           `json:"paused,omitempty"`
	RetryTargets         []string                       `json:"retry_targets,omitempty"`
	LastRetry            *workflow.RetryPayload         `json:"last_retry,omitempty"`
	FinishReason         string                         `json:"finish_reason,omitempty"`
	OperationLiveness    OperationLivenessState         `json:"operation_liveness,omitempty"`
	PendingReconcile     *WorkflowReconcileView         `json:"pending_reconcile,omitempty"`
	Verification         *WorkflowVerificationReport    `json:"verification,omitempty"`
	VerificationCriteria []contract.AcceptanceCriterion `json:"verification_criteria,omitempty"`

	ParallelBatchSecondV2 *TaskParallelBatchSecondStatusV2 `json:"parallel_batch_second_v2,omitempty"`
}

// WorkflowStatus 只读重放指定工作流链并返回状态视图；存储缺失、链损坏
// 分别以未找到与状态损坏错误失败关闭，不猜测任何执行状态。
func (service Service) WorkflowStatus(ctx context.Context, workspacePath, stateDir string, configuration config.Config, id workflow.ID) (WorkflowStatusView, error) {
	if err := ctx.Err(); err != nil {
		return WorkflowStatusView{}, err
	}
	// 专属 schema5 不进入旧实例投影，也不将待批准声明伪装成旧可控状态。
	if isDecisionDeliveryGenericExcludedWorkflowV1(id) {
		return WorkflowStatusView{}, ErrWorkflowRunControlled
	}
	scope, hash, err := (WorkflowScope{Workspace: workspacePath, StateDir: stateDir, Config: configuration}).resolve()
	if err != nil {
		return WorkflowStatusView{}, err
	}
	store, err := openWorkflowStoreReadOnly(scope.StateDir, hash)
	if err != nil {
		return WorkflowStatusView{}, err
	}
	defer store.Close()
	// 第二项独立保留命名空间先核原 schema4 与实际 Task，不走 A/V2 或线性投影。
	if workflow.IsTaskParallelBatchSecondWorkflowIDV2(id) {
		events, err := store.Load(ctx, id)
		if errors.Is(err, ErrWorkflowNotFound) {
			return WorkflowStatusView{}, err
		}
		if err != nil {
			return WorkflowStatusView{}, taskParallelBatchSecondDirectReadErrorV2(err)
		}
		return readTaskParallelBatchSecondDirectStatusV2(ctx, TaskScope(scope), hash, id, events)
	}
	if workflow.IsTaskParallelBatchWorkflowIDV1(id) {
		events, err := store.Load(ctx, id)
		if err != nil {
			return WorkflowStatusView{}, err
		}
		if len(events) == 0 {
			return WorkflowStatusView{}, ErrWorkflowNotFound
		}
		var created workflow.TaskParallelBatchCreatedPayloadV1
		if len(events) > 22 || events[0].SchemaVersion != workflow.TaskParallelBatchEventSchemaV1 || events[0].Type != workflow.TaskParallelBatchCreatedV1 ||
			events[0].WorkspaceHash != hash || json.Unmarshal(events[0].Payload, &created) != nil || created.PlanMode != workflow.TaskParallelBatchModeV1 ||
			created.Batch.Ordinal != 1 || created.Batch.PredecessorSourceRef != nil || !WorkflowDefinitionID(created.TaskID).Valid() {
			return WorkflowStatusView{}, ErrStateCorrupt
		}
		taskView, err := service.GetTask(ctx, TaskScope(scope), TaskID(created.TaskID))
		if err != nil {
			return WorkflowStatusView{}, err
		}
		if taskView.Workflow == nil || taskView.Workflow.WorkflowID != string(id) || taskView.Workflow.PlanMode != workflow.TaskParallelBatchModeV1 ||
			taskView.Workflow.ParallelBatchV1 == nil || taskView.Workflow.ParallelV2 != nil {
			return WorkflowStatusView{}, ErrWorkflowAttemptUnconfirmed
		}
		return *taskView.Workflow, nil
	}
	if workflow.IsTaskParallelWorkflowIDV2(id) {
		events, err := store.Load(ctx, id)
		if err != nil {
			return WorkflowStatusView{}, err
		}
		if len(events) == 0 {
			return WorkflowStatusView{}, ErrWorkflowNotFound
		}
		var created workflow.TaskParallelCreatedPayloadV2
		if events[0].Type != workflow.TaskParallelCreatedV2 || events[0].WorkspaceHash != hash ||
			json.Unmarshal(events[0].Payload, &created) != nil || !WorkflowDefinitionID(created.TaskID).Valid() {
			return WorkflowStatusView{}, ErrStateCorrupt
		}
		taskView, err := service.GetTask(ctx, TaskScope(scope), TaskID(created.TaskID))
		if err != nil {
			return WorkflowStatusView{}, err
		}
		if taskView.Workflow == nil || taskView.Workflow.WorkflowID != string(id) || taskView.Workflow.PlanMode != workflow.TaskParallelPlanMode {
			return WorkflowStatusView{}, ErrWorkflowAttemptUnconfirmed
		}
		return *taskView.Workflow, nil
	}
	execution := workflowExecution{service: service, stateDir: scope.StateDir, workspaceHash: hash, store: store}
	snapshot, err := execution.reload(ctx, id)
	if err != nil {
		return WorkflowStatusView{}, err
	}
	return execution.workflowStatusView(ctx, snapshot)
}

// taskParallelBatchSecondDirectTaskRoleV2 只核原声明所指的实际 Task 裸快照，不投影或启动。
// 完整来源及 typed ledger 仍由专属真实 reader 核验。
func taskParallelBatchSecondDirectTaskRoleV2(id workflow.ID, hash string, created workflow.TaskParallelBatchSecondCreatedPayloadV2, current task.Task, assignments []task.Assignment) error {
	b := current.WorkflowBinding
	if current.ID != TaskID(created.TaskID) || current.WorkspaceHash != hash || len(assignments) != 0 ||
		b == nil || b.PlanMode != task.GoalParallelBatchSecondBindingModeV2 || b.WorkflowID != string(id) ||
		validateTaskWorkflowBinding(current) != nil {
		return ErrStateCorrupt
	}
	identity, err := goalParallelBatchSecondIdentityPinsV2(current, *b)
	if err != nil {
		return ErrStateCorrupt
	}
	q := created.Batch
	if created.PlanMode != workflow.TaskParallelBatchSecondModeV2 || created.PreparedRevision != 2 ||
		created.AuthorizedRevision != b.AuthorizedRevision || created.GoalID != identity.Source.GoalTaskID ||
		created.GoalRevision != identity.Source.GoalRevision || created.GoalSequenceDigest != identity.BatchPlanDomainDigest ||
		created.Definition != identity.Definition || created.BaseConfigFingerprint != identity.ConfigFingerprint ||
		created.ReviewedPlanDigest != identity.ReviewedPlanDigest || created.AcceptanceDigest != current.Definition.AcceptanceDigest ||
		created.AuthorizationSource != workflow.TaskWorkflowAuthorization || q.Version != 2 || q.Ordinal != 2 ||
		q.BatchPlanRef != identity.BatchPlanRef || q.BatchPlanDomainDigest != identity.BatchPlanDomainDigest ||
		q.TargetPinDigest != identity.TargetPinDigest || q.RowCap != identity.RowCap || q.TotalCap != identity.TotalCap ||
		q.Source != identity.Source {
		return ErrStateCorrupt
	}
	return nil
}

// taskParallelBatchSecondDirectReadErrorV2 保留实际损坏与仅未确认事实的区别，不跳过错误项。
func taskParallelBatchSecondDirectReadErrorV2(err error) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if errors.Is(err, ErrStateCorrupt) || errors.Is(err, ErrTaskUnverified) || errors.Is(err, workflowsqlite.ErrPersistedContent) {
		return errors.Join(ErrStateCorrupt, err)
	}
	if errors.Is(err, ErrWorkflowAttemptUnconfirmed) || errors.Is(err, ErrTaskConflict) || errors.Is(err, sql.ErrNoRows) || errors.Is(err, os.ErrNotExist) {
		return errors.Join(ErrWorkflowAttemptUnconfirmed, err)
	}
	return errors.Join(ErrStateCorrupt, err)
}

// taskParallelBatchSecondDirectProjectedStatusV2 只比较由真实专属 projector 返回的同一观测。
// 不从声明构造 DTO；并发链头变化保留未确认，不以旧快照显示状态。
func taskParallelBatchSecondDirectProjectedStatusV2(id workflow.ID, hash string, events []workflow.Event, created workflow.TaskParallelBatchSecondCreatedPayloadV2, view TaskView) (WorkflowStatusView, error) {
	if len(events) == 0 {
		return WorkflowStatusView{}, ErrWorkflowNotFound
	}
	if view.Revision == 2 {
		return WorkflowStatusView{}, ErrWorkflowAttemptUnconfirmed
	}
	if view.WorkflowBinding == nil || !view.WorkflowBinding.Attached ||
		!(view.Revision == 3 && view.State == task.Active && view.Completion == nil ||
			view.Revision == 4 && view.State == task.Completed && view.Completion != nil) {
		return WorkflowStatusView{}, ErrStateCorrupt
	}
	w := view.Workflow
	if w == nil {
		return WorkflowStatusView{}, ErrWorkflowAttemptUnconfirmed
	}
	if w.WorkflowID != string(id) || w.TaskID != created.TaskID || w.WorkspaceHash != hash ||
		w.PlanMode != workflow.TaskParallelBatchSecondModeV2 || w.ParallelV2 != nil || w.ParallelBatchV1 != nil || w.ParallelBatchSecondV2 == nil ||
		w.TaskState != string(view.State) || w.Definition == nil || *w.Definition != created.Definition ||
		w.HostLaunch == nil || *w.HostLaunch != created.HostLaunch || w.ConfigFingerprint != created.BaseConfigFingerprint ||
		w.PlanSHA256 != created.ReviewedPlanDigest || w.Authorization != created.AuthorizationSource ||
		w.ParallelBatchSecondV2.ExecutionDigest != created.ExecutionDigest ||
		!reflect.DeepEqual(w.ParallelBatchSecondV2.Batch, created.Batch) {
		return WorkflowStatusView{}, ErrStateCorrupt
	}
	if w.Sequence != uint64(len(events)) || w.ParallelBatchSecondV2.HeadHash != events[len(events)-1].EventHash {
		return WorkflowStatusView{}, ErrWorkflowAttemptUnconfirmed
	}
	if view.Revision == 4 && (len(events) != 17 || !w.Finished || w.FinishState != workflow.RunStateCompleted || w.Verification == nil) {
		return WorkflowStatusView{}, ErrStateCorrupt
	}
	if len(events) == 1 {
		// 首条 Created 没有任何领取、Run、验证或人工决定，只显示已挂接的预定根。
		b := w.ParallelBatchSecondV2
		ids := []string{"research-a", "research-b", "worker", "program", "review", "accept"}
		if w.Phase != "batch_second_attached" || w.ResumeIndex != -1 || w.Finished || w.Paused ||
			w.Verification != nil || w.PendingApproval != nil || w.PendingReconcile != nil || len(w.RequiresReconcile) != 0 ||
			!slices.Equal(b.ReadyNodes, ids[:2]) || len(b.ActiveNodes) != 0 || len(b.Nodes) != len(ids) ||
			b.VerificationDigest != "" || b.ResearchProvenanceDigest != "" || b.WorkspaceObservation != "" {
			return WorkflowStatusView{}, ErrStateCorrupt
		}
		for i, n := range b.Nodes {
			if !reflect.DeepEqual(n, TaskParallelNodeStatusV2{StepID: ids[i], State: workflow.TaskParallelPendingV2}) {
				return WorkflowStatusView{}, ErrStateCorrupt
			}
		}
	}
	return *w, nil
}

// readTaskParallelBatchSecondDirectStatusV2 核 schema4 原哈希链、真实 Task、来源与已有专属投影。
// rev2 有 Created 仍是未确认；实际活动或完成须经专属真实投影及完成证据冷核，不推断声明状态。
func readTaskParallelBatchSecondDirectStatusV2(ctx context.Context, scope TaskScope, hash string, id workflow.ID, events []workflow.Event) (WorkflowStatusView, error) {
	preflight := taskParallelBatchSecondStatusUnavailableV2(id, hash, events)
	if !errors.Is(preflight, ErrWorkflowAttemptUnconfirmed) {
		return WorkflowStatusView{}, preflight
	}
	var created workflow.TaskParallelBatchSecondCreatedPayloadV2
	if json.Unmarshal(events[0].Payload, &created) != nil || !WorkflowDefinitionID(created.TaskID).Valid() {
		return WorkflowStatusView{}, ErrStateCorrupt
	}
	resolved, taskHash, err := scope.resolve()
	if err != nil {
		return WorkflowStatusView{}, err
	}
	if taskHash != hash {
		return WorkflowStatusView{}, ErrStateCorrupt
	}
	scope = resolved
	tasks, err := tasksqlite.Open(ctx, scope.databasePath(hash), true)
	if err != nil {
		return WorkflowStatusView{}, taskParallelBatchSecondDirectReadErrorV2(err)
	}
	current, assignments, readErr := tasks.Read(ctx, TaskID(created.TaskID))
	if err := errors.Join(readErr, tasks.Close()); err != nil {
		if errors.Is(err, sql.ErrNoRows) || errors.Is(err, os.ErrNotExist) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return WorkflowStatusView{}, taskParallelBatchSecondDirectReadErrorV2(err)
		}
		// 直接读取的 schema/身份错误不是已确认的未执行状态。
		return WorkflowStatusView{}, errors.Join(ErrStateCorrupt, err)
	}
	if err := taskParallelBatchSecondDirectTaskRoleV2(id, hash, created, current, assignments); err != nil {
		return WorkflowStatusView{}, err
	}
	if current.Revision == 2 {
		// 原准备不能投影；先重核真实历史及原制品，勿掩盖损坏。
		frozen, err := readGoalParallelBatchSecondFrozenArtifactsV2(ctx, scope.StateDir, hash, current)
		if err != nil {
			return WorkflowStatusView{}, taskParallelBatchSecondDirectReadErrorV2(err)
		}
		read, err := readTaskParallelBatchSecondCreationV2(ctx, scope.StateDir, hash, current, frozen)
		if err != nil {
			return WorkflowStatusView{}, taskParallelBatchSecondDirectReadErrorV2(err)
		}
		if read.Snapshot == nil || read.Snapshot.HeadSeq != uint64(len(events)) || read.Snapshot.HeadHash != events[len(events)-1].EventHash {
			return WorkflowStatusView{}, ErrWorkflowAttemptUnconfirmed
		}
		return WorkflowStatusView{}, ErrWorkflowAttemptUnconfirmed
	}
	// 同一已核 Task 快照投影，无普通分配；后续专属真实投影仍可拒未确认尝试。
	view, err := projectTaskView(ctx, current, assignments, nil, scope.StateDir, hash)
	if err != nil {
		return WorkflowStatusView{}, taskParallelBatchSecondDirectReadErrorV2(err)
	}
	if !reflect.DeepEqual(view.Task, current) || len(view.Assignments) != 0 {
		return WorkflowStatusView{}, ErrStateCorrupt
	}
	return taskParallelBatchSecondDirectProjectedStatusV2(id, hash, events, created, view)
}

// workflowViewFromSnapshot 把链重放投影转换为对外只读状态视图；本函数不做
// 任何 IO，供只读查询与执行入口渲染同一口径。
func workflowViewFromSnapshot(snapshot *workflow.Snapshot) WorkflowStatusView {
	view := WorkflowStatusView{
		WorkflowID:        string(snapshot.WorkflowID),
		TaskID:            snapshot.TaskID,
		HostLaunch:        snapshot.HostLaunch,
		WorkspaceHash:     snapshot.WorkspaceHash,
		ConfigFingerprint: snapshot.ConfigFingerprint,
		PlanSHA256:        snapshot.PlanSHA256,
		Authorization:     snapshot.AuthorizationSource,
		CreatedAt:         snapshot.CreatedAt,
		Finished:          snapshot.Finished,
		FinishState:       snapshot.FinishState,
		Definition:        snapshot.Definition,
		SessionID:         snapshot.SessionID,
		ResumeIndex:       snapshot.ResumeIndex,
		RequiresReconcile: snapshot.RequiresReconcile,
		Steps:             make([]WorkflowStepView, len(snapshot.Steps)),
	}
	for index, step := range snapshot.Steps {
		view.Steps[index] = WorkflowStepView{
			ID:         step.ID,
			Index:      step.Index,
			Kind:       snapshot.Kinds[step.ID],
			State:      string(step.State),
			Input:      step.Input,
			Output:     step.Output,
			ErrorClass: step.ErrorClass,
			StartedAt:  step.StartedAt,
			EndedAt:    step.EndedAt,
		}
		if snapshot.Definition != nil {
			view.Steps[index].RunID = domain.RunID(snapshot.StepRuns[step.ID])
			view.Steps[index].Attempts = snapshot.Attempts[step.ID]
		}
	}
	return view
}
