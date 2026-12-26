// [INPUT]: 交接文件与操作者明确确认的清单摘要、子任务、计划摘要、配置指纹及可选前驱记忆审阅摘要。
// [OUTPUT]: 当前下一项的单任务绑定，或重新打开原交接后可供显式首启的参数；不创建 Run 或工作流实例。
// [POS]: 未挂接判定与目标进度共用；在既有工作区写锁中重验有序前缀后走已有单任务准备路径，不移动或自动运行下一项。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// GoalNextPreparation 是操作者从独立审阅中固定的选择；交接文件本身不能授予准备权限。
type GoalNextPreparation struct {
	TaskID             TaskID
	SequenceDigest     string
	PlanDigest         string
	ConfigFingerprint  string
	MemoryReviewDigest string
}

// PrepareGoalNextTask 只准备操作者指明且现在仍待审的那一项。
// 重复调用不会跳到其它任务，目标、前序及候选任何一方不再满足条件时拒绝准备。
func (service Service) PrepareGoalNextTask(ctx context.Context, scope TaskScope, handoff []byte, choice GoalNextPreparation) (TaskView, error) {
	return service.prepareGoalNextTask(ctx, scope, handoff, choice, nil)
}

// prepareGoalNextTask 续批专属领取在原工作区锁内复核，普通明确准备保持既有合同。
func (service Service) prepareGoalNextTask(ctx context.Context, scope TaskScope, handoff []byte, choice GoalNextPreparation, guard *goalContinuationGuardV1) (TaskView, error) {
	if !taskPlannerTextAllowed(string(choice.TaskID)) || !validIssueDigest(choice.SequenceDigest) || !validIssueDigest(choice.PlanDigest) {
		return TaskView{}, fmt.Errorf("%w: an explicit next task, sequence and reviewed plan are required", ErrTaskConflict)
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return TaskView{}, err
	}
	if choice.MemoryReviewDigest != "" {
		scope, hash, err = taskMemoryScope(scope)
		if err != nil {
			return TaskView{}, err
		}
	}
	if err := rejectResidentMiniMaxControlV1(scope.StateDir); err != nil {
		return TaskView{}, err
	}
	if choice.ConfigFingerprint == "" || choice.ConfigFingerprint != scope.Config.Fingerprint() {
		return TaskView{}, ErrConfigDrift
	}
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return TaskView{}, err
	}
	defer lease.Release()
	if err := rejectResidentMiniMaxControlV1(scope.StateDir); err != nil {
		return TaskView{}, err
	}
	if guard != nil {
		if err := guard.verifySelection(choice.TaskID, handoff, choice.SequenceDigest); err != nil {
			return TaskView{}, err
		}
		if choice.PlanDigest != guard.review.Admission.Anchor.Digest || choice.ConfigFingerprint != guard.review.Admission.ConfigFingerprint || choice.MemoryReviewDigest != "" {
			return TaskView{}, ErrTaskConflict
		}
	}
	if err := guard.verify(ctx, service, scope); err != nil {
		return TaskView{}, err
	}
	scan, err := service.scanGoalHandoff(ctx, scope, handoff)
	if err != nil {
		return TaskView{}, err
	}
	next := scan.preview
	if next.Status != goalNextReview || next.SequenceDigest != choice.SequenceDigest || next.TaskID != choice.TaskID {
		return TaskView{}, fmt.Errorf("%w: selected task is not the next reviewable item in the confirmed sequence", ErrTaskConflict)
	}
	plan := scan.candidates[next.AcceptedPrefix].Plan
	if plan.Digest != choice.PlanDigest {
		return TaskView{}, fmt.Errorf("%w: next task plan differs from the reviewed digest", ErrTaskConflict)
	}
	if choice.MemoryReviewDigest != "" {
		evaluated, err := readGoalMemoryEvaluation(ctx, scope, hash, scan)
		if err != nil {
			return TaskView{}, err
		}
		if evaluated.Digest != choice.MemoryReviewDigest {
			return TaskView{}, fmt.Errorf("%w: predecessor memory evidence no longer matches the reviewed digest", ErrTaskConflict)
		}
	}
	if err := guard.verify(ctx, service, scope); err != nil {
		return TaskView{}, err
	}
	if err := rejectResidentMiniMaxControlV1(scope.StateDir); err != nil {
		return TaskView{}, err
	}
	return service.prepareReviewedTaskWorkflowLocked(ctx, scope, hash, next.TaskID, plan, choice.ConfigFingerprint)
}

// PreparedGoalTaskLocation 返回同一工作区原绑定的首启参数。TaskRevision 总是准备后的修订，不是挂接后的修订。
type PreparedGoalTaskLocation struct {
	TaskID                 TaskID               `json:"task_id"`
	PlanMode               string               `json:"plan_mode,omitempty"`
	TaskRevision           uint64               `json:"task_revision"`
	WorkflowID             string               `json:"workflow_id"`
	SequenceDigest         string               `json:"sequence_digest"`
	Plan                   TaskPlanReviewAnchor `json:"plan"`
	ConfigFingerprint      string               `json:"config_fingerprint"`
	ReviewOnly             bool                 `json:"review_only"`
	AttachedBeforeDispatch bool                 `json:"attached_before_dispatch,omitempty"`
}

// LocatePreparedGoalNext 重核清单前缀后，只定位待挂接或已挂接但尚未首派发的原目标绑定。
// 不依赖原进程、上次输出或目录枚举；读取不代表可继续，实际启动仍由独立显式命令处理。
func (service Service) LocatePreparedGoalNext(ctx context.Context, scope TaskScope, handoff []byte) (PreparedGoalTaskLocation, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return PreparedGoalTaskLocation{}, err
	}
	scan, err := service.scanGoalHandoff(ctx, scope, handoff)
	if err != nil {
		return PreparedGoalTaskLocation{}, err
	}
	next := scan.preview
	if next.Status != goalNextBlocked {
		return PreparedGoalTaskLocation{}, fmt.Errorf("%w: no prepared binding at the next goal position", ErrTaskConflict)
	}
	current, err := service.GetTask(ctx, scope, next.TaskID)
	if err != nil {
		return PreparedGoalTaskLocation{}, err
	}
	if b := current.WorkflowBinding; b != nil && b.Attached {
		plan := scan.candidates[next.AcceptedPrefix].Plan
		// 首启命令绑定准备后的修订；挂接事件不能替操作者选择新修订。
		options := PreparedTaskFirstStartOptions{
			Revision: plan.TaskRevision + 1, WorkflowID: workflow.ID(b.WorkflowID), DefinitionRevision: plan.DefinitionRevision,
			goal: &firstStartGoalBinding{handoff: handoff, sequenceDigest: next.SequenceDigest},
		}
		if err := service.checkAttachedGoalFirstDispatch(ctx, scope, hash, current, options); err != nil {
			return PreparedGoalTaskLocation{}, err
		}
		return goalFirstStartLocation(current, scan, options.Revision), nil
	}
	return preparedGoalTaskLocation(scope, hash, scan, current)
}

// preparedGoalTaskLocation 复用冷定位与持锁首启的同一套绑定核验，不用前次定位结果代替当前事实。
func preparedGoalTaskLocation(scope TaskScope, hash string, scan goalSequenceScan, current TaskView) (PreparedGoalTaskLocation, error) {
	next := scan.preview
	if next.Status != goalNextBlocked || next.TaskID != current.ID {
		return PreparedGoalTaskLocation{}, fmt.Errorf("%w: task is not the current goal item", ErrTaskConflict)
	}
	if err := checkUnattachedGoalBinding(scope, hash, current, scan.candidates[next.AcceptedPrefix].Plan); err != nil {
		return PreparedGoalTaskLocation{}, err
	}
	return goalFirstStartLocation(current, scan, current.Revision), nil
}

// checkUnattachedGoalBinding 共用未挂接绑定的只读核验；用于冷定位与进度提示，不启动任务。
func checkUnattachedGoalBinding(scope TaskScope, hash string, current TaskView, plan TaskPlanReviewAnchor) error {
	b := current.WorkflowBinding
	if current.Definition.IssueSource != nil || current.State != task.Active || len(current.Assignments) != 0 ||
		current.Workflow != nil || b == nil || b.PlanMode != "" || b.PreparedGoalSequenceDigest != "" || b.Attached || b.RecurringSeriesID != "" ||
		b.DefinitionID != string(taskPlanDefinitionID(current.ID)) || b.AuthorizedRevision != plan.TaskRevision ||
		current.Revision-1 != b.AuthorizedRevision || b.DefinitionRevision != plan.DefinitionRevision || b.ReviewedPlanDigest != plan.Digest {
		return fmt.Errorf("%w: next goal item has no matching unattached reviewed binding", ErrTaskConflict)
	}
	if b.ConfigFingerprint != scope.Config.Fingerprint() {
		return ErrConfigDrift
	}
	definition, err := readWorkflowDefinitionArtifact(scope.StateDir, hash, taskWorkflowDefinitionRef(*b))
	if err != nil {
		return err
	}
	if err := validateDeliveryPlan(current.Task, &definition); err != nil {
		return err
	}
	return nil
}

// goalFirstStartLocation 只投影已核验的绑定，不保存授权或代替执行入口的持锁复查。
func goalFirstStartLocation(current TaskView, scan goalSequenceScan, revision uint64) PreparedGoalTaskLocation {
	b := current.WorkflowBinding
	return PreparedGoalTaskLocation{TaskID: current.ID, TaskRevision: revision, WorkflowID: b.WorkflowID,
		SequenceDigest: scan.preview.SequenceDigest, Plan: scan.candidates[scan.preview.AcceptedPrefix].Plan,
		ConfigFingerprint: b.ConfigFingerprint, ReviewOnly: true, AttachedBeforeDispatch: b.Attached}
}
