// [INPUT]: 显式本地目标修订及有序计划清单，或同作用域的目标交接文件。
// [OUTPUT]: 同一次核验的子任务清单、阻塞点和逐标准覆盖，区分未列入的必需标准与可选标准。
// [POS]: 复用只读顺序核验；绑定由操作者声明，不能验收目标或启动任务。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"fmt"

	goalview "github.com/fxbin/cairn/internal/app/internal/goal"
	"github.com/fxbin/cairn/internal/capabilities/task"
)

// GoalCriterionCoverage 保留每项标准的只读计数。
type GoalCriterionCoverage = goalview.CriterionCoverage

// GoalCriteriaView 保留目标修订、清单顺序与标准缺口。
type GoalCriteriaView = goalview.CriteriaView

// ReadGoalCriteria 只扫描一次有序清单，再按同一目标修订补齐没有列入清单的标准。
func (service Service) ReadGoalCriteria(ctx context.Context, scope TaskScope, goalID TaskID, revision uint64, raw []byte) (GoalCriteriaView, error) {
	if scope.Workspace == "" || scope.StateDir == "" {
		return GoalCriteriaView{}, fmt.Errorf("%w: explicit workspace and state directory are required", ErrTaskConflict)
	}
	progress, err := service.ReadGoalProgress(ctx, scope, goalID, revision, raw, nil)
	if err != nil {
		return GoalCriteriaView{}, err
	}
	return service.goalCriteriaFromProgress(ctx, scope, progress)
}

// GoalHandoffInspection 让界面并排展示同一次清单扫描的进度和标准覆盖，不授予操作权限。
type GoalHandoffInspection struct {
	Progress GoalProgressView `json:"progress"`
	Coverage GoalCriteriaView `json:"coverage"`
}

// ReadGoalHandoffInspection 从交接重新读取原工作区的状态，不把文件中的计数当成本次结果。
func (service Service) ReadGoalHandoffInspection(ctx context.Context, scope TaskScope, raw []byte) (GoalHandoffInspection, error) {
	if scope.Workspace == "" || scope.StateDir == "" {
		return GoalHandoffInspection{}, fmt.Errorf("%w: explicit workspace and state directory are required", ErrTaskConflict)
	}
	progress, err := service.ReadGoalHandoffProgress(ctx, scope, raw)
	if err != nil {
		return GoalHandoffInspection{}, err
	}
	coverage, err := service.goalCriteriaFromProgress(ctx, scope, progress)
	if err != nil {
		return GoalHandoffInspection{}, err
	}
	return GoalHandoffInspection{Progress: progress, Coverage: coverage}, nil
}

// ReadGoalHandoffCriteria 只返回本次交接核验的目标标准，不信任文件中的历史计数。
func (service Service) ReadGoalHandoffCriteria(ctx context.Context, scope TaskScope, raw []byte) (GoalCriteriaView, error) {
	view, err := service.ReadGoalHandoffInspection(ctx, scope, raw)
	return view.Coverage, err
}

// goalCriteriaFromProgress 以本次已核验进度为准，按同一目标修订折叠覆盖情况。
func (service Service) goalCriteriaFromProgress(ctx context.Context, scope TaskScope, progress GoalProgressView) (GoalCriteriaView, error) {
	goalID, revision := progress.Preview.GoalTaskID, progress.Preview.GoalRevision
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

	result, err := goalview.Coverage(acceptance, progress)
	if err != nil {
		return GoalCriteriaView{}, ErrStateCorrupt
	}
	return result, nil
}
