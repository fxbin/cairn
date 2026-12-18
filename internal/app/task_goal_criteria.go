// [INPUT]: 显式本地目标的精确修订、按顺序列出的已有子任务和计划锚点。
// [OUTPUT]: 目标每项标准在清单中的覆盖情况，以及已有顺序核验下的子任务计数。
// [POS]: 复用只读顺序核验；绑定由操作者声明，不能验收目标或启动任务。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/capabilities/task"
)

// GoalCriterionCoverage 区分清单缺项和扫描已验收的子任务，不对目标标准给出通过结论。
type GoalCriterionCoverage struct {
	CriterionID  string `json:"criterion_id"`
	Statement    string `json:"statement"`
	Listed       int    `json:"listed"`
	Accepted     int    `json:"verified_accepted"`
	Pending      int    `json:"pending_in_view"`
	ReviewNeeded int    `json:"review_required"`
	Blocked      int    `json:"blocked"`
	NotEvaluated int    `json:"not_evaluated"`
	Uncovered    bool   `json:"uncovered"`
}

// GoalCriteriaView 按目标标准原顺序返回覆盖清单；它只是子任务证据的投影。
type GoalCriteriaView struct {
	GoalTaskID        TaskID                  `json:"goal_task_id"`
	GoalRevision      uint64                  `json:"goal_revision"`
	SequenceVersion   int                     `json:"sequence_version"`
	SequenceDigest    string                  `json:"sequence_digest"`
	UncoveredCriteria int                     `json:"uncovered_criteria"`
	Criteria          []GoalCriterionCoverage `json:"criteria"`
	ReviewOnly        bool                    `json:"review_only"`
}

// ReadGoalCriteria 只扫描一次有序清单，再按同一目标修订补齐没有列入清单的标准。
func (service Service) ReadGoalCriteria(ctx context.Context, scope TaskScope, goalID TaskID, revision uint64, raw []byte) (GoalCriteriaView, error) {
	if scope.Workspace == "" || scope.StateDir == "" {
		return GoalCriteriaView{}, fmt.Errorf("%w: explicit workspace and state directory are required", ErrTaskConflict)
	}
	progress, err := service.ReadGoalProgress(ctx, scope, goalID, revision, raw, nil)
	if err != nil {
		return GoalCriteriaView{}, err
	}
	goal, err := service.GetTask(ctx, scope, goalID)
	if err != nil {
		return GoalCriteriaView{}, err
	}
	if goal.Revision != revision || goal.State != task.Active || goal.Definition.IssueSource != nil {
		return GoalCriteriaView{}, ErrTaskConflict
	}
	acceptance, structured, err := goal.Definition.Contract()
	if err != nil {
		return GoalCriteriaView{}, err
	}
	if !structured {
		return GoalCriteriaView{}, ErrTaskConflict
	}

	result := GoalCriteriaView{
		GoalTaskID: goalID, GoalRevision: revision, SequenceVersion: progress.Preview.SequenceVersion,
		SequenceDigest: progress.Preview.SequenceDigest, Criteria: make([]GoalCriterionCoverage, 0, len(acceptance.Criteria)),
		ReviewOnly: true,
	}
	byID := make(map[string]int, len(acceptance.Criteria))
	for _, criterion := range acceptance.Criteria {
		byID[criterion.ID] = len(result.Criteria)
		result.Criteria = append(result.Criteria, GoalCriterionCoverage{CriterionID: criterion.ID, Statement: criterion.Statement})
	}
	if err := countGoalCriteriaItems(&result, byID, progress.Items); err != nil {
		return GoalCriteriaView{}, err
	}
	return result, nil
}

// countGoalCriteriaItems 只统计已经投影的子任务状态；后续未读取项保持“未核验”。
func countGoalCriteriaItems(view *GoalCriteriaView, byID map[string]int, items []GoalProgressItem) error {
	for _, item := range items {
		index, ok := byID[item.CriterionID]
		if !ok {
			return ErrStateCorrupt
		}
		row := &view.Criteria[index]
		row.Listed++
		switch item.Status {
		case "accepted":
			row.Accepted++
		case goalNextReview:
			row.ReviewNeeded++
		case goalNextBlocked:
			row.Blocked++
		case "not_evaluated":
			row.NotEvaluated++
		default:
			return ErrStateCorrupt
		}
	}
	for i := range view.Criteria {
		row := &view.Criteria[i]
		row.Pending = row.Listed - row.Accepted
		row.Uncovered = row.Listed == 0
		if row.Uncovered {
			view.UncoveredCriteria++
		}
	}
	return nil
}
