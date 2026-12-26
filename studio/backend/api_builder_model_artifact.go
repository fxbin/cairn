// [INPUT]: 经 App 读取工作流合同。已记录尝试、用户明确保存的产出，或选定的制品摘要。
// [OUTPUT]: 经过原模型节点摘要核验的本地制品，读取不外发。
// [POS]: 不启用模型、不发送输入、不尝试恢复运行。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"

	"github.com/fxbin/cairn/internal/app"
)

// SaveBuilderModelArtifactRequest 只接受用户点击保存的当前模型产出正文。
type SaveBuilderModelArtifactRequest struct {
	BuilderModelAttemptRequest
	Text string `json:"text"`
}

// ReadBuilderModelArtifactRequest 将制品限定于正在查看的尝试，避免错认来源。
type ReadBuilderModelArtifactRequest struct {
	BuilderModelAttemptRequest
	Digest string `json:"digest"`
}

// SaveStudioBuilderModelArtifact 明确保存匹配已核验历史的模型产出。
func (service *Service) SaveStudioBuilderModelArtifact(ctx context.Context, request SaveBuilderModelArtifactRequest) (app.BuilderModelArtifactRef, error) {
	if request.Workspace == "" || !app.WorkflowDefinitionID(request.AttemptID).Valid() {
		return app.BuilderModelArtifactRef{}, app.ErrWorkflowDefinitionConflict
	}
	scope, _, err := desktopWorkflowScope(request.Workspace, "")
	if err != nil {
		return app.BuilderModelArtifactRef{}, err
	}
	return service.api.service.SaveBuilderModelArtifact(ctx, scope, request.AttemptID, request.Text)
}

// ReadStudioBuilderModelArtifact 冷读明确的本地制品，核对尝试后才回传正文。
func (service *Service) ReadStudioBuilderModelArtifact(ctx context.Context, request ReadBuilderModelArtifactRequest) (app.BuilderModelArtifact, error) {
	if request.Workspace == "" || !app.WorkflowDefinitionID(request.AttemptID).Valid() {
		return app.BuilderModelArtifact{}, app.ErrWorkflowDefinitionConflict
	}
	scope, _, err := desktopWorkflowScope(request.Workspace, "")
	if err != nil {
		return app.BuilderModelArtifact{}, err
	}
	view, err := service.api.service.ReadBuilderModelArtifact(ctx, scope, request.Digest)
	if err != nil {
		return app.BuilderModelArtifact{}, err
	}
	if view.AttemptID != request.AttemptID {
		return app.BuilderModelArtifact{}, app.ErrWorkflowDefinitionConflict
	}
	return view, nil
}
