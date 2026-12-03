// [INPUT]: 桌面已选主 Run、明确查询、同会话范围选择及来源游标。
// [OUTPUT]: 已脱敏的可见历史短片段，带精确来源。
// [POS]: 仅桥接 App 的读侧；结果不作为 steering 或模型输入。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 桌面历史召回的只读桥接。
// Author: fxbin
package desktop

import (
	"context"
	"strings"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/domain"
)

// ContextRecallRequest 默认只搜索当前 Run；用户可显式纳入同会话近期前驱。
type ContextRecallRequest struct {
	Workspace    string                        `json:"workspace"`
	StateDir     string                        `json:"state_dir,omitempty"`
	RunID        string                        `json:"run_id"`
	Query        string                        `json:"query"`
	IncludeChain bool                          `json:"include_chain,omitempty"`
	Limit        int                           `json:"limit,omitempty"`
	Cursor       *app.ContextRecallChainCursor `json:"cursor,omitempty"`
}

// RecallContext 把单 Run 和续链的来源游标映射到同一个窄响应。
func (api *API) RecallContext(ctx context.Context, request ContextRecallRequest) (app.ContextRecallChainPage, error) {
	workspace, err := absWorkspace(request.Workspace)
	if err != nil {
		return app.ContextRecallChainPage{}, err
	}
	if strings.TrimSpace(request.RunID) == "" {
		return app.ContextRecallChainPage{}, errInvalid("run_id is required")
	}
	configuration, err := loadConfiguration(workspace, request.StateDir)
	if err != nil {
		return app.ContextRecallChainPage{}, err
	}
	limit := request.Limit
	if limit == 0 {
		limit = app.DefaultContextRecallLimit
	}
	options := app.ContextRecallOptions{Scope: app.SideSessionScope{
		Workspace: workspace, StateDir: resolveStateDir(request.StateDir), Config: configuration,
	}, RunID: domain.RunID(request.RunID), Query: request.Query, Limit: limit}
	if request.IncludeChain {
		return api.service.RecallContextChain(ctx, app.ContextRecallChainOptions{ContextRecallOptions: options, Cursor: request.Cursor})
	}
	if request.Cursor != nil {
		if request.Cursor.RunID != options.RunID || request.Cursor.BeforeSeq == 0 {
			return app.ContextRecallChainPage{}, errInvalid("recall cursor must belong to the selected run")
		}
		options.BeforeSeq = request.Cursor.BeforeSeq
	}
	page, err := api.service.RecallContext(ctx, options)
	if err != nil {
		return app.ContextRecallChainPage{}, err
	}
	view := app.ContextRecallChainPage{RunID: page.RunID, Hits: make([]app.ContextRecallChainHit, 0, len(page.Hits))}
	for _, hit := range page.Hits {
		view.Hits = append(view.Hits, app.ContextRecallChainHit{RunID: page.RunID, ContextRecallHit: hit})
	}
	if page.NextBeforeSeq > 0 {
		view.Next = &app.ContextRecallChainCursor{RunID: page.RunID, BeforeSeq: page.NextBeforeSeq}
	}
	return view, nil
}

// RecallContext 暴露按需历史检索，不提供注入模型的动作。
func (service *Service) RecallContext(ctx context.Context, request ContextRecallRequest) (app.ContextRecallChainPage, error) {
	return service.api.RecallContext(ctx, request)
}
