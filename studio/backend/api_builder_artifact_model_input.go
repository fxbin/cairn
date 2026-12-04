// [INPUT]: 已核验制品、冻结根输入和原生宿主明确选择的模型预设。
// [OUTPUT]: 独立发送审阅，或用户明确确认后的一次实际运算。
// [POS]: 本地制品模式不调用此入口，不暴露工具、任务、排期或重送。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// PreviewStudioBuilderArtifactModelInput 核对制品来源、模型目标和确切发送文本，不出站。
func (service *Service) PreviewStudioBuilderArtifactModelInput(ctx context.Context, request BuilderArtifactInputRequest) (app.BuilderArtifactModelReview, error) {
	if service.namedBuilderDataSource == "" {
		return app.BuilderArtifactModelReview{}, workflow.ErrConflict
	}
	scope, options, err := studioArtifactInput(request)
	if err != nil {
		return app.BuilderArtifactModelReview{}, err
	}
	return service.api.service.PreviewBuilderArtifactModelInput(ctx, scope, options, service.namedBuilderDataSource)
}

// RunStudioBuilderArtifactModelInput 仅接受制品模型模式的精确发送确认，不采用本地审批。
func (service *Service) RunStudioBuilderArtifactModelInput(ctx context.Context, request BuilderArtifactInputConfirmation) (app.BuilderModelDataExecution, error) {
	if service.namedBuilderDataSource == "" {
		return app.BuilderModelDataExecution{}, workflow.ErrConflict
	}
	scope, options, err := studioArtifactInput(request.BuilderArtifactInputRequest)
	if err != nil {
		return app.BuilderModelDataExecution{}, err
	}
	return service.api.service.ExecuteBuilderArtifactModelInput(ctx, scope, options, service.namedBuilderDataSource, request.ConfirmedDigest)
}
