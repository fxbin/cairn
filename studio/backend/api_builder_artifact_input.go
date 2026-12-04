// [INPUT]: 同工作区的已核验制品摘要与明确目标根节点。
// [OUTPUT]: 独立来源审阅，确认后返回本地运算结果。
// [POS]: 不写入文件、不接模型/调度，不把制品当权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"

	"github.com/fxbin/cairn/internal/app"
)

// BuilderArtifactInputRequest 固定目标和显式可核验来源。
type BuilderArtifactInputRequest struct {
	BuilderDataRunRequest
	ArtifactDigest string `json:"artifact_digest"`
	TargetNodeID   string `json:"target_node_id"`
	SourceField    string `json:"source_field,omitempty"`
}

// BuilderArtifactInputConfirmation 携带独立来源审阅摘要。
type BuilderArtifactInputConfirmation struct {
	BuilderArtifactInputRequest
	ConfirmedDigest string `json:"confirmed_digest"`
}

// studioArtifactInput 转换原冻结计划与所选制品输入，不解释制品内容。
func studioArtifactInput(request BuilderArtifactInputRequest) (app.WorkflowScope, app.BuilderArtifactInputOptions, error) {
	scope, err := builderReviewScope(request.BuilderReviewLookup)
	if err != nil {
		return app.WorkflowScope{}, app.BuilderArtifactInputOptions{}, err
	}
	data, err := builderDataRunOptions(request.BuilderDataRunRequest)
	if err != nil {
		return app.WorkflowScope{}, app.BuilderArtifactInputOptions{}, err
	}
	return scope, app.BuilderArtifactInputOptions{BuilderDataOptions: data, ArtifactDigest: request.ArtifactDigest, TargetNodeID: request.TargetNodeID, SourceField: request.SourceField}, nil
}

// PreviewStudioBuilderArtifactInput 只读并显示精确来源。
func (service *Service) PreviewStudioBuilderArtifactInput(ctx context.Context, request BuilderArtifactInputRequest) (app.BuilderArtifactInputReview, error) {
	scope, options, err := studioArtifactInput(request)
	if err != nil {
		return app.BuilderArtifactInputReview{}, err
	}
	return service.api.service.PreviewBuilderArtifactInput(ctx, scope, options)
}

// RunStudioBuilderArtifactInput 同步执行已经明确核对的本地制品计划。
func (service *Service) RunStudioBuilderArtifactInput(ctx context.Context, request BuilderArtifactInputConfirmation) (app.BuilderArtifactInputExecution, error) {
	scope, options, err := studioArtifactInput(request.BuilderArtifactInputRequest)
	if err != nil {
		return app.BuilderArtifactInputExecution{}, err
	}
	return service.api.service.ExecuteBuilderArtifactInput(ctx, scope, options, request.ConfirmedDigest)
}
