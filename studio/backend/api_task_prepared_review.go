// [INPUT]: Studio 当前绝对工作区与冻结任务绑定身份。
// [OUTPUT]: 既有 App 只读核对，不返回启动凭证。
// [POS]: 不接受状态根、文件路径、命令或启动参数。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"
	"path/filepath"

	"github.com/fxbin/cairn/internal/app"
)

// PreparedTaskBindingReviewRequest 定位已选任务的绑定事实，状态目录由 Studio 确定。
type PreparedTaskBindingReviewRequest struct {
	Workspace string `json:"workspace"`
	app.PreparedTaskBindingAnchor
}

// ReadPreparedTaskBinding 接入冻结定义核对，不读取控制器或更改权限。
func (service *Service) ReadPreparedTaskBinding(ctx context.Context, request PreparedTaskBindingReviewRequest) (app.PreparedTaskBindingReview, error) {
	if !filepath.IsAbs(request.Workspace) {
		return app.PreparedTaskBindingReview{}, errInvalid("explicit workspace is required")
	}
	scope, _, err := desktopWorkflowScope(request.Workspace, "")
	if err != nil {
		return app.PreparedTaskBindingReview{}, err
	}
	return service.api.service.ReadPreparedTaskBinding(ctx, app.TaskScope(scope), request.PreparedTaskBindingAnchor)
}
