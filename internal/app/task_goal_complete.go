// [INPUT]: 原工作区交接、操作者确认的清单摘要及显式继续或验收请求。
// [OUTPUT]: 只推进已起跑的同一工作流或显式验收当前项，不启动下一项。
// [POS]: 在工作区锁内共用顺序与计划核查，复用原有前台执行和验收边界。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/domain"
)

// CompleteGoalTask 将显式单项验收限定在已核对的清单及当前阻塞位置。
// 工作流通过只是前提；命令仍要求准确任务版本和独立审查运行，不会批准工作流。
func (service Service) CompleteGoalTask(ctx context.Context, scope TaskScope, id TaskID, revision uint64, runID domain.RunID, handoff []byte, sequenceDigest string) (Task, error) {
	if scope.Workspace == "" || scope.StateDir == "" || !validIssueDigest(sequenceDigest) {
		return Task{}, fmt.Errorf("%w: explicit workspace, state directory and reviewed goal sequence required", ErrTaskConflict)
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return Task{}, err
	}
	return service.changeTask(ctx, scope, id, revision, func(view *TaskView) error {
		if err := service.checkActiveGoalWorkflow(ctx, scope, hash, *view, handoff, sequenceDigest); err != nil {
			return err
		}
		if err := view.requireSettledAssignments(); err != nil {
			return err
		}
		return completeTaskFromWorkflow(scope, view, runID)
	})
}

// ContinueGoalTaskWorkflow 只继续当前清单项已经起跑的原实例，不创建绑定，不借交接授予首次启动权限。
func (service Service) ContinueGoalTaskWorkflow(ctx context.Context, scope TaskScope, id TaskID, handoff []byte, sequenceDigest string, sink EventSink) (TaskView, error) {
	if scope.Workspace == "" || scope.StateDir == "" || !validIssueDigest(sequenceDigest) {
		return TaskView{}, fmt.Errorf("%w: explicit workspace, state directory and reviewed goal sequence required", ErrTaskConflict)
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return TaskView{}, err
	}
	view, err := service.readStartedGoalWorkflow(ctx, scope, hash, id, handoff, sequenceDigest)
	if err != nil {
		return TaskView{}, err
	}
	return service.driveTaskWorkflow(ctx, scope, view, sink)
}

// readStartedGoalWorkflow 在既有工作区锁内核对目标、当前任务与原始 Worker 的真实运行锚点；退出锁后才进入执行器。
func (service Service) readStartedGoalWorkflow(ctx context.Context, scope TaskScope, hash string, id TaskID, handoff []byte, sequenceDigest string) (TaskView, error) {
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return TaskView{}, err
	}
	defer lease.Release()
	view, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return TaskView{}, err
	}
	if err := service.checkActiveGoalWorkflow(ctx, scope, hash, view, handoff, sequenceDigest); err != nil {
		return TaskView{}, err
	}
	if view.WorkflowBinding.ConfigFingerprint != scope.Config.Fingerprint() {
		return TaskView{}, ErrConfigDrift
	}
	wf := view.Workflow
	if wf != nil && !wf.Finished && len(wf.Steps) > workflowVerificationWorker {
		worker := wf.Steps[workflowVerificationWorker]
		if worker.ID == taskWorkerStepID && worker.RunID != "" && worker.RunPhase != "" && worker.RunPhase != "binding_unconfirmed" {
			return view, nil
		}
	}
	return TaskView{}, fmt.Errorf("%w: goal continuation requires an unfinished workflow with a confirmed worker run; inspect the task before proceeding", ErrTaskConflict)
}

// checkActiveGoalWorkflow 在调用方持有的工作区锁中重核精确清单、当前项和已挂接的一次性审阅计划。
func (service Service) checkActiveGoalWorkflow(ctx context.Context, scope TaskScope, hash string, view TaskView, handoff []byte, sequenceDigest string) error {
	scan, err := service.scanGoalHandoff(ctx, scope, handoff)
	if err != nil {
		return err
	}
	next := scan.preview
	if next.SequenceDigest != sequenceDigest || next.Status != goalNextBlocked || next.TaskID != view.ID {
		return fmt.Errorf("%w: selected task is not the current blocked item in the confirmed sequence", ErrTaskConflict)
	}
	b := view.WorkflowBinding
	if view.State != task.Active || view.Definition.IssueSource != nil || b == nil || !b.Attached || b.RecurringSeriesID != "" || b.DefinitionID != string(taskPlanDefinitionID(view.ID)) {
		return fmt.Errorf("%w: an attached reviewed local task plan is required", ErrTaskConflict)
	}
	matched, err := checkGoalCandidatePlan(view, scan.candidates[next.AcceptedPrefix].Plan, scope.StateDir, hash)
	if err != nil {
		return err
	}
	if !matched {
		return fmt.Errorf("%w: task plan does not match the goal sequence", ErrTaskConflict)
	}
	return nil
}
