// [INPUT]: Studio 当前工作区和用户显式选择的有界目标交接正文。
// [OUTPUT]: 同一次顺序核验产生的任务进度、阻塞和目标标准覆盖；原生可另行核对后续计划锚点。
// [POS]: 路径不来自交接文件；不保存输入或启动工作流。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"
	"path/filepath"
	"time"

	"github.com/fxbin/cairn/internal/app"
)

// GoalHandoffInspectionRequest 仅接受明确工作区和文件内容，不接受文件路径或其他状态目录。
type GoalHandoffInspectionRequest struct {
	Workspace string `json:"workspace"`
	Handoff   string `json:"handoff"`
}

// InspectGoalHandoff 在 Studio 当前状态目录核验交接引用，不调用控制器或模型。
func (service *Service) InspectGoalHandoff(ctx context.Context, request GoalHandoffInspectionRequest) (app.GoalHandoffInspection, error) {
	scope, err := goalHandoffInspectionScope(request)
	if err != nil {
		return app.GoalHandoffInspection{}, err
	}
	return service.api.service.ReadGoalHandoffInspection(ctx, scope, []byte(request.Handoff))
}

// GoalHandoffRemainingView 仅投影对应的进度锚点与后续计划检查，不返回任务、计划、配置或工作流正文。
type GoalHandoffRemainingView struct {
	SequenceDigest string                       `json:"sequence_digest"`
	AcceptedPrefix int                          `json:"accepted_prefix"`
	Total          int                          `json:"total"`
	CurrentTaskID  app.TaskID                   `json:"current_task_id"`
	CurrentStatus  string                       `json:"current_status"`
	Remaining      []app.GoalRemainingPlanCheck `json:"remaining_plan_checks"`
}

// CheckGoalHandoffRemaining 复用 App 只读检查；服务模式在任何作用域读取前拒绝。
func (service *Service) CheckGoalHandoffRemaining(ctx context.Context, request GoalHandoffInspectionRequest) (GoalHandoffRemainingView, error) {
	if !nativeRemainingGoalCheckEnabled {
		return GoalHandoffRemainingView{}, errInvalid("remaining goal plan checks are available only in native Studio")
	}
	scope, err := goalHandoffInspectionScope(request)
	if err != nil {
		return GoalHandoffRemainingView{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	result, err := service.api.service.CheckGoalHandoffRemaining(ctx, scope, []byte(request.Handoff))
	if err != nil {
		return GoalHandoffRemainingView{}, err
	}
	if err := ctx.Err(); err != nil {
		return GoalHandoffRemainingView{}, err
	}
	p := result.Progress.Preview
	return GoalHandoffRemainingView{
		SequenceDigest: p.SequenceDigest, AcceptedPrefix: p.AcceptedPrefix, Total: p.Total,
		CurrentTaskID: p.TaskID, CurrentStatus: p.Status, Remaining: result.Remaining,
	}, nil
}

// goalHandoffInspectionScope 使用原有受管工作区和状态目录，不从请求接收状态、文件或配置路径。
func goalHandoffInspectionScope(request GoalHandoffInspectionRequest) (app.TaskScope, error) {
	if !filepath.IsAbs(request.Workspace) || len(request.Handoff) == 0 || len(request.Handoff) > app.GoalHandoffMaxBytes {
		return app.TaskScope{}, errInvalid("explicit workspace and bounded goal handoff are required")
	}
	scope, _, err := desktopWorkflowScope(request.Workspace, "")
	return app.TaskScope(scope), err
}
