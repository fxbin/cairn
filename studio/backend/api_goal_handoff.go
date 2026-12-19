// [INPUT]: Studio 当前工作区和用户显式选择的有界目标交接正文。
// [OUTPUT]: 同一次顺序核验产生的任务进度、阻塞和目标标准覆盖。
// [POS]: 路径不来自交接文件；不保存输入或启动工作流。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"
	"path/filepath"

	"github.com/fxbin/cairn/internal/app"
)

// GoalHandoffInspectionRequest 仅接受明确工作区和文件内容，不接受文件路径或其他状态目录。
type GoalHandoffInspectionRequest struct {
	Workspace string `json:"workspace"`
	Handoff   string `json:"handoff"`
}

// InspectGoalHandoff 在 Studio 当前状态目录核验交接引用，不调用控制器或模型。
func (service *Service) InspectGoalHandoff(ctx context.Context, request GoalHandoffInspectionRequest) (app.GoalHandoffInspection, error) {
	if !filepath.IsAbs(request.Workspace) || len(request.Handoff) == 0 || len(request.Handoff) > app.GoalHandoffMaxBytes {
		return app.GoalHandoffInspection{}, errInvalid("explicit workspace and bounded goal handoff are required")
	}
	scope, _, err := desktopWorkflowScope(request.Workspace, "")
	if err != nil {
		return app.GoalHandoffInspection{}, err
	}
	return service.api.service.ReadGoalHandoffInspection(ctx, app.TaskScope(scope), []byte(request.Handoff))
}
