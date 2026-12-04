// [INPUT]: 明确工作区、唯一尝试 ID、固定图与独立模型发送确认。
// [OUTPUT]: 选择保存的最小模型证据，不暴露请求或结果原文。
// [POS]: 冷读不依赖启用模型，不恢复或重新发送请求。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"
	"time"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// BuilderModelAttemptRequest 不接受其他工作区或隐式最近尝试。
type BuilderModelAttemptRequest struct {
	Workspace string `json:"workspace"`
	AttemptID string `json:"attempt_id"`
}

// BuilderModelAttemptPreviewRequest 在显式文本之外另绑定尝试标识。
type BuilderModelAttemptPreviewRequest struct {
	BuilderDataRunRequest
	AttemptID    string `json:"attempt_id"`
	OutputFormat string `json:"output_format,omitempty"`
}

// BuilderModelAttemptConfirmation 持有不同于不落盘模式的确认摘要。
type BuilderModelAttemptConfirmation struct {
	BuilderModelDataConfirmation
	AttemptID    string `json:"attempt_id"`
	OutputFormat string `json:"output_format,omitempty"`
}

// BuilderModelAttemptDesktopView 仅显示已经核验的时刻、模型节点和结果摘要。
type BuilderModelAttemptDesktopView struct {
	AttemptID    string                       `json:"attempt_id"`
	DraftID      string                       `json:"draft_id"`
	Revision     uint64                       `json:"draft_revision"`
	ModelNodeID  string                       `json:"model_node_id"`
	OutputFormat string                       `json:"output_format,omitempty"`
	State        string                       `json:"state"`
	StartedAt    time.Time                    `json:"started_at"`
	FinishedAt   *time.Time                   `json:"finished_at,omitempty"`
	Nodes        []app.BuilderDataReceiptNode `json:"nodes,omitempty"`
}

// PreviewStudioBuilderModelAttempt 独立审阅本地证据选择，不发请求。
func (service *Service) PreviewStudioBuilderModelAttempt(ctx context.Context, request BuilderModelAttemptPreviewRequest) (app.BuilderModelAttemptReview, error) {
	if service.namedBuilderDataSource == "" {
		return app.BuilderModelAttemptReview{}, workflow.ErrConflict
	}
	scope, err := builderReviewScope(request.BuilderReviewLookup)
	if err != nil {
		return app.BuilderModelAttemptReview{}, err
	}
	options, err := builderDataRunOptions(request.BuilderDataRunRequest)
	if err != nil {
		return app.BuilderModelAttemptReview{}, err
	}
	return service.api.service.PreviewBuilderModelAttemptFormat(ctx, scope, options, service.namedBuilderDataSource, request.AttemptID, request.OutputFormat)
}

// RunStudioBuilderModelAttempt 执行已同意的发送与最小证据，重复 ID 不发送。
func (service *Service) RunStudioBuilderModelAttempt(ctx context.Context, request BuilderModelAttemptConfirmation) (app.BuilderModelDataExecution, error) {
	if service.namedBuilderDataSource == "" {
		return app.BuilderModelDataExecution{}, workflow.ErrConflict
	}
	scope, err := builderReviewScope(request.BuilderReviewLookup)
	if err != nil {
		return app.BuilderModelDataExecution{}, err
	}
	options, err := builderDataRunOptions(request.BuilderDataRunRequest)
	if err != nil {
		return app.BuilderModelDataExecution{}, err
	}
	return service.api.service.RecordBuilderModelAttemptFormat(ctx, scope, options, service.namedBuilderDataSource, request.AttemptID, request.ConfirmedDigest, request.OutputFormat)
}

// ReadStudioBuilderModelAttempt 冷读证据，即使重新打开时没有启用任何模型。
func (service *Service) ReadStudioBuilderModelAttempt(ctx context.Context, request BuilderModelAttemptRequest) (BuilderModelAttemptDesktopView, error) {
	if request.Workspace == "" || !workflow.DefinitionID(request.AttemptID).Valid() {
		return BuilderModelAttemptDesktopView{}, workflow.ErrConflict
	}
	scope, _, err := desktopWorkflowScope(request.Workspace, "")
	if err != nil {
		return BuilderModelAttemptDesktopView{}, err
	}
	view, err := service.api.service.ReadBuilderModelAttempt(ctx, scope, request.AttemptID)
	if err != nil {
		return BuilderModelAttemptDesktopView{}, err
	}
	return BuilderModelAttemptDesktopView{
		AttemptID: view.AttemptID, DraftID: view.DraftID, Revision: view.Revision, ModelNodeID: view.ModelNodeID,
		State: view.State, OutputFormat: view.OutputFormat, StartedAt: view.StartedAt, FinishedAt: view.FinishedAt, Nodes: view.Nodes,
	}, nil
}
