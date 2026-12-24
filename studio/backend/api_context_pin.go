// [INPUT]: 用户明确选择的主 Run、Pin 文本或撤销标识。
// [OUTPUT]: 经过脱敏和作用域验证的活动 Pin 元数据及动作回执。
// [POS]: 查看与撤销按冻结运行配置核验，新增仍加载当前配置；委托 App 校验在途运行和 CAS，不创建 Run 或授予新权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Studio 的 Pin 动作窄桥。
// Author: fxbin
package desktop

import (
	"context"
	"strings"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/domain"
)

// ContextPinRequest 用工作区和主 Run 绑定明确的 Pin 动作。
type ContextPinRequest struct {
	Workspace string `json:"workspace"`
	StateDir  string `json:"state_dir,omitempty"`
	RunID     string `json:"run_id"`
	PinID     string `json:"pin_id,omitempty"`
	Text      string `json:"text,omitempty"`
}

// desktopContextPinOptions 固定所有桌面动作共用的工作区与标识入口。
func desktopContextPinOptions(request ContextPinRequest, loadCurrent bool) (app.ContextPinOptions, error) {
	workspace, err := absWorkspace(request.Workspace)
	if err != nil {
		return app.ContextPinOptions{}, err
	}
	if strings.TrimSpace(request.RunID) == "" {
		return app.ContextPinOptions{}, errInvalid("run_id is required")
	}
	var cfg config.Config
	if loadCurrent {
		cfg, err = loadConfiguration(workspace, request.StateDir)
		if err != nil {
			return app.ContextPinOptions{}, err
		}
	}
	return app.ContextPinOptions{RunID: domain.RunID(request.RunID), Scope: app.SideSessionScope{
		Workspace: workspace, StateDir: resolveStateDir(request.StateDir), Config: cfg,
	}}, nil
}

// ListContextPins 返回当前活动条目的来源与长度，不把正文和制品路径带到浏览器。
func (service *Service) ListContextPins(ctx context.Context, request ContextPinRequest) ([]domain.ContextPinRecord, error) {
	options, err := desktopContextPinOptions(request, false)
	if err != nil {
		return nil, err
	}
	return service.api.service.ListContextPins(ctx, options)
}

// AddContextPin 仅执行显式提交的新 Pin；源事件由 App 执行归属和预算合同。
func (service *Service) AddContextPin(ctx context.Context, request ContextPinRequest) (domain.ContextPinRecord, error) {
	options, err := desktopContextPinOptions(request, true)
	if err != nil {
		return domain.ContextPinRecord{}, err
	}
	return service.api.service.AddContextPin(ctx, options, request.Text)
}

// RemoveContextPin 仅撤销显式指定 ID，不删除已写入的运行历史。
func (service *Service) RemoveContextPin(ctx context.Context, request ContextPinRequest) (OKResult, error) {
	options, err := desktopContextPinOptions(request, false)
	if err != nil {
		return OKResult{}, err
	}
	if err := service.api.service.RemoveContextPin(ctx, options, request.PinID); err != nil {
		return OKResult{}, err
	}
	return OKResult{OK: true}, nil
}
