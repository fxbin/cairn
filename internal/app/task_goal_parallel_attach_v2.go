// [INPUT]: 原实际 Host 控制身份、精确 V2 交接、已准备的 Task/定义/配置/预算及当前工作区。
// [OUTPUT]: 确认专属 V2 创建事件后一次 Task 挂接 CAS；不领取、派发或恢复任何 Run。
// [POS]: 在原工作区写锁内重验全部身份；创建与 Task 库间不宣称原子性，中断必须冷查且绝不补挂或重试。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/fxbin/cairn/internal/capabilities/task"
	tasksqlite "github.com/fxbin/cairn/internal/capabilities/task/sqlite"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/runtime/artifact"
)

// requireTaskParallelInstanceAbsentV2 只接受专属存储明确回答没有实例；已创建但未挂接、
// 旧事件冲突、损坏或无法确认都不能借下一次 Host 启动补挂。计划索引所在库必须存在。
func requireTaskParallelInstanceAbsentV2(ctx context.Context, scope TaskScope, hash string, current TaskView, definition WorkflowDefinition) error {
	b := current.WorkflowBinding
	if b == nil || b.PlanMode != workflow.TaskParallelPlanMode || b.Attached || !workflow.IsTaskParallelWorkflowIDV2(workflow.ID(b.WorkflowID)) {
		return ErrTaskConflict
	}
	ref := taskWorkflowDefinitionRef(*b)
	if definition.ID != ref.ID || definition.Revision != ref.Revision || definition.WorkspaceHash != hash {
		return ErrTaskConflict
	}
	artifacts := artifact.Store{Root: manifestArtifactRoot(scope.StateDir, hash)}
	body, err := artifacts.OpenBounded(ref.Artifact, workflow.MaxDefinitionArtifactBytes)
	if err != nil {
		return err
	}
	if int64(len(body)) != ref.Artifact.Bytes {
		return ErrStateCorrupt
	}
	store, err := openWorkflowStoreReadOnly(scope.StateDir, hash)
	if err != nil {
		return err
	}
	defer store.Close()
	_, err = store.ReadTaskParallelV2(ctx, workflow.ID(b.WorkflowID), body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("task parallel V2 original instance could not be confirmed absent; inspect exact history, do not retry: %w", err)
	}
	return fmt.Errorf("%w: task parallel V2 instance already exists; inspect original creation, do not attach or dispatch again", ErrTaskConflict)
}

// checkPreparedGoalTaskParallelExecutionV2 核对原准备关系和每个真实执行配置的准入。
// Preview 可只读调用；实际挂接必须在同原工作区锁内再次重验，不使用旧线性执行器。
func checkPreparedGoalTaskParallelExecutionV2(ctx context.Context, scope TaskScope, hash string, current TaskView, plan TaskPlanReviewAnchor, sequenceDigest string) (WorkflowDefinition, WorkflowDefinitionRef, error) {
	if err := ctx.Err(); err != nil {
		return WorkflowDefinition{}, WorkflowDefinitionRef{}, err
	}
	if err := checkUnattachedGoalParallelBindingV2(scope, hash, current, plan, sequenceDigest); err != nil {
		return WorkflowDefinition{}, WorkflowDefinitionRef{}, err
	}
	ref := taskWorkflowDefinitionRef(*current.WorkflowBinding)
	definition, err := readWorkflowDefinitionArtifact(scope.StateDir, hash, ref)
	if err != nil {
		return WorkflowDefinition{}, WorkflowDefinitionRef{}, err
	}
	if err := validateTaskWorkflowDefinition(current.Task, &definition); err != nil {
		return WorkflowDefinition{}, WorkflowDefinitionRef{}, err
	}
	if err := definition.ValidateTaskParallelV2(); err != nil {
		return WorkflowDefinition{}, WorkflowDefinitionRef{}, err
	}
	if err := validateHookConfiguration(scope.Config); err != nil {
		return WorkflowDefinition{}, WorkflowDefinitionRef{}, err
	}
	if err := requireIsolatedVerificationState(scope.Workspace, scope.StateDir); err != nil {
		return WorkflowDefinition{}, WorkflowDefinitionRef{}, err
	}
	for _, node := range definition.Nodes {
		if node.Kind == workflow.StepKindAccept {
			continue
		}
		cfg, err := taskParallelNodeConfigV2(scope.Config, definition, node)
		if err != nil {
			return WorkflowDefinition{}, WorkflowDefinitionRef{}, err
		}
		if node.Kind == workflow.StepKindExecute || node.Kind == workflow.StepKindReview {
			if cfg.Provider.Admission != config.ProviderAdmissionRequired {
				return WorkflowDefinition{}, WorkflowDefinitionRef{}, ErrTaskTransition
			}
			if err := enforceAdmissionGate(scope.StateDir, hash, cfg); err != nil {
				return WorkflowDefinition{}, WorkflowDefinitionRef{}, err
			}
		}
	}
	if err := requireTaskParallelInstanceAbsentV2(ctx, scope, hash, current, definition); err != nil {
		return WorkflowDefinition{}, WorkflowDefinitionRef{}, err
	}
	return definition, ref, nil
}

// checkGoalParallelHostSelectionV2 核对实际借用的控制根和原选择，不能用另一个 Host 的来源摘要。
func checkGoalParallelHostSelectionV2(ctx context.Context, scope TaskScope, id TaskID, options PreparedTaskFirstStartOptions, gate *RuntimeHostParallelV2ClaimGate) error {
	if gate == nil || gate.scope.Workspace != scope.Workspace || gate.scope.StateDir != scope.StateDir ||
		gate.selection != (RuntimeHostSelectedTask{Task: id, Revision: options.Revision, Workflow: string(options.WorkflowID), DefinitionRevision: options.DefinitionRevision}) {
		return ErrRuntimeHostParallelV2Control
	}
	launch := gate.LaunchRecord()
	if launch.PreparedRevision != options.Revision || !validIssueDigest(launch.LaunchSHA256) {
		return ErrRuntimeHostParallelV2Control
	}
	return gate.check(ctx)
}

// attachPreparedGoalTaskParallelV2 独立 V2 首启路径，只从原确认的未挂接绑定创建一次真实实例。
// 原 Task 写锁保护准备/目标选择及 CAS；Host stop 在专用检查与后续 claim gate 中失效关闭。
// 此函数不使用 wave claim gate 来假装跨库原子，也不执行模型。
func (service Service) attachPreparedGoalTaskParallelV2(ctx context.Context, scope TaskScope, id TaskID, options PreparedTaskFirstStartOptions, handoff []byte, goalSeq string, gate *RuntimeHostParallelV2ClaimGate, throughReview bool) (TaskView, error) {
	return service.attachPreparedGoalTaskParallelWithPilotV1(ctx, scope, id, options, handoff, goalSeq, gate, throughReview, nil)
}

func (service Service) attachPreparedGoalTaskParallelWithPilotV1(ctx context.Context, scope TaskScope, id TaskID, options PreparedTaskFirstStartOptions, handoff []byte, goalSeq string, gate *RuntimeHostParallelV2ClaimGate, throughReview bool, pilot *taskParallelModelPilotRuntimeV1) (TaskView, error) {
	if pilot != nil && throughReview {
		return TaskView{}, ErrTaskConflict
	}
	if options.Revision == 0 || options.WorkflowID == "" || options.DefinitionRevision == 0 || !validIssueDigest(goalSeq) ||
		len(handoff) == 0 || len(handoff) > GoalHandoffMaxBytes || options.recurringClaim != nil || options.goal != nil || options.manualHost || options.hostLaunchDigest != "" || options.fanoutRoots != nil {
		return TaskView{}, ErrTaskConflict
	}
	scope, hash, err := taskParallelScopeWithPilotV1(scope, pilot)
	if err != nil {
		return TaskView{}, err
	}
	if err := checkGoalParallelHostSelectionV2(ctx, scope, id, options, gate); err != nil {
		return TaskView{}, err
	}
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return TaskView{}, err
	}
	defer lease.Release()
	if err := checkGoalParallelHostSelectionV2(ctx, scope, id, options, gate); err != nil {
		return TaskView{}, err
	}
	scan, err := service.scanGoalParallelHandoffV2(ctx, scope, handoff)
	if err != nil {
		return TaskView{}, err
	}
	next := scan.preview
	if next.SequenceVersion != goalParallelVersionV2 || next.Status != goalNextBlocked || next.TaskID != id || next.SequenceDigest != goalSeq || next.AcceptedPrefix < 0 || next.AcceptedPrefix >= len(scan.candidates) {
		return TaskView{}, ErrTaskConflict
	}
	anchor := scan.candidates[next.AcceptedPrefix].Plan
	store, err := tasksqlite.Open(ctx, scope.databasePath(hash), false)
	if err != nil {
		return TaskView{}, err
	}
	defer store.Close()
	current, err := readTaskView(ctx, store, scope.StateDir, hash, id)
	if err != nil {
		return TaskView{}, err
	}
	if current.Revision != options.Revision || current.WorkflowBinding == nil || current.WorkflowBinding.WorkflowID != string(options.WorkflowID) || current.WorkflowBinding.DefinitionRevision != options.DefinitionRevision || current.State != task.Active || current.Completion != nil {
		return current, ErrTaskConflict
	}
	definition, ref, err := checkPreparedGoalTaskParallelExecutionV2(ctx, scope, hash, current, anchor, goalSeq)
	if err != nil {
		return current, err
	}
	if err := checkGoalParallelHostSelectionV2(ctx, scope, id, options, gate); err != nil {
		return current, err
	}
	if throughReview {
		if err := requireTaskParallelFixtureMarkerAbsentV2(scope); err != nil {
			return current, err
		}
	}
	if pilot != nil {
		if err := pilot.checkLocked(scope, hash, current.Task, definition, ref, goalSeq, handoff, false); err != nil {
			return current, err
		}
	}
	// 专属 Store 从 genesis head 追加并独立冷读 V2 创建事件；失败或不明确时绝不继续 Task CAS。
	if err := createTaskParallelInstanceWithPilotV1(ctx, scope, current.Task, definition, ref, next.GoalTaskID, next.GoalRevision, goalSeq, gate, pilot); err != nil {
		return current, fmt.Errorf("task parallel V2 creation failed or unconfirmed; inspect exact history, do not retry: %w", err)
	}
	if err := checkGoalParallelHostSelectionV2(ctx, scope, id, options, gate); err != nil {
		return current, fmt.Errorf("task parallel V2 created but not attached; inspect original creation, do not resume: %w", err)
	}
	if current.WorkflowBinding.PreparedGoalSequenceDigest != goalSeq || current.WorkflowBinding.GoalSequenceDigest != "" {
		return current, ErrTaskConflict
	}
	if err := current.AttachWorkflow(); err != nil {
		return current, fmt.Errorf("task parallel V2 created but not attached; inspect original creation: %w", err)
	}
	// 原 Task.Attach 与已确认 Goal 摘要同次 CAS；只有已挂接的 Task 才能领取下一波。
	current.WorkflowBinding.GoalSequenceDigest = goalSeq
	if err := commitTaskWorkflowBinding(ctx, store, &current.Task); err != nil {
		return TaskView{}, fmt.Errorf("task parallel V2 attachment unconfirmed; inspect original Task and creation, do not retry: %w", err)
	}
	attached, err := readTaskView(ctx, store, scope.StateDir, hash, id)
	if err != nil {
		return TaskView{}, fmt.Errorf("task parallel V2 attachment may be committed; inspect original Task and creation: %w", err)
	}
	if attached.ID != id || attached.WorkspaceHash != hash || attached.Revision != options.Revision+1 || attached.WorkflowBinding == nil ||
		*attached.WorkflowBinding != *current.WorkflowBinding || !attached.WorkflowBinding.Attached || attached.WorkflowBinding.GoalSequenceDigest != goalSeq ||
		attached.WorkflowBinding.PreparedGoalSequenceDigest != goalSeq || attached.Workflow == nil || attached.Workflow.Sequence != 1 ||
		attached.Workflow.WorkflowID != attached.WorkflowBinding.WorkflowID || attached.Workflow.TaskID != string(id) || attached.Workflow.WorkspaceHash != hash ||
		attached.Workflow.ConfigFingerprint != attached.WorkflowBinding.ConfigFingerprint || attached.Workflow.Authorization != workflow.TaskWorkflowAuthorization ||
		attached.Workflow.Definition == nil || *attached.Workflow.Definition != ref || attached.Workflow.HostLaunch == nil || *attached.Workflow.HostLaunch != gate.LaunchRecord() {
		return attached, fmt.Errorf("%w: task parallel V2 cold attachment does not match original created event", ErrStateCorrupt)
	}
	if err := checkGoalParallelHostSelectionV2(ctx, scope, id, options, gate); err != nil {
		return attached, fmt.Errorf("task parallel V2 attached without claim; inspect original history, do not dispatch: %w", err)
	}
	return attached, nil
}
