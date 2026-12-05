// [INPUT]: 桌面明确启用的 Agent 预设、冻结草案和单次确认。
// [OUTPUT]: 审阅固定发送范围，返回已有 Workflow 与节点 Run 回执。
// [POS]: 默认关闭，不放宽 Worker 权限，不注册排期、不自动重试。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"
	"strings"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// BuilderAgentRequest 只允许选择固定版本，预设由原生宿主独立配置。
type BuilderAgentRequest struct {
	BuilderReviewLookup
	LaunchID string `json:"launch_id"`
}

// BuilderAgentConfirmation 确认单次精确审阅范围。
type BuilderAgentConfirmation struct {
	BuilderAgentRequest
	ConfirmedDigest string `json:"confirmed_digest"`
}

// StudioBuilderAgentResult 保留已知回执，不把推进异常当作未启动。
type StudioBuilderAgentResult struct {
	Outcome     app.WorkflowOutcome `json:"outcome"`
	Interrupted bool                `json:"interrupted"`
}

// NewServiceWithNamedBuilderAgentSource 独立于草案与文本摘要启用 Agent。
func NewServiceWithNamedBuilderAgentSource(api *API, draftPreset, dataPreset, agentPreset string) *Service {
	service := NewServiceWithNamedBuilderSources(api, draftPreset, dataPreset)
	service.namedBuilderAgentSource = strings.TrimSpace(agentPreset)
	return service
}

func (service *Service) builderAgentScope(request BuilderAgentRequest) (app.WorkflowScope, app.BuilderAgentSelection, error) {
	if service.namedBuilderAgentSource == "" || !workflow.DefinitionID(request.LaunchID).Valid() {
		return app.WorkflowScope{}, app.BuilderAgentSelection{}, workflow.ErrConflict
	}
	scope, err := builderReviewScope(request.BuilderReviewLookup)
	return scope, app.BuilderAgentSelection{
		DraftID: request.DraftID, Revision: request.Revision,
		Preset: service.namedBuilderAgentSource, LaunchID: request.LaunchID,
	}, err
}

// PreviewStudioBuilderAgent 只读取冻结图、模型目的地和数据范围。
func (service *Service) PreviewStudioBuilderAgent(ctx context.Context, request BuilderAgentRequest) (app.BuilderAgentReview, error) {
	scope, selection, err := service.builderAgentScope(request)
	if err != nil {
		return app.BuilderAgentReview{}, err
	}
	return service.api.service.PreviewBuilderAgent(ctx, scope, selection)
}

// StartStudioBuilderAgent 复用 App 的确认、唯一启动和人工门。
func (service *Service) StartStudioBuilderAgent(ctx context.Context, request BuilderAgentConfirmation) (StudioBuilderAgentResult, error) {
	scope, selection, err := service.builderAgentScope(request.BuilderAgentRequest)
	if err != nil {
		return StudioBuilderAgentResult{}, err
	}
	outcome, err := service.api.service.StartBuilderAgent(ctx, scope, selection, request.ConfirmedDigest, nil)
	if err != nil && outcome.View.WorkflowID == "" {
		return StudioBuilderAgentResult{}, err
	}
	return StudioBuilderAgentResult{Outcome: outcome, Interrupted: err != nil}, nil
}
