// [INPUT]: 已审阅任务和明确的计划锚点。
// [OUTPUT]: 仅从冷状态复核已保存的投影计划。
// [POS]: 不创建状态、不物化副本、不联系远端、不授予执行权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import "context"

// CheckProjectedTaskPlanReadiness 使用 Issue 计划的纯本地冷读路径，不回退至普通状态读取。
func (Service) CheckProjectedTaskPlanReadiness(ctx context.Context, scope TaskScope, id TaskID, anchor TaskPlanReviewAnchor) (TaskPlanReadiness, error) {
	if err := ctx.Err(); err != nil {
		return TaskPlanReadiness{}, err
	}
	if id == "" || !taskPlanDefinitionID(id).Valid() || anchor.TaskRevision == 0 ||
		anchor.DefinitionRevision == 0 || !validIssueDigest(anchor.Digest) {
		return TaskPlanReadiness{}, ErrTaskConflict
	}
	ready, _, err := readIssuePlan(ctx, scope, id, anchor)
	if err != nil {
		return TaskPlanReadiness{}, err
	}
	if ready.ProjectedBaseline == nil {
		return TaskPlanReadiness{}, ErrTaskTransition
	}
	if err := ctx.Err(); err != nil {
		return TaskPlanReadiness{}, err
	}
	return ready, nil
}
