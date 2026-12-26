// [INPUT]: 冻结验收标准及已核对的目标进度。
// [OUTPUT]: 逐标准计数与必需标准缺口。
// [POS]: 不将清单覆盖等同于目标验收。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package goal

import (
	"errors"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/contract"
)

var errInvalidProgress = errors.New("invalid goal progress")

// CriterionCoverage 区分清单缺项和扫描已验收的子任务，不对目标标准给出通过结论。
type CriterionCoverage struct {
	CriterionID  string `json:"criterion_id"`
	Statement    string `json:"statement"`
	Required     bool   `json:"required"`
	Listed       int    `json:"listed"`
	Accepted     int    `json:"verified_accepted"`
	Pending      int    `json:"pending_in_view"`
	ReviewNeeded int    `json:"review_required"`
	Blocked      int    `json:"blocked"`
	NotEvaluated int    `json:"not_evaluated"`
	Uncovered    bool   `json:"uncovered"`
}

// CriteriaView 按目标标准原顺序返回覆盖清单；它只是子任务证据的投影。
type CriteriaView struct {
	GoalTaskID                task.ID             `json:"goal_task_id"`
	GoalRevision              uint64              `json:"goal_revision"`
	SequenceVersion           int                 `json:"sequence_version"`
	SequenceDigest            string              `json:"sequence_digest"`
	UncoveredCriteria         int                 `json:"uncovered_criteria"`
	UncoveredRequiredCriteria int                 `json:"uncovered_required_criteria"`
	Criteria                  []CriterionCoverage `json:"criteria"`
	ReviewOnly                bool                `json:"review_only"`
}

// Coverage 按原验收合同顺序累计已核事实，未知状态一律返回错误。
func Coverage(acceptance contract.AcceptanceContract, progress Progress) (CriteriaView, error) {
	goalID, revision := progress.Preview.GoalTaskID, progress.Preview.GoalRevision
	result := CriteriaView{
		GoalTaskID: goalID, GoalRevision: revision, SequenceVersion: progress.Preview.SequenceVersion,
		SequenceDigest: progress.Preview.SequenceDigest, Criteria: make([]CriterionCoverage, 0, len(acceptance.Criteria)),
		ReviewOnly: true,
	}
	byID := make(map[string]int, len(acceptance.Criteria))
	for _, criterion := range acceptance.Criteria {
		byID[criterion.ID] = len(result.Criteria)
		result.Criteria = append(result.Criteria, CriterionCoverage{CriterionID: criterion.ID, Statement: criterion.Statement, Required: criterion.Required})
	}
	if err := countGoalCriteriaItems(&result, byID, progress.Items); err != nil {
		return CriteriaView{}, err
	}
	return result, nil
}

// countGoalCriteriaItems 只统计已经投影的子任务状态；后续未读取项保持“未核验”。
func countGoalCriteriaItems(view *CriteriaView, byID map[string]int, items []Item) error {
	for _, item := range items {
		index, ok := byID[item.CriterionID]
		if !ok {
			return errInvalidProgress
		}
		row := &view.Criteria[index]
		row.Listed++
		switch item.Status {
		case "accepted":
			row.Accepted++
		case Review:
			row.ReviewNeeded++
		case Blocked:
			row.Blocked++
		case "not_evaluated":
			row.NotEvaluated++
		default:
			return errInvalidProgress
		}
	}
	for i := range view.Criteria {
		row := &view.Criteria[i]
		row.Pending = row.Listed - row.Accepted
		row.Uncovered = row.Listed == 0
		if row.Uncovered {
			view.UncoveredCriteria++
			if row.Required {
				view.UncoveredRequiredCriteria++
			}
		}
	}
	return nil
}
