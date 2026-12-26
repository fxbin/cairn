// [INPUT]: 经 App 读取工作流合同。冻结版本与显式绑定，以及原生宿主独立启用的命名预设。
// [OUTPUT]: 确切的两条模型消息预览，或独立确认后的同步计算。
// [POS]: server 与默认服务关闭，不发起任务、不登记调度、不保存原文。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"
	"strings"

	"github.com/fxbin/cairn/internal/app"
)

// BuilderModelDataConfirmation 持有独立的模型发送范围确认。
type BuilderModelDataConfirmation struct {
	BuilderDataRunRequest
	ConfirmedDigest string `json:"confirmed_digest"`
}

// NewServiceWithNamedBuilderSources 分开启用草案生成与模型数据，空值默认关闭。
func NewServiceWithNamedBuilderSources(api *API, draftPreset, dataPreset string) *Service {
	service := NewServiceWithNamedWorkflowDraftSource(api, draftPreset)
	service.namedBuilderDataSource = strings.TrimSpace(dataPreset)
	return service
}

// PreviewStudioBuilderModelData 只查看固定模型目的地和确切出站内容。
func (service *Service) PreviewStudioBuilderModelData(ctx context.Context, request BuilderDataRunRequest) (app.BuilderModelDataReview, error) {
	if service.namedBuilderDataSource == "" {
		return app.BuilderModelDataReview{}, app.ErrWorkflowDefinitionConflict
	}
	scope, err := builderReviewScope(request.BuilderReviewLookup)
	if err != nil {
		return app.BuilderModelDataReview{}, err
	}
	options, err := builderDataRunOptions(request)
	if err != nil {
		return app.BuilderModelDataReview{}, err
	}
	return service.api.service.PreviewBuilderModelData(ctx, scope, options, service.namedBuilderDataSource)
}

// RunStudioBuilderModelData 只执行精确确认的同步范围，不落地任务、排期或回执。
func (service *Service) RunStudioBuilderModelData(ctx context.Context, request BuilderModelDataConfirmation) (app.BuilderModelDataExecution, error) {
	if service.namedBuilderDataSource == "" {
		return app.BuilderModelDataExecution{}, app.ErrWorkflowDefinitionConflict
	}
	scope, err := builderReviewScope(request.BuilderReviewLookup)
	if err != nil {
		return app.BuilderModelDataExecution{}, err
	}
	options, err := builderDataRunOptions(request.BuilderDataRunRequest)
	if err != nil {
		return app.BuilderModelDataExecution{}, err
	}
	return service.api.service.ExecuteBuilderModelData(ctx, scope, options, service.namedBuilderDataSource, request.ConfirmedDigest)
}

// PreviewStudioStructuredBuilderModelData 单独展示固定报告格式和出站内容。
func (service *Service) PreviewStudioStructuredBuilderModelData(ctx context.Context, request BuilderDataRunRequest) (app.BuilderModelDataReview, error) {
	if service.namedBuilderDataSource == "" {
		return app.BuilderModelDataReview{}, app.ErrWorkflowDefinitionConflict
	}
	scope, err := builderReviewScope(request.BuilderReviewLookup)
	if err != nil {
		return app.BuilderModelDataReview{}, err
	}
	options, err := builderDataRunOptions(request)
	if err != nil {
		return app.BuilderModelDataReview{}, err
	}
	return service.api.service.PreviewStructuredBuilderModelData(ctx, scope, options, service.namedBuilderDataSource)
}

// RunStudioStructuredBuilderModelData 核对固定报告模式，只把合规数据送给下游。
func (service *Service) RunStudioStructuredBuilderModelData(ctx context.Context, request BuilderModelDataConfirmation) (app.BuilderModelDataExecution, error) {
	if service.namedBuilderDataSource == "" {
		return app.BuilderModelDataExecution{}, app.ErrWorkflowDefinitionConflict
	}
	scope, err := builderReviewScope(request.BuilderReviewLookup)
	if err != nil {
		return app.BuilderModelDataExecution{}, err
	}
	options, err := builderDataRunOptions(request.BuilderDataRunRequest)
	if err != nil {
		return app.BuilderModelDataExecution{}, err
	}
	return service.api.service.ExecuteStructuredBuilderModelData(ctx, scope, options, service.namedBuilderDataSource, request.ConfirmedDigest)
}
