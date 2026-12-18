// [INPUT]: 原工作区目标交接、操作者确认的清单摘要及单任务验收三元组。
// [OUTPUT]: 显式验收当前一项的任务记录；不验收目标或启动后续任务。
// [POS]: 只在既有任务写锁与提交路径内核验目标前缀、工作流证据和确切计划。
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
		scan, err := service.scanGoalHandoff(ctx, scope, handoff)
		if err != nil {
			return err
		}
		next := scan.preview
		if next.SequenceDigest != sequenceDigest || next.Status != goalNextBlocked || next.TaskID != id {
			return fmt.Errorf("%w: selected task is not the current blocked item in the confirmed sequence", ErrTaskConflict)
		}
		b := view.WorkflowBinding
		if view.State != task.Active || view.Definition.IssueSource != nil || b == nil || !b.Attached || b.RecurringSeriesID != "" || b.DefinitionID != string(taskPlanDefinitionID(id)) {
			return fmt.Errorf("%w: an attached reviewed local task plan is required", ErrTaskConflict)
		}
		if err := view.requireSettledAssignments(); err != nil {
			return err
		}
		if err := completeTaskFromWorkflow(scope, view, runID); err != nil {
			return err
		}
		// 此时仅更改内存视图。与顺序预览共用相同的已验收计划核验，失败不会提交。
		matched, err := checkAcceptedGoalCandidate(*view, scan.candidates[next.AcceptedPrefix].Plan, scope.StateDir, hash)
		if err != nil {
			return err
		}
		if !matched {
			return fmt.Errorf("%w: completed task plan does not match the goal sequence", ErrTaskConflict)
		}
		return nil
	})
}
