// [INPUT]: 显式工作区、冻结草案、文本绑定及独立运行确认。
// [OUTPUT]: 实际文本运算结果，或用户明确选择的最小回执摘要。
// [POS]: 不启动 Agent、工具或排期，不读取工作区文本。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"
	"encoding/json"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// BuilderDataRunRequest 指定冻结草案和操作员明确提供的数据绑定。
type BuilderDataRunRequest struct {
	BuilderReviewLookup
	DraftDigest string                        `json:"draft_digest"`
	Bindings    []workflow.BuilderDataBinding `json:"bindings"`
}

// BuilderDataRunConfirmation 携带同一审阅摘要，以及单独明确的本地回执选择。
type BuilderDataRunConfirmation struct {
	BuilderDataRunRequest
	ConfirmedDigest string `json:"confirmed_digest"`
	RecordReceipt   bool   `json:"record_receipt"`
}

// builderDataRunOptions 只编码有界的明确输入，操作合法性由 App 复核。
func builderDataRunOptions(request BuilderDataRunRequest) (app.BuilderDataOptions, error) {
	if len(request.Bindings) < 1 || len(request.Bindings) > 7 {
		return app.BuilderDataOptions{}, errInvalid("one to seven data bindings are required")
	}
	var bytes int
	for _, binding := range request.Bindings {
		if !workflow.DefinitionID(binding.NodeID).Valid() || len(binding.Operation) > 32 {
			return app.BuilderDataOptions{}, errInvalid("invalid data binding")
		}
		if binding.Text != nil {
			bytes += len(*binding.Text)
			if bytes > 16*1024 {
				return app.BuilderDataOptions{}, errInvalid("data bindings exceed size limit")
			}
		}
	}
	payload, err := json.Marshal(struct {
		Bindings []workflow.BuilderDataBinding `json:"bindings"`
	}{Bindings: request.Bindings})
	return app.BuilderDataOptions{
		DraftID: request.DraftID, Revision: request.Revision, DraftDigest: request.DraftDigest, Bindings: payload,
	}, err
}

// PreviewStudioBuilderData 展示可运行步骤，不运行或记录。
func (service *Service) PreviewStudioBuilderData(ctx context.Context, request BuilderDataRunRequest) (app.BuilderDataReview, error) {
	scope, err := builderReviewScope(request.BuilderReviewLookup)
	if err != nil {
		return app.BuilderDataReview{}, err
	}
	options, err := builderDataRunOptions(request)
	if err != nil {
		return app.BuilderDataReview{}, err
	}
	return service.api.service.PreviewBuilderData(ctx, scope, options)
}

// RunStudioBuilderData 以精确审阅摘要同步运行，并默认不记录回执。
func (service *Service) RunStudioBuilderData(ctx context.Context, request BuilderDataRunConfirmation) (app.BuilderDataExecution, error) {
	scope, err := builderReviewScope(request.BuilderReviewLookup)
	if err != nil {
		return app.BuilderDataExecution{}, err
	}
	options, err := builderDataRunOptions(request.BuilderDataRunRequest)
	if err != nil {
		return app.BuilderDataExecution{}, err
	}
	if request.RecordReceipt {
		return service.api.service.RecordBuilderDataExecution(ctx, scope, options, request.ConfirmedDigest)
	}
	return service.api.service.ExecuteBuilderData(ctx, scope, options, request.ConfirmedDigest)
}
