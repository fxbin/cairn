// [INPUT]: 旧目标交接和操作者明确选择的替换后缀或下一批缺项计划。
// [OUTPUT]: 保留已核验前缀的冻结清单；普通重排保持范围，整批验收后可显式补入未覆盖标准。
// [POS]: 只读规划，不写任务和工作流，不变更审批，不绕开待对账工作。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"fmt"
	"slices"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
)

// ReplanGoalSequence 从可重验的旧交接显式替换未完成后缀，保留已验收及正在处理的原记录。
func (service Service) ReplanGoalSequence(ctx context.Context, scope TaskScope, previous []byte, replacement []GoalSequenceItem) (GoalHandoff, error) {
	return service.reviseGoalSequence(ctx, scope, previous, replacement, false)
}

// ExtendAcceptedGoalSequence 仅在原清单逐项验收后，为同一目标修订中尚未列入的标准追加待审计划。
func (service Service) ExtendAcceptedGoalSequence(ctx context.Context, scope TaskScope, previous []byte, additions []GoalSequenceItem) (GoalHandoff, error) {
	return service.reviseGoalSequence(ctx, scope, previous, additions, true)
}

// reviseGoalSequence 共用交接重核、变更项准入及输出复核；追加模式不得替换任何已有任务。
func (service Service) reviseGoalSequence(ctx context.Context, scope TaskScope, previous []byte, replacement []GoalSequenceItem, extendAccepted bool) (GoalHandoff, error) {
	if len(replacement) == 0 || len(replacement) > goalNextMaxCandidates {
		return GoalHandoff{}, fmt.Errorf("%w: a nonempty bounded suffix is required", ErrTaskConflict)
	}
	scan, err := service.scanGoalHandoff(ctx, scope, previous)
	if err != nil {
		return GoalHandoff{}, err
	}
	reviewed, old := scan.preview, scan.candidates
	prefix := reviewed.AcceptedPrefix
	if prefix+len(replacement) > goalNextMaxCandidates {
		return GoalHandoff{}, fmt.Errorf("%w: resulting sequence exceeds %d items", ErrTaskConflict, goalNextMaxCandidates)
	}
	if extendAccepted {
		if reviewed.Status != goalNextListAccepted {
			return GoalHandoff{}, fmt.Errorf("%w: extension requires every listed task to be accepted", ErrTaskConflict)
		}
		coverage, err := service.goalCriteriaFromProgress(ctx, scope, projectGoalProgress(scan))
		if err != nil {
			return GoalHandoff{}, err
		}
		for _, item := range replacement {
			missing := slices.ContainsFunc(coverage.Criteria, func(row GoalCriterionCoverage) bool {
				return row.CriterionID == item.CriterionID && row.Uncovered
			})
			if !missing {
				return GoalHandoff{}, fmt.Errorf("%w: extension requires an uncovered criterion of the same goal revision", ErrTaskConflict)
			}
		}
	} else if prefix == reviewed.Total {
		return GoalHandoff{}, fmt.Errorf("%w: no editable suffix", ErrTaskConflict)
	}
	suffix, err := service.BuildGoalSequence(ctx, scope, reviewed.GoalTaskID, reviewed.GoalRevision, replacement)
	if err != nil {
		return GoalHandoff{}, err
	}
	var manifest GoalSequenceManifest
	manifest.Candidates = append(slices.Clone(old[:prefix]), suffix.Candidates...)
	if slices.Equal(old, manifest.Candidates) {
		return GoalHandoff{}, fmt.Errorf("%w: replacement did not change the sequence", ErrTaskConflict)
	}
	if !extendAccepted && !sameGoalSequenceCriteria(old, manifest.Candidates) {
		return GoalHandoff{}, fmt.Errorf("%w: replanning must preserve exactly the original goal criterion coverage", ErrTaskConflict)
	}
	raw, err := canonicaljson.Marshal(manifest)
	if err != nil {
		return GoalHandoff{}, err
	}
	result, err := service.ExportGoalHandoff(ctx, scope, reviewed.GoalTaskID, reviewed.GoalRevision, raw)
	if err != nil {
		return GoalHandoff{}, err
	}
	// 扫描只看至首个未完项；这里另行核对旧后缀中每项，不能跳过稍后已有绑定的任务。
	if err := service.checkGoalReplanSuffix(ctx, scope, reviewed, old[prefix:], suffix.Candidates); err != nil {
		return GoalHandoff{}, err
	}
	current, err := service.ResumeGoalHandoff(ctx, scope, previous)
	if err != nil {
		return GoalHandoff{}, err
	}
	if current != reviewed || result.Checkpoint.AcceptedPrefix != prefix {
		return GoalHandoff{}, fmt.Errorf("%w: goal sequence evidence changed during replanning", ErrTaskConflict)
	}
	return result, nil
}

// checkGoalReplanSuffix 要求不可移动的旧任务保留原位置与原锚；新选择只能是未启动的本地任务。
func (service Service) checkGoalReplanSuffix(ctx context.Context, scope TaskScope, reviewed GoalNextTaskPreview, old, replacement []goalNextCandidate) error {
	locked := make(map[TaskID]bool, len(old))
	for index, item := range old {
		view, err := service.GetTask(ctx, scope, item.TaskID)
		if err != nil {
			return err
		}
		if view.Definition.IssueSource != nil {
			return fmt.Errorf("%w: replanning requires a local goal sequence", ErrTaskConflict)
		}
		// 当前实例只记录了创建事件时，首派发仍钉住原清单；即使只替换后面的任务也会改变摘要。
		b, wf := view.WorkflowBinding, view.Workflow
		if index == 0 && view.ID == reviewed.TaskID && b != nil && b.Attached && b.GoalSequenceDigest == reviewed.SequenceDigest &&
			wf != nil && wf.WorkflowID == b.WorkflowID && wf.Sequence == goalFirstDispatchSequence {
			return fmt.Errorf("%w: current task %s is attached before first dispatch; keep the original goal handoff and retry replanning after this item is accepted", ErrTaskConflict, view.ID)
		}
		if !goalReplanLocked(view) {
			continue
		}
		if index >= len(replacement) || replacement[index] != item {
			return fmt.Errorf("%w: bound, assigned or completed suffix item %d cannot be changed or moved", ErrTaskConflict, index+1)
		}
		locked[item.TaskID] = true
	}
	for _, item := range replacement {
		if locked[item.TaskID] {
			continue
		}
		view, err := service.GetTask(ctx, scope, item.TaskID)
		if err != nil {
			return err
		}
		if view.State != task.Active || goalReplanLocked(view) || view.Definition.IssueSource != nil ||
			view.Revision != item.Plan.TaskRevision {
			return fmt.Errorf("%w: replacement requires an exact unstarted local plan", ErrTaskConflict)
		}
	}
	return nil
}

// goalReplanLocked 不将绑定、分配或已验收记录误当成可删去的规划建议。
func goalReplanLocked(view TaskView) bool {
	return view.State == task.Completed || view.Completion != nil || view.WorkflowBinding != nil ||
		view.Workflow != nil || len(view.Assignments) != 0
}

// sameGoalSequenceCriteria 保持原清单的标准覆盖集合，不声称补齐未列入的目标标准。
func sameGoalSequenceCriteria(old, replacement []goalNextCandidate) bool {
	coverage := make(map[string]bool, len(old))
	for _, item := range old {
		coverage[item.CriterionID] = true
	}
	seen := make(map[string]bool, len(coverage))
	for _, item := range replacement {
		if !coverage[item.CriterionID] {
			return false
		}
		seen[item.CriterionID] = true
	}
	return len(seen) == len(coverage)
}
