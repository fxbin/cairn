// [INPUT]: 交接文件与操作者明确确认的清单摘要、子任务、计划摘要及配置指纹。
// [OUTPUT]: 当前下一项已准备的单任务绑定；不创建 Run 或工作流实例。
// [POS]: 在既有工作区写锁中重验有序前缀后走已有单任务准备路径，不移动或自动运行下一项。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"fmt"
)

// GoalNextPreparation 是操作者从独立审阅中固定的选择；交接文件本身不能授予准备权限。
type GoalNextPreparation struct {
	TaskID            TaskID
	SequenceDigest    string
	PlanDigest        string
	ConfigFingerprint string
}

// PrepareGoalNextTask 只准备操作者指明且现在仍待审的那一项。
// 重复调用不会跳到其它任务，目标、前序及候选任何一方不再满足条件时拒绝准备。
func (service Service) PrepareGoalNextTask(ctx context.Context, scope TaskScope, handoff []byte, choice GoalNextPreparation) (TaskView, error) {
	if !taskPlannerTextAllowed(string(choice.TaskID)) || !validIssueDigest(choice.SequenceDigest) || !validIssueDigest(choice.PlanDigest) {
		return TaskView{}, fmt.Errorf("%w: an explicit next task, sequence and reviewed plan are required", ErrTaskConflict)
	}
	scope, hash, err := scope.resolve()
	if err != nil {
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
	return service.prepareReviewedTaskWorkflowLocked(ctx, scope, hash, next.TaskID, plan, choice.ConfigFingerprint)
}
